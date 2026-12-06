// probe.go 实现 Git 工作树列表解析、主仓库与子目录相对路径计算以及未提交/未合并/冲突状态探测。
package worktree

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// WorktreeEntry 描述 `git worktree list --porcelain` 中的单个工作树检出项。
type WorktreeEntry struct {
	Path     string
	HEAD     string
	Branch   string
	Bare     bool
	Detached bool
	Prunable bool
}

// ProbeStatus 描述某个会话工作树在磁盘与仓库中的实时状态。
type ProbeStatus struct {
	Exists        bool
	Dirty         bool
	Uncommitted   []string
	UnmergedCount int
	BehindCount   int
	Conflicted    bool
	ConflictFiles []string
	CurrentBranch string
	BranchExists  bool
	BaseExists    bool
}

// ListWorktrees 调用安全 git 解析仓库所有工作树（含主仓与附加工作树）。
func ListWorktrees(ctx context.Context, repoDir string) ([]WorktreeEntry, error) {
	out, err := runGit(ctx, repoDir, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	return parseWorktreePorcelain(out), nil
}

func parseWorktreePorcelain(raw string) []WorktreeEntry {
	var out []WorktreeEntry
	var cur *WorktreeEntry
	flush := func() {
		if cur != nil && cur.Path != "" {
			out = append(out, *cur)
		}
		cur = nil
	}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			flush()
			continue
		}
		switch {
		case strings.HasPrefix(line, "worktree "):
			flush()
			cur = &WorktreeEntry{Path: strings.TrimSpace(strings.TrimPrefix(line, "worktree "))}
		case cur == nil:
			continue
		case strings.HasPrefix(line, "HEAD "):
			cur.HEAD = strings.TrimSpace(strings.TrimPrefix(line, "HEAD "))
		case strings.HasPrefix(line, "branch "):
			ref := strings.TrimSpace(strings.TrimPrefix(line, "branch "))
			cur.Branch = strings.TrimPrefix(ref, "refs/heads/")
		case line == "bare":
			cur.Bare = true
		case line == "detached":
			cur.Detached = true
		case strings.HasPrefix(line, "prunable"):
			cur.Prunable = true
		}
	}
	flush()
	return out
}

// ComputeRepoAndSubDir 计算目录对应的主仓库根目录与子目录相对路径（正斜杠；位于根目录时 subDir 为空）。
func ComputeRepoAndSubDir(ctx context.Context, cwd string) (mainRepoRoot, subDir string, err error) {
	cleanCWD := strings.TrimSpace(cwd)
	if cleanCWD == "" {
		return "", "", errors.New("empty working directory")
	}
	topOut, err := runGit(ctx, cleanCWD, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", "", err
	}
	top := firstNonEmptyLine(topOut)
	if top == "" {
		return "", "", errors.New("not inside a git working tree")
	}

	// 计算当前目录相对当前工作树顶层的子目录路径。
	evalTop := canonicalPath(top)
	evalCWD := canonicalPath(cleanCWD)
	rel, relErr := filepath.Rel(evalTop, evalCWD)
	if relErr == nil && rel != "." && rel != "" && !strings.HasPrefix(rel, "..") {
		subDir = filepath.ToSlash(rel)
	}

	// 定位主仓库根（当源目录本身位于子 worktree 内时，回溯到主仓根目录作为锚点）。
	mainRepoRoot = evalTop
	if commonOut, cerr := runGit(ctx, evalTop, "rev-parse", "--path-format=absolute", "--git-common-dir"); cerr == nil {
		commonDir := canonicalPath(firstNonEmptyLine(commonOut))
		if commonDir != "" && filepath.Base(commonDir) == ".git" {
			parent := filepath.Dir(commonDir)
			if st, serr := os.Stat(parent); serr == nil && st.IsDir() {
				mainRepoRoot = canonicalPath(parent)
			}
		}
	}
	return mainRepoRoot, subDir, nil
}

// MapSubDir 将仓库相对子目录安全映射至目标工作树根目录；拒绝绝对路径、.. 与软链越界，不合法或不存在时回退到工作树根目录。
func MapSubDir(worktreeRoot, subDir string) string {
	cleanRoot := filepath.Clean(strings.TrimSpace(worktreeRoot))
	rawSub := strings.TrimSpace(subDir)
	if cleanRoot == "" || rawSub == "" {
		return cleanRoot
	}
	slashSub := strings.ReplaceAll(rawSub, `\`, "/")
	if strings.HasPrefix(slashSub, "/") || filepath.IsAbs(rawSub) {
		return cleanRoot
	}
	for _, seg := range strings.Split(slashSub, "/") {
		if seg == ".." {
			return cleanRoot
		}
	}
	cleanSub := strings.Trim(slashSub, "/")
	if cleanSub == "" || cleanSub == "." {
		return cleanRoot
	}
	candidate := filepath.Join(cleanRoot, filepath.FromSlash(cleanSub))
	if st, err := os.Stat(candidate); err != nil || !st.IsDir() {
		return cleanRoot
	}
	evalRoot, err := filepath.EvalSymlinks(cleanRoot)
	if err != nil {
		return cleanRoot
	}
	evalCand, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return cleanRoot
	}
	if !isSameOrInside(evalRoot, evalCand) {
		return cleanRoot
	}
	return candidate
}

// ProbeSession 探测工作树目录是否存在、未提交文件列表、冲突状态与未合并提交数。
func ProbeSession(ctx context.Context, rec SessionRecord) ProbeStatus {
	var st ProbeStatus
	root := strings.TrimSpace(rec.Root)
	repo := strings.TrimSpace(rec.RepoRoot)
	if repo == "" {
		repo = root
	}

	if root != "" {
		if info, err := os.Stat(root); err == nil && info.IsDir() {
			if _, gerr := os.Stat(filepath.Join(root, ".git")); gerr == nil {
				st.Exists = true
			}
		}
	}

	if st.Exists {
		if out, err := runGit(ctx, root, "--no-optional-locks", "status", "--porcelain=v1", "-uall"); err == nil {
			st.Uncommitted, st.ConflictFiles = parsePorcelainStatus(out)
			st.Dirty = len(st.Uncommitted) > 0
			st.Conflicted = len(st.ConflictFiles) > 0
		}
		if brOut, err := runGit(ctx, root, "symbolic-ref", "--short", "-q", "HEAD"); err == nil {
			st.CurrentBranch = firstNonEmptyLine(brOut)
		}
		if !st.Conflicted && isMergeInProgress(ctx, root) {
			// MERGE_HEAD 存在但所有冲突已被标为 resolved 时仍按合并中/冲突态报告，避免中途误合并或误归档。
			st.Conflicted = true
		}
	}

	gitAnchor := repo
	if gitAnchor == "" || !dirExists(gitAnchor) {
		gitAnchor = root
	}
	if gitAnchor != "" && dirExists(gitAnchor) {
		if rec.Branch != "" {
			st.BranchExists = branchExists(ctx, gitAnchor, rec.Branch)
		}
		if rec.Base != "" {
			st.BaseExists = branchExists(ctx, gitAnchor, rec.Base)
		}
		if st.BranchExists && st.BaseExists {
			st.UnmergedCount, st.BehindCount = countAheadBehind(ctx, gitAnchor, rec.Base, rec.Branch)
		}
	}
	return st
}

func parsePorcelainStatus(raw string) (uncommitted, conflicts []string) {
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimRight(line, "\r")
		if len(line) < 4 {
			continue
		}
		x, y := line[0], line[1]
		path := strings.TrimSpace(line[3:])
		if idx := strings.Index(path, " -> "); idx >= 0 {
			path = strings.TrimSpace(path[idx+4:])
		}
		if path == "" {
			continue
		}
		uncommitted = append(uncommitted, path)
		if isConflictCode(x, y) {
			conflicts = append(conflicts, path)
		}
	}
	return uncommitted, conflicts
}

func isConflictCode(x, y byte) bool {
	if x == 'U' || y == 'U' {
		return true
	}
	return (x == 'A' && y == 'A') || (x == 'D' && y == 'D')
}

func isMergeInProgress(ctx context.Context, dir string) bool {
	out, err := runGit(ctx, dir, "rev-parse", "--git-path", "MERGE_HEAD")
	if err != nil {
		return false
	}
	p := firstNonEmptyLine(out)
	if p == "" {
		return false
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(dir, p)
	}
	_, err = os.Stat(p)
	return err == nil
}

func branchExists(ctx context.Context, repoDir, branch string) bool {
	if strings.TrimSpace(branch) == "" {
		return false
	}
	_, err := runGit(ctx, repoDir, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	return err == nil
}

func isBranchMergedInto(ctx context.Context, repoDir, branch, base string) bool {
	if strings.TrimSpace(branch) == "" || strings.TrimSpace(base) == "" {
		return false
	}
	_, err := runGit(ctx, repoDir, "merge-base", "--is-ancestor", "refs/heads/"+branch, "refs/heads/"+base)
	return err == nil
}

// countAheadBehind 返回 branch 相对 base 的领先（ahead）与落后（behind）提交数。
func countAheadBehind(ctx context.Context, repoDir, base, branch string) (ahead, behind int) {
	if strings.TrimSpace(base) == "" || strings.TrimSpace(branch) == "" {
		return 0, 0
	}
	out, err := runGit(ctx, repoDir, "rev-list", "--left-right", "--count", "refs/heads/"+base+"...refs/heads/"+branch)
	if err != nil {
		return 0, 0
	}
	fields := strings.Fields(firstNonEmptyLine(out))
	if len(fields) != 2 {
		return 0, 0
	}
	if b, err := strconv.Atoi(fields[0]); err == nil && b > 0 {
		behind = b
	}
	if a, err := strconv.Atoi(fields[1]); err == nil && a > 0 {
		ahead = a
	}
	return ahead, behind
}

func dirExists(p string) bool {
	info, err := os.Stat(strings.TrimSpace(p))
	return err == nil && info.IsDir()
}
