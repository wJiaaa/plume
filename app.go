package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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
	"plume/internal/project"
	"plume/internal/session"
	"plume/internal/tools"
)

// chatMessage 是对话里画出来的一条消息。
type chatMessage struct {
	id   int
	seq  int
	mine bool
	text string
	// thinking 存模型的思考过程；thinkingOpen 控制展开/折叠，默认收起（对齐旧 Plume ThinkingBlock）。
	thinking           string
	thinkingOpen       bool
	thinkingStartedAt  time.Time
	thinkingDurationMs int64
	thinkingScroll     ui.ScrollState
	thinkingPinned     bool
	// bubbleExpanded 控制超长用户消息（>14 行）折叠展开状态；以下字段缓存测字高度避免每帧重测。
	bubbleExpanded     bool
	bubbleMeasureText  string
	bubbleMeasureWidth float32
	bubbleMeasureSize  float32
	bubbleMeasuredH    float32
	// inlineEditing 与 inlineEditDraft 承载用户气泡原地编辑状态（对齐旧 Plume MessageEditor）。
	inlineEditing    bool
	inlineEditDraft  string
	inlineEditHandle ui.Handle
	inlineEditFocus  bool
	// images 存用户消息附带的图片块。
	images []llm.Content
	// toolCalls 存这一步助手调用的工具和配对结果；toolsExpanded 保留向后兼容。
	toolCalls     []*toolCallEntry
	toolsExpanded bool
	// done 为假时回复还在流，用 markdown.Stream 画。
	done bool
	// pace 是这条回复每个字的放出时间线（对齐旧 Plume stream-pace.ts），换会话、重挂后接着原时间线演。
	pace *streamPace
	// stopped、failed 说明回复怎么结束的，画在回复下面。
	stopped        bool
	failed         string
	failedHint     string
	failedExpanded bool

	// retry 在请求重试等待期间非空，retries 保留本步完整重试留痕（对齐旧 Plume HiccupRow）。
	retry         *llm.RetryNotice
	retryExpanded bool
	retries       []*retryEntry

	createdAt time.Time
	// sentAt 非零时是刚发出的气泡，播一次入场动效；从会话库读出来的没有。
	sentAt time.Time
	// 这一轮的计时，驱动运行行和回复下面的耗时；写入会话库后重启依然保留。
	startedAt    time.Time
	firstWordAt  time.Time
	finishedAt   time.Time
	outputTokens int
	usage        *llm.Usage
	copiedUntil  time.Time

	// 运行行在流式期间的进展、滑动窗口采样和到达记录（按视图时钟 c.Now 记）。
	runStartedAt time.Time
	progressLen  int
	progressAt   time.Time
	rateSamples  []rateSample
	liveRate     float64
	arrivals     []textArrival
	traceChars   int
}

// draftQuote 是输入框上方挂着的一条对话引用（对齐旧 Plume DraftQuote）。
type draftQuote struct {
	id     string
	text   string
	from   string // "user" | "assistant"
	handle ui.Handle
}

// retryEntry 记录一次请求波动的完整生命周期（对齐旧 Plume HiccupRow）。
type retryEntry struct {
	outcome  string // "waiting" | "recovered" | "stopped" | "gave_up"
	attempt  int
	maxTries int
	reason   string
	detail   string
	hint     string // "check-key" | "check-model" | ""
	repeated int
	deadline time.Time
	expanded bool
}

// lightboxImage 是全屏看图器中的一张图片。
type lightboxImage struct {
	title string
	path  string
}

type imageLightboxState struct {
	images      []lightboxImage
	index       int
	scale       float32
	offsetX     float32
	offsetY     float32
	copiedUntil time.Time
}

// sessionDraft 保存某个会话输入框里未发出的草稿状态，切换会话不丢。
type sessionDraft struct {
	text        string
	attachments []pendingAttachment
	quotes      []draftQuote
}

// sessionView 是一个打开过的会话：消息、队列、在不在跑、滚到哪里。
type sessionView struct {
	// id 为空时是还没存进会话库的新对话。
	id string
	// viewKey 是稳定的界面节点 key，避免新对话 adoptDraft 拿到正式 id 时重建整棵转录树。
	viewKey  string
	messages []*chatMessage
	queue    []session.QueueItem
	loading  bool
	// cancel 不为 nil 时有一轮在跑，调用它停下这一轮。
	cancel context.CancelFunc
	// pendingSendNow 在用户点「现在就发」打断当前轮后立刻接着发出。
	pendingSendNow *session.QueueItem

	listState   ui.ListState
	scrollState ui.ScrollState
	// followFlow 跟踪流式长高速率并驱动速率自适应临界阻尼跟底弹簧（对齐 Electron useFollowBottom.ts）。
	followFlow transcriptFollowFlow
	// returning 为真时正在执行点「回到底部」后的 420ms 平滑滑行。
	returning   bool
	returnEndAt time.Time
	returnGoal  float32
	// holdUntil 之前转录不跟随底部：读者刚点开、收起了里面的一段，眼前这块留在原处（对齐旧 Plume useFollowBottom HOLD_MS）。
	holdUntil time.Time
	// slack 是贴底收起时垫在转录末尾的空白：内容变短、下面又没东西往上补时，整页不跟着往下掉。
	// 往上滚、新内容进来都让它缩，回到底部时撤掉（对齐旧 Plume useFollowBottom slackRef）。
	slack float32
	// unreadWhileAway 记录用户滚离底部后新到的回复片段/消息，用于回到底部按钮右上角提示点。
	unreadWhileAway int
	// groupExpanded 按工具组/思考块稳定 key 记住开合状态（对齐旧 Plume useTranscriptDisclosure）。
	groupExpanded map[string]bool
	// 左侧放大镜式问题导航状态（对齐旧 Plume QuestionNav）。
	qnavHovered   int
	qnavCenter    int
	qnavEngaged   bool
	qnavDismissed bool
	qnavLastCount int
	// 排队条拖拽换位状态。
	queueDragID     string
	queueDragFrom   int
	queueDragTo     int
	queueDragStartY float32
	queueDragDeltaY float32
	queueDragging   bool
	// 最近完成的工具名与完成时间（供运行行在 2s 内延续语境，对齐 TOOL_HOLD_MS）。
	lastToolName       string
	lastToolSummary    string
	lastToolFinishedAt time.Time
	// touchedFiles 记录本会话工具访问过的文件路径，供 Markdown 文件芯片快路径判定。
	touchedFiles map[string]bool
	// selQuote 跟踪消息流划词「引用到输入框」浮条的指针锚点与显隐状态。
	selQuote selectionQuoteState
	// transcriptCache 按轻量签名缓存 buildTranscriptItems 结果，避免每帧全量扫描历史消息与重算回合统计。
	transcriptCacheValid bool
	transcriptCacheSig   uint64
	transcriptCacheCount int
	transcriptCacheItems []transcriptItem
}

// uiKey 返回当前 sessionView 在转录列表与滚动条上的稳定 key：
// 同一新对话从草稿落盘拿到正式 id 时保持不变，切换不同 sessionView 时变化。
func (v *sessionView) uiKey() string {
	if v == nil {
		return ""
	}
	if v.viewKey == "" {
		if v.id != "" {
			v.viewKey = v.id
		} else {
			v.viewKey = fmt.Sprintf("draft-%p", v)
		}
	}
	return v.viewKey
}

type revertConfirmState struct {
	sessionID string
	seq       int
	preview   string
	restore   string
}

// modelFactory 按网关和模型 id 给出一轮用的模型，测试里换成假的。
type modelFactory func(gateway magpie.Gateway, modelID string) agent.Model

func anthropicModel(gateway magpie.Gateway, modelID string) agent.Model {
	// Magpie 的网关替 Chat Completions、Responses、Anthropic Messages 都做翻译，哪个模型都能走 Messages 协议。
	return llm.NewAnthropic(llm.AnthropicConfig{BaseURL: gateway.BaseURL, APIKey: gateway.APIKey, Model: modelID})
}

// app 是窗口显示的状态，只在主线程上读写；后台的活经 update 把结果送回主线程。
type app struct {
	dataDir  string
	store    *session.Store
	agent    *agent.Agent
	newModel modelFactory
	// update 把 fn 送到主线程跑并重画：窗口里是 Window.Update，测试里换成自己排的队。
	update             func(fn func())
	setVibrancy        func(bool)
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
	preferenceWrites   chan []byte
	projectWrites      chan []project.Project
	keepAwakeActive    bool

	// errorText 不为空时画在窗口顶上（常驻级错误）。
	errorText     string
	pendingToasts []ui.Toast
	prefs         preferences

	gateway      magpie.Gateway
	gatewayError string
	models       []composerModel
	modelIdx     int

	sessions   []session.Summary
	projects   []project.Project
	views      map[string]*sessionView
	draft      *sessionView
	drafts     map[string]sessionDraft
	currentID  string
	history    []string
	historyIdx int
	nextMsgID  int

	// 项目菜单、多源目录弹窗、项目切换器、Git 分支菜单/状态与 `.plume/config.json` 缓存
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

	// 多窗口（会话独立窗口、面板独立窗口）
	sessionWindows map[string]*sessionPopoutWindow
	panelWindows   []*panelPopoutWindow
	nextPanelWinID int

	settingsOpen          bool
	settingsSection       settingsSectionID
	settingsScroll        ui.ScrollState
	settingsGeneralActive bool
	openAtLoginState      bool
	openAtLoginLoaded     bool

	// 已归档页面搜索与批量选择状态
	archivedQuery        string
	archivedSelectMode   bool
	archivedSelected     map[string]bool
	archivedClearConfirm bool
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

	// 输入框、附件、引文与输入历史
	input              string
	inputHandle        ui.Handle
	composerHandle     ui.Handle
	attachments        []pendingAttachment
	nextAttachmentID   int
	mediaBitmaps       mediaBitmapCache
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

	// 命令面板、通知菜单、上下文用量与思考档位弹层、撤回/重试确认框、图片看图器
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

	// 审批队列与权限档位选择弹层
	approvals           []*pendingApproval
	collapsedApprovalID string
	permMenuOpen        bool
	permBtnHandle       ui.Handle
	fullAccessConfirm   bool
}

// newApp 给出停在新对话上的 app，并开始按顺序写偏好。store 为 nil 时只能看不能用，原因在 errorText。
func newApp(dataDir string, store *session.Store, prefs preferences, update func(fn func())) *app {
	prefs.SidebarWidth = normalizeSidebarWidth(prefs.SidebarWidth)
	prefs.PanelWidth = normalizePanelWidth(prefs.PanelWidth)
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
		update:             update,
		preferenceWrites:   make(chan []byte, 16),
		projectWrites:      make(chan []project.Project, 16),
		prefs:              prefs,
		views:              map[string]*sessionView{},
		drafts:             map[string]sessionDraft{},
		sessionPanels:      map[string]*sessionPanelState{},
		sessionWindows:     map[string]*sessionPopoutWindow{},
		history:            []string{""},
		sidebarOpen:        true,
		sessionList:        newSessionListState(),
		settingsSection:    secAppearance,
		modelMenuPick:      railPickAll,
		modelMenuLastPtr:   ui.Point{X: -1, Y: -1},
		inputHistoryCursor: -1,
		archivedSelected:   map[string]bool{},
		ac:                 composerAutocompleteState{pendingCursor: -1},
	}
	if store != nil {
		reg := agent.NewRegistry()
		tools.RegisterBuiltins(reg)
		a.agent = agent.NewWithRegistry(store, reg)
	}
	go a.writePreferencesInOrder()
	go a.writeProjectsInOrder()
	return a
}

func (a *app) pushToast(t ui.Toast) {
	a.pendingToasts = append(a.pendingToasts, t)
}

func (a *app) reduceMotion(c *ui.Context) bool {
	switch a.prefs.reduceMotionMode() {
	case "on":
		return true
	case "off":
		return false
	default:
		return c.Preferences().ReduceMotion
	}
}

func (a *app) chatMaxWidth() float32 {
	if a.prefs.WideChat {
		return contentWideMaxWidth
	}
	return contentMaxWidth
}

func (a *app) anyRunning() bool {
	if a.draft != nil && a.draft.cancel != nil {
		return true
	}
	for _, view := range a.views {
		if view != nil && view.cancel != nil {
			return true
		}
	}
	return false
}

func (a *app) syncKeepAwake() {
	want := a.prefs.keepAwakeEnabled() && a.anyRunning()
	if want == a.keepAwakeActive {
		return
	}
	a.keepAwakeActive = want
	if a.setKeepAwake != nil {
		a.setKeepAwake(want)
	}
}

func (a *app) hasAnyOverlayOpen() bool {
	return a.settingsOpen || a.hasSessionOverlay() || a.hasProjectDialog() || a.projectMenu != nil ||
		a.sessionList.projectSortMenuOpen || a.projectPickerOpen || a.branchMenuOpen || a.permMenuOpen || a.fullAccessConfirm || a.modelMenuOpen || a.cmdKOpen ||
		a.notifyMenuOpen || a.contextMenuOpen || a.thinkingMenuOpen || a.panelAddMenuOpen || a.revertConfirm != nil || a.retryConfirm ||
		a.lightbox != nil || a.quotePreviewID != "" || a.ac.open
}

func (a *app) closeTransientPopovers() {
	a.closeSessionMenu()
	a.projectMenu = nil
	a.sessionList.projectSortMenuOpen = false
	a.projectPickerOpen = false
	a.branchMenuOpen = false
	a.permMenuOpen = false
	a.modelMenuOpen = false
	a.notifyMenuOpen = false
	a.contextMenuOpen = false
	a.thinkingMenuOpen = false
	a.thinkingHelpOpen = false
	a.panelAddMenuOpen = false
	a.panelAddMenuIdx = -1
	a.quotePreviewID = ""
	a.ac.open = false
	if v := a.currentView(); v != nil {
		v.selQuote.dismiss()
	}
}

// setGateway 换上 Magpie 写进来的网关，挑出输入框用的模型：Magpie 在 Agent 页换了模型就跟着换，否则留着人选的。
func (a *app) setGateway(gateway magpie.Gateway) {
	a.gateway = gateway
	a.models = nil
	if gateway.Connected {
		for _, model := range gateway.Models {
			a.models = append(a.models, composerModel{
				id:            "magpie/" + model.ID,
				modelID:       model.ID,
				name:          model.Name,
				provider:      "Magpie",
				window:        formatWindow(model.Context),
				contextTokens: model.Context,
			})
		}
	}
	if gateway.DefaultModel != "" && gateway.DefaultModel != a.prefs.MagpieDefault {
		a.prefs.MagpieDefault = gateway.DefaultModel
		a.prefs.Model = "magpie/" + gateway.DefaultModel
		a.savePreferences()
	}
	a.modelIdx = a.modelIndexByID(a.prefs.Model)
	if a.modelIdx < 0 {
		a.modelIdx = a.modelIndexByID("magpie/" + gateway.DefaultModel)
	}
	if a.modelIdx < 0 {
		a.modelIdx = 0
	}
}

// chooseModel 是人在模型菜单里选了一个。
func (a *app) chooseModel(index int) {
	a.modelIdx = index
	a.prefs.Model = a.models[index].id
	a.savePreferences()
}

// setWindowVibrancy 切换窗口毛玻璃并落盘偏好；底层窗口经 setVibrancy 钩子同步系统材质。
func (a *app) setWindowVibrancy(on bool) {
	if a.prefs.Vibrancy != nil && *a.prefs.Vibrancy == on {
		return
	}
	v := on
	a.prefs.Vibrancy = &v
	a.savePreferences()
	if a.setVibrancy != nil {
		a.setVibrancy(on)
	}
}

// activeModel 是下一轮用的模型；没接上 Magpie 或网关里没有模型时 ok 为假。
func (a *app) activeModel() (model composerModel, ok bool) {
	if !a.gateway.Connected || len(a.models) == 0 {
		return composerModel{}, false
	}
	return a.currentComposerModel(a.modelIdx), true
}

// formatWindow 对齐旧 Plume 的 formatWindow：400K、1M。
func formatWindow(tokens int) string {
	switch {
	case tokens <= 0:
		return ""
	case tokens >= 1_000_000 && tokens%100_000 == 0:
		return fmt.Sprintf("%gM", float64(tokens)/1_000_000)
	case tokens >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(tokens)/1_000_000)
	}
	return fmt.Sprintf("%dK", tokens/1000)
}

func (a *app) currentView() *sessionView {
	if a.currentID == "" {
		return a.draft
	}
	return a.views[a.currentID]
}

func (a *app) currentTitle(m locales.Messages) string {
	for _, summary := range a.sessions {
		if summary.ID == a.currentID && summary.Title != "" {
			return summary.Title
		}
	}
	return m.TrayNewSessionFallback()
}

// buildChatTitleControl 画顶行对话标题（对齐旧 Plume Chat.tsx SessionTitle）：
// 左侧 15×15 文件夹图标 + 常规字重纯文本标题（不响应点击、保留顶行拖窗与长标题截断让位）+ 右侧 28×28 的「⋯」会话操作按钮。
func (a *app) buildChatTitleControl(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	title := a.currentTitle(m)
	ui.Icon(c, iconFolder).Size(15, 15).TextColor(p.inkFaint).Shrink(0)
	ui.Text(c, title).FontSize(a.prefs.fontSizeValue()).FontWeight(400).TextColor(p.ink).SingleLine().Shrink(1).MinWidth(0)
	if a.currentID == "" {
		return
	}
	menuOpen := a.sessionList.menu != nil && a.sessionList.menu.sessionID == a.currentID && a.sessionList.menu.belowAnchor
	sessionID := a.currentID
	iconButton(c, p, iconButtonSpec{
		key:         "chat-title-menu",
		icon:        iconMoreHorizontal,
		label:       m.SidebarSessionActions(),
		tooltip:     m.SidebarSessionActions(),
		noTooltip:   menuOpen,
		size:        28,
		iconSize:    15,
		radius:      p.rBtn,
		active:      menuOpen,
		expanded:    menuOpen,
		hasExpanded: true,
		handle:      &a.chatTitleMenuHandle,
		onClick: func() {
			if a.sessionList.menu != nil && a.sessionList.menu.sessionID == sessionID && a.sessionList.menu.belowAnchor {
				a.closeSessionMenu()
				return
			}
			a.openSessionMenuBelowAnchor(sessionID)
		},
	})
}

// hasActiveChatTitle 说明顶行是否应显示对话标题：欢迎页无标题（对齐旧 Plume TitleBar）。
func (a *app) hasActiveChatTitle() bool {
	if a.currentID != "" {
		return true
	}
	return a.draft != nil && len(a.draft.messages) > 0
}

func (a *app) isRunning(sessionID string) bool {
	view := a.views[sessionID]
	return view != nil && view.cancel != nil
}

func (a *app) saveCurrentDraft() {
	if a.drafts == nil {
		a.drafts = map[string]sessionDraft{}
	}
	if a.input == "" && len(a.attachments) == 0 && len(a.quotes) == 0 {
		delete(a.drafts, a.currentID)
		return
	}
	atts := make([]pendingAttachment, len(a.attachments))
	copy(atts, a.attachments)
	qs := make([]draftQuote, len(a.quotes))
	copy(qs, a.quotes)
	a.drafts[a.currentID] = sessionDraft{
		text:        a.input,
		attachments: atts,
		quotes:      qs,
	}
}

func (a *app) restoreDraft(sessionID string) {
	a.inputHistoryCursor = -1
	a.inputHistoryBackup = ""
	a.quotePreviewID = ""
	if d, ok := a.drafts[sessionID]; ok {
		a.input = d.text
		a.attachments = make([]pendingAttachment, len(d.attachments))
		copy(a.attachments, d.attachments)
		a.quotes = make([]draftQuote, len(d.quotes))
		copy(a.quotes, d.quotes)
		return
	}
	a.input = ""
	a.attachments = nil
	a.quotes = nil
}

// openSession 换到 sessionID 这个会话，"" 是新对话；后退、前进、各会话草稿与面板状态跟着走。
func (a *app) openSession(sessionID string) {
	a.closeTransientPopovers()
	if sessionID != "" {
		a.expandParentForSession(sessionID)
		a.markSessionViewed(sessionID)
	}
	if a.currentID == sessionID {
		if sessionID == "" {
			a.pendingFocus = true
		}
		return
	}
	a.saveCurrentDraft()
	a.saveCurrentSessionPanelState()
	a.currentID = sessionID
	a.restoreDraft(sessionID)
	a.restoreSessionPanelState(sessionID)
	if a.historyIdx < len(a.history)-1 {
		a.history = a.history[:a.historyIdx+1]
	}
	a.history = append(a.history, sessionID)
	a.historyIdx = len(a.history) - 1
	a.showSession(sessionID)
	a.onWorkspaceChanged()
}

func (a *app) stepHistory(delta int) {
	next, ok := a.historyStepTarget(delta)
	if !ok {
		return
	}
	a.closeTransientPopovers()
	a.saveCurrentDraft()
	a.saveCurrentSessionPanelState()
	a.historyIdx = next
	a.currentID = a.history[next]
	a.restoreDraft(a.currentID)
	a.restoreSessionPanelState(a.currentID)
	if a.currentID != "" {
		a.expandParentForSession(a.currentID)
		a.markSessionViewed(a.currentID)
	}
	a.showSession(a.currentID)
	a.onWorkspaceChanged()
}

// showSession 准备好要显示的会话：新对话重播欢迎页，没打开过的会话去会话库里读记录与排队消息。
func (a *app) showSession(sessionID string) {
	if sessionID == "" {
		a.welcomeShown++
		a.welcomeScroll = ui.ScrollState{}
		a.pendingFocus = true
		return
	}
	if a.views[sessionID] != nil {
		return
	}
	view := &sessionView{
		id:            sessionID,
		loading:       true,
		groupExpanded: map[string]bool{},
		qnavHovered:   -1,
	}
	a.views[sessionID] = view
	store, update := a.store, a.update
	go func() {
		records, err := store.Records(context.Background(), sessionID)
		var queue []session.QueueItem
		if err == nil {
			queue, _ = store.ListQueue(context.Background(), sessionID)
		}
		update(func() {
			view.loading = false
			if err != nil {
				// 下次点开时再读一次。
				delete(a.views, sessionID)
				a.errorText = err.Error()
				return
			}
			for i := 0; i < len(records); i++ {
				rec := records[i]
				// 纯 tool_result 的用户记录已经配对到前一条助手消息的 toolCalls 中，不在对话流里画成用户气泡。
				if rec.Message.IsToolResultOnly() {
					continue
				}
				m := a.storedMessage(rec)
				if len(m.toolCalls) > 0 && i+1 < len(records) && records[i+1].Message.IsToolResultOnly() {
					resByID := map[string]llm.Content{}
					for _, rb := range records[i+1].Message.ToolResults() {
						resByID[rb.ToolUseID] = rb
					}
					for _, tc := range m.toolCalls {
						if rb, ok := resByID[tc.id]; ok {
							tc.summary = rb.Summary
							tc.result = rb.Result
							tc.isError = rb.IsError
							tc.status = rb.Status
							tc.durationMs = rb.DurationMs
							tc.diffPath = rb.DiffPath
							tc.diffOld = rb.DiffOld
							tc.diffNew = rb.DiffNew
							if rb.DiffPath != "" && (rb.DiffOld != "" || rb.DiffNew != "") {
								tc.diffAdded, tc.diffRemoved = computeDiffCounts(rb.DiffOld, rb.DiffNew)
							}
						}
						a.recordTouchedFile(view, a.currentSessionCWD(), tc.name, tc.input, tc.diffPath)
					}
					i++
				}
				view.messages = append(view.messages, m)
			}
			view.queue = queue
		})
	}()
}

func (v *sessionView) isGroupOpen(key string) bool {
	if v == nil || v.groupExpanded == nil {
		return false
	}
	return v.groupExpanded[key]
}

func (v *sessionView) setGroupOpen(key string, open bool) {
	if v == nil {
		return
	}
	if v.groupExpanded == nil {
		v.groupExpanded = map[string]bool{}
	}
	v.groupExpanded[key] = open
}

func (v *sessionView) recordUnreadIfAway() {
	if v == nil {
		return
	}
	if !v.listState.AtEnd() && v.scrollState.MaxY-v.scrollState.Y > 8 {
		v.unreadWhileAway++
	}
}

func (a *app) newMessage(mine bool, text string, at time.Time) *chatMessage {
	a.nextMsgID++
	return &chatMessage{id: a.nextMsgID, seq: -1, mine: mine, text: text, createdAt: at, thinkingPinned: true}
}

func (a *app) storedMessage(rec session.Record) *chatMessage {
	msg := rec.Message
	m := a.newMessage(msg.Role == llm.RoleUser, msg.Text(), time.UnixMilli(msg.Timestamp))
	m.seq = rec.Seq
	m.thinking = msg.ThinkingText()
	m.images = msg.Images()
	for _, tu := range msg.ToolUses() {
		m.toolCalls = append(m.toolCalls, &toolCallEntry{
			id:    tu.ID,
			name:  tu.Name,
			input: tu.Input,
			done:  true,
		})
	}
	m.done = true
	m.stopped = msg.StopReason == llm.StopAborted
	m.failed = msg.ErrorMessage
	if m.failed != "" {
		m.failedHint = classifyFailureHint(m.failed)
	}
	if msg.StartedAt > 0 {
		m.startedAt = time.UnixMilli(msg.StartedAt)
	}
	if msg.FirstWordAt > 0 {
		m.firstWordAt = time.UnixMilli(msg.FirstWordAt)
	}
	if msg.FinishedAt > 0 {
		m.finishedAt = time.UnixMilli(msg.FinishedAt)
	}
	if msg.Usage != nil {
		u := *msg.Usage
		m.usage = &u
		m.outputTokens = msg.Usage.Output
	}
	return m
}

// reloadSessions 重读侧栏的会话列表：新建会话、一轮结束后标题和顺序会变。
func (a *app) reloadSessions() {
	if a.store == nil {
		return
	}
	store, update := a.store, a.update
	go func() {
		list, err := store.List(context.Background())
		update(func() {
			if err != nil {
				a.errorText = err.Error()
				return
			}
			a.sessions = list
			if a.refreshTray != nil {
				a.refreshTray()
			}
			a.notifyPopoutWindows()
		})
	}()
}

// send 发一句纯文本，兼容现有测试与快捷调用。
func (a *app) send(text string) {
	a.sendMessage(text, nil, "")
}

// sendFromComposer 提交输入框里的文字、引文与附件；若会话正在跑则排进队列。
func (a *app) sendFromComposer(text string) {
	atts := make([]pendingAttachment, len(a.attachments))
	copy(atts, a.attachments)
	qs := make([]draftQuote, len(a.quotes))
	copy(qs, a.quotes)
	a.input = ""
	a.attachments = nil
	a.quotes = nil
	a.quotePreviewID = ""
	a.ac.open = false
	a.ac.items = nil
	a.inputHistoryCursor = -1
	a.inputHistoryBackup = ""
	delete(a.drafts, a.currentID)
	if trimmed := strings.TrimSpace(text); trimmed == "/clear" {
		a.openSession("")
		return
	}
	if text != "" {
		snap, needsIO := a.captureComposerExpandSnapshot(text)
		if needsIO && a.update != nil {
			update := a.update
			rawText := text
			go func() {
				expanded, scanned, cmds, skills := expandComposerTextWithSnapshot(rawText, snap)
				update(func() {
					if scanned {
						a.applyScannedLocalExtensions(snap.extKey, cmds, skills)
					}
					a.sendMessageWithQuotes(expanded, atts, qs)
				})
			}()
			return
		}
		expanded, scanned, cmds, skills := expandComposerTextWithSnapshot(text, snap)
		if scanned {
			a.applyScannedLocalExtensions(snap.extKey, cmds, skills)
		}
		text = expanded
	}
	a.sendMessageWithQuotes(text, atts, qs)
}

func (a *app) sendMessage(rawText string, atts []pendingAttachment, quote string) {
	var qs []draftQuote
	if q := strings.TrimSpace(quote); q != "" {
		qs = []draftQuote{{text: q}}
	}
	a.sendMessageWithQuotes(rawText, atts, qs)
}

func (a *app) sendMessageWithQuotes(rawText string, atts []pendingAttachment, quotes []draftQuote) {
	outText, images := composeOutgoingPayloadWithQuotes(rawText, quotes, atts)
	if outText == "" && len(images) == 0 {
		return
	}
	model, ok := a.activeModel()
	if !ok || a.agent == nil {
		return
	}
	view := a.currentView()
	if view == nil {
		view = &sessionView{
			groupExpanded: map[string]bool{},
			qnavHovered:   -1,
		}
		a.draft = view
		a.composerArriveAt = time.Now()
	}
	if view.loading {
		return
	}

	// 会话正在跑时：按队列排到本轮之后（有已存会话时持久化到 SQLite）。
	if view.cancel != nil {
		a.enqueueToView(view, outText, images)
		return
	}

	a.startTurn(view, outText, images, false, model)
}

func (a *app) enqueueToView(view *sessionView, text string, images []llm.Content) {
	item := session.QueueItem{
		ID:          fmt.Sprintf("q-%d", time.Now().UnixNano()),
		Text:        text,
		Attachments: images,
		CreatedAt:   time.Now().UnixMilli(),
	}
	view.queue = append(view.queue, item)
	if view.id == "" || a.store == nil {
		return
	}
	store, update, sid := a.store, a.update, view.id
	go func() {
		saved, err := store.Enqueue(context.Background(), sid, item)
		update(func() {
			if err != nil {
				a.pushToast(ui.Toast{Title: locales.AppQueueWriteFailedToast(err.Error()), Type: "error"})
				return
			}
			for i := range view.queue {
				if view.queue[i].ID == item.ID {
					view.queue[i] = saved
					break
				}
			}
		})
	}()
}

func (a *app) removeQueueItem(view *sessionView, itemID string) {
	for i := range view.queue {
		if view.queue[i].ID == itemID {
			view.queue = append(view.queue[:i], view.queue[i+1:]...)
			break
		}
	}
	if view.id != "" && a.store != nil {
		store, sid := a.store, view.id
		go func() { _ = store.RemoveQueueItem(context.Background(), sid, itemID) }()
	}
}

func (a *app) editQueueItem(c *ui.Context, view *sessionView, itemID string) {
	var picked *session.QueueItem
	for i := range view.queue {
		if view.queue[i].ID == itemID {
			cp := view.queue[i]
			picked = &cp
			view.queue = append(view.queue[:i], view.queue[i+1:]...)
			break
		}
	}
	if picked == nil {
		return
	}
	if view.id != "" && a.store != nil {
		store, sid := a.store, view.id
		go func() { _ = store.RemoveQueueItem(context.Background(), sid, itemID) }()
	}
	a.pendingDraft = picked.Text
	a.pendingFocusEnd = true
	for _, img := range picked.Attachments {
		if img.Type == "image" {
			a.nextAttachmentID++
			a.attachments = append(a.attachments, pendingAttachment{
				id:        fmt.Sprintf("att-%d", a.nextAttachmentID),
				name:      img.Name,
				isImage:   true,
				mediaType: img.MediaType,
				mediaPath: img.Path,
			})
		}
	}
	a.inputHandle.Focus(c)
}

func (a *app) moveQueueItem(view *sessionView, itemID string, delta int) {
	idx := -1
	for i := range view.queue {
		if view.queue[i].ID == itemID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	target := idx + delta
	if target < 0 || target >= len(view.queue) {
		return
	}
	view.queue[idx], view.queue[target] = view.queue[target], view.queue[idx]
	if view.id != "" && a.store != nil {
		store, sid := a.store, view.id
		go func() { _ = store.MoveQueueItem(context.Background(), sid, itemID, delta) }()
	}
}

func (a *app) sendQueueItemNow(view *sessionView, itemID string) {
	var picked *session.QueueItem
	for i := range view.queue {
		if view.queue[i].ID == itemID {
			cp := view.queue[i]
			picked = &cp
			view.queue = append(view.queue[:i], view.queue[i+1:]...)
			break
		}
	}
	if picked == nil {
		return
	}
	if view.id != "" && a.store != nil {
		store, sid := a.store, view.id
		go func() { _ = store.RemoveQueueItem(context.Background(), sid, itemID) }()
	}
	if view.cancel != nil {
		view.pendingSendNow = picked
		view.cancel()
		return
	}
	if model, ok := a.activeModel(); ok {
		a.startTurn(view, picked.Text, picked.Attachments, false, model)
	}
}

func (a *app) truncateAndRunTurn(view *sessionView, fromSeq int, text string, images []llm.Content, model composerModel) {
	// 立即更新界面显示，后台截断后发新一轮。
	kept := view.messages[:0]
	for _, m := range view.messages {
		if m.seq >= 0 && m.seq < fromSeq {
			kept = append(kept, m)
		}
	}
	view.messages = kept
	store, update, sid := a.store, a.update, view.id
	go func() {
		updated, err := store.TruncateFrom(context.Background(), sid, fromSeq)
		update(func() {
			if err != nil {
				a.pushToast(ui.Toast{Title: locales.AppHistoryUpdateFailedToast(err.Error()), Type: "error"})
				return
			}
			a.replaceSessionSummary(updated)
			a.startTurn(view, text, images, false, model)
		})
	}()
}

func (a *app) startTurn(view *sessionView, text string, images []llm.Content, isContinue bool, model composerModel) {
	now := time.Now()
	wasFirstTurn := len(view.messages) == 0 && !isContinue
	fromWelcome := view.id == "" && wasFirstTurn
	var user *chatMessage
	if !isContinue {
		user = a.newMessage(true, text, now)
		user.images = images
		user.done = true
		// 欢迎页发出的新对话首句随整页一起挂上，那时只演输入框入场，不演气泡动画（对齐旧 Plume UserBubble.tsx）。
		if !fromWelcome {
			user.sentAt = now
		}
		view.messages = append(view.messages, user)
		// 发出一句新话立刻贴回底部（对齐旧 Plume Transcript.tsx：回答在末尾，不等留在高处）。
		view.returning = false
		view.unreadWhileAway = 0
		view.slack = 0
		view.holdUntil = time.Time{}
		view.listState.ScrollToEnd()
	}
	reply := a.newMessage(false, "", now)
	reply.startedAt = now
	// 思考块默认收起（对齐旧 Plume ThinkingBlock）。
	reply.thinkingOpen = false
	view.messages = append(view.messages, reply)

	ctx, cancel := context.WithCancel(context.Background())
	view.cancel = cancel
	a.syncKeepAwake()

	sessionID := view.id
	if sessionID != "" {
		a.setSessionActivity(sessionID, activityNone)
	}

	store, turnAgent, update := a.store, a.agent, a.update
	turnModel := a.newModel(a.gateway, model.modelID)
	retryPolicy := a.prefs.retryPolicy()
	streamOpts := llm.StreamOptions{
		Thinking: a.prefs.thinkingEffort(),
		Retry:    &retryPolicy,
		MediaDir: a.mediaDir(),
	}
	wantAutoTitle := wasFirstTurn && a.prefs.autoTitleEnabled() && len([]rune(strings.TrimSpace(text))) > 12
	gatewaySnap := a.gateway
	modelIDSnap := model.modelID
	newProjectID, newCWD := "", ""
	if sessionID == "" {
		if curProj := a.currentProject(); curProj != nil {
			newProjectID = curProj.ID
			newCWD = curProj.Path
		}
	}
	scopeSnap := a.currentScope()
	globalPermSnap := a.prefs.permissionMode()
	// curReply 只在 update 回调（主线程）里读写，多步工具调用时随 OnStepStart 切到新一步。
	curReply := reply
	closeThinkingTimer := func(msg *chatMessage) {
		if msg != nil && !msg.thinkingStartedAt.IsZero() && msg.thinkingDurationMs == 0 {
			msg.thinkingDurationMs = max(int64(1), time.Since(msg.thinkingStartedAt).Milliseconds())
		}
	}

	go func() {
		if sessionID == "" {
			summary, err := store.CreateInProject(context.Background(), newProjectID, newCWD)
			if err != nil {
				update(func() { a.finishReply(view, curReply, agent.TurnResult{}, err) })
				return
			}
			sessionID = summary.ID
			update(func() { a.adoptDraft(view, summary) })
		}

		// 若本会话是新开的首轮且消息足够长，后台并行生成智能标题，不阻塞主回复。
		if wantAutoTitle {
			titleModel := a.newModel(gatewaySnap, modelIDSnap)
			go func(sid, firstText string) {
				updated, ok, err := turnAgent.GenerateTitle(context.Background(), titleModel, sid, firstText)
				if err == nil && ok {
					update(func() { a.replaceSessionSummary(updated) })
				}
			}(sessionID, text)
		}

		// 发送前实时按当前目录的 `.plume/config.json` 计算收紧后的生效权限。
		effPerm := globalPermSnap
		if scopeSnap.CWD != "" {
			cfg := project.LoadProjectConfig(scopeSnap.CWD, string(globalPermSnap))
			eff, _ := project.EffectivePermission(string(globalPermSnap), cfg.PermissionMode)
			effPerm = agent.NormalizePermissionMode(agent.PermissionMode(eff))
		}

		approver := func(actx context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
			if req.SessionID == "" {
				req.SessionID = sessionID
			}
			respCh := make(chan agent.ApprovalDecision, 1)
			update(func() { a.enqueueApproval(req, respCh) })
			select {
			case dec := <-respCh:
				return dec, nil
			case <-actx.Done():
				update(func() { a.cancelApproval(req.ID) })
				return agent.DecisionDeny, actx.Err()
			}
		}

		res, err := turnAgent.SendTurn(ctx, turnModel, agent.TurnRequest{
			SessionID:   sessionID,
			Text:        text,
			Attachments: images,
			Continue:    isContinue,
			Options:     streamOpts,
			Scope:       scopeSnap,
			Permission:  effPerm,
			Approver:    approver,
		}, agent.TurnCallbacks{
			OnStepStart: func(_ int, replySeq int) {
				update(func() {
					closeThinkingTimer(curReply)
					curReply.done = true
					curReply.retry = nil
					markWaitingRetries(curReply, "recovered")
					curReply.finishedAt = time.Now()
					next := a.newMessage(false, "", time.Now())
					next.seq = replySeq
					next.startedAt = time.Now()
					next.thinkingOpen = false
					next.thinkingPinned = true
					view.messages = append(view.messages, next)
					curReply = next
				})
			},
			OnText: func(delta string) {
				update(func() {
					curReply.retry = nil
					markWaitingRetries(curReply, "recovered")
					closeThinkingTimer(curReply)
					if curReply.firstWordAt.IsZero() {
						curReply.firstWordAt = time.Now()
					}
					curReply.text += delta
					view.recordUnreadIfAway()
					if len(a.sessionWindows) > 0 {
						a.notifyPopoutWindows()
					}
				})
			},
			OnThinking: func(delta string) {
				update(func() {
					curReply.retry = nil
					markWaitingRetries(curReply, "recovered")
					if curReply.thinkingStartedAt.IsZero() {
						curReply.thinkingStartedAt = time.Now()
					}
					curReply.thinking += delta
				})
			},
			OnToolUseStart: func(id, name string) {
				update(func() {
					curReply.retry = nil
					markWaitingRetries(curReply, "recovered")
					closeThinkingTimer(curReply)
					for _, tc := range curReply.toolCalls {
						if tc.id == id {
							return
						}
					}
					curReply.toolCalls = append(curReply.toolCalls, &toolCallEntry{
						id:      id,
						name:    name,
						pending: true,
						done:    false,
					})
				})
			},
			OnToolUseDelta: func(id, partialJSON string) {
				update(func() {
					for _, tc := range curReply.toolCalls {
						if tc.id == id {
							tc.partialInput += partialJSON
							return
						}
					}
				})
			},
			OnToolUse: func(call llm.Content) {
				cCopy := call
				update(func() {
					for _, tc := range curReply.toolCalls {
						if tc.id == cCopy.ID {
							tc.input = cCopy.Input
							tc.partialInput = string(cCopy.Input)
							return
						}
					}
					curReply.toolCalls = append(curReply.toolCalls, &toolCallEntry{
						id:           cCopy.ID,
						name:         cCopy.Name,
						input:        cCopy.Input,
						partialInput: string(cCopy.Input),
						pending:      true,
						done:         false,
					})
				})
			},
			OnToolStart: func(call llm.Content) {
				cCopy := call
				update(func() {
					curReply.retry = nil
					markWaitingRetries(curReply, "recovered")
					closeThinkingTimer(curReply)
					started := time.Now()
					for _, tc := range curReply.toolCalls {
						if tc.id == cCopy.ID {
							tc.input = cCopy.Input
							tc.pending = false
							tc.done = false
							if tc.startedAt.IsZero() {
								tc.startedAt = started
							}
							return
						}
					}
					curReply.toolCalls = append(curReply.toolCalls, &toolCallEntry{
						id:        cCopy.ID,
						name:      cCopy.Name,
						input:     cCopy.Input,
						pending:   false,
						done:      false,
						startedAt: started,
					})
					view.recordUnreadIfAway()
				})
			},
			OnToolOutputDelta: func(id, chunk string) {
				update(func() {
					for _, tc := range curReply.toolCalls {
						if tc.id == id {
							if len(tc.liveOutput) < 24*1024 {
								tc.liveOutput += chunk
							}
							return
						}
					}
				})
			},
			OnToolDone: func(call llm.Content, tr llm.Content) {
				cCopy, rCopy := call, tr
				update(func() {
					var target *toolCallEntry
					for _, tc := range curReply.toolCalls {
						if tc.id == cCopy.ID {
							target = tc
							break
						}
					}
					if target == nil {
						target = &toolCallEntry{id: cCopy.ID, name: cCopy.Name, input: cCopy.Input}
						curReply.toolCalls = append(curReply.toolCalls, target)
					}
					target.pending = false
					target.summary = rCopy.Summary
					target.result = rCopy.Result
					target.isError = rCopy.IsError
					target.status = rCopy.Status
					target.durationMs = rCopy.DurationMs
					target.diffPath = rCopy.DiffPath
					target.diffOld = rCopy.DiffOld
					target.diffNew = rCopy.DiffNew
					if rCopy.DiffPath != "" && (rCopy.DiffOld != "" || rCopy.DiffNew != "") {
						target.diffAdded, target.diffRemoved = computeDiffCounts(rCopy.DiffOld, rCopy.DiffNew)
					}
					target.done = true
					target.finishedAt = time.Now()
					view.lastToolName = cCopy.Name
					view.lastToolSummary = summarizeToolInput(cCopy.Name, cCopy.Input)
					view.lastToolFinishedAt = target.finishedAt
					a.recordTouchedFile(view, scopeSnap.CWD, cCopy.Name, cCopy.Input, rCopy.DiffPath)

					if !rCopy.IsError && (cCopy.Name == "write" || cCopy.Name == "edit" || cCopy.Name == "bash") {
						a.invalidateFileExistCache()
						if scopeSnap.CWD != "" {
							a.refreshGitStatusFor(scopeSnap.CWD, true)
						}
						a.syncOpenPanelsWorkspace(true)
					}
				})
			},
			OnRetry: func(notice llm.RetryNotice) {
				n := notice
				update(func() {
					curReply.retry = &n
					recordRetryWaiting(curReply, n, time.Now())
				})
			},
		})
		update(func() {
			closeThinkingTimer(curReply)
			if user != nil && res.UserSeq >= 0 {
				user.seq = res.UserSeq
			}
			a.finishReply(view, curReply, res, err)
			a.reloadSessions()
		})
	}()
}

// continueCurrent 接着当前会话中断或失败的回复继续生成，不新增用户气泡。
func (a *app) continueCurrent() {
	view := a.currentView()
	model, ok := a.activeModel()
	if !ok || a.agent == nil || view == nil || view.id == "" || view.cancel != nil || view.loading {
		return
	}
	a.startTurn(view, "", nil, true, model)
}

// retryLastTurn 从最近一条用户消息重新发出。
func (a *app) retryLastTurn() {
	view := a.currentView()
	model, ok := a.activeModel()
	if !ok || a.agent == nil || view == nil || view.id == "" || view.cancel != nil || view.loading {
		return
	}
	var lastUser *chatMessage
	for i := len(view.messages) - 1; i >= 0; i-- {
		if view.messages[i].mine && view.messages[i].seq >= 0 {
			lastUser = view.messages[i]
			break
		}
	}
	if lastUser == nil {
		return
	}
	a.truncateAndRunTurn(view, lastUser.seq, lastUser.text, lastUser.images, model)
}

// beginInlineEdit 让最后一条用户消息在气泡原地切换成内嵌编辑框（对齐旧 Plume UserBubble + MessageEditor）。
func (a *app) beginInlineEdit(c *ui.Context, msg *chatMessage) {
	view := a.currentView()
	if view == nil || view.cancel != nil || msg == nil || !msg.mine || msg.seq < 0 {
		return
	}
	for _, m := range view.messages {
		m.inlineEditing = false
	}
	msg.inlineEditing = true
	msg.inlineEditDraft = msg.text
	msg.inlineEditFocus = true
	if c != nil {
		msg.inlineEditHandle.Focus(c)
	}
}

func (a *app) cancelInlineEdit(msg *chatMessage) {
	if msg == nil {
		return
	}
	msg.inlineEditing = false
	msg.inlineEditDraft = ""
}

func (a *app) submitInlineEdit(msg *chatMessage) {
	view := a.currentView()
	model, ok := a.activeModel()
	if !ok || a.agent == nil || view == nil || view.id == "" || view.cancel != nil || msg == nil || !msg.mine || msg.seq < 0 {
		return
	}
	edited := strings.TrimSpace(msg.inlineEditDraft)
	msg.inlineEditing = false
	msg.inlineEditDraft = ""
	if edited == "" && len(msg.images) == 0 {
		return
	}
	a.truncateAndRunTurn(view, msg.seq, edited, msg.images, model)
}

// requestRevertMessage 撤回指定用户消息：最后一条直接撤回并放回输入框，更早的弹确认框（对齐旧 Plume RevertAction）。
func (a *app) requestRevertMessage(c *ui.Context, msg *chatMessage, isLastUser bool) {
	view := a.currentView()
	if view == nil || view.id == "" || view.cancel != nil || msg == nil || !msg.mine || msg.seq < 0 {
		return
	}
	if isLastUser {
		a.revertConfirm = &revertConfirmState{
			sessionID: view.id,
			seq:       msg.seq,
			restore:   msg.text,
		}
		a.confirmRevertMessage(c)
		return
	}
	a.openRevertConfirm(msg)
}

func (a *app) openRevertConfirm(msg *chatMessage) {
	view := a.currentView()
	if view == nil || view.id == "" || view.cancel != nil || msg == nil || !msg.mine || msg.seq < 0 {
		return
	}
	preview := strings.TrimSpace(msg.text)
	if r := []rune(preview); len(r) > 60 {
		preview = string(r[:60]) + "…"
	}
	a.revertConfirm = &revertConfirmState{
		sessionID: view.id,
		seq:       msg.seq,
		preview:   preview,
		restore:   msg.text,
	}
}

func (a *app) confirmRevertMessage(c *ui.Context) {
	st := a.revertConfirm
	if st == nil {
		return
	}
	a.revertConfirm = nil
	view := a.views[st.sessionID]
	if view == nil || view.cancel != nil || a.store == nil {
		return
	}
	kept := view.messages[:0]
	var restoredImgs []llm.Content
	for _, m := range view.messages {
		if m.seq == st.seq {
			restoredImgs = m.images
		}
		if m.seq >= 0 && m.seq < st.seq {
			kept = append(kept, m)
		}
	}
	view.messages = kept
	a.pendingDraft = st.restore
	a.pendingFocusEnd = true
	a.attachments = nil
	for _, img := range restoredImgs {
		a.nextAttachmentID++
		a.attachments = append(a.attachments, pendingAttachment{
			id:        fmt.Sprintf("att-%d", a.nextAttachmentID),
			name:      img.Name,
			isImage:   true,
			mediaType: img.MediaType,
			mediaPath: img.Path,
		})
	}
	if c != nil {
		a.inputHandle.Focus(c)
	}

	store, update, sid, seq := a.store, a.update, st.sessionID, st.seq
	go func() {
		updated, err := store.TruncateFrom(context.Background(), sid, seq)
		update(func() {
			if err != nil {
				a.pushToast(ui.Toast{Title: locales.AppRevertFailedToast(err.Error()), Type: "error"})
				return
			}
			a.replaceSessionSummary(updated)
		})
	}()
}

// forkAtMessage 从指定消息分叉出一个新会话并切换过去（对齐旧 Plume ForkAction）：
// - 在助手回复上分叉：新会话保留到该回复，输入框空；
// - 在用户问题上分叉：新会话停在它之前，把该问题文字和图片放回新会话输入框；
// 原会话不动，运行中也照样可用。
func (a *app) forkAtMessage(msg *chatMessage) {
	view := a.currentView()
	if view == nil || view.id == "" || msg == nil || msg.seq < 0 || a.store == nil {
		return
	}
	throughSeq := msg.seq
	var restoreText string
	var restoreImages []llm.Content
	if msg.mine {
		throughSeq = msg.seq - 1
		restoreText = msg.text
		restoreImages = append([]llm.Content(nil), msg.images...)
	}
	store, update, sid := a.store, a.update, view.id
	go func() {
		forked, err := store.Fork(context.Background(), sid, throughSeq)
		update(func() {
			if err != nil {
				a.pushToast(ui.Toast{Title: locales.AppForkFailedToast(err.Error()), Type: "error"})
				return
			}
			a.sessions = append([]session.Summary{forked}, a.sessions...)
			a.openSession(forked.ID)
			if restoreText != "" || len(restoreImages) > 0 {
				a.pendingDraft = restoreText
				a.pendingFocusEnd = true
				a.pendingFocus = true
				a.attachments = nil
				for _, img := range restoreImages {
					a.nextAttachmentID++
					a.attachments = append(a.attachments, pendingAttachment{
						id:        fmt.Sprintf("att-%d", a.nextAttachmentID),
						name:      img.Name,
						isImage:   true,
						mediaType: img.MediaType,
						mediaPath: img.Path,
					})
				}
			}
		})
	}()
}

// addQuote 追加一条对话引用签（支持多引用，来自划词引用或整条消息引用）。
func (a *app) addQuote(c *ui.Context, rawText, from string) {
	text := strings.TrimSpace(rawText)
	if text == "" {
		return
	}
	if r := []rune(text); len(r) > 600 {
		text = string(r[:600]) + "…"
	}
	if from != "user" {
		from = "assistant"
	}
	a.nextQuoteID++
	a.quotes = append(a.quotes, draftQuote{
		id:   fmt.Sprintf("q-%d", a.nextQuoteID),
		text: text,
		from: from,
	})
	if c != nil {
		a.inputHandle.Focus(c)
	}
}

func (a *app) removeQuote(id string) {
	if a.quotePreviewID == id {
		a.quotePreviewID = ""
	}
	next := a.quotes[:0]
	for _, q := range a.quotes {
		if q.id != id {
			next = append(next, q)
		}
	}
	a.quotes = next
}

// quoteMessage 把一条消息摘要引用到输入框上方。
func (a *app) quoteMessage(c *ui.Context, msg *chatMessage) {
	if msg == nil {
		return
	}
	from := "assistant"
	if msg.mine {
		from = "user"
	}
	a.addQuote(c, msg.text, from)
}

func (a *app) openImageLightbox(images []lightboxImage, index int) {
	if len(images) == 0 {
		return
	}
	if index < 0 || index >= len(images) {
		index = 0
	}
	a.closeTransientPopovers()
	cp := make([]lightboxImage, len(images))
	copy(cp, images)
	a.lightbox = &imageLightboxState{images: cp, index: index, scale: 1}
}

func (a *app) closeImageLightbox() {
	a.lightbox = nil
}

// adoptDraft 是新对话在会话库里建好了：记到它的 id 下，人还停在新对话上的话就换成它。
func (a *app) adoptDraft(view *sessionView, summary session.Summary) {
	view.id = summary.ID
	a.views[summary.ID] = view
	a.sessions = append([]session.Summary{summary}, a.sessions...)
	// 若在建库完成前已经入队过消息，补写进数据库队列。
	if len(view.queue) > 0 && a.store != nil {
		pending := make([]session.QueueItem, len(view.queue))
		copy(pending, view.queue)
		store, sid := a.store, summary.ID
		go func() {
			for _, item := range pending {
				_, _ = store.Enqueue(context.Background(), sid, item)
			}
		}()
	}
	if a.draft != view {
		return
	}
	a.draft = nil
	if a.currentID == "" {
		a.migrateDraftPanelState(summary.ID)
		a.currentID = summary.ID
		// 后退不回到一个已经发出去的空白新对话。
		a.history[a.historyIdx] = summary.ID
	}
	if a.refreshTray != nil {
		a.refreshTray()
	}
}

func (a *app) finishReply(view *sessionView, reply *chatMessage, res agent.TurnResult, err error) {
	stored := res.Reply
	if res.ReplySeq >= 0 {
		reply.seq = res.ReplySeq
	}
	reply.done = true
	reply.retry = nil
	if stored.FinishedAt > 0 {
		reply.finishedAt = time.UnixMilli(stored.FinishedAt)
	} else {
		reply.finishedAt = time.Now()
	}
	reply.stopped = stored.StopReason == llm.StopAborted
	if err != nil {
		reply.failed = err.Error()
		reply.failedHint = classifyFailureHint(reply.failed)
		markWaitingRetries(reply, "gave_up")
	} else if reply.stopped {
		markWaitingRetries(reply, "stopped")
	} else {
		markWaitingRetries(reply, "recovered")
	}
	if stored.Usage != nil {
		u := *stored.Usage
		reply.usage = &u
		reply.outputTokens = stored.Usage.Output
	}
	if reply.thinking != "" {
		reply.thinkingOpen = false
	}
	if view.cancel != nil {
		view.cancel()
		view.cancel = nil
	}
	a.syncKeepAwake()

	// 若用户点了「现在就发」打断当前轮，立即发出该条排队消息。
	if view.pendingSendNow != nil {
		next := view.pendingSendNow
		view.pendingSendNow = nil
		if model, ok := a.activeModel(); ok {
			a.startTurn(view, next.Text, next.Attachments, false, model)
			return
		}
	}

	// 本轮正常完成且队列有待发消息：自动继续发出下一条。
	if !reply.stopped && err == nil && len(view.queue) > 0 {
		next := view.queue[0]
		view.queue = view.queue[1:]
		if view.id != "" && a.store != nil {
			store, sid, qid := a.store, view.id, next.ID
			go func() { _ = store.RemoveQueueItem(context.Background(), sid, qid) }()
		}
		if model, ok := a.activeModel(); ok {
			a.startTurn(view, next.Text, next.Attachments, false, model)
			return
		}
	}

	// 人没看着的会话跑完或出错时在侧栏标上未查看结果，弹 Toast 并在窗口失焦时发系统通知。
	if view.id != "" && !reply.stopped {
		sessionID := view.id
		title := a.sessionTitleByID(sessionID)
		failed := err != nil || stored.StopReason == llm.StopError
		if !a.isSessionVisible(sessionID) {
			if failed {
				a.setSessionActivity(sessionID, activityFailed)
				a.pushToast(ui.Toast{
					ID:       "session-done-" + sessionID,
					Title:    locales.AppSessionFailedToast(title),
					Type:     "error",
					Action:   locales.AppToastJump(),
					OnAction: func() { a.openSession(sessionID) },
				})
			} else {
				a.setSessionActivity(sessionID, activityDone)
				a.pushToast(ui.Toast{
					ID:       "session-done-" + sessionID,
					Title:    locales.AppSessionDoneToast(title),
					Type:     "success",
					Action:   locales.AppToastJump(),
					OnAction: func() { a.openSession(sessionID) },
				})
			}
		}
		if a.prefs.notificationsEnabled() && a.notifyDesktop != nil {
			body := locales.AppNotifyReplyDone()
			if failed {
				body = locales.NotifyStatusFailed()
			}
			a.notifyDesktop(sessionID, title, body)
		}
	}
	a.notifyPopoutWindows()
	if a.refreshTray != nil {
		a.refreshTray()
	}
}

func (a *app) sessionTitleByID(id string) string {
	for _, s := range a.sessions {
		if s.ID == id && s.Title != "" {
			return s.Title
		}
	}
	return locales.TrayNewSessionFallback()
}

func (a *app) stopCurrent() {
	if view := a.currentView(); view != nil && view.cancel != nil {
		view.pendingSendNow = nil
		view.cancel()
	}
}

// exportSessionMarkdown 经系统保存框导出单个会话为 Markdown。
func (a *app) exportSessionMarkdown(sessionID string) {
	if a.store == nil || a.saveFileDialog == nil {
		return
	}
	title := sanitizeFilename(a.sessionTitleByID(sessionID))
	store, saveDlg, update := a.store, a.saveFileDialog, a.update
	go func() {
		dst, err := saveDlg(mygo.SaveDialogOptions{
			Title:       locales.AppExportMarkdownTitle(),
			DefaultPath: title + ".md",
			Filters:     []mygo.FileFilter{{Name: "Markdown", Extensions: []string{"md"}}},
		})
		if err != nil || dst == "" {
			return
		}
		md, err := store.ExportMarkdown(context.Background(), sessionID)
		if err == nil {
			err = os.WriteFile(dst, []byte(md), 0o644)
		}
		update(func() {
			if err != nil {
				a.pushToast(ui.Toast{Title: locales.AppExportMarkdownFailedToast(err.Error()), Type: "error"})
				return
			}
			out := dst
			a.pushToast(ui.Toast{
				Title:    locales.AppExportMarkdownDoneToast(),
				Type:     "success",
				Action:   locales.SettingsRevealInFinder(),
				OnAction: func() { mygo.Shell.ShowItemInFolder(out) },
			})
		})
	}()
}

// exportSessionSQLite 经系统保存框导出单个会话为独立 SQLite 文件。
func (a *app) exportSessionSQLite(sessionID string) {
	if a.store == nil || a.saveFileDialog == nil {
		return
	}
	title := sanitizeFilename(a.sessionTitleByID(sessionID))
	store, saveDlg, update := a.store, a.saveFileDialog, a.update
	go func() {
		dst, err := saveDlg(mygo.SaveDialogOptions{
			Title:       locales.AppExportSQLiteTitle(),
			DefaultPath: title + ".db",
			Filters:     []mygo.FileFilter{{Name: locales.AppFileFilterSQLite(), Extensions: []string{"db", "sqlite"}}},
		})
		if err != nil || dst == "" {
			return
		}
		err = store.ExportSessionSQLite(context.Background(), sessionID, dst)
		update(func() {
			if err != nil {
				a.pushToast(ui.Toast{Title: locales.AppExportSQLiteFailedToast(err.Error()), Type: "error"})
				return
			}
			out := dst
			a.pushToast(ui.Toast{
				Title:    locales.AppExportSQLiteDoneToast(),
				Type:     "success",
				Action:   locales.SettingsRevealInFinder(),
				OnAction: func() { mygo.Shell.ShowItemInFolder(out) },
			})
		})
	}()
}

// exportAllSQLite 导出整个会话库。
func (a *app) exportAllSQLite() {
	if a.store == nil || a.saveFileDialog == nil {
		return
	}
	store, saveDlg, update := a.store, a.saveFileDialog, a.update
	go func() {
		dst, err := saveDlg(mygo.SaveDialogOptions{
			Title:       locales.AppExportAllTitle(),
			DefaultPath: "plume-sessions.db",
			Filters:     []mygo.FileFilter{{Name: locales.AppFileFilterSQLite(), Extensions: []string{"db", "sqlite"}}},
		})
		if err != nil || dst == "" {
			return
		}
		err = store.ExportAllSQLite(context.Background(), dst)
		update(func() {
			if err != nil {
				a.pushToast(ui.Toast{Title: locales.AppExportAllFailedToast(err.Error()), Type: "error"})
				return
			}
			out := dst
			a.pushToast(ui.Toast{
				Title:    locales.AppExportAllDoneToast(),
				Type:     "success",
				Action:   locales.SettingsRevealInFinder(),
				OnAction: func() { mygo.Shell.ShowItemInFolder(out) },
			})
		})
	}()
}

func sanitizeFilename(name string) string {
	replacer := strings.NewReplacer("/", "-", "\\", "-", ":", "-", "*", "-", "?", "", "\"", "", "<", "", ">", "", "|", "-")
	clean := strings.TrimSpace(replacer.Replace(name))
	if clean == "" {
		return "session"
	}
	return clean
}

// addAttachmentsFromDialog 弹系统文件选择框添加图片或文本文件附件。
func (a *app) addAttachmentsFromDialog() {
	if a.openFileDialog == nil {
		return
	}
	openDlg, update := a.openFileDialog, a.update
	go func() {
		paths, err := openDlg(mygo.OpenDialogOptions{
			Title:    locales.AppAttachDialogTitle(),
			Multiple: true,
			Filters: []mygo.FileFilter{
				{Name: locales.AppFileFilterMediaAndText(), Extensions: []string{"png", "jpg", "jpeg", "gif", "webp", "txt", "md", "go", "ts", "tsx", "js", "json", "yaml", "yml", "py", "rs", "sh", "css", "html", "sql", "csv"}},
				{Name: locales.AppFileFilterAllFiles(), Extensions: []string{"*"}},
			},
		})
		if err != nil || len(paths) == 0 {
			return
		}
		update(func() { a.attachFilePaths(paths) })
	}()
}

// attachFilePaths 把拖拽或选中的本地路径加载为待发附件。
func (a *app) attachFilePaths(paths []string) {
	added := 0
	for _, p := range paths {
		att, err := a.loadFileAttachment(p)
		if err != nil {
			a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
			continue
		}
		a.attachments = append(a.attachments, att)
		added++
	}
	if added > 0 {
		a.pendingFocus = true
	}
}

// tryPasteClipboardImage 尝试从系统剪贴板读取图片并添加为附件；若剪贴板里没有图片返回 false，交还默认文本粘贴。
func (a *app) tryPasteClipboardImage() bool {
	if a.readClipboardImage == nil {
		return false
	}
	raw := a.readClipboardImage()
	if len(raw) == 0 {
		return false
	}
	att, err := a.saveImageAttachment("", raw, "")
	if err != nil {
		a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
		return true
	}
	a.attachments = append(a.attachments, att)
	return true
}

func (a *app) view(c *ui.Context) {
	applyPlumeScrollbarWidth(c)
	// 把后台或事件里排队的 Toast 冲进 MyGo 原生 Toast 管理器。
	if len(a.pendingToasts) > 0 {
		for _, t := range a.pendingToasts {
			c.AddToast(t)
		}
		a.pendingToasts = a.pendingToasts[:0]
	}

	accent := accentPresets[a.prefs.Accent].color
	p := plumePalette(c.Theme().Dark, accent, a.prefs.contrastValue())

	// 全局快捷键：⌘K 命令面板，⌘, 设置，⌘B 侧栏，⌘N 新对话，⌃` 终端面板，⌘P 项目文件，⌥⌘P 文件预览，⇧⌘G Git 面板，⌘[/⌘] 后退/前进，Esc 停止。
	if !a.settingsOpen && !a.hasSessionDialog() && !a.hasProjectDialog() && !a.fullAccessConfirm && a.revertConfirm == nil && !a.retryConfirm && a.lightbox == nil {
		if c.Shortcut(ui.Cmd, ui.KeyK) {
			a.toggleCmdK(c)
		}
		if c.Shortcut(ui.Cmd, ui.KeyComma) {
			a.closeTransientPopovers()
			a.cmdKOpen = false
			a.settingsOpen = true
		}
		if c.Shortcut(ui.Cmd, ui.KeyB) && !a.cmdKOpen {
			a.closeTransientPopovers()
			a.sidebarOpen = !a.sidebarOpen
		}
		if c.Shortcut(ui.Cmd, ui.KeyN) && !a.cmdKOpen {
			a.openSession("")
		}
		if c.Shortcut(ui.Ctrl, ui.KeyBackquote) && !a.cmdKOpen {
			a.closeTransientPopovers()
			a.togglePanelKindShortcut(c, panelTerminal)
		}
		if c.Shortcut(ui.Cmd|ui.Alt, ui.KeyP) && !a.cmdKOpen {
			a.closeTransientPopovers()
			a.focusPreviewPanel(c)
		} else if c.Shortcut(ui.Cmd, ui.KeyP) && !a.cmdKOpen {
			a.closeTransientPopovers()
			a.togglePanelKindShortcut(c, panelFiles)
		}
		if c.Shortcut(ui.Cmd|ui.Shift, ui.KeyG) && !a.cmdKOpen {
			a.closeTransientPopovers()
			a.togglePanelKindShortcut(c, panelGit)
		}
		if !a.hasAnyOverlayOpen() && !a.panelFocusWithin(c) {
			if c.Shortcut(0, ui.KeyBack) || (runtime.GOOS == "darwin" && c.Shortcut(ui.Cmd, ui.KeyBracketLeft)) || (runtime.GOOS != "darwin" && c.Shortcut(ui.Alt, ui.KeyLeft)) {
				a.stepHistory(-1)
			}
			if c.Shortcut(0, ui.KeyForward) || (runtime.GOOS == "darwin" && c.Shortcut(ui.Cmd, ui.KeyBracketRight)) || (runtime.GOOS != "darwin" && c.Shortcut(ui.Alt, ui.KeyRight)) {
				a.stepHistory(1)
			}
			if a.inputHistoryCursor < 0 && c.Shortcut(0, ui.KeyEscape) {
				a.stopCurrent()
			}
		}
	}

	// 窗口启用系统材质时外圈铺半透明 windowTint，避免在 app-root 上重复铺底把透明度叠深；
	// 合体圆角卡片（sidebar + chat + panel）保持不透明。
	outerBg := p.windowBg
	if c.Vibrancy() {
		outerBg = p.windowTint
	}
	c.Root().Background(outerBg).ObserveInput(func(ev ui.InputEvent) {
		a.observeSelectionQuoteRootInput(ev)
	})
	bar := c.TitleBar()
	hasHeaderBar := runtime.GOOS != "darwin"
	winW, _ := c.Size()
	narrowDrawer := winW > 0 && winW < compactWindowWidth
	inlineSidebarOpen := a.sidebarOpen && !narrowDrawer
	target := float32(0)
	if inlineSidebarOpen {
		target = 1
	}
	panelTarget := float32(0)
	if a.panelOpen {
		panelTarget = 1
	}
	sidebarW, maxSidebarW := a.sidebarWidthFor(winW)
	panelToggleRight := max(cardInset+8, bar.Right+8)
	panelTogglePad := max(panelToggleRoom, bar.Right+8+28+6-cardInset)

	// 合体圆角卡片（sidebar + chat + panel）：外框画 1px 描边和四角圆角，左中右三段之间用 1px 分隔线隔开。
	buildUnifiedFrame := func(sidebarWidth, openProgress float32, sidebarEdgeActive bool, panelWidth, panelProgress float32, panelEdgeActive bool, chatContent func()) {
		innerSidebarW := max(float32(0), sidebarWidth-1)
		innerPanelW := max(float32(0), panelWidth-1)
		curSidebarW := max(float32(0), innerSidebarW*openProgress)
		curPanelW := max(float32(0), innerPanelW*panelProgress)
		// 消息流和输入框的左右留白按 Bounds 量列宽，拿到的是上一帧的布局；mygo 改完尺寸只建一帧，
		// 列宽变了就再要一帧，拖完或改完窗口时留白落在最终列宽上，不停在差一步的那个宽度。
		chatColumnLayout := [6]float32{winW, sidebarWidth, openProgress, panelWidth, panelProgress, a.chatMaxWidth()}
		if chatColumnLayout != a.chatColumnLayout {
			a.chatColumnLayout = chatColumnLayout
			c.AnimationFrame()
		}
		mainFrame := ui.Row(c.Key("main-frame")).Grow(1).MinHeight(0).FillWidth().AlignItems(ui.Stretch).
			Radius(p.rCard).Border(1, p.lineFloat).Background(p.shell).Clip()
		sidebarEdgeTarget := float32(0)
		if sidebarEdgeActive {
			sidebarEdgeTarget = 1
		}
		panelEdgeTarget := float32(0)
		if panelEdgeActive {
			panelEdgeTarget = 1
		}
		edgeAnim := hoverFadeAnimation(a.reduceMotion(c))
		sidebarEdgeAlpha := mainFrame.AnimateTo("sidebar-resize-edge", sidebarEdgeTarget, edgeAnim)
		panelEdgeAlpha := mainFrame.AnimateTo("panel-resize-edge", panelEdgeTarget, edgeAnim)
		showSidebarEdge := sidebarEdgeAlpha > 0.005 && curSidebarW >= 1
		showPanelEdge := panelEdgeAlpha > 0.005 && curPanelW >= 1
		if showSidebarEdge || showPanelEdge {
			maxAlpha := float32(0.14)
			if p.dark {
				maxAlpha = 0.16
			}
			mainFrame.DrawOver(func(painter *ui.Painter, r ui.Rect) {
				painter.Clip(r, p.rCard, func() {
					if showSidebarEdge {
						painter.Fill(ui.Rect{X: r.X + curSidebarW, Y: r.Y + 1, W: 2, H: r.H - 2}, p.ink.Alpha(maxAlpha*sidebarEdgeAlpha), 0)
					}
					if showPanelEdge {
						painter.Fill(ui.Rect{X: r.X + r.W - 2 - curPanelW, Y: r.Y + 1, W: 2, H: r.H - 2}, p.ink.Alpha(maxAlpha*panelEdgeAlpha), 0)
					}
				})
			})
		}
		mainFrame.Children(func() {
			inlineOpen := openProgress
			if narrowDrawer {
				inlineOpen = 0
			}
			a.buildSidebar(c, p, innerSidebarW, inlineOpen)
			chatContent()
			a.buildPanel(c, p, innerPanelW, panelProgress, hasHeaderBar, panelTogglePad)
		})
	}

	slideAnim := ui.Animation{Spring: ui.SpringOptions{Duration: 320 * time.Millisecond, Bounce: 0.06}}
	if a.reduceMotion(c) {
		slideAnim = ui.Animation{}
	}
	if hasHeaderBar {
		headerH := max(bar.Height, nativeHeaderHeight)
		headerStart := max(bar.Left, float32(12))
		headerEnd := bar.Right

		root := ui.Column(c.Key("app-root")).Fill()
		openProgress := root.AnimateTo("sidebar-open", target, slideAnim)
		panelProgress := root.AnimateTo("panel-open", panelTarget, slideAnim)

		root.Children(func() {
			ui.Row(c.Key("window-header")).Height(headerH).Shrink(0).FillWidth().AlignItems(ui.Center).Gap(2).
				Padding(0, headerEnd, 0, headerStart).DragWindow().Children(func() {
				a.buildTopToolbarControls(c, p)
			})
			ui.Row(c.Key("shell-body")).Grow(1).MinHeight(0).FillWidth().AlignItems(ui.Stretch).Children(func() {
				var resizeEdgeActive, panelEdgeActive bool
				sidebarW, resizeEdgeActive = a.buildSidebarResizer(c, winW, sidebarW, maxSidebarW, openProgress, 0)
				targetSidebarW := float32(0)
				if inlineSidebarOpen {
					targetSidebarW = sidebarW
				}
				panelW, minPanelW, maxPanelW := a.panelWidthFor(winW, targetSidebarW)
				panelW, panelEdgeActive = a.buildPanelResizer(c, winW, targetSidebarW, panelW, minPanelW, maxPanelW, panelProgress, 0)

				a.buildRail(c, p, 0)
				ui.Column(c.Key("workspace-col")).Grow(1).MinWidth(0).FillHeight().
					Padding(0, cardInset, cardInset, 0).Children(func() {
					chatPadRight := 14 + (1-panelProgress)*(panelTogglePad-14)
					buildUnifiedFrame(sidebarW, openProgress, resizeEdgeActive, panelW, panelProgress, panelEdgeActive, func() {
						showTitle := a.hasActiveChatTitle()
						ui.Column(c.Key("chat-col")).Grow(1).MinWidth(0).FillHeight().Background(p.shell).Children(func() {
							topRow := ui.Row(c.Key("chat-top-row")).Height(mainToolbarHeight).Shrink(0).FillWidth().AlignItems(ui.Center).Gap(6).
								Padding(0, chatPadRight, 0, 10)
							if showTitle {
								topRow.BorderWidth(0, 0, 1, 0).BorderColor(p.lineFloat)
							}
							topRow.Children(func() {
								if showTitle {
									a.buildChatTitleControl(c, p)
								}
							})
							ui.Box(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
								a.buildChatPane(c, p)
							})
						})
					})
				})
			})
			a.buildPanelToggle(c, p, headerH+(mainToolbarHeight-28)/2, cardInset+8)
		})
	} else {
		topBarH := max(bar.Height, mainToolbarHeight)
		var navStartX float32
		if bar.Left > 0 {
			navStartX = bar.Left + 10
		} else {
			navStartX = 86
		}
		collapsedPad := max(float32(10), navStartX+topToolbarWidth+10-railWidth)

		root := ui.Row(c.Key("app-root")).Fill().AlignItems(ui.Stretch)
		openProgress := root.AnimateTo("sidebar-open", target, slideAnim)
		panelProgress := root.AnimateTo("panel-open", panelTarget, slideAnim)

		root.Children(func() {
			var resizeEdgeActive, panelEdgeActive bool
			sidebarW, resizeEdgeActive = a.buildSidebarResizer(c, winW, sidebarW, maxSidebarW, openProgress, topBarH)
			targetSidebarW := float32(0)
			if inlineSidebarOpen {
				targetSidebarW = sidebarW
			}
			panelW, minPanelW, maxPanelW := a.panelWidthFor(winW, targetSidebarW)
			panelW, panelEdgeActive = a.buildPanelResizer(c, winW, targetSidebarW, panelW, minPanelW, maxPanelW, panelProgress, topBarH)

			a.buildRail(c, p, topBarH)

			ui.Column(c.Key("workspace-col")).Grow(1).MinWidth(0).FillHeight().Children(func() {
				titlePadLeft := 10 + (1-openProgress)*(collapsedPad-10)
				titlePadRight := 14 + (1-panelProgress)*(panelTogglePad-14)
				ui.Row(c.Key("shell-top-row")).Height(topBarH).Shrink(0).FillWidth().
					Padding(0, cardInset, 0, 0).AlignItems(ui.Stretch).Children(func() {
					showTitle := a.hasActiveChatTitle()
					a.buildSidebarTopRow(c, p, topBarH, sidebarW, openProgress, navStartX+topToolbarWidth, showTitle)
					ui.Row(c.Key("chat-top-row")).Grow(1).MinWidth(0).FillHeight().AlignItems(ui.Center).Gap(6).
						Padding(0, titlePadRight, 0, titlePadLeft).DragWindow().Children(func() {
						if showTitle {
							a.buildChatTitleControl(c, p)
						}
					})
					a.buildPanelTopRow(c, p, panelW, panelProgress, panelTogglePad)
				})
				ui.Column(c.Key("frame-wrap")).Grow(1).MinHeight(0).FillWidth().
					Padding(0, cardInset, cardInset, 0).Children(func() {
					buildUnifiedFrame(sidebarW, openProgress, resizeEdgeActive, panelW, panelProgress, panelEdgeActive, func() {
						a.buildChatPane(c, p)
					})
				})
			})

			a.buildTopToolbar(c, p, navStartX, topBarH)
			a.buildPanelToggle(c, p, (topBarH-28)/2, panelToggleRight)
		})
	}

	// 常驻 Overlay 节点以保证退场动画播完。
	ui.Overlay(c, func() {})
	drawerTop := max(bar.Height, mainToolbarHeight)
	if hasHeaderBar {
		drawerTop = max(bar.Height, nativeHeaderHeight)
	}
	a.buildSidebarDrawer(c, p, drawerTop)
	a.buildSessionMenu(c, p)
	a.buildProjectMenu(c, p)
	a.buildProjectSortMenu(c, p)
	a.buildProjectPickerPopover(c, p)
	a.buildBranchMenuPopover(c, p)
	a.buildPermissionMenu(c, p)
	a.buildNotifyMenu(c, p)
	a.buildContextPopover(c, p)
	a.buildQuotePreviewPopover(c, p)
	a.buildComposerAutocompletePopover(c, p)
	a.buildThinkingMenu(c, p)
	a.buildPanelAddMenu(c, p)
	a.buildModelMenu(c, p, false)
	a.buildCmdKOverlay(c, p)
	a.buildSettingsOverlay(c, p)
	a.buildModelMenu(c, p, true)
	a.buildSessionRenameDialog(c, p)
	a.buildSessionDeleteDialog(c, p)
	a.buildProjectFoldersDialog(c, p)
	a.buildProjectRemoveDialog(c, p)
	a.buildProjectCreateDialog(c, p)
	a.buildFullAccessConfirmDialog(c, p)
	a.buildRevertConfirmDialog(c, p)
	a.buildRetryConfirmDialog(c, p)
	a.buildArchivedClearDialog(c, p)
	a.buildImageLightbox(c, p)
	a.buildToastViewport(c, p)
}

func recordRetryWaiting(m *chatMessage, notice llm.RetryNotice, now time.Time) {
	if m == nil {
		return
	}
	delay := notice.Delay
	if delay < time.Second {
		delay = time.Second
	}
	if n := len(m.retries); n > 0 && m.retries[n-1].outcome == "waiting" {
		prev := m.retries[n-1]
		if strings.TrimSpace(prev.reason) == strings.TrimSpace(notice.Reason) {
			prev.repeated++
		} else {
			prev.repeated = 1
		}
		prev.attempt = notice.Attempt
		prev.maxTries = notice.MaxAttempts
		prev.reason = notice.Reason
		prev.detail = notice.Detail
		prev.hint = classifyFailureHint(notice.Reason + " " + notice.Detail)
		prev.deadline = now.Add(delay)
		return
	}
	m.retries = append(m.retries, &retryEntry{
		outcome:  "waiting",
		attempt:  notice.Attempt,
		maxTries: notice.MaxAttempts,
		reason:   notice.Reason,
		detail:   notice.Detail,
		hint:     classifyFailureHint(notice.Reason + " " + notice.Detail),
		repeated: 1,
		deadline: now.Add(delay),
	})
}

func markWaitingRetries(m *chatMessage, outcome string) {
	if m == nil {
		return
	}
	for _, r := range m.retries {
		if r.outcome == "waiting" {
			r.outcome = outcome
		}
	}
}

func classifyFailureHint(msg string) string {
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "401") || strings.Contains(lower, "403") ||
		strings.Contains(lower, "api key") || strings.Contains(lower, "unauthorized") ||
		strings.Contains(lower, "authentication") || strings.Contains(lower, "disconnected") ||
		strings.Contains(lower, "密钥") || strings.Contains(lower, "鉴权") || strings.Contains(lower, "未连接"):
		return "check-key"
	case strings.Contains(lower, "model") && (strings.Contains(lower, "not found") || strings.Contains(lower, "invalid") || strings.Contains(lower, "不支持") || strings.Contains(lower, "不存在")):
		return "check-model"
	default:
		return ""
	}
}

func (a *app) recordTouchedFile(view *sessionView, cwd, toolName string, input json.RawMessage, diffPath string) {
	if view == nil {
		return
	}
	raw := diffPath
	if raw == "" && (toolName == "read" || toolName == "write" || toolName == "edit") {
		raw = extractToolJSONString(input, "path")
	}
	if raw == "" {
		return
	}
	abs := raw
	if !filepath.IsAbs(abs) {
		if cwd == "" {
			return
		}
		abs = filepath.Join(cwd, filepath.FromSlash(raw))
	}
	abs = filepath.Clean(abs)
	if view.touchedFiles == nil {
		view.touchedFiles = map[string]bool{}
	}
	view.touchedFiles[abs] = true
}
