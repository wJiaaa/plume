// symbols_cache.go 实现工作区符号扫描、800KB/二进制/40000 上限守卫、
// 10 分钟内存缓存（按工作区路径）与并发单飞强制重建。
package symbols

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type cacheEntry struct {
	index     *WorkspaceIndex
	expiresAt time.Time
}

type inflightBuild struct {
	done  chan struct{}
	index *WorkspaceIndex
	err   error
}

// Indexer 管理多个工作区根目录的符号索引构建、10 分钟内存缓存与统计查询。
type Indexer struct {
	mu       sync.RWMutex
	cache    map[string]cacheEntry
	inflight map[string]*inflightBuild
	ttl      time.Duration
	clock    Clock
	maxSyms  int
}

// IndexerOptions 配置符号索引器的缓存周期、时钟源与测试上限。
type IndexerOptions struct {
	CacheTTL   time.Duration
	Clock      Clock
	MaxSymbols int // 0 时默认使用 MaxSymbols (40000)
}

// NewIndexer 创建一个带 10 分钟内存缓存的符号索引器。
func NewIndexer(opts IndexerOptions) *Indexer {
	ttl := opts.CacheTTL
	if ttl <= 0 {
		ttl = DefaultCacheTTL
	}
	clk := opts.Clock
	if clk == nil {
		clk = time.Now
	}
	maxSyms := opts.MaxSymbols
	if maxSyms <= 0 || maxSyms > MaxSymbols {
		maxSyms = MaxSymbols
	}
	return &Indexer{
		cache:    make(map[string]cacheEntry),
		inflight: make(map[string]*inflightBuild),
		ttl:      ttl,
		clock:    clk,
		maxSyms:  maxSyms,
	}
}

// GetOrBuild 获取工作区符号索引：若存在未过期的 10 分钟缓存直接命中返回，否则自动触发扫描构建。
func (ix *Indexer) GetOrBuild(ctx context.Context, workspaceRoot string) (*WorkspaceIndex, error) {
	key, err := normalizeWorkspaceRoot(workspaceRoot)
	if err != nil {
		return nil, err
	}
	now := ix.clock()

	ix.mu.RLock()
	entry, ok := ix.cache[key]
	ix.mu.RUnlock()
	if ok && now.Before(entry.expiresAt) {
		hit := *entry.index
		hit.Stats = entry.index.Stats.Clone()
		hit.Stats.CacheHit = true
		return &hit, nil
	}
	return ix.buildCoalesced(ctx, key, false)
}

// Rebuild 忽略现有缓存，手动强制重建指定工作区的符号索引并刷新 10 分钟有效期。
func (ix *Indexer) Rebuild(ctx context.Context, workspaceRoot string) (*WorkspaceIndex, error) {
	key, err := normalizeWorkspaceRoot(workspaceRoot)
	if err != nil {
		return nil, err
	}
	return ix.buildCoalesced(ctx, key, true)
}

// Invalidate 手动清除指定工作区的内存缓存。
func (ix *Indexer) Invalidate(workspaceRoot string) {
	key, err := normalizeWorkspaceRoot(workspaceRoot)
	if err != nil {
		return
	}
	ix.mu.Lock()
	delete(ix.cache, key)
	ix.mu.Unlock()
}

// Stats 返回工作区最近一次缓存索引的统计快照（未构建或已过期时返回 ok=false）。
func (ix *Indexer) Stats(workspaceRoot string) (IndexStats, bool) {
	key, err := normalizeWorkspaceRoot(workspaceRoot)
	if err != nil {
		return IndexStats{}, false
	}
	now := ix.clock()
	ix.mu.RLock()
	entry, ok := ix.cache[key]
	ix.mu.RUnlock()
	if !ok || !now.Before(entry.expiresAt) {
		return IndexStats{}, false
	}
	st := entry.index.Stats.Clone()
	st.CacheHit = true
	return st, true
}

func (ix *Indexer) buildCoalesced(ctx context.Context, key string, force bool) (*WorkspaceIndex, error) {
	ix.mu.Lock()
	if !force {
		if entry, ok := ix.cache[key]; ok && ix.clock().Before(entry.expiresAt) {
			ix.mu.Unlock()
			hit := *entry.index
			hit.Stats = entry.index.Stats.Clone()
			hit.Stats.CacheHit = true
			return &hit, nil
		}
		if call, running := ix.inflight[key]; running {
			ix.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-call.done:
				if call.err != nil {
					return nil, call.err
				}
				res := *call.index
				res.Stats = call.index.Stats.Clone()
				return &res, nil
			}
		}
	}

	call := &inflightBuild{done: make(chan struct{})}
	if !force {
		ix.inflight[key] = call
	}
	ix.mu.Unlock()

	idx, err := ix.scanWorkspace(ctx, key)

	ix.mu.Lock()
	if err == nil {
		ix.cache[key] = cacheEntry{
			index:     idx,
			expiresAt: ix.clock().Add(ix.ttl),
		}
	}
	if !force && ix.inflight[key] == call {
		delete(ix.inflight, key)
	}
	ix.mu.Unlock()

	call.index = idx
	call.err = err
	close(call.done)

	if err != nil {
		return nil, err
	}
	out := *idx
	out.Stats = idx.Stats.Clone()
	return &out, nil
}

func (ix *Indexer) scanWorkspace(ctx context.Context, root string) (*WorkspaceIndex, error) {
	startWall := time.Now()
	builtAt := ix.clock()

	stats := IndexStats{
		WorkspaceRoot: root,
		BuiltAt:       builtAt,
		ByLanguage:    make(map[string]int),
	}
	var allSymbols []Symbol
	matcher := newIgnoreMatcher(root)

	var walk func(absDir, relDir string, m *ignoreMatcher) error
	walk = func(absDir, relDir string, m *ignoreMatcher) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(allSymbols) >= ix.maxSyms {
			stats.Truncated = true
			return nil
		}

		entries, err := os.ReadDir(absDir)
		if err != nil {
			return nil
		}
		sort.Slice(entries, func(i, j int) bool {
			return entries[i].Name() < entries[j].Name()
		})

		curMatcher := m
		if relDir != "" {
			curMatcher = m.withDir(absDir, relDir)
		}

		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			if len(allSymbols) >= ix.maxSyms {
				stats.Truncated = true
				return nil
			}
			name := entry.Name()
			absPath := filepath.Join(absDir, name)
			relPOSIX := name
			if relDir != "" {
				relPOSIX = path.Join(relDir, name)
			}

			// 先 Lstat 跳过符号链接，防止循环软链与目录外越界扫描。
			info, lErr := os.Lstat(absPath)
			if lErr != nil || info.Mode()&os.ModeSymlink != 0 {
				continue
			}
			if info.IsDir() {
				if curMatcher.isIgnored(relPOSIX, true) {
					continue
				}
				if err := walk(absPath, relPOSIX, curMatcher); err != nil {
					return err
				}
				continue
			}
			if !info.Mode().IsRegular() {
				continue
			}
			if curMatcher.isIgnored(relPOSIX, false) {
				continue
			}
			if specForFile(relPOSIX) == nil {
				continue
			}
			if info.Size() > MaxFileBytes {
				stats.SkippedLarge++
				continue
			}

			raw, rErr := os.ReadFile(absPath)
			if rErr != nil {
				continue
			}
			if int64(len(raw)) > MaxFileBytes {
				stats.SkippedLarge++
				continue
			}
			if IsBinaryContent(raw) {
				stats.SkippedBinary++
				continue
			}

			stats.FileCount++
			remain := ix.maxSyms - len(allSymbols)
			extracted, hitCap := ExtractFileSymbols(relPOSIX, raw, remain)
			for _, sym := range extracted {
				allSymbols = append(allSymbols, sym)
				stats.ByLanguage[sym.Language]++
				stats.IndexBytes += estimateSymbolBytes(sym)
			}
			if hitCap || len(allSymbols) >= ix.maxSyms {
				stats.Truncated = true
				return nil
			}
		}
		return nil
	}

	if err := walk(root, "", matcher); err != nil {
		return nil, err
	}
	stats.SymbolCount = len(allSymbols)
	stats.BuildDuration = time.Since(startWall)

	return &WorkspaceIndex{
		Root:    root,
		Symbols: allSymbols,
		Stats:   stats,
	}, nil
}

func normalizeWorkspaceRoot(root string) (string, error) {
	trimmed := strings.TrimSpace(root)
	if trimmed == "" {
		return "", ErrWorkspaceRequired
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("stat workspace %s: %w", abs, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("workspace path is not a directory: %s", abs)
	}
	if real, rErr := filepath.EvalSymlinks(abs); rErr == nil {
		abs = real
	}
	return filepath.Clean(abs), nil
}
