// app.go 定义主应用状态结构体 app 与初始化入口 newApp。
package main

import (
	"net/http"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"plume/internal/agent"
	"plume/internal/gitutil"
	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/magpie"
	"plume/internal/markdown"
	"plume/internal/prefs"
	"plume/internal/project"
	"plume/internal/session"
	"plume/internal/skinstudio"
	"plume/internal/tools"
	"plume/internal/ui/pluginsurface"
)

// app 是窗口显示的状态，只在主线程上读写；后台的活经 update 把结果送回主线程。
type app struct {
	// ---- 1. 核心服务与宿主桥接（存储、Agent、原生桌面回调） ----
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
	chosenLocale       func() string
	setLocale          func(string)
	updater            appUpdater
	upd                updateState
	newPopoutWindow    popoutWindowFactory
	openFileDialog     func(opts mygo.OpenDialogOptions) ([]string, error)
	openDirDialog      func(opts mygo.OpenDialogOptions) ([]string, error)
	saveFileDialog     func(opts mygo.SaveDialogOptions) (string, error)
	readClipboardImage func() []byte
	writeClipboardText func(string)
	prefsWriter        *prefs.Writer
	projectWritesMu    sync.Mutex
	projectWritesCond  *sync.Cond
	projectWrites      [][]project.Project
	projectClosed      bool
	projectDone        chan struct{}
	queueDBMu          sync.Mutex
	queueDBCond        *sync.Cond
	queueDBTasks       []func()
	queueDBClosed      bool
	queueDBDone        chan struct{}
	turnWG             sync.WaitGroup
	closeOnce          sync.Once
	keepAwakeActive    bool

	// ---- 2. 全局提示、用户偏好与模型网关 ----
	// errorText 不为空时画在窗口顶上（常驻级错误）。
	errorText     string
	pendingToasts []ui.Toast
	prefs         preferences

	gateway            magpie.Gateway
	gatewayError       string
	providers          []llm.ProviderConfig
	providerHTTPClient *http.Client
	newProviderModel   func(composerModel) agent.Model
	models             []composerModel
	modelIdx           int

	// ---- 3. 会话列表、草稿视图与历史导航 ----
	sessions   []session.Summary
	projects   []project.Project
	views      map[string]*sessionView
	draft      *sessionView
	drafts     map[string]sessionDraft
	currentID  string
	history    []string
	historyIdx int
	nextMsgID  int

	// ---- 4. 项目菜单、多源目录、Git 分支状态与项目配置缓存 ----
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

	// ---- 5. 侧栏与主内容列宽布局 ----
	sidebarOpen             bool
	sidebarResizer          edgeResizerState
	sidebarScroll           ui.ScrollState
	sidebarDrawerScroll     ui.ScrollState
	sessionList             sessionListState
	sessionMenuAnchorHandle ui.Handle
	chatTitleMenuHandle     ui.Handle
	chatPaneHandle          ui.Handle
	// 上一帧决定对话列宽的几个量（窗口宽、侧栏宽与展开进度、面板宽与展开进度、正文上限宽），见 buildUnifiedFrame。
	chatColumnLayout [6]float32

	// ---- 6. 右侧多标签面板与内嵌终端 ----
	newTerminal        terminalFactory
	panelOpen          bool
	panelResizer       edgeResizerState
	panelLastBodyW     float32
	panelHandle        ui.Handle
	panelTabs          []*panelTab
	panelTabScroll     ui.ScrollState
	panelHeader        panelHeaderState
	activePanelTabID   int
	nextPanelTabID     int
	nextTerminalNum    int
	panelAddMenuOpen   bool
	panelAddMenuIdx    int
	panelAddBtnHandle  ui.Handle
	panelAddMenuHandle ui.Handle
	sessionPanels      map[string]*sessionPanelState

	// ---- 7. 独立多窗口（会话独立窗口、面板独立窗口） ----
	sessionWindows map[string]*sessionPopoutWindow
	panelWindows   []*panelPopoutWindow
	nextPanelWinID int

	// ---- 8. 设置弹窗、归档会话与存储统计 ----
	settingsOpen          bool
	settingsSection       settingsSectionID
	settingsScroll        ui.ScrollState
	settingsGeneralActive bool
	settingsOverlay       settingsOverlayState
	settingsModels        settingsModelsState
	openAtLoginState      bool
	openAtLoginLoaded     bool

	// 已归档页面搜索与批量选择状态
	archivedQuery        string
	archivedSelectMode   bool
	archivedSelected     map[string]bool
	archivedClearConfirm bool
	archivedClearBusy    bool
	archivedListState    ui.ListState
	archivedCacheValid   bool
	archivedCacheSig     uint64
	archivedCacheCount   int
	archivedAllCount     int
	archivedFiltered     []session.Summary

	// 存储设置页状态
	storageStats     session.StorageStats
	storageLoaded    bool
	storageLoading   bool
	storagePurgeBusy bool

	// ---- 9. 输入框、附件、引文、输入历史与 Markdown 渲染缓存 ----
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

	// ---- 10. 模型选择器弹层 ----
	modelsGen             uint64
	modelCache            modelMenuCache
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

	// ---- 11. 全局浮层（Cmd+K、通知、上下文用量、思考档位、确认弹窗、灯箱） ----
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

	// ---- 12. 工具审批队列与权限模式 ----
	approvals           []*pendingApproval
	collapsedApprovalID string
	permMenuOpen        bool
	permBtnHandle       ui.Handle
	fullAccessConfirm   bool

	// ---- 13. 声明式插件 UI 表面快照（仅消费不可变 uischema 快照与纯值回调，不持有 pluginhost 引用） ----
	pluginSurfaces *pluginsurface.State

	// ---- 14. 换肤工坊内置扩展状态（皮肤库、主题覆写缓存与面板弹窗） ----
	skinStudio skinStudioState
}

// newApp 给出停在新对话上的 app，并启动后台顺序写盘。store 为 nil 时只能看不能用，原因在 errorText。
func newApp(dataDir string, store *session.Store, pref preferences, update func(fn func())) *app {
	pref.SidebarWidth = normalizeSidebarWidth(pref.SidebarWidth)
	pref.PanelWidth = normalizePanelWidth(pref.PanelWidth)
	a := &app{
		dataDir:            dataDir,
		store:              store,
		newModel:           anthropicModel,
		newTerminal:        terminal.New,
		updater:            mygoUpdaterAdapter{},
		newPopoutWindow:    defaultPopoutWindowFactory,
		openFileDialog:     mygo.Dialog.Open,
		openDirDialog:      mygo.Dialog.Open,
		saveFileDialog:     mygo.Dialog.Save,
		readClipboardImage: mygo.Clipboard.ReadImage,
		writeClipboardText: mygo.Clipboard.WriteText,
		applyThemeSource:   mygo.Theme.SetSource,
		update:             update,
		projectDone:        make(chan struct{}),
		queueDBDone:        make(chan struct{}),
		prefs:              pref,
		views:              map[string]*sessionView{},
		drafts:             map[string]sessionDraft{},
		sessionPanels:      map[string]*sessionPanelState{},
		sessionWindows:     map[string]*sessionPopoutWindow{},
		history:            []string{""},
		sidebarOpen:        true,
		sessionList:        newSessionListState(),
		settingsSection:    secGeneral,
		modelMenuPick:      railPickAll,
		modelMenuLastPtr:   ui.Point{X: -1, Y: -1},
		inputHistoryCursor: -1,
		archivedSelected:   map[string]bool{},
		ac:                 composerAutocompleteState{pendingCursor: -1},
		pluginSurfaces:     pluginsurface.NewState(nil),
	}
	a.projectWritesCond = sync.NewCond(&a.projectWritesMu)
	a.queueDBCond = sync.NewCond(&a.queueDBMu)
	a.prefsWriter = prefs.NewWriter(dataDir, func(err error) {
		message := locales.ErrorPrefsSaveFailed(err.Error())
		if update != nil {
			update(func() { a.errorText = message })
		}
	})
	a.initSkinStudio()
	if store != nil {
		reg := agent.NewRegistry()
		tools.RegisterBuiltins(reg)
		skinstudio.RegisterTool(reg, a.skinStudio.store)
		a.agent = agent.NewWithRegistry(store, reg)
	}
	go a.writeProjectsInOrder()
	go a.runQueueDBLoop()
	return a
}

// close 幂等回收全部运行中会话、更新任务、面板终端及后台写盘协程，有界等待在途落盘后再返回。
func (a *app) close() {
	a.closeOnce.Do(func() {
		for _, view := range a.views {
			if view != nil && view.cancel != nil {
				view.cancel()
			}
		}
		if a.draft != nil && a.draft.cancel != nil {
			a.draft.cancel()
		}
		if a.upd.cancel != nil {
			a.upd.cancel()
		}
		// 有界等待已取消的在途对话完成最后一次落盘，避免随后的 store.Close() 截断中断内容。
		turnsDone := make(chan struct{})
		go func() {
			a.turnWG.Wait()
			close(turnsDone)
		}()
		select {
		case <-turnsDone:
		case <-time.After(2 * time.Second):
		}
		a.closeAllSessionTerminals()
		a.closeQueueDBWriter()
		a.prefsWriter.Close()
		a.closeProjectWriter()
	})
}
