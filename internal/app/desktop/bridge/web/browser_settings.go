// browser_settings.go 实现内置浏览器配置的零互斥锁原子存储 BrowserSettingsStore
// （持久化至 plugins-data/plume.browser/browser.json）以及 BrowserManager 的后台标签休眠回收与零空转单次调度。
package web

import (
	"context"
	"log"
	"path/filepath"
	"strings"
	"sync/atomic"

	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/infra/storage/jsonstore"
)

const (
	browserSettingsFileName = "browser.json"
	defaultSearchEngineID   = browserdata.DefaultSearchEngineID
)

// BrowserSettings 复用 browserdata 权威持久化配置结构定义。
type BrowserSettings = browserdata.BrowserSettings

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
	def := browserdata.DefaultBrowserSettings()
	path := BrowserSettingsFilePath(dataDir)
	var store *jsonstore.Store[BrowserSettings]
	if path != "" {
		store = jsonstore.New(jsonstore.Options[BrowserSettings]{
			Path:          path,
			Default:       browserdata.DefaultBrowserSettings,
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
		return browserdata.DefaultBrowserSettings()
	}
	ptr := s.cur.Load()
	if ptr == nil {
		return browserdata.DefaultBrowserSettings()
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
		st := browserdata.DefaultBrowserSettings()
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

func (s *Service) initChromeCleanupIndex() {
	if s == nil || s.browserSettings == nil || s.browserSyncer == nil {
		return
	}
	settingsPath := s.browserSettings.Path()
	if settingsPath == "" {
		return
	}
	if err := s.browserSyncer.LoadCleanupIndex(filepath.Join(filepath.Dir(settingsPath), "chrome-cleanup.json")); err != nil {
		log.Printf("browser chrome cleanup index load error: %v", err)
		errCopy := err
		s.cleanupIndexErr.Store(&errCopy)
	}
}

// CleanupIndexError 返回启动加载 Chrome 清理索引时捕获的脱敏错误（无错为 nil）。
func (s *Service) CleanupIndexError() error {
	if s == nil {
		return nil
	}
	if ptr := s.cleanupIndexErr.Load(); ptr != nil {
		return *ptr
	}
	return nil
}

// ConsumeCleanupIndexError 原子读取并清除一次启动期清理索引异常，供宿主展示单次告警提示。
func (s *Service) ConsumeCleanupIndexError() error {
	if s == nil {
		return nil
	}
	if ptr := s.cleanupIndexErr.Swap(nil); ptr != nil {
		return *ptr
	}
	return nil
}

// ReconcileChromeSyncOnStartup 按持久化设置与清理索引状态准备启动自恢复或残留项清理动作。
func (s *Service) ReconcileChromeSyncOnStartup() func(context.Context) error {
	if s == nil || s.closed.Load() || s.browserSettings == nil || s.browserSyncer == nil {
		return nil
	}
	if s.browserSettings.LoadErr() != nil {
		return nil
	}
	cur := s.browserSettings.Get()
	st := s.browserSyncer.Status()
	switch {
	case cur.ChromeCookieSync && cur.ChromeSyncConfirmed && !st.Paused:
		if s.browserSyncer.IsPolling() && s.browserSyncer.DesiredRunning() {
			return nil
		}
		return s.browserSyncer.RequestConfiguration(true, cur.ChromeProfile)
	case !cur.ChromeCookieSync && st.SyncedCount > 0:
		return s.browserSyncer.RequestConfiguration(false, cur.ChromeProfile)
	default:
		return nil
	}
}
