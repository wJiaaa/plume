// entry.go 定义 rail 原子业务包的控制器视图壳与对外公开入口。
package rail

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/ui/tokens/theme"
	"time"
)

type view struct {
	*state.App
}

func BuildRail(a *state.App, c *ui.Context, p theme.Palette, topSpacerH float32) {
	(&view{App: a}).buildRail(c, p, topSpacerH)
}

func BuildSessionTreeNodes(a *state.App, c *ui.Context, keyPrefix string, projectID string, nodes []state.SessionTreeNode, rootIDs []string, draggable bool, now time.Time, p theme.Palette) {
	(&view{App: a}).buildSessionTreeNodes(c, keyPrefix, projectID, nodes, rootIDs, draggable, now, p)
}

func BuildSidebar(a *state.App, c *ui.Context, p theme.Palette, innerSidebarW, openProgress float32) {
	(&view{App: a}).buildSidebar(c, p, innerSidebarW, openProgress)
}

func BuildSidebarDrawer(a *state.App, c *ui.Context, p theme.Palette, topInset float32) {
	(&view{App: a}).buildSidebarDrawer(c, p, topInset)
}

func BuildSidebarResizer(a *state.App, c *ui.Context, winW, sidebarW, maxSidebarW, openProgress, topInset float32) (width float32, active bool) {
	return (&view{App: a}).buildSidebarResizer(c, winW, sidebarW, maxSidebarW, openProgress, topInset)
}

func BuildSidebarTopRow(a *state.App, c *ui.Context, p theme.Palette, topBarH, sidebarW, openProgress, toolbarEndX float32, showDivider bool) {
	(&view{App: a}).buildSidebarTopRow(c, p, topBarH, sidebarW, openProgress, toolbarEndX, showDivider)
}

func BuildTopToolbar(a *state.App, c *ui.Context, p theme.Palette, left, topBarH float32) {
	(&view{App: a}).buildTopToolbar(c, p, left, topBarH)
}

// BuildTopToolbarForPage 渲染支持隐藏侧栏开关与挂接 PageToolbar 扩展槽的 macOS 浮动顶栏导航控制区。
func BuildTopToolbarForPage(a *state.App, c *ui.Context, p theme.Palette, left, topBarH float32, showSidebarToggle bool, pageToolbar func()) {
	(&view{App: a}).buildTopToolbarForPage(c, p, left, topBarH, showSidebarToggle, pageToolbar)
}

func BuildTopToolbarControls(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildTopToolbarControls(c, p)
}

// BuildTopToolbarControlsForPage 渲染支持隐藏侧栏开关与挂接 PageToolbar 扩展槽的顶栏导航控制区。
func BuildTopToolbarControlsForPage(a *state.App, c *ui.Context, p theme.Palette, showSidebarToggle bool, pageToolbar func()) {
	(&view{App: a}).buildTopToolbarControlsForPage(c, p, showSidebarToggle, pageToolbar)
}

func SidebarWidthFor(a *state.App, windowWidth float32) (width, maxWidth float32) {
	return (&view{App: a}).sidebarWidthFor(windowWidth)
}
