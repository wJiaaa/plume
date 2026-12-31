// worktree.go 封装带 60s TTL 缓存的 CommonDir 同仓归约。
package gitutil

import (
	"context"
	"errors"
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

// ErrInvalidWorktreeBranch 表示指定的 worktree 分支名不符合 Git 引用命名规则。
var ErrInvalidWorktreeBranch = errors.New("gitutil: invalid worktree branch name")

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
