// ext_hub_host.go 提供活动栏多页面导航项（BuildRailNavItems）、窗口顶行面包屑（BuildHubTopBar）
// 以及对齐 Electron 原版「插件市场」的主工作区入口（BuildHubPage）：居中 1040px 容器、
// 大标题字分类切换（插件 / 技能 / 连接器）、单行货架筛选条、三类独立搜索与详情页切换。
package extensions

import (
	"strings"

	"github.com/egoist/mygo/ui"

	extmarket "plume/internal/app/sidebar/extensions/market"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/store"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/core/commands/skills"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/theme"
)

// RailNavHost 描述活动栏多页面导航项所需的外部上下文与切换回调（零 *state.App 耦合）。
type RailNavHost struct {
	SettingsOpen    bool
	ExtensionsBadge int
	Labels          Labels
	Icons           Icons
	OnSelectPage    func(page stateext.SidebarPage)
}

// BuildRailNavItems 在 48px 左侧活动栏主区域渲染「对话」与「插件市场」切换按钮，供 sidebar/rail 一行挂载。
func BuildRailNavItems(c *ui.Context, p theme.Palette, nav *stateext.SidebarNavState, host RailNavHost) {
	if nav == nil {
		return
	}
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()
	cur := nav.Page()
	selectPage := func(next stateext.SidebarPage) {
		nav.SwitchTo(next)
		if host.OnSelectPage != nil {
			host.OnSelectPage(next)
		}
	}
	action.IconButton(c, p, action.IconSpec{
		Key: "rail-nav-chats", Icon: ic.Chat, Label: lbl.RailChat, Tooltip: lbl.RailChat,
		TooltipPlacement: theme.TooltipRight, AnimatedIcon: true,
		Size: theme.HeightForm, IconSize: 17, Radius: p.RBtn, Tone: action.IconToneMuted,
		Active:  !host.SettingsOpen && cur == stateext.PageChats,
		OnClick: func() { selectPage(stateext.PageChats) },
	})
	action.IconButton(c, p, action.IconSpec{
		Key: "rail-nav-extensions", Icon: ic.Extensions, Label: lbl.RailExtensions, Tooltip: lbl.RailExtensions,
		TooltipPlacement: theme.TooltipRight, AnimatedIcon: true,
		Size: theme.HeightForm, IconSize: 17, Radius: p.RBtn, Tone: action.IconToneMuted,
		Active: !host.SettingsOpen && cur == stateext.PageExtensions, Badge: host.ExtensionsBadge,
		OnClick: func() { selectPage(stateext.PageExtensions) },
	})
}

// LocalUploadApproval 转发自 market.LocalUploadApproval，便于宿主接线层直接引用。
type LocalUploadApproval = extmarket.LocalUploadApproval

// PluginDetailInfo 描述已发现本地/开发/市场插件的展示与权限元数据，
// 供未收录于在线目录的纯本地插件合成详情页 coremarket.Entry（无磁盘 I/O）。
type PluginDetailInfo struct {
	ID                string
	Name              string
	Description       string
	Version           string
	Author            string
	Homepage          string
	License           string
	Runtime           string
	ProtocolVersion   int
	Observe           string
	Manage            string
	Permissions       []string
	Dir               string
	HasSettings       bool
	HasInlineSettings bool
}

// HubHost 向「插件市场」中心页注入全部数据源与业务回调，完全解耦 *state.App。
type HubHost struct {
	WorkspaceDir       string
	PersonalSkillsDir  string
	HasTopWindowHeader bool
	Reduced            bool
	Labels             Labels
	Icons              Icons

	Projects    []stateext.ProjectOption
	SkillResult skills.SkillLoadResult
	Connectors  []stateext.ConnectorItem
	Magpie      stateext.MagpieSummary
	Plugins     []stateext.PluginReserveEntry

	OnRefresh               func()
	OnOpenPath              func(path string) error
	OnOpenURL               func(rawURL string)
	OnCopyText              func(text string)
	OnSelectProject         func(path string)
	OnWriteSkillWithAgent   func()
	OnOpenPersonalSkillsDir func()

	OnEnsureMarketCatalog     func(force bool)
	OnInstallMarketEntry      func(entry coremarket.Entry)
	OnUninstallMarketEntry    func(entry coremarket.Entry)
	OnLoadMarketReadme        func(entry coremarket.Entry)
	OnTryMarketPrompt         func(prompt string)
	OnCreatePluginWithAI      func()
	OnPickLocalPluginDir      func(onPicked func(dir string))
	OnInspectLocalDir         func(dir string)
	OnConfirmLocalUpload      func(approval LocalUploadApproval) error
	OnInstallLocalPlugin      func(srcDir string) error // 兼容旧接线，优先使用 OnConfirmLocalUpload
	OnUninstallLocalPlugin    func(pluginID string) error
	OnClaimSteward            func(pluginID string) error
	OnStopSteward             func()
	OnOpenPluginSettings      func(pluginID string)
	BuildPluginInlineSettings func(pluginID string, c *ui.Context, p theme.Palette) bool
	OnUpdateAllMarket         func()
	PluginSources             []coremarket.ResolvedPluginSource
	PluginMeta                map[string]stateext.InstalledPluginMeta
	PluginDetailMeta          func(pluginID string) (PluginDetailInfo, bool)
	StewardActivePluginID     string
	StewardDisplayName        string

	OnToggleSkill      func(skillPath string, enabled bool) error
	OnToggleCollection func(collectionID string, enabled bool) error
	OnSetPreferred     func(skillName, chosenPath string) error
	OnDiffSkills       func(winnerPath, shadowedPath string) ([]skills.DiffLine, error)
	OnReadSkillFile    func(skillPath string) (string, error)
	OnSaveSkillFile    func(skillPath, content string) error
	OnTrashSkill       func(skillPath string) error

	OnToggleServer          func(serverID string, enabled bool) error
	OnTogglePinned          func(serverID string, pinned bool) error
	OnTogglePerSession      func(serverID string, perSession bool) error
	OnToggleTrustReadOnly   func(serverID string, trust bool) error
	OnToggleToolAlwaysAllow func(serverID, subject string, allow bool) error
	OnReconnectServer       func(serverID string) error
	OnSaveServer            func(scope store.ConfigScope, editingID string, draft mcp.ServerDraft) error
	OnSavePluginVars        func(serverID string, vars []mcp.VarDraft) error
	OnDeleteServer          func(serverID string) error
	OnOAuthLogin            func(serverID string) error
	OnCancelOAuth           func(serverID string) error
	OnOAuthLogout           func(serverID string) error
}

// BuildHubTopBar 在窗口顶行（红绿灯右侧）绘制 Electron 风格面包屑「插件市场 › 分类 [› 详情名]」。
func BuildHubTopBar(c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost) {
	if st == nil {
		return
	}
	st.EnsureInit()
	lbl := host.Labels.Resolve()
	leaf := resolveBreadcrumbLeaf(st, host)
	extmarket.BuildBreadcrumbs(c, p, st, lbl.HubRoot, hubTabLabel(st.ActiveTab, lbl), leaf)
}

// BuildHubPage 渲染对齐 Electron 原版的「插件市场」主工作区。
func BuildHubPage(c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost) {
	if st == nil {
		return
	}
	st.EnsureInit()
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()
	reduced := host.Reduced || p.Reduced
	p.Reduced = reduced

	if host.OnEnsureMarketCatalog != nil && !st.Market.Catalog.Loaded && !st.Market.CatalogLoading && st.Market.Catalog.CatalogError == "" {
		host.OnEnsureMarketCatalog(false)
	}

	page := ui.Column(c.Key("ext-hub-page")).Fill().MinWidth(0).MinHeight(0).Background(p.Shell)
	if r := page.Bounds(); r.W > 0 {
		st.Market.LastWidth = r.W
	}
	cols := extmarket.GridColsForWidth(st.Market.LastWidth - 48)

	page.Children(func() {
		if !host.HasTopWindowHeader {
			ui.Row(c.Key("ext-hub-inline-crumbs")).FillWidth().Shrink(0).
				Padding(theme.Space10, theme.Space24, theme.Space8, theme.Space24).
				AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
				BuildHubTopBar(c, p, st, host)
			})
		}

		layout.NativeScroll(c, p, "ext-hub-scroll", &st.HubScroll, layout.NativeScrollOptions{
			Reduced:     reduced,
			TopInset:    6,
			BottomInset: 6,
			OnScrollElement: func(sc ui.Element) {
				if sb := sc.LayoutBounds(); sb.H > 0 {
					st.Market.ScrollViewH = sb.H
				}
			},
		}, func() {
			center := ui.Column(c.Key("ext-hub-center")).FillWidth().AlignItems(ui.Center)
			if cb := center.LayoutBounds(); cb.H > 0 {
				st.Market.ScrollContentTop = cb.Y
				st.Market.ScrollContentReady = true
			} else {
				st.Market.ScrollContentReady = false
			}
			center.Children(func() {
				if focusedID := strings.TrimSpace(st.Market.FocusedEntryID); focusedID != "" {
					if entry, ok := resolveDetailEntry(st, host, focusedID); ok {
						ui.Column(c.Key("ext-hub-detail-wrap")).FillWidth().AlignItems(ui.Center).
							Padding(0, theme.Space24, theme.Space32+theme.Space16, theme.Space24).Children(func() {
							buildHubNotices(c, p, st, ic)
							readme := lookupDetailReadme(st, entry)
							extmarket.BuildDetailView(c, p, st, entry, readme, st.Market.ReadmeLoading == entry.ID, st.Market.ReadmeError, "其他", detailCallbacksFor(st, host, entry))
						})
						return
					}
					st.Market.CloseDetail()
				}

				extmarket.BuildTabSlideLayout(c, st.ActiveTab, st.Market.LastWidth, st.Market.ScrollViewH, reduced, func() {
					buildMarketKindHeader(c, p, st, host, lbl)
				}, func(tab stateext.HubTab, interactive bool) {
					extmarket.BuildTabFilterBarFor(c, p, st, tab, interactive, "已安装", "全部分类", "更多", "其他")
					if interactive {
						buildHubNotices(c, p, st, ic)
					}
					switch tab {
					case stateext.TabSkills:
						if st.Market.IsInstalledView(tab) {
							buildSkillsTab(c, p, st, host, cols, lbl, ic, reduced)
						} else {
							entries := coremarket.EntriesByKind(st.Market.Catalog.Entries, coremarket.KindSkill)
							extmarket.BuildCatalogView(c, p, st, tab, cols, entries, st.SkillsQuery, "其他", catalogCallbacks(st, host))
						}
					case stateext.TabConnectors:
						if st.Market.IsInstalledView(tab) {
							buildConnectorsTab(c, p, st, host, cols, lbl, ic, reduced)
						} else {
							entries := coremarket.EntriesByKind(st.Market.Catalog.Entries, coremarket.KindConnector)
							extmarket.BuildCatalogView(c, p, st, tab, cols, entries, st.ConnectorsQuery, "其他", catalogCallbacks(st, host))
						}
					default:
						entries := coremarket.EntriesByKind(st.Market.Catalog.Entries, coremarket.KindPlugin)
						if st.Market.IsInstalledView(tab) || (len(entries) == 0 && !st.Market.CatalogLoading) {
							buildPluginsReserveTab(c, p, st, host, cols, lbl, ic)
						} else {
							extmarket.BuildCatalogView(c, p, st, tab, cols, entries, st.PluginsQuery, "其他", catalogCallbacks(st, host))
						}
					}
				})
			})
		})
	})
}

func buildMarketKindHeader(c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost, lbl Labels) {
	tab := stateext.NormalizeHubTab(st.ActiveTab)
	installed := st.Market.IsInstalledView(tab)
	placeholder := lbl.SearchPlugins
	if tab == stateext.TabSkills {
		placeholder = lbl.SearchSkills
	} else if tab == stateext.TabConnectors {
		placeholder = lbl.SearchConnector
	}

	extmarket.BuildKindHeader(c, p, st, extmarket.KindHeaderSpec{
		TabPluginsLabel:    lbl.TabPlugins,
		TabSkillsLabel:     lbl.TabSkills,
		TabConnectorsLabel: lbl.TabConnectors,
		SearchPlaceholder:  placeholder,
		ClearSearchLabel:   lbl.ClearSearch,
		RefreshLabel:       lbl.Refresh,
		AddSkillLabel:      "添加技能",
		AddConnectorLabel:  lbl.AddConnector,
		PersonalLabel:      "个人技能",
		ProjectsLabel:      "项目",
		WriteSkillLabel:    "让 Agent 写一个",
		WriteSkillDetail:   "新建对话并在输入框填入创建技能的引导语",
		OpenSkillDirLabel:  "打开个人技能目录",
		OpenSkillDirDetail: "在文件管理器中查看个人 SKILL.md 目录",
		Projects:           host.Projects,
		LoadingCatalog:     st.Market.CatalogLoading,
		ShowRefresh:        host.OnRefresh != nil || host.OnEnsureMarketCatalog != nil,
		ShowProject:        tab == stateext.TabSkills && installed,
		ShowAddSkill:       tab == stateext.TabSkills && (host.OnWriteSkillWithAgent != nil || host.OnOpenPersonalSkillsDir != nil),
		ShowAddConn:        tab == stateext.TabConnectors,
		ShowNewPlugin:      tab == stateext.TabPlugins && (host.OnCreatePluginWithAI != nil || host.OnPickLocalPluginDir != nil),
		OutdatedCount:      extmarket.CountOutdatedEntries(st.Market.Catalog),
		OnRefresh: func() {
			if host.OnRefresh != nil {
				host.OnRefresh()
			}
			if host.OnEnsureMarketCatalog != nil {
				host.OnEnsureMarketCatalog(true)
			}
		},
		OnSelectProject: host.OnSelectProject,
		OnWriteSkill:    host.OnWriteSkillWithAgent,
		OnOpenSkillDir:  host.OnOpenPersonalSkillsDir,
		OnCreatePlugin:  host.OnCreatePluginWithAI,
		OnPickLocalPlugin: func() {
			if host.OnPickLocalPluginDir != nil {
				host.OnPickLocalPluginDir(func(dir string) {
					extmarket.StartLocalPluginReview(st, dir, host.OnInspectLocalDir)
				})
			}
		},
		OnUpdateAll: host.OnUpdateAllMarket,
		OnAddConnector: func() {
			st.ActionError = ""
			st.Market.SetFilter(stateext.TabConnectors, stateext.FilterInstalled)
			st.ServerEditor.OpenNew(store.ScopeUser)
		},
	})
}

func detailCallbacksFor(st *stateext.HubState, host HubHost, entry coremarket.Entry) extmarket.DetailCallbacks {
	meta := host.PluginMeta[entry.ID]
	info, _ := lookupPluginDetailInfo(host, entry.ID)
	src, hasSrc := findPluginSource(host.PluginSources, entry.ID)
	pluginDir := firstNonEmpty(meta.Dir, info.Dir, src.Dir)
	hasInlineSettings := meta.HasInlineSettings || info.HasInlineSettings
	cb := extmarket.DetailCallbacks{
		OnBack:                st.Market.CloseDetail,
		OnInstall:             host.OnInstallMarketEntry,
		OnUninstall:           host.OnUninstallMarketEntry,
		OnGoToInstalled:       func(tab stateext.HubTab) { st.SetTab(tab); st.Market.SetFilter(tab, stateext.FilterInstalled) },
		OnTryPrompt:           host.OnTryMarketPrompt,
		OnOpenURL:             host.OnOpenURL,
		PluginDir:             pluginDir,
		Runtime:               firstNonEmpty(meta.Runtime, info.Runtime, entry.Runtime),
		ObserveScope:          firstNonEmpty(meta.Observe, info.Observe),
		ManageScope:           firstNonEmpty(meta.Manage, info.Manage),
		ExtraPermissions:      mergeUniqueStrings(meta.Capabilities, info.Permissions),
		StewardActivePluginID: host.StewardActivePluginID,
		StewardDisplayName:    host.StewardDisplayName,
		HasSettings:           meta.HasSettings || hasInlineSettings || info.HasSettings,
		OnClaimSteward:        host.OnClaimSteward,
		OnStopSteward:         host.OnStopSteward,
		OnOpenPluginSettings:  host.OnOpenPluginSettings,
	}
	if hasSrc && src.Origin == coremarket.OriginLocal && host.OnUninstallLocalPlugin != nil {
		id := entry.ID
		cb.OnUninstallLocal = func() {
			if err := host.OnUninstallLocalPlugin(id); err != nil {
				st.ActionError = err.Error()
				return
			}
			st.Market.CloseDetail()
		}
	}
	if hasInlineSettings && host.BuildPluginInlineSettings != nil {
		id := entry.ID
		cb.BuildInlineSettings = func(ctx *ui.Context, pal theme.Palette) bool {
			return host.BuildPluginInlineSettings(id, ctx, pal)
		}
	}
	return cb
}

func catalogCallbacks(st *stateext.HubState, host HubHost) extmarket.CatalogCallbacks {
	return extmarket.CatalogCallbacks{
		OnOpenDetail: func(entry coremarket.Entry) {
			st.Market.OpenDetail(entry.ID)
			if host.OnLoadMarketReadme != nil {
				host.OnLoadMarketReadme(entry)
			}
		},
		OnInstall: host.OnInstallMarketEntry,
		OnBrowseAll: func() {
			st.Market.SetFilter(st.ActiveTab, stateext.FilterAll)
		},
	}
}

func openPluginDetail(st *stateext.HubState, host HubHost, pluginID string) {
	id := strings.TrimSpace(pluginID)
	if st == nil || id == "" {
		return
	}
	st.Market.OpenDetail(id)
	if host.OnLoadMarketReadme != nil {
		if entry, ok := resolveDetailEntry(st, host, id); ok {
			host.OnLoadMarketReadme(entry)
		}
	}
}

func pluginSourceCardCallbacks(st *stateext.HubState, host HubHost) extmarket.PluginSourceCardCallbacks {
	return extmarket.PluginSourceCardCallbacks{
		OnOpenDetail:     func(id string) { openPluginDetail(st, host, id) },
		OnUninstallLocal: host.OnUninstallLocalPlugin,
	}
}
