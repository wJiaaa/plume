// merge.go 实现工作树「合并到基分支」（主仓原地 merge / Git 2.38+ 无检出 merge-tree+CAS / 别处检出拒绝）与「从基分支同步」。
package worktree

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"plume/internal/core/workspace/gitutil"
)

var (
	// ErrSessionRunning 表示会话正在运行中，禁止执行工作树合并或同步。
	ErrSessionRunning = errors.New("session is currently running")
	// ErrWorktreeDirty 表示工作树存在未提交改动或冲突，无法继续。
	ErrWorktreeDirty = errors.New("worktree has uncommitted changes")
	// ErrWorktreeMissing 表示工作树记录不存在或目录已收回。
	ErrWorktreeMissing = errors.New("worktree is not checked out")
	// ErrBaseCheckedOutElsewhere 表示基分支已在其他非主仓工作树检出，拒绝合并。
	ErrBaseCheckedOutElsewhere = errors.New("base branch is checked out in another worktree")
	// ErrGitTooOldForMergeTree 表示当前 Git 版本低于 2.38，不支持无检出 merge-tree --write-tree。
	ErrGitTooOldForMergeTree = errors.New("git 2.38+ is required for checkout-free merge")
	// ErrMergeConflict 表示合并存在冲突（已保持零污染或中止）。
	ErrMergeConflict = errors.New("merge conflict")
)

// MergeResult 描述合并工作树分支回基分支的结果。
type MergeResult struct {
	AlreadyUpToDate bool
	MergedCommit    string
	Method          string // "in-place" | "merge-tree" | "fast-forward-cas"
	BaseBranch      string
	SourceBranch    string
}

// SyncResult 描述从基分支同步到当前工作树的结果。
type SyncResult struct {
	AlreadyUpToDate bool
	Conflicted      bool
	ConflictFiles   []string
	BaseBranch      string
}

// MergeToBase 将会话工作树分支合并回其基分支：
// 1) 要求会话非运行态且工作树干净；
// 2) 若基分支检出在主仓，则在主仓原地 merge，遇冲突立即 `merge --abort`；
// 3) 若基分支未在任何处检出，需 Git 2.38+ 走 `merge-tree --write-tree --name-only --no-messages` → `commit-tree` → `update-ref` CAS；
// 4) 若基分支检出在其他工作树，拒绝并返回该工作树路径。
func (e *Engine) MergeToBase(ctx context.Context, sessionID string, running bool) (MergeResult, error) {
	if running {
		return MergeResult{}, ErrSessionRunning
	}
	if ctx == nil {
		ctx = context.Background()
	}
	rec, ok, err := e.store.GetSession(sessionID)
	if err != nil {
		return MergeResult{}, err
	}
	if !ok || !rec.HasActiveWorktree() || rec.Detached {
		return MergeResult{}, ErrWorktreeMissing
	}
	if rec.Base == "" {
		return MergeResult{}, errors.New("base branch is unknown")
	}
	st := ProbeSession(ctx, rec)
	if !st.Exists {
		return MergeResult{}, ErrWorktreeMissing
	}
	if st.Dirty || st.Conflicted || isMergeInProgress(ctx, rec.Root) {
		return MergeResult{}, ErrWorktreeDirty
	}

	repo := rec.RepoRoot
	if repo == "" || !dirExists(repo) {
		return MergeResult{}, errors.New("main repository path is unavailable")
	}
	if !branchExists(ctx, repo, rec.Base) {
		return MergeResult{}, fmt.Errorf("base branch %q does not exist", rec.Base)
	}
	if !branchExists(ctx, repo, rec.Branch) {
		return MergeResult{}, fmt.Errorf("worktree branch %q does not exist", rec.Branch)
	}
	if isBranchMergedInto(ctx, repo, rec.Branch, rec.Base) {
		return MergeResult{
			AlreadyUpToDate: true,
			BaseBranch:      rec.Base,
			SourceBranch:    rec.Branch,
		}, nil
	}

	wts, err := ListWorktrees(ctx, repo)
	if err != nil {
		return MergeResult{}, err
	}
	var baseWT *WorktreeEntry
	for i := range wts {
		if wts[i].Branch == rec.Base && !wts[i].Detached {
			cp := wts[i]
			baseWT = &cp
			break
		}
	}

	// 情况 1：基分支正检出在主仓 -> 原地 merge，冲突立即 merge --abort。
	if baseWT != nil && samePath(baseWT.Path, repo) {
		res, merr := e.mergeInPlaceMainRepo(ctx, repo, rec)
		if merr == nil {
			gitutil.InvalidateCommonDirCache(repo, rec.Root)
		}
		return res, merr
	}

	// 情况 2：基分支检出在其他工作树 -> 拒绝并报出具体路径。
	if baseWT != nil {
		return MergeResult{}, fmt.Errorf("%w: %s", ErrBaseCheckedOutElsewhere, baseWT.Path)
	}

	// 情况 3：基分支未在任何工作树检出 -> Git 2.38+ 无检出 merge-tree + commit-tree + update-ref CAS。
	res, merr := e.mergeWithoutCheckout(ctx, repo, rec)
	if merr == nil {
		gitutil.InvalidateCommonDirCache(repo, rec.Root)
	}
	return res, merr
}

func (e *Engine) mergeInPlaceMainRepo(ctx context.Context, repo string, rec SessionRecord) (MergeResult, error) {
	mainStatus, err := runGit(ctx, repo, "status", "--porcelain=v1", "-uall")
	if err != nil {
		return MergeResult{}, err
	}
	if strings.TrimSpace(mainStatus) != "" || isMergeInProgress(ctx, repo) {
		return MergeResult{}, fmt.Errorf("main repository (%s) has uncommitted changes", repo)
	}
	if _, err := runGit(ctx, repo, "merge", "--no-edit", "refs/heads/"+rec.Branch); err != nil {
		// 发生冲突或合并失败时立即中止，保证主仓工作区零残留。
		if isMergeInProgress(ctx, repo) {
			_, _ = runGit(ctx, repo, "merge", "--abort")
		}
		return MergeResult{}, fmt.Errorf("%w: %v", ErrMergeConflict, err)
	}
	headOut, _ := runGit(ctx, repo, "rev-parse", "HEAD")
	return MergeResult{
		MergedCommit: firstNonEmptyLine(headOut),
		Method:       "in-place",
		BaseBranch:   rec.Base,
		SourceBranch: rec.Branch,
	}, nil
}

func (e *Engine) mergeWithoutCheckout(ctx context.Context, repo string, rec SessionRecord) (MergeResult, error) {
	maj, minV, _, rawVer, ok := detectGitVersion(ctx, e.gitVersionOverride)
	if !ok || !SupportsMergeTreeVersion(maj, minV) {
		return MergeResult{}, fmt.Errorf("%w (detected: %s)", ErrGitTooOldForMergeTree, rawVer)
	}

	oldBaseOut, err := runGit(ctx, repo, "rev-parse", "refs/heads/"+rec.Base)
	if err != nil {
		return MergeResult{}, err
	}
	oldBaseOID := firstNonEmptyLine(oldBaseOut)
	srcOut, err := runGit(ctx, repo, "rev-parse", "refs/heads/"+rec.Branch)
	if err != nil {
		return MergeResult{}, err
	}
	srcOID := firstNonEmptyLine(srcOut)

	// 若可快进，直接使用 update-ref CAS 推进基分支引用，避免创建多余合并提交。
	if _, ffErr := runGit(ctx, repo, "merge-base", "--is-ancestor", oldBaseOID, srcOID); ffErr == nil {
		if _, uerr := runGit(ctx, repo, "update-ref", "refs/heads/"+rec.Base, srcOID, oldBaseOID); uerr != nil {
			return MergeResult{}, fmt.Errorf("failed to fast-forward %s via CAS: %w", rec.Base, uerr)
		}
		return MergeResult{
			MergedCommit: srcOID,
			Method:       "fast-forward-cas",
			BaseBranch:   rec.Base,
			SourceBranch: rec.Branch,
		}, nil
	}

	treeOut, mtErr := runGitWithOutput(ctx, repo, "merge-tree", "--write-tree", "--name-only", "--no-messages", oldBaseOID, srcOID)
	if mtErr != nil {
		conflicts := parseMergeTreeConflictFiles(treeOut)
		if len(conflicts) > 0 {
			return MergeResult{}, fmt.Errorf("%w: %s", ErrMergeConflict, strings.Join(conflicts, ", "))
		}
		return MergeResult{}, fmt.Errorf("%w: %v", ErrMergeConflict, mtErr)
	}
	treeOID := firstNonEmptyLine(treeOut)
	if treeOID == "" {
		return MergeResult{}, errors.New("git merge-tree produced empty tree OID")
	}

	msg := fmt.Sprintf("Merge branch '%s' into %s", rec.Branch, rec.Base)
	commitOut, err := runGit(ctx, repo, "commit-tree", treeOID, "-p", oldBaseOID, "-p", srcOID, "-m", msg)
	if err != nil {
		return MergeResult{}, fmt.Errorf("git commit-tree failed: %w", err)
	}
	newCommitOID := firstNonEmptyLine(commitOut)
	if newCommitOID == "" {
		return MergeResult{}, errors.New("git commit-tree produced empty commit OID")
	}

	if _, err := runGit(ctx, repo, "update-ref", "refs/heads/"+rec.Base, newCommitOID, oldBaseOID); err != nil {
		return MergeResult{}, fmt.Errorf("git update-ref CAS failed (base branch changed concurrently): %w", err)
	}
	return MergeResult{
		MergedCommit: newCommitOID,
		Method:       "merge-tree",
		BaseBranch:   rec.Base,
		SourceBranch: rec.Branch,
	}, nil
}

// SyncFromBase 在会话工作树中把基分支最新提交合并进来；若发生冲突则保留现场并列出冲突文件供对话解决或放弃。
func (e *Engine) SyncFromBase(ctx context.Context, sessionID string, running bool) (SyncResult, error) {
	if running {
		return SyncResult{}, ErrSessionRunning
	}
	if ctx == nil {
		ctx = context.Background()
	}
	rec, ok, err := e.store.GetSession(sessionID)
	if err != nil {
		return SyncResult{}, err
	}
	if !ok || !rec.HasActiveWorktree() || rec.Detached {
		return SyncResult{}, ErrWorktreeMissing
	}
	if rec.Base == "" {
		return SyncResult{}, errors.New("base branch is unknown")
	}
	st := ProbeSession(ctx, rec)
	if !st.Exists {
		return SyncResult{}, ErrWorktreeMissing
	}
	if st.Conflicted {
		return SyncResult{Conflicted: true, ConflictFiles: st.ConflictFiles, BaseBranch: rec.Base}, nil
	}
	if st.Dirty || isMergeInProgress(ctx, rec.Root) {
		return SyncResult{}, ErrWorktreeDirty
	}
	if !branchExists(ctx, rec.Root, rec.Base) {
		return SyncResult{}, fmt.Errorf("base branch %q does not exist", rec.Base)
	}
	if _, err := runGit(ctx, rec.Root, "merge-base", "--is-ancestor", "refs/heads/"+rec.Base, "HEAD"); err == nil {
		return SyncResult{AlreadyUpToDate: true, BaseBranch: rec.Base}, nil
	}

	_, mergeErr := runGit(ctx, rec.Root, "merge", "--no-edit", "refs/heads/"+rec.Base)
	if mergeErr != nil {
		after := ProbeSession(ctx, rec)
		if after.Conflicted || isMergeInProgress(ctx, rec.Root) {
			return SyncResult{
				Conflicted:    true,
				ConflictFiles: after.ConflictFiles,
				BaseBranch:    rec.Base,
			}, nil
		}
		return SyncResult{}, mergeErr
	}
	gitutil.InvalidateCommonDirCache(rec.RepoRoot, rec.Root)
	return SyncResult{BaseBranch: rec.Base}, nil
}

// AbortSync 放弃当前工作树中保留的同步冲突现场（`git merge --abort`）。
func (e *Engine) AbortSync(ctx context.Context, sessionID string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	rec, ok, err := e.store.GetSession(sessionID)
	if err != nil {
		return err
	}
	if !ok || !rec.HasActiveWorktree() || !dirExists(rec.Root) {
		return ErrWorktreeMissing
	}
	if !isMergeInProgress(ctx, rec.Root) {
		return nil
	}
	if _, err := runGit(ctx, rec.Root, "merge", "--abort"); err != nil {
		return err
	}
	gitutil.InvalidateCommonDirCache(rec.RepoRoot, rec.Root)
	return nil
}

func parseMergeTreeConflictFiles(output string) []string {
	lines := strings.Split(output, "\n")
	var files []string
	seen := map[string]bool{}
	for idx, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		// `merge-tree --write-tree --name-only --no-messages` 首行为合并后的 tree OID。
		if idx == 0 && isHexOID(trimmed) {
			continue
		}
		if !seen[trimmed] {
			seen[trimmed] = true
			files = append(files, trimmed)
		}
	}
	return files
}

func isHexOID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
