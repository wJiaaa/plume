// entry.go 定义 frame 包最小单轨 Host 契约、布局响应式配置类型以及委派给 Controller 的全部对外公开入口。
package frame

import (
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	panelbrowser "plume/internal/app/panel/browser"
	"plume/internal/app/panel/files"
	diagpanel "plume/internal/app/panel/frame/diagnostics"
	"plume/internal/app/panel/git"
	"plume/internal/app/panel/plan"
	"plume/internal/app/panel/preview"
	panelsidechat "plume/internal/app/panel/sidechat"
	panelsubagents "plume/internal/app/panel/subagents"
	"plume/internal/app/panel/terminal"
	panelwebpreview "plume/internal/app/panel/webpreview"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// PluginSlotsHost 定义右侧面板框架访问插件面板目录、渲染、生命周期与终端接管所需的最小槽位回调。
type PluginSlotsHost struct {
	PluginPanelSpecs         func(m locales.Messages) []stateplugins.PluginPanelSpec
	HasPluginPanelKind       func(kind string) bool
	BuildPluginPanelBody     func(req stateplugins.PanelBodyReq)
	PanelTabMeta             func(tabID int, kind string, m locales.Messages) (stateplugins.PanelTabMeta, bool)
	InterceptClosePanelTab   func(tabID int, kind string, confirmClose func()) bool
	BuildPluginPanelOverlays func()
	PanelConsumesEscape      func(tabID int, kind string) bool
	CleanupPanelTab          func(tabID int, kind string)
	CleanupDocumentViewer    func(viewerID string)
	OpenTerminal             func(req stateplugins.TerminalOpenReq, onFallback func(), onError func(error)) bool
	HasRailPage              func(pageID string) bool
}

// Host 定义右侧面板框架所需的最小跨大域回调、唯一运行态编排器 Controller 以及内置叶子面板子 Host。
type Host struct {
	Ctrl *Controller

	Browser    *panelbrowser.Host
	Files      *files.Host
	Git        *git.Host
	Plan       *plan.Host
	Preview    *preview.Host
	SideChat   *panelsidechat.Host
	Subagents  *panelsubagents.Host
	Terminal   *terminal.Host
	WebPreview *panelwebpreview.Host

	PluginSlotsHost

	ClosePopoutWindowByTabID func(tabID int, disposeTab bool)
	FocusPopoutWindowByTabID func(tabID int) bool
	PopoutPanelTab           func(tabID int)
	OnPopoutSessionAdopted   func(oldSID, newSID string)
	SyncStageGeometry        func()
	OnPanelTabMountSeq       func(tabID int, kind, windowID string, popout bool, mountSeq uint64)
	SessionActions           statewf.SessionActions
	StopSession              func(sessionID string)

	// 开始页搜索/网址导航与 11 类会话动态分区跨大域回调。
	OpenBrowserOmnibox      func(sessionID, cwd, raw string)
	FocusBrowserTab         func(sessionID, surfaceID, tabID string) bool
	OpenURL                 func(rawURL, sessionID string, forceExternal bool) error
	OpenFilePreview         func(filePath string)
	OpenPlanPanel           func(sessionID, reqID, title, filePath, md string)
	OpenImagesLightbox      func(imgs []llm.Content, index int)
	OpenPluginMarket        func()
	OpenRailPage            func(pageID string)
	CollectStartPanePlugins func(sessionID, cwd string, m locales.Messages) statewf.StartPanePluginSnapshot
	OpenSubagentTask        func(sessionID, taskID string)
	OpenSideChatSession     func(parentID, sideID string)
	OpenPreviewArtifact     func(sessionID, snapID string)
	OpenPluginSlot          func(pluginID, slotID string)
	HasModalBackdropOpen    func() bool
	AttachFilePaths         func(cp *pane.ChatPane, paths []string)
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

func (c *Controller) hasDiagnosticsModalOpen() bool {
	return c != nil && (c.app.AgentRuntime.JobsPanel.ConfirmForceKill != nil || c.app.AgentRuntime.JobsPanel.FullLogDrawerOpen)
}

// AddTerminalTab 打开面板并新建一个终端标签页（或委托给已启用终端插件）。
func AddTerminalTab(h *Host) {
	h.Ctrl.addTerminalTab()
}

// PanelLiveLayout 描述右侧并排面板的响应式几何源，拖拽调宽或开合滑行期间仅更新样式而不重建正文子树。
type PanelLiveLayout struct {
	InnerPanelW    func() float32
	PanelProgress  func() float32
	MaxProgress    func() float32
	Compact        func() bool
	ToggleRightPad func() float32
}

// PanelTopRowLiveLayout 描述主窗口顶行右侧面板标签条的响应式几何源，拖拽调宽期间零重建保留横向滚动位置。
type PanelTopRowLiveLayout struct {
	PanelW        func() float32
	PanelProgress func() float32
	MaxProgress   func() float32
	LeftPad       func() float32
	RightPad      func() float32
	Compact       func() bool
	Trailing      func()
	TrailingWidth func() float32
}

// BuildPanel 渲染右侧并排面板外壳与当前激活标签页正文。
func BuildPanel(h *Host, innerPanelW, panelProgress, maxProgress float32, compact bool, toggleRightPad float32) {
	BuildPanelLive(h, PanelLiveLayout{
		InnerPanelW:    func() float32 { return innerPanelW },
		PanelProgress:  func() float32 { return panelProgress },
		MaxProgress:    func() float32 { return maxProgress },
		Compact:        func() bool { return compact },
		ToggleRightPad: func() float32 { return toggleRightPad },
	})
}

// BuildPanelLive 按响应式几何源渲染右侧并排面板外壳与正文，消除拖拽改宽与开合过渡中的整树重建。
func BuildPanelLive(h *Host, live PanelLiveLayout) {
	h.Ctrl.buildPanelLive(live)
}

// BuildPanelAddMenu 渲染右侧面板顶栏“+”号新建面板弹出菜单浮层。
func BuildPanelAddMenu(h *Host) {
	h.Ctrl.buildPanelAddMenu()
}

// BuildPanelResizer 渲染对话区与右侧面板交界处的无外观拖拽调宽热区，rightChrome 为顶行右侧窗口按钮让位宽度。
func BuildPanelResizer(
	h *Host,
	winW, sidebarW, panelW, minPanelW, maxPanelW, panelProgress, maxProgress, topInset, rightChrome float32,
	widthSig *ui.Signal[float32],
	activeSig *ui.Signal[bool],
) ui.Element {
	return h.Ctrl.buildPanelResizer(winW, sidebarW, panelW, minPanelW, maxPanelW, panelProgress, maxProgress, topInset, rightChrome, widthSig, activeSig)
}

// BuildPanelToggle 渲染钉在工作区右上角的右侧面板折叠切换按钮。
func BuildPanelToggle(h *Host, top, right float32) {
	h.Ctrl.buildPanelToggle(top, right)
}

// BuildPanelTopRowLive 按响应式几何源渲染主窗口顶行面板标签条与右端操作区，避免拖拽改宽期间重建标签滚动条。
func BuildPanelTopRowLive(h *Host, live PanelTopRowLiveLayout) {
	h.Ctrl.buildPanelTopRowLive(live)
}

// BuildSinglePanelTabContent 渲染单个独立面板标签页正文（用于主面板或独立弹出窗口）。
func BuildSinglePanelTabContent(h *Host, ref statewf.PanelTabRef, frozenTermW float32) {
	h.Ctrl.buildSinglePanelTabContent(ref, nil, func() float32 { return frozenTermW })
}

// CloseAll 释放全部停靠与弹出面板标签占用的活资源（含终端、文件监听、预览媒体与插件状态）。
func CloseAll(h *Host) {
	h.Ctrl.CloseAll()
}

// ClosePanelTab 请求关闭指定标签页（按需弹出终端/插件关闭确认框）。
func ClosePanelTab(h *Host, id int) {
	h.Ctrl.Close(id, false)
}

// FlushPendingPanelHeaderActions 触发插件目录双向对账并执行延迟挂起的顶栏关闭动作。
func FlushPendingPanelHeaderActions(h *Host) {
	h.Ctrl.flushPendingPanelHeaderActions()
}

// ForceClosePanelTab 跳过关闭确认直接移除并清理指定面板标签页。
func ForceClosePanelTab(h *Host, id int) {
	h.Ctrl.Close(id, true)
}

// HandlePanelTabScrollInput 处理面板标签条的横向滚轮映射逻辑（供滚轮事件与单测共用）。
func HandlePanelTabScrollInput(h *Host, ev ui.ScrollEvent, reduced bool) bool {
	var now time.Time
	if uiCtx := h.Ctrl.activePanelUICtx(); uiCtx != nil {
		now = uiCtx.Now()
	}
	return h.Ctrl.handlePanelTabScrollInput(ev, reduced, now)
}

// LaunchPanelKind 启动内建或已启用插件声明的右侧面板类型。
func LaunchPanelKind(h *Host, kind statewf.PanelTabKind) {
	h.Ctrl.launchPanelKind(kind)
}

// NewTerminalTab 创建并启动一个新的内嵌终端标签页，返回其纯身份引用与成功标志。
func NewTerminalTab(h *Host) (statewf.PanelTabRef, bool) {
	return h.Ctrl.newTerminalTab()
}

// OpenPanel 展开右侧面板（无标签时自动创建开始页）。
func OpenPanel(h *Host) {
	h.Ctrl.openPanel()
}

// PanelConsumesEscapeWithHost 报告当前右侧面板内（含通过 Host 接入的插件面板）是否有优先消费 Escape 的聚焦控件或浮层。
func PanelConsumesEscapeWithHost(h *Host) bool {
	return h.Ctrl.ConsumesEscape()
}

// PanelFocusWithin 报告当前键盘焦点是否位于右侧面板容器或其激活标签内。
func PanelFocusWithin(h *Host) bool {
	return h.Ctrl.PanelFocusWithin()
}

// PanelWidthFor 计算当前窗口、侧栏宽度与顶行右侧窗口按钮让位（rightChrome）下右侧面板的显示宽度与拖拽上下限。
func PanelWidthFor(h *Host, windowWidth, sidebarWidth, rightChrome float32) (width, minWidth, maxWidth float32) {
	return h.Ctrl.panelWidthFor(windowWidth, sidebarWidth, rightChrome)
}

// SelectPanelTab 激活指定 ID 的面板标签页并按需聚焦终端。
func SelectPanelTab(h *Host, id int) {
	h.Ctrl.Select(id)
}

// SetPanelMaximized 切换当前会话右侧面板的全屏最大化状态。
func SetPanelMaximized(h *Host, maximized bool) {
	h.Ctrl.setPanelMaximized(maximized)
}

// SyncOpenPanelsWorkspace 在工作目录变化后同步已打开的文件树、Git 与预览标签页。
func SyncOpenPanelsWorkspace(h *Host, force bool) {
	h.Ctrl.SyncOpenPanelsWorkspace(force)
}

// TabLabelFor 使用给定语言包返回指定面板标签引用的顶栏显示标题。
func TabLabelFor(h *Host, ref statewf.PanelTabRef, m locales.Messages) string {
	return h.Ctrl.TabLabelFor(ref, m)
}

// TabIconFor 返回指定面板标签引用的 Lucide 矢量图标。
func TabIconFor(h *Host, ref statewf.PanelTabRef) *ui.SVG {
	return h.Ctrl.TabIconFor(ref)
}

// TabTooltipFor 使用给定语言包返回指定面板标签引用的悬停提示文本。
func TabTooltipFor(h *Host, ref statewf.PanelTabRef, m locales.Messages) string {
	return h.Ctrl.TabTooltipFor(ref, m)
}

// TogglePanel 切换右侧面板的展开与收起状态。
func TogglePanel(h *Host) {
	h.Ctrl.togglePanel()
}

// TogglePanelKindShortcut 响应面板专属快捷键：已在目标面板则收起，否则打开或切过去。
func TogglePanelKindShortcut(h *Host, kind statewf.PanelTabKind) {
	h.Ctrl.togglePanelKindShortcut(kind)
}

// OpenTasksPanel 打开或定位到右侧「后台任务」单实例面板。
func OpenTasksPanel(h *Host, locateJobID string) {
	h.Ctrl.openTasksPanel(locateJobID)
}

// BuildDiagnosticsOverlays 挂载后台任务面板与插件标签关闭确认浮层。
func BuildDiagnosticsOverlays(h *Host) {
	h.Ctrl.buildDiagnosticsOverlays()
}

// BuildStartPaneOverlays 挂载右侧面板「开始」页的自定义分区勾选菜单与插件扩展子菜单浮层。
func BuildStartPaneOverlays(h *Host) {
	h.Ctrl.buildStartPaneOverlays()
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

// SplitProgressSnapEps 定义侧栏/面板弹簧滑行尾帧的吸附阈值，消除亚像素抖动导致的重排。
const SplitProgressSnapEps float32 = 0.002

// SnapSplitProgress 钳制弹簧滑行进度并吸附极小尾帧，返回吸附后的进度及是否仍在运动。
func SnapSplitProgress(raw float32, open bool) (float32, bool) {
	p := min(float32(1), max(float32(0), raw))
	if open && p >= 1-SplitProgressSnapEps {
		return 1, false
	}
	if !open && p <= SplitProgressSnapEps {
		return 0, false
	}
	return p, true
}

// PanelSlideLayout 汇总当前帧右侧面板的开关、全屏与上下排滑行状态。
type PanelSlideLayout struct {
	Open, WantMax, MaxMoving, FullyMaximized, SingleStacked bool
	PanelProgress, MaxProgress                              float32
}

// PanelHorizontalGeometry 描述横排右侧面板在主卡片内与 macOS 顶行中的当前帧几何尺寸。
type PanelHorizontalGeometry struct {
	RegularInnerW, FullInnerW, TargetInnerW, CurPanelW, BasePanelW float32
	TopRowTargetW, TopRowW, TopRowRemainingW                       float32
}

// HorizontalGeometry 按主卡片真实内宽 frameInnerW、macOS 顶行真实满宽 topRowFullW 与面板名义宽 panelW，
// 统一计算右侧面板壳层与顶行标签栏在同一滑行进度下的连续几何尺寸。
func (sl PanelSlideLayout) HorizontalGeometry(frameInnerW, topRowFullW, panelW float32) PanelHorizontalGeometry {
	if sl.SingleStacked {
		return PanelHorizontalGeometry{}
	}
	regularInnerW := max(float32(0), panelW-2*kit.MainFrameBorder)
	fullInnerW := regularInnerW
	if frameInnerW > 0 {
		fullInnerW = max(regularInnerW, frameInnerW)
	}
	targetInnerW := theme.Lerp(regularInnerW, fullInnerW, sl.MaxProgress)
	if sl.MaxProgress > 0 && sl.MaxProgress < 1 {
		targetInnerW = float32(math.Round(float64(targetInnerW)))
	}
	curPanelW := kit.SplitShellWidth(targetInnerW, sl.PanelProgress)

	regularTopW := max(float32(0), panelW)
	fullTopW := regularTopW
	if topRowFullW > 0 {
		fullTopW = max(regularTopW, topRowFullW)
	}
	topTargetW := theme.Lerp(regularTopW, fullTopW, sl.MaxProgress)
	if sl.MaxProgress > 0 && sl.MaxProgress < 1 {
		topTargetW = float32(math.Round(float64(topTargetW)))
	}
	topW := kit.SplitShellWidth(topTargetW, sl.PanelProgress)
	return PanelHorizontalGeometry{
		RegularInnerW:    regularInnerW,
		FullInnerW:       fullInnerW,
		TargetInnerW:     targetInnerW,
		CurPanelW:        curPanelW,
		BasePanelW:       kit.SplitShellWidth(regularInnerW, sl.PanelProgress),
		TopRowTargetW:    topTargetW,
		TopRowW:          topW,
		TopRowRemainingW: max(float32(0), fullTopW-topW),
	}
}

// HasDiagnosticsModalOpen 报告后台任务面板的强停确认框或完整日志抽屉是否处于打开态。
func HasDiagnosticsModalOpen(s *state.App) bool {
	return s != nil && (s.AgentRuntime.JobsPanel.ConfirmForceKill != nil || s.AgentRuntime.JobsPanel.FullLogDrawerOpen)
}

// TriggerEndpointDiscoveryForSession 按需触发指定会话后台任务的端口发现（供环境卡片打开等外部入口一行调用）。
func TriggerEndpointDiscoveryForSession(a *state.App, sessionID string) {
	if a == nil || a.RT == nil || a.RT.Ext == nil || a.RT.Ext.BgJobs == nil {
		return
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = a.PanelSessionID()
	}
	if sid != "" {
		discoverJobEndpointsForApp(a.RT, a.PanelSignals(), &a.AgentRuntime, sid, panelJobs(a, sid))
	}
}

type diagOverlayKey struct {
	open bool
	sid  string
}

func (c *Controller) buildDiagnosticsOverlays() {
	ui.DynamicOn(func() diagOverlayKey {
		_ = c.app.AgentRuntime.JobsPanel.WatchModalRev()
		pSig := c.app.PanelSignals()
		_, _ = pSig.WatchPanelModal(), pSig.WatchFrame()
		_ = c.app.WatchStageNav()
		if !c.hasDiagnosticsModalOpen() {
			return diagOverlayKey{}
		}
		return diagOverlayKey{open: true, sid: c.app.PanelSessionID()}
	}, func(k diagOverlayKey) {
		if k.open {
			diagpanel.BuildTasksOverlays(&c.app.AgentRuntime.JobsPanel, c.tasksHost(false))
		}
	})
	c.buildPluginPanelOverlays()
}
