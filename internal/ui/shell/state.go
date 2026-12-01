package shell

import (
	"context"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/llm"
	"plume/internal/prefs"
	"plume/internal/session"
	"plume/internal/ui/chat"
	"plume/internal/ui/design"
	"plume/internal/ui/modelpicker"
	"plume/internal/ui/settings"
	"plume/internal/ui/sidebar"
)

const (
	// AppName 和 MainToolbarHeight 供装配层创建主窗口使用，使 desktop 无需直接引用 design。
	AppName           = design.AppName
	MainToolbarHeight = design.MainToolbarHeight
)

// GatewayModel 是传给界面层的只读模型元数据，不包含底层网关凭据。
type GatewayModel struct {
	ID      string
	Name    string
	Context int
}

// GatewayStatus 是装配层同步给界面的网关连接状态与模型目录快照。
type GatewayStatus struct {
	Connected    bool
	Models       []GatewayModel
	DefaultModel string
}

// TurnFunc 表示已在发起时刻绑定好当轮网关与模型的单轮对话执行函数。
type TurnFunc func(ctx context.Context, sessionID, text string, onDelta func(string)) (llm.Message, error)

// Backend 是主壳调用底层会话存储与模型轮次的窄契约，由 desktop 装配注入。
type Backend interface {
	ListSessions(ctx context.Context) ([]session.Summary, error)
	CreateSession(ctx context.Context) (session.Summary, error)
	LoadMessages(ctx context.Context, sessionID string) ([]llm.Message, error)
	PrepareTurn(modelID string) TurnFunc
}

// Options 描述构造主壳状态所需的全部外部依赖与初始快照。
type Options struct {
	DataDir        string
	AgentDir       string
	InitialPrefs   prefs.Value
	InitialError   string
	Sessions       []session.Summary
	Backend        Backend
	Update         func(fn func())
	OnPluginAction func(owner, generation string, event uischema.ActionEvent) error
}

// App 是窗口主壳状态，只在主线程上读写；后台任务的结果经 update 回到主线程。
type App struct {
	dataDir   string
	agentDir  string
	backend   Backend
	update    func(fn func())
	prefStore *prefs.Store

	// errorText 不为空时画在窗口顶上。
	errorText string
	prefs     prefs.Value

	gateway      GatewayStatus
	gatewayError string
	models       []modelpicker.Model
	modelIdx     int

	sessions   []session.Summary
	views      map[string]*chat.SessionState
	cancels    map[*chat.SessionState]context.CancelFunc
	draft      *chat.SessionState
	currentID  string
	history    []string
	historyIdx int
	nextMsgID  int

	sidebar  sidebar.State
	settings settings.State
	chat     chat.State
	picker   modelpicker.State

	pluginSurfaces []PluginSurface
	pluginDrafts   map[string]*pluginDraftState
	pluginScroll   ui.ScrollState
	onPluginAction func(owner, generation string, event uischema.ActionEvent) error
}

// New 构造停在新对话上的主壳实例，并启动偏好顺序落盘队列。
// Backend 为 nil 时只读展示，无法发送或加载会话，原因显示在 errorText。
func New(opts Options) *App {
	initialPrefs := NormalizePreferences(opts.InitialPrefs)
	update := opts.Update
	if update == nil {
		update = func(fn func()) { fn() }
	}
	a := &App{
		dataDir:        opts.DataDir,
		agentDir:       opts.AgentDir,
		backend:        opts.Backend,
		update:         update,
		errorText:      opts.InitialError,
		prefs:          initialPrefs,
		sessions:       opts.Sessions,
		views:          map[string]*chat.SessionState{},
		cancels:        map[*chat.SessionState]context.CancelFunc{},
		history:        []string{""},
		sidebar:        sidebar.NewState(),
		settings:       settings.NewState(),
		picker:         modelpicker.NewState(),
		onPluginAction: opts.OnPluginAction,
	}
	if opts.DataDir != "" {
		a.prefStore = prefs.NewStore(opts.DataDir, func(err error) {
			message := "保存偏好设置失败：" + err.Error()
			update(func() { a.errorText = message })
		})
	}
	return a
}

// Close 关闭偏好顺序落盘队列并等待已入队写入完成。
func (a *App) Close() {
	if a.prefStore != nil {
		a.prefStore.Close()
	}
}

// SetGatewayError 记录网关凭据读取错误，同时保留上一次可用的网关模型列表。
func (a *App) SetGatewayError(errText string) {
	a.gatewayError = errText
}

// SetGateway 换上 Magpie 写进来的网关状态，挑出输入框用的模型：
// Magpie 在 Agent 页换了默认模型就跟着换，否则留着人选的。
func (a *App) SetGateway(gateway GatewayStatus) {
	a.gatewayError = ""
	a.gateway = gateway
	a.models = nil
	if gateway.Connected {
		for _, model := range gateway.Models {
			a.models = append(a.models, modelpicker.Model{
				ID:       "magpie/" + model.ID,
				ModelID:  model.ID,
				Name:     model.Name,
				Provider: "Magpie",
				Window:   modelpicker.FormatWindow(model.Context),
			})
		}
	}
	if gateway.DefaultModel != "" && gateway.DefaultModel != a.prefs.MagpieDefault {
		a.prefs.MagpieDefault = gateway.DefaultModel
		a.prefs.Model = "magpie/" + gateway.DefaultModel
		a.savePreferences()
	}
	a.modelIdx = modelpicker.IndexByID(a.models, a.prefs.Model)
	if a.modelIdx < 0 {
		a.modelIdx = modelpicker.IndexByID(a.models, "magpie/"+gateway.DefaultModel)
	}
	if a.modelIdx < 0 {
		a.modelIdx = 0
	}
}

// chooseModel 是人在模型菜单里选了一个。
func (a *App) chooseModel(index int) {
	a.modelIdx = index
	a.prefs.Model = a.models[index].ID
	a.savePreferences()
}

// toggleModelStar 对齐 Plume toggleFavourite：加在末尾、取消保序，避免重排常用列表。
func (a *App) toggleModelStar(id string) {
	for i, s := range a.prefs.StarredModels {
		if s == id {
			a.prefs.StarredModels = append(a.prefs.StarredModels[:i], a.prefs.StarredModels[i+1:]...)
			a.savePreferences()
			return
		}
	}
	a.prefs.StarredModels = append(a.prefs.StarredModels, id)
	a.savePreferences()
}

func (a *App) pickerProps() modelpicker.Props {
	return modelpicker.Props{
		Models:        a.models,
		Selected:      a.modelIdx,
		Starred:       a.prefs.StarredModels,
		SettingsOpen:  a.settings.Open,
		OnSelect:      a.chooseModel,
		OnToggleStar:  a.toggleModelStar,
		OnReturnFocus: a.chat.FocusInput,
	}
}

// activeModel 是下一轮用的模型；没接上 Magpie 或网关里没有模型时 ok 为假。
func (a *App) activeModel() (model modelpicker.Model, ok bool) {
	if !a.gateway.Connected || len(a.models) == 0 {
		return modelpicker.Model{}, false
	}
	return modelpicker.Current(a.models, a.modelIdx), true
}

func (a *App) currentView() *chat.SessionState {
	if a.currentID == "" {
		return a.draft
	}
	return a.views[a.currentID]
}

func (a *App) currentTitle() string {
	for _, summary := range a.sessions {
		if summary.ID == a.currentID && summary.Title != "" {
			return summary.Title
		}
	}
	return "新对话"
}

func (a *App) isViewRunning(view *chat.SessionState) bool {
	return view != nil && a.cancels[view] != nil
}

func (a *App) isRunning(sessionID string) bool {
	return a.isViewRunning(a.views[sessionID])
}

// openSession 换到 sessionID 这个会话，"" 是新对话；后退、前进的记录跟着走。
func (a *App) openSession(sessionID string) {
	if a.currentID == sessionID {
		return
	}
	a.currentID = sessionID
	if a.historyIdx < len(a.history)-1 {
		a.history = a.history[:a.historyIdx+1]
	}
	a.history = append(a.history, sessionID)
	a.historyIdx = len(a.history) - 1
	a.showSession(sessionID)
}

func (a *App) stepHistory(delta int) {
	next := a.historyIdx + delta
	if next < 0 || next >= len(a.history) {
		return
	}
	a.historyIdx = next
	a.currentID = a.history[next]
	a.showSession(a.currentID)
}

// showSession 准备好要显示的会话：新对话重播欢迎页，没打开过的会话去会话库里读。
func (a *App) showSession(sessionID string) {
	if sessionID == "" {
		a.chat.WelcomeShown++
		return
	}
	if a.views[sessionID] != nil || a.backend == nil {
		return
	}
	view := &chat.SessionState{ID: sessionID, Loading: true}
	a.views[sessionID] = view
	backend, update := a.backend, a.update
	go func() {
		messages, err := backend.LoadMessages(context.Background(), sessionID)
		update(func() {
			view.Loading = false
			if err != nil {
				// 下次点开时再读一次。
				delete(a.views, sessionID)
				a.errorText = err.Error()
				return
			}
			for _, message := range messages {
				view.Messages = append(view.Messages, a.storedMessage(message))
			}
		})
	}()
}

func (a *App) newMessage(mine bool, text string, at time.Time) *chat.Message {
	a.nextMsgID++
	return &chat.Message{ID: a.nextMsgID, Mine: mine, Text: text, CreatedAt: at}
}

func (a *App) storedMessage(message llm.Message) *chat.Message {
	m := a.newMessage(message.Role == llm.RoleUser, message.Text(), time.UnixMilli(message.Timestamp))
	m.Done = true
	m.Stopped = message.StopReason == llm.StopAborted
	m.Failed = message.ErrorMessage
	return m
}

// reloadSessions 重读侧栏的会话列表：新建会话、一轮结束后标题和顺序会变。
func (a *App) reloadSessions() {
	if a.backend == nil {
		return
	}
	backend, update := a.backend, a.update
	go func() {
		list, err := backend.ListSessions(context.Background())
		update(func() {
			if err != nil {
				a.errorText = err.Error()
				return
			}
			a.sessions = list
		})
	}()
}

// send 发一句话，在后台跑一轮；在新对话里发的，先在会话库里建会话。
func (a *App) send(text string) {
	model, ok := a.activeModel()
	if !ok || a.backend == nil {
		return
	}
	runTurn := a.backend.PrepareTurn(model.ModelID)
	if runTurn == nil {
		return
	}
	view := a.currentView()
	if view == nil {
		view = &chat.SessionState{}
		a.draft = view
		a.chat.ComposerArriveAt = time.Now()
	}
	if a.isViewRunning(view) || view.Loading {
		return
	}
	now := time.Now()
	user := a.newMessage(true, text, now)
	user.Done = true
	user.SentAt = now
	reply := a.newMessage(false, "", now)
	reply.StartedAt = now
	view.Messages = append(view.Messages, user, reply)

	ctx, cancel := context.WithCancel(context.Background())
	a.cancels[view] = cancel
	sessionID := view.ID
	backend, update := a.backend, a.update
	go func() {
		if sessionID == "" {
			summary, err := backend.CreateSession(context.Background())
			if err != nil {
				update(func() { a.finishReply(view, reply, llm.Message{}, err) })
				return
			}
			sessionID = summary.ID
			update(func() { a.adoptDraft(view, summary) })
		}
		stored, err := runTurn(ctx, sessionID, text, func(delta string) {
			update(func() {
				if reply.FirstWordAt.IsZero() {
					reply.FirstWordAt = time.Now()
				}
				reply.Text += delta
			})
		})
		update(func() {
			a.finishReply(view, reply, stored, err)
			a.reloadSessions()
		})
	}()
}

// adoptDraft 是新对话在会话库里建好了：记到它的 id 下，人还停在新对话上的话就换成它。
func (a *App) adoptDraft(view *chat.SessionState, summary session.Summary) {
	view.ID = summary.ID
	a.views[summary.ID] = view
	a.sessions = append([]session.Summary{summary}, a.sessions...)
	if a.draft != view {
		return
	}
	a.draft = nil
	if a.currentID == "" {
		a.currentID = summary.ID
		// 后退不回到一个已经发出去的空白新对话。
		a.history[a.historyIdx] = summary.ID
	}
}

func (a *App) finishReply(view *chat.SessionState, reply *chat.Message, stored llm.Message, err error) {
	reply.Done = true
	reply.FinishedAt = time.Now()
	reply.Stopped = stored.StopReason == llm.StopAborted
	if err != nil {
		reply.Failed = err.Error()
	}
	if stored.Usage != nil {
		reply.OutputTokens = stored.Usage.Output
	}
	if cancel := a.cancels[view]; cancel != nil {
		cancel()
		delete(a.cancels, view)
	}
}

func (a *App) stopCurrent() {
	if view := a.currentView(); view != nil {
		if cancel := a.cancels[view]; cancel != nil {
			cancel()
		}
	}
}
