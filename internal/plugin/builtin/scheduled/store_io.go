// store_io.go 实现 Store 的运行态回写（启动、启动失败、轮次收尾、会话删除清理）与原子落盘 IO。
package scheduled

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type persistedPayload struct {
	Version int    `json:"version"`
	Tasks   []Task `json:"tasks"`
}

// RecordRunStarted 记录任务开始新一轮运行并绑定新会话 ID，随后原子落盘。
func (s *Store) RecordRunStarted(id, sessionID string, at time.Time) (Task, error) {
	return s.RecordRunStartedWithAgent(id, sessionID, "", at)
}

// RecordRunStartedWithAgent 记录任务开始新一轮运行、绑定新会话 ID，并在首次/显式传入非空 agentID 时持久化到任务本身（独立于 LastSessionID 清理）。
func (s *Store) RecordRunStartedWithAgent(id, sessionID, agentID string, at time.Time) (Task, error) {
	key := strings.TrimSpace(id)
	s.mu.Lock()
	defer s.mu.Unlock()

	prev, exists := s.tasks[key]
	if !exists {
		return Task{}, fmt.Errorf("%w: %s", ErrTaskNotFound, key)
	}
	ts := s.resolveMillisLocked(at)
	updated := prev
	updated.LastRunAt = ts
	updated.LastSessionID = strings.TrimSpace(sessionID)
	if aid := strings.TrimSpace(agentID); aid != "" {
		updated.AgentID = aid
	}
	updated.LastStatus = StatusRunning
	updated.LastError = ""
	updated.UpdatedAt = ts

	s.tasks[key] = updated
	if err := s.saveLocked(); err != nil {
		s.tasks[key] = prev
		return Task{}, err
	}
	return updated, nil
}

// RecordLaunchError 记录任务在启动会话阶段即失败的结果，点亮未查看失败提醒并原子落盘。
func (s *Store) RecordLaunchError(id string, at time.Time, errMsg string) (Task, error) {
	key := strings.TrimSpace(id)
	s.mu.Lock()
	defer s.mu.Unlock()

	prev, exists := s.tasks[key]
	if !exists {
		return Task{}, fmt.Errorf("%w: %s", ErrTaskNotFound, key)
	}
	ts := s.resolveMillisLocked(at)
	updated := prev
	updated.LastRunAt = ts
	updated.LastStatus = StatusFailed
	updated.LastError = strings.TrimSpace(errMsg)
	updated.UnseenFailure = true
	updated.UpdatedAt = ts

	s.tasks[key] = updated
	if err := s.saveLocked(); err != nil {
		s.tasks[key] = prev
		return Task{}, err
	}
	return updated, nil
}

// RecordTurnFinished 根据会话结束结果更新对应任务的最近状态、错误文本与未查看失败标记。
func (s *Store) RecordTurnFinished(sessionID string, failed bool, errMsg string, at time.Time) (Task, bool, error) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return Task{}, false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	var targetID string
	var prev Task
	for id, t := range s.tasks {
		if t.LastSessionID == sid {
			targetID = id
			prev = t
			break
		}
	}
	if targetID == "" {
		return Task{}, false, nil
	}
	ts := s.resolveMillisLocked(at)
	updated := prev
	if failed {
		updated.LastStatus = StatusFailed
		updated.LastError = strings.TrimSpace(errMsg)
		updated.UnseenFailure = true
	} else {
		updated.LastStatus = StatusDone
		updated.LastError = ""
		updated.UnseenFailure = false
	}
	updated.UpdatedAt = ts

	s.tasks[targetID] = updated
	if err := s.saveLocked(); err != nil {
		s.tasks[targetID] = prev
		return Task{}, false, err
	}
	return updated, true, nil
}

// ClearSessionRef 清理所有引用已删除会话的 LastSessionID（若原状态为 running 则重置为 idle）。
func (s *Store) ClearSessionRef(sessionID string) (int, error) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	changed := map[string]Task{}
	nowMs := s.clock().UnixMilli()
	for id, t := range s.tasks {
		if t.LastSessionID != sid {
			continue
		}
		changed[id] = t
		t.LastSessionID = ""
		if t.LastStatus == StatusRunning {
			t.LastStatus = StatusIdle
		}
		t.UpdatedAt = nowMs
		s.tasks[id] = t
	}
	if len(changed) == 0 {
		return 0, nil
	}
	if err := s.saveLocked(); err != nil {
		for id, prev := range changed {
			s.tasks[id] = prev
		}
		return 0, err
	}
	return len(changed), nil
}

func (s *Store) resolveMillisLocked(at time.Time) int64 {
	if at.IsZero() {
		return s.clock().UnixMilli()
	}
	return at.UnixMilli()
}

func (s *Store) orderedLocked() []Task {
	out := make([]Task, 0, len(s.tasks))
	for _, t := range s.tasks {
		out = append(out, t)
	}
	slices.SortStableFunc(out, func(a, b Task) int {
		if c := cmp.Compare(a.CreatedAt, b.CreatedAt); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out
}

func (s *Store) loadLocked() error {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("scheduled: read tasks store: %w", err)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil
	}
	var payload persistedPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return fmt.Errorf("scheduled: decode tasks store: %w", err)
	}
	loaded := make(map[string]Task, len(payload.Tasks))
	for _, t := range payload.Tasks {
		if err := ValidateTask(&t); err != nil || t.ID == "" {
			continue
		}
		loaded[t.ID] = t
	}
	s.tasks = loaded
	return nil
}

func (s *Store) saveLocked() error {
	if s.path == "" {
		return nil
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("scheduled: create store dir: %w", err)
	}
	body, err := json.MarshalIndent(persistedPayload{
		Version: 1,
		Tasks:   s.orderedLocked(),
	}, "", "  ")
	if err != nil {
		return fmt.Errorf("scheduled: encode tasks store: %w", err)
	}
	body = append(body, '\n')

	tmp, err := os.CreateTemp(dir, "tasks-*.tmp")
	if err != nil {
		return fmt.Errorf("scheduled: create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(body); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("scheduled: write temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("scheduled: fsync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("scheduled: close temp file: %w", err)
	}
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		return fmt.Errorf("scheduled: chmod temp file: %w", err)
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		return fmt.Errorf("scheduled: rename temp file: %w", err)
	}
	cleanup = false
	return nil
}

func (s *Store) newUniqueIDLocked() string {
	var buf [8]byte
	for {
		if _, err := rand.Read(buf[:]); err == nil {
			id := "sched-" + hex.EncodeToString(buf[:])
			if _, exists := s.tasks[id]; !exists {
				return id
			}
		} else {
			id := fmt.Sprintf("sched-%d", s.clock().UnixNano())
			if _, exists := s.tasks[id]; !exists {
				return id
			}
		}
	}
}
