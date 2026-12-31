// Package marketops 承载插件市场目录/README/安装卸载/自动更新与 PNG 图标异步解码流水线，供 turnhost 复用。
package marketops

import (
	"context"
	"log"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp/store"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/infra/locales"
)

// Deps 封装市场操作对扩展中心状态、turnhost 缓存失效、导航、自动补全失效、MCP 同步与插件宿主刷新的依赖。
type Deps struct {
	Hub                          *stateext.HubState
	InvalidateCache              func(*state.App)
	InvalidateAutocompleteCaches func()
	OpenSession                  func(string)
	UpsertMCPServers             func(*state.App, []store.ServerConfig) error
	DeleteMCPServer              func(*state.App, string) error
	RefreshPlugins               func(context.Context) error
	InspectLocalDir              func(dir string) (stateext.LocalPluginPreview, error)
	OnPluginUninstalled          func(pluginID string)
	SyncHubState                 func()
}

func notifyExtHub(s *state.App, syncHub func()) {
	if syncHub != nil {
		syncHub()
	}
	if s == nil {
		return
	}
	s.PluginsSignals().BumpExtHub()
}

func notifyMarketUI(s *state.App, deps Deps) {
	notifyExtHub(s, deps.SyncHubState)
}

func postUI(s *state.App, fn func()) {
	if s != nil && s.RT != nil {
		s.RT.PostUI(fn)
		return
	}
	fn()
}

func lifeCtxOrBg(s *state.App) context.Context {
	if s != nil && s.RT != nil && s.RT.LifeCtx != nil {
		return s.RT.LifeCtx
	}
	return context.Background()
}

// CollectInstalledPluginMeta 从宿主插件目录快照与设置槽位查询汇总元数据，避免重复读盘 manifest.json。
func CollectInstalledPluginMeta(
	base map[string]stateext.InstalledPluginMeta,
	sources []coremarket.ResolvedPluginSource,
	hasSettings func(string) bool,
) map[string]stateext.InstalledPluginMeta {
	out := map[string]stateext.InstalledPluginMeta{}
	for id, meta := range base {
		out[id] = meta
	}
	for _, src := range sources {
		meta := out[src.ID]
		meta.ID = src.ID
		if meta.Dir == "" {
			meta.Dir = src.Dir
		}
		if meta.Origin == "" {
			meta.Origin = string(src.Origin)
		}
		out[src.ID] = meta
	}
	if hasSettings != nil {
		for id, meta := range out {
			if hasSettings(id) {
				meta.HasSettings, meta.HasInlineSettings = true, true
				out[id] = meta
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func spawnBG(s *state.App, fn func()) {
	if s != nil && s.RT != nil {
		s.RT.Spawn(fn)
		return
	}
	go fn()
}

// CollectProjectOptions 汇总项目列表供插件市场页按项目作用域筛选。
func CollectProjectOptions(s *state.App) []stateext.ProjectOption {
	projects := s.Projects()
	if s == nil || len(projects) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(projects))
	out := make([]stateext.ProjectOption, 0, len(projects))
	for _, pr := range projects {
		if len(pr.Folders) == 0 {
			continue
		}
		dir := filepath.Clean(strings.TrimSpace(pr.Folders[0]))
		if dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		name := strings.TrimSpace(pr.Name)
		if name == "" {
			name = filepath.Base(dir)
		}
		out = append(out, stateext.ProjectOption{ID: pr.ID, Name: name, Path: dir})
	}
	return out
}

// StartPromptInNewChat 切回对话流并把提示词预填到新会话输入框。
func StartPromptInNewChat(s *state.App, deps Deps, promptText string) {
	if s == nil {
		return
	}
	s.AgentRuntime.LeaveExtensions()
	if deps.OpenSession != nil {
		deps.OpenSession("")
	}
	s.Composer.PendingDraft = promptText
	s.Composer.PendingDraftSet = true
	s.Composer.PendingFocus = true
	s.Composer.PendingFocusEnd = true
	cs := s.Composer.ComposerSignals()
	cs.PushDraftSync(promptText, false, false, true)
	cs.BumpDraft()
	s.SyncStageNav()
	sb := s.SidebarSignals()
	sb.BumpSessions()
	sb.BumpShortcuts()
	if deps.SyncHubState != nil {
		deps.SyncHubState()
	}
}

// ResetIconCache 就地清理图标加载失败负缓存，并按需清除本地 file: 图标缓存（不触发信号通知，供视图构建期安全调用）。
func ResetIconCache(hub *stateext.HubState, clearLocalFiles bool) {
	if hub == nil {
		return
	}
	mkt := &hub.Market
	if mkt.IconsFailed != nil {
		clear(mkt.IconsFailed)
	}
	if clearLocalFiles && mkt.Icons != nil {
		for k := range mkt.Icons {
			if strings.HasPrefix(k, "file:") {
				delete(mkt.Icons, k)
			}
		}
	}
	if clearLocalFiles && mkt.IconSVGs != nil {
		for k := range mkt.IconSVGs {
			if strings.HasPrefix(k, "file:") {
				delete(mkt.IconSVGs, k)
			}
		}
	}
}

// ClearIconNegativeCache 清理图标加载失败负缓存，并按需清除本地 file: 图标缓存后触发界面刷新。
func ClearIconNegativeCache(s *state.App, hub *stateext.HubState, clearLocalFiles bool, syncHub func()) {
	if hub == nil {
		return
	}
	ResetIconCache(hub, clearLocalFiles)
	notifyExtHub(s, syncHub)
}

func refreshAfterMutation(s *state.App, deps Deps, toast string) {
	if deps.InvalidateCache != nil {
		deps.InvalidateCache(s)
	}
	if deps.InvalidateAutocompleteCaches != nil {
		deps.InvalidateAutocompleteCaches()
	}
	bumpMarketAutocomplete(s)
	notifyExtHub(s, deps.SyncHubState)
	s.PushToast(ui.Toast{Title: toast, Type: "info"})
}

func bumpMarketAutocomplete(s *state.App) {
	if s == nil {
		return
	}
	for _, cp := range s.DraftPanes() {
		if cp != nil {
			cp.EnsureComposer().ComposerSignals().BumpAutocomplete()
		}
	}
}

// SyncAutoUpdateResult 在主线程同步用户显式触发的批量市场更新结果（包含连接器 MCP 配置同步与缓存失效）。
func SyncAutoUpdateResult(s *state.App, deps Deps, sum coremarket.UpdateAllSummary) {
	if s == nil {
		return
	}
	if deps.Hub != nil && s.RT != nil && s.RT.Ext != nil && s.RT.Ext.MarketStore != nil {
		deps.Hub.Market.Catalog.Installed = s.RT.Ext.MarketStore.ListInstalled()
	}
	if len(sum.MCPServers) > 0 && deps.UpsertMCPServers != nil {
		if err := deps.UpsertMCPServers(s, sum.MCPServers); err != nil && deps.Hub != nil {
			deps.Hub.ActionError = err.Error()
		}
	}
	if len(sum.Failed) > 0 && deps.Hub != nil {
		deps.Hub.ActionError = joinUpdateFailures(sum.Failed)
	}
	if len(sum.NeedsReview) > 0 {
		s.PushToast(ui.Toast{Title: locales.ExtMarketUpdateNeedsReviewToast(len(sum.NeedsReview)), Type: "info"})
	}
	if len(sum.Updated) > 0 {
		refreshAfterMutation(s, deps, locales.ExtMarketUpdatedToast(len(sum.Updated)))
		return
	}
	bumpMarketAutocomplete(s)
	notifyExtHub(s, deps.SyncHubState)
}

// joinUpdateFailures 按条目 ID 排序拼出没更新成的原因；校验不过的包不会再装进目录，不在这里说用户就看不到。
func joinUpdateFailures(failed map[string]error) string {
	lines := make([]string, 0, len(failed))
	for _, id := range slices.Sorted(maps.Keys(failed)) {
		lines = append(lines, id+": "+failed[id].Error())
	}
	return strings.Join(lines, "\n")
}

// SyncUpdateCheckResult 在主线程同步后台只检更新得到的目录快照，用于点亮可更新角标与全部更新按钮。
func SyncUpdateCheckResult(s *state.App, deps Deps, snap coremarket.CatalogSnapshot) {
	if s == nil {
		return
	}
	if s.RT != nil && s.RT.Ext != nil && s.RT.Ext.MarketStore != nil {
		snap.Installed = s.RT.Ext.MarketStore.ListInstalled()
	}
	if deps.Hub == nil {
		return
	}
	deps.Hub.Market.Catalog = snap
	notifyMarketUI(s, deps)
	EnsureMissingIconsAsync(s, deps.Hub, snap.Entries, deps.SyncHubState)
}

// RunUpdateAllAsync 异步触发用户显式点击的市场全量扩展更新检查与安装。
func RunUpdateAllAsync(s *state.App, deps Deps) {
	if s == nil || s.RT == nil || s.RT.Ext == nil || s.RT.Ext.MarketManager == nil || s.RT.Ext.MarketStore == nil {
		return
	}
	if s.RT.Ext.MarketAutoUpdater == nil {
		s.RT.Ext.MarketAutoUpdater = coremarket.NewAutoUpdater(coremarket.AutoUpdaterConfig{
			Manager: s.RT.Ext.MarketManager,
			Store:   s.RT.Ext.MarketStore,
		})
	}
	upd, pctx := s.RT.Ext.MarketAutoUpdater, lifeCtxOrBg(s)
	spawnBG(s, func() {
		sum := upd.RunOnce(pctx, true)
		hasPlugin := false
		for _, it := range sum.Updated {
			if it.Kind == coremarket.KindPlugin {
				hasPlugin = true
				break
			}
		}
		if hasPlugin && deps.RefreshPlugins != nil {
			if rErr := deps.RefreshPlugins(pctx); rErr != nil {
				log.Printf("plume: refresh plugins after update-all failed: %v", rErr)
			}
		}
		postUI(s, func() { SyncAutoUpdateResult(s, deps, sum) })
	})
}

func installedItemEqual(a, b coremarket.InstalledItem) bool {
	return a.ID == b.ID &&
		a.Kind == b.Kind &&
		a.Name == b.Name &&
		a.Description == b.Description &&
		a.Version == b.Version &&
		a.Author == b.Author &&
		a.Category == b.Category &&
		a.SourceID == b.SourceID &&
		a.SourceName == b.SourceName &&
		a.Dir == b.Dir &&
		a.InstalledAt == b.InstalledAt &&
		slices.Equal(a.ServerIDs, b.ServerIDs)
}

// EnsureCatalogAsync 异步拉取或静默增量校验全部已启用市场源，并补全缺失条目图标。
// 冷启动未加载时置 CatalogLoading=true 呈现 1:1 骨架屏；已加载状态下非强制重进则走后台 ETag/SHA-256 增量校验，
// 绝不闪回骨架屏，仅当远端条目、源状态或本机已安装映射发生实质变化时才刷新界面并拉取新增图标。
func EnsureCatalogAsync(s *state.App, hub *stateext.HubState, force bool, syncHub func()) {
	if s == nil || hub == nil || s.RT == nil || s.RT.Ext == nil || s.RT.Ext.MarketManager == nil || hub.Market.CatalogLoading {
		return
	}
	mgr, mktStore, pctx := s.RT.Ext.MarketManager, s.RT.Ext.MarketStore, lifeCtxOrBg(s)
	alreadyLoaded := hub.Market.Catalog.Loaded
	if !force && alreadyLoaded {
		spawnBG(s, func() {
			snap, changed, err := mgr.RevalidateAll(pctx, false)
			if err != nil && len(snap.Entries) == 0 && len(snap.Sources) == 0 {
				return
			}
			var installed map[string]coremarket.InstalledItem
			if mktStore != nil {
				installed = mktStore.ListInstalled()
			}
			postUI(s, func() {
				cur := hub.Market.Catalog
				installedChanged := !maps.EqualFunc(cur.Installed, installed, installedItemEqual)
				sourcesChanged := !slices.Equal(cur.Sources, snap.Sources)
				if !changed && !installedChanged && !sourcesChanged {
					return
				}
				snap.Installed = installed
				hub.Market.Catalog = snap
				notifyExtHub(s, syncHub)
				EnsureMissingIconsAsync(s, hub, snap.Entries, syncHub)
			})
		})
		return
	}
	if !force && !mgr.NeedsRefresh() {
		snap := mgr.Cached()
		if mktStore != nil {
			snap.Installed = mktStore.ListInstalled()
		}
		hub.Market.Catalog = snap
		notifyExtHub(s, syncHub)
		EnsureMissingIconsAsync(s, hub, snap.Entries, syncHub)
		return
	}
	if force {
		ClearIconNegativeCache(s, hub, true, syncHub)
	}
	hub.Market.CatalogLoading = true
	notifyExtHub(s, syncHub)
	spawnBG(s, func() {
		snap, _ := mgr.FetchAll(pctx, force)
		if mktStore != nil {
			snap.Installed = mktStore.ListInstalled()
		}
		postUI(s, func() {
			hub.Market.CatalogLoading = false
			hub.Market.Catalog = snap
			notifyExtHub(s, syncHub)
			EnsureMissingIconsAsync(s, hub, snap.Entries, syncHub)
		})
	})
}

// LoadReadmeAsync 异步按条目所属源加载 README 详情并写入缓存。
func LoadReadmeAsync(s *state.App, hub *stateext.HubState, entry coremarket.Entry, syncHub func()) {
	if s == nil || hub == nil || s.RT == nil || s.RT.Ext == nil || s.RT.Ext.MarketManager == nil || strings.TrimSpace(entry.ReadmeURL) == "" {
		return
	}
	key := entry.ID + "@" + entry.Version
	if _, ok := hub.Market.Readmes[key]; ok {
		return
	}
	hub.Market.ReadmeLoading = entry.ID
	hub.Market.ReadmeError = ""
	notifyExtHub(s, syncHub)
	mgr, pctx := s.RT.Ext.MarketManager, lifeCtxOrBg(s)
	spawnBG(s, func() {
		text, err := mgr.FetchReadme(pctx, entry)
		postUI(s, func() {
			if hub.Market.ReadmeLoading == entry.ID {
				hub.Market.ReadmeLoading = ""
			}
			if err != nil {
				hub.Market.ReadmeError = err.Error()
				notifyExtHub(s, syncHub)
				return
			}
			hub.Market.EnsureInit()
			hub.Market.Readmes[key] = text
			notifyExtHub(s, syncHub)
		})
	})
}

// InstallEntryAsync 异步下载、校验并安装市场条目，在连接器/插件类目下同步 MCP 配置与插件宿主；
// 第三方插件首次安装或更新后权限变多时，只暂存并弹出确认框，等 ResolveCommunityInstall 决定装不装。
func InstallEntryAsync(s *state.App, deps Deps, entry coremarket.Entry) {
	hub := deps.Hub
	if s == nil || hub == nil || s.RT == nil || s.RT.Ext == nil || s.RT.Ext.MarketManager == nil || s.RT.Ext.MarketStore == nil || hub.Market.BusyEntryID != "" {
		return
	}
	client := s.RT.Ext.MarketManager.ClientFor(entry.EffectiveSourceID())
	if client == nil {
		hub.ActionError = locales.ExtMarketSourceClientMissing()
		notifyMarketUI(s, deps)
		return
	}
	hub.Market.BusyEntryID = entry.ID
	hub.ActionError = ""
	notifyMarketUI(s, deps)
	mktStore, pctx := s.RT.Ext.MarketStore, lifeCtxOrBg(s)
	spawnBG(s, func() {
		staged, err := mktStore.Stage(pctx, client, entry)
		if err != nil {
			finishInstall(s, deps, entry, coremarket.InstallResult{}, err)
			return
		}
		if staged.NeedsReview {
			postUI(s, func() {
				hub.Market.BusyEntryID = ""
				hub.Market.OpenCommunityConfirm(staged)
				notifyMarketUI(s, deps)
			})
			return
		}
		res, err := staged.Commit()
		finishInstall(s, deps, entry, res, err)
	})
}

// ResolveCommunityInstall 处理第三方插件确认框的结果：同意就替换旧版本并刷新插件宿主，否则清掉暂存的安装包。
func ResolveCommunityInstall(s *state.App, deps Deps, staged *coremarket.StagedInstall, accepted bool) {
	hub := deps.Hub
	if s == nil || s.RT == nil || s.RT.Ext == nil || hub == nil || staged == nil {
		return
	}
	if !accepted {
		spawnBG(s, func() {
			if err := staged.Discard(); err != nil {
				log.Printf("plume: discard staged plugin %q failed: %v", staged.Entry.ID, err)
			}
		})
		return
	}
	hub.Market.BusyEntryID = staged.Entry.ID
	hub.ActionError = ""
	notifyMarketUI(s, deps)
	spawnBG(s, func() {
		res, err := staged.Commit()
		finishInstall(s, deps, staged.Entry, res, err)
	})
}

// finishInstall 在后台协程收尾一次安装：成功的插件先刷新宿主，再回主线程同步 MCP 配置、已装列表和提示。
func finishInstall(s *state.App, deps Deps, entry coremarket.Entry, res coremarket.InstallResult, err error) {
	hub := deps.Hub
	if err == nil && entry.Kind == coremarket.KindPlugin && deps.RefreshPlugins != nil {
		if rErr := deps.RefreshPlugins(lifeCtxOrBg(s)); rErr != nil {
			log.Printf("plume: refresh plugins after market install %q failed: %v", entry.ID, rErr)
		}
	}
	installed := s.RT.Ext.MarketStore.ListInstalled()
	postUI(s, func() {
		hub.Market.BusyEntryID = ""
		hub.Market.Catalog.Installed = installed
		if err != nil {
			hub.ActionError = err.Error()
			notifyMarketUI(s, deps)
			return
		}
		if entry.Kind == coremarket.KindConnector && len(res.MCPServers) > 0 && deps.UpsertMCPServers != nil {
			if err := deps.UpsertMCPServers(s, res.MCPServers); err != nil {
				hub.ActionError = err.Error()
				notifyMarketUI(s, deps)
				return
			}
		}
		refreshAfterMutation(s, deps, locales.ExtMarketInstalledToast(entry.Name))
	})
}

// UninstallEntry 异步卸载市场条目、等待插件宿主刷新完成后再回主线程回收 MCP 配置并同步界面状态。
func UninstallEntry(s *state.App, deps Deps, entry coremarket.Entry) {
	hub := deps.Hub
	if s == nil || hub == nil || s.RT == nil || s.RT.Ext == nil || s.RT.Ext.MarketStore == nil || hub.Market.BusyEntryID != "" {
		return
	}
	hub.Market.BusyEntryID = entry.ID
	hub.ActionError = ""
	notifyMarketUI(s, deps)
	mktStore, pctx := s.RT.Ext.MarketStore, lifeCtxOrBg(s)
	spawnBG(s, func() {
		it, err := mktStore.Uninstall(entry.ID)
		needUninstallFallback := false
		if err == nil && it.Kind == coremarket.KindPlugin {
			if deps.RefreshPlugins != nil {
				if rErr := deps.RefreshPlugins(pctx); rErr != nil {
					log.Printf("plume: refresh plugins after market uninstall %q failed: %v", entry.ID, rErr)
					needUninstallFallback = true
				}
			} else {
				needUninstallFallback = true
			}
		}
		installed := mktStore.ListInstalled()
		postUI(s, func() {
			hub.Market.BusyEntryID = ""
			hub.Market.Catalog.Installed = installed
			if err != nil {
				hub.ActionError = err.Error()
				notifyMarketUI(s, deps)
				return
			}
			if it.Kind == coremarket.KindConnector && deps.DeleteMCPServer != nil {
				for _, sid := range it.ServerIDs {
					if delErr := deps.DeleteMCPServer(s, sid); delErr != nil {
						log.Printf("plume: uninstall market connector %q failed: %v", sid, delErr)
					}
				}
			}
			if it.Kind == coremarket.KindPlugin && needUninstallFallback && deps.OnPluginUninstalled != nil {
				deps.OnPluginUninstalled(entry.ID)
			}
			refreshAfterMutation(s, deps, locales.ExtMarketUninstalledToast(entry.Name))
		})
	})
}
