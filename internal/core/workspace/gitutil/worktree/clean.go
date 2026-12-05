// clean.go 实现闲置干净工作树自动清理（保留分支）、启动孤儿记录清理以及设置页管理清单查询。
package worktree

import (
	"cmp"
	"context"
	"os"
	"slices"
	"time"

	"plume/internal/core/workspace/gitutil"
)

// CleanResult 描述一次自动/手动清理闲置工作树目录的执行结果。
type CleanResult struct {
	CleanedSessionIDs []string
	SkippedDirty      int
	SkippedActive     int
}

// ManagedWorktree 描述设置页展示的单条受管工作树状态快照。
type ManagedWorktree struct {
	SessionID string
	Record    SessionRecord
	Probe     ProbeStatus
	Active    bool // 对应会话是否处于未归档活跃态
}

// AutoClean 按配置自动清理超出 KeepLimit 的干净且无未归档对话占用的工作树目录（保留分支）。
// 当 ignoreAutoCleanFlag 为 true 时表示手动「立即清理」，会回收所有符合条件的闲置干净目录（不留余量）。
func (e *Engine) AutoClean(ctx context.Context, activeSessionIDs map[string]bool, ignoreAutoCleanFlag bool) (CleanResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cfg, err := e.store.LoadConfig()
	if err != nil {
		return CleanResult{}, err
	}
	if !ignoreAutoCleanFlag && !cfg.AutoClean {
		return CleanResult{}, nil
	}
	all, err := e.store.LoadSessions()
	if err != nil {
		return CleanResult{}, err
	}

	type candidate struct {
		sid string
		rec SessionRecord
	}
	var candidates []candidate
	var res CleanResult
	totalCleanCheckedOut := 0

	for sid, rec := range all {
		if !rec.HasActiveWorktree() || rec.Detached {
			continue
		}
		st := ProbeSession(ctx, rec)
		if !st.Exists {
			continue
		}
		if st.Dirty || st.Conflicted {
			res.SkippedDirty++
			continue
		}
		totalCleanCheckedOut++
		if activeSessionIDs[sid] {
			res.SkippedActive++
			continue
		}
		candidates = append(candidates, candidate{sid: sid, rec: rec})
	}

	if len(candidates) == 0 {
		return res, nil
	}

	// 按最近更新时间升序排列，优先回收最久未使用的干净工作树目录。
	slices.SortStableFunc(candidates, func(a, b candidate) int {
		return cmp.Or(
			cmp.Compare(a.rec.UpdatedAt, b.rec.UpdatedAt),
			cmp.Compare(a.rec.CreatedAt, b.rec.CreatedAt),
			cmp.Compare(a.sid, b.sid),
		)
	})

	toClean := len(candidates)
	if !ignoreAutoCleanFlag {
		excess := totalCleanCheckedOut - cfg.KeepLimit
		if excess <= 0 {
			return res, nil
		}
		if excess < toClean {
			toClean = excess
		}
	}

	changed := false
	now := time.Now().Unix()
	for i := 0; i < toClean; i++ {
		item := candidates[i]
		repoAnchor := item.rec.RepoRoot
		if repoAnchor == "" || !dirExists(repoAnchor) {
			repoAnchor = item.rec.Root
		}
		if _, err := runGit(ctx, repoAnchor, "worktree", "remove", item.rec.Root); err != nil {
			continue
		}
		_, _ = runGit(ctx, repoAnchor, "worktree", "prune")
		gitutil.InvalidateCommonDirCache(repoAnchor, item.rec.Root, item.rec.CWD)
		// 仅收回目录，严格保留分支供日后找回。
		item.rec.Detached = true
		item.rec.UpdatedAt = now
		all[item.sid] = item.rec
		res.CleanedSessionIDs = append(res.CleanedSessionIDs, item.sid)
		changed = true
	}

	if changed {
		if err := e.store.ReplaceSessions(all); err != nil {
			return res, err
		}
	}
	return res, nil
}

// PruneOrphans 在应用启动时清理已不存在会话对应的孤儿记录（目录已消失或目录干净时一并回收）。
func (e *Engine) PruneOrphans(ctx context.Context, existingSessionIDs map[string]bool) (int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	all, err := e.store.LoadSessions()
	if err != nil {
		return 0, err
	}
	pruned := 0
	changed := false
	for sid, rec := range all {
		if existingSessionIDs[sid] {
			continue
		}
		if !rec.HasActiveWorktree() {
			delete(all, sid)
			pruned++
			changed = true
			continue
		}
		st := ProbeSession(ctx, rec)
		if !st.Exists {
			delete(all, sid)
			pruned++
			changed = true
			continue
		}
		// 孤儿目录存在且干净时安全收回并移除记录；若存在用户未提交改动则保守保留以免丢数据。
		if !st.Dirty && !st.Conflicted {
			repoAnchor := rec.RepoRoot
			if dirExists(repoAnchor) {
				if _, rerr := runGit(ctx, repoAnchor, "worktree", "remove", rec.Root); rerr != nil {
					_ = os.RemoveAll(rec.Root)
				}
				_, _ = runGit(ctx, repoAnchor, "worktree", "prune")
				gitutil.InvalidateCommonDirCache(repoAnchor, rec.Root, rec.CWD)
			}
			delete(all, sid)
			pruned++
			changed = true
		}
	}
	if changed {
		if err := e.store.ReplaceSessions(all); err != nil {
			return pruned, err
		}
	}
	return pruned, nil
}

// ListManaged 返回所有受管会话工作树及其实时探测快照（按项目与时间排序）。
func (e *Engine) ListManaged(ctx context.Context, activeSessionIDs map[string]bool) ([]ManagedWorktree, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	all, err := e.store.LoadSessions()
	if err != nil {
		return nil, err
	}
	out := make([]ManagedWorktree, 0, len(all))
	for sid, rec := range all {
		if !rec.HasActiveWorktree() {
			continue
		}
		st := ProbeSession(ctx, rec)
		out = append(out, ManagedWorktree{
			SessionID: sid,
			Record:    rec,
			Probe:     st,
			Active:    activeSessionIDs[sid],
		})
	}
	slices.SortStableFunc(out, func(a, b ManagedWorktree) int {
		return cmp.Or(
			cmp.Compare(a.Record.Project, b.Record.Project),
			cmp.Compare(a.Record.RepoRoot, b.Record.RepoRoot),
			cmp.Compare(b.Record.UpdatedAt, a.Record.UpdatedAt),
			cmp.Compare(a.SessionID, b.SessionID),
		)
	})
	return out, nil
}
