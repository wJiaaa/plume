// app_state.go 定义主应用 app 的命名子域状态结构体，以及面向多窗口与双会话分屏的 sessionUIStore / workspaceCache 单一事实源。
package app

import (
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/gitutil"
	"plume/internal/llm"
	"plume/internal/markdown"
	"plume/internal/prefs"
	"plume/internal/project"
	"plume/internal/session"
	commandsview "plume/internal/view/commands"
	envview "plume/internal/view/environment"
)

// sessionUIEntry 汇总单个会话在多窗口与双会话分屏间共享的 UI 单一事实源（草稿、面板态、滚动位等）。
type sessionUIEntry struct {
	draft sessionDraft
	panel *sessionPanelState
}

// workspaceCacheEntry 缓存单个工作目录的 Git 状态与项目级安全配置快照，避免分屏不同项目时互相覆盖。
type workspaceCacheEntry struct {
	gitStatus       gitutil.Status
	hasGit          bool
	projectCfg      project.ProjectConfig
	hasCfg          bool
	branches        gitutil.BranchList
	hasBranch       bool
	gitFiles        []string
	gitFilesLoaded  bool
	gitFilesLoading bool
}

// hostBridgeState 封装宿主原生桌面回调与后台串行写盘通道。
type hostBridgeState struct {
	// update 把 fn 送到主线程跑并重画：窗口里是 Window.Update，测试里换成自己排的队。
	update                   func(fn func())
	setVibrancy              func(bool)
	setFontSmoothing         func(bool)
	applyThemeSource         func(mygo.ThemeSource)
	notifyDesktop            func(sessionID, title, body string)
	setKeepAwake             func(active bool)
	mainWindowBounds         func() mygo.Rectangle
	isWindowFocused          func() bool
	focusMainWindow          func()
	minimizeMainWindow       func()
	toggleMaximizeMainWindow func()
	closeMainWindow          func()
	refreshTray              func()
	openAtLogin              func() bool
	setOpenAtLogin           func(bool) error
	chosenLocale             func() string
	setLocale                func(string)
	updater                  appUpdater
	upd                      updateState
	newPopoutWindow          popoutWindowFactory
	newWebView               func(opts mygo.WebViewOptions) (*mygo.WebView, error)
	openFileDialog           func(opts mygo.OpenDialogOptions) ([]string, error)
	openDirDialog            func(opts mygo.OpenDialogOptions) ([]string, error)
	saveFileDialog           func(opts mygo.SaveDialogOptions) (string, error)
	readClipboardImage       func() []byte
	writeClipboardText       func(string)
	writeClipboardImage      func([]byte) error
	openPathFn               func(path string) error
	openCommandFileFn        func(path string) error
	trashPathFn              func(path string) error
	prefsWriter              *prefs.Writer
	projectWritesMu          sync.Mutex
	projectWritesCond        *sync.Cond
	projectWrites            [][]project.Project
	projectClosed            bool
	projectDone              chan struct{}
	queueDBMu                sync.Mutex
	queueDBCond              *sync.Cond
	queueDBTasks             []func()
	queueDBClosed            bool
	queueDBDone              chan struct{}
	turnWG                   sync.WaitGroup
	closeOnce                sync.Once
	keepAwakeActive          bool
}

// workspaceUIState 封装项目菜单、多源目录、Git 分支状态、项目配置与按目录索引的 workspaceCache。
type workspaceUIState struct {
	projectMenu             *projectMenuState
	projectMenuAnchorHandle ui.Handle
	projectPickerOpen       bool
	projectPickerHandle     ui.Handle
	projectPickerQuery      string
	projectSearchHandle     ui.Handle
	projectPickerScroll     ui.ScrollState
	projectFoldersModal     string
	projectEditName         string
	projectEditInput        ui.Handle
	projectRemoveConfirm    *projectRemoveState
	projectCreate           *projectCreateState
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
	envCommitState          *gitPanelState
	projectCfgCWD           string
	projectCfgLoaded        bool
	projectCfg              project.ProjectConfig
	projectCfgGen           int
	workspaceCache          map[string]*workspaceCacheEntry
}

// panelHostState 封装右侧多标签面板、内嵌终端与独立多窗口（会话窗/面板窗）状态。
type panelHostState struct {
	newTerminal        terminalFactory
	panelOpen          bool
	panelResizer       edgeResizerState
	panelLastBodyW     float32
	panelHandle        ui.Handle
	panelRect          ui.Rect
	filesDropHandler   func(st *filesPanelState, paths []string) bool
	panelTabs          []*panelTab
	panelTabScroll     ui.ScrollState
	panelTabScrollToID int
	panelHeader        panelHeaderState
	activePanelTabID   int
	nextPanelTabID     int
	nextTerminalNum    int
	panelAddMenuOpen   bool
	panelAddMenuIdx    int
	panelAddBtnHandle  ui.Handle
	panelAddMenuHandle ui.Handle
	sessionPanels      map[string]*sessionPanelState
	sessionWindows     map[string]*sessionPopoutWindow
	panelWindows       []*panelPopoutWindow
	nextPanelWinID     int
}

// settingsUIState 封装设置浮层、已归档列表检索选择与存储统计状态。
type settingsUIState struct {
	settingsOpen           bool
	settingsSection        settingsSectionID
	settingsScroll         ui.ScrollState
	settingsGeneralActive  bool
	settingsCommands       commandsview.State
	settingsCommandsActive bool
	settingsOverlay        settingsOverlayState
	settingsModels         settingsModelsState
	openAtLoginState       bool
	openAtLoginLoaded      bool
	retryOpenKind          llm.FailureKind
	projectLayers          projectLayersState
	colorPickerKey         string
	colorPickerAnchors     map[string]*ui.Handle
	appearanceFonts        appearanceFontsState

	archivedQuery          string
	archivedProjectFilter  string
	archivedExpandedGroups map[string]bool
	archivedSelectMode     bool
	archivedSelected       map[string]bool
	archivedClearConfirm   bool
	archivedClearBusy      bool
	archivedListState      ui.ListState
	archivedCacheValid     bool
	archivedCacheSig       uint64
	archivedCacheCount     int
	archivedAllCount       int
	archivedFiltered       []session.Summary

	storageStats     session.StorageStats
	storageLoaded    bool
	storageLoading   bool
	storagePurgeBusy bool
	storageDateStart string
	storageDateEnd   string
	storageDateErr   string
	storageRangeBusy bool
}

// composerUIState 封装输入框、附件、引文、历史翻阅、Markdown 渲染缓存及按会话索引的 sessionUIStore。
type composerUIState struct {
	input              string
	inputHandle        ui.Handle
	composerHandle     ui.Handle
	attachments        []pendingAttachment
	nextAttachmentID   int
	mediaBitmaps       mediaBitmapCache
	markdownImages     markdownImageCache
	quotes             []draftQuote
	nextQuoteID        int
	quotePreviewID     string
	inputHistoryCursor int
	inputHistoryBackup string
	// pendingDraft、pendingDraftSet、pendingFocusEnd、pendingFocus 在下一次构建输入框时写入草稿并调整光标和焦点。
	pendingDraft           string
	pendingDraftSet        bool
	pendingDraftFromPopout bool
	pendingFocusEnd        bool
	pendingFocus           bool
	ac                     composerAutocompleteState
	welcomeShown           int
	welcomeScroll          ui.ScrollState
	composerArriveAt       time.Time
	md                     markdown.Options
	bubbleMD               markdown.Options
	thinkingMD             markdown.Options
	mdBind                 mdOptionBinding
	bubbleMDBind           mdOptionBinding
	thinkingMDBind         mdOptionBinding
	mdTheme                *markdown.Theme
	bubbleMDTheme          *markdown.Theme
	thinkingMDTheme        *markdown.Theme
	mdThemeKey             mdThemeKey
	mdAnimPalKey           mdAnimPaletteKey
	mdAnimPal              palette
	mdAnimPalValid         bool
	mdTableWrap            map[string]bool
	fileExistCache         map[string]workspacePathKind
	fileExistCWD           string
	fileRefCache           workspaceFileRefCache
	extFileExistCache      map[string]workspacePathKind
	mediaGCMu              sync.Mutex
	mediaGCRunning         bool
	mediaGCPending         bool
	mediaGCKeep            map[string]bool
	draftModelID           string
	draftThinkingEffort    string
	sessionModelPersistGen map[string]int
	sessionUIStore         map[string]*sessionUIEntry
}

// overlayUIState 封装模型菜单、Cmd+K、通知、上下文、思考档位、确认弹窗、灯箱与待审批工具队列。
type overlayUIState struct {
	modelsGen          uint64
	modelCache         modelMenuCache
	modelMenuOpen      bool
	modelBtnHandle     ui.Handle
	modelSelectHandle  ui.Handle
	modelMenuCollapsed map[string]bool
	modelMenuQuery     string
	modelMenuPrevQuery string
	modelMenuPick      modelRailPick
	modelMenuActive    int
	modelMenuKeyed     bool
	modelMenuPtrInit   bool
	modelMenuLastPtr   ui.Point
	modelMenuScroll    ui.ScrollState
	modelSearchHandle  ui.Handle

	cmdKOpen               bool
	cmdKQuery              string
	cmdKPrevQuery          string
	cmdKActive             int
	cmdKInputHandle        ui.Handle
	cmdKScroll             ui.ScrollState
	notifyMenuOpen         bool
	notifyBtnHandle        ui.Handle
	contextMenuOpen        bool
	contextBtnHandle       ui.Handle
	thinkingMenuOpen       bool
	thinkingHelpOpen       bool
	thinkingSliderVal      float64
	thinkingBtnHandle      ui.Handle
	revertConfirm          *revertConfirmState
	retryConfirm           bool
	lightbox               *imageLightboxState
	terminalCloseConfirm   *terminalCloseConfirmState
	terminalRename         *terminalRenameState
	storagePurgeConfirm    *storagePurgeConfirmState
	archivedBatchDeleteIDs []string
	fileDeleteConfirm      *fileDeleteConfirmState
	fileConflictConfirm    *fileConflictConfirmState
	fileCandidatesMenu     *fileCandidatesMenuState
	modelSwitchConfirm     *modelSwitchConfirmState
	forkingSession         bool
	lastWinW               float32
	composerFocusedLast    bool
	shiftHeld              bool
	toastCounts            map[string]int
	toastCountGen          map[string]int

	approvals           []*pendingApproval
	collapsedApprovalID string
	permMenuOpen        bool
	permBtnHandle       ui.Handle
	fullAccessConfirm   bool
	envCard             envview.State
}

func (a *app) workspaceCacheEntryFor(cwd string) *workspaceCacheEntry {
	if cwd == "" {
		return nil
	}
	if a.workspaceCache == nil {
		a.workspaceCache = map[string]*workspaceCacheEntry{}
	}
	e, ok := a.workspaceCache[cwd]
	if !ok {
		e = &workspaceCacheEntry{}
		a.workspaceCache[cwd] = e
	}
	return e
}

func (a *app) sessionUIEntryFor(sessionID string) *sessionUIEntry {
	if a.sessionUIStore == nil {
		a.sessionUIStore = map[string]*sessionUIEntry{}
	}
	e, ok := a.sessionUIStore[sessionID]
	if !ok {
		e = &sessionUIEntry{}
		a.sessionUIStore[sessionID] = e
	}
	return e
}
