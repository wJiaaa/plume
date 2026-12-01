// 应用主壳状态结构体 app 定义（仅在主 UI 线程读写，后台结果经 update 回调送回主线程）。
// 各子域方法分布：app_runtime.go / app_session.go / app_queue.go / app_turn.go / app_actions.go / app_lifecycle.go / app_view.go。
package main

import (
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"plume/internal/agent"
	"plume/internal/gitutil"
	"plume/internal/magpie"
	"plume/internal/project"
	"plume/internal/session"
	"plume/internal/ui/pluginsurface"
)

// app 是窗口显示的状态，只在主线程上读写；后台的活经 update 把结果送回主线程。
// 字段按功能子域清晰分区，每个分区旁注明对应的主要实现文件簇，方便快速定位源码。
type app struct {
	// --- 1. 核心依赖、桌面桥接与异步落盘（main.go / desktop*.go / app_runtime.go） ---
	dataDir  string
	store    *session.Store
	agent    *agent.Agent
	newModel modelFactory
	// update 把 fn 送到主线程跑并重画：窗口里是 Window.Update，测试里换成自己排的队。
	update             func(fn func())
	setVibrancy        func(bool)
	applyThemeSource   func(mygo.ThemeSource)
	notifyDesktop      func(sessionID, title, body string)
	setKeepAwake       func(active bool)
	mainWindowBounds   func() mygo.Rectangle
	focusMainWindow    func()
	refreshTray        func()
	openAtLogin        func() bool
	setOpenAtLogin     func(bool) error
	updater            appUpdater
	upd                updateState
	newPopoutWindow    popoutWindowFactory
	openFileDialog     func(opts mygo.OpenDialogOptions) ([]string, error)
	openDirDialog      func(opts mygo.OpenDialogOptions) ([]string, error)
	saveFileDialog     func(opts mygo.SaveDialogOptions) (string, error)
	readClipboardImage func() []byte
	preferenceWrites   chan []byte
	projectWrites      chan []project.Project
	keepAwakeActive    bool

	// --- 2. 全局提示、用户偏好与 Magpie 网关/模型列表（preferences.go / app_runtime.go） ---
	// errorText 不为空时画在窗口顶上（常驻级错误）。
	errorText     string
	pendingToasts []ui.Toast
	prefs         preferences

	gateway      magpie.Gateway
	gatewayError string
	models       []composerModel
	modelIdx     int

	// --- 3. 会话列表、草稿与导航历史（app_session.go / app_turn.go / app_queue.go） ---
	sessions   []session.Summary
	projects   []project.Project
	views      map[string]*sessionView
	draft      *sessionView
	drafts     map[string]sessionDraft
	currentID  string
	history    []string
	historyIdx int
	nextMsgID  int

	// --- 4. 项目管理、多源目录、Git 分支/状态与项目配置（projects_*.go） ---
	projectMenu             *projectMenuState
	projectMenuAnchorHandle ui.Handle
	projectPickerOpen       bool
	projectPickerHandle     ui.Handle
	projectPickerQuery      string
	projectSearchHandle     ui.Handle
	projectPickerScroll     ui.ScrollState
	projectFoldersModal     string
	projectRemoveConfirm    *projectRemoveState
	projectCreate           *projectCreateState
	sessionMoveSubmenu      bool
	branchMenuOpen          bool
	branchChipHandle        ui.Handle
	branchMenuQuery         string
	branchSearchHandle      ui.Handle
	branchMenuScroll        ui.ScrollState
	branchSwitching         bool
	branchCache             map[string]gitutil.BranchList
	branchLoadingCWD        string
	branchLoadGen           int
	gitStatusPath           string
	gitStatus               *gitutil.Status
	gitStatusCache          map[string]gitutil.Status
	gitStatusBusy           bool
	gitStatusGen            int
	projectCfgCWD           string
	projectCfgLoaded        bool
	projectCfg              project.ProjectConfig
	projectCfgGen           int

	// --- 5. 侧栏与主工作区列宽布局（sidebar*.go / app_view.go） ---
	sidebarOpen             bool
	sidebarResizer          edgeResizerState
	sidebarScroll           ui.ScrollState
	sidebarDrawerScroll     ui.ScrollState
	sessionList             sessionListState
	sessionMenuAnchorHandle ui.Handle
	chatTitleMenuHandle     ui.Handle
	chatPaneHandle          ui.Handle
	// 上一帧决定对话列宽的几个量（窗口宽、侧栏宽与展开进度、面板宽与展开进度），见 buildUnifiedFrame。
	chatColumnLayout [5]float32

	// --- 6. 右侧多标签面板（终端 / 文件 / 预览 / Git）（panel*.go） ---
	newTerminal        terminalFactory
	panelOpen          bool
	panelResizer       edgeResizerState
	panelLastBodyW     float32
	panelHandle        ui.Handle
	panelTabs          []*panelTab
	panelTabScroll     ui.ScrollState
	activePanelTabID   int
	nextPanelTabID     int
	nextTerminalNum    int
	panelAddMenuOpen   bool
	panelAddMenuIdx    int
	panelAddBtnHandle  ui.Handle
	panelAddMenuHandle ui.Handle
	sessionPanels      map[string]*sessionPanelState

	// --- 7. 独立多窗口（会话独立窗口、面板独立窗口）（windows*.go） ---
	sessionWindows map[string]*sessionPopoutWindow
	panelWindows   []*panelPopoutWindow
	nextPanelWinID int

	// --- 8. 设置弹窗、已归档与存储统计（settings*.go） ---
	settingsOpen    bool
	settingsSection settingsSectionID
	settingsScroll  ui.ScrollState

	archivedQuery        string
	archivedSelectMode   bool
	archivedSelected     map[string]bool
	archivedClearConfirm bool

	storageStats     session.StorageStats
	storageLoaded    bool
	storageLoading   bool
	storagePurgeBusy bool

	// --- 9. 输入框、附件、引文、自动补全与 Markdown 渲染缓存（chat_*.go / composer_autocomplete*.go） ---
	input              string
	inputHandle        ui.Handle
	composerHandle     ui.Handle
	attachments        []pendingAttachment
	nextAttachmentID   int
	mediaBitmaps       map[string]*ui.Bitmap
	quotes             []draftQuote
	nextQuoteID        int
	quotePreviewID     string
	inputHistoryCursor int
	inputHistoryBackup string
	// pendingDraft、pendingDraftSet、pendingFocusEnd、pendingFocus 在下一次构建输入框时写入草稿并调整光标和焦点。
	pendingDraft    string
	pendingDraftSet bool
	pendingFocusEnd bool
	pendingFocus    bool
	ac              composerAutocompleteState
	// welcomeShown 每回到一次新对话加一，欢迎页按它换 key，好重播入场。
	welcomeShown     int
	welcomeScroll    ui.ScrollState
	composerArriveAt time.Time
	md               markdown.Options
	bubbleMD         markdown.Options
	thinkingMD       markdown.Options
	mdTheme          *markdown.Theme
	bubbleMDTheme    *markdown.Theme
	thinkingMDTheme  *markdown.Theme
	mdThemeKey       mdThemeKey
	mdTableWrap      map[string]bool
	fileExistCache   map[string]workspacePathKind
	fileExistCWD     string

	// --- 10. 模型选择器弹层（model_menu*.go） ---
	modelMenuOpen         bool
	modelMenuFromSettings bool
	modelBtnHandle        ui.Handle
	modelSelectHandle     ui.Handle
	modelMenuCollapsed    map[string]bool
	modelMenuQuery        string
	modelMenuPrevQuery    string
	modelMenuPick         modelRailPick
	modelMenuActive       int
	modelMenuKeyed        bool
	modelMenuLastPtr      ui.Point
	modelMenuScroll       ui.ScrollState
	modelSearchHandle     ui.Handle

	// --- 11. 全局浮层、确认框与看图器（overlays*.go / effort.go） ---
	cmdKOpen          bool
	cmdKQuery         string
	cmdKPrevQuery     string
	cmdKActive        int
	cmdKInputHandle   ui.Handle
	cmdKScroll        ui.ScrollState
	notifyMenuOpen    bool
	notifyBtnHandle   ui.Handle
	contextMenuOpen   bool
	contextBtnHandle  ui.Handle
	thinkingMenuOpen  bool
	thinkingHelpOpen  bool
	thinkingSliderVal float64
	thinkingBtnHandle ui.Handle
	revertConfirm     *revertConfirmState
	retryConfirm      bool
	lightbox          *imageLightboxState

	// --- 12. 工具审批队列与权限模式选择器（chat_tools_approval.go / chat_tools_diff.go） ---
	approvals           []*pendingApproval
	collapsedApprovalID string
	permMenuOpen        bool
	permBtnHandle       ui.Handle
	fullAccessConfirm   bool

	// --- 13. 声明式插件 UI 表面停靠区（internal/ui/pluginsurface） ---
	pluginSurfaces *pluginsurface.State
}
