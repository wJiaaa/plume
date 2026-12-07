// entry.go 定义 overlays 原子业务包的控制器视图壳、浮层渲染构建表 OverlayBuilders、最小 Host 契约与对外公开入口。
package overlays

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	deskannotate "plume/internal/app/desktop/annotate"
	"plume/internal/app/desktop/media"
	"plume/internal/app/state"
	envview "plume/internal/app/state/environment"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// OverlayBuilders 汇总所有由顶层壳层注入的跨业务域浮层与模态弹窗渲染器，取代原 state.Bus 上的 36 个 Build* 插槽。
type OverlayBuilders struct {
	BuildSidebarDrawer                   func(c *ui.Context, p theme.Palette, topInset float32)
	BuildSidebarShortcutsPicker          func(c *ui.Context, p theme.Palette)
	BuildSessionMenu                     func(c *ui.Context, p theme.Palette)
	BuildProjectMenu                     func(c *ui.Context, p theme.Palette)
	BuildProjectSortMenu                 func(c *ui.Context, p theme.Palette)
	BuildProjectPickerPopover            func(c *ui.Context, p theme.Palette)
	BuildBranchMenuPopover               func(c *ui.Context, p theme.Palette)
	BuildPermissionMenu                  func(c *ui.Context, p theme.Palette)
	BuildComposerAutocompletePopover     func(c *ui.Context, p theme.Palette)
	BuildThinkingMenu                    func(c *ui.Context, p theme.Palette)
	BuildPanelAddMenu                    func(c *ui.Context, p theme.Palette)
	BuildStartPaneOverlays               func(c *ui.Context, p theme.Palette)
	BuildModelMenu                       func(c *ui.Context, p theme.Palette)
	BuildDiagnosticsOverlays             func(c *ui.Context, p theme.Palette)
	BuildEnvCommitDialogOverlay          func(c *ui.Context, p theme.Palette)
	BuildSettingsOverlay                 func(c *ui.Context, p theme.Palette)
	BuildSettingsModelsOverlays          func(c *ui.Context, p theme.Palette)
	BuildCommandsSettingsOverlays        func(c *ui.Context, p theme.Palette)
	BuildPersonalizationSettingsOverlays func(c *ui.Context, p theme.Palette)
	BuildScriptsSettingsOverlays         func(c *ui.Context, p theme.Palette)
	BuildSettingsExtOverlays             func(c *ui.Context, p theme.Palette)
	BuildExtensionsOverlays              func(c *ui.Context, p theme.Palette)
	IsUpdateDialogOpen                   func() bool
	BuildUpdateDialog                    func(c *ui.Context, p theme.Palette)
	BuildSessionRenameDialog             func(c *ui.Context, p theme.Palette)
	BuildSessionDeleteDialog             func(c *ui.Context, p theme.Palette)
	BuildProjectFoldersDialog            func(c *ui.Context, p theme.Palette)
	BuildProjectRemoveDialog             func(c *ui.Context, p theme.Palette)
	BuildProjectCreateDialog             func(c *ui.Context, p theme.Palette)
	BuildFullAccessConfirmDialog         func(c *ui.Context, p theme.Palette)
	BuildStorageAndArchiveConfirmDialogs func(c *ui.Context, p theme.Palette)
	BuildTerminalCloseConfirmDialog      func(c *ui.Context, p theme.Palette)
	BuildTerminalRenameDialog            func(c *ui.Context, p theme.Palette)
	BuildFilesConfirmDialogs             func(c *ui.Context, p theme.Palette)
	BuildFileCandidatesPopover           func(c *ui.Context, p theme.Palette)
	BuildModelSwitchConfirmDialog        func(c *ui.Context, p theme.Palette)
	BuildSkinStudioQuickPopover          func(c *ui.Context, p theme.Palette)
	BuildRailMeterPopover                func(c *ui.Context, p theme.Palette)
	BuildSkinStudioOverlay               func(c *ui.Context, p theme.Palette)
	BuildSkinStudioDialogs               func(c *ui.Context, p theme.Palette)
	BuildSidebarHoverCard                func(c *ui.Context, p theme.Palette, topInset float32)
	BuildSidebarCarriedPill              func(c *ui.Context, p theme.Palette)
}

// Host 定义全局浮层、命令面板、通知中心与环境卡片所需的最小跨大域回调契约。
type Host struct {
	Builders *OverlayBuilders
	Annotate *deskannotate.Host

	AddProjectFromDialog         func()
	ChooseSkinStudioSystemTheme  func(source mygo.ThemeSource)
	ConfirmRevertMessage         func(c *ui.Context)
	ContextUsageForSession       func(sessionID string) (state.ContextUsageInfo, bool)
	CurrentContextUsage          func() (state.ContextUsageInfo, bool)
	DeleteAllArchivedSessions    func()
	ExecuteDeliveryUndo          func(c *ui.Context)
	ExecuteRevertWithFiles       func(c *ui.Context, undoFiles bool)
	HasActiveStudioSkin          func() bool
	HasPendingApprovalForSession func(sessionID string) bool
	IsSessionVisible             func(sessionID string) bool
	NewChatInProject             func(projectID string)
	NotifyPopoutWindows          func()
	OpenFilePreview              func(c *ui.Context, filePath string)
	OpenFilesPanel               func(c *ui.Context)
	OpenGitPanel                 func(c *ui.Context)
	OpenLightboxAnnotate         func(srcPath string, fromBubble bool, sessionID string)
	OpenMemoryFilePreview        func(path, title string)
	OpenPlanPanel                func(c *ui.Context, sessionID, reqID, title, filePath, md string)
	OpenScriptEditor             func(projectID, scriptID string)
	OpenScriptsSettings          func(projectID string)
	OpenSession                  func(sessionID string)
	OpenSkinStudio               func(c *ui.Context)
	OpenTasksPanel               func(c *ui.Context, locateJobID string)
	OpenTracePanel               func(c *ui.Context, sessionID string)
	OpenURL                      func(rawURL, sessionID string, forceExternal bool) error
	PopulateEnvironmentGitHost   func(host *envview.Host, cwd string)
	ProjectNameForSession        func(s session.Summary) string
	RetryLastTurn                func()
	RetryLastTurnFor             func(sessionID string)
	RevealProjectScript          func(sessionID, jobID string)
	RunProjectScript             func(c *ui.Context, sessionID, projectID, cwd, scriptID string)
	SetSessionArchived           func(id string, archived bool)
	SetSessionPinned             func(id string, pinned bool)
	StopProjectScript            func(sessionID, jobID string)
	TogglePanelKindShortcut      func(c *ui.Context, kind state.PanelTabKind)
	TriggerEndpointDiscovery     func(sessionID string)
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

// BuildEnvironmentCard 渲染当前会话右上角的环境卡片浮层。
func BuildEnvironmentCard(a *state.App, h *Host, c *ui.Context, sv *state.SessionView, width float32, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildEnvironmentCard(c, sv, width, p)
}

// BuildEnvironmentOverlays 渲染环境卡片关联的确认框与弹出浮层。
func BuildEnvironmentOverlays(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildEnvironmentOverlays(c, p)
}

// BuildEnvironmentToggle 渲染会话顶栏右侧的环境卡片开关按钮。
func BuildEnvironmentToggle(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildEnvironmentToggle(c, p)
}

// BuildEnvironmentToggleFor 为指定分屏会话渲染带窗格键隔离的环境卡片开关按钮。
func BuildEnvironmentToggleFor(a *state.App, h *Host, c *ui.Context, p theme.Palette, sessionID, keyPrefix string, focused bool) {
	(&view{App: a, host: h.orEmpty()}).buildEnvironmentToggleFor(c, p, sessionID, keyPrefix, focused)
}

// BuildEnvironmentToggleForPane 为独立会话窗或指定窗格渲染使用独立 EnvCard 状态的环境卡片开关按钮。
func BuildEnvironmentToggleForPane(a *state.App, h *Host, c *ui.Context, p theme.Palette, cp *state.ChatPane) {
	(&view{App: a, host: h.orEmpty()}).buildEnvironmentToggleForPane(c, p, cp)
}

// BuildGlobalOverlays 统一挂载主窗口常驻浮层、菜单、弹窗与灯箱。
func BuildGlobalOverlays(a *state.App, h *Host, c *ui.Context, p theme.Palette, drawerTop float32) {
	(&view{App: a, host: h.orEmpty()}).buildGlobalOverlays(c, p, drawerTop)
}

// BuildSessionWindowOverlays 为独立会话弹出窗口挂载归属该窗格的输入弹层、确认框与看图灯箱。
func BuildSessionWindowOverlays(a *state.App, h *Host, c *ui.Context, p theme.Palette, cp *state.ChatPane) {
	(&view{App: a, host: h.orEmpty()}).buildSessionWindowOverlays(c, p, cp)
}

func BuildToastViewportAt(a *state.App, c *ui.Context, p theme.Palette, topPad float32) {
	(&view{App: a}).buildToastViewportAt(c, p, topPad)
}

func CmdKEntries(a *state.App, h *Host, m locales.Messages, query string) []CmdKEntry {
	return (&view{App: a, host: h.orEmpty()}).cmdKEntries(m, query)
}

func NotificationEntries(a *state.App, h *Host, m locales.Messages, p theme.Palette) []NotificationEntry {
	return (&view{App: a, host: h.orEmpty()}).notificationEntries(m, p)
}

// OpenSingleMarkdownImageLightbox 打开单张工作区/文档图片灯箱，自动识别当前窗口的独立窗格归属。
func OpenSingleMarkdownImageLightbox(a *state.App, c *ui.Context, root, path, title string) {
	if a == nil || path == "" {
		return
	}
	a.OpenImageLightboxFor(WindowOverlayPaneID(c), []state.LightboxImage{{Title: title, Path: path, Root: root}}, 0)
}

// OpenDocumentMarkdownImageLightbox 打开文档预览 Markdown 内点击的本地图片灯箱，收集整篇文档的全部本地图片以支持左右切换。
func OpenDocumentMarkdownImageLightbox(a *state.App, c *ui.Context, root, docText, clickedDest, clickedAlt string) {
	media.OpenMarkdownLocalImageLightbox(a, WindowOverlayPaneID(c), root, docText, clickedDest, clickedAlt)
}

// OpenContentImagesLightbox 以灯箱预览消息内容块中的图片集合。
func OpenContentImagesLightbox(a *state.App, c *ui.Context, imgs []llm.Content, index int) {
	(&view{App: a}).openContentImagesLightbox(c, imgs, index)
}

// InlineImageBitmapState 查询或异步解码内联 Base64 图片位图状态。
func InlineImageBitmapState(a *state.App, data string) (*ui.Bitmap, bool) {
	return (&view{App: a}).inlineImageBitmapState(data)
}

func ToggleCmdK(a *state.App, c *ui.Context) {
	(&view{App: a}).toggleCmdK(c)
}

func UnreadNotificationCount(a *state.App, h *Host) int {
	return (&view{App: a, host: h.orEmpty()}).unreadNotificationCount()
}
