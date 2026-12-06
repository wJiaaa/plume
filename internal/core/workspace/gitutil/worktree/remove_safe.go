// remove_safe.go 提供设置页删除受管工作树的安全删除路径：存在未提交改动或冲突时拒绝删除，绝不强删或 os.RemoveAll。
package worktree

import (
	"context"
	"fmt"
	"strings"

	"plume/internal/core/workspace/gitutil"
)

// RemoveSafe 在设置页主动删除单个受管工作树时执行安全删除：
// 与删除对话时的 RemoveOnDelete（强删）不同，若工作树存在未提交改动或合并冲突，直接返回 ErrWorktreeDirty 保护用户工作不丢失。
func (e *Engine) RemoveSafe(ctx context.Context, sessionID string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	rec, ok, err := e.store.GetSession(sessionID)
	if err != nil || !ok {
		return err
	}
	st := ProbeSession(ctx, rec)
	if st.Exists && (st.Dirty || st.Conflicted) {
		count := len(st.Uncommitted)
		if count == 0 {
			count = len(st.ConflictFiles)
		}
		return fmt.Errorf("%w (%d uncommitted files)", ErrWorktreeDirty, count)
	}

	repoAnchor := strings.TrimSpace(rec.RepoRoot)
	if rec.Root != "" && st.Exists {
		if repoAnchor == "" || !dirExists(repoAnchor) {
			return fmt.Errorf("main repository directory not found for worktree %s", rec.Root)
		}
		if isProtectedTargetPath(rec.Root, repoAnchor, e.effectiveHomeDir()) {
			return fmt.Errorf("refusing to remove protected path %s", rec.Root)
		}
		// 严格使用非强制 git worktree remove；若探测后并发变脏，直接把 git 拒绝原样返回，绝不兜底 os.RemoveAll。
		if _, rerr := runGit(ctx, repoAnchor, "worktree", "remove", "--", rec.Root); rerr != nil {
			return rerr
		}
	}

	// 仅在无未合并独有提交时安全删除受管分支（使用 -d 而非 -D，保留含未合并提交的分支以防丢工作）。
	if IsManagedBranch(rec.Branch) && st.UnmergedCount == 0 && dirExists(repoAnchor) && branchExists(ctx, repoAnchor, rec.Branch) {
		_, _ = runGit(ctx, repoAnchor, "branch", "-d", "--", rec.Branch)
	}
	gitutil.InvalidateCommonDirCache(repoAnchor, rec.Root, rec.CWD)
	return e.store.DeleteSession(sessionID)
}
