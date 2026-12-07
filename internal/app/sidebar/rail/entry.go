// entry.go 定义 rail 原子业务包的控制器视图壳、最小 Host 契约、顶行导航工具栏与顶部导航切分纯函数。
package rail

import (
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	sidebarext "plume/internal/app/sidebar/extensions"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const shortcutEditSlotHeight, shortcutRowSlotHeight = float32(35), float32(32)

var (
	shortcutEditOpenAnim  = ui.Animation{Spring: ui.SpringOptions{Duration: 260 * time.Millisecond, Bounce: 0.06}, NonMotion: true}
	shortcutEditCloseAnim = ui.Animation{Spring: ui.SpringOptions{Duration: 220 * time.Millisecond, Bounce: 0}, NonMotion: true}
	shortcutRowMotionAnim = shortcutEditCloseAnim
)

func clamp01(v float32) float32 { return min(float32(1), max(float32(0), v)) }

// animateEditProgress 构造入口一与入口二共用的编辑态展开/收起弹簧进度信号，尊重减弱动效瞬切。
func animateEditProgress(openFn func() bool, reduced bool) ui.Reader[float32] {
	initVal := float32(0)
	if ui.Untrack(openFn) {
		initVal = 1
	}
	prog := ui.NewAnimated(initVal, shortcutEditCloseAnim)
	ui.Watch(openFn, func(open, _ bool) {
		if reduced {
			v := float32(0)
			if open {
				v = 1
			}
			prog.Jump(v)
			return
		}
		if open {
			prog.Animate(1, shortcutEditOpenAnim)
		} else {
			prog.Animate(0, shortcutEditCloseAnim)
		}
	})
	return prog
}

// TopToolbarWidth 是 [侧栏开关(28) + 2 + 后退(28) + 2 + 前进(28) + 2 + 搜索(28)] 的固定总宽。
const TopToolbarWidth float32 = 28*4 + 2*3

const (
	topNavItemHeight   = float32(30)
	topNavIconWidth    = float32(34)
	topNavItemGap      = float32(4)
	topNavEditGap      = float32(6)
	topNavExpandedMinW = float32(66)
	topNavExpandedMaxW = float32(130)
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

type view struct {
	*state.App
	host *Host
}

// BuildRail 渲染兼容竖条活动栏配额指示与检索槽位（供独立测试与插件槽位验证使用）。
func BuildRail(a *state.App, h *Host, p theme.Palette, topSpacerH float32) {
	(&view{App: a, host: h.orEmpty()}).buildRail(p, topSpacerH)
}

// BuildRailMeterPopover 渲染环形配额指示器的右侧悬停详情浮层。
func BuildRailMeterPopover(a *state.App, h *Host, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildRailMeterPopover(p)
}

// BuildSessionTreeNodes 按已缓存的父子嵌套树渲染一组会话，项目分组内支持顶层会话拖拽排序。
func BuildSessionTreeNodes(a *state.App, h *Host, keyPrefix string, projectID string, nodes []state.SessionTreeNode, rootIDs []string, draggable bool, now time.Time, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildSessionTreeNodes(keyPrefix, projectID, nodes, rootIDs, draggable, now, p)
}

// BuildSidebar 渲染外置于主舞台左方的无框极简常驻侧栏。
func BuildSidebar(a *state.App, h *Host, p theme.Palette, sidebarW, openProgress, topSpacerH float32) {
	(&view{App: a, host: h.orEmpty()}).buildSidebar(p, sidebarW, openProgress, topSpacerH)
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
		OnChange:  func(float32) { a.Signals.Notify(kit.DomainLayout) },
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

// estimateTopNavLabelWidth 按中英文字符宽度精准估算顶部胶囊文字净宽，左右对称且杜绝单行省略截断。
func estimateTopNavLabelWidth(title string) float32 {
	var w float32
	for _, r := range title {
		if r > 0x7f {
			w += 13.4
		} else {
			w += 7.8
		}
	}
	return min(float32(88), max(float32(28), w+4))
}

func topNavLabelWrapWidth(title string) float32 { return estimateTopNavLabelWidth(title) + 15 }

func topNavExpandedWidth(title string) float32 {
	return min(topNavExpandedMaxW, max(topNavExpandedMinW, float32(9)+16+topNavLabelWrapWidth(title)))
}

func topNavSlotBudgetWidth(item sidebarShortcutItem, activeID string) float32 {
	if item.ID == activeID {
		return topNavExpandedWidth(item.Title)
	}
	return topNavIconWidth
}

// partitionTopNavItems 根据侧栏实时可用宽度与软上限切分顶部横向胶囊栏的直出项与溢出项。
// 永远保证至少展示首位「主页」项；编辑态自动为尾部原地「+」与「完成」按钮预留空间，避免溢出侧栏右缘。
func partitionTopNavItems(items []sidebarShortcutItem, activeID string, availW float32, maxVisible int, editMode bool) (visible, overflow []sidebarShortcutItem) {
	if len(items) == 0 {
		return nil, nil
	}
	if availW <= 0 {
		availW = kit.SidebarDefaultWidth - 20
	}
	if maxVisible <= 0 {
		maxVisible = state.SidebarTopNavMaxVisible
	}
	gap, editReserve := topNavItemGap, float32(0)
	if editMode {
		// 编辑态所有项统一收缩为等宽紧凑图标，既为尾部「+」「完成」留足空间，也让横向拖拽重排手感更规整。
		activeID, gap, editReserve = "", topNavEditGap, 30+topNavEditGap+42+topNavEditGap
	}
	effectiveAvail := max(topNavExpandedMinW, availW-editReserve)

	var totalW float32
	for i, it := range items {
		if i > 0 {
			totalW += gap
		}
		totalW += topNavSlotBudgetWidth(it, activeID)
	}
	if len(items) <= maxVisible && totalW <= effectiveAvail+0.5 {
		return items, nil
	}

	budget := max(topNavExpandedMinW, effectiveAvail-(topNavIconWidth+gap))
	var used float32
	cut := 0
	for i, it := range items {
		if i >= maxVisible {
			break
		}
		need := topNavSlotBudgetWidth(it, activeID)
		if i > 0 {
			need += gap
		}
		if i > 0 && used+need > budget+0.5 {
			break
		}
		used += need
		cut = i + 1
	}
	cut = max(1, cut)
	if cut >= len(items) {
		return items, nil
	}
	return items[:cut], items[cut:]
}

// partitionShortcutListItems 按直出条数上限切分「新对话」下方快捷列表；编辑态临时全部展开以便排序管理。
func partitionShortcutListItems(items []sidebarShortcutItem, maxVisible int, editMode bool) (visible, overflow []sidebarShortcutItem) {
	if len(items) == 0 {
		return nil, nil
	}
	if maxVisible <= 0 {
		maxVisible = state.SidebarShortcutMaxVisible
	}
	if editMode || len(items) <= maxVisible {
		return items, nil
	}
	return items[:maxVisible], items[maxVisible:]
}

func overflowHasActiveAndBadge(items []sidebarShortcutItem, isActive func(string) bool) (activeTitle string, badgeSum int) {
	for _, it := range items {
		if isActive != nil && isActive(it.ID) && activeTitle == "" {
			activeTitle = it.Title
		}
		badgeSum += max(0, it.BadgeCount)
	}
	return activeTitle, badgeSum
}

func truncateNavLabel(str string, maxRunes int) string {
	if utf8.RuneCountInString(str) <= maxRunes {
		return str
	}
	return string([]rune(str)[:maxRunes]) + "…"
}
