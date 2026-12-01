package main

import (
	"context"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/agent"
	"plume/internal/assets"
	"plume/internal/llm"
	"plume/internal/magpie"
	"plume/internal/prefs"
	"plume/internal/session"
	"plume/internal/ui/chat"
	"plume/internal/ui/design"
	"plume/internal/ui/modelpicker"
	"plume/internal/ui/settings"
	"plume/internal/ui/sidebar"
)

var brandLogoBitmap = mustDecodeBrandLogo()

func mustDecodeBrandLogo() *ui.Bitmap {
	bmp, err := ui.DecodeBitmap(assets.BrandLogoPNG())
	if err != nil {
		panic(err)
	}
	return bmp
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
	update    func(fn func())
	prefStore *prefs.Store

	// errorText 不为空时画在窗口顶上。
	errorText string
	prefs     prefs.Value

	gateway      magpie.Gateway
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
}

// newApp 给出停在新对话上的 app，并开始按顺序写偏好。store 为 nil 时只能看不能用，原因在 errorText。
func newApp(dataDir string, store *session.Store, initialPrefs prefs.Value, update func(fn func())) *app {
	initialPrefs = normalizePreferences(initialPrefs)
	a := &app{
		dataDir:  dataDir,
		store:    store,
		newModel: anthropicModel,
		update:   update,
		prefs:    initialPrefs,
		views:    map[string]*chat.SessionState{},
		cancels:  map[*chat.SessionState]context.CancelFunc{},
		history:  []string{""},
		sidebar:  sidebar.NewState(),
		settings: settings.NewState(),
		picker:   modelpicker.NewState(),
	}
	a.prefStore = prefs.NewStore(dataDir, func(err error) {
		message := "保存偏好设置失败：" + err.Error()
		update(func() { a.errorText = message })
	})
	if store != nil {
		a.agent = agent.New(store)
	}
	return a
}

// setGateway 换上 Magpie 写进来的网关，挑出输入框用的模型：Magpie 在 Agent 页换了模型就跟着换，否则留着人选的。
func (a *app) setGateway(gateway magpie.Gateway) {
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
func (a *app) chooseModel(index int) {
	a.modelIdx = index
	a.prefs.Model = a.models[index].ID
	a.savePreferences()
}

// toggleModelStar 对齐 Plume toggleFavourite：加在末尾、取消保序，避免重排常用列表。
func (a *app) toggleModelStar(id string) {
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

func (a *app) pickerProps() modelpicker.Props {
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
func (a *app) activeModel() (model modelpicker.Model, ok bool) {
	if !a.gateway.Connected || len(a.models) == 0 {
		return modelpicker.Model{}, false
	}
	return modelpicker.Current(a.models, a.modelIdx), true
}

func (a *app) currentView() *chat.SessionState {
	if a.currentID == "" {
		return a.draft
	}
	return a.views[a.currentID]
}

func (a *app) currentTitle() string {
	for _, summary := range a.sessions {
		if summary.ID == a.currentID && summary.Title != "" {
			return summary.Title
		}
	}
	return "新对话"
}

func (a *app) isViewRunning(view *chat.SessionState) bool {
	return view != nil && a.cancels[view] != nil
}

func (a *app) isRunning(sessionID string) bool {
	return a.isViewRunning(a.views[sessionID])
}

// openSession 换到 sessionID 这个会话，"" 是新对话；后退、前进的记录跟着走。
func (a *app) openSession(sessionID string) {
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

func (a *app) stepHistory(delta int) {
	next := a.historyIdx + delta
	if next < 0 || next >= len(a.history) {
		return
	}
	a.historyIdx = next
	a.currentID = a.history[next]
	a.showSession(a.currentID)
}

// showSession 准备好要显示的会话：新对话重播欢迎页，没打开过的会话去会话库里读。
func (a *app) showSession(sessionID string) {
	if sessionID == "" {
		a.chat.WelcomeShown++
		return
	}
	if a.views[sessionID] != nil {
		return
	}
	view := &chat.SessionState{ID: sessionID, Loading: true}
	a.views[sessionID] = view
	store, update := a.store, a.update
	go func() {
		messages, err := store.Messages(context.Background(), sessionID)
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

func (a *app) newMessage(mine bool, text string, at time.Time) *chat.Message {
	a.nextMsgID++
	return &chat.Message{ID: a.nextMsgID, Mine: mine, Text: text, CreatedAt: at}
}

func (a *app) storedMessage(message llm.Message) *chat.Message {
	m := a.newMessage(message.Role == llm.RoleUser, message.Text(), time.UnixMilli(message.Timestamp))
	m.Done = true
	m.Stopped = message.StopReason == llm.StopAborted
	m.Failed = message.ErrorMessage
	return m
}

// reloadSessions 重读侧栏的会话列表：新建会话、一轮结束后标题和顺序会变。
func (a *app) reloadSessions() {
	store, update := a.store, a.update
	go func() {
		list, err := store.List(context.Background())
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
func (a *app) send(text string) {
	model, ok := a.activeModel()
	if !ok || a.agent == nil {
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
	store, turnAgent, update := a.store, a.agent, a.update
	turnModel := a.newModel(a.gateway, model.ModelID)
	go func() {
		if sessionID == "" {
			summary, err := store.Create(context.Background())
			if err != nil {
				update(func() { a.finishReply(view, reply, llm.Message{}, err) })
				return
			}
			sessionID = summary.ID
			update(func() { a.adoptDraft(view, summary) })
		}
		stored, err := turnAgent.Send(ctx, turnModel, sessionID, text, func(delta string) {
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
func (a *app) adoptDraft(view *chat.SessionState, summary session.Summary) {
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

func (a *app) finishReply(view *chat.SessionState, reply *chat.Message, stored llm.Message, err error) {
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

func (a *app) stopCurrent() {
	if view := a.currentView(); view != nil {
		if cancel := a.cancels[view]; cancel != nil {
			cancel()
		}
	}
}

func (a *app) view(c *ui.Context) {
	accent := design.AccentPresets[a.prefs.Accent].Color
	p := design.PlumePalette(c.Theme().Dark, accent, 0.6)

	// ⌘, 设置，⌘B 侧栏，⌘N 新对话，Esc 停下这一轮。
	if !a.settings.Open {
		if c.Shortcut(ui.Cmd, ui.KeyComma) {
			a.settings.Open = true
		}
		if c.Shortcut(ui.Cmd, ui.KeyB) {
			a.sidebar.Open = !a.sidebar.Open
		}
		if c.Shortcut(ui.Cmd, ui.KeyN) {
			a.openSession("")
		}
		if c.Shortcut(0, ui.KeyEscape) && !a.picker.Open() {
			a.stopCurrent()
		}
	}

	c.Root().Background(p.WindowBg)
	bar := c.TitleBar()
	topBarH := max(bar.Height, design.MainToolbarHeight)
	// 后退、前进固定排在红绿灯右侧；侧栏收起时侧栏开关退到前进按钮右边。
	var navStartX float32
	if runtime.GOOS == "darwin" {
		// macOS：排在红绿灯右侧；全屏或未回报红绿灯时按默认红绿灯宽度留位。
		if bar.Left > 0 {
			navStartX = bar.Left + 10
		} else {
			navStartX = 86
		}
	} else {
		// Windows、Linux：系统按钮在右上角，左端直接排后退、前进和侧栏开关。
		navStartX = max(bar.Left+10, float32(10))
	}
	const navButtonsWidth float32 = 28*2 + 4
	toggleCollapsedX := navStartX + navButtonsWidth + 4

	root := ui.Row(c.Key("app-root")).Fill().AlignItems(ui.Stretch).Background(p.WindowBg)
	target := float32(0)
	if a.sidebar.Open {
		target = 1
	}
	// 弹簧参数取自 go-motion demo：半路反向时接着当前速度走。Bounce 0.06 只冲过约 0.02%，
	// 宽度多出不到 0.1px，收起时冲到 0 以下的那点由 buildSidebar 的 0 宽分支接住。
	openProgress := root.AnimateTo("sidebar-open", target, ui.Animation{Spring: ui.SpringOptions{Duration: 320 * time.Millisecond, Bounce: 0.06}})
	winW, _ := c.Size()
	sidebarW, maxSidebarW := sidebar.WidthFor(a.prefs.SidebarWidth, winW)
	pickerProps := a.pickerProps()
	_, hasModel := a.activeModel()

	root.Children(func() {
		var resizeEdgeActive bool
		sidebarW, resizeEdgeActive = a.sidebar.BuildResizer(c, winW, a.prefs.SidebarWidth, sidebarW, maxSidebarW, openProgress,
			func(w float32) { a.prefs.SidebarWidth = w },
			a.savePreferences,
		)

		items := make([]sidebar.Item, len(a.sessions))
		for i, summary := range a.sessions {
			items[i] = sidebar.Item{
				ID:        summary.ID,
				Title:     summary.Title,
				UpdatedAt: time.UnixMilli(summary.UpdatedAt),
				Running:   a.isRunning(summary.ID),
			}
		}
		a.sidebar.BuildSidebar(c, p, sidebar.Props{
			TopBarHeight:     topBarH,
			Width:            sidebarW,
			OpenProgress:     openProgress,
			CurrentID:        a.currentID,
			SettingsOpen:     a.settings.Open,
			Items:            items,
			OnNewChat:        func() { a.openSession("") },
			OnSelectSession:  a.openSession,
			OnToggleSettings: func() { a.settings.Open = !a.settings.Open },
		})

		// 右边一整块圆角卡片，顶行是标题；侧栏收起时卡片左边留出外圈，标题右移让开浮着的导航按钮和侧栏开关。
		ui.Column(c.Key("workspace-col")).Grow(1).MinWidth(0).FillHeight().
			Padding(design.CardInset, design.CardInset, design.CardInset, design.CardInset*(1-openProgress)).Children(func() {
			// 收起时顶行标题要让开红绿灯、后退/前进和浮着的侧栏开关：开关右边再空 10px。
			cardLeft := design.CardInset * (1 - openProgress)
			collapsedPad := max(float32(14), toggleCollapsedX+28+10-cardLeft-1)
			titlePadLeft := 14 + (1-openProgress)*(collapsedPad-14)
			titlePadRight := max(float32(10), bar.Right+8-design.CardInset)

			mainFrame := ui.Column(c.Key("main-frame")).Grow(1).MinHeight(0).FillWidth().
				Radius(p.RCard).Border(1, p.LineFloat).Background(p.Shell).Clip()
			edgeTarget := float32(0)
			if resizeEdgeActive {
				edgeTarget = 1
			}
			edgeAlpha := mainFrame.AnimateTo("sidebar-resize-edge", edgeTarget, ui.Animation{Duration: motion.DurationInstant, Ease: motion.EaseOut})
			if edgeAlpha > 0.005 {
				maxAlpha := float32(0.14)
				if p.Dark {
					maxAlpha = 0.16
				}
				edgeColor := p.Ink.Alpha(maxAlpha * edgeAlpha)
				// 悬停或拖动分界时只在卡片左侧直边和圆角内侧微提对比度，不画额外拖拽把手。
				mainFrame.DrawOver(func(painter *ui.Painter, r ui.Rect) {
					painter.Clip(r, p.RCard, func() {
						painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: 2, H: r.H}, edgeColor, 0)
					})
				})
			}
			mainFrame.Children(func() {
				// 顶行和红绿灯垂直居中对齐：卡片顶上让出了 cardInset，这里再少 cardInset。
				ui.Row(c.Key("chat-top-row")).Height(topBarH-2*design.CardInset).Shrink(0).FillWidth().AlignItems(ui.Center).Gap(10).
					Padding(0, titlePadRight, 0, titlePadLeft).DragWindow().Children(func() {
					ui.Text(c, a.currentTitle()).FontSize(14).FontWeight(600).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
				})
				current := a.currentView()
				a.chat.BuildPane(c, p, chat.PaneProps{
					Session:   current,
					Running:   a.isViewRunning(current),
					HasModel:  hasModel,
					CanSend:   hasModel && a.agent != nil,
					ErrorText: a.errorText,
					BrandLogo: brandLogoBitmap,
					ModelTrigger: func(c *ui.Context, p design.Palette) {
						a.picker.BuildTrigger(c, p, pickerProps)
					},
					OnDismissError: func() { a.errorText = "" },
					OnSend:         a.send,
					OnStop:         a.stopCurrent,
					OnConnectMagpie: func() {
						a.settings.Section = settings.SecModels
						a.settings.Open = true
					},
				})
			})
		})

		sidebar.BuildNavButtons(c, p, navStartX, topBarH, a.historyIdx > 0, a.historyIdx < len(a.history)-1,
			func() { a.stepHistory(-1) },
			func() { a.stepHistory(1) },
		)
		a.sidebar.BuildToggle(c, p, toggleCollapsedX, topBarH, sidebarW, openProgress, func() {
			a.sidebar.Open = !a.sidebar.Open
		})
	})

	// mygo 只在这一帧调过 ui.Overlay 时才建浮层的根节点。关掉最后一个弹层的那一帧要是没有它，
	// 弹层连父元素一起没了，退场就不播；所以每帧都要一次，让关掉的弹层在里面播完 Exit。
	ui.Overlay(c, func() {})
	a.picker.BuildMenu(c, p, false, pickerProps)

	modelSummaries := make([]settings.ModelSummary, len(a.models))
	defaultID := "magpie/" + a.gateway.DefaultModel
	for i, m := range a.models {
		modelSummaries[i] = settings.ModelSummary{
			ID:        m.ID,
			ModelID:   m.ModelID,
			Name:      m.Name,
			Window:    m.Window,
			IsDefault: m.ID == defaultID,
		}
	}
	a.settings.BuildOverlay(c, p, settings.Props{
		Theme:             a.prefs.Theme,
		Accent:            a.prefs.Accent,
		ModelMenuOpen:     a.picker.Open(),
		Connected:         a.gateway.Connected,
		GatewayModelCount: len(a.gateway.Models),
		GatewayError:      a.gatewayError,
		AgentDir:          magpie.AgentDir(a.dataDir),
		DataDir:           a.dataDir,
		HasActiveModel:    hasModel,
		Models:            modelSummaries,
		BrandLogo:         brandLogoBitmap,
		ModelSelect: func(c *ui.Context, p design.Palette) {
			a.picker.BuildSettingsSelect(c, p, pickerProps)
		},
		OnClose: a.picker.Close,
		OnChangeTheme: func(theme string) {
			a.prefs.Theme = theme
			mygo.Theme.SetSource(mygo.ThemeSource(theme))
			a.savePreferences()
		},
		OnChangeAccent: func(index int) {
			a.prefs.Accent = index
			a.savePreferences()
		},
	})
	a.picker.BuildMenu(c, p, true, pickerProps)
}
