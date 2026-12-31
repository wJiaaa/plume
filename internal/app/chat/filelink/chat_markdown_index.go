// chat_markdown_index.go 在后台建立有界工作区路径索引，并为 Markdown 文件签解析唯一或重复候选。
package filelink

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/pane"
)

const (
	workspaceIndexFileLimit      = 50_000
	workspaceFallbackWalkLimit   = 100_000
	workspaceLocateLimit         = 8
	workspaceIndexTTL            = 30 * time.Second
	workspaceIndexDirtyDebounce  = 100 * time.Millisecond
	workspaceIndexRescanCooldown = 1500 * time.Millisecond
	workspaceIndexRootLimit      = 16
	workspaceQueryCacheLimit     = 2048
)

var workspaceIndexSkipDirs = map[string]bool{
	"node_modules": true, ".git": true, "dist": true, "build": true, "out": true,
	".next": true, ".nuxt": true, "target": true, "__pycache__": true,
	".venv": true, "venv": true, ".turbo": true, ".cache": true,
	"Pods": true, ".gradle": true, ".expo": true,
}

type WorkspacePathSnapshot struct {
	ByBase   map[string][]pane.WorkspacePathMatch
	SafeDirs map[string]struct{}
	Blocked  map[string]struct{}
	Complete bool
	Digest   uint64
}

type WorkspaceIndexEntry struct {
	Snapshot           *WorkspacePathSnapshot
	At                 time.Time
	Indexing           bool
	Dirty              bool
	OnRefresh          func()
	Waiters            map[*ui.Context]struct{}
	lastInvalidateDone time.Time
	pendingTimer       *time.Timer
	scanDone           chan struct{}
}

type workspaceQueryEntry struct {
	matches  []pane.WorkspacePathMatch
	at       time.Time
	ready    bool
	indexing bool
	dirty    bool
	waiters  map[*ui.Context]struct{}
}

type revSigEntry struct {
	sig  *ui.Signal[uint64]
	refs int
}

type WorkspaceIndexStore struct {
	Revision       atomic.Uint64
	ScanCount      atomic.Uint64
	DebounceDelay  time.Duration
	RescanCooldown time.Duration
	Mu             sync.Mutex
	Roots          map[string]*WorkspaceIndexEntry
	Queries        map[string]*workspaceQueryEntry
	extProbes      map[string]*extProbeEntry
	ScanSlots      chan struct{}
	revSigs        map[*ui.Context]*revSigEntry
}

const WorkspaceScanConcurrency = 4

var (
	MarkdownWorkspaceIndexes        WorkspaceIndexStore
	workspaceLocateLimitError       = errors.New("workspace locate limit reached")
	workspaceFallbackWalkLimitError = errors.New("workspace fallback walk limit reached")
)

// Invalidate 将已缓存的工作区根索引、外部探测与单路径查询标记为过期并在后台防抖节流刷新，
// 期间保留旧快照与命中，避免并发多智能体写盘反复触发全盘 WalkDir 与渲染帧闪烁。
func (s *WorkspaceIndexStore) Invalidate(onRefresh func()) {
	now := time.Now()
	cooldown := s.rescanCooldown()
	s.Mu.Lock()
	for root, entry := range s.Roots {
		entry.At = time.Time{}
		if onRefresh != nil {
			entry.OnRefresh = onRefresh
		}
		if entry.Indexing {
			entry.Dirty = true
			continue
		}
		if !entry.lastInvalidateDone.IsZero() && cooldown > 0 {
			if rem := cooldown - now.Sub(entry.lastInvalidateDone); rem > 0 {
				if entry.pendingTimer == nil {
					r, e := root, entry
					entry.pendingTimer = time.AfterFunc(rem, func() {
						s.Mu.Lock()
						e.pendingTimer = nil
						if !e.Indexing && s.Roots[r] == e {
							s.startRootIndexLocked(r, e, true)
						}
						s.Mu.Unlock()
					})
				}
				continue
			}
		}
		if entry.pendingTimer != nil {
			entry.pendingTimer.Stop()
			entry.pendingTimer = nil
		}
		s.startRootIndexLocked(root, entry, true)
	}
	for _, q := range s.Queries {
		q.at = time.Time{}
		if q.indexing {
			q.dirty = true
		}
	}
	s.invalidateExtProbesLocked()
	if len(s.Roots) == 0 && len(s.Queries) > 0 {
		s.Revision.Add(1)
	}
	s.Mu.Unlock()
}

func (s *WorkspaceIndexStore) dirtyDebounce() time.Duration {
	if s.DebounceDelay > 0 {
		return s.DebounceDelay
	}
	return workspaceIndexDirtyDebounce
}

func (s *WorkspaceIndexStore) rescanCooldown() time.Duration {
	if s.RescanCooldown > 0 {
		return s.RescanCooldown
	}
	return workspaceIndexRescanCooldown
}

func (a *view) invalidateFileExistCache() {
	a.host.fileRefCache.Reset()
	a.invalidateWorkspaceIndexes()
}

func (a *view) invalidateFileExistCacheForCWD(cwd string) {
	if cwd == "" {
		a.invalidateFileExistCache()
		return
	}
	a.host.fileRefCache.ResetForCWD(cwd)
	a.invalidateWorkspaceIndexes()
}

func (a *view) invalidateWorkspaceIndexes() {
	var onRefresh func()
	if update := a.app.RT.DispatchFn(); update != nil && len(a.app.SessionWindows) > 0 {
		app := a.app
		onRefresh = func() {
			update(func() {
				app.NotifyPopoutWindows()
			})
		}
	}
	MarkdownWorkspaceIndexes.Invalidate(onRefresh)
}

func (s *WorkspaceIndexStore) Locate(cwd, written string, ctx *ui.Context) ([]pane.WorkspacePathMatch, bool) {
	if strings.HasPrefix(written, `\\`) || strings.HasPrefix(written, "//") {
		return nil, true
	}
	if filepath.IsAbs(written) {
		return s.locatePath("\x00"+filepath.Clean(written), ctx, func() []pane.WorkspacePathMatch {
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
		if entry.At.IsZero() || now.Sub(entry.At) >= workspaceIndexTTL {
			addContextWaiter(&entry.Waiters, ctx)
			if !entry.Indexing && entry.pendingTimer == nil {
				s.startRootIndexLocked(root, entry, false)
			}
		}
		if exact || entry.Snapshot.Complete {
			s.Mu.Unlock()
			return matches, true
		}
		// 截断的总索引不能据部分结果判断唯一性，改为只找当前后缀。
		s.Mu.Unlock()
		return s.locatePath(root+"\x00"+query, ctx, func() []pane.WorkspacePathMatch {
			return LocateWorkspaceQuery(root, query)
		})
	}
	addContextWaiter(&entry.Waiters, ctx)
	if !entry.Indexing {
		s.startRootIndexLocked(root, entry, false)
	}
	s.Mu.Unlock()
	return nil, false
}

// StartRootPrewarm 在后台幂等启动指定工作区目录的根路径索引预热。
// 若该目录已有可用快照（含过期但可服务首帧的旧快照），立即返回 nil 且仅在过期时静默刷新；
// 若尚无快照，返回本轮首扫完成时关闭的通道，供会话加载协程在预算内等待以消除首帧图标缺失与二次重排。
func (s *WorkspaceIndexStore) StartRootPrewarm(cwd string) <-chan struct{} {
	if strings.TrimSpace(cwd) == "" {
		return nil
	}
	root, err := filepath.Abs(cwd)
	if err != nil {
		return nil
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
		// 已有快照即可服务首帧渲染；仅在过 TTL 时静默刷新，不阻塞调用方。
		if (entry.At.IsZero() || now.Sub(entry.At) >= workspaceIndexTTL) && !entry.Indexing && entry.pendingTimer == nil {
			s.startRootIndexLocked(root, entry, false)
		}
		s.Mu.Unlock()
		return nil
	}
	if entry.pendingTimer != nil {
		entry.pendingTimer.Stop()
		entry.pendingTimer = nil
	}
	if !entry.Indexing {
		s.startRootIndexLocked(root, entry, false)
	}
	done := entry.scanDone
	s.Mu.Unlock()
	return done
}

// PrewarmRoot 预热指定工作区目录的根路径索引，并在 ctx 未取消前等待首份可用快照就绪。
// 返回 true 表示索引已就绪或无需预热，返回 false 表示在快照落成前 ctx 已超时或取消。
func (s *WorkspaceIndexStore) PrewarmRoot(ctx context.Context, cwd string) bool {
	done := s.StartRootPrewarm(cwd)
	if done == nil {
		return true
	}
	select {
	case <-done:
		return true
	default:
	}
	if ctx == nil {
		<-done
		return true
	}
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}

// PrewarmRootsAsync 在单个后台协程中按序预热多个常用工作区目录，每次最多占用 1 个扫描槽，
// 避免启动阶段磁盘风暴与用户即时打开会话争抢并发槽位；ctx 取消时停止后续目录预热。
func (s *WorkspaceIndexStore) PrewarmRootsAsync(ctx context.Context, cwds []string) {
	if len(cwds) == 0 {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	dirs := make([]string, 0, len(cwds))
	seen := make(map[string]struct{}, len(cwds))
	for _, raw := range cwds {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		clean := filepath.Clean(trimmed)
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		dirs = append(dirs, clean)
	}
	if len(dirs) == 0 {
		return
	}
	go func() {
		for _, dir := range dirs {
			if ctx.Err() != nil {
				return
			}
			if !s.PrewarmRoot(ctx, dir) {
				return
			}
		}
	}()
}

func (s *WorkspaceIndexStore) startRootIndexLocked(root string, entry *WorkspaceIndexEntry, fromInvalidate bool) {
	if entry.Indexing {
		return
	}
	entry.Indexing = true
	if entry.scanDone == nil {
		entry.scanDone = make(chan struct{})
	}
	go func() {
		dirtyDebounce := s.dirtyDebounce()
		invRun := fromInvalidate
		for {
			snapshot, err := func() (*WorkspacePathSnapshot, error) {
				s.AcquireScanSlot()
				defer s.ReleaseScanSlot()
				s.ScanCount.Add(1)
				return BuildWorkspacePathIndex(root)
			}()
			if err != nil {
				snapshot.Complete = false
			}
			s.Mu.Lock()
			prevSnap := entry.Snapshot
			entry.Snapshot = snapshot
			changed := prevSnap == nil || prevSnap.Digest != snapshot.Digest || prevSnap.Complete != snapshot.Complete
			var rev uint64
			if changed {
				rev = s.Revision.Add(1)
			} else {
				rev = s.Revision.Load()
			}
			waiters := entry.Waiters
			entry.Waiters = nil
			onRefresh := entry.OnRefresh
			// 因为首个可用快照已就位，在锁内原子摘除 scanDone 并于解锁后关闭，保证单次关闭且立即唤醒预热等待方。
			done := entry.scanDone
			entry.scanDone = nil
			rescan := entry.Dirty
			if rescan {
				entry.Dirty = false
				entry.At = time.Time{}
				invRun = true
			} else {
				now := time.Now()
				entry.At = now
				if invRun {
					entry.lastInvalidateDone = now
				}
				entry.OnRefresh = nil
				entry.Indexing = false
			}
			s.Mu.Unlock()
			if done != nil {
				close(done)
			}
			// 仅当目录文件集合或完整度确实变化时才递增 Revision 并唤醒 Markdown 订阅方，避免原地编辑文件空刷整屏。
			if changed {
				s.notifyWorkspaceWaiters(waiters, rev)
			}
			if onRefresh != nil {
				onRefresh()
			}
			if !rescan {
				return
			}
			if dirtyDebounce > 0 {
				t := time.NewTimer(dirtyDebounce)
				<-t.C
			}
		}
	}()
}

func (s *WorkspaceIndexStore) locatePath(key string, ctx *ui.Context, find func() []pane.WorkspacePathMatch) ([]pane.WorkspacePathMatch, bool) {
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
			addContextWaiter(&entry.waiters, ctx)
			if !entry.indexing {
				s.startQueryLocked(entry, find)
			}
		}
		matches := append([]pane.WorkspacePathMatch(nil), entry.matches...)
		s.Mu.Unlock()
		return matches, true
	}
	addContextWaiter(&entry.waiters, ctx)
	if !entry.indexing {
		s.startQueryLocked(entry, find)
	}
	s.Mu.Unlock()
	return nil, false
}

func (s *WorkspaceIndexStore) startQueryLocked(entry *workspaceQueryEntry, find func() []pane.WorkspacePathMatch) {
	if entry.indexing {
		return
	}
	entry.indexing = true
	go func() {
		for {
			matches := func() []pane.WorkspacePathMatch {
				s.AcquireScanSlot()
				defer s.ReleaseScanSlot()
				return find()
			}()
			s.Mu.Lock()
			entry.matches = matches
			rev := s.Revision.Add(1)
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
			s.notifyWorkspaceWaiters(waiters, rev)
			if !rescan {
				return
			}
		}
	}()
}
