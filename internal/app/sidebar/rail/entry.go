// entry.go 定义 rail 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package rail

import (
	"time"

	"github.com/egoist/mygo/ui"
	sidebarproj "plume/internal/app/sidebar/projects"
	railmeters "plume/internal/app/sidebar/rail/meters"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const railMeterOverflowID = railmeters.OverflowID

// Host 定义侧栏外壳、顶部自定义快捷区、底栏工具与顶行导航区所需的最小跨大域回调与子 Host。
type Host struct {
	Projects *sidebarproj.Host
	Sessions *sidebarsess.Host

	HasModalBackdropOpen          func() bool
	HasUpdateIndicator            func() bool
	IsSessionHighlightedInSidebar func(sessionID string) bool
	OpenPluginSettings            func(pluginID string)
	OpenSession                   func(sessionID string)
	OpenSkinStudio                func(c *ui.Context)
	OpenUpdateDialog              func()
	SessionWorktreeMark           func(sessionID string) (branch string, detached bool, conflict bool, ok bool)
	StepHistory                   func(delta int)
	ToggleCmdK                    func(c *ui.Context)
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
func BuildRail(a *state.App, h *Host, c *ui.Context, p theme.Palette, topSpacerH float32) {
	(&view{App: a, host: h.orEmpty()}).buildRail(c, p, topSpacerH)
}

// buildRail 渲染轻量兼容竖条容器（底部挂接配额环与搜索入口，供独立槽位验证测试使用）。
func (a *view) buildRail(c *ui.Context, p theme.Palette, topSpacerH float32) {
	m := locales.In(c.Locale())
	ui.Column(c.Key("app-rail")).Width(48).FillHeight().Shrink(0).Background(p.WindowBg).Children(func() {
		if topSpacerH > 0 {
			ui.Box(c).Height(topSpacerH).Shrink(0)
		}
		ui.Box(c).Grow(1)
		ui.Column(c.Key("rail-bottom")).Shrink(0).FillWidth().AlignItems(ui.Center).Padding(6, 0, 8, 0).Gap(6).Children(func() {
			railmeters.BuildRailMeters(a.App, a.host.metersHost(), c, p)
			kit.IconButton(c, p, kit.IconButtonSpec{
				Key:      "rail-search",
				Icon:     icons.Search,
				Label:    m.RailSearch(),
				Size:     32,
				IconSize: 17,
				Radius:   p.RBtn,
				Tone:     kit.IconToneMuted,
				Active:   a.Overlays.CmdKOpen,
				OnClick: func() {
					if a.host.ToggleCmdK != nil {
						a.host.ToggleCmdK(c)
					}
				},
			})
		})
	})
}

// BuildRailMeterPopover 渲染环形配额指示器的悬停详情浮层（顶栏模式向下右对齐，兼容竖条模式向右弹出）。
func BuildRailMeterPopover(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	railmeters.BuildPopover(a, h.metersHost(), c, p)
}

// TopRightMetersReservedWidth 返回顶栏右上角用量环组（含可选分隔线）需要额外预留的横向宽度。
func TopRightMetersReservedWidth(a *state.App, winW float32, withSeparator bool) float32 {
	return railmeters.TopRightReservedWidth(a, winW, withSeparator)
}

// BuildTopRightMeters 在 macOS 顶栏右上角（右侧面板切换钮左侧）浮动渲染紧凑用量环组与溢出 `···` 按钮。
func BuildTopRightMeters(a *state.App, h *Host, c *ui.Context, p theme.Palette, topBarH, right, winW float32, withSeparator bool) {
	railmeters.BuildTopRight(a, h.metersHost(), c, p, topBarH, right, winW, withSeparator)
}

// BuildTopRightMetersInline 在 Windows/Linux 顶带右侧内联渲染紧凑用量环组。
func BuildTopRightMetersInline(a *state.App, h *Host, c *ui.Context, p theme.Palette, winW float32, withSeparator bool) {
	railmeters.BuildTopRightInline(a, h.metersHost(), c, p, winW, withSeparator)
}

func BuildSessionTreeNodes(a *state.App, h *Host, c *ui.Context, keyPrefix string, projectID string, nodes []state.SessionTreeNode, rootIDs []string, draggable bool, now time.Time, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildSessionTreeNodes(c, keyPrefix, projectID, nodes, rootIDs, draggable, now, p)
}

func BuildSidebar(a *state.App, h *Host, c *ui.Context, p theme.Palette, sidebarW, openProgress, topSpacerH float32) {
	(&view{App: a, host: h.orEmpty()}).buildSidebar(c, p, sidebarW, openProgress, topSpacerH)
}

func BuildSidebarDrawer(a *state.App, h *Host, c *ui.Context, p theme.Palette, topInset float32) {
	(&view{App: a, host: h.orEmpty()}).buildSidebarDrawer(c, p, topInset)
}

// BuildSidebarShortcutsPicker 渲染紧贴侧栏右缘滑出的「自定义侧栏」快捷功能管理浮层。
func BuildSidebarShortcutsPicker(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildSidebarShortcutsPicker(c, p)
}

func BuildSidebarResizer(a *state.App, c *ui.Context, winW, sidebarW, maxSidebarW, openProgress, topInset float32) (width float32, active bool) {
	return (&view{App: a}).buildSidebarResizer(c, winW, sidebarW, maxSidebarW, openProgress, topInset)
}

func BuildTopToolbar(a *state.App, h *Host, c *ui.Context, p theme.Palette, left, topBarH float32) {
	(&view{App: a, host: h.orEmpty()}).buildTopToolbar(c, p, left, topBarH)
}

// BuildTopToolbarForPage 渲染支持隐藏侧栏开关与挂接 PageToolbar 扩展槽的 macOS 浮动顶栏导航控制区。
func BuildTopToolbarForPage(a *state.App, h *Host, c *ui.Context, p theme.Palette, left, topBarH float32, showSidebarToggle bool, pageToolbar func()) {
	(&view{App: a, host: h.orEmpty()}).buildTopToolbarForPage(c, p, left, topBarH, showSidebarToggle, pageToolbar)
}

func BuildTopToolbarControls(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildTopToolbarControls(c, p)
}

// BuildTopToolbarControlsForPage 渲染支持隐藏侧栏开关与挂接 PageToolbar 扩展槽的顶栏导航控制区。
func BuildTopToolbarControlsForPage(a *state.App, h *Host, c *ui.Context, p theme.Palette, showSidebarToggle bool, pageToolbar func()) {
	(&view{App: a, host: h.orEmpty()}).buildTopToolbarControlsForPage(c, p, showSidebarToggle, pageToolbar)
}

func SidebarWidthFor(a *state.App, windowWidth float32) (width, maxWidth float32) {
	return (&view{App: a}).sidebarWidthFor(windowWidth)
}
