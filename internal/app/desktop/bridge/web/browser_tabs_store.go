// browser_tabs_store.go 实现内置浏览器多会话休眠标签的零互斥锁原子持久化（tabs.json）、
// 启动期协议与本地 HTML 安全复核注回、唤醒期租约动态重绑、孤儿清理、关停前防空写排空以及单页自适应路由同步。
package web

import (
	"bytes"
	"cmp"
	"encoding/json"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/infra/storage/actor"
	"plume/internal/infra/storage/jsonstore"
)

const (
	browserTabsFileName      = "tabs.json"
	browserTabsSchemaVersion = 1
)

type persistedBrowserTab struct {
	ID           string       `json:"id"`
	Kind         TargetKind   `json:"kind"`
	URL          string       `json:"url,omitempty"`
	LocalPath    string       `json:"localPath,omitempty"`
	AllowedRoots []string     `json:"allowedRoots,omitempty"`
	Title        string       `json:"title,omitempty"`
	WindowKey    string       `json:"windowKey,omitempty"`
	Viewport     ViewportSpec `json:"viewport,omitempty"`
}

type persistedBrowserSession struct {
	ActiveTabID string                `json:"activeTabId,omitempty"`
	Tabs        []persistedBrowserTab `json:"tabs,omitempty"`
}

type persistedBrowserTabs struct {
	Version int                                `json:"version"`
	Pools   map[string]persistedBrowserSession `json:"pools,omitempty"`
}

func defaultPersistedBrowserTabs() persistedBrowserTabs {
	return persistedBrowserTabs{
		Version: browserTabsSchemaVersion,
		Pools:   map[string]persistedBrowserSession{},
	}
}

// BrowserTabsFilePath 返回指定 dataDir 下的内置浏览器标签快照路径（tabs.json）。
func BrowserTabsFilePath(dataDir string) string {
	base := strings.TrimSpace(dataDir)
	if base == "" {
		return ""
	}
	return filepath.Join(base, "plugins-data", BrowserPluginID, browserTabsFileName)
}

// BrowserTabsStore 以零互斥锁方式管理 tabs.json 的安全加载、按最新状态采样落盘与关停前冻结排空。
type BrowserTabsStore struct {
	path       string
	dataDir    string
	store      *jsonstore.Store[persistedBrowserTabs]
	writer     *actor.LatestWorker[struct{}]
	snapshotFn atomic.Pointer[func() persistedBrowserTabs]
	finalSnap  atomic.Pointer[persistedBrowserTabs]
	frozen     atomic.Bool
	closeOnce  sync.Once
}

// NewBrowserTabsStore 创建内置浏览器标签持久化存储；dataDir 为空时返回无盘空存储。
func NewBrowserTabsStore(dataDir string) *BrowserTabsStore {
	cleanDir := strings.TrimSpace(dataDir)
	path := BrowserTabsFilePath(cleanDir)
	if path == "" {
		return &BrowserTabsStore{dataDir: cleanDir}
	}
	st := jsonstore.New(jsonstore.Options[persistedBrowserTabs]{
		Path:          path,
		Default:       defaultPersistedBrowserTabs,
		BackupCorrupt: true,
		Indent:        true,
	})
	s := &BrowserTabsStore{
		path:    path,
		dataDir: cleanDir,
		store:   st,
	}
	var lastSaved []byte
	s.writer = actor.NewLatestWorker(func(struct{}) {
		var snap persistedBrowserTabs
		// 关停冻结后一律落盘已锁定的最终快照，避免并发旧触发覆写或漏刷终态。
		if fp := s.finalSnap.Load(); fp != nil {
			snap = *fp
		} else if !s.frozen.Load() {
			fnPtr := s.snapshotFn.Load()
			if fnPtr == nil || *fnPtr == nil {
				return
			}
			snap = (*fnPtr)()
		} else {
			return
		}
		snap.Version = browserTabsSchemaVersion
		compact, err := json.Marshal(snap)
		if err != nil {
			log.Printf("plume: marshal browser tabs snapshot failed: %v", err)
			return
		}
		if bytes.Equal(compact, lastSaved) {
			return
		}
		if err := st.Save(snap); err != nil {
			log.Printf("plume: save browser tabs (%q) failed: %v", path, err)
			return
		}
		lastSaved = compact
	})
	return s
}

func (s *BrowserTabsStore) bindSnapshotFunc(fn func() persistedBrowserTabs) {
	if s == nil || fn == nil {
		return
	}
	s.snapshotFn.Store(&fn)
}

// Load 从磁盘读取已保存的浏览器标签快照；文件损坏时由 jsonstore 自动隔离为 .corrupt-*.bak 并返回空集合。
func (s *BrowserTabsStore) Load() (persistedBrowserTabs, error) {
	if s == nil || s.store == nil {
		return defaultPersistedBrowserTabs(), nil
	}
	loaded, err := s.store.Load()
	if err != nil {
		return defaultPersistedBrowserTabs(), err
	}
	if loaded.Pools == nil {
		loaded.Pools = map[string]persistedBrowserSession{}
	}
	return loaded, nil
}

// SaveAsync 通知后台单协程按当前最新内存状态去重落盘；关停冻结后自动忽略。
func (s *BrowserTabsStore) SaveAsync() {
	if s == nil || s.writer == nil || s.frozen.Load() {
		return
	}
	s.writer.Trigger(struct{}{})
}

// FlushAndClose 先锁定最终有效快照再冻结后续异步写盘并排空后台协程（严防撤租约或清内存覆写空表）。
func (s *BrowserTabsStore) FlushAndClose(finalSnap persistedBrowserTabs) {
	if s == nil {
		return
	}
	s.closeOnce.Do(func() {
		cp := finalSnap
		s.finalSnap.Store(&cp)
		s.frozen.Store(true)
		if s.writer != nil {
			s.writer.Trigger(struct{}{})
			s.writer.Close()
		}
	})
}

// AttachTabsStore 为 BrowserManager 绑定持久化标签存储并将历史合法标签以全休眠态注回内存。
func (m *BrowserManager) AttachTabsStore(store *BrowserTabsStore) {
	if m == nil || store == nil {
		return
	}
	store.bindSnapshotFunc(m.snapshotPersistedTabs)
	m.tabsStore = store
	loaded, err := store.Load()
	if err != nil {
		log.Printf("plume: load browser tabs (%q) failed: %v", store.path, err)
		return
	}
	if len(loaded.Pools) == 0 {
		return
	}
	var maxSeq int64
	restoredCount := 0
	m.mutate(func(next *browserManagerState) bool {
		maxSeq, restoredCount = hydrateDormantTabsLocked(next, store.dataDir, loaded)
		return restoredCount > 0
	})
	for {
		cur := m.nextTabSeq.Load()
		if maxSeq <= cur || m.nextTabSeq.CompareAndSwap(cur, maxSeq) {
			break
		}
	}
}

func hydrateDormantTabsLocked(st *browserManagerState, dataDir string, loaded persistedBrowserTabs) (int64, int) {
	var maxSeq int64
	restoredTotal := 0
	for rawSID, sess := range loaded.Pools {
		sid := strings.TrimSpace(rawSID)
		if sid == "" || sid == "_default" || len(sess.Tabs) == 0 {
			continue
		}
		if existing := st.sessions[sid]; existing != nil && len(existing.tabs) > 0 {
			continue
		}
		tabs := make([]*managedTab, 0, min(len(sess.Tabs), MaxTabsPerSession))
		seenID := make(map[string]bool, len(sess.Tabs))
		seenURL := make(map[string]bool, len(sess.Tabs))
		for _, item := range sess.Tabs {
			if len(tabs) >= MaxTabsPerSession {
				break
			}
			target, ok := revalidatePersistedTabTarget(item, dataDir)
			if !ok {
				continue
			}
			wkey := strings.TrimSpace(item.WindowKey)
			urlKey := CanonicalURLKey(target.URL)
			dedupKey := wkey + "\x00" + urlKey
			if urlKey != "" && seenURL[dedupKey] {
				continue
			}
			id := strings.TrimSpace(item.ID)
			if id == "" || seenID[id] {
				maxSeq++
				id = "tab-" + strconv.FormatInt(maxSeq, 10)
			} else if n, ok := parseTabSeq(id); ok && n > maxSeq {
				maxSeq = n
			}
			seenID[id] = true
			if urlKey != "" {
				seenURL[dedupKey] = true
			}
			title := cmp.Or(strings.TrimSpace(item.Title), target.DisplayLabel)
			tabs = append(tabs, &managedTab{
				id:        id,
				sessionID: sid,
				windowKey: wkey,
				target:    target,
				url:       target.URL,
				title:     title,
				viewport:  browserdata.NormalizeViewport(item.Viewport),
				opGate:    make(chan struct{}, 1),
			})
		}
		if len(tabs) == 0 {
			continue
		}
		activeID := strings.TrimSpace(sess.ActiveTabID)
		if !seenID[activeID] {
			activeID = tabs[0].id
		}
		st.sessions[sid] = &sessionPool{
			sessionID:    sid,
			tabs:         tabs,
			userActiveID: activeID,
			agentTabs:    map[string]string{},
			restoredOnly: true,
		}
		restoredTotal += len(tabs)
	}
	return maxSeq, restoredTotal
}

func revalidatePersistedTabTarget(item persistedBrowserTab, dataDir string) (ResolvedTarget, bool) {
	switch item.Kind {
	case TargetHTTP, "":
		rawURL := strings.TrimSpace(item.URL)
		if rawURL == "" || isBlankOrUncommittedURL(rawURL) || strings.HasPrefix(rawURL, LocalScheme+"://") {
			return ResolvedTarget{}, false
		}
		resolved, err := ResolveTarget(rawURL, PolicyOptions{DataDir: dataDir})
		if err != nil || resolved.Kind != TargetHTTP {
			return ResolvedTarget{}, false
		}
		return resolved, true
	case TargetLocalHTML:
		cleanPath := filepath.Clean(strings.TrimSpace(item.LocalPath))
		if cleanPath == "" || cleanPath == "." {
			return ResolvedTarget{}, false
		}
		if resolvedPath, err := filepath.EvalSymlinks(cleanPath); err == nil && strings.TrimSpace(resolvedPath) != "" {
			cleanPath = filepath.Clean(resolvedPath)
		}
		roots := slices.Clone(item.AllowedRoots)
		if err := ValidateLocalHTMLReopen(cleanPath, PolicyOptions{DataDir: dataDir, ExtraRoots: roots}); err != nil {
			return ResolvedTarget{}, false
		}
		// 与 browser_policy.go 保持完全一致的规范 file:// URL，确保审批校验与 BrowserOpen URL 去重命中同一键。
		fileURL := (&url.URL{Scheme: "file", Path: filepath.ToSlash(cleanPath)}).String()
		return ResolvedTarget{
			Kind:            TargetLocalHTML,
			URL:             fileURL,
			LocalPath:       cleanPath,
			ApprovalSubject: "browser:file:" + cleanPath,
			DisplayLabel:    filepath.Base(cleanPath),
			AllowedRoots:    roots,
		}, true
	default:
		return ResolvedTarget{}, false
	}
}

func validateLocalHTMLBeforeWake(target ResolvedTarget, polOpts PolicyOptions) error {
	if target.Kind != TargetLocalHTML {
		return nil
	}
	if err := ValidateLocalHTMLReopen(target.LocalPath, polOpts); err != nil {
		return err
	}
	info, err := os.Stat(target.LocalPath)
	if err != nil || info.IsDir() {
		return ErrInvalidLocalHTML
	}
	return nil
}

func parseTabSeq(id string) (int64, bool) {
	raw, ok := strings.CutPrefix(strings.TrimSpace(id), "tab-")
	if !ok || raw == "" {
		return 0, false
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

func (m *BrowserManager) snapshotPersistedTabs() persistedBrowserTabs {
	snap := defaultPersistedBrowserTabs()
	if m == nil {
		return snap
	}
	st := m.loadState()
	for sid, pool := range st.sessions {
		if sid == "" || sid == "_default" || pool == nil || len(pool.tabs) == 0 {
			continue
		}
		items := make([]persistedBrowserTab, 0, len(pool.tabs))
		for _, t := range pool.tabs {
			if len(items) >= MaxTabsPerSession {
				break
			}
			item, ok := persistedTabFromManaged(t)
			if !ok {
				continue
			}
			items = append(items, item)
		}
		if len(items) == 0 {
			continue
		}
		snap.Pools[sid] = persistedBrowserSession{
			ActiveTabID: pool.userActiveID,
			Tabs:        items,
		}
	}
	return snap
}

func persistedTabFromManaged(t *managedTab) (persistedBrowserTab, bool) {
	if t == nil {
		return persistedBrowserTab{}, false
	}
	title := strings.TrimSpace(t.title)
	liveURL := strings.TrimSpace(t.url)
	if t.handle != nil {
		if hu := strings.TrimSpace(t.handle.URL()); hu != "" && !strings.HasPrefix(hu, LocalScheme+"://") && !isBlankOrUncommittedURL(hu) {
			liveURL = hu
		}
		if ht := strings.TrimSpace(t.handle.Title()); ht != "" {
			title = ht
		}
	}
	switch t.target.Kind {
	case TargetLocalHTML:
		cleanPath := filepath.Clean(strings.TrimSpace(t.target.LocalPath))
		if cleanPath == "" || cleanPath == "." {
			return persistedBrowserTab{}, false
		}
		return persistedBrowserTab{
			ID:           t.id,
			Kind:         TargetLocalHTML,
			LocalPath:    cleanPath,
			AllowedRoots: slices.Clone(t.target.AllowedRoots),
			Title:        cmp.Or(title, t.target.DisplayLabel),
			WindowKey:    t.windowKey,
			Viewport:     t.viewport,
		}, true
	default:
		u := cmp.Or(liveURL, strings.TrimSpace(t.target.URL))
		if u == "" || isBlankOrUncommittedURL(u) || strings.HasPrefix(u, LocalScheme+"://") {
			return persistedBrowserTab{}, false
		}
		return persistedBrowserTab{
			ID:        t.id,
			Kind:      TargetHTTP,
			URL:       u,
			Title:     cmp.Or(title, t.target.DisplayLabel),
			WindowKey: t.windowKey,
			Viewport:  t.viewport,
		}, true
	}
}

func (m *BrowserManager) persistTabsAsync() {
	if m == nil || m.tabsStore == nil {
		return
	}
	m.tabsStore.SaveAsync()
}

// FlushAndStopTabsPersistence 在应用关停清空内存前冻结写入并同步刷出最后一份有效标签快照。
func (m *BrowserManager) FlushAndStopTabsPersistence() {
	if m == nil || m.tabsStore == nil {
		return
	}
	m.tabsStore.FlushAndClose(m.snapshotPersistedTabs())
}

// BindDormantTabLease 为重启恢复的无租约休眠标签动态绑定当前活跃插件租约与面板表面 MountSeq。
func (m *BrowserManager) BindDormantTabLease(sessionID, tabID string, lease Lease, surfaceID string) error {
	if m == nil {
		return nil
	}
	normLease := lease.Normalize()
	if !normLease.Valid() || m.svc == nil {
		return nil
	}
	sid := m.resolvePoolSID(sessionID)
	pool := m.loadState().sessions[sid]
	if pool == nil || len(pool.tabs) == 0 {
		return nil
	}
	targetID := strings.TrimSpace(tabID)
	if targetID == "" {
		targetID = pool.userActiveID
	}
	t := findTab(pool, targetID)
	if t == nil {
		t = pool.tabs[len(pool.tabs)-1]
	}
	if t == nil || t.lease.Valid() {
		return nil
	}
	surf := strings.TrimSpace(t.surfaceID)
	if surf == "" {
		surf = strings.TrimSpace(surfaceID)
	}
	if surf == "" {
		surf = "browser-panel:" + sid
	}
	mountSeq := m.svc.EnsureSurfaceMountSeq(normLease, surf, true)
	if mountSeq == 0 {
		return ErrLeaseRevoked
	}
	m.mutate(func(next *browserManagerState) bool {
		tab := findTab(next.sessions[sid], t.id)
		if tab == nil || tab.lease.Valid() {
			return false
		}
		tab.lease = normLease
		if tab.surfaceID == "" {
			tab.surfaceID = surf
		}
		tab.mountSeq = mountSeq
		return true
	})
	return nil
}

// PruneSessions 仅清除启动恢复的休眠池中不属于 keepSessionIDs 的已删会话并同步回写 tabs.json，
// 绝不误删启动后在异步窗口内新创建的正式会话标签池。
func (m *BrowserManager) PruneSessions(keepSessionIDs map[string]bool) int {
	if m == nil {
		return 0
	}
	var (
		pruned  int
		toClose []BrowserPageHandle
	)
	m.mutate(func(next *browserManagerState) bool {
		pruned = 0
		toClose = toClose[:0]
		for sid, pool := range next.sessions {
			if sid == "" || sid == "_default" || keepSessionIDs[sid] || pool == nil || !pool.restoredOnly {
				continue
			}
			delete(next.sessions, sid)
			delete(next.turnActive, sid)
			delete(next.agentLocks, sid)
			delete(next.approvedOrigins, sid)
			delete(next.approvedFiles, sid)
			delete(next.approvedEvalOrigins, sid)
			if pool != nil {
				for _, t := range pool.tabs {
					t.gen++
					if t.handle != nil {
						toClose = append(toClose, t.handle)
					}
				}
			}
			pruned++
		}
		return pruned > 0
	})
	closeBrowserHandles(toClose)
	if pruned > 0 {
		m.persistTabsAsync()
		m.notifyChange()
	}
	return pruned
}

type routeSyncSchedule struct {
	activeInterval time.Duration
	activeTicks    int
	calmInterval   time.Duration
	calmTicks      int
	idleInterval   time.Duration
}

var defaultRouteSync = routeSyncSchedule{
	activeInterval: 350 * time.Millisecond,
	activeTicks:    14,
	calmInterval:   2 * time.Second,
	calmTicks:      3,
	idleInterval:   5 * time.Second,
}

func (s routeSyncSchedule) delayFor(idleStreak int) time.Duration {
	if idleStreak < s.activeTicks {
		return s.activeInterval
	}
	if idleStreak < s.activeTicks+s.calmTicks {
		return s.calmInterval
	}
	return s.idleInterval
}

// SetMounted 切换当前页签的前台挂载可见态，并在显隐变更时立即唤醒或停钟路由同步协程。
func (p *browserPage) SetMounted(v bool) {
	if p != nil && p.mounted.Swap(v) != v {
		p.wakeRouteSync()
	}
}

func (p *browserPage) wakeRouteSync() {
	if p == nil || p.routeWakeCh == nil {
		return
	}
	select {
	case p.routeWakeCh <- struct{}{}:
	default:
	}
}

func (p *browserPage) startRouteSyncLoop(pg *mygo.Page) {
	if p == nil || pg == nil || p.stopCh == nil {
		return
	}
	go p.runRouteSyncLoop(func() bool {
		if p.activePage() == nil {
			return false
		}
		return p.syncPageRoute(pg, "")
	}, defaultRouteSync)
}

// runRouteSyncLoop 在未挂载时彻底停钟（零唤醒），挂载活跃期按 350ms 跟踪 SPA 路由并随静置逐级退避至 5s。
func (p *browserPage) runRouteSyncLoop(syncOnce func() bool, sched routeSyncSchedule) {
	var timer *time.Timer
	var timerC <-chan time.Time
	defer stopRouteSyncTimer(&timer, &timerC)

	wasMounted := p.mounted.Load()
	idleStreak := 0
	if wasMounted {
		armRouteSyncTimer(&timer, &timerC, sched.activeInterval)
	}

	for {
		select {
		case <-p.stopCh:
			return
		case <-p.routeWakeCh:
			if !p.mounted.Load() {
				wasMounted = false
				idleStreak = 0
				stopRouteSyncTimer(&timer, &timerC)
				continue
			}
			idleStreak = 0
			if !wasMounted {
				wasMounted = true
				syncOnce()
			}
			armRouteSyncTimer(&timer, &timerC, sched.activeInterval)
		case <-timerC:
			timerC = nil
			if !p.mounted.Load() {
				wasMounted = false
				idleStreak = 0
				continue
			}
			if syncOnce() {
				idleStreak = 0
			} else {
				idleStreak++
			}
			armRouteSyncTimer(&timer, &timerC, sched.delayFor(idleStreak))
		}
	}
}

func stopRouteSyncTimer(timer **time.Timer, timerC *<-chan time.Time) {
	if *timer != nil {
		(*timer).Stop()
	}
	*timerC = nil
}

func armRouteSyncTimer(timer **time.Timer, timerC *<-chan time.Time, d time.Duration) {
	if d <= 0 {
		d = time.Millisecond
	}
	if *timer == nil {
		*timer = time.NewTimer(d)
	} else {
		(*timer).Reset(d)
	}
	*timerC = (*timer).C
}
