// bus.go 定义由顶层 shell 启动时统一装配的跨大域动作总线 Bus，彻底消除垂直业务原子包间的横向耦合。
package state

import (
	"context"
	"encoding/json"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	envview "plume/internal/app/state/environment"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/commands"
	"plume/internal/core/llm"
	"plume/internal/core/providers/magpie"
	"plume/internal/core/session"
	"plume/internal/core/skinstudio"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/core/workspace/project"
	corescripts "plume/internal/core/workspace/project/scripts"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/theme"
)

// Bus 汇总所有跨垂直大域（以及同域兄弟叶子包间）的动作回调槽；由 shell.wireBus 一次性装配。
type Bus struct {
	Wired bool

	// 项目与工作区协同
	AddProjectFromDialog func()
	RefreshGitStatusFor  func(cwd string, force bool)

	// 多窗口与面板状态持久化协同
	SyncCurrentSessionPanelPersistence func()
	NotifyPopoutWindows                func()
	ClosePanelWindow                   func(pw *PanelPopoutWindow, cleanup bool)
	PopoutPanelTab                     func(c *ui.Context, tabID int)

	// 编辑器与 Markdown 渲染配置协同
	PlumeEditorTheme                 func(p theme.Palette, bg ui.Color) *editor.Theme
	ReplyMarkdownTheme               func(p theme.Palette) *markdown.Theme
	ConfigureDocumentMarkdownOptions func(c *ui.Context, opts *markdown.Options, p theme.Palette, docDir string)

	// 运行时外观与导航壳层协同
	ResolvedDarkTarget  func(c *ui.Context) bool
	SetThemeSource      func(source mygo.ThemeSource)
	HasBlockingNavModal func(allowSettings, allowCmdK bool) bool
	ToggleSidebarClean  func()

	// 右侧面板子模块联动（避免 terminal/files/preview/git/skinstudio 兄弟横向互引）
	OpenFilePreview         func(c *ui.Context, filePath string)
	OpenFilePreviewAtLine   func(c *ui.Context, filePath string, line int)
	FocusPreviewPanel       func(c *ui.Context)
	PreviewRelPath          func(clean string) string
	RefreshPreviewIfChanged func(st *PreviewPanelState)
	OpenFilesPanel          func(c *ui.Context)
	PreparePreviewFileTree  func(st *FilesPanelState, cwd string, extra []string, openPath string)
	BuildPreviewFileTree    func(c *ui.Context, keyPrefix string, st *FilesPanelState, openPath string, onPick func(path string), p theme.Palette)
	StartTerminal           func(tab *PanelTab)
	NewTerminalTab          func() *PanelTab
	ForceClosePanelTab      func(c *ui.Context, id int)

	// 换肤工坊协同（供设置外观页与弹窗门控使用）
	ActiveSkinOverride    func() *theme.SkinOverride
	ActiveStudioSkin      func() (skinstudio.StudioSkin, bool)
	ApplySkinStudioID     func(id *string) bool
	OpenSkinStudioPanel   func(c *ui.Context)
	HasSkinStudioDialog   func() bool
	SkinStudioDisplayName func(m locales.Messages, skin skinstudio.StudioSkin) string

	// 设置、模型、会话与桌面更新协同
	SetWindowVibrancy                 func(on bool)
	SetFontSmoothingPreference        func(on bool, restartToast string)
	SetGateway                        func(gateway magpie.Gateway)
	ToggleModelStar                   func(id string)
	ChangeLocale                      func(tag string)
	CurrentChosenLocale               func() string
	IsOpenAtLogin                     func() bool
	ToggleOpenAtLogin                 func(enabled bool)
	ToggleCmdK                        func(c *ui.Context)
	OpenSession                       func(sessionID string)
	ReloadSessions                    func()
	RestoreDraft                      func(sessionID string)
	DisposeSessionView                func(view *SessionView)
	OpenSessionDeleteConfirm          func(s session.Summary)
	SetSessionArchived                func(id string, archived bool)
	SetSessionActivity                func(id string, mark SessionActivity)
	PruneHistorySession               func(deletedID string)
	RemoveCollapsedThread             func(ids ...string)
	RequestPermissionModeChange       func(mode agent.PermissionMode)
	SyncSessionModelAndEffortOnSwitch func()
	OnWorkspaceChanged                func()
	OnSessionArchivedOrDeleted        func(sessionID string, deleted bool, wasArchived bool)
	RestoreSessionPanelState          func(sessionID string)
	ExportAllSQLite                   func()
	GarbageCollectMediaAsync          func()
	ForgetSessionScratchAsync         func(ids ...string)
	AppVersionString                  func() string
	UpdateProgressRatio               func() float32
	CheckForUpdates                   func(manual bool)
	InstallPendingUpdate              func()
	PausePendingUpdate                func()
	ResumePendingUpdate               func()
	CancelPendingUpdate               func()
	LocalizedUpdateNotes              func(raw, locale string) string
	RelaunchForUpdate                 func()
	ClaimSteward                      func(pluginID string) error
	StopSteward                       func()

	// 桌面宿主、浮层编排与多窗口协同
	HandleFilesDropCopy          func(st *FilesPanelState, paths []string) bool
	HasMainGitDialog             func() bool
	HasSettingsChildOverlay      func() bool
	AttachFilePaths              func(paths []string)
	AttachFilePathsFor           func(cp *ChatPane, paths []string)
	ConfirmRevertMessage         func(c *ui.Context)
	RetryLastTurn                func()
	RetryLastTurnFor             func(sessionID string)
	CurrentContextUsage          func() (ContextUsageInfo, bool)
	HasPendingApprovalForSession func(sessionID string) bool
	NewChatInProject             func(projectID string)
	ProjectNameForSession        func(s session.Summary) string
	SetSessionPinned             func(id string, pinned bool)
	BubbleMarkdownTheme          func(p theme.Palette) *markdown.Theme
	ModelForSession              func(sessionID string) (ComposerModel, bool)
	SaveCurrentDraft             func()
	SessionTitleByID             func(id string) string
	ShowSession                  func(sessionID string)
	StartTurn                    func(view *SessionView, text string, images []llm.Content, isContinue bool, model ComposerModel, fileRefs ...llm.FileAttachment)
	BuildSinglePanelTabContent   func(c *ui.Context, tab *PanelTab, p theme.Palette, frozenTermW float32)
	CleanupPanelTab              func(tab *PanelTab)
	LoadFilePreview              func(st *PreviewPanelState)
	PanelTabNeedsCloseConfirm    func(tab *PanelTab) bool
	RebindFilesPanel             func(st *FilesPanelState, cwd string, extra []string, force bool)
	RefreshGitPanel              func(st *GitPanelState)
	ResetPanelHeaderTransient    func()
	ResolvedThemePalette         func(c *ui.Context) theme.Palette
	ChooseSkinStudioSystemTheme  func(source mygo.ThemeSource)
	DeleteAllArchivedSessions    func()
	OpenGitPanel                 func(c *ui.Context)
	TogglePanelKindShortcut      func(c *ui.Context, kind PanelTabKind)
	PanelTabIcon                 func(tab *PanelTab) *ui.SVG
	PanelTabLabel                func(tab *PanelTab) string
	PanelTabLabelFor             func(tab *PanelTab, m locales.Messages) string
	PanelTabHasGitDialog         func(tab *PanelTab) bool

	// 全局浮层与对话框渲染插槽
	BuildFilesConfirmDialogs             func(c *ui.Context, p theme.Palette)
	BuildPanelAddMenu                    func(c *ui.Context, p theme.Palette)
	BuildSettingsModelsOverlays          func(c *ui.Context, p theme.Palette)
	BuildSettingsOverlay                 func(c *ui.Context, p theme.Palette)
	BuildSkinStudioDialogs               func(c *ui.Context, p theme.Palette)
	BuildStorageAndArchiveConfirmDialogs func(c *ui.Context, p theme.Palette)
	BuildTerminalCloseConfirmDialog      func(c *ui.Context, p theme.Palette)
	BuildTerminalRenameDialog            func(c *ui.Context, p theme.Palette)
	BuildBranchMenuPopover               func(c *ui.Context, p theme.Palette)
	BuildComposerAutocompletePopover     func(c *ui.Context, p theme.Palette)
	BuildFileCandidatesPopover           func(c *ui.Context, p theme.Palette)
	BuildFullAccessConfirmDialog         func(c *ui.Context, p theme.Palette)
	BuildModelMenu                       func(c *ui.Context, p theme.Palette)
	BuildModelSwitchConfirmDialog        func(c *ui.Context, p theme.Palette)
	BuildPermissionMenu                  func(c *ui.Context, p theme.Palette)
	BuildProjectCreateDialog             func(c *ui.Context, p theme.Palette)
	BuildProjectFoldersDialog            func(c *ui.Context, p theme.Palette)
	BuildProjectMenu                     func(c *ui.Context, p theme.Palette)
	BuildProjectPickerPopover            func(c *ui.Context, p theme.Palette)
	BuildProjectRemoveDialog             func(c *ui.Context, p theme.Palette)
	BuildProjectSortMenu                 func(c *ui.Context, p theme.Palette)
	BuildSessionDeleteDialog             func(c *ui.Context, p theme.Palette)
	BuildSessionMenu                     func(c *ui.Context, p theme.Palette)
	BuildSessionRenameDialog             func(c *ui.Context, p theme.Palette)
	BuildSidebarCarriedPill              func(c *ui.Context, p theme.Palette)
	BuildSidebarDrawer                   func(c *ui.Context, p theme.Palette, topInset float32)
	BuildSidebarHoverCard                func(c *ui.Context, p theme.Palette, topInset float32)
	HasFocusedPopoutWindow               func() bool
	SaveCurrentSessionPanelState         func()
	CloseAllSessionTerminals             func()
	StartAutoUpdateLoop                  func(stopCh <-chan struct{})
	OpenAboutAndCheckUpdates             func()
	BuildThinkingMenu                    func(c *ui.Context, p theme.Palette)

	// 侧栏会话、项目与主轨协同
	AllDisplayProviders           func() []llm.ProviderConfig
	OpenSessionWindow             func(sessionID string)
	ExportSessionMarkdown         func(sessionID string)
	ExportSessionSQLite           func(sessionID string)
	HasAnyOverlayOpen             func() bool
	SessionDescendants            func(rootID string) []string
	MoveSessionToProject          func(sessionID, projectID string)
	SetAllProjectsCollapsed       func(collapsed bool)
	SetGlobalProjectSortMode      func(mode string)
	OpenFilesPanelFor             func(c *ui.Context, cwd string, extra []string)
	OpenGitPanelFor               func(c *ui.Context, cwd string)
	SyncOpenPanelsWorkspace       func(force bool)
	InvalidateAutocompleteCaches  func()
	BuildSessionTreeNodes         func(c *ui.Context, keyPrefix, projectID string, nodes []SessionTreeNode, rootIDs []string, draggable bool, now time.Time, p theme.Palette)
	EffectiveDarkTarget           func(c *ui.Context) bool
	HasModalBackdropOpen          func() bool
	HasUpdateIndicator            func() bool
	IsSessionVisible              func(sessionID string) bool
	IsSessionHighlightedInSidebar func(sessionID string) bool
	UnreadNotificationCount       func() int
	StepHistory                   func(delta int)

	// 对话流、输入框、工具审批与消息动作协同
	BuildComposerWorkspaceBar        func(c *ui.Context, p theme.Palette)
	CurrentScope                     func() workspace.Scope
	EffectivePermission              func() (mode agent.PermissionMode, tightened bool, warnings []string)
	EffectivePermissionFor           func(cwd string) (mode agent.PermissionMode, tightened bool, warnings []string)
	RefreshProjectConfigFor          func(cwd string)
	MediaThumbBitmapState            func(relPath string, maxSide int) (bmp *ui.Bitmap, loading bool)
	OpenMarkdownImageLightbox        func(cwd string, msgID int, clickedDest, clickedAlt string)
	OpenSingleMarkdownImageLightbox  func(root, path, title string)
	PushDraftToSessionWindow         func(sessionID, text string)
	SyncSessionWindowDraft           func(sessionID string)
	RunCommandInTerminal             func(c *ui.Context, raw string)
	SelectSettingsProvider           func(id string)
	ReplaceSessionSummary            func(updated session.Summary)
	AddAttachmentsFromDialog         func()
	AddAttachmentsFromDialogFor      func(cp *ChatPane)
	TryPasteClipboardImage           func() bool
	TryPasteClipboardImageFor        func(cp *ChatPane) bool
	CopyImageToClipboard             func(svc ui.Services, relPath string) error
	OpenSentAttachment               func(c *ui.Context, target kit.SentAttachment, onPreviewImage func())
	BuildSentAttachmentMenu          func(c *ui.Context, target kit.SentAttachment, onPreviewImage func(), menu *ui.Menu)
	RemoveQueueItem                  func(view *SessionView, itemID string)
	EditQueueItem                    func(c *ui.Context, view *SessionView, itemID string)
	MoveQueueItem                    func(view *SessionView, itemID string, delta int)
	SendQueueItemNow                 func(view *SessionView, itemID string)
	PromoteQueueItemToSteer          func(view *SessionView, itemID string)
	StopCurrent                      func()
	StopSession                      func(sessionID string)
	ContinueCurrent                  func()
	ContinueSession                  func(sessionID string)
	CarryOnSession                   func(sessionID, prompt string)
	ContextUsageForSession           func(sessionID string) (ContextUsageInfo, bool)
	BeginInlineEdit                  func(c *ui.Context, msg *ChatMessage)
	BeginInlineEditFor               func(c *ui.Context, sessionID string, msg *ChatMessage)
	CancelInlineEdit                 func(msg *ChatMessage)
	SubmitInlineEdit                 func(msg *ChatMessage)
	SubmitInlineEditFor              func(sessionID string, msg *ChatMessage)
	RequestRevertMessage             func(c *ui.Context, msg *ChatMessage, isLastUser bool)
	RequestRevertMessageFor          func(c *ui.Context, sessionID string, msg *ChatMessage, isLastUser bool)
	ForkAtMessage                    func(msg *ChatMessage)
	ForkAtMessageFor                 func(sessionID string, msg *ChatMessage)
	AddQuote                         func(c *ui.Context, rawText, from string)
	RemoveQuote                      func(id string)
	BuildComposer                    func(c *ui.Context, p theme.Palette, centered bool)
	BuildComposerFor                 func(c *ui.Context, p theme.Palette, cp *ChatPane)
	BuildChatPaneFor                 func(c *ui.Context, p theme.Palette, cp *ChatPane)
	BuildChatTitleControlFor         func(c *ui.Context, p theme.Palette, sessionID string, cp *ChatPane)
	ObserveSelectionQuotePopoutInput func(sw *SessionPopoutWindow, ev ui.InputEvent)
	BuildThinkingBlock               func(c *ui.Context, view *SessionView, m *ChatMessage, live bool, p theme.Palette)

	// 斜杠命令、设置管理页与独立窗口协同
	SubmitComposer                       func(raw string, later bool, setText func(string))
	SubmitPopoutComposer                 func(sessionID, raw string, later bool, setText func(string))
	SendMessageToViewWithDelivery        func(view *SessionView, allowCreateDraft bool, rawText string, atts []PendingAttachment, quotes []DraftQuote, deliver commands.Delivery, later bool)
	OpenCommandsSettings                 func()
	BuildCommandsSettingsOverlays        func(c *ui.Context, p theme.Palette)
	HasSettingsCommandsOverlay           func() bool
	BuildPersonalizationSettingsOverlays func(c *ui.Context, p theme.Palette)
	ExecuteCompactForSession             func(sessionID, note string, clearDraft func(), pushToast func(ui.Toast))
	EffectiveProjectConfigFor            func(cwd string) project.ProjectConfig
	OnMainWindowFocused                  func()
	ClearComposerDraft                   func(setText func(string))
	ApplySessionProjectForClear          func(sessionID string)
	ExpandComposerForSessionAsync        func(sessionID, raw string, onDone func(text string, deliver commands.Delivery, errMsg string)) (syncText string, syncDeliver commands.Delivery, syncErr string, async bool)

	// 会话右上角环境卡片与 Git / AI 提交说明协同
	BuildEnvironmentCard        func(c *ui.Context, view *SessionView, width float32, p theme.Palette)
	PopulateEnvironmentGitHost  func(host *envview.Host, cwd string)
	BuildEnvCommitDialogOverlay func(c *ui.Context, p theme.Palette)
	LoadBranchesFor             func(cwd string)
	SwitchGitBranch             func(cwd, target string)
	CreateAndSwitchGitBranch    func(cwd, target string)
	CreateTurnModel             func(model ComposerModel) agent.Model
	ResolveComposerModelPricing func(model ComposerModel) *llm.ModelPricing

	// Phase 4：文件交付审核、连文件撤回、待办/ask_user/选择卡与计划模式协同
	OpenReviewPanel          func(c *ui.Context, sessionID, cwd, turnKey, title, singleFile string, sum filechanges.Summary)
	RequestDeliveryUndo      func(sessionID, cwd, turnKey, singlePath string, changeIDs []string)
	ExecuteDeliveryUndo      func(c *ui.Context)
	ExecuteRevertWithFiles   func(c *ui.Context, undoFiles bool)
	OpenPlanPanel            func(c *ui.Context, sessionID, reqID, title, filePath, md string)
	TogglePlanMode           func(c *ui.Context)
	TogglePlanModeFor        func(c *ui.Context, sessionID string)
	SendChoiceCardMessage    func(c *ui.Context, cardKey, text string)
	SendChoiceCardMessageFor func(c *ui.Context, sessionID, cardKey, text string)
	DismissChoiceCard        func(sessionID, cardKey string)
	ResolveAskUser           func(id string, reply statewf.AskUserReply)
	ResolvePlanApproval      func(id string, reply statewf.PlanReply)
	RetryTurnFromTodo        func(c *ui.Context)
	PanelFocusWithin         func(c *ui.Context) bool

	// Phase 5：后台任务、调用轨迹、项目脚本与工作树等待条协同
	OpenTasksPanel               func(c *ui.Context, locateJobID string)
	OpenTracePanel               func(c *ui.Context, sessionID string)
	OpenScriptsSettings          func(projectID string)
	BuildDiagnosticsOverlays     func(c *ui.Context, p theme.Palette)
	BuildScriptsSettingsOverlays func(c *ui.Context, p theme.Palette)
	BuildSetupStatusBar          func(c *ui.Context, p theme.Palette)
	RunProjectScript             func(c *ui.Context, sessionID, projectID, cwd, scriptID string)
	StopProjectScript            func(sessionID, jobID string)
	RevealProjectScript          func(sessionID, jobID string)
	RunWorktreeInit              func(ctx context.Context, req corescripts.WorktreeInitRequest) (corescripts.WorktreeInitOutcome, error)
	HasDiagnosticsModalOpen      func() bool
	HasDiagnosticsPopoverOpen    func() bool

	// Phase 6：扩展中心页、MCP Elicitation、钩子审核与运行记录、记忆只读预览与扩展设置子浮层
	BuildExtensionsTopBar    func(c *ui.Context, p theme.Palette)
	BuildExtensionsHubPage   func(c *ui.Context, p theme.Palette)
	BuildExtensionsOverlays  func(c *ui.Context, p theme.Palette)
	BuildComposerExtWidgets  func(c *ui.Context, p theme.Palette)
	BuildSettingsExtOverlays func(c *ui.Context, p theme.Palette)
	OpenHookRunsModal        func(sessionID string)
	OpenMemoryFilePreview    func(path, title string)
	HasExtensionsModalOpen   func() bool
	RefreshPendingHooks      func(cwd string)

	// Wave 3 对齐补齐：压缩进度、环境端口发现、脚本直达编辑、终端分 Shell 转义与独立更新弹窗
	ApplyCompactionProgress  func(view *SessionView, stage string, manual bool, via, reason string, attempt int, errText string, beforeMsgs, afterMsgs int, run *session.CompactionRun)
	TriggerEndpointDiscovery func(sessionID string)
	OpenScriptEditor         func(projectID, scriptID string)
	QuoteTerminalPaths       func(tab *PanelTab, paths []string) string
	OpenUpdateDialog         func()
	BuildUpdateDialog        func(c *ui.Context, p theme.Palette)
	IsUpdateDialogOpen       func() bool

	// Phase 8 & 9：统一外链路由、办公文档内存预览、Worktree 生命周期、Diff 评论、背景磨砂、看图标注与全局截屏
	MainWindow                       func() *mygo.Window
	HasAnyWindowFocused              func() bool
	OpenURL                          func(rawURL, sessionID string, forceExternal bool) error
	OpenMemoryDocumentPreview        func(c *ui.Context, sessionID, docID, name string, data []byte) error
	SessionWorktreeMark              func(sessionID string) (branch string, detached bool, conflict bool, ok bool)
	WorktreeDeleteWarning            func(sessionID string) (uncommitted []string, unmerged int, branch string, ok bool)
	PrepareSessionWorktreeBeforeSend func(sessionID, projectID, cwd string) (newCWD string, err error)
	RestoreSessionWorktreeIfNeeded   func(sessionID string) (newCWD string, err error)
	BuildWorktreeComposerBar         func(c *ui.Context, p theme.Palette, sessionID string)
	SendDiffCommentsToAgent          func(sessionID, prompt string, fromPopout bool)
	ApplyComposerDraft               func(sessionID, text string, appendMode bool, attachPaths []string)
	OpenLightboxAnnotate             func(srcPath string, fromBubble bool, sessionID string)
	OpenGlobalScreenshot             func()
	BuildBackdropLayer               func(c *ui.Context, p theme.Palette, scope string)
	SendNativeUIMessage              func(c *ui.Context, sessionID, blockKey, displayText, modelText string) bool
	SaveNativeUIState                func(sessionID, blockKey string, stateJSON json.RawMessage)
	RecordNativeUIDiagnostic         func(sessionID, blockKey, message string)
}
