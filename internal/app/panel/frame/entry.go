// entry.go 定义 frame 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package frame

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/panel/files"
	"plume/internal/app/panel/git"
	"plume/internal/app/panel/plan"
	"plume/internal/app/panel/preview"
	"plume/internal/app/panel/terminal"
	"plume/internal/app/state"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// Host 定义右侧面板框架所需的最小跨大域回调与 5 个叶子面板子 Host。
type Host struct {
	Files    *files.Host
	Git      *git.Host
	Plan     *plan.Host
	Preview  *preview.Host
	Terminal *terminal.Host

	ClosePanelWindow                   func(pw *state.PanelPopoutWindow, cleanup bool)
	PopoutPanelTab                     func(c *ui.Context, tabID int)
	SessionTitleByID                   func(id string) string
	StopSession                        func(sessionID string)
	SyncCurrentSessionPanelPersistence func()

	// 开始页搜索/网址导航与 11 类会话动态分区跨大域回调。
	OpenBrowserOmnibox      func(c *ui.Context, sessionID, cwd, raw string)
	OpenURL                 func(rawURL, sessionID string, forceExternal bool) error
	OpenFilePreview         func(c *ui.Context, filePath string)
	OpenPlanPanel           func(c *ui.Context, sessionID, reqID, title, filePath, md string)
	OpenImagesLightbox      func(c *ui.Context, imgs []llm.Content, index int)
	OpenPluginMarket        func(c *ui.Context)
	OpenRailPage            func(c *ui.Context, pageID string)
	CollectStartPanePlugins func(sessionID, cwd string, m locales.Messages) state.StartPanePluginSnapshot
	OpenPullRequest         func(c *ui.Context, prKey string)
	OpenSubagentTask        func(c *ui.Context, sessionID, taskID string)
	OpenSideChatSession     func(c *ui.Context, parentID, sideID string)
	OpenPreviewArtifact     func(c *ui.Context, sessionID, snapID string)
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

func AddTerminalTab(a *state.App, h *Host, c *ui.Context) {
	(&view{App: a, host: h.orEmpty()}).addTerminalTab(c)
}

func BuildPanel(a *state.App, h *Host, c *ui.Context, p theme.Palette, innerPanelW, panelProgress, maxProgress float32, inCardHeader, compact bool, toggleRightPad float32) {
	(&view{App: a, host: h.orEmpty()}).buildPanel(c, p, innerPanelW, panelProgress, maxProgress, inCardHeader, compact, toggleRightPad)
}

func BuildPanelAddMenu(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildPanelAddMenu(c, p)
}

func BuildPanelResizer(a *state.App, h *Host, c *ui.Context, winW, sidebarW, panelW, minPanelW, maxPanelW, panelProgress, maxProgress, topInset float32) (width float32, active bool) {
	return (&view{App: a, host: h.orEmpty()}).buildPanelResizer(c, winW, sidebarW, panelW, minPanelW, maxPanelW, panelProgress, maxProgress, topInset)
}

func BuildPanelToggle(a *state.App, h *Host, c *ui.Context, p theme.Palette, top, right float32) {
	(&view{App: a, host: h.orEmpty()}).buildPanelToggle(c, p, top, right)
}

func BuildPanelTopRow(a *state.App, h *Host, c *ui.Context, p theme.Palette, panelW, panelProgress, maxProgress, leftPad, rightPad float32, compact bool) {
	(&view{App: a, host: h.orEmpty()}).buildPanelTopRow(c, p, panelW, panelProgress, maxProgress, leftPad, rightPad, compact)
}

func BuildSinglePanelTabContent(a *state.App, h *Host, c *ui.Context, tab *state.PanelTab, p theme.Palette, frozenTermW float32) {
	(&view{App: a, host: h.orEmpty()}).buildSinglePanelTabContent(c, tab, p, 0, frozenTermW)
}

func CleanupPanelTab(a *state.App, tab *state.PanelTab) {
	(&view{App: a}).cleanupPanelTab(tab)
}

func CloseAllTerminals(a *state.App) {
	(&view{App: a}).closeAllTerminals()
}

func ClosePanelTab(a *state.App, h *Host, c *ui.Context, id int) {
	(&view{App: a, host: h.orEmpty()}).closePanelTab(c, id)
}

func FinishPanelDrag(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).finishPanelDrag()
}

func FlushPendingPanelHeaderActions(a *state.App, h *Host, c *ui.Context) {
	(&view{App: a, host: h.orEmpty()}).flushPendingPanelHeaderActions(c)
}

func ForceClosePanelTab(a *state.App, h *Host, c *ui.Context, id int) {
	(&view{App: a, host: h.orEmpty()}).forceClosePanelTab(c, id)
}

func HandlePanelTabScrollInput(a *state.App, ev ui.InputEvent, reduced bool) bool {
	return (&view{App: a}).handlePanelTabScrollInput(ev, reduced)
}

// LaunchPanelKind 启动内建或已启用插件声明的右侧面板类型。
func LaunchPanelKind(a *state.App, h *Host, c *ui.Context, kind state.PanelTabKind) {
	(&view{App: a, host: h.orEmpty()}).launchPanelKind(c, kind)
}

func NewTerminalTab(a *state.App, h *Host) *state.PanelTab {
	return (&view{App: a, host: h.orEmpty()}).newTerminalTab()
}

func OpenPanel(a *state.App, h *Host, c *ui.Context) {
	(&view{App: a, host: h.orEmpty()}).openPanel(c)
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

func SelectPanelTab(a *state.App, h *Host, c *ui.Context, id int) {
	(&view{App: a, host: h.orEmpty()}).selectPanelTab(c, id)
}

func SetPanelMaximized(a *state.App, c *ui.Context, maximized bool) {
	(&view{App: a}).setPanelMaximized(c, maximized)
}

func SyncOpenPanelsWorkspace(a *state.App, h *Host, force bool) {
	(&view{App: a, host: h.orEmpty()}).syncOpenPanelsWorkspace(force)
}

func TogglePanel(a *state.App, h *Host, c *ui.Context) {
	(&view{App: a, host: h.orEmpty()}).togglePanel(c)
}

func TogglePanelKindShortcut(a *state.App, h *Host, c *ui.Context, kind state.PanelTabKind) {
	(&view{App: a, host: h.orEmpty()}).togglePanelKindShortcut(c, kind)
}

func OpenTasksPanel(a *state.App, h *Host, c *ui.Context, locateJobID string) {
	(&view{App: a, host: h.orEmpty()}).openTasksPanel(c, locateJobID)
}

func OpenTracePanel(a *state.App, h *Host, c *ui.Context, sessionID string) {
	(&view{App: a, host: h.orEmpty()}).openTracePanel(c, sessionID)
}

func BuildDiagnosticsOverlays(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildDiagnosticsOverlays(c, p)
}

// BuildStartPaneOverlays 挂载右侧面板「开始」页的自定义分区勾选菜单与插件扩展子菜单浮层。
func BuildStartPaneOverlays(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildStartPaneOverlays(c, p)
}

const (
	paneStackedChatMin     float32 = 260
	paneStackedPanelMin    float32 = 150
	paneStackedGap         float32 = 4
	paneDefaultShare       float32 = 0.4
	splitPaneMinWidth      float32 = 320
	splitPanelMinWidth     float32 = 260
	splitPanelDefaultShare float32 = 0.3
	paneMinShare           float32 = 0.15
	paneMaxShare           float32 = 0.85
	paneSplitterHit        float32 = 9
)
