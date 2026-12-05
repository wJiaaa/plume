// ext_hub_host.go 提供活动栏多页面导航项（BuildRailNavItems）与「扩展 / 插件市场」中心页
// 宿主契约 HubHost、主布局入口 BuildHubPage、顶部面包屑、三类分类切换标签及各自独立的 FocusBind 搜索框。
package extensions

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/store"
	"plume/internal/core/commands/skills"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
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

// BuildRailNavItems 在 48px 左侧活动栏主区域渲染「对话」与「扩展」切换按钮，供 sidebar/rail 一行挂载。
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
		Size: theme.HeightForm, IconSize: 17, Radius: p.RBtn, Tone: action.IconToneMuted,
		Active:  !host.SettingsOpen && cur == stateext.PageChats,
		OnClick: func() { selectPage(stateext.PageChats) },
	})
	action.IconButton(c, p, action.IconSpec{
		Key: "rail-nav-extensions", Icon: ic.Extensions, Label: lbl.RailExtensions, Tooltip: lbl.RailExtensions,
		Size: theme.HeightForm, IconSize: 17, Radius: p.RBtn, Tone: action.IconToneMuted,
		Active: !host.SettingsOpen && cur == stateext.PageExtensions, Badge: host.ExtensionsBadge,
		OnClick: func() { selectPage(stateext.PageExtensions) },
	})
}

// HubHost 向「扩展 / 插件市场」中心页注入全部数据源与业务回调，完全解耦 *state.App。
type HubHost struct {
	WorkspaceDir string
	Reduced      bool
	Labels       Labels
	Icons        Icons

	SkillResult skills.SkillLoadResult
	Connectors  []stateext.ConnectorItem
	Magpie      stateext.MagpieSummary
	Plugins     []stateext.PluginReserveEntry

	OnRefresh  func()
	OnOpenPath func(path string) error
	OnCopyText func(text string)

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

// BuildHubPage 渲染「扩展 / 插件市场」中心页主视图（顶部面包屑 + 三类标签 + 独立搜索框 + 分类主体）。
func BuildHubPage(c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost) {
	if st == nil {
		return
	}
	st.EnsureInit()
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()
	reduced := host.Reduced || p.Reduced

	ui.Column(c.Key("ext-hub-page")).Fill().MinWidth(0).MinHeight(0).Background(p.Shell).Children(func() {
		buildHubHeader(c, p, st, host, lbl, ic)
		buildHubToolbar(c, p, st, host, lbl, ic, reduced)
		buildHubNotices(c, p, st, ic)

		ui.Scroll(c.Key("ext-hub-scroll")).FillWidth().Grow(1).MinHeight(0).
			TrackScroll(&st.HubScroll).ScrollbarStyle(layout.SubtleScrollbarStyle(p, 8)).Children(func() {
			ui.Column(c.Key("ext-hub-body")).FillWidth().
				Padding(theme.Space12, theme.Space20, theme.Space24, theme.Space20).
				Gap(theme.Space16).Children(func() {
				switch st.ActiveTab {
				case stateext.TabConnectors:
					buildConnectorsTab(c, p, st, host, lbl, ic, reduced)
				case stateext.TabPlugins:
					buildPluginsReserveTab(c, p, st, host, lbl, ic)
				default:
					buildSkillsTab(c, p, st, host, lbl, ic, reduced)
				}
			})
		})
	})
}

func buildHubHeader(c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost, lbl Labels, ic Icons) {
	crumbs := st.Breadcrumbs(lbl.HubRoot, hubTabLabel(st.ActiveTab, lbl), collectionLabelByID(host.SkillResult.Collections, st.DrillCollectionID))
	ui.Row(c.Key("ext-hub-header")).FillWidth().Shrink(0).
		Padding(theme.Space12, theme.Space20, theme.Space10, theme.Space20).
		AlignItems(ui.Center).Gap(theme.Space8).
		BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
		ui.Row(c.Key("ext-hub-breadcrumbs")).AlignItems(ui.Center).Gap(theme.Space4).Grow(1).MinWidth(0).Children(func() {
			for i, crumb := range crumbs {
				if i > 0 {
					ui.Icon(c, ic.Chevron).Size(12, 12).TextColor(p.InkFaint).Shrink(0)
				}
				if i == len(crumbs)-1 {
					ui.Text(c, crumb.Label).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink).SingleLine()
					continue
				}
				item := crumb
				btn := ui.ButtonBase(c.Key("ext-crumb-"+item.ID)).Height(theme.HeightSM).
					Padding(0, theme.Space6).Radius(p.RSM).Cursor(ui.CursorPointer).Label(item.Label)
				bg, fg := ui.Transparent, p.InkMuted
				if btn.Hovered() {
					bg, fg = p.CardHover, p.Ink
				}
				p.Hover(btn.Background(bg))
				btn.OnClick(func() {
					st.SetTab(item.TargetTab)
					if item.DrillCollectionID == "" {
						st.ExitCollection()
					}
				})
				btn.Children(func() {
					ui.Text(c, item.Label).FontSize(theme.FontTitle).FontWeight(theme.WeightMedium).TextColor(fg).SingleLine()
				})
			}
		})

		if host.OnRefresh != nil {
			action.IconButton(c, p, action.IconSpec{
				Key: "ext-hub-refresh", Icon: ic.Refresh, Label: lbl.Refresh, Tooltip: lbl.Refresh,
				Size: theme.HeightMD, IconSize: 14, Radius: p.RBtn,
				OnClick: func() {
					st.ActionError = ""
					st.ActionNotice = ""
					host.OnRefresh()
				},
			})
		}
		if st.ActiveTab == stateext.TabConnectors {
			action.Button(c, p, action.ButtonSpec{
				Key: "ext-hub-add-connector", Label: lbl.AddConnector, Icon: ic.Plus,
				Tone: action.TonePrimary, Size: action.SizeMD,
				OnClick: func() {
					st.ActionError = ""
					st.ServerEditor.OpenNew(store.ScopeUser)
				},
			})
		}
	})
}

func buildHubToolbar(c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost, lbl Labels, ic Icons, reduced bool) {
	ui.Row(c.Key("ext-hub-toolbar")).FillWidth().Shrink(0).
		Padding(theme.Space10, theme.Space20, theme.Space10, theme.Space20).
		Gap(theme.Space12).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
		sel := tabIndex(st.ActiveTab)
		opts := []form.SegmentedOption{
			{Label: fmt.Sprintf("%s (%d)", lbl.TabSkills, len(stateext.VisibleSkills(host.SkillResult, ""))), Icon: ic.Skills},
			{Label: fmt.Sprintf("%s (%d)", lbl.TabConnectors, len(host.Connectors)), Icon: ic.Connectors},
			{Label: fmt.Sprintf("%s (%d)", lbl.TabPlugins, len(host.Plugins)), Icon: ic.Plugins},
		}
		if form.SegmentedOptions(c, p, "ext-hub-tabs", &sel, opts, false, reduced) {
			st.SetTab(indexToTab(sel))
		}
		ui.Spacer(c)
		buildHubIndependentSearch(c, p, st, lbl, ic)
	})
}

// buildHubIndependentSearch 渲染当前页签专属搜索框，绑定独立 Query/Handle/FocusField 并经 FocusBind 实现 Esc 真失焦。
func buildHubIndependentSearch(c *ui.Context, p theme.Palette, st *stateext.HubState, lbl Labels, ic Icons) {
	tab := st.ActiveTab
	queryPtr := st.QueryPtr(tab)
	handle := st.SearchHandleFor(tab)
	focusPtr := st.FocusFieldPtr(tab)
	focusTag := stateext.SearchFocusTag(tab)

	placeholder := lbl.SearchSkills
	if tab == stateext.TabConnectors {
		placeholder = lbl.SearchConnector
	} else if tab == stateext.TabPlugins {
		placeholder = lbl.SearchPlugins
	}

	box := ui.Row(c.Key("ext-search-box-"+string(tab))).Width(280).MaxWidth(340).Height(theme.HeightDefault).
		Padding(0, theme.Space8).Gap(theme.Space6).
		Radius(p.RBtn).Background(p.Card).AlignItems(ui.Center)
	border := p.LineSoft
	if handle.Focused(c) {
		border = p.Accent.Alpha(0.55)
	} else if box.Hovered() {
		border = p.Line
	}
	p.HoverWith(box.Border(1, border), motion.FieldFocus())

	box.Children(func() {
		ui.Icon(c, ic.Search).Size(13, 13).TextColor(p.InkFaint).Shrink(0)
		in := ui.TextInputBase(c.Key("ext-search-input-"+string(tab)), queryPtr).
			Bind(handle).FocusBind(focusPtr, focusTag).
			Label(placeholder).Placeholder(placeholder).PlaceholderColor(p.InkFaint).
			FontSize(theme.FontSmall).TextColor(p.Ink).Grow(1).MinWidth(0).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		in.OnTextKey(func(k ui.TextKey) bool {
			if k.Mods == 0 && k.Key == ui.KeyEscape {
				*focusPtr = ""
				return true
			}
			return false
		})
		if *queryPtr != "" {
			action.IconButton(c, p, action.IconSpec{
				Key: "ext-search-clear-" + string(tab), Icon: ic.Close, Label: lbl.ClearSearch,
				Size: 18, IconSize: 11, Radius: p.RSM,
				OnClick: func() {
					*queryPtr = ""
					*focusPtr = focusTag
				},
			})
		}
	})
}

func buildHubNotices(c *ui.Context, p theme.Palette, st *stateext.HubState, ic Icons) {
	if errMsg := strings.TrimSpace(st.ActionError); errMsg != "" {
		ui.Box(c.Key("ext-hub-err")).FillWidth().Shrink(0).
			Padding(theme.Space8, theme.Space20, 0, theme.Space20).Children(func() {
			feedback.Banner(c, p, feedback.BannerSpec{
				Key: "ext-hub-err-banner", Tone: feedback.BannerDanger, Icon: ic.Alert, Detail: errMsg,
			})
		})
	}
	if note := strings.TrimSpace(st.ActionNotice); note != "" {
		ui.Box(c.Key("ext-hub-note")).FillWidth().Shrink(0).
			Padding(theme.Space8, theme.Space20, 0, theme.Space20).Children(func() {
			feedback.Banner(c, p, feedback.BannerSpec{
				Key: "ext-hub-note-banner", Tone: feedback.BannerInfo, Icon: ic.Check, Detail: note,
			})
		})
	}
}

func applyHubErr(st *stateext.HubState, err error) bool {
	if err != nil {
		st.ActionError = err.Error()
		return false
	}
	st.ActionError = ""
	return true
}

func hubTabLabel(tab stateext.HubTab, lbl Labels) string {
	switch tab {
	case stateext.TabConnectors:
		return lbl.TabConnectors
	case stateext.TabPlugins:
		return lbl.TabPlugins
	default:
		return lbl.TabSkills
	}
}

func tabIndex(tab stateext.HubTab) int {
	switch tab {
	case stateext.TabConnectors:
		return 1
	case stateext.TabPlugins:
		return 2
	default:
		return 0
	}
}

func indexToTab(idx int) stateext.HubTab {
	switch idx {
	case 1:
		return stateext.TabConnectors
	case 2:
		return stateext.TabPlugins
	default:
		return stateext.TabSkills
	}
}

func collectionLabelByID(cols []skills.CollectionSummary, id string) string {
	for _, col := range cols {
		if col.ID == id {
			if strings.TrimSpace(col.Label) != "" {
				return col.Label
			}
			return col.ID
		}
	}
	return id
}
