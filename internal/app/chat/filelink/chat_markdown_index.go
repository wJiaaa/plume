// chat_markdown_index.go 在后台建立有界工作区路径索引，并为 Markdown 文件签解析唯一或重复候选。
package filelink

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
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

type WorkspacePathSnapshot struct {
	ByBase   map[string][]state.WorkspacePathMatch
	SafeDirs map[string]struct{}
	Blocked  map[string]struct{}
	Complete bool
}

type WorkspaceIndexEntry struct {
	Snapshot  *WorkspacePathSnapshot
	At        time.Time
	Indexing  bool
	Dirty     bool
	OnRefresh func()
	Waiters   map[ui.Services]struct{}
}

type workspaceQueryEntry struct {
	matches  []state.WorkspacePathMatch
	at       time.Time
	ready    bool
	indexing bool
	dirty    bool
	waiters  map[ui.Services]struct{}
}

type WorkspaceIndexStore struct {
	Revision  atomic.Uint64
	Mu        sync.Mutex
	Roots     map[string]*WorkspaceIndexEntry
	Queries   map[string]*workspaceQueryEntry
	ScanSlots chan struct{}
}

const WorkspaceScanConcurrency = 4

var (
	MarkdownWorkspaceIndexes  WorkspaceIndexStore
	workspaceLocateLimitError = errors.New("workspace locate limit reached")
)

// Invalidate 将已缓存的工作区根索引与单路径查询标记为过期并在后台刷新，
// 期间保留旧快照与命中，避免工具调用后渲染帧回退闪烁。
func (s *WorkspaceIndexStore) Invalidate(onRefresh func()) {
	s.Mu.Lock()
	for root, entry := range s.Roots {
		entry.At = time.Time{}
		if onRefresh != nil {
			entry.OnRefresh = onRefresh
		}
		if entry.Indexing {
			entry.Dirty = true
		} else {
			s.startRootIndexLocked(root, entry)
		}
	}
	for _, q := range s.Queries {
		q.at = time.Time{}
		if q.indexing {
			q.dirty = true
		}
	}
	if len(s.Roots) == 0 && len(s.Queries) > 0 {
		s.Revision.Add(1)
	}
	s.Mu.Unlock()
}

func (a *view) invalidateFileExistCache() {
	a.Composer.FileExistCache = nil
	a.Composer.FileExistCWD = ""
	a.Composer.ExtFileExistCache = nil
	a.Composer.FileRefCache.Reset()
	a.invalidateWorkspaceIndexes()
}

func (a *view) invalidateFileExistCacheForCWD(cwd string) {
	if cwd == "" {
		a.invalidateFileExistCache()
		return
	}
	if a.Composer.FileExistCWD == cwd {
		a.Composer.FileExistCache = nil
		a.Composer.FileExistCWD = ""
	}
	a.Composer.FileRefCache.ResetForCWD(cwd)
	a.invalidateWorkspaceIndexes()
}

func (a *view) invalidateWorkspaceIndexes() {
	var onRefresh func()
	if update := a.RT.DispatchFn(); update != nil {
		notify := a.host.NotifyPopoutWindows
		onRefresh = func() {
			update(func() {
				if notify != nil {
					notify()
				}
			})
		}
	}
	MarkdownWorkspaceIndexes.Invalidate(onRefresh)
}

func (s *WorkspaceIndexStore) Locate(cwd, written string, services ui.Services) ([]state.WorkspacePathMatch, bool) {
	if strings.HasPrefix(written, `\\`) || strings.HasPrefix(written, "//") {
		return nil, true
	}
	if filepath.IsAbs(written) {
		return s.locatePath("\x00"+filepath.Clean(written), services, func() []state.WorkspacePathMatch {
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

	s.Mu.Lock()
	if s.Roots == nil {
		s.Roots = map[string]*WorkspaceIndexEntry{}
	}
	entry := s.Roots[root]
	if entry == nil {
		entry = &WorkspaceIndexEntry{}
		s.Roots[root] = entry
		s.pruneRootsLocked(root)
	}
	if entry.Snapshot != nil {
		matches, exact := entry.Snapshot.find(query)
		fresh := !entry.At.IsZero() && now.Sub(entry.At) < workspaceIndexTTL
		if !fresh {
			if entry.Waiters == nil {
				entry.Waiters = map[ui.Services]struct{}{}
			}
			entry.Waiters[services] = struct{}{}
			if !entry.Indexing {
				s.startRootIndexLocked(root, entry)
			}
		}
		if exact || entry.Snapshot.Complete {
			s.Mu.Unlock()
			return matches, true
		}
		// 截断的总索引不能据部分结果判断唯一性，改为只找当前后缀。
		s.Mu.Unlock()
		return s.locatePath(root+"\x00"+query, services, func() []state.WorkspacePathMatch {
			return LocateWorkspaceQuery(root, query)
		})
	}
	if entry.Waiters == nil {
		entry.Waiters = map[ui.Services]struct{}{}
	}
	entry.Waiters[services] = struct{}{}
	if !entry.Indexing {
		s.startRootIndexLocked(root, entry)
	}
	s.Mu.Unlock()
	return nil, false
}

func (s *WorkspaceIndexStore) startRootIndexLocked(root string, entry *WorkspaceIndexEntry) {
	if entry.Indexing {
		return
	}
	entry.Indexing = true
	go func() {
		for {
			snapshot, err := func() (*WorkspacePathSnapshot, error) {
				s.AcquireScanSlot()
				defer s.ReleaseScanSlot()
				return BuildWorkspacePathIndex(root)
			}()
			if err != nil {
				snapshot.Complete = false
			}
			s.Mu.Lock()
			entry.Snapshot = snapshot
			s.Revision.Add(1)
			waiters := entry.Waiters
			entry.Waiters = nil
			onRefresh := entry.OnRefresh
			rescan := entry.Dirty
			if rescan {
				entry.Dirty = false
				entry.At = time.Time{}
			} else {
				entry.At = time.Now()
				entry.OnRefresh = nil
				entry.Indexing = false
			}
			s.Mu.Unlock()
			invalidateWorkspaceWaiters(waiters)
			if onRefresh != nil {
				onRefresh()
			}
			if !rescan {
				return
			}
		}
	}()
}

func (s *WorkspaceIndexStore) locatePath(key string, services ui.Services, find func() []state.WorkspacePathMatch) ([]state.WorkspacePathMatch, bool) {
	now := time.Now()
	s.Mu.Lock()
	if s.Queries == nil {
		s.Queries = map[string]*workspaceQueryEntry{}
	}
	entry := s.Queries[key]
	if entry == nil {
		entry = &workspaceQueryEntry{}
		s.Queries[key] = entry
		s.pruneQueriesLocked(key)
	}
	if entry.ready {
		if entry.at.IsZero() || now.Sub(entry.at) >= workspaceIndexTTL {
			if entry.waiters == nil {
				entry.waiters = map[ui.Services]struct{}{}
			}
			entry.waiters[services] = struct{}{}
			if !entry.indexing {
				s.startQueryLocked(entry, find)
			}
		}
		matches := append([]state.WorkspacePathMatch(nil), entry.matches...)
		s.Mu.Unlock()
		return matches, true
	}
	if entry.waiters == nil {
		entry.waiters = map[ui.Services]struct{}{}
	}
	entry.waiters[services] = struct{}{}
	if !entry.indexing {
		s.startQueryLocked(entry, find)
	}
	s.Mu.Unlock()
	return nil, false
}

func (s *WorkspaceIndexStore) startQueryLocked(entry *workspaceQueryEntry, find func() []state.WorkspacePathMatch) {
	if entry.indexing {
		return
	}
	entry.indexing = true
	go func() {
		for {
			matches := func() []state.WorkspacePathMatch {
				s.AcquireScanSlot()
				defer s.ReleaseScanSlot()
				return find()
			}()
			s.Mu.Lock()
			entry.matches = matches
			s.Revision.Add(1)
			entry.ready = true
			waiters := entry.waiters
			entry.waiters = nil
			rescan := entry.dirty
			if rescan {
				entry.dirty = false
				entry.at = time.Time{}
			} else {
				entry.at = time.Now()
				entry.indexing = false
			}
			s.Mu.Unlock()
			invalidateWorkspaceWaiters(waiters)
			if !rescan {
				return
			}
		}
	}()
}

func (s *WorkspaceIndexStore) pruneRootsLocked(keep string) {
	for len(s.Roots) > workspaceIndexRootLimit {
		oldestKey := ""
		var oldest time.Time
		for key, entry := range s.Roots {
			if key == keep || oldestKey != "" && !entry.At.Before(oldest) {
				continue
			}
			oldestKey, oldest = key, entry.At
		}
		if oldestKey == "" {
			return
		}
		delete(s.Roots, oldestKey)
	}
}

func (s *WorkspaceIndexStore) pruneQueriesLocked(keep string) {
	for len(s.Queries) > workspaceQueryCacheLimit {
		oldestKey := ""
		var oldest time.Time
		for key, entry := range s.Queries {
			if key == keep || oldestKey != "" && !entry.at.Before(oldest) {
				continue
			}
			oldestKey, oldest = key, entry.at
		}
		if oldestKey == "" {
			return
		}
		delete(s.Queries, oldestKey)
	}
}

func (s *WorkspaceIndexStore) AcquireScanSlot() {
	s.Mu.Lock()
	if s.ScanSlots == nil {
		s.ScanSlots = make(chan struct{}, WorkspaceScanConcurrency)
	}
	slots := s.ScanSlots
	s.Mu.Unlock()
	slots <- struct{}{}
}

func (s *WorkspaceIndexStore) ReleaseScanSlot() {
	s.Mu.Lock()
	slots := s.ScanSlots
	s.Mu.Unlock()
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
