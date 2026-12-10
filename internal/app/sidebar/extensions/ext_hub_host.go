// ext_hub_host.go 提供活动栏多页面导航项（BuildRailNavItems）、窗口顶行面包屑（BuildHubTopBar）
// 以及对齐 Electron 原版「插件市场」的主工作区入口（BuildHubPage）：居中 1040px 容器、
// 大标题字分类切换（插件 / 技能 / 连接器）、单行货架筛选条、三类独立搜索与详情页切换。
package extensions

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	extmarket "plume/internal/app/sidebar/extensions/market"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/store"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/core/commands/skills"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/theme"
)

// SyncHubState 转发自 market.SyncHubState，在外部宿主直接修改 HubState 后同步推送至 1.0 信号图。
var SyncHubState = extmarket.SyncHubState

// RailNavHost 描述活动栏多页面导航项所需的外部上下文与切换回调（零 *state.App 耦合）。
type RailNavHost struct {
	Revision            *ui.Signal[uint64]
	SettingsOpen        bool
	SettingsOpenFunc    func() bool
	ExtensionsBadge     int
	ExtensionsBadgeFunc func() int
	Labels              Labels
	Icons               Icons
	OnSelectPage        func(page stateext.SidebarPage)
}

type railNavSignals struct {
	nav  *stateext.SidebarNavState
	page *ui.Signal[stateext.SidebarPage]
	rev  *ui.Signal[uint64]
}

var railNavBridge stateBridge[*stateext.SidebarNavState, *railNavSignals]

func (r *railNavSignals) sync() {
	if r == nil || r.nav == nil {
		return
	}
	r.page.Set(r.nav.Page())
	r.rev.Update(func(v uint64) uint64 { return v + 1 })
}

// SyncRailNavState 在外部宿主直接修改 SidebarNavState 后同步驱动已挂载的活动栏导航按钮。
func SyncRailNavState(nav *stateext.SidebarNavState) {
	if nav != nil {
		railNavBridge.forEach(nav, func(sig *railNavSignals) { sig.sync() })
	}
}

// BuildRailNavItems 在 48px 左侧活动栏主区域渲染「对话」与「插件市场」切换按钮，供 sidebar/rail 一行挂载。
func BuildRailNavItems(nav *stateext.SidebarNavState, host RailNavHost) {
	if nav == nil {
		return
	}
	r := theme.Reader()
	sig := railNavBridge.acquire(nav, func() *railNavSignals {
		return &railNavSignals{nav: nav, page: ui.NewSignal(nav.Page()), rev: ui.NewSignal[uint64](0)}
	})
	extmarket.WatchExternalRevision(host.Revision, sig.sync)
	ic := host.Icons.Resolve()
	chatLabel := liveLocaleLabel(host.Labels.RailChat, locales.Messages.SidebarPageChats)
	extLabel := liveLocaleLabel(host.Labels.RailExtensions, locales.Messages.SidebarNavMarketplace)
	selectPage := func(next stateext.SidebarPage) {
		nav.SwitchTo(next)
		sig.sync()
		if host.OnSelectPage != nil {
			host.OnSelectPage(next)
		}
	}
	isSettingsOpen := func() bool {
		if host.SettingsOpenFunc != nil {
			return host.SettingsOpenFunc()
		}
		return host.SettingsOpen
	}
	readBadge := func() int {
		_ = sig.rev.Get()
		if host.ExtensionsBadgeFunc != nil {
			return host.ExtensionsBadgeFunc()
		}
		return host.ExtensionsBadge
	}
	isPageActive := func(target stateext.SidebarPage) func() bool {
		return extmarket.OnRev(sig.rev, func() bool {
			return !isSettingsOpen() && sig.page.Get() == target
		})
	}
	action.IconButton(action.IconSpec{
		Key:              "rail-nav-chats",
		Icon:             ic.Chat,
		Label:            chatLabel,
		Tooltip:          chatLabel,
		TooltipPlacement: theme.TooltipRight,
		Size:             theme.HeightForm,
		IconSize:         17,
		Radius:           r.Peek().RBtn,
		Tone:             action.IconToneMuted,
		Active:           isPageActive(stateext.PageChats),
		OnClick:          func() { selectPage(stateext.PageChats) },
	})
	action.IconButton(action.IconSpec{
		Key:              "rail-nav-extensions",
		Icon:             ic.Extensions,
		Label:            extLabel,
		Tooltip:          extLabel,
		TooltipPlacement: theme.TooltipRight,
		Size:             theme.HeightForm,
		IconSize:         17,
		Radius:           r.Peek().RBtn,
		Tone:             action.IconToneMuted,
		Active:           isPageActive(stateext.PageExtensions),
		Badge:            readBadge,
		OnClick:          func() { selectPage(stateext.PageExtensions) },
	})
}

// LocalUploadApproval 转发自 market.LocalUploadApproval，便于宿主接线层直接引用。
type LocalUploadApproval = extmarket.LocalUploadApproval

// PluginDetailInfo 描述已发现本地/开发/市场插件的展示与权限元数据，
// 供未收录于在线目录的纯本地插件合成详情页 coremarket.Entry（无磁盘 I/O）。
type PluginDetailInfo struct {
	ID, Name, Description, Version, Author, Homepage, License string
	Runtime, Observe, Manage, Dir                             string
	ProtocolVersion                                           int
	Permissions                                               []string
	HasSettings, HasInlineSettings                            bool
}

// HubHost 向「插件市场」中心页注入全部数据源与业务回调，完全解耦 *state.App。
// 带 Func 后缀的字段与 Revision 为 1.0 可选响应式读源，缺省时回退对应静态字段。
type HubHost struct {
	Revision                            *ui.Signal[uint64]
	WorkspaceDir, PersonalSkillsDir     string
	HasTopWindowHeader, Reduced         bool
	Labels                              Labels
	Icons                               Icons
	Projects                            []stateext.ProjectOption
	ProjectsFunc                        func() []stateext.ProjectOption
	SkillResult                         skills.SkillLoadResult
	SkillResultFunc                     func() skills.SkillLoadResult
	Connectors                          []stateext.ConnectorItem
	ConnectorsFunc                      func() []stateext.ConnectorItem
	Magpie                              stateext.MagpieSummary
	Plugins                             []stateext.PluginReserveEntry
	PluginSources                       []coremarket.ResolvedPluginSource
	PluginSourcesFunc                   func() []coremarket.ResolvedPluginSource
	PluginMeta                          map[string]stateext.InstalledPluginMeta
	PluginMetaFunc                      func() map[string]stateext.InstalledPluginMeta
	PluginDetailMeta                    func(pluginID string) (PluginDetailInfo, bool)
	StewardActivePluginID               string
	StewardActiveFunc                   func() string
	StewardDisplayName                  string
	StewardDisplayNameFunc              func() string
	OnRefresh, OnWriteSkillWithAgent    func()
	OnOpenPersonalSkillsDir             func()
	OnCreatePluginWithAI, OnStopSteward func()
	OnUpdateAllMarket                   func()
	OnOpenURL, OnCopyText               func(string)
	OnSelectProject, OnTryMarketPrompt  func(string)
	OnInspectLocalDir                   func(dir string)
	OnOpenPluginSettings                func(pluginID string)
	OnOpenPath                          func(path string) error
	OnEnsureMarketCatalog               func(force bool)
	OnInstallMarketEntry                func(entry coremarket.Entry)
	OnUninstallMarketEntry              func(entry coremarket.Entry)
	OnLoadMarketReadme                  func(entry coremarket.Entry)
	OnPickLocalPluginDir                func(onPicked func(dir string))
	OnConfirmLocalUpload                func(approval LocalUploadApproval) error
	OnUninstallLocalPlugin              func(pluginID string) error
	OnClaimSteward                      func(pluginID string) error
	BuildPluginInlineSettings           func(pluginID string) bool
	OnToggleSkill                       func(skillPath string, enabled bool) error
	OnToggleCollection                  func(collectionID string, enabled bool) error
	OnSetPreferred                      func(skillName, chosenPath string) error
	OnDiffSkills                        func(winnerPath, shadowedPath string) ([]skills.DiffLine, error)
	OnReadSkillFile                     func(skillPath string) (string, error)
	OnSaveSkillFile                     func(skillPath, content string) error
	OnTrashSkill                        func(skillPath string) error
	OnToggleServer                      func(serverID string, enabled bool) error
	OnTogglePinned                      func(serverID string, pinned bool) error
	OnTogglePerSession                  func(serverID string, perSession bool) error
	OnToggleTrustReadOnly               func(serverID string, trust bool) error
	OnToggleToolAlwaysAllow             func(serverID, subject string, allow bool) error
	OnReconnectServer                   func(serverID string) error
	OnSaveServer                        func(scope store.ConfigScope, editingID string, draft mcp.ServerDraft) error
	OnSavePluginVars                    func(serverID string, vars []mcp.VarDraft) error
	OnDeleteServer                      func(serverID string) error
	OnOAuthLogin, OnCancelOAuth         func(serverID string) error
	OnOAuthLogout                       func(serverID string) error
}

// BuildHubTopBar 在窗口顶行（红绿灯右侧）绘制 Electron 风格面包屑「插件市场 › 分类 [› 详情名]」。
func BuildHubTopBar(st *stateext.HubState, host HubHost) {
	if st == nil {
		return
	}
	st.EnsureInit()
	sig, _ := extmarket.AcquireHubSignals(st)
	extmarket.WatchExternalRevision(host.Revision, sig.SyncFromState)
	lbl := host.Labels.Resolve()
	extmarket.BuildBreadcrumbsDynamic(
		st, liveLocaleLabel(host.Labels.HubRoot, locales.Messages.SidebarNavMarketplace),
		func() string { return hubTabLabel(sig.ActiveTab.Get(), lbl) },
		func() string { return resolveBreadcrumbLeaf(st, host) },
	)
}

// BuildHubPage 渲染对齐 Electron 原版的「插件市场」主工作区。
func BuildHubPage(st *stateext.HubState, host HubHost) {
	if st == nil {
		return
	}
	st.EnsureInit()
	r := theme.Reader()
	themeReduced := theme.ReducedOf(r)
	reducedFn := func() bool { return host.Reduced || themeReduced() }
	sig, _ := extmarket.AcquireHubSignals(st)
	extmarket.WatchExternalRevision(host.Revision, sig.SyncFromState)
	lbl, ic := host.Labels.Resolve(), host.Icons.Resolve()
	if host.OnEnsureMarketCatalog != nil && !st.Market.Catalog.Loaded && !st.Market.CatalogLoading && st.Market.Catalog.CatalogError == "" {
		host.OnEnsureMarketCatalog(false)
	}

	page := ui.Column().Key("ext-hub-page").Style(
		s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0),
		s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Shell })),
	)
	pageSize := page.Size()
	ui.Watch(pageSize.Get, func(sz, _ ui.Size) {
		if sz.Width > 0 {
			st.Market.LastWidth = sz.Width
			sig.ViewWidth.Set(sz.Width)
		}
	})
	colsFn := func() int {
		w := sig.ViewWidth.Get()
		if w <= 0 {
			w = st.Market.LastWidth
		}
		return extmarket.GridColsForWidth(w - 48)
	}

	page.Children(func() {
		if !host.HasTopWindowHeader {
			ui.Row().Key("ext-hub-inline-crumbs").Style(
				s.Width(s.Fill), s.NoShrink(true), s.Padding(theme.Space10, theme.Space24, theme.Space8, theme.Space24),
				s.Align(s.Center), s.BorderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })), s.BorderWidth(0, 0, 1, 0),
			).Children(func() { BuildHubTopBar(st, host) })
		}
		layout.NativeScroll("ext-hub-scroll", st.HubScrollState(), layout.NativeScrollOptions{
			TopInset: 6, BottomInset: 6,
			OnScrollElement: func(sc ui.Element) {
				scSize := sc.Size()
				ui.Watch(scSize.Get, func(sz, _ ui.Size) {
					if sz.Height > 0 {
						st.Market.ScrollViewH = sz.Height
						sig.ScrollViewH.Set(sz.Height)
					}
				})
			},
		}, func() {
			center := ui.Column().Key("ext-hub-center").Style(s.Width(s.Fill), s.Align(s.Center))
			cSize := center.Size()
			ui.Watch(cSize.Get, func(sz, _ ui.Size) {
				if sz.Height > 0 {
					y := center.LayoutBounds().Y
					st.Market.ScrollContentTop, st.Market.ScrollContentReady = y, true
					sig.ScrollContentTop.Set(y)
					sig.ScrollContentReady.Set(true)
					return
				}
				st.Market.ScrollContentReady = false
				sig.ScrollContentReady.Set(false)
			})
			center.Children(func() {
				ui.DynamicOn(func() string { return strings.TrimSpace(sig.FocusedEntryID.Get()) }, func(focusedID string) {
					if focusedID != "" {
						if entry, ok := resolveDetailEntry(st, host, focusedID); ok {
							ui.Column().Key("ext-hub-detail-wrap").Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(0, theme.Space24, theme.Space32+theme.Space16, theme.Space24)).Children(func() {
								buildHubNotices(st, sig, ic)
								extmarket.BuildDetailView(
									st, entry, lookupDetailReadme(st, entry),
									st.Market.ReadmeLoading == entry.ID, st.Market.ReadmeError,
									"其他", detailCallbacksFor(st, sig, host, entry),
								)
							})
							return
						}
					}
					buildHubMainContainer(st, sig, host, colsFn, lbl, ic, reducedFn)
				})
			})
		})
	})
}

func buildHubMainContainer(st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, colsFn func() int, lbl Labels, ic Icons, reducedFn func() bool) {
	initReduced := ui.Untrack(reducedFn)
	extmarket.BuildTabSlideLayout(
		sig.ActiveTab,
		func() float32 {
			if w := sig.ViewWidth.Peek(); w > 0 {
				return w
			}
			return st.Market.LastWidth
		},
		func() float32 {
			if h := sig.ScrollViewH.Get(); h > 0 {
				return h
			}
			return st.Market.ScrollViewH
		},
		initReduced,
		func() { buildMarketKindHeader(st, sig, host, lbl) },
		func(tab stateext.HubTab, interactive bool) {
			extmarket.BuildTabFilterBarFor(st, tab, interactive, "已安装", "全部分类", "更多", "其他")
			if interactive {
				buildHubNotices(st, sig, ic)
			}
			ui.DynamicOn(func() bool { return sig.FilterSignal(tab).Get() == stateext.FilterInstalled }, func(installed bool) {
				switch tab {
				case stateext.TabConnectors:
					if installed {
						buildConnectorsTab(st, sig, host, colsFn, lbl, ic)
						return
					}
					extmarket.BuildCatalogView(st, stateext.TabConnectors, 0, nil, "", "其他", catalogCallbacksForTab(st, sig, host, coremarket.KindConnector, colsFn))
				case stateext.TabPlugins:
					if installed {
						buildPluginsReserveTab(st, sig, host, colsFn, lbl, ic)
						return
					}
					ui.DynamicOn(func() bool {
						_ = sig.Rev.Get()
						return len(coremarket.EntriesByKind(st.Market.Catalog.Entries, coremarket.KindPlugin)) == 0 && !st.Market.CatalogLoading
					}, func(useReserve bool) {
						if useReserve {
							buildPluginsReserveTab(st, sig, host, colsFn, lbl, ic)
							return
						}
						extmarket.BuildCatalogView(st, stateext.TabPlugins, 0, nil, "", "其他", catalogCallbacksForTab(st, sig, host, coremarket.KindPlugin, colsFn))
					})
				default:
					if installed {
						buildSkillsTab(st, sig, host, colsFn, lbl, ic)
						return
					}
					extmarket.BuildCatalogView(st, stateext.TabSkills, 0, nil, "", "其他", catalogCallbacksForTab(st, sig, host, coremarket.KindSkill, colsFn))
				}
			})
		},
	)
}

func buildMarketKindHeader(st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, lbl Labels) {
	extmarket.BuildKindHeader(st, extmarket.KindHeaderSpec{
		TabPluginsLabel: lbl.TabPlugins, TabSkillsLabel: lbl.TabSkills, TabConnectorsLabel: lbl.TabConnectors,
		SearchPlaceholderFunc: func() string {
			if t := sig.ActiveTab.Peek(); t == stateext.TabConnectors {
				return lbl.SearchConnector
			} else if t == stateext.TabSkills {
				return lbl.SearchSkills
			}
			return lbl.SearchPlugins
		},
		ClearSearchLabel: lbl.ClearSearch, RefreshLabel: lbl.Refresh, AddSkillLabel: "添加技能", AddConnectorLabel: lbl.AddConnector,
		PersonalLabel: "个人技能", ProjectsLabel: "项目", WriteSkillLabel: "让 Agent 写一个", WriteSkillDetail: "新建对话并在输入框填入创建技能的引导语",
		OpenSkillDirLabel: "打开个人技能目录", OpenSkillDirDetail: "在文件管理器中查看个人 SKILL.md 目录", ProjectsFunc: host.projects,
		ShowRefresh: host.OnRefresh != nil || host.OnEnsureMarketCatalog != nil,
		ShowProjectFunc: func() bool {
			return sig.ActiveTab.Get() == stateext.TabSkills && sig.SkillsFilter.Get() == stateext.FilterInstalled
		},
		ShowAddSkillFunc: func() bool {
			return sig.ActiveTab.Get() == stateext.TabSkills && (host.OnWriteSkillWithAgent != nil || host.OnOpenPersonalSkillsDir != nil)
		},
		ShowAddConnFunc: func() bool { return sig.ActiveTab.Get() == stateext.TabConnectors },
		ShowNewPluginFunc: func() bool {
			return sig.ActiveTab.Get() == stateext.TabPlugins && (host.OnCreatePluginWithAI != nil || host.OnPickLocalPluginDir != nil)
		},
		OutdatedCountFunc: func() int {
			_ = sig.Rev.Get()
			return extmarket.CountOutdatedEntriesForSources(st.Market.Catalog, host.pluginSources())
		},
		OnRefresh: func() {
			if host.OnRefresh != nil {
				host.OnRefresh()
			}
			if host.OnEnsureMarketCatalog != nil {
				host.OnEnsureMarketCatalog(true)
			}
		},
		OnSelectProject: host.OnSelectProject, OnWriteSkill: host.OnWriteSkillWithAgent,
		OnOpenSkillDir: host.OnOpenPersonalSkillsDir, OnCreatePlugin: host.OnCreatePluginWithAI,
		OnPickLocalPlugin: func() {
			if host.OnPickLocalPluginDir != nil {
				host.OnPickLocalPluginDir(func(dir string) { extmarket.StartLocalPluginReview(st, dir, host.OnInspectLocalDir) })
			}
		},
		OnUpdateAll: host.OnUpdateAllMarket,
		OnAddConnector: func() {
			st.ActionError = ""
			st.Market.SetFilter(stateext.TabConnectors, stateext.FilterInstalled)
			st.ServerEditor.OpenNew(store.ScopeUser)
			sig.SyncFromState()
		},
	})
}
