// browser_settings.go 实现内置浏览器配置的零互斥锁原子存储 BrowserSettingsStore
// （持久化至 plugins-data/plume.browser/browser.json）以及 BrowserManager 的后台标签休眠回收与零空转单次调度。
package web

import (
	"log"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/infra/storage/jsonstore"
)

const (
	browserSettingsFileName = "browser.json"
	defaultSearchEngineID   = browserdata.DefaultSearchEngineID
)

// BrowserSettings 复用 browserdata 权威持久化配置结构定义。
type BrowserSettings = browserdata.BrowserSettings

// DefaultBrowserSettings 返回初始默认浏览器设置。
func DefaultBrowserSettings() BrowserSettings { return browserdata.DefaultBrowserSettings() }

// BrowserSettingsStore 提供无互斥锁、线程安全的 browser.json 读写与变更通知。
type BrowserSettingsStore struct {
	path            string
	store           *jsonstore.Store[BrowserSettings]
	cur             atomic.Pointer[BrowserSettings]
	loadErr         atomic.Pointer[error]
	loadErrNotified atomic.Bool
	ioSem           chan struct{}
	onChange        atomic.Pointer[func(BrowserSettings)]
}

// BrowserSettingsFilePath 返回指定 dataDir 下的 browser.json 完整路径。
func BrowserSettingsFilePath(dataDir string) string {
	base := strings.TrimSpace(dataDir)
	if base == "" {
		return ""
	}
	return filepath.Join(base, "plugins-data", BrowserPluginID, browserSettingsFileName)
}

// NewBrowserSettingsStore 创建配置存储并尝试从磁盘加载既有配置。
func NewBrowserSettingsStore(dataDir string) *BrowserSettingsStore {
	def := DefaultBrowserSettings()
	path := BrowserSettingsFilePath(dataDir)
	var store *jsonstore.Store[BrowserSettings]
	if path != "" {
		store = jsonstore.New(jsonstore.Options[BrowserSettings]{
			Path:          path,
			Default:       DefaultBrowserSettings,
			Normalize:     func(cfg *BrowserSettings) { *cfg = cfg.Normalize() },
			BackupCorrupt: true,
			Indent:        true,
		})
	}
	s := &BrowserSettingsStore{
		path:  path,
		store: store,
		ioSem: make(chan struct{}, 1),
	}
	s.cur.Store(&def)
	if s.store != nil {
		_ = s.Reload()
	}
	return s
}

// LoadErr 返回最近一次磁盘加载 browser.json 遇到的错误；加载正常或后续保存成功后返回 nil。
func (s *BrowserSettingsStore) LoadErr() error {
	if s == nil {
		return nil
	}
	if ptr := s.loadErr.Load(); ptr != nil {
		return *ptr
	}
	return nil
}

// ConsumeLoadErrNotice 仅在首次上报当前加载错误时返回非 nil，供宿主弹出单次提示而保留 LoadErr 保护态。
func (s *BrowserSettingsStore) ConsumeLoadErrNotice() error {
	err := s.LoadErr()
	if err == nil {
		return nil
	}
	if !s.loadErrNotified.CompareAndSwap(false, true) {
		return nil
	}
	return err
}

// SetOnChange 注册配置变更回调。
func (s *BrowserSettingsStore) SetOnChange(fn func(BrowserSettings)) {
	if s == nil {
		return
	}
	if fn == nil {
		s.onChange.Store(nil)
		return
	}
	cp := fn
	s.onChange.Store(&cp)
}

// Path 返回配置文件落盘路径。
func (s *BrowserSettingsStore) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// Get 返回当前设置的深拷贝快照。
func (s *BrowserSettingsStore) Get() BrowserSettings {
	if s == nil {
		return DefaultBrowserSettings()
	}
	ptr := s.cur.Load()
	if ptr == nil {
		return DefaultBrowserSettings()
	}
	return ptr.Clone()
}

// Reload 经统一 jsonstore 从磁盘加载配置；遇到损坏文件自动隔离为 .corrupt-*.bak 并保留 LoadErr。
func (s *BrowserSettingsStore) Reload() error {
	if s == nil || s.store == nil {
		return nil
	}
	loaded, err := s.store.Load()
	if err != nil {
		loadErr := err
		s.loadErr.Store(&loadErr)
		s.loadErrNotified.Store(false)
		return err
	}
	s.loadErr.Store(nil)
	s.loadErrNotified.Store(false)
	norm := loaded.Normalize()
	s.cur.Store(&norm)
	return nil
}

// Update 串行化修改配置并经同一 jsonstore 原子落盘，成功后更新内存、清理被替换/删除的起始页孤儿资产并清除历史加载错误。
func (s *BrowserSettingsStore) Update(fn func(*BrowserSettings)) (BrowserSettings, error) {
	return s.UpdateChecked(func(ds *BrowserSettings) error {
		if fn != nil {
			fn(ds)
		}
		return nil
	})
}

// UpdateChecked 在校验回调返回 nil 时原子落盘新配置并同步清理孤儿起始页资产；校验失败时中止写盘。
func (s *BrowserSettingsStore) UpdateChecked(fn func(*BrowserSettings) error) (BrowserSettings, error) {
	if s == nil {
		st := DefaultBrowserSettings()
		if fn != nil {
			if err := fn(&st); err != nil {
				return st.Normalize(), err
			}
		}
		return st.Normalize(), nil
	}
	s.ioSem <- struct{}{}
	prev := s.Get()
	next := prev.Clone()
	if fn != nil {
		if err := fn(&next); err != nil {
			<-s.ioSem
			return prev, err
		}
	}
	next = next.Normalize()
	if s.store != nil {
		if err := s.store.Save(next); err != nil {
			<-s.ioSem
			return s.Get(), err
		}
		s.loadErr.Store(nil)
		s.loadErrNotified.Store(false)
	}
	stored := next.Clone()
	s.cur.Store(&stored)
	<-s.ioSem
	s.cleanupOrphanAssets(prev.StartPage, next.StartPage)
	if cbPtr := s.onChange.Load(); cbPtr != nil && *cbPtr != nil {
		(*cbPtr)(next)
	}
	return next, nil
}

func (s *BrowserSettingsStore) cleanupOrphanAssets(prev, next StartPageConfig) {
	if s == nil || s.path == "" {
		return
	}
	err := browserdata.CleanupOrphanStartPageAssets(s.StartPageAssetDir("bg"), s.StartPageAssetDir("icons"), prev, next)
	if err != nil {
		log.Printf("browser: cleanup orphan startpage assets: %v", err)
	}
}

// SaveStartPageApp 新增或更新起始页统一收藏/快捷导航应用并原子落盘。
func (s *BrowserSettingsStore) SaveStartPageApp(app StartPageApp) (StartPageApp, BrowserSettings, error) {
	var saved StartPageApp
	st, err := s.UpdateChecked(func(ds *BrowserSettings) error {
		var uErr error
		saved, uErr = ds.SaveStartPageApp(app)
		return uErr
	})
	return saved, st, err
}

// ToggleBookmark 一键收藏或取消收藏指定网址至 browser.json 单轨起始页列表并原子落盘。
func (s *BrowserSettingsStore) ToggleBookmark(title, rawURL string) (bool, StartPageApp, BrowserSettings, error) {
	var added bool
	var changed StartPageApp
	st, err := s.UpdateChecked(func(ds *BrowserSettings) error {
		var tErr error
		added, changed, tErr = ds.ToggleBookmark(title, rawURL)
		return tErr
	})
	return added, changed, st, err
}

// DeleteStartPageApp 按 ID 删除起始页快捷导航应用并原子落盘。
func (s *BrowserSettingsStore) DeleteStartPageApp(id string) (BrowserSettings, error) {
	if strings.TrimSpace(id) == "" {
		return s.Get(), nil
	}
	return s.Update(func(ds *BrowserSettings) { ds.DeleteStartPageApp(id) })
}

// ReorderStartPageApps 将指定 ID 的应用移动到目标索引位置并原子落盘。
func (s *BrowserSettingsStore) ReorderStartPageApps(fromID, toID string) (BrowserSettings, error) {
	if strings.TrimSpace(fromID) == "" || strings.TrimSpace(toID) == "" || fromID == toID {
		return s.Get(), nil
	}
	return s.Update(func(ds *BrowserSettings) { ds.ReorderStartPageApps(fromID, toID) })
}

// UpdateStartPageBackground 原子更新起始页背景与虚化设置。
func (s *BrowserSettingsStore) UpdateStartPageBackground(fn func(*StartPageBackground)) (BrowserSettings, error) {
	return s.Update(func(ds *BrowserSettings) {
		if fn != nil {
			fn(&ds.StartPage.Background)
		}
		ds.StartPage.Background = ds.StartPage.Background.Normalize()
	})
}

// SetSearchEngine 切换当前生效的搜索引擎 ID 并原子落盘。
func (s *BrowserSettingsStore) SetSearchEngine(engineID string) (BrowserSettings, error) {
	id := strings.ToLower(strings.TrimSpace(engineID))
	return s.Update(func(ds *BrowserSettings) { ds.SearchEngine = id })
}

// AddCustomSearchEngine 新增自定义搜索引擎并可选切换为当前引擎。
func (s *BrowserSettingsStore) AddCustomSearchEngine(name, template string, activate bool) (SearchEnginePreset, BrowserSettings, error) {
	var created SearchEnginePreset
	st, err := s.UpdateChecked(func(ds *BrowserSettings) error {
		var addErr error
		created, addErr = ds.AddCustomSearchEngine(name, template, activate)
		return addErr
	})
	return created, st, err
}

// UpdateCustomSearchEngine 修改已有自定义搜索引擎的名称与模板并原子落盘。
func (s *BrowserSettingsStore) UpdateCustomSearchEngine(id, name, template string) (SearchEnginePreset, BrowserSettings, error) {
	var updated SearchEnginePreset
	st, err := s.UpdateChecked(func(ds *BrowserSettings) error {
		var upErr error
		updated, upErr = ds.UpdateCustomSearchEngine(id, name, template)
		return upErr
	})
	return updated, st, err
}

// RemoveCustomSearchEngine 删除自定义搜索引擎；若正好为当前引擎则自动回退默认必应。
func (s *BrowserSettingsStore) RemoveCustomSearchEngine(id string) (BrowserSettings, error) {
	if strings.TrimSpace(id) == "" {
		return s.Get(), nil
	}
	return s.Update(func(ds *BrowserSettings) { ds.RemoveCustomSearchEngine(id) })
}

// StartPageAssetDir 返回起始页本地图片资产目录（<dataDir>/plugins-data/plume.browser/startpage/<kind>）。
func (s *BrowserSettingsStore) StartPageAssetDir(kind string) string {
	p := s.Path()
	if p == "" {
		return ""
	}
	sub := "icons"
	if kind == "bg" {
		sub = "bg"
	}
	return filepath.Join(filepath.Dir(p), "startpage", sub)
}

// SaveStartPageAsset 将用户上传或抓取的图片字节安全原子写入对应起始页资产目录，可选同步清理被替换旧文件。
func (s *BrowserSettingsStore) SaveStartPageAsset(kind, ext string, data []byte, replaceFiles ...string) (string, error) {
	return browserdata.SaveStartPageAssetToDir(s.StartPageAssetDir(kind), kind, ext, data, replaceFiles...)
}

// DeleteStartPageAsset 安全删除起始页资产目录中的指定文件。
func (s *BrowserSettingsStore) DeleteStartPageAsset(kind, fileName string) error {
	return browserdata.DeleteStartPageAssetFromDir(s.StartPageAssetDir(kind), fileName)
}

// ReadStartPageAsset 从起始页本地资产目录安全读取图片字节（严格防路径穿越与软链逃逸）。
func (s *BrowserSettingsStore) ReadStartPageAsset(kind, fileName string) ([]byte, error) {
	return browserdata.ReadStartPageAssetFromDir(s.StartPageAssetDir(kind), kind, fileName)
}

type evictedTabHandle struct {
	sid, tabID string
	targetKind TargetKind
	gen        uint64
	handle     BrowserPageHandle
}

type evictedTabSnapshot struct {
	sid, tabID   string
	targetKind   TargetKind
	gen          uint64
	url, title   string
	fav          *ui.Bitmap
	sessionState []byte
}

func (m *BrowserManager) now() time.Time {
	if m != nil && m.svc != nil {
		return m.svc.now()
	}
	return time.Now()
}

// SleepLimits 返回当前生效的后台标签保活数量上限与空闲休眠时长（默认 5 个 / 20 分钟）。
func (m *BrowserManager) SleepLimits() (maxHidden int, idleTTL time.Duration) {
	if m == nil || !m.sleepLimitsSet.Load() {
		return MaxHiddenBrowserTabs, BrowserTabIdleTTL
	}
	return int(m.maxHiddenTabs.Load()), time.Duration(m.idleTTLNs.Load())
}

// SetSleepLimits 调整后台标签保活数量上限与空闲休眠时长，并立即触发一次休眠扫描与重排。
func (m *BrowserManager) SetSleepLimits(maxHidden int, idleTTL time.Duration) {
	if m == nil {
		return
	}
	m.maxHiddenTabs.Store(int32(max(maxHidden, 0)))
	m.idleTTLNs.Store(int64(max(idleTTL, 0)))
	m.sleepLimitsSet.Store(true)
	m.SweepIdleTabs()
}

// CachedTabFavicon 返回指定标签页休眠前缓存的站点图标位图，使休眠态顶栏标签继续展示真实站点 Logo。
func (m *BrowserManager) CachedTabFavicon(sessionID, tabID string) *ui.Bitmap {
	if m == nil || strings.TrimSpace(tabID) == "" {
		return nil
	}
	t := findTab(m.loadState().sessions[m.resolvePoolSID(sessionID)], strings.TrimSpace(tabID))
	if t == nil {
		return nil
	}
	return t.cachedFavicon
}

// SweepIdleTabs 立即扫描并休眠超出后台保活上限或已到空闲时限的标签，同时按最早到期时间重排单次唤醒定时器。
func (m *BrowserManager) SweepIdleTabs() int {
	if m == nil || m.closed.Load() {
		return 0
	}
	var (
		evicted []evictedTabHandle
		nextDue time.Time
	)
	now := m.now()
	m.mutate(func(next *browserManagerState) bool {
		evicted, nextDue = m.evictExcessTabsLocked(next, now, "", "")
		return len(evicted) > 0
	})
	m.finalizeEvictedTabs(evicted)
	m.scheduleSleepTimer(nextDue)
	return len(evicted)
}

func (m *BrowserManager) evictExcessTabsLocked(st *browserManagerState, now time.Time, keepSID, keepTabID string) ([]evictedTabHandle, time.Time) {
	evicted := evictExcessSessionsLocked(st, keepSID, keepTabID)
	maxHidden, idleTTL := m.SleepLimits()
	candidates := collectSleepCandidates(st, now, maxHidden, keepSID, keepTabID, true)
	toSleep, nextDue := browserdata.SelectSleepingTabs(candidates, maxHidden, idleTTL, now)
	for _, key := range toSleep {
		t := findTab(st.sessions[key.SessionID], key.TabID)
		if ev, ok := detachTabForSleepLocked(key.SessionID, t); ok {
			evicted = append(evicted, ev)
		}
	}
	return evicted, nextDue
}

func collectSleepCandidates(st *browserManagerState, now time.Time, maxHidden int, keepSID, keepTabID string, stampZeroSeen bool) []browserdata.SleepTabCandidate {
	visibleTabs := collectVisibleTabsLocked(st)
	var candidates []browserdata.SleepTabCandidate
	for sid, pool := range st.sessions {
		for _, t := range pool.tabs {
			if isTabSleepExempt(st, sid, t, visibleTabs) || (maxHidden == 0 && sid == keepSID && t.id == keepTabID) {
				continue
			}
			seen := t.seenAt
			if seen.IsZero() {
				seen = now
				if stampZeroSeen {
					t.seenAt = now
				}
			}
			candidates = append(candidates, browserdata.SleepTabCandidate{
				SessionID: sid, TabID: t.id, LastSeenAt: seen, TouchSeq: t.lastTouched,
			})
		}
	}
	return candidates
}

func evictExcessSessionsLocked(st *browserManagerState, keepSID, keepTabID string) []evictedTabHandle {
	var evictable []browserdata.SleepSessionCandidate
	for sid, pool := range st.sessions {
		if st.turnActive[sid] || len(pool.visibleSurfaces) > 0 {
			continue
		}
		for _, t := range pool.tabs {
			if t.loaded && t.handle != nil {
				evictable = append(evictable, browserdata.SleepSessionCandidate{SessionID: sid, TouchSeq: pool.lastTouched})
				break
			}
		}
	}
	excess := browserdata.SelectExcessSessions(evictable, MaxWarmSessions)
	var evicted []evictedTabHandle
	for _, sid := range excess {
		for _, t := range st.sessions[sid].tabs {
			if isSessionTabProtectedFromEvict(sid, t, keepSID, keepTabID) {
				continue
			}
			if ev, ok := detachTabForSleepLocked(sid, t); ok {
				evicted = append(evicted, ev)
			}
		}
	}
	return evicted
}

func isSessionTabProtectedFromEvict(sid string, t *managedTab, keepSID, keepTabID string) bool {
	if t == nil || t.handle == nil {
		return true
	}
	if (sid == keepSID && t.id == keepTabID) || len(t.leases) > 0 || t.creating {
		return true
	}
	return isHandlePlayingAudio(t.handle) || hasPendingSecurityPrompt(t.handle)
}

func isHandlePlayingAudio(h BrowserPageHandle) bool {
	mp, ok := h.(MediaControlPage)
	return ok && mp != nil && mp.IsAudible() && !mp.IsAudioMuted()
}

func isTabSleepExempt(st *browserManagerState, sid string, t *managedTab, visibleTabs map[browserdata.SleepTabKey]struct{}) bool {
	if t == nil || !t.loaded || t.handle == nil || t.creating || st.turnActive[sid] || len(t.leases) > 0 {
		return true
	}
	if _, vis := visibleTabs[browserdata.SleepTabKey{SessionID: sid, TabID: t.id}]; vis {
		return true
	}
	return isHandlePlayingAudio(t.handle) || hasPendingSecurityPrompt(t.handle)
}

func (m *BrowserManager) applySurfaceVisibilityLocked(next *browserManagerState, sid, surf string, visible bool, now time.Time) ([]evictedTabHandle, time.Time, bool) {
	pool := next.sessions[sid]
	if pool == nil {
		if !visible {
			return nil, time.Time{}, false
		}
		pool = ensurePool(next, sid)
	}
	if visible {
		if pool.visibleSurfaces == nil {
			pool.visibleSurfaces = map[string]bool{}
		}
		changed := !pool.visibleSurfaces[surf]
		pool.visibleSurfaces[surf] = true
		if act := findTab(pool, pool.activeIDForSurface(surf)); act != nil {
			touch := m.touchSeq.Add(1)
			pool.lastTouched, act.lastTouched, act.seenAt = touch, touch, now
			changed = true
		}
		_, nextDue := m.evictExcessTabsLocked(next, now, "", "")
		return nil, nextDue, changed
	}
	if !pool.visibleSurfaces[surf] {
		return nil, time.Time{}, false
	}
	delete(pool.visibleSurfaces, surf)
	if act := findTab(pool, pool.activeIDForSurface(surf)); act != nil {
		act.seenAt = now
	}
	evicted, nextDue := m.evictExcessTabsLocked(next, now, "", "")
	return evicted, nextDue, true
}

func detachTabForSleepLocked(sid string, t *managedTab) (evictedTabHandle, bool) {
	if t == nil || t.handle == nil {
		return evictedTabHandle{}, false
	}
	t.gen++
	ev := evictedTabHandle{sid: sid, tabID: t.id, targetKind: t.target.Kind, gen: t.gen, handle: t.handle}
	t.handle, t.loaded, t.slept = nil, false, true
	t.lastPushedLock = browserdata.LockPushSig{}
	return ev, true
}

func (m *BrowserManager) finalizeEvictedTabs(evicted []evictedTabHandle) {
	if len(evicted) == 0 {
		return
	}
	snaps := make([]evictedTabSnapshot, 0, len(evicted))
	for _, ev := range evicted {
		if ev.handle != nil {
			snaps = append(snaps, captureAndCloseEvictedTab(ev))
		}
	}
	if len(snaps) == 0 {
		return
	}
	var dataDir string
	if m.tabsStore != nil {
		dataDir = m.tabsStore.dataDir
	}
	metaChanged := false
	m.mutate(func(next *browserManagerState) bool {
		metaChanged = false
		applied := false
		for _, snap := range snaps {
			t := findTab(next.sessions[snap.sid], snap.tabID)
			if t == nil || t.gen != snap.gen || t.handle != nil {
				continue
			}
			if applyEvictedSnapshotLocked(t, snap, dataDir) {
				metaChanged = true
			}
			applied = true
		}
		return applied
	})
	if metaChanged {
		m.persistTabsAsync()
	}
	m.notifyChange()
}

// SessionState 抓取当前底层页面的会话状态快照（后退/前进栈与滚动位置），供标签休眠唤醒无感恢复。
func (p *browserPage) SessionState() ([]byte, error) {
	pg := p.activePage()
	if pg == nil {
		return nil, ErrDriverUnavailable
	}
	return pg.SessionState()
}

func captureAndCloseEvictedTab(ev evictedTabHandle) evictedTabSnapshot {
	snap := evictedTabSnapshot{
		sid: ev.sid, tabID: ev.tabID, targetKind: ev.targetKind, gen: ev.gen,
		url: strings.TrimSpace(ev.handle.URL()), title: strings.TrimSpace(ev.handle.Title()),
	}
	if fp, ok := ev.handle.(interface{ Favicon() *ui.Bitmap }); ok && fp != nil {
		snap.fav = fp.Favicon()
	}
	// 仅对 http/https 页面抓取内存级 SessionState；本地 HTML 依赖单次临时令牌，唤醒时由新令牌重新注册。
	if ev.targetKind == TargetHTTP {
		if sp, ok := ev.handle.(SessionStatePage); ok && sp != nil {
			if state, err := sp.SessionState(); err == nil && len(state) > 0 {
				snap.sessionState = state
			}
		}
	}
	ev.handle.Close()
	return snap
}

func applyEvictedSnapshotLocked(t *managedTab, snap evictedTabSnapshot, dataDir string) bool {
	metaChanged := false
	if snap.url != "" && !strings.HasPrefix(snap.url, LocalScheme+"://") && !isBlankOrUncommittedURL(snap.url) && t.url != snap.url {
		t.url = snap.url
		if t.target.Kind == TargetHTTP {
			if res, err := ResolveTarget(snap.url, PolicyOptions{DataDir: dataDir}); err == nil && res.Kind == TargetHTTP {
				t.target = res
			}
		}
		metaChanged = true
	}
	if snap.title != "" && t.title != snap.title {
		t.title = snap.title
		metaChanged = true
	}
	if snap.fav != nil {
		t.cachedFavicon = snap.fav
	}
	if len(snap.sessionState) > 0 {
		t.sessionState = snap.sessionState
	}
	return metaChanged
}

func (m *BrowserManager) scheduleSleepTimer(due time.Time) {
	if m == nil || m.closed.Load() {
		return
	}
	m.sleepTimer.Schedule(due, m.now(), func() { m.SweepIdleTabs() })
}

func (m *BrowserManager) cancelSleepTimer() {
	if m != nil {
		m.sleepTimer.Close()
	}
}

func (m *BrowserManager) rescheduleSleepTimerFromState() {
	if m == nil || m.closed.Load() {
		return
	}
	maxHidden, idleTTL := m.SleepLimits()
	if idleTTL <= 0 {
		m.sleepTimer.Cancel()
		return
	}
	now := m.now()
	candidates := collectSleepCandidates(m.loadState(), now, maxHidden, "", "", false)
	_, nextDue := browserdata.SelectSleepingTabs(candidates, maxHidden, idleTTL, now)
	m.scheduleSleepTimer(nextDue)
}
