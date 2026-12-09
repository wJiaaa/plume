// chat_workspace_cache.go 为聊天临时工作区根目录解析与路径归属判定提供线程安全有界缓存及零磁盘 lstat 词法热路径。
package workspace

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	chatWorkspaceCacheTTL     = 30 * time.Second
	maxChatRootCacheEntries   = 64
	maxChatParentCanonEntries = 256
)

type chatRootCacheKey struct {
	configured string
	dataDir    string
	homeDir    string
}

type chatRootCacheEntry struct {
	root      string
	canon     string
	expiresAt time.Time
}

type chatCanonCacheEntry struct {
	canon     string
	expiresAt time.Time
}

type chatWorkspaceCacheStore struct {
	mu                sync.RWMutex
	roots             map[chatRootCacheKey]chatRootCacheEntry
	parentCanons      map[string]chatCanonCacheEntry
	rootResolveMisses atomic.Int64
	parentCanonMisses atomic.Int64
}

var chatWSCache = &chatWorkspaceCacheStore{
	roots:        map[chatRootCacheKey]chatRootCacheEntry{},
	parentCanons: map[string]chatCanonCacheEntry{},
}

// InvalidateChatWorkspaceCache 清空聊天工作区路径缓存（供配置切换或测试隔离调用）。
func InvalidateChatWorkspaceCache() {
	chatWSCache.mu.Lock()
	clear(chatWSCache.roots)
	clear(chatWSCache.parentCanons)
	chatWSCache.mu.Unlock()
}

func resetChatWorkspaceCacheStats() {
	chatWSCache.rootResolveMisses.Store(0)
	chatWSCache.parentCanonMisses.Store(0)
}

func chatWorkspaceCacheMissCounts() (rootMisses, parentMisses int64) {
	return chatWSCache.rootResolveMisses.Load(), chatWSCache.parentCanonMisses.Load()
}

func currentHomeDirFast() string {
	if h, err := os.UserHomeDir(); err == nil {
		return strings.TrimSpace(h)
	}
	return ""
}

// cachedResolveChatWorkspaceRoot 带 TTL 有界缓存解析聊天工作区根目录及其规范化路径。
func cachedResolveChatWorkspaceRoot(configuredRoot, dataDir string) (string, string) {
	key := chatRootCacheKey{
		configured: strings.TrimSpace(configuredRoot),
		dataDir:    strings.TrimSpace(dataDir),
		homeDir:    currentHomeDirFast(),
	}
	now := time.Now()

	chatWSCache.mu.RLock()
	if ent, ok := chatWSCache.roots[key]; ok && now.Before(ent.expiresAt) {
		chatWSCache.mu.RUnlock()
		return ent.root, ent.canon
	}
	chatWSCache.mu.RUnlock()

	chatWSCache.rootResolveMisses.Add(1)
	root, canon := resolveChatWorkspaceRootUncached(configuredRoot, dataDir)

	chatWSCache.mu.Lock()
	if len(chatWSCache.roots) >= maxChatRootCacheEntries {
		clear(chatWSCache.roots)
	}
	chatWSCache.roots[key] = chatRootCacheEntry{
		root:      root,
		canon:     canon,
		expiresAt: now.Add(chatWorkspaceCacheTTL),
	}
	chatWSCache.mu.Unlock()
	return root, canon
}

// peekCachedChatWorkspaceRoots 仅从内存缓存读取已解析的根目录列表，绝不触发磁盘校验或 lstat。
func peekCachedChatWorkspaceRoots(configuredRoot, dataDir string) (cfgCanon, defCanon string) {
	home := currentHomeDirFast()
	trimCfg := strings.TrimSpace(configuredRoot)
	trimData := strings.TrimSpace(dataDir)
	now := time.Now()

	chatWSCache.mu.RLock()
	if trimCfg != "" {
		k := chatRootCacheKey{configured: trimCfg, dataDir: trimData, homeDir: home}
		if ent, ok := chatWSCache.roots[k]; ok && now.Before(ent.expiresAt) {
			cfgCanon = ent.canon
		}
	}
	dk := chatRootCacheKey{configured: "", dataDir: trimData, homeDir: home}
	if ent, ok := chatWSCache.roots[dk]; ok && now.Before(ent.expiresAt) {
		defCanon = ent.canon
	}
	chatWSCache.mu.RUnlock()
	return cfgCanon, defCanon
}

// cachedCanonicalDir 带 TTL 有界缓存获取父目录规范化路径，消除高频重复 EvalSymlinks/lstat。
func cachedCanonicalDir(dir string) string {
	clean := filepath.Clean(strings.TrimSpace(dir))
	if clean == "" {
		return ""
	}
	now := time.Now()

	chatWSCache.mu.RLock()
	if ent, ok := chatWSCache.parentCanons[clean]; ok && now.Before(ent.expiresAt) {
		chatWSCache.mu.RUnlock()
		return ent.canon
	}
	chatWSCache.mu.RUnlock()

	chatWSCache.parentCanonMisses.Add(1)
	canon := Canonical(clean)

	chatWSCache.mu.Lock()
	if len(chatWSCache.parentCanons) >= maxChatParentCanonEntries {
		clear(chatWSCache.parentCanons)
	}
	chatWSCache.parentCanons[clean] = chatCanonCacheEntry{
		canon:     canon,
		expiresAt: now.Add(chatWorkspaceCacheTTL),
	}
	chatWSCache.mu.Unlock()
	return canon
}

// IsChatWorkspacePathFast 在 UI 渲染热路径零磁盘 lstat 判定 target 是否为散聊临时工作区子目录。
// 先查内存已校验根缓存，再对配置根/默认根/临时回落根执行纯词法路径等价比对（含 macOS /var <-> /private/var）。
func IsChatWorkspacePathFast(configuredRoot, dataDir, target string) bool {
	cleanTarget := filepath.Clean(strings.TrimSpace(target))
	if cleanTarget == "" || !filepath.IsAbs(cleanTarget) {
		return false
	}
	base := filepath.Base(cleanTarget)
	if !strings.HasPrefix(base, ChatWorkspaceSessionPrefix) || base == ChatWorkspaceSessionPrefix {
		return false
	}
	parentClean := filepath.Dir(cleanTarget)

	// 1. 优先命中内存已校验根目录缓存（0 syscall）。
	cfgCanon, defCanon := peekCachedChatWorkspaceRoots(configuredRoot, dataDir)
	if sameLexicalWorkspaceDir(parentClean, cfgCanon) || sameLexicalWorkspaceDir(parentClean, defCanon) {
		return true
	}

	// 2. 纯词法展开用户配置根、默认根与 TempDir 回落根比对（0 lstat / 0 EvalSymlinks）。
	if lexCfg := expandLexicalRoot(configuredRoot); sameLexicalWorkspaceDir(parentClean, lexCfg) {
		return true
	}
	if sameLexicalWorkspaceDir(parentClean, DefaultChatWorkspaceRoot()) {
		return true
	}
	fallback := filepath.Clean(filepath.Join(os.TempDir(), "plume-workspaces"))
	return sameLexicalWorkspaceDir(parentClean, fallback)
}

func expandLexicalRoot(raw string) string {
	trimmed := strings.TrimSpace(NormalizeWindowsPath(raw, runtime.GOOS))
	if trimmed == "" {
		return ""
	}
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") || strings.HasPrefix(trimmed, `~\`) {
		home := currentHomeDirFast()
		if home == "" {
			return ""
		}
		trimmed = joinRawPath(home, trimmed[1:])
	}
	if !filepath.IsAbs(trimmed) {
		return ""
	}
	return filepath.Clean(trimmed)
}

func normalizeLexicalWorkspaceDir(p string) string {
	clean := filepath.Clean(strings.TrimSpace(p))
	if clean == "" {
		return ""
	}
	if runtime.GOOS == "darwin" {
		if strings.HasPrefix(clean, "/private/var/") {
			clean = "/var/" + clean[len("/private/var/"):]
		} else if clean == "/private/var" {
			clean = "/var"
		} else if strings.HasPrefix(clean, "/private/tmp/") {
			clean = "/tmp/" + clean[len("/private/tmp/"):]
		} else if clean == "/private/tmp" {
			clean = "/tmp"
		}
	}
	return clean
}

func sameLexicalWorkspaceDir(a, b string) bool {
	na := normalizeLexicalWorkspaceDir(a)
	nb := normalizeLexicalWorkspaceDir(b)
	if na == "" || nb == "" {
		return false
	}
	return SameFilePath(na, nb)
}

func resolveChatWorkspaceRootUncached(configuredRoot, dataDir string) (root, canon string) {
	if strings.TrimSpace(configuredRoot) != "" {
		if valid, err := ValidateChatWorkspaceRoot(configuredRoot, dataDir); err == nil {
			return valid, valid
		}
	}
	def := DefaultChatWorkspaceRoot()
	if valid, err := ValidateChatWorkspaceRoot(def, dataDir); err == nil {
		return valid, valid
	}
	fallback := filepath.Clean(filepath.Join(os.TempDir(), "plume-workspaces"))
	if valid, err := ValidateChatWorkspaceRoot(fallback, dataDir); err == nil {
		return valid, valid
	}
	return fallback, Canonical(fallback)
}

func matchingChatWorkspaceRoot(configuredRoot, dataDir, target string) string {
	cleanTarget := filepath.Clean(strings.TrimSpace(target))
	if cleanTarget == "" || !filepath.IsAbs(cleanTarget) {
		return ""
	}
	base := filepath.Base(cleanTarget)
	if !strings.HasPrefix(base, ChatWorkspaceSessionPrefix) || base == ChatWorkspaceSessionPrefix {
		return ""
	}
	parentDir := filepath.Dir(cleanTarget)
	cfgRoot, cfgCanon := cachedResolveChatWorkspaceRoot(configuredRoot, dataDir)
	if sameLexicalWorkspaceDir(parentDir, cfgCanon) {
		return cfgRoot
	}
	defRoot, defCanon := "", ""
	if strings.TrimSpace(configuredRoot) != "" {
		defRoot, defCanon = cachedResolveChatWorkspaceRoot("", dataDir)
		if sameLexicalWorkspaceDir(parentDir, defCanon) {
			return defRoot
		}
	}
	parentCanon := cachedCanonicalDir(parentDir)
	if cfgCanon != "" && SameFilePath(cfgCanon, parentCanon) {
		return cfgRoot
	}
	if defCanon != "" && !SameFilePath(defCanon, cfgCanon) && SameFilePath(defCanon, parentCanon) {
		return defRoot
	}
	return ""
}

// matchingChatWorkspaceRootStrict 用于写入/删除等安全边界复核，强制按实盘 Canonical 解析父目录，防止符号链接绕过。
func matchingChatWorkspaceRootStrict(configuredRoot, dataDir, target string) string {
	cleanTarget := filepath.Clean(strings.TrimSpace(target))
	if cleanTarget == "" || !filepath.IsAbs(cleanTarget) {
		return ""
	}
	base := filepath.Base(cleanTarget)
	if !strings.HasPrefix(base, ChatWorkspaceSessionPrefix) || base == ChatWorkspaceSessionPrefix {
		return ""
	}
	parentCanon := Canonical(filepath.Dir(cleanTarget))
	cfgRoot, cfgCanon := cachedResolveChatWorkspaceRoot(configuredRoot, dataDir)
	if cfgCanon != "" && SameFilePath(cfgCanon, parentCanon) {
		return cfgRoot
	}
	if strings.TrimSpace(configuredRoot) != "" {
		defRoot, defCanon := cachedResolveChatWorkspaceRoot("", dataDir)
		if defCanon != "" && !SameFilePath(defCanon, cfgCanon) && SameFilePath(defCanon, parentCanon) {
			return defRoot
		}
	}
	return ""
}
