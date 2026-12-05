// store_io.go 实现子智能体持久化库的加载、启动孤儿清扫/重启对账（Reconcile）与 WAL-safe 原子落盘（fsync + rename）。
package subagents

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// OpenStore 打开并加载 <dataDir>/plugins/plume.subagents/subagents.json；文件不存在时初始化空库。
func OpenStore(dataDir string) (*Store, error) {
	s := NewMemoryStore()
	s.path = StorePath(dataDir)
	if s.path == "" {
		return s, nil
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return nil, fmt.Errorf("subagents store read %q: %w", s.path, err)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return s, nil
	}
	var snap storeSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return nil, fmt.Errorf("subagents store parse %q: %w", s.path, err)
	}
	for _, t := range snap.Tasks {
		if strings.TrimSpace(t.ID) == "" {
			continue
		}
		if _, exists := s.tasks[t.ID]; !exists {
			s.order = append(s.order, t.ID)
		}
		s.tasks[t.ID] = t.Clone()
	}
	for k, v := range snap.Choices {
		if norm := normalizeRoleName(k); norm != "" {
			v.Agent = norm
			s.choices[norm] = v
		}
	}
	for k, v := range snap.Disabled {
		if norm := normalizeRoleName(k); norm != "" && v {
			s.disabled[norm] = true
		}
	}
	return s, nil
}

// Reconcile 在启动加载时对照存活会话集合清理孤儿任务、将遗留 queued/running 对账为 stopped(interrupted) 并校对 resumable。
func (s *Store) Reconcile(liveIDs map[string]bool) (ReconcileReport, error) {
	if s == nil {
		return ReconcileReport{}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var report ReconcileReport
	changed, now, kept := false, s.nowMsLocked(), s.order[:0]
	for _, id := range s.order {
		t, ok := s.tasks[id]
		if !ok {
			continue
		}
		if liveIDs != nil && t.ParentID != "" && !liveIDs[t.ParentID] {
			delete(s.tasks, id)
			report.OrphansRemoved++
			changed = true
			continue
		}
		if t.State.IsActive() {
			t.State, t.StopReason, t.FinishedAt, t.UpdatedAt = TaskStopped, StopInterrupted, now, now
			report.InterruptedRecovered++
			changed = true
		}
		if want := t.SessionID != "" && (liveIDs == nil || liveIDs[t.SessionID]); t.Resumable != want {
			t.Resumable, t.UpdatedAt = want, now
			report.ResumableFixed++
			changed = true
		}
		s.tasks[id] = t
		kept = append(kept, id)
	}
	s.order = kept
	if !changed {
		return report, nil
	}
	return report, s.flushLocked()
}

func (s *Store) flushLocked() error {
	if s.path == "" {
		return nil
	}
	tasks := make([]TaskRecord, 0, len(s.order))
	for _, id := range s.order {
		if t, ok := s.tasks[id]; ok {
			tasks = append(tasks, t.Clone())
		}
	}
	body, err := json.MarshalIndent(storeSnapshot{
		Version:  storeSchemaVersion,
		Tasks:    tasks,
		Choices:  s.choices,
		Disabled: s.disabled,
	}, "", "  ")
	if err != nil {
		return fmt.Errorf("subagents store marshal: %w", err)
	}
	return writeFileAtomic(s.path, append(body, '\n'))
}

// writeFileAtomic 使用同目录临时文件 Write + Sync + Close + Rename 实现崩溃安全的原子落盘。
func writeFileAtomic(dst string, data []byte) error {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".subagents-*.tmp")
	if err != nil {
		return err
	}
	tmpPath, cleanup := tmp.Name(), true
	defer func() {
		if cleanup {
			// 写盘失败时尽力回收临时文件，不覆盖主错误。
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmpPath, dst); err != nil {
		return err
	}
	cleanup = false
	if d, openErr := os.Open(dir); openErr == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
