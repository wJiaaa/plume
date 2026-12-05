// store.go 实现交互网页预览快照（html/files/本地单 .html）、plume.state（≤16KB JSON）内存索引、
// 人工变更待注入队列以及删会话级联清理。
package preview

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// SourceKind 标识快照的内容来源。
type SourceKind string

const (
	SourceHTML      SourceKind = "html"
	SourceFiles     SourceKind = "files"
	SourceLocalPath SourceKind = "path"
)

// Snapshot 描述一次回复内交互网页的完整快照与持久状态。
type Snapshot struct {
	ID              string            `json:"id"`
	SessionID       string            `json:"sessionId"`
	Title           string            `json:"title"`
	SourceKind      SourceKind        `json:"sourceKind"`
	HTML            string            `json:"html,omitempty"`
	Files           map[string]string `json:"files,omitempty"`
	LocalPath       string            `json:"localPath,omitempty"`
	AllowedRoots    []string          `json:"allowedRoots,omitempty"`
	Height          int               `json:"height,omitempty"`
	Checked         bool              `json:"checked"`
	CheckedOK       bool              `json:"checkedOk"`
	LastCheckErrors []string          `json:"lastCheckErrors,omitempty"`
	Published       bool              `json:"published"`
	State           json.RawMessage   `json:"state,omitempty"`
	Tweak           *TweakSchema      `json:"tweak,omitempty"`
	StateVersion    int64             `json:"stateVersion,omitempty"`
	DirtyForModel   bool              `json:"dirtyForModel,omitempty"`
	UpdatedAt       time.Time         `json:"updatedAt"`
}

// StateChangeSummary 描述单条待下轮用户消息注入给模型的 plume.state 变更摘要。
type StateChangeSummary struct {
	SnapshotID string          `json:"snapshotId"`
	Title      string          `json:"title"`
	State      json.RawMessage `json:"state"`
	Version    int64           `json:"version"`
}

type persistedSessionFile struct {
	SessionID string      `json:"sessionId"`
	Snapshots []*Snapshot `json:"snapshots"`
}

// Store 维护全会话交互网页快照与 16KB 持久化状态，并在会话删除时级联清理内存与磁盘数据。
type Store struct {
	mu       sync.RWMutex
	dataDir  string
	dir      string
	byID     map[string]*Snapshot
	bySess   map[string][]string
	onChange func(sessionID, snapshotID string)
}

// NewStore 创建绑定指定 dataDir 的交互网页存储（落盘在 <dataDir>/plugins-data/plume.preview/sessions/）。
func NewStore(dataDir string) *Store {
	dir := ""
	cleanDataDir := strings.TrimSpace(dataDir)
	if cleanDataDir != "" {
		dir = filepath.Join(cleanDataDir, "plugins-data", PluginID, "sessions")
	}
	s := &Store{
		dataDir: cleanDataDir,
		dir:     dir,
		byID:    map[string]*Snapshot{},
		bySess:  map[string][]string{},
	}
	s.loadAllFromDisk()
	return s
}

// SetOnChange 注册快照或状态变更监听回调。
func (s *Store) SetOnChange(fn func(sessionID, snapshotID string)) {
	s.mu.Lock()
	s.onChange = fn
	s.mu.Unlock()
}

// Upsert 保存或更新一条快照记录，保证 ID 合法、不跨会话劫持、plume.state 合法且 ≤16KB 并落盘对应会话文件。
func (s *Store) Upsert(snap Snapshot) (Snapshot, error) {
	snap.ID = strings.TrimSpace(snap.ID)
	if snap.ID == "" {
		snap.ID = newSnapshotID()
	} else if err := ValidateSnapshotID(snap.ID); err != nil {
		return Snapshot{}, err
	}
	if strings.TrimSpace(snap.SessionID) == "" {
		snap.SessionID = "_default"
	}
	if strings.TrimSpace(snap.Title) == "" {
		snap.Title = "Interactive Preview"
	}
	normState, err := ValidateStateJSON(snap.State)
	if err != nil {
		return Snapshot{}, err
	}
	snap.State = normState
	snap.UpdatedAt = time.Now().UTC()

	cp := cloneSnapshot(&snap)

	s.mu.Lock()
	if existing := s.byID[cp.ID]; existing != nil && existing.SessionID != cp.SessionID {
		s.mu.Unlock()
		return Snapshot{}, ErrSnapshotNotFound
	}
	s.byID[cp.ID] = cp
	ids := s.bySess[cp.SessionID]
	if !slices.Contains(ids, cp.ID) {
		s.bySess[cp.SessionID] = append(ids, cp.ID)
	}
	err = s.persistSessionLocked(cp.SessionID)
	cb := s.onChange
	s.mu.Unlock()

	if cb != nil {
		cb(cp.SessionID, cp.ID)
	}
	return *cloneSnapshot(cp), err
}

// Get 按快照 ID 返回副本。
func (s *Store) Get(id string) (Snapshot, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	snap, ok := s.byID[strings.TrimSpace(id)]
	if !ok || snap == nil {
		return Snapshot{}, false
	}
	return *cloneSnapshot(snap), true
}

// ListForSession 返回指定会话的全部快照列表。
func (s *Store) ListForSession(sessionID string) []Snapshot {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = "_default"
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	ids := s.bySess[sid]
	out := make([]Snapshot, 0, len(ids))
	for _, id := range ids {
		if snap := s.byID[id]; snap != nil {
			out = append(out, *cloneSnapshot(snap))
		}
	}
	return out
}

// UpdateState 校验并持久化快照的 plume.state（≤16KB JSON），标记 DirtyForModel 以便下轮人发消息自动注入。
func (s *Store) UpdateState(id string, raw json.RawMessage, markDirty bool) (Snapshot, error) {
	norm, err := ValidateStateJSON(raw)
	if err != nil {
		return Snapshot{}, err
	}
	s.mu.Lock()
	snap := s.byID[strings.TrimSpace(id)]
	if snap == nil {
		s.mu.Unlock()
		return Snapshot{}, ErrSnapshotNotFound
	}
	if !bytes.Equal(snap.State, norm) {
		snap.State = norm
		snap.StateVersion++
		if markDirty {
			snap.DirtyForModel = true
		}
		snap.UpdatedAt = time.Now().UTC()
	}
	sid := snap.SessionID
	persistErr := s.persistSessionLocked(sid)
	out := *cloneSnapshot(snap)
	cb := s.onChange
	s.mu.Unlock()
	if cb != nil {
		cb(sid, out.ID)
	}
	return out, persistErr
}

// UpdateTweak 校验并保存快照的 plume.tweak 旋钮栏定义（12×12×12 限额）。
func (s *Store) UpdateTweak(id string, schema TweakSchema) (Snapshot, error) {
	valid, err := ValidateTweakSchema(schema)
	if err != nil {
		return Snapshot{}, err
	}
	s.mu.Lock()
	snap := s.byID[strings.TrimSpace(id)]
	if snap == nil {
		s.mu.Unlock()
		return Snapshot{}, ErrSnapshotNotFound
	}
	snap.Tweak = &valid
	snap.UpdatedAt = time.Now().UTC()
	sid := snap.SessionID
	persistErr := s.persistSessionLocked(sid)
	out := *cloneSnapshot(snap)
	cb := s.onChange
	s.mu.Unlock()
	if cb != nil {
		cb(sid, out.ID)
	}
	return out, persistErr
}

// DrainDirtyStates 原子取出并清空指定会话中待注入模型的 plume.state 变更列表。
func (s *Store) DrainDirtyStates(sessionID string) []StateChangeSummary {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return nil
	}
	s.mu.Lock()
	ids := s.bySess[sid]
	var changes []StateChangeSummary
	for _, id := range ids {
		snap := s.byID[id]
		if snap == nil || !snap.DirtyForModel {
			continue
		}
		changes = append(changes, StateChangeSummary{
			SnapshotID: snap.ID,
			Title:      snap.Title,
			State:      append(json.RawMessage(nil), snap.State...),
			Version:    snap.StateVersion,
		})
		snap.DirtyForModel = false
	}
	if len(changes) > 0 {
		_ = s.persistSessionLocked(sid)
	}
	s.mu.Unlock()
	return changes
}

// DeleteSession 级联清理指定会话的全部快照、状态与磁盘持久化文件。
func (s *Store) DeleteSession(sessionID string) error {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return nil
	}
	s.mu.Lock()
	ids := s.bySess[sid]
	delete(s.bySess, sid)
	for _, id := range ids {
		delete(s.byID, id)
	}
	path := s.sessionFilePath(sid)
	s.mu.Unlock()
	if path != "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// ResolveEntryHTML 读取快照入口 HTML 内容（支持 html/files/本地单 .html 现读盘）。
func (s *Store) ResolveEntryHTML(snap Snapshot) (string, error) {
	switch snap.SourceKind {
	case SourceHTML:
		return snap.HTML, nil
	case SourceFiles:
		for _, name := range []string{"index.html", "index.htm"} {
			if body, ok := snap.Files[name]; ok {
				return body, nil
			}
		}
		for name, body := range snap.Files {
			lower := strings.ToLower(name)
			if strings.HasSuffix(lower, ".html") || strings.HasSuffix(lower, ".htm") {
				return body, nil
			}
		}
		return "", ErrInvalidSource
	case SourceLocalPath:
		if strings.TrimSpace(snap.LocalPath) == "" {
			return "", ErrLocalHTMLRejected
		}
		raw, err := RevalidateLocalHTMLFile(snap.LocalPath, s.dataDir, snap.AllowedRoots)
		if err != nil {
			return "", err
		}
		return string(raw), nil
	default:
		return "", ErrInvalidSource
	}
}
