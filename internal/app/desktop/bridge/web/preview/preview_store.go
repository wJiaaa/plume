// preview_store.go 实现无锁交互网页快照存储 PreviewStore，
// 保持与 plugins-data/plume.preview/sessions/<sessionID>.json 的无损持久化兼容。
package preview

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	webpage "plume/internal/app/desktop/bridge/web/page"
	"plume/internal/app/desktop/bridge/web/preview/pagekit"
	"plume/internal/infra/storage/jsonstore"
)

type persistedPreviewSessionFile struct {
	SessionID string             `json:"sessionId"`
	Snapshots []*PreviewSnapshot `json:"snapshots"`
}

type previewStoreState struct {
	byID   map[string]*PreviewSnapshot
	bySess map[string][]string
}

func newPreviewStoreState() *previewStoreState {
	return &previewStoreState{byID: map[string]*PreviewSnapshot{}, bySess: map[string][]string{}}
}

func (s *previewStoreState) clone() *previewStoreState {
	out := &previewStoreState{
		byID:   maps.Clone(s.byID),
		bySess: make(map[string][]string, len(s.bySess)),
	}
	if out.byID == nil {
		out.byID = map[string]*PreviewSnapshot{}
	}
	for k, ids := range s.bySess {
		out.bySess[k] = append([]string(nil), ids...)
	}
	return out
}

// PreviewStore 无互斥锁维护全会话交互网页快照与 16 KiB 状态，按会话原子落盘。
type PreviewStore struct {
	dataDir  string
	dir      string
	st       atomic.Pointer[previewStoreState]
	ioSem    chan struct{}
	onChange atomic.Pointer[func(sessionID, snapshotID string)]
}

// NewPreviewStore 创建绑定指定 dataDir 的交互网页存储。
func NewPreviewStore(dataDir string) *PreviewStore {
	dir := ""
	cleanDataDir := strings.TrimSpace(dataDir)
	if cleanDataDir != "" {
		dir = filepath.Join(cleanDataDir, "plugins-data", PreviewPluginID, "sessions")
	}
	s := &PreviewStore{dataDir: cleanDataDir, dir: dir, ioSem: make(chan struct{}, 1)}
	initSt := newPreviewStoreState()
	s.loadAllFromDisk(initSt)
	s.st.Store(initSt)
	return s
}

// SetOnChange 注册快照或状态变更监听回调。
func (s *PreviewStore) SetOnChange(fn func(sessionID, snapshotID string)) {
	if s == nil {
		return
	}
	if fn == nil {
		s.onChange.Store(nil)
		return
	}
	cp := fn
	s.onChange.Store(&cp)
}

func (s *PreviewStore) notifyChange(sid, id string) {
	if ptr := s.onChange.Load(); ptr != nil && *ptr != nil {
		(*ptr)(sid, id)
	}
}

func (s *PreviewStore) loadState() *previewStoreState {
	if cur := s.st.Load(); cur != nil {
		return cur
	}
	return newPreviewStoreState()
}

func (s *PreviewStore) mutate(fn func(next *previewStoreState) bool) {
	for {
		cur := s.st.Load()
		base := newPreviewStoreState()
		if cur != nil {
			base = cur.clone()
		}
		if !fn(base) {
			return
		}
		if s.st.CompareAndSwap(cur, base) {
			return
		}
	}
}

// Upsert 保存或更新一条快照记录，防跨会话劫持并原子落盘对应会话文件。
func (s *PreviewStore) Upsert(snap PreviewSnapshot) (PreviewSnapshot, error) {
	snap.ID = strings.TrimSpace(snap.ID)
	if snap.ID == "" {
		snap.ID = newSnapshotID()
	} else if err := ValidateSnapshotID(snap.ID); err != nil {
		return PreviewSnapshot{}, err
	}
	snap.SessionID = webpage.NormalizeSessionID(snap.SessionID)
	if strings.TrimSpace(snap.Title) == "" {
		snap.Title = "Interactive Preview"
	}
	normState, err := ValidateStateJSON(snap.State)
	if err != nil {
		return PreviewSnapshot{}, err
	}
	snap.State = normState
	snap.UpdatedAt = time.Now().UTC()
	cp := clonePreviewSnapshot(&snap)

	conflict := false
	s.mutate(func(next *previewStoreState) bool {
		conflict = false
		if existing := next.byID[cp.ID]; existing != nil && existing.SessionID != cp.SessionID {
			conflict = true
			return false
		}
		next.byID[cp.ID] = cp
		if !slices.Contains(next.bySess[cp.SessionID], cp.ID) {
			next.bySess[cp.SessionID] = append(next.bySess[cp.SessionID], cp.ID)
		}
		return true
	})
	if conflict {
		return PreviewSnapshot{}, ErrSnapshotNotFound
	}
	persistErr := s.persistSession(cp.SessionID)
	s.notifyChange(cp.SessionID, cp.ID)
	return *clonePreviewSnapshot(cp), persistErr
}

// Get 按快照 ID 返回深拷贝副本。
func (s *PreviewStore) Get(id string) (PreviewSnapshot, bool) {
	snap, ok := s.loadState().byID[strings.TrimSpace(id)]
	if !ok || snap == nil {
		return PreviewSnapshot{}, false
	}
	return *clonePreviewSnapshot(snap), true
}

// ListForSession 返回指定会话的全部快照列表副本。
func (s *PreviewStore) ListForSession(sessionID string) []PreviewSnapshot {
	sid := webpage.NormalizeSessionID(sessionID)
	st := s.loadState()
	ids := st.bySess[sid]
	out := make([]PreviewSnapshot, 0, len(ids))
	for _, id := range ids {
		if snap := st.byID[id]; snap != nil {
			out = append(out, *clonePreviewSnapshot(snap))
		}
	}
	return out
}

// UpdateState 校验并持久化快照的 plume.state（<=16 KiB JSON），可选标记 DirtyForModel。
func (s *PreviewStore) UpdateState(id string, raw json.RawMessage, markDirty bool) (PreviewSnapshot, error) {
	norm, err := ValidateStateJSON(raw)
	if err != nil {
		return PreviewSnapshot{}, err
	}
	return s.updateSnapshotByID(id, func(cp *PreviewSnapshot) {
		if !bytes.Equal(cp.State, norm) {
			cp.State = norm
			cp.StateVersion++
			if markDirty {
				cp.DirtyForModel = true
			}
			cp.UpdatedAt = time.Now().UTC()
		}
	})
}

// UpdateTweak 校验并保存快照的 plume.tweak 旋钮栏定义。
func (s *PreviewStore) UpdateTweak(id string, schema TweakSchema) (PreviewSnapshot, error) {
	valid, err := ValidateTweakSchema(schema)
	if err != nil {
		return PreviewSnapshot{}, err
	}
	return s.updateSnapshotByID(id, func(cp *PreviewSnapshot) {
		v := valid
		cp.Tweak = &v
		cp.UpdatedAt = time.Now().UTC()
	})
}

// RecordCheckResult 按 ID 原地合并离屏预检结果，绝不覆盖预检期间由 /__plume_bridge 写入的 Tweak 与 State。
func (s *PreviewStore) RecordCheckResult(id string, checkedOK bool, checkErrs []string, height int) (PreviewSnapshot, error) {
	return s.updateSnapshotByID(id, func(cp *PreviewSnapshot) {
		cp.Checked = true
		cp.CheckedOK = checkedOK
		cp.LastCheckErrors = append([]string(nil), checkErrs...)
		if fit := pagekit.InlineHeight(height); fit > 0 {
			cp.Height = fit
		}
		cp.UpdatedAt = time.Now().UTC()
	})
}

func (s *PreviewStore) updateSnapshotByID(id string, edit func(cp *PreviewSnapshot)) (PreviewSnapshot, error) {
	targetID := strings.TrimSpace(id)
	var (
		found bool
		out   PreviewSnapshot
	)
	s.mutate(func(next *previewStoreState) bool {
		found = false
		existing := next.byID[targetID]
		if existing == nil {
			return false
		}
		found = true
		cp := clonePreviewSnapshot(existing)
		edit(cp)
		next.byID[targetID] = cp
		out = *clonePreviewSnapshot(cp)
		return true
	})
	if !found {
		return PreviewSnapshot{}, ErrSnapshotNotFound
	}
	persistErr := s.persistSession(out.SessionID)
	s.notifyChange(out.SessionID, out.ID)
	return out, persistErr
}

// DrainDirtyStates 原子取出并清空指定会话中待注入模型的 plume.state 变更列表。
func (s *PreviewStore) DrainDirtyStates(sessionID string) []PreviewStateChangeSummary {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return nil
	}
	var changes []PreviewStateChangeSummary
	s.mutate(func(next *previewStoreState) bool {
		changes = changes[:0]
		for _, id := range next.bySess[sid] {
			snap := next.byID[id]
			if snap == nil || !snap.DirtyForModel {
				continue
			}
			changes = append(changes, PreviewStateChangeSummary{
				SnapshotID: snap.ID,
				Title:      snap.Title,
				State:      append(json.RawMessage(nil), snap.State...),
				Version:    snap.StateVersion,
			})
			cp := clonePreviewSnapshot(snap)
			cp.DirtyForModel = false
			next.byID[id] = cp
		}
		return len(changes) > 0
	})
	if len(changes) > 0 {
		if err := s.persistSession(sid); err != nil {
			log.Printf("plume: preview persist drained state (session=%q) failed: %v", sid, err)
			// 因为状态落盘失败不应阻断发消息主链路，所以继续返回已抽出的变更并仅对未推进版本的快照回滚脏标记，
			// 使磁盘与内存脏态保持一致并在下轮重试；并发推进到更高 StateVersion 的快照保留其新状态不被误回滚。
			s.rollbackDrainedDirtyStates(changes)
		}
	}
	return changes
}

func (s *PreviewStore) rollbackDrainedDirtyStates(changes []PreviewStateChangeSummary) {
	s.mutate(func(next *previewStoreState) bool {
		rolledBack := false
		for _, ch := range changes {
			snap := next.byID[ch.SnapshotID]
			if snap == nil || snap.StateVersion != ch.Version || snap.DirtyForModel {
				continue
			}
			cp := clonePreviewSnapshot(snap)
			cp.DirtyForModel = true
			next.byID[ch.SnapshotID] = cp
			rolledBack = true
		}
		return rolledBack
	})
}

// DeleteSession 级联清理指定会话的全部快照内存索引与磁盘文件。
func (s *PreviewStore) DeleteSession(sessionID string) error {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return nil
	}
	s.mutate(func(next *previewStoreState) bool {
		ids, ok := next.bySess[sid]
		if !ok {
			return false
		}
		delete(next.bySess, sid)
		for _, id := range ids {
			delete(next.byID, id)
		}
		return true
	})
	path := s.sessionFilePath(sid)
	if path == "" {
		return nil
	}
	s.ioSem <- struct{}{}
	defer func() { <-s.ioSem }()
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// ResolveEntryHTML 读取快照入口 HTML 内容（支持 html/files/本地单 .html 现读盘与 TOCTOU 复核）。
func (s *PreviewStore) ResolveEntryHTML(snap PreviewSnapshot) (string, error) {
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
			return "", webpage.ErrLocalHTMLRejected
		}
		raw, err := webpage.RevalidateLocalHTMLFile(snap.LocalPath, s.dataDir, snap.AllowedRoots)
		if err != nil {
			return "", err
		}
		return string(raw), nil
	default:
		return "", ErrInvalidSource
	}
}

func (s *PreviewStore) sessionFilePath(sid string) string {
	if s.dir == "" || sid == "" {
		return ""
	}
	safe := strings.NewReplacer("/", "_", "\\", "_", "..", "_").Replace(sid)
	return filepath.Join(s.dir, safe+".json")
}

func (s *PreviewStore) persistSession(sid string) error {
	path := s.sessionFilePath(sid)
	if path == "" {
		return nil
	}
	s.ioSem <- struct{}{}
	defer func() { <-s.ioSem }()
	st := s.loadState()
	ids := st.bySess[sid]
	payload := persistedPreviewSessionFile{
		SessionID: sid,
		Snapshots: make([]*PreviewSnapshot, 0, len(ids)),
	}
	for _, id := range ids {
		if snap := st.byID[id]; snap != nil {
			payload.Snapshots = append(payload.Snapshots, clonePreviewSnapshot(snap))
		}
	}
	return jsonstore.New(jsonstore.Options[persistedPreviewSessionFile]{Path: path, Indent: true}).Save(payload)
}

func (s *PreviewStore) loadAllFromDisk(dst *previewStoreState) {
	if s.dir == "" {
		return
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(s.dir, ent.Name()))
		if err != nil {
			continue
		}
		var file persistedPreviewSessionFile
		if json.Unmarshal(raw, &file) != nil {
			continue
		}
		for _, snap := range file.Snapshots {
			if snap == nil || snap.ID == "" {
				continue
			}
			if norm, vErr := ValidateStateJSON(snap.State); vErr == nil {
				snap.State = norm
			}
			cp := clonePreviewSnapshot(snap)
			dst.byID[cp.ID] = cp
			dst.bySess[cp.SessionID] = append(dst.bySess[cp.SessionID], cp.ID)
		}
	}
}

func clonePreviewSnapshot(src *PreviewSnapshot) *PreviewSnapshot {
	if src == nil {
		return nil
	}
	cp := *src
	if len(src.Files) > 0 {
		cp.Files = maps.Clone(src.Files)
	}
	if len(src.AllowedRoots) > 0 {
		cp.AllowedRoots = append([]string(nil), src.AllowedRoots...)
	}
	if len(src.LastCheckErrors) > 0 {
		cp.LastCheckErrors = append([]string(nil), src.LastCheckErrors...)
	}
	if len(src.State) > 0 {
		cp.State = append(json.RawMessage(nil), src.State...)
	}
	if src.Tweak != nil {
		t := TweakSchema{Groups: make([]TweakGroup, len(src.Tweak.Groups))}
		for i, g := range src.Tweak.Groups {
			ng := g
			ng.Controls = make([]TweakControl, len(g.Controls))
			for j, c := range g.Controls {
				nc := c
				if len(c.Options) > 0 {
					nc.Options = append([]TweakOption(nil), c.Options...)
				}
				ng.Controls[j] = nc
			}
			t.Groups[i] = ng
		}
		cp.Tweak = &t
	}
	return &cp
}

func newSnapshotID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "prv-" + hex.EncodeToString(b[:])
}
