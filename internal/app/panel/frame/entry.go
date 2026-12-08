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
	PopoutPanelTab                     func(tabID int)
	SessionTitleByID                   func(id string) string
	StopSession                        func(sessionID string)
	SyncCurrentSessionPanelPersistence func()

	// 开始页搜索/网址导航与 11 类会话动态分区跨大域回调。
	OpenBrowserOmnibox      func(sessionID, cwd, raw string)
	OpenURL                 func(rawURL, sessionID string, forceExternal bool) error
	OpenFilePreview         func(filePath string)
	OpenPlanPanel           func(sessionID, reqID, title, filePath, md string)
	OpenImagesLightbox      func(imgs []llm.Content, index int)
	OpenPluginMarket        func()
	OpenRailPage            func(pageID string)
	CollectStartPanePlugins func(sessionID, cwd string, m locales.Messages) state.StartPanePluginSnapshot
	OpenPullRequest         func(prKey string)
	OpenSubagentTask        func(sessionID, taskID string)
	OpenSideChatSession     func(parentID, sideID string)
	OpenPreviewArtifact     func(sessionID, snapID string)

	pendingTermFocusID int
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

// AddTerminalTab 打开面板并新建一个终端标签页（或委托给已启用终端插件）。
func AddTerminalTab(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).addTerminalTab()
}

// PanelLiveLayout 描述右侧并排面板的响应式几何源，拖拽调宽或开合滑行期间仅更新样式而不重建正文子树。
type PanelLiveLayout struct {
	InnerPanelW    func() float32
	PanelProgress  func() float32
	MaxProgress    func() float32
	InCardHeader   bool
	Compact        func() bool
	ToggleRightPad func() float32
}

// PanelTopRowLiveLayout 描述 macOS 顶行右侧面板标签条的响应式几何源，拖拽调宽期间零重建保留横向滚动位置。
type PanelTopRowLiveLayout struct {
	PanelW        func() float32
	PanelProgress func() float32
	MaxProgress   func() float32
	LeftPad       func() float32
	RightPad      func() float32
	Compact       func() bool
}

// BuildPanel 渲染右侧并排面板外壳与当前激活标签页正文。
func BuildPanel(a *state.App, h *Host, p theme.Palette, innerPanelW, panelProgress, maxProgress float32, inCardHeader, compact bool, toggleRightPad float32) {
	BuildPanelLive(a, h, p, PanelLiveLayout{
		InnerPanelW:    func() float32 { return innerPanelW },
		PanelProgress:  func() float32 { return panelProgress },
		MaxProgress:    func() float32 { return maxProgress },
		InCardHeader:   inCardHeader,
		Compact:        func() bool { return compact },
		ToggleRightPad: func() float32 { return toggleRightPad },
	})
}

// BuildPanelLive 按响应式几何源渲染右侧并排面板外壳与正文，消除拖拽改宽与开合过渡中的整树重建。
func BuildPanelLive(a *state.App, h *Host, p theme.Palette, live PanelLiveLayout) {
	(&view{App: a, host: h.orEmpty()}).buildPanelLive(p, live)
}

// BuildPanelAddMenu 渲染右侧面板顶栏“+”号新建面板弹出菜单浮层。
func BuildPanelAddMenu(a *state.App, h *Host, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildPanelAddMenu(p)
}

// BuildPanelResizer 渲染对话区与右侧面板交界处的无外观拖拽调宽热区。
func BuildPanelResizer(a *state.App, h *Host, winW, sidebarW, panelW, minPanelW, maxPanelW, panelProgress, maxProgress, topInset float32, widthSig *ui.Signal[float32], activeSig *ui.Signal[bool]) ui.Element {
	return (&view{App: a, host: h.orEmpty()}).buildPanelResizer(winW, sidebarW, panelW, minPanelW, maxPanelW, panelProgress, maxProgress, topInset, widthSig, activeSig)
}

// BuildPanelToggle 渲染钉在工作区右上角的右侧面板折叠切换按钮。
func BuildPanelToggle(a *state.App, h *Host, p theme.Palette, top, right float32) {
	(&view{App: a, host: h.orEmpty()}).buildPanelToggle(p, top, right)
}

// BuildPanelTopRow 渲染 macOS 顶行里右侧面板上方的标签条与右端操作区。
func BuildPanelTopRow(a *state.App, h *Host, p theme.Palette, panelW, panelProgress, maxProgress, leftPad, rightPad float32, compact bool) {
	BuildPanelTopRowLive(a, h, p, PanelTopRowLiveLayout{
		PanelW:        func() float32 { return panelW },
		PanelProgress: func() float32 { return panelProgress },
		MaxProgress:   func() float32 { return maxProgress },
		LeftPad:       func() float32 { return leftPad },
		RightPad:      func() float32 { return rightPad },
		Compact:       func() bool { return compact },
	})
}

// BuildPanelTopRowLive 按响应式几何源渲染 macOS 顶行面板标签条与右端操作区，避免拖拽改宽期间重建标签滚动条。
func BuildPanelTopRowLive(a *state.App, h *Host, p theme.Palette, live PanelTopRowLiveLayout) {
	(&view{App: a, host: h.orEmpty()}).buildPanelTopRowLive(p, live)
}

// BuildSinglePanelTabContent 渲染单个独立面板标签页正文（用于主面板或独立弹出窗口）。
func BuildSinglePanelTabContent(a *state.App, h *Host, tab *state.PanelTab, p theme.Palette, frozenTermW float32) {
	(&view{App: a, host: h.orEmpty()}).buildSinglePanelTabContent(tab, p, nil, func() float32 { return frozenTermW })
}

// CleanupPanelTab 回收单个面板标签页占用的终端进程、监听或插件资源。
func CleanupPanelTab(a *state.App, tab *state.PanelTab) {
	(&view{App: a}).cleanupPanelTab(tab)
}

// CloseAllTerminals 关闭当前全部面板标签关联的终端与监听资源。
func CloseAllTerminals(a *state.App) {
	(&view{App: a}).closeAllTerminals()
}

// ClosePanelTab 请求关闭指定标签页（按需弹出终端/插件关闭确认框）。
func ClosePanelTab(a *state.App, h *Host, id int) {
	(&view{App: a, host: h.orEmpty()}).closePanelTab(id)
}

// FinishPanelDrag 结束右侧面板宽度拖拽并在有改动时持久化。
func FinishPanelDrag(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).finishPanelDrag()
}

// FlushPendingPanelHeaderActions 清理热停用插件标签并执行延迟挂起的顶栏关闭动作。
func FlushPendingPanelHeaderActions(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).flushPendingPanelHeaderActions()
}

// ForceClosePanelTab 跳过关闭确认直接移除并清理指定面板标签页。
func ForceClosePanelTab(a *state.App, h *Host, id int) {
	(&view{App: a, host: h.orEmpty()}).forceClosePanelTab(id)
}

// HandlePanelTabScrollInput 处理面板标签条的横向滚轮映射逻辑（供滚轮事件与单测共用）。
func HandlePanelTabScrollInput(a *state.App, ev ui.ScrollEvent, reduced bool) bool {
	return (&view{App: a}).handlePanelTabScrollInput(ev, reduced)
}

// LaunchPanelKind 启动内建或已启用插件声明的右侧面板类型。
func LaunchPanelKind(a *state.App, h *Host, kind state.PanelTabKind) {
	(&view{App: a, host: h.orEmpty()}).launchPanelKind(kind)
}

// NewTerminalTab 创建并启动一个新的内嵌终端标签页。
func NewTerminalTab(a *state.App, h *Host) *state.PanelTab {
	return (&view{App: a, host: h.orEmpty()}).newTerminalTab()
}

// OpenPanel 展开右侧面板（无标签时自动创建开始页）。
func OpenPanel(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).openPanel()
}

// PanelConsumesEscape 报告当前右侧面板内是否有优先消费 Escape 的聚焦控件或浮层。
func PanelConsumesEscape(a *state.App) bool {
	return (&view{App: a}).panelConsumesEscape()
}

// PanelFocusWithin 报告当前键盘焦点是否位于右侧面板容器或其激活标签内。
func PanelFocusWithin(a *state.App) bool {
	return (&view{App: a}).panelFocusWithin()
}

// PanelWidthFor 计算当前窗口与侧栏宽度下右侧面板的显示宽度与拖拽上下限。
func PanelWidthFor(a *state.App, windowWidth, sidebarWidth float32) (width, minWidth, maxWidth float32) {
	return (&view{App: a}).panelWidthFor(windowWidth, sidebarWidth)
}

// ResetPanelHeaderTransient 重置顶栏滚轮、中键按压等瞬态交互状态。
func ResetPanelHeaderTransient(a *state.App) {
	(&view{App: a}).resetPanelHeaderTransient()
}

// SelectPanelTab 激活指定 ID 的面板标签页并按需聚焦终端。
func SelectPanelTab(a *state.App, h *Host, id int) {
	(&view{App: a, host: h.orEmpty()}).selectPanelTab(id)
}

// SetPanelMaximized 切换当前会话右侧面板的全屏最大化状态。
func SetPanelMaximized(a *state.App, maximized bool) {
	(&view{App: a}).setPanelMaximized(maximized)
}

// SyncOpenPanelsWorkspace 在工作目录变化后同步已打开的文件树、Git 与预览标签页。
func SyncOpenPanelsWorkspace(a *state.App, h *Host, force bool) {
	(&view{App: a, host: h.orEmpty()}).syncOpenPanelsWorkspace(force)
}

// TogglePanel 切换右侧面板的展开与收起状态。
func TogglePanel(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).togglePanel()
}

// TogglePanelKindShortcut 响应面板专属快捷键：已在目标面板则收起，否则打开或切过去。
func TogglePanelKindShortcut(a *state.App, h *Host, kind state.PanelTabKind) {
	(&view{App: a, host: h.orEmpty()}).togglePanelKindShortcut(kind)
}

// OpenTasksPanel 打开或定位到右侧「后台任务」单实例面板。
func OpenTasksPanel(a *state.App, h *Host, locateJobID string) {
	(&view{App: a, host: h.orEmpty()}).openTasksPanel(locateJobID)
}

// OpenTracePanel 打开或切换到指定会话的右侧「调用轨迹」单实例面板。
func OpenTracePanel(a *state.App, h *Host, sessionID string) {
	(&view{App: a, host: h.orEmpty()}).openTracePanel(sessionID)
}

// BuildDiagnosticsOverlays 挂载诊断面板（后台任务/调用轨迹）与插件标签关闭确认浮层。
func BuildDiagnosticsOverlays(a *state.App, h *Host, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildDiagnosticsOverlays(p)
}

// BuildStartPaneOverlays 挂载右侧面板「开始」页的自定义分区勾选菜单与插件扩展子菜单浮层。
func BuildStartPaneOverlays(a *state.App, h *Host, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildStartPaneOverlays(p)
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
