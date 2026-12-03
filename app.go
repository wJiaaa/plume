// app.go 定义主应用状态结构体 app 与初始化/收尾入口 newApp / close。
package main

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"plume/internal/agent"
	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/magpie"
	"plume/internal/prefs"
	"plume/internal/project"
	"plume/internal/providers"
	"plume/internal/session"
	"plume/internal/skinstudio"
	"plume/internal/tools"
	"plume/internal/ui/pluginsurface"
)

// app 是窗口显示的状态，只在主线程上读写；后台的活经 update 把结果送回主线程。
// 各子模块状态按命名子结构体聚合定义在 app_state.go 中，避免顶层继续平铺散落字段。
type app struct {
	// 核心服务、偏好与模型网关
	dataDir             string
	lifeCtx             context.Context
	lifeCancel          context.CancelFunc
	store               *session.Store
	agent               *agent.Agent
	alwaysAllow         *agent.AlwaysAllowStore
	newModel            modelFactory
	errorText           string
	pendingToasts       []ui.Toast
	prefs               preferences
	retryPolicySnap     atomic.Pointer[llm.RetryPolicy]
	gateway             magpie.Gateway
	gatewayError        string
	magpieFallback      providers.MagpieFallbackTracker
	providers           []llm.ProviderConfig
	chatgptProviders    []llm.ProviderConfig
	chatgptAccountLabel string
	providerStore       *providers.Store
	chatgptSource       *providers.ChatGPTSource
	providerHTTPClient  *http.Client
	openExternalURL     func(string) error
	legacyHomeDir       string
	newProviderModel    func(composerModel) agent.Model
	models              []composerModel
	modelIdx            int

	// 会话列表、视图缓存与导航历史
	sessions   []session.Summary
	projects   []project.Project
	views      map[string]*sessionView
	draft      *sessionView
	drafts     map[string]sessionDraft
	currentID  string
	history    []string
	historyIdx int
	nextMsgID  int

	// 侧栏与主内容列宽布局
	sidebarOpen             bool
	sidebarResizer          edgeResizerState
	sidebarScroll           ui.ScrollState
	sidebarDrawerScroll     ui.ScrollState
	sessionList             sessionListState
	sessionMenuAnchorHandle ui.Handle
	chatTitleMenuHandle     ui.Handle
	chatPaneHandle          ui.Handle
	chatSplit               chatSplitState

	// 命名子域状态（详细定义见 app_state.go）
	hostBridgeState
	workspaceUIState
	panelHostState
	settingsUIState
	composerUIState
	overlayUIState

	// 声明式插件 UI 表面快照（仅消费不可变 uischema 快照与纯值回调，不持有 pluginhost 引用）
	pluginSurfaces *pluginsurface.State

	// ---- 14. 换肤工坊内置扩展状态（皮肤库、主题覆写缓存与面板弹窗） ----
	skinStudio skinStudioState
}

// newApp 给出停在新对话上的 app，并启动后台顺序写盘。store 为 nil 时只能看不能用，原因在 errorText。
func newApp(dataDir string, store *session.Store, pref preferences, update func(fn func())) *app {
	pref.SidebarWidth = normalizeSidebarWidth(pref.SidebarWidth)
	pref.PanelWidth = normalizePanelWidth(pref.PanelWidth)
	a := &app{
		dataDir:     dataDir,
		store:       store,
		newModel:    anthropicModel,
		prefs:       pref,
		views:       map[string]*sessionView{},
		drafts:      map[string]sessionDraft{},
		history:     []string{""},
		sidebarOpen: true,
		sessionList: newSessionListState(),
		hostBridgeState: hostBridgeState{
			update:             update,
			applyThemeSource:   mygo.Theme.SetSource,
			updater:            mygoUpdaterAdapter{},
			newPopoutWindow:    defaultPopoutWindowFactory,
			openFileDialog:     mygo.Dialog.Open,
			openDirDialog:      mygo.Dialog.Open,
			saveFileDialog:     mygo.Dialog.Save,
			readClipboardImage: mygo.Clipboard.ReadImage,
			writeClipboardText: mygo.Clipboard.WriteText,
			projectDone:        make(chan struct{}),
			queueDBDone:        make(chan struct{}),
		},
		workspaceUIState: workspaceUIState{
			workspaceCache: map[string]*workspaceCacheEntry{},
		},
		panelHostState: panelHostState{
			newTerminal:    terminal.New,
			sessionPanels:  map[string]*sessionPanelState{},
			sessionWindows: map[string]*sessionPopoutWindow{},
		},
		settingsUIState: settingsUIState{
			settingsSection:  secGeneral,
			archivedSelected: map[string]bool{},
		},
		composerUIState: composerUIState{
			inputHistoryCursor: -1,
			ac:                 composerAutocompleteState{pendingCursor: -1},
			sessionUIStore:     map[string]*sessionUIEntry{},
		},
		overlayUIState: overlayUIState{
			modelMenuPick:    railPickAll,
			modelMenuLastPtr: ui.Point{X: -1, Y: -1},
		},
		pluginSurfaces: pluginsurface.NewState(nil),
	}
	if pref.PreMagpieModel != "" {
		a.magpieFallback.Restore(parseModelRefString(pref.PreMagpieModel))
	}
	a.lifeCtx, a.lifeCancel = context.WithCancel(context.Background())
	a.projectWritesCond = sync.NewCond(&a.projectWritesMu)
	a.queueDBCond = sync.NewCond(&a.queueDBMu)
	a.prefsWriter = prefs.NewWriter(dataDir, func(err error) {
		message := locales.ErrorPrefsSaveFailed(err.Error())
		if update != nil {
			update(func() { a.errorText = message })
		}
	})
	a.alwaysAllow = agent.NewAlwaysAllowStore(dataDir)
	if update != nil {
		a.alwaysAllow.SetOnChange(func() {
			update(func() {})
		})
	}
	a.syncRetryPolicySnapshot()
	a.initSkinStudio()
	if store != nil {
		reg := agent.NewRegistry()
		tools.RegisterBuiltins(reg)
		skinstudio.RegisterTool(reg, a.skinStudio.store)
		a.agent = agent.NewWithRegistry(store, reg)
		a.agent.SetAlwaysAllowStore(a.alwaysAllow)
	}
	go a.writeProjectsInOrder()
	go a.runQueueDBLoop()
	return a
}

// close 幂等回收全部运行中会话、更新任务、面板终端及后台写盘协程，有界等待在途落盘后再返回。
func (a *app) close() {
	a.closeOnce.Do(func() {
		if a.lifeCancel != nil {
			a.lifeCancel()
		}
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
		a.sessionList.hoverCard.cancelLoad()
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
