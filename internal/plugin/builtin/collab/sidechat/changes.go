// changes.go 追踪侧边聊天子会话的净文件变动并生成主会话 <side-chat-changes> 提示块，支持回退截断后强制重发提醒。
package sidechat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"plume/internal/core/session"
)

type sideChangeState struct {
	MaxSeq int
	Paths  []string
	Sig    string
}

type parentNotifiedState struct {
	BySide     map[string]sideChangeState
	ForceAlert bool
	ForcePaths []string
}

// ChangeTracker 追踪某主会话下全部侧边聊天子会话的净文件改动，生成 <side-chat-changes> 提示块。
// 同一批改动仅向主会话提醒一次；若已提醒过的侧边聊天随后发生撤回/编辑截断，下次必须重发一次提醒主会话重读。
type ChangeTracker struct {
	mu       sync.Mutex
	notified map[string]*parentNotifiedState
}

// NewChangeTracker 创建线程安全的侧边聊天净文件变动追踪器。
func NewChangeTracker() *ChangeTracker {
	return &ChangeTracker{notified: map[string]*parentNotifiedState{}}
}

// OnSideTruncated 在侧边聊天子会话发生撤回/编辑截断时显式标记需向主会话重发一次重读提醒。
func (t *ChangeTracker) OnSideTruncated(parentID, sideID string) {
	if t == nil {
		return
	}
	pid := strings.TrimSpace(parentID)
	sid := strings.TrimSpace(sideID)
	if pid == "" || sid == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.notified[pid]
	if st == nil {
		return
	}
	if prev, ok := st.BySide[sid]; ok && len(prev.Paths) > 0 {
		st.ForceAlert = true
		st.ForcePaths = mergeUniqueStrings(st.ForcePaths, prev.Paths)
	}
}

// ForgetSession 清理与指定父会话或侧边子会话关联的变动提醒缓存。
func (t *ChangeTracker) ForgetSession(sessionID string) {
	if t == nil {
		return
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.notified, sid)
	for _, st := range t.notified {
		if st != nil {
			delete(st.BySide, sid)
		}
	}
}

// BuildParentNotice 计算主会话本轮是否需要注入 <side-chat-changes> 提醒块；无新改动且无回退时返回空串。
func (t *ChangeTracker) BuildParentNotice(ctx context.Context, store *session.Store, parentID string) string {
	if t == nil || store == nil || strings.TrimSpace(parentID) == "" {
		return ""
	}
	children, err := store.ListChildren(ctx, parentID)
	if err != nil {
		return ""
	}
	current := map[string]sideChangeState{}
	for _, ch := range children {
		if ch.Owner != OwnerID {
			continue
		}
		recs, rErr := store.Records(ctx, ch.ID)
		if rErr != nil {
			continue
		}
		current[ch.ID] = collectSideFileChanges(recs)
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.notified[parentID]
	if st == nil {
		st = &parentNotifiedState{BySide: map[string]sideChangeState{}}
		t.notified[parentID] = st
	}

	var newPaths []string
	var revertedPaths []string
	rewound := st.ForceAlert
	if len(st.ForcePaths) > 0 {
		revertedPaths = mergeUniqueStrings(revertedPaths, st.ForcePaths)
	}

	for sideID, cur := range current {
		prev, existed := st.BySide[sideID]
		if !existed {
			if len(cur.Paths) > 0 {
				newPaths = mergeUniqueStrings(newPaths, cur.Paths)
			}
			continue
		}
		if cur.Sig == prev.Sig {
			continue
		}
		// 若历史 seq 回退或既有已通知路径消失，判定侧边聊天被撤回/编辑截断，强制触发一次重读提醒。
		if cur.MaxSeq < prev.MaxSeq || hasMissingPath(prev.Paths, cur.Paths) {
			rewound = true
			revertedPaths = mergeUniqueStrings(revertedPaths, prev.Paths)
			newPaths = mergeUniqueStrings(newPaths, cur.Paths)
		} else if len(cur.Paths) > 0 {
			newPaths = mergeUniqueStrings(newPaths, cur.Paths)
		}
	}
	for sideID, prev := range st.BySide {
		if _, alive := current[sideID]; !alive && len(prev.Paths) > 0 {
			rewound = true
			revertedPaths = mergeUniqueStrings(revertedPaths, prev.Paths)
		}
	}

	st.BySide = current
	st.ForceAlert = false
	st.ForcePaths = nil

	if len(newPaths) == 0 && !rewound {
		return ""
	}
	return formatSideChatChangesBlock(newPaths, revertedPaths, rewound)
}

func collectSideFileChanges(records []session.Record) sideChangeState {
	maxSeq := -1
	pathSet := map[string]struct{}{}
	h := sha256.New()
	for _, r := range records {
		if r.Seq > maxSeq {
			maxSeq = r.Seq
		}
		for _, tr := range r.Message.ToolResults() {
			if tr.IsError || tr.Status == "stopped" || tr.Status == "denied" {
				continue
			}
			var found []string
			if tr.Changes != nil {
				for _, p := range tr.Changes.Paths {
					if clean := cleanChangePath(p); clean != "" {
						found = append(found, clean)
					}
				}
			}
			if clean := cleanChangePath(tr.DiffPath); clean != "" {
				found = append(found, clean)
			}
			if len(found) == 0 {
				continue
			}
			sort.Strings(found)
			for _, p := range found {
				pathSet[p] = struct{}{}
				_, _ = fmt.Fprintf(h, "%d|%s|%s\n", r.Seq, tr.ToolUseID, p)
			}
		}
	}
	paths := make([]string, 0, len(pathSet))
	for p := range pathSet {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	sig := ""
	if len(paths) > 0 {
		sig = hex.EncodeToString(h.Sum(nil))[:16]
	}
	return sideChangeState{MaxSeq: maxSeq, Paths: paths, Sig: sig}
}

func formatSideChatChangesBlock(newPaths, revertedPaths []string, rewound bool) string {
	var b strings.Builder
	b.WriteString("<side-chat-changes>\n")
	if rewound {
		b.WriteString("A side-chat conversation whose file edits were previously reported has been reverted or truncated. Re-read affected files from disk before assuming their current state.\n")
		if len(revertedPaths) > 0 {
			b.WriteString("Previously reported files to re-verify:\n")
			for _, p := range revertedPaths {
				b.WriteString("- " + p + "\n")
			}
		}
	}
	if len(newPaths) > 0 {
		b.WriteString("A side-chat conversation modified these workspace files. Re-read them before making further edits:\n")
		for _, p := range newPaths {
			b.WriteString("- " + p + "\n")
		}
	}
	b.WriteString("</side-chat-changes>")
	return b.String()
}

func cleanChangePath(raw string) string {
	t := strings.TrimSpace(raw)
	if t == "" {
		return ""
	}
	return filepath.ToSlash(filepath.Clean(t))
}

func hasMissingPath(prev, cur []string) bool {
	if len(prev) == 0 {
		return false
	}
	set := make(map[string]struct{}, len(cur))
	for _, p := range cur {
		set[p] = struct{}{}
	}
	for _, p := range prev {
		if _, ok := set[p]; !ok {
			return true
		}
	}
	return false
}

func mergeUniqueStrings(a, b []string) []string {
	set := make(map[string]struct{}, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, s := range a {
		if s == "" {
			continue
		}
		if _, ok := set[s]; !ok {
			set[s] = struct{}{}
			out = append(out, s)
		}
	}
	for _, s := range b {
		if s == "" {
			continue
		}
		if _, ok := set[s]; !ok {
			set[s] = struct{}{}
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}
