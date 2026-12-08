// dirty_tracker.go 提供 UI 主线程无锁的规范化工作区脏路径追踪器，用于撤回或切换分支后精准通知外部引擎并仅在回合受理成功后消标。
package workflow

import (
	"path/filepath"
	"slices"
	"strings"

	"plume/internal/core/workspace"
)

// MaxDirtyPathsPerCWD 为单个规范化工作区允许保留的最大脏文件路径条数，超出时淘汰最旧条目防止无限增长。
const MaxDirtyPathsPerCWD = 256

// WorkspaceDirtyTracker 在 UI 主线程无锁维护按规范化 CWD 分组的脏文件路径集合。
// 仅在外部引擎回合成功启动受理后通过 ConsumeIfAccepted 按启动前快照消标，
// 若回合启动期间同 CWD 新增了脏路径，消标操作会完整保留新增路径。
type WorkspaceDirtyTracker struct {
	byCanonicalCWD map[string][]string
	maxPerCWD      int
}

// NewWorkspaceDirtyTracker 创建默认上限（MaxDirtyPathsPerCWD）的主线程无锁工作区脏路径追踪器。
func NewWorkspaceDirtyTracker() *WorkspaceDirtyTracker {
	return NewWorkspaceDirtyTrackerWithLimit(MaxDirtyPathsPerCWD)
}

// NewWorkspaceDirtyTrackerWithLimit 创建指定单工作区容量上限的脏路径追踪器；limit<=0 时回退默认值。
func NewWorkspaceDirtyTrackerWithLimit(limit int) *WorkspaceDirtyTracker {
	if limit <= 0 {
		limit = MaxDirtyPathsPerCWD
	}
	return &WorkspaceDirtyTracker{
		byCanonicalCWD: map[string][]string{},
		maxPerCWD:      limit,
	}
}

func (t *WorkspaceDirtyTracker) limit() int {
	if t == nil || t.maxPerCWD <= 0 {
		return MaxDirtyPathsPerCWD
	}
	return t.maxPerCWD
}

func canonicalDirtyCWD(cwd string) string {
	trimmed := strings.TrimSpace(cwd)
	if trimmed == "" {
		return ""
	}
	return workspace.Canonical(trimmed)
}

func normalizeDirtyPath(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	cleaned := filepath.Clean(trimmed)
	if cleaned == "" || cleaned == "." {
		return ""
	}
	return cleaned
}

// MarkDirty 为指定工作区记录一批受撤回或分支切换影响的脏文件路径（按规范化 CWD 归并、去重保序并受容量上限约束）。
func (t *WorkspaceDirtyTracker) MarkDirty(cwd string, paths ...string) {
	if t == nil || len(paths) == 0 {
		return
	}
	key := canonicalDirtyCWD(cwd)
	if key == "" {
		return
	}
	if t.byCanonicalCWD == nil {
		t.byCanonicalCWD = map[string][]string{}
	}
	cur := t.byCanonicalCWD[key]
	seen := make(map[string]struct{}, len(cur)+len(paths))
	for _, existing := range cur {
		seen[existing] = struct{}{}
	}
	added := false
	for _, raw := range paths {
		p := normalizeDirtyPath(raw)
		if p == "" {
			continue
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		cur = append(cur, p)
		added = true
	}
	if !added {
		return
	}
	if lim := t.limit(); len(cur) > lim {
		// 仅保留最新的 lim 条记录并拷贝到新切片，避免旧底层数组滞留内存。
		cur = append([]string(nil), cur[len(cur)-lim:]...)
	}
	t.byCanonicalCWD[key] = cur
}

// PeekDirty 返回指定工作区当前待同步的脏文件路径快照副本（不消标）；无脏路径时返回 nil。
func (t *WorkspaceDirtyTracker) PeekDirty(cwd string) []string {
	if t == nil || len(t.byCanonicalCWD) == 0 {
		return nil
	}
	key := canonicalDirtyCWD(cwd)
	if key == "" {
		return nil
	}
	cur := t.byCanonicalCWD[key]
	if len(cur) == 0 {
		return nil
	}
	return slices.Clone(cur)
}

// HasDirty 报告指定工作区当前是否存在尚未被外部引擎受理消标的脏文件路径。
func (t *WorkspaceDirtyTracker) HasDirty(cwd string) bool {
	if t == nil || len(t.byCanonicalCWD) == 0 {
		return false
	}
	key := canonicalDirtyCWD(cwd)
	if key == "" {
		return false
	}
	return len(t.byCanonicalCWD[key]) > 0
}

// ConsumeIfAccepted 仅在外部引擎回合成功启动受理后按启动前快照精准消标，
// 完整保留回合启动期间同工作区新加入的脏路径。返回是否至少消除了 1 条记录。
func (t *WorkspaceDirtyTracker) ConsumeIfAccepted(cwd string, snapshot []string) bool {
	if t == nil || len(t.byCanonicalCWD) == 0 || len(snapshot) == 0 {
		return false
	}
	key := canonicalDirtyCWD(cwd)
	if key == "" {
		return false
	}
	cur := t.byCanonicalCWD[key]
	if len(cur) == 0 {
		return false
	}
	acked := make(map[string]struct{}, len(snapshot))
	for _, raw := range snapshot {
		if p := normalizeDirtyPath(raw); p != "" {
			acked[p] = struct{}{}
		}
	}
	if len(acked) == 0 {
		return false
	}
	remaining := make([]string, 0, len(cur))
	removed := false
	for _, p := range cur {
		if _, ok := acked[p]; ok {
			removed = true
			continue
		}
		remaining = append(remaining, p)
	}
	if !removed {
		return false
	}
	if len(remaining) == 0 {
		delete(t.byCanonicalCWD, key)
	} else {
		t.byCanonicalCWD[key] = remaining
	}
	return true
}

// Clear 清除指定规范化工作区的全部待同步脏路径记录。
func (t *WorkspaceDirtyTracker) Clear(cwd string) {
	if t == nil || len(t.byCanonicalCWD) == 0 {
		return
	}
	key := canonicalDirtyCWD(cwd)
	if key == "" {
		return
	}
	delete(t.byCanonicalCWD, key)
}

// ClearAll 清空所有工作区的脏路径记录。
func (t *WorkspaceDirtyTracker) ClearAll() {
	if t == nil || len(t.byCanonicalCWD) == 0 {
		return
	}
	clear(t.byCanonicalCWD)
}

// Len 返回当前存在待同步脏路径的规范化工作区数量。
func (t *WorkspaceDirtyTracker) Len() int {
	if t == nil {
		return 0
	}
	return len(t.byCanonicalCWD)
}
