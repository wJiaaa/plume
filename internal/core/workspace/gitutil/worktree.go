// worktree.go 封装 Git worktree 创建/移除/清理与带 60s TTL 缓存的 CommonDir 同仓归约。
package gitutil

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"plume/internal/infra/locales"
)

const (
	// DefaultWorktreeBranchPrefix 为未显式指定分支名的会话 worktree 生成默认分支前缀。
	DefaultWorktreeBranchPrefix = "plume/session-"
	commonDirCacheTTL           = 60 * time.Second
	commonDirCacheMaxEntries    = 1024
)

// Worktree 路径与分支校验哨兵错误。
var (
	// ErrInvalidWorktreePath 表示 worktree 目标路径为空、含穿越段、指向根或落入仓库元数据目录。
	ErrInvalidWorktreePath = errors.New("gitutil: invalid worktree path")
	// ErrWorktreePathConflict 表示目标路径已存在（含文件、目录或符号链接），拒绝覆盖。
	ErrWorktreePathConflict = errors.New("gitutil: worktree target path already exists")
	// ErrInvalidWorktreeBranch 表示指定的 worktree 分支名不符合 Git 引用命名规则。
	ErrInvalidWorktreeBranch = errors.New("gitutil: invalid worktree branch name")
)

// WorktreeInfo 描述已创建 Git worktree 的规范路径、分支名、当前 HEAD 与公共仓库目录。
type WorktreeInfo struct {
	Path      string
	Branch    string
	Head      string
	CommonDir string
}

type commonDirEntry struct {
	dir       string
	notRepo   bool
	expiresAt time.Time
}

type commonDirCache struct {
	mu       sync.RWMutex
	entries  map[string]commonDirEntry
	ttl      time.Duration
	now      func() time.Time
	lookupFn func(ctx context.Context, absDir string) (dir string, isRepo bool, err error)
}

func newCommonDirCache() *commonDirCache {
	return &commonDirCache{
		entries:  make(map[string]commonDirEntry),
		ttl:      commonDirCacheTTL,
		now:      time.Now,
		lookupFn: lookupCommonDirGit,
	}
}

var defaultCommonDirCache = newCommonDirCache()

// CommonDir 返回 cwd 所属 Git 仓库的共享 .git 目录（经 filepath.EvalSymlinks 归一化），
// 供会话与侧边聊天跨主仓、worktree 与子目录判定是否属于同一仓库；非 Git 目录返回 ("", nil) 并负缓存 60s。
func CommonDir(ctx context.Context, cwd string) (string, error) {
	return defaultCommonDirCache.get(ctx, cwd)
}

func (c *commonDirCache) get(ctx context.Context, cwd string) (string, error) {
	raw := strings.TrimSpace(cwd)
	if raw == "" {
		return "", errors.New(locales.GitErrEmptyDir())
	}
	if ctx != nil && ctx.Err() != nil {
		return "", ctx.Err()
	}
	absDir, err := filepath.Abs(raw)
	if err != nil {
		return "", err
	}
	key := canonicalDirKey(absDir)

	c.mu.RLock()
	nowFn := c.now
	ttl := c.ttl
	lookup := c.lookupFn
	entry, hit := c.entries[key]
	c.mu.RUnlock()

	now := nowFn()
	if hit && now.Before(entry.expiresAt) {
		if entry.notRepo {
			return "", nil
		}
		return entry.dir, nil
	}

	info, statErr := os.Stat(absDir)
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			c.put(key, commonDirEntry{notRepo: true, expiresAt: now.Add(ttl)})
			return "", nil
		}
		return "", statErr
	}
	if !info.IsDir() {
		c.put(key, commonDirEntry{notRepo: true, expiresAt: now.Add(ttl)})
		return "", nil
	}

	dir, isRepo, err := lookup(ctx, absDir)
	if err != nil {
		return "", err
	}
	c.put(key, commonDirEntry{dir: dir, notRepo: !isRepo, expiresAt: now.Add(ttl)})
	if !isRepo {
		return "", nil
	}
	return dir, nil
}

func (c *commonDirCache) put(key string, entry commonDirEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= commonDirCacheMaxEntries {
		now := c.now()
		for k, v := range c.entries {
			if !now.Before(v.expiresAt) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= commonDirCacheMaxEntries {
			clear(c.entries)
		}
	}
	c.entries[key] = entry
}

func (c *commonDirCache) invalidate(paths ...string) {
	keys := make([]string, 0, len(paths))
	for _, p := range paths {
		if strings.TrimSpace(p) == "" {
			continue
		}
		if abs, err := filepath.Abs(p); err == nil {
			keys = append(keys, canonicalDirKey(abs))
		}
	}
	if len(keys) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for cached := range c.entries {
		for _, k := range keys {
			if samePathOrInside(cached, k) {
				delete(c.entries, cached)
				break
			}
		}
	}
}

func lookupCommonDirGit(ctx context.Context, absDir string) (string, bool, error) {
	out, err := runGitSafe(ctx, absDir, "rev-parse", "--git-common-dir")
	if err != nil {
		if ctx != nil && ctx.Err() != nil {
			return "", false, ctx.Err()
		}
		lower := strings.ToLower(err.Error())
		if strings.Contains(lower, "not a git repository") {
			return "", false, nil
		}
		return "", false, err
	}
	raw := strings.TrimSpace(out)
	if raw == "" {
		return "", false, nil
	}
	if !filepath.IsAbs(raw) {
		raw = filepath.Join(absDir, raw)
	}
	raw = filepath.Clean(raw)
	if resolved, rerr := filepath.EvalSymlinks(raw); rerr == nil {
		raw = filepath.Clean(resolved)
	}
	return raw, true, nil
}

// AddWorktree 在 targetDir 为 repoCWD 所属仓库创建新的 Git worktree；
// branchName 为空时自动使用默认前缀 plume/session- 生成新分支，并严格校验路径防穿越与目录冲突。
func AddWorktree(ctx context.Context, repoCWD, branchName, targetDir string) (WorktreeInfo, error) {
	repoRoot, err := resolveRepoRoot(ctx, repoCWD)
	if err != nil {
		return WorktreeInfo{}, err
	}
	repoCommonDir, err := CommonDir(ctx, repoRoot)
	if err != nil {
		return WorktreeInfo{}, err
	}
	targetAbs, err := validateWorktreeTargetPath(repoRoot, repoCommonDir, targetDir)
	if err != nil {
		return WorktreeInfo{}, err
	}
	branch, err := resolveWorktreeBranch(ctx, repoRoot, branchName)
	if err != nil {
		return WorktreeInfo{}, err
	}
	if err := os.MkdirAll(filepath.Dir(targetAbs), 0o755); err != nil {
		return WorktreeInfo{}, err
	}

	createdBranch := false
	if _, refErr := runGitSafe(ctx, repoRoot, "show-ref", "--verify", "--quiet", "refs/heads/"+branch); refErr == nil {
		if _, err := runGitWorktreeMutation(ctx, repoRoot, "worktree", "add", "--", targetAbs, branch); err != nil {
			return WorktreeInfo{}, err
		}
	} else {
		if _, err := runGitWorktreeMutation(ctx, repoRoot, "worktree", "add", "-b", branch, "--", targetAbs); err != nil {
			return WorktreeInfo{}, err
		}
		createdBranch = true
	}

	canonPath := canonicalDirKey(targetAbs)
	defaultCommonDirCache.invalidate(targetDir, targetAbs, canonPath)
	rollback := func() {
		bg := context.WithoutCancel(ctx)
		_, _ = runGitWorktreeMutation(bg, repoRoot, "worktree", "remove", "--force", "--", targetAbs)
		if createdBranch {
			_, _ = runGitWorktreeMutation(bg, repoRoot, "branch", "-D", "--", branch)
		}
		defaultCommonDirCache.invalidate(targetDir, targetAbs, canonPath)
	}

	headOut, err := runGitSafe(ctx, canonPath, "rev-parse", "HEAD")
	if err != nil {
		rollback()
		return WorktreeInfo{}, err
	}
	commonDir, err := CommonDir(ctx, canonPath)
	if err != nil {
		rollback()
		return WorktreeInfo{}, err
	}
	return WorktreeInfo{Path: canonPath, Branch: branch, Head: strings.TrimSpace(headOut), CommonDir: commonDir}, nil
}

// RemoveWorktree 移除 repoCWD 所属仓库下的指定 worktree（禁止误删主仓库根），并清理 CommonDir 缓存。
func RemoveWorktree(ctx context.Context, repoCWD, worktreePath string, force bool) error {
	repoRoot, err := resolveRepoRoot(ctx, repoCWD)
	if err != nil {
		return err
	}
	wtAbs, err := parseSafeAbsPath(worktreePath)
	if err != nil {
		return err
	}
	wtCanon := canonicalDirKey(wtAbs)
	if samePathFoldLocal(canonicalDirKey(repoRoot), wtCanon) {
		return fmt.Errorf("%w: cannot remove main repository root", ErrInvalidWorktreePath)
	}
	if commonDir, cerr := CommonDir(ctx, repoRoot); cerr == nil && commonDir != "" && strings.EqualFold(filepath.Base(commonDir), ".git") {
		if samePathFoldLocal(canonicalDirKey(filepath.Dir(commonDir)), wtCanon) {
			return fmt.Errorf("%w: cannot remove main repository root", ErrInvalidWorktreePath)
		}
	}

	args := []string{"worktree", "remove"}
	if force {
		args = append(args, "--force")
	}
	args = append(args, "--", wtAbs)
	if _, err := runGitWorktreeMutation(ctx, repoRoot, args...); err != nil {
		return err
	}
	defaultCommonDirCache.invalidate(worktreePath, wtAbs, wtCanon)
	return nil
}

// PruneWorktrees 清理 repoCWD 所属仓库中已失效或手工删除目录后的 worktree 元数据记录。
func PruneWorktrees(ctx context.Context, repoCWD string) error {
	repoRoot, err := resolveRepoRoot(ctx, repoCWD)
	if err != nil {
		return err
	}
	_, err = runGitWorktreeMutation(ctx, repoRoot, "worktree", "prune")
	return err
}

func resolveRepoRoot(ctx context.Context, cwd string) (string, error) {
	if strings.TrimSpace(cwd) == "" {
		return "", errors.New(locales.GitErrEmptyDir())
	}
	out, err := runGitSafe(ctx, cwd, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	root := strings.TrimSpace(out)
	if root == "" {
		return "", errors.New("gitutil: unable to resolve repository root")
	}
	return root, nil
}

func resolveWorktreeBranch(ctx context.Context, repoRoot, branchName string) (string, error) {
	branch := strings.TrimSpace(branchName)
	if branch == "" {
		var buf [6]byte
		if _, err := rand.Read(buf[:]); err != nil {
			return "", err
		}
		return DefaultWorktreeBranchPrefix + hex.EncodeToString(buf[:]), nil
	}
	if !IsValidBranchName(branch) {
		return "", fmt.Errorf("%w: %q", ErrInvalidWorktreeBranch, branchName)
	}
	if _, err := runGitSafe(ctx, repoRoot, "check-ref-format", "--branch", branch); err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidWorktreeBranch, err)
	}
	return branch, nil
}

func parseSafeAbsPath(rawPath string) (string, error) {
	raw := strings.TrimSpace(rawPath)
	if raw == "" || !filepath.IsAbs(raw) || strings.ContainsRune(raw, '\x00') || hasDotDotSegment(raw) {
		return "", fmt.Errorf("%w: %q", ErrInvalidWorktreePath, rawPath)
	}
	abs := filepath.Clean(raw)
	if filepath.Dir(abs) == abs {
		return "", fmt.Errorf("%w: filesystem root is not allowed", ErrInvalidWorktreePath)
	}
	return abs, nil
}

func validateWorktreeTargetPath(repoRoot, repoCommonDir, targetDir string) (string, error) {
	targetAbs, err := parseSafeAbsPath(targetDir)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(targetAbs); err == nil {
		return "", fmt.Errorf("%w: %s", ErrWorktreePathConflict, targetAbs)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	targetCanon := canonicalDirKey(targetAbs)
	if samePathFoldLocal(targetCanon, canonicalDirKey(repoRoot)) {
		return "", fmt.Errorf("%w: target equals repository root", ErrInvalidWorktreePath)
	}
	if repoCommonDir != "" && samePathOrInside(targetCanon, canonicalDirKey(repoCommonDir)) {
		return "", fmt.Errorf("%w: target lies inside git metadata directory", ErrInvalidWorktreePath)
	}
	return targetAbs, nil
}

func hasDotDotSegment(p string) bool {
	for _, seg := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return true
		}
	}
	return false
}

func canonicalDirKey(absPath string) string {
	cleaned := filepath.Clean(absPath)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return filepath.Clean(resolved)
	}
	return filepath.Clean(evalNearestExistingDir(cleaned))
}

func samePathFoldLocal(a, b string) bool {
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func samePathOrInside(path, base string) bool {
	if path == "" || base == "" {
		return false
	}
	if samePathFoldLocal(path, base) {
		return true
	}
	prefix := base
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	return len(path) > len(prefix) && samePathFoldLocal(path[:len(prefix)], prefix)
}
