// chat_markdown_index.go 在后台建立有界工作区路径索引，并为 Markdown 文件签解析唯一或重复候选。
package main

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	workspaceIndexFileLimit  = 50_000
	workspaceLocateLimit     = 8
	workspaceIndexTTL        = 10 * time.Second
	workspaceIndexRootLimit  = 16
	workspaceQueryCacheLimit = 2048
)

var workspaceIndexSkipDirs = map[string]bool{
	"node_modules": true, ".git": true, "dist": true, "build": true, "out": true,
	".next": true, ".nuxt": true, "target": true, "__pycache__": true,
	".venv": true, "venv": true, ".turbo": true, ".cache": true,
	"Pods": true, ".gradle": true, ".expo": true,
}

type workspacePathMatch struct {
	absPath string
	relPath string
	kind    workspacePathKind
}

type workspacePathSnapshot struct {
	byBase   map[string][]workspacePathMatch
	safeDirs map[string]struct{}
	blocked  map[string]struct{}
	complete bool
}

type workspaceIndexEntry struct {
	snapshot *workspacePathSnapshot
	at       time.Time
	indexing bool
	waiters  map[ui.Services]struct{}
}

type workspaceQueryEntry struct {
	matches  []workspacePathMatch
	at       time.Time
	ready    bool
	indexing bool
	waiters  map[ui.Services]struct{}
}

type workspaceIndexStore struct {
	revision  atomic.Uint64
	mu        sync.Mutex
	roots     map[string]*workspaceIndexEntry
	queries   map[string]*workspaceQueryEntry
	scanSlots chan struct{}
}

const workspaceScanConcurrency = 4

var (
	markdownWorkspaceIndexes  workspaceIndexStore
	workspaceLocateLimitError = errors.New("workspace locate limit reached")
)

// invalidateFileExistCache 保留旧调用方的失效入口，同时让后台索引按工作区重新建立。
func (a *app) invalidateFileExistCache() {
	a.fileExistCache = nil
	a.fileExistCWD = ""
	a.extFileExistCache = nil
	a.fileRefCache.reset()
	markdownWorkspaceIndexes.mu.Lock()
	markdownWorkspaceIndexes.roots = nil
	markdownWorkspaceIndexes.queries = nil
	markdownWorkspaceIndexes.revision.Add(1)
	markdownWorkspaceIndexes.mu.Unlock()
}

func (s *workspaceIndexStore) locate(cwd, written string, services ui.Services) ([]workspacePathMatch, bool) {
	if strings.HasPrefix(written, `\\`) || strings.HasPrefix(written, "//") {
		return nil, true
	}
	if filepath.IsAbs(written) {
		return s.locatePath("\x00"+filepath.Clean(written), services, func() []workspacePathMatch {
			return statWorkspacePath(filepath.Clean(written), "")
		})
	}
	query, ok := cleanWorkspaceQuery(written)
	if !ok || strings.TrimSpace(cwd) == "" {
		return nil, true
	}
	root, err := filepath.Abs(cwd)
	if err != nil {
		return nil, true
	}
	root = filepath.Clean(root)
	now := time.Now()

	s.mu.Lock()
	if s.roots == nil {
		s.roots = map[string]*workspaceIndexEntry{}
	}
	entry := s.roots[root]
	if entry == nil {
		entry = &workspaceIndexEntry{}
		s.roots[root] = entry
		s.pruneRootsLocked(root)
	}
	if entry.snapshot != nil {
		matches, exact := entry.snapshot.find(query)
		fresh := now.Sub(entry.at) < workspaceIndexTTL
		if !fresh {
			if entry.waiters == nil {
				entry.waiters = map[ui.Services]struct{}{}
			}
			entry.waiters[services] = struct{}{}
			if !entry.indexing {
				s.startRootIndexLocked(root, entry)
			}
		}
		if exact || entry.snapshot.complete {
			s.mu.Unlock()
			return matches, true
		}
		// 截断的总索引不能据部分结果判断唯一性，改为只找当前后缀。
		s.mu.Unlock()
		return s.locatePath(root+"\x00"+query, services, func() []workspacePathMatch {
			return locateWorkspaceQuery(root, query)
		})
	}
	if entry.waiters == nil {
		entry.waiters = map[ui.Services]struct{}{}
	}
	entry.waiters[services] = struct{}{}
	if !entry.indexing {
		s.startRootIndexLocked(root, entry)
	}
	s.mu.Unlock()
	return nil, false
}

func (s *workspaceIndexStore) startRootIndexLocked(root string, entry *workspaceIndexEntry) {
	if entry.indexing {
		return
	}
	entry.indexing = true
	go func() {
		s.acquireScanSlot()
		defer s.releaseScanSlot()
		snapshot, err := buildWorkspacePathIndex(root)
		if err != nil {
			// 权限错误会留下可用的部分索引；complete=false 让查询继续走有界后缀扫描。
			snapshot.complete = false
		}
		s.mu.Lock()
		entry.snapshot = snapshot
		s.revision.Add(1)
		entry.at = time.Now()
		entry.indexing = false
		waiters := entry.waiters
		entry.waiters = nil
		s.mu.Unlock()
		invalidateWorkspaceWaiters(waiters)
	}()
}

func (s *workspaceIndexStore) locatePath(key string, services ui.Services, find func() []workspacePathMatch) ([]workspacePathMatch, bool) {
	now := time.Now()
	s.mu.Lock()
	if s.queries == nil {
		s.queries = map[string]*workspaceQueryEntry{}
	}
	entry := s.queries[key]
	if entry == nil {
		entry = &workspaceQueryEntry{}
		s.queries[key] = entry
		s.pruneQueriesLocked(key)
	}
	if entry.ready && now.Sub(entry.at) < workspaceIndexTTL {
		matches := append([]workspacePathMatch(nil), entry.matches...)
		s.mu.Unlock()
		return matches, true
	}
	if entry.waiters == nil {
		entry.waiters = map[ui.Services]struct{}{}
	}
	entry.waiters[services] = struct{}{}
	if !entry.indexing {
		entry.indexing = true
		go func() {
			s.acquireScanSlot()
			defer s.releaseScanSlot()
			matches := find()
			s.mu.Lock()
			entry.matches = matches
			s.revision.Add(1)
			entry.at = time.Now()
			entry.ready = true
			entry.indexing = false
			waiters := entry.waiters
			entry.waiters = nil
			s.mu.Unlock()
			invalidateWorkspaceWaiters(waiters)
		}()
	}
	s.mu.Unlock()
	return nil, false
}

func (s *workspaceIndexStore) pruneRootsLocked(keep string) {
	for len(s.roots) > workspaceIndexRootLimit {
		oldestKey := ""
		var oldest time.Time
		for key, entry := range s.roots {
			if key == keep || oldestKey != "" && !entry.at.Before(oldest) {
				continue
			}
			oldestKey, oldest = key, entry.at
		}
		if oldestKey == "" {
			return
		}
		delete(s.roots, oldestKey)
	}
}

func (s *workspaceIndexStore) pruneQueriesLocked(keep string) {
	for len(s.queries) > workspaceQueryCacheLimit {
		oldestKey := ""
		var oldest time.Time
		for key, entry := range s.queries {
			if key == keep || oldestKey != "" && !entry.at.Before(oldest) {
				continue
			}
			oldestKey, oldest = key, entry.at
		}
		if oldestKey == "" {
			return
		}
		delete(s.queries, oldestKey)
	}
}

func (s *workspaceIndexStore) acquireScanSlot() {
	s.mu.Lock()
	if s.scanSlots == nil {
		s.scanSlots = make(chan struct{}, workspaceScanConcurrency)
	}
	slots := s.scanSlots
	s.mu.Unlock()
	slots <- struct{}{}
}

func (s *workspaceIndexStore) releaseScanSlot() {
	s.mu.Lock()
	slots := s.scanSlots
	s.mu.Unlock()
	if slots != nil {
		<-slots
	}
}

func invalidateWorkspaceWaiters(waiters map[ui.Services]struct{}) {
	for services := range waiters {
		services.Invalidate()
	}
}

func cleanWorkspaceQuery(written string) (string, bool) {
	clean := strings.TrimSpace(strings.ReplaceAll(written, `\`, "/"))
	clean = strings.TrimPrefix(clean, "./")
	clean = strings.TrimRight(clean, "/")
	if clean == "" || strings.ContainsAny(clean, "\x00*?[]") || strings.HasPrefix(clean, "//") || strings.HasPrefix(clean, "\\\\") {
		return "", false
	}
	parts := strings.Split(clean, "/")
	for _, part := range parts {
		if part == "" || part == ".." {
			return "", false
		}
	}
	return strings.Join(parts, "/"), true
}
