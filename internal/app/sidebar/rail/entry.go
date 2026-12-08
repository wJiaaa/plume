// entry.go 定义 rail 原子业务包的控制器视图壳、最小 Host 契约、顶行导航工具栏与顶部导航切分纯函数。
package rail

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	sidebarext "plume/internal/app/sidebar/extensions"
	sidebarproj "plume/internal/app/sidebar/projects"
	railmeters "plume/internal/app/sidebar/rail/meters"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	railMeterOverflowID   = railmeters.OverflowID
	shortcutRowSlotHeight = float32(32)
)

var shortcutRowMotionAnim = ui.Animation{Spring: ui.SpringOptions{Duration: 220 * time.Millisecond, Bounce: 0}, NonMotion: true}

func clamp01(v float32) float32 { return min(float32(1), max(float32(0), v)) }

// TopToolbarWidth 是 [侧栏开关(28) + 2 + 后退(28) + 2 + 前进(28) + 2 + 搜索(28)] 的固定总宽。
const TopToolbarWidth float32 = 28*4 + 2*3

const (
	topNavItemHeight   = float32(30)
	topNavIconWidth    = float32(34)
	topNavItemGap      = float32(4)
	topNavExpandedMinW = float32(66)
	topNavExpandedMaxW = float32(98)
)

// Host 定义侧栏外壳、顶部自定义快捷区、底栏工具与顶行导航区所需的最小跨大域回调与子 Host。
type Host struct {
	Projects *sidebarproj.Host
	Sessions *sidebarsess.Host

	HasModalBackdropOpen          func() bool
	HasUpdateIndicator            func() bool
	IsSessionHighlightedInSidebar func(sessionID string) bool
	OpenPluginSettings            func(pluginID string)
	OpenSession                   func(sessionID string)
	OpenSkinStudio                func()
	OpenUpdateDialog              func()
	SessionWorktreeMark           func(sessionID string) (branch string, detached bool, conflict bool, ok bool)
	StepHistory                   func(delta int)
	ToggleCmdK                    func()
	ToggleSidebarClean            func()
	UnreadNotificationCount       func() int
	UpdateProgressRatio           func() float32
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

func (h *Host) metersHost() *railmeters.Host {
	h = h.orEmpty()
	return &railmeters.Host{
		HasModalBackdropOpen: h.HasModalBackdropOpen,
		OpenPluginSettings:   h.OpenPluginSettings,
	}
}

type view struct {
	*state.App
	host *Host
}

// BuildRail 渲染兼容竖条活动栏配额指示与检索槽位（供独立测试与插件槽位验证使用）。
func BuildRail(a *state.App, h *Host, p theme.Palette, topSpacerH float32) {
	(&view{App: a, host: h.orEmpty()}).buildRail(p, topSpacerH)
}

// buildRail 渲染轻量兼容竖条容器（底部挂接配额环与搜索入口，供独立槽位验证测试使用）。
func (a *view) buildRail(p theme.Palette, topSpacerH float32) {
	m := locales.In(ui.Current().Locale())
	ui.Column().Key("app-rail").Style(
		s.Width(48), s.Height(s.Fill), s.NoShrink(true), s.Background(p.WindowBg),
	).Children(func() {
		if topSpacerH > 0 {
			ui.Box().Style(s.Height(topSpacerH), s.NoShrink(true))
		}
		ui.Box().Style(s.Grow(1))
		ui.Column().Key("rail-bottom").Style(
			s.NoShrink(true), s.Width(s.Fill), s.Align(s.Center), s.Padding(6, 0, 8, 0), s.Gap(6),
		).Children(func() {
			railmeters.BuildRailMeters(a.App, a.host.metersHost(), p)
			ui.Dynamic(func() {
				_ = a.Signals.Watch(kit.DomainOverlays)
				kit.IconButton(p, kit.IconButtonSpec{
					Key: "rail-search", Icon: icons.Search, Label: m.RailSearch(),
					Size: 32, IconSize: 17, Radius: p.RBtn, Tone: kit.IconToneMuted,
					Active: a.Overlays.CmdKOpen,
					OnClick: func() {
						if a.host.ToggleCmdK != nil {
							a.host.ToggleCmdK()
						}
					},
				})
			})
		})
	})
}

// BuildRailMeterPopover 渲染环形配额指示器的悬停详情浮层（顶栏模式向下右对齐，兼容竖条模式向右弹出）。
func BuildRailMeterPopover(a *state.App, h *Host, p theme.Palette) {
	railmeters.BuildPopover(a, h.metersHost(), p)
}

// TopRightMetersReservedWidth 返回顶栏右上角用量环组（含可选分隔线）需要额外预留的横向宽度。
func TopRightMetersReservedWidth(a *state.App, winW float32, withSeparator bool) float32 {
	return railmeters.TopRightReservedWidth(a, winW, withSeparator)
}

// BuildTopRightMeters 在 macOS 顶栏右上角（右侧面板切换钮左侧）浮动渲染紧凑用量环组与溢出 `···` 按钮。
func BuildTopRightMeters(a *state.App, h *Host, p theme.Palette, topBarH, right, winW float32, withSeparator bool) {
	railmeters.BuildTopRight(a, h.metersHost(), p, topBarH, right, winW, withSeparator)
}

// BuildTopRightMetersInline 在 Windows/Linux 顶带右侧内联渲染紧凑用量环组。
func BuildTopRightMetersInline(a *state.App, h *Host, p theme.Palette, winW float32, withSeparator bool) {
	railmeters.BuildTopRightInline(a, h.metersHost(), p, winW, withSeparator)
}

// BuildSessionTreeNodes 按已缓存的父子嵌套树渲染一组会话，项目分组内支持顶层会话拖拽排序。
func BuildSessionTreeNodes(a *state.App, h *Host, keyPrefix string, projectID string, nodes []state.SessionTreeNode, rootIDs []string, draggable bool, now time.Time, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildSessionTreeNodes(keyPrefix, projectID, nodes, rootIDs, draggable, now, p)
}

// SidebarLiveLayout 描述左侧常驻侧栏的响应式几何源，拖拽调宽与开合滑行期间零重建更新样式。
type SidebarLiveLayout struct {
	SidebarW     func() float32
	OpenProgress func() float32
	TopSpacerH   float32
}

// BuildSidebar 渲染外置于主舞台左方的无框极简常驻侧栏。
func BuildSidebar(a *state.App, h *Host, p theme.Palette, sidebarW, openProgress, topSpacerH float32) {
	BuildSidebarLive(a, h, p, SidebarLiveLayout{
		SidebarW:     func() float32 { return sidebarW },
		OpenProgress: func() float32 { return openProgress },
		TopSpacerH:   topSpacerH,
	})
}

// BuildSidebarLive 按响应式几何源渲染左侧常驻侧栏，消除拖拽改宽与开关滑行中的整树重建。
func BuildSidebarLive(a *state.App, h *Host, p theme.Palette, live SidebarLiveLayout) {
	(&view{App: a, host: h.orEmpty()}).buildSidebarLive(p, live)
}

// BuildSidebarDrawer 在窄窗口下把侧栏渲染为覆盖正文的浮层抽屉。
func BuildSidebarDrawer(a *state.App, h *Host, p theme.Palette, topInset float32) {
	(&view{App: a, host: h.orEmpty()}).buildSidebarDrawer(p, topInset)
}

// BuildSidebarShortcutsPicker 渲染紧贴侧栏右缘滑出的「自定义侧栏」快捷功能管理浮层与更多菜单。
func BuildSidebarShortcutsPicker(a *state.App, h *Host, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildSidebarShortcutsPicker(p)
}

// BuildSidebarResizer 渲染侧栏右缘拖拽调宽热区，通过可选信号回写当前宽度与拖动状态。
func BuildSidebarResizer(a *state.App, winW, sidebarW, maxSidebarW, openProgress, topInset float32, widthSig *ui.Signal[float32], activeSig *ui.Signal[bool]) ui.Element {
	return (&view{App: a}).buildSidebarResizer(winW, sidebarW, maxSidebarW, openProgress, topInset, widthSig, activeSig)
}

// BuildTopToolbar 渲染 macOS 红绿灯右侧浮动顶栏导航控制区。
func BuildTopToolbar(a *state.App, h *Host, p theme.Palette, left, topBarH float32) {
	(&view{App: a, host: h.orEmpty()}).buildTopToolbar(p, left, topBarH)
}

// BuildTopToolbarForPage 渲染支持隐藏侧栏开关与挂接 PageToolbar 扩展槽的 macOS 浮动顶栏导航控制区。
func BuildTopToolbarForPage(a *state.App, h *Host, p theme.Palette, left, topBarH float32, showSidebarToggle bool, pageToolbar func()) {
	(&view{App: a, host: h.orEmpty()}).buildTopToolbarForPage(p, left, topBarH, showSidebarToggle, pageToolbar)
}

// BuildTopToolbarControls 渲染跨平台顶带左端并排的侧栏/历史/搜索导航控制区。
func BuildTopToolbarControls(a *state.App, h *Host, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildTopToolbarControls(p)
}

// BuildTopToolbarControlsForPage 渲染支持隐藏侧栏开关与挂接 PageToolbar 扩展槽的顶栏导航控制区。
func BuildTopToolbarControlsForPage(a *state.App, h *Host, p theme.Palette, showSidebarToggle bool, pageToolbar func()) {
	(&view{App: a, host: h.orEmpty()}).buildTopToolbarControlsForPage(p, showSidebarToggle, pageToolbar)
}

// SidebarWidthFor 给出当前窗口宽度下侧栏实际显示的宽度与拖拽上限。
func SidebarWidthFor(a *state.App, windowWidth float32) (width, maxWidth float32) {
	return (&view{App: a}).sidebarWidthFor(windowWidth)
}

func (a *view) sidebarWidthFor(windowWidth float32) (width, maxWidth float32) {
	maxWidth = kit.SidebarMaxWidth
	if windowWidth > 0 {
		maxWidth = max(kit.SidebarMinWidth, min(kit.SidebarMaxWidth, windowWidth-kit.ContentMinWidth-kit.CardInset))
	}
	preferred := state.NormalizeSidebarWidth(a.Prefs.SidebarWidth)
	return min(max(preferred, kit.SidebarMinWidth), maxWidth), maxWidth
}

func (a *view) buildSidebarResizer(winW, sidebarW, maxSidebarW, openProgress, topInset float32, widthSig *ui.Signal[float32], activeSig *ui.Signal[bool]) ui.Element {
	c := ui.Current()
	m := locales.In(c.Locale())
	liveWinW := func() float32 {
		if w := c.Size().Get().Width; w > 0 {
			return w
		}
		return winW
	}
	commit := func() {
		a.SavePreferences()
		a.Signals.Notify(kit.DomainLayout)
	}
	return kit.BuildEdgeResizer(&a.SidebarResizer, kit.EdgeResizerSpec{
		Key: "sidebar-resizer", Label: m.SidebarResizeLabel(),
		Enabled: a.SidebarOpen && openProgress >= 0.99, TopInset: topInset,
		CurWidth: sidebarW, MinWidth: kit.SidebarMinWidth, MaxWidth: maxSidebarW, DefaultWidth: kit.SidebarDefaultWidth,
		Width: widthSig, PrefWidth: &a.Prefs.SidebarWidth, Active: activeSig,
		DynamicBounds: func() (float32, float32, float32, float32) {
			_ = a.Signals.Watch(kit.DomainLayout)
			w, mw := a.sidebarWidthFor(liveWinW())
			return w, kit.SidebarMinWidth, mw, kit.SidebarDefaultWidth
		},
		LeftX:     func(w float32) float32 { return w - 3 },
		Recompute: func() float32 { w, _ := a.sidebarWidthFor(ui.Untrack(liveWinW)); return w },
		OnReset:   commit, OnCommit: commit,
	})
}

// activePageSidebar 返回当前激活独立页对应的自定义左侧栏贡献者（扩展中心或默认对话态返回 nil）。
func (a *view) activePageSidebar(m locales.Messages) (state.RailPageSidebarContributor, string) {
	if a.AgentRuntime.SidebarNav.IsExtensions() || a.Overlays.ActivePluginRailPage == "" || a.RT == nil || a.RT.Plugins == nil {
		return nil, ""
	}
	pageID := a.Overlays.ActivePluginRailPage
	if sc := a.RT.Plugins.RailPageSidebarContributorFor(pageID, m); sc != nil {
		return sc, pageID
	}
	return nil, ""
}

func (a *view) buildTopToolbar(p theme.Palette, left, topBarH float32) {
	a.buildTopToolbarForPage(p, left, topBarH, true, nil)
}

func (a *view) buildTopToolbarForPage(p theme.Palette, left, topBarH float32, showSidebarToggle bool, pageToolbar func()) {
	ui.Row().Key("top-toolbar").Style(
		s.Position(s.Absolute), s.Left(left), s.Top((topBarH-28)/2), s.Height(28), s.ZIndex(30),
		s.Align(s.Center), s.Gap(2),
	).Children(func() { a.buildTopToolbarControlsForPage(p, showSidebarToggle, pageToolbar) })
}

func (a *view) buildTopToolbarControls(p theme.Palette) {
	a.buildTopToolbarControlsForPage(p, true, nil)
}

func (a *view) buildTopToolbarControlsForPage(p theme.Palette, showSidebarToggle bool, pageToolbar func()) {
	m := locales.In(ui.Current().Locale())
	stepNav := func(delta int) {
		a.LeavePluginRailPage()
		a.AgentRuntime.LeaveExtensions()
		sidebarext.SyncRailNavState(&a.AgentRuntime.SidebarNav)
		if a.host.StepHistory != nil {
			a.host.StepHistory(delta)
		}
		a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays, kit.DomainLayout)
	}
	if showSidebarToggle {
		a.buildSidebarToggleButton(p)
	}
	ui.DynamicOn(func() [2]bool {
		_ = a.Signals.Watch(kit.DomainSidebar)
		_ = a.Signals.Watch(kit.DomainLayout)
		return [2]bool{sidebarsess.CanStepHistory(a.App, -1), sidebarsess.CanStepHistory(a.App, 1)}
	}, func(can [2]bool) {
		a.toolbarIconButton("nav-back", m.ToolbarBack(), m.ToolbarBack(), icons.ArrowLeft, !can[0], false, p, func() { stepNav(-1) })
		a.toolbarIconButton("nav-forward", m.ToolbarForward(), m.ToolbarForward(), icons.ArrowRight, !can[1], false, p, func() { stepNav(1) })
	})
	ui.DynamicOn(func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.Overlays.CmdKOpen
	}, func(open bool) {
		a.toolbarIconButton("top-search", m.RailSearch(), m.RailCommandPaletteTooltip(kit.ShortcutLabel("K")), icons.Search, false, open, p, func() {
			if a.host.ToggleCmdK != nil {
				a.host.ToggleCmdK()
			}
		})
	})
	if pageToolbar != nil {
		ui.Row().Key("page-toolbar-slot").Style(s.Height(28), s.Padding(0, 0, 0, 4), s.Align(s.Center), s.Gap(4)).Children(pageToolbar)
	}
}

func (a *view) buildSidebarToggleButton(p theme.Palette) {
	m := locales.In(ui.Current().Locale())
	openFn := func() bool {
		_ = a.Signals.Watch(kit.DomainSidebar)
		_ = a.Signals.Watch(kit.DomainLayout)
		return a.SidebarOpen
	}
	labelFn := func() string {
		if openFn() {
			return m.ToolbarCollapseSidebar(kit.ShortcutLabel("B"))
		}
		return m.ToolbarExpandSidebar(kit.ShortcutLabel("B"))
	}
	kit.SplitPaneToggleButton("sidebar-toggle", labelFn, labelFn, openFn, false, a.ReduceMotion() || p.Reduced, p, func() {
		if a.host.ToggleSidebarClean != nil {
			a.host.ToggleSidebarClean()
		}
	})
}

func (a *view) toolbarIconButton(key, label, tip string, icon *ui.SVG, disabled, active bool, p theme.Palette, onClick func()) {
	kit.IconButton(p, kit.IconButtonSpec{
		Key: key, Icon: icon, Label: label, Tooltip: tip, TooltipPlacement: kit.TooltipBottom,
		Size: 28, IconSize: 15, Radius: p.RBtn, Disabled: disabled, Active: active, OnClick: onClick,
	})
}

// estimateTopNavLabelWidth 按中英文字符宽度精准估算顶部胶囊文字净宽，4 字中文完整展示且长标题克制封顶。
func estimateTopNavLabelWidth(title string) float32 {
	var w float32
	for _, r := range title {
		if r > 0x7f {
			w += 13.2
		} else {
			w += 7.6
		}
	}
	return min(float32(58), max(float32(28), w+4))
}

func topNavLabelWrapWidth(title string) float32 { return estimateTopNavLabelWidth(title) + 15 }

func topNavExpandedWidth(title string) float32 {
	return min(topNavExpandedMaxW, max(topNavExpandedMinW, float32(9)+16+topNavLabelWrapWidth(title)))
}

// partitionTopNavItems 按「恒定可见槽位不变量」切分顶部横向胶囊栏的直出项与溢出项：
// 预算计算仅依赖可见前缀中最宽可能展开胶囊宽，与当前激活项 activeID 彻底解耦，
// 保证点击任意已可见图标时 visible 集合 100% 恒定，绝不挤走左边/相邻项或自身，且零重建打断弹簧动画。
func partitionTopNavItems(items []sidebarShortcutItem, _ string, availW float32, maxVisible int, _ bool) (visible, overflow []sidebarShortcutItem) {
	if len(items) == 0 {
		return nil, nil
	}
	if availW <= 0 {
		availW = kit.SidebarDefaultWidth - 20
	}
	if maxVisible <= 0 {
		maxVisible = state.SidebarTopNavMaxVisible
	}
	gap := topNavItemGap
	worstTotal := func(prefix []sidebarShortcutItem) float32 {
		if len(prefix) == 0 {
			return 0
		}
		var maxExp float32
		for _, it := range prefix {
			if w := topNavExpandedWidth(it.Title); w > maxExp {
				maxExp = w
			}
		}
		return maxExp + float32(len(prefix)-1)*(topNavIconWidth+gap)
	}
	if len(items) <= maxVisible && worstTotal(items) <= availW+0.5 {
		return items, nil
	}

	budget := max(topNavExpandedMinW, availW-(topNavIconWidth+gap))
	limit := min(len(items), maxVisible)
	cut := 1
	for k := 2; k <= limit; k++ {
		if worstTotal(items[:k]) <= budget+0.5 {
			cut = k
		} else {
			break
		}
	}
	if cut >= len(items) {
		return items, nil
	}
	return items[:cut], items[cut:]
}
