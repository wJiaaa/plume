// entry.go 定义 frame 原子业务包的控制器视图壳与对外公开入口。
package frame

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
}

func AddTerminalTab(a *state.App, c *ui.Context) {
	(&view{App: a}).addTerminalTab(c)
}

func BuildPanel(a *state.App, c *ui.Context, p theme.Palette, innerPanelW, panelProgress float32, inCardHeader, maximized, compact bool, toggleRightPad float32) {
	(&view{App: a}).buildPanel(c, p, innerPanelW, panelProgress, inCardHeader, maximized, compact, toggleRightPad)
}

func BuildPanelAddMenu(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildPanelAddMenu(c, p)
}

func BuildPanelResizer(a *state.App, c *ui.Context, winW, sidebarW, panelW, minPanelW, maxPanelW, panelProgress, topInset float32) (width float32, active bool) {
	return (&view{App: a}).buildPanelResizer(c, winW, sidebarW, panelW, minPanelW, maxPanelW, panelProgress, topInset)
}

func BuildPanelToggle(a *state.App, c *ui.Context, p theme.Palette, top, right float32) {
	(&view{App: a}).buildPanelToggle(c, p, top, right)
}

func BuildPanelTopRow(a *state.App, c *ui.Context, p theme.Palette, panelW, panelProgress, leftPad, rightPad float32, maximized, compact bool) {
	(&view{App: a}).buildPanelTopRow(c, p, panelW, panelProgress, leftPad, rightPad, maximized, compact)
}

func BuildSinglePanelTabContent(a *state.App, c *ui.Context, tab *state.PanelTab, p theme.Palette, frozenTermW float32) {
	(&view{App: a}).buildSinglePanelTabContent(c, tab, p, frozenTermW)
}

func CleanupPanelTab(a *state.App, tab *state.PanelTab) {
	(&view{App: a}).cleanupPanelTab(tab)
}

func CloseAllTerminals(a *state.App) {
	(&view{App: a}).closeAllTerminals()
}

func ClosePanelTab(a *state.App, c *ui.Context, id int) {
	(&view{App: a}).closePanelTab(c, id)
}

func FinishPanelDrag(a *state.App) {
	(&view{App: a}).finishPanelDrag()
}

func FlushPendingPanelHeaderActions(a *state.App, c *ui.Context) {
	(&view{App: a}).flushPendingPanelHeaderActions(c)
}

func ForceClosePanelTab(a *state.App, c *ui.Context, id int) {
	(&view{App: a}).forceClosePanelTab(c, id)
}

func HandlePanelTabScrollInput(a *state.App, ev ui.InputEvent, reduced bool) bool {
	return (&view{App: a}).handlePanelTabScrollInput(ev, reduced)
}

// LaunchPanelKind 启动内建或已启用插件声明的右侧面板类型。
func LaunchPanelKind(a *state.App, c *ui.Context, kind state.PanelTabKind) {
	(&view{App: a}).launchPanelKind(c, kind)
}

func NewTerminalTab(a *state.App) *state.PanelTab {
	return (&view{App: a}).newTerminalTab()
}

func OpenPanel(a *state.App, c *ui.Context) {
	(&view{App: a}).openPanel(c)
}

func PanelConsumesEscape(a *state.App, c *ui.Context) bool {
	return (&view{App: a}).panelConsumesEscape(c)
}

func PanelFocusWithin(a *state.App, c *ui.Context) bool {
	return (&view{App: a}).panelFocusWithin(c)
}

func PanelWidthFor(a *state.App, windowWidth, sidebarWidth float32) (width, minWidth, maxWidth float32) {
	return (&view{App: a}).panelWidthFor(windowWidth, sidebarWidth)
}

func ResetPanelHeaderTransient(a *state.App) {
	(&view{App: a}).resetPanelHeaderTransient()
}

func SelectPanelTab(a *state.App, c *ui.Context, id int) {
	(&view{App: a}).selectPanelTab(c, id)
}

func SetPanelMaximized(a *state.App, c *ui.Context, maximized bool) {
	(&view{App: a}).setPanelMaximized(c, maximized)
}

func SyncOpenPanelsWorkspace(a *state.App, force bool) {
	(&view{App: a}).syncOpenPanelsWorkspace(force)
}

func TogglePanel(a *state.App, c *ui.Context) {
	(&view{App: a}).togglePanel(c)
}

func TogglePanelKindShortcut(a *state.App, c *ui.Context, kind state.PanelTabKind) {
	(&view{App: a}).togglePanelKindShortcut(c, kind)
}

func OpenTasksPanel(a *state.App, c *ui.Context, locateJobID string) {
	(&view{App: a}).openTasksPanel(c, locateJobID)
}

func OpenTracePanel(a *state.App, c *ui.Context, sessionID string) {
	(&view{App: a}).openTracePanel(c, sessionID)
}

func BuildDiagnosticsOverlays(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildDiagnosticsOverlays(c, p)
}

// ComputePanePanelGeometry 按 Electron panel-layout.ts 规则计算单个分屏窗格的面板排布几何。
func ComputePanePanelGeometry(a *state.App, sid string, paneW, paneH float32, compact bool) PanePanelGeometry {
	return (&view{App: a}).computePanePanelGeometry(sid, paneW, paneH, compact)
}

// BuildPanePanelToggle 渲染归属单个分屏窗格的 28×28 面板开关按钮。
func BuildPanePanelToggle(a *state.App, c *ui.Context, p theme.Palette, sid, keyPrefix string, focused bool, onFocus func()) {
	(&view{App: a}).buildPanePanelToggle(c, p, sid, keyPrefix, focused, onFocus)
}

// BuildPanePanelHeader 渲染单个分屏窗格内独立面板区的标签条与动作按钮。
func BuildPanePanelHeader(a *state.App, c *ui.Context, p theme.Palette, sid, keyPrefix string, focused, compact, stacked bool, fadeBg ui.Color, onFocus func()) {
	(&view{App: a}).buildPanePanelHeader(c, p, sid, keyPrefix, focused, compact, stacked, fadeBg, onFocus)
}

// BuildPanePanelBody 渲染单个分屏窗格内的独立面板内容。
func BuildPanePanelBody(a *state.App, c *ui.Context, p theme.Palette, sid, keyPrefix string, focused bool, g PanePanelGeometry, compact, inCardHeader bool, onFocus func()) {
	(&view{App: a}).buildPanePanelBody(c, p, sid, keyPrefix, focused, g, compact, inCardHeader, onFocus)
}

// BuildPanePanelResizer 渲染单个分屏窗格内对话与面板之间的拖拽热区。
func BuildPanePanelResizer(a *state.App, c *ui.Context, sid, keyPrefix string, g PanePanelGeometry, paneW, paneH float32, focused bool, onFocus func()) {
	(&view{App: a}).buildPanePanelResizer(c, sid, keyPrefix, g, paneW, paneH, focused, onFocus)
}
