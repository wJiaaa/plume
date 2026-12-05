// scheduled_ui_test.go 使用 ui.NewTester 无头渲染与 -race 验证定时任务独立页 CRUD/内联编辑/启停/删除/立即运行、
// ScheduledAlert 提醒条、NotificationItems 聚合、Cmd+K/设置页、热停用回收调度器与明暗双主题渲染。
package scheduled

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/agent/runtime/wakeups"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/core/workspace/scratch"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/scheduled"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type fakeUIClock struct {
	mu  sync.RWMutex
	now time.Time
}

func (c *fakeUIClock) Now() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.now
}

func (c *fakeUIClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

type fakeUITimer struct {
	mu      sync.Mutex
	delay   time.Duration
	fn      func()
	stopped bool
}

func (t *fakeUITimer) Stop() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	was := !t.stopped
	t.stopped = true
	return was
}

func (t *fakeUITimer) Stopped() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.stopped
}

type stubHostCtx struct {
	app           *state.App
	reg           *stateplugins.Registry
	pluginID      string
	ctx           context.Context
	onOpenSession func(string)
	mu            sync.Mutex
	openedSess    []string
	repaints      int
}

func (h *stubHostCtx) Context() context.Context            { return h.ctx }
func (h *stubHostCtx) PluginID() string                    { return h.pluginID }
func (h *stubHostCtx) Prefs() stateplugins.PluginPrefStore { return nil }
func (h *stubHostCtx) DataDir() string                     { return h.app.DataDir }
func (h *stubHostCtx) IsPluginEnabled(id string) bool      { return h.reg.IsEnabled(id) }
func (h *stubHostCtx) EmitEvent(ev stateplugins.SessionEvent) {
	h.reg.PublishEvent(ev)
}
func (h *stubHostCtx) RegisterAgentTool(agent.Tool) {}
func (h *stubHostCtx) RegisterAgentHook(agent.Hook) {}
func (h *stubHostCtx) RequestRepaint() {
	h.mu.Lock()
	h.repaints++
	h.mu.Unlock()
}
func (h *stubHostCtx) NotifyToast(text string, isError bool) {
	kind := ""
	if isError {
		kind = "error"
	}
	h.app.PushToast(ui.Toast{Title: text, Type: kind})
}
func (h *stubHostCtx) OpenSession(sessionID string, _ stateplugins.OpenSessionOptions) {
	h.mu.Lock()
	h.openedSess = append(h.openedSess, sessionID)
	h.mu.Unlock()
	if h.onOpenSession != nil {
		h.onOpenSession(sessionID)
	}
}

type startedTurn struct {
	sessionID string
	prompt    string
	modelID   string
}

type uiHarness struct {
	app        *state.App
	store      *session.Store
	reg        *stateplugins.Registry
	plugin     *Plugin
	hostCtx    *stubHostCtx
	clock      *fakeUIClock
	tickCh     chan time.Time
	lastTimer  *fakeUITimer
	alphaDir   string
	betaDir    string
	mu         sync.Mutex
	turns      []startedTurn
	openedSess []string
	openedRail []string
}

func newUIHarness(t *testing.T) *uiHarness {
	t.Helper()
	dir := t.TempDir()
	alphaDir := filepath.Join(dir, "proj-alpha")
	betaDir := filepath.Join(dir, "proj-beta")
	_ = os.MkdirAll(alphaDir, 0o755)
	_ = os.MkdirAll(betaDir, 0o755)

	sessStore, err := session.Open(context.Background(), filepath.Join(dir, "sessions.db"))
	if err != nil {
		t.Fatalf("open session store: %v", err)
	}
	t.Cleanup(func() { _ = sessStore.Close() })

	reg := stateplugins.NewRegistry()
	clk := &fakeUIClock{now: time.Date(2026, 5, 1, 8, 30, 0, 0, time.UTC)}
	tickCh := make(chan time.Time, 8)
	lifeCtx, lifeCancel := context.WithCancel(context.Background())
	t.Cleanup(lifeCancel)

	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dir, Store: sessStore})
	rt.LifeCtx = lifeCtx
	rt.Plugins = reg
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })

	a := &state.App{
		RT:      rt,
		DataDir: dir,
		Projects: []project.Project{
			{ID: "proj-alpha", Name: "Alpha", Path: alphaDir},
			{ID: "proj-beta", Name: "Beta", Path: betaDir},
		},
		Models: []state.ComposerModel{
			{Id: "m-main", Name: "Main Model", ModelID: "claude-sonnet"},
		},
		Views: map[string]*state.SessionView{},
	}
	a.Prefs.ReduceMotion = "on"

	h := &uiHarness{
		app:      a,
		store:    sessStore,
		reg:      reg,
		clock:    clk,
		tickCh:   tickCh,
		alphaDir: alphaDir,
		betaDir:  betaDir,
	}
	openSession := func(sid string) {
		h.mu.Lock()
		h.openedSess = append(h.openedSess, sid)
		h.mu.Unlock()
	}

	plg := New(a, &Host{
		OpenSession: openSession,
		StartTurn: func(view *state.SessionView, text string, _ []llm.Content, _ bool, model state.ComposerModel, _ ...llm.FileAttachment) {
			h.mu.Lock()
			h.turns = append(h.turns, startedTurn{sessionID: view.Id, prompt: text, modelID: model.Id})
			h.mu.Unlock()
		},
	})
	plg.schedOpts = domain.Options{
		Clock:  clk.Now,
		TickCh: tickCh,
		AfterFunc: func(d time.Duration, fn func()) domain.TimerStopper {
			tm := &fakeUITimer{delay: d, fn: fn}
			h.mu.Lock()
			h.lastTimer = tm
			h.mu.Unlock()
			return tm
		},
	}
	plg.onOpenRailPage = func(pageID string) {
		h.mu.Lock()
		h.openedRail = append(h.openedRail, pageID)
		h.mu.Unlock()
	}
	h.plugin = plg

	if err := reg.Register(plg); err != nil {
		t.Fatal(err)
	}
	if err := reg.ActivateAll(func(pid string) stateplugins.HostContext {
		h.hostCtx = &stubHostCtx{app: a, reg: reg, pluginID: pid, ctx: lifeCtx, onOpenSession: openSession}
		return h.hostCtx
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = reg.ShutdownAll(context.Background())
	})
	return h
}

func TestScheduledPageCreateInlineEditToggleRunAndDelete(t *testing.T) {
	h := newUIHarness(t)

	// 1. 校验 RailPages 元数据声明。
	pages := h.reg.RailPages(locales.In("zh-Hans"))
	if len(pages) != 1 || pages[0].ID != domain.RailPageID || pages[0].Title != "定时任务" || pages[0].Icon != icons.Clock || pages[0].BadgeCount != 0 {
		t.Fatalf("unexpected RailPages spec: %+v", pages)
	}

	tester := ui.NewTester(func(c *ui.Context) {
		pal := theme.Compute(false, ui.Hex("#339cff"), 0.6)
		pal.Reduced = true
		h.plugin.BuildRailPage(c, pal, locales.In("zh-Hans"), domain.RailPageID, 900, 720)
	}, 900, 720)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	// 2. 空态渲染与校验拦截。
	for _, want := range []string{"定时任务", "还没有定时任务", "新建定时任务"} {
		if !tester.HasText(want) {
			t.Fatalf("empty page missing %q in %q", want, tester.Texts())
		}
	}
	if err := tester.Click("新建定时任务"); err != nil {
		t.Fatalf("click new task failed: %v", err)
	}
	tester.Frame()
	if err := tester.Click("创建任务"); err != nil {
		t.Fatalf("click create with empty fields failed: %v", err)
	}
	tester.Frame()
	if !tester.HasText("请填写任务名称。") {
		t.Fatalf("expected inline name validation error, got %q", tester.Texts())
	}

	// 3. 填写名称、提示词并选择绑定项目 Beta 后创建任务。
	if err := tester.Click(zhText.NamePlaceholder); err != nil {
		t.Fatalf("focus name input failed: %v", err)
	}
	tester.Type("每日代码巡检")
	tester.Frame()
	if err := tester.Click(zhText.PromptPlaceholder); err != nil {
		t.Fatalf("focus prompt textarea failed: %v", err)
	}
	tester.Type("检查昨天的提交与失败测试")
	tester.Frame()
	if err := tester.Click(zhText.ProjectLabel); err != nil {
		t.Fatalf("open project selector failed: %v", err)
	}
	tester.Frame()
	if err := tester.Click("Beta"); err != nil {
		t.Fatalf("select project Beta failed: %v", err)
	}
	tester.Frame()
	if err := tester.Click("创建任务"); err != nil {
		t.Fatalf("click create task failed: %v", err)
	}
	tester.Frame()

	tasks := h.plugin.Store().List()
	if len(tasks) != 1 {
		t.Fatalf("expected 1 created task, got %d", len(tasks))
	}
	created := tasks[0]
	if created.Name != "每日代码巡检" || created.Prompt != "检查昨天的提交与失败测试" || created.ProjectID != "proj-beta" || created.CWD != h.betaDir || !created.Enabled {
		t.Fatalf("unexpected created task: %+v", created)
	}
	if _, err := os.Stat(domain.StorePath(h.app.DataDir)); err != nil {
		t.Fatalf("expected persisted tasks.json on disk: %v", err)
	}

	// 4. 卡片内联编辑：修改任务名点保存、切换为「每隔 N 分钟」并切换启用开关。
	if err := tester.Click(zhText.NamePlaceholder); err != nil {
		t.Fatalf("focus existing task name failed: %v", err)
	}
	tester.Type(" v2")
	tester.Frame()
	if !tester.HasText("保存") {
		t.Fatalf("expected save button after inline name edit, got %q", tester.Texts())
	}
	if err := tester.Click("保存"); err != nil {
		t.Fatalf("click save inline edit failed: %v", err)
	}
	tester.Frame()
	if renamed, _ := h.plugin.Store().Get(created.ID); renamed.Name != "每日代码巡检 v2" {
		t.Fatalf("expected inline edited name persisted, got %q", renamed.Name)
	}

	if err := tester.Click("每隔 N 分钟"); err != nil {
		t.Fatalf("switch schedule kind to interval failed: %v", err)
	}
	tester.Frame()
	afterKind, _ := h.plugin.Store().Get(created.ID)
	if afterKind.Kind != domain.ScheduleInterval || afterKind.IntervalMinutes != domain.DefaultIntervalMinutes {
		t.Fatalf("expected interval schedule persisted, got %+v", afterKind)
	}

	if err := tester.Click(zhText.EnabledLabel); err != nil {
		t.Fatalf("toggle switch off failed: %v", err)
	}
	tester.Frame()
	if got, _ := h.plugin.Store().Get(created.ID); got.Enabled {
		t.Fatal("expected task disabled after clicking switch")
	}
	if err := tester.Click(zhText.EnabledLabel); err != nil {
		t.Fatalf("toggle switch on failed: %v", err)
	}
	tester.Frame()

	// 5. 点击 ▶「立即运行一次」：开新顶层会话、记 CauseRuntime、调 Bus.StartTurn、并支持跳转上次会话。
	if err := tester.Click("立即运行一次"); err != nil {
		t.Fatalf("click run now failed: %v", err)
	}
	tester.Frame()

	if len(h.turns) != 1 || h.turns[0].prompt != "检查昨天的提交与失败测试" || h.turns[0].modelID != "m-main" {
		t.Fatalf("unexpected StartTurn calls: %+v", h.turns)
	}
	launchedSID := h.turns[0].sessionID
	sum, ok := h.app.FindSession(launchedSID)
	if !ok || sum.IsChild() || sum.ProjectID != "proj-beta" || sum.CWD != h.betaDir {
		t.Fatalf("expected new top-level session bound to proj-beta, got ok=%v sum=%+v", ok, sum)
	}
	cause, hasCause := h.app.RT.TurnCauses.Current(launchedSID)
	if !hasCause || cause.By != delivery.CauseRuntime || cause.PluginID != domain.PluginID {
		t.Fatalf("expected TurnCause=CauseRuntime, got has=%v cause=%+v", hasCause, cause)
	}
	if !tester.HasText("运行中") || !tester.HasText("查看上次会话") {
		t.Fatalf("card should show running badge and open-last-session button, got %q", tester.Texts())
	}

	if err := tester.Click("查看上次会话"); err != nil {
		t.Fatalf("click open last session failed: %v", err)
	}
	if len(h.openedSess) != 1 || h.openedSess[0] != launchedSID {
		t.Fatalf("expected OpenSession(%s), got %v", launchedSID, h.openedSess)
	}

	// 6. 轮次完成事件驱动状态变为已完成，随后点击删除按钮回到空态。
	h.reg.PublishEvent(stateplugins.SessionEvent{
		Kind:      stateplugins.EventTurnFinished,
		SessionID: launchedSID,
		Outcome:   "completed",
	})
	tester.Frame()
	if !tester.HasText("已完成") {
		t.Fatalf("expected done badge after EventTurnFinished, got %q", tester.Texts())
	}

	if err := tester.Click(zhText.DeleteTip); err != nil {
		t.Fatalf("click delete task failed: %v", err)
	}
	tester.Frame()
	if len(h.plugin.Store().List()) != 0 || !tester.HasText("还没有定时任务") {
		t.Fatalf("expected empty list after delete, tasks=%d texts=%q", len(h.plugin.Store().List()), tester.Texts())
	}
}

func TestScheduledAlertNotificationsCmdKAndSettings(t *testing.T) {
	h := newUIHarness(t)

	// 创建任务 1 并启动一次，随后通过 EventTurnFinished(failed) 产生未查看失败。
	t1, err := h.plugin.Store().Create(domain.Task{
		Name:            "夜间回归",
		Prompt:          "运行夜间测试",
		Enabled:         true,
		Kind:            domain.ScheduleDaily,
		DailyTime:       "02:00",
		IntervalMinutes: 60,
	})
	if err != nil {
		t.Fatal(err)
	}
	ran1, err := h.plugin.RunNow(context.Background(), t1.ID)
	if err != nil {
		t.Fatal(err)
	}
	h.reg.PublishEvent(stateplugins.SessionEvent{
		Kind:      stateplugins.EventTurnFinished,
		SessionID: ran1.LastSessionID,
		Outcome:   "failed",
		Metadata:  map[string]string{"error": "provider 503 overloaded"},
	})

	// 创建任务 2，在无可用模型时触发以产生无会话 ID 的启动失败。
	t2, err := h.plugin.Store().Create(domain.Task{
		Name:            "依赖检查",
		Prompt:          "检查过期依赖",
		Enabled:         true,
		Kind:            domain.ScheduleInterval,
		IntervalMinutes: 30,
	})
	if err != nil {
		t.Fatal(err)
	}
	savedModels := h.app.Models
	h.app.Models = nil
	if _, err := h.plugin.RunNow(context.Background(), t2.ID); err == nil {
		t.Fatal("expected launch failure without configured model")
	}
	h.app.Models = savedModels

	// 1. 校验 RailPages 角标与 NotificationItems 聚合。
	zh := locales.In("zh-Hans")
	en := locales.In("en")
	if pages := h.reg.RailPages(zh); len(pages) != 1 || pages[0].BadgeCount != 2 {
		t.Fatalf("expected RailPage BadgeCount=2, got %+v", pages)
	}
	notifs := h.reg.NotificationItems(theme.Compute(false, ui.Hex("#339cff"), 0.6), zh)
	if len(notifs) != 2 || !notifs[0].Unread || !notifs[1].Unread {
		t.Fatalf("expected 2 unread notification items, got %+v", notifs)
	}

	// 2. 渲染主输入框上方 ScheduledAlert（含子会话不渲染与亮暗主题切换），并验证点击「忽略」。
	dark := false
	isChild := false
	alertTester := ui.NewTester(func(c *ui.Context) {
		pal := theme.Compute(dark, ui.Hex("#339cff"), 0.6)
		pal.Reduced = true
		ui.Column(c.Key("alert-root")).Fill().Padding(12).Background(pal.Shell).Children(func() {
			h.reg.BuildComposerAbove(c, pal, zh, stateplugins.ComposerAboveReq{
				SessionID: "s-main",
				IsChild:   isChild,
			})
		})
	}, 720, 180)
	alertTester.SetLocale("zh-Hans")
	alertTester.Frame()

	for _, want := range []string{"定时任务运行失败", "查看", "忽略"} {
		if !alertTester.HasText(want) {
			t.Fatalf("ScheduledAlert missing %q in %q", want, alertTester.Texts())
		}
	}
	lightImg := alertTester.Image()
	dark = true
	alertTester.SetDark(true)
	alertTester.Frame()
	if lightImg.RGBAAt(4, 4) == alertTester.Image().RGBAAt(4, 4) {
		t.Fatal("expected dark mode background pixel to differ from light mode")
	}
	isChild = true
	alertTester.Frame()
	if alertTester.HasText("忽略") {
		t.Fatal("ScheduledAlert must not render in child sessions")
	}
	isChild = false
	alertTester.Frame()

	// 点击通知条目：有会话 ID 跳失败会话，无会话 ID 跳定时任务页。
	h.app.Overlays.NotifyMenuOpen = true
	for _, n := range notifs {
		n.OnClick(nil)
	}
	if h.app.Overlays.NotifyMenuOpen {
		t.Fatal("clicking notification item should close NotifyMenuOpen")
	}
	if h.plugin.UnseenFailureCount() != 0 {
		t.Fatalf("expected 0 unseen failures after clicking both notifications, got %d", h.plugin.UnseenFailureCount())
	}
	if len(h.openedSess) != 1 || h.openedSess[0] != ran1.LastSessionID {
		t.Fatalf("expected failed session opened from notification, got %v", h.openedSess)
	}
	if len(h.openedRail) != 1 || h.openedRail[0] != domain.RailPageID {
		t.Fatalf("expected scheduled rail page opened for launch failure notification, got %v", h.openedRail)
	}

	// 再次产生未看失败，测试 ScheduledAlert「查看」按钮跳失败会话并标已看，以及「忽略」按钮关闭提醒。
	h.reg.PublishEvent(stateplugins.SessionEvent{
		Kind:      stateplugins.EventTurnFinished,
		SessionID: ran1.LastSessionID,
		Outcome:   "failed",
		Metadata:  map[string]string{"error": "rate limited"},
	})
	alertTester.Frame()
	if !alertTester.HasText("夜间回归") || !alertTester.HasText("rate limited") {
		t.Fatalf("expected task name & error in alert, got %q", alertTester.Texts())
	}
	if err := alertTester.Click("查看"); err != nil {
		t.Fatalf("click view alert failed: %v", err)
	}
	alertTester.Frame()
	if h.plugin.UnseenFailureCount() != 0 || len(h.openedSess) != 2 || h.openedSess[1] != ran1.LastSessionID {
		t.Fatalf("view alert should mark seen and open failed session: unseen=%d opened=%v", h.plugin.UnseenFailureCount(), h.openedSess)
	}

	h.reg.PublishEvent(stateplugins.SessionEvent{
		Kind:      stateplugins.EventTurnFinished,
		SessionID: ran1.LastSessionID,
		Outcome:   "failed",
		Metadata:  map[string]string{"error": "second failure"},
	})
	alertTester.Frame()
	if err := alertTester.Click("忽略"); err != nil {
		t.Fatalf("click dismiss alert failed: %v", err)
	}
	alertTester.Frame()
	if h.plugin.UnseenFailureCount() != 0 || alertTester.HasText("忽略") {
		t.Fatalf("dismiss should clear unseen failure and hide alert, unseen=%d texts=%q", h.plugin.UnseenFailureCount(), alertTester.Texts())
	}

	// 3. 校验 Cmd+K（无斜杠命令、无全局快捷键）与设置页快捷打开。
	if len(h.reg.SlashCommands(zh)) != 0 || h.reg.HandleGlobalShortcut(nil, "s-main") {
		t.Fatal("scheduled plugin must not register slash commands or global shortcuts")
	}
	cmdkEN := h.reg.CmdKEntries("s-main", en)
	if len(cmdkEN) != 2 || cmdkEN[0].Title != "Scheduled Tasks" || cmdkEN[1].Title != "Check Scheduled Tasks Now" {
		t.Fatalf("unexpected EN Cmd+K entries: %+v", cmdkEN)
	}
	cmdkEN[0].Run(nil)
	cmdkEN[1].Run(nil)
	if len(h.openedRail) != 2 {
		t.Fatalf("Cmd+K open page should invoke OpenScheduledPage, got %v", h.openedRail)
	}
	if len(h.app.PendingToasts) == 0 {
		t.Fatal("Cmd+K check now should emit summary toast")
	}

	// 设置页统计、策略说明与「打开定时任务页」按钮。
	h.app.Settings.SettingsOpen = true
	settingsTester := ui.NewTester(func(c *ui.Context) {
		pal := theme.Compute(false, ui.Hex("#339cff"), 0.6)
		pal.Reduced = true
		ui.Column(c.Key("sched-set-root")).Fill().Padding(12).Background(pal.Shell).Children(func() {
			h.plugin.BuildSettingsBody(c, pal, zh)
		})
	}, 640, 260)
	settingsTester.SetLocale("zh-Hans")
	settingsTester.Frame()
	for _, want := range []string{"任务总数 2", "已启用 2", "未看失败 0", "调度与补跑策略", "打开定时任务页"} {
		if !settingsTester.HasText(want) {
			t.Fatalf("settings missing %q in %q", want, settingsTester.Texts())
		}
	}
	if err := settingsTester.Click("打开定时任务页"); err != nil {
		t.Fatalf("click settings open page failed: %v", err)
	}
	if h.app.Settings.SettingsOpen || len(h.openedRail) != 3 {
		t.Fatalf("settings quick open should close settings and open rail page: open=%v rail=%v", h.app.Settings.SettingsOpen, h.openedRail)
	}
}

func TestScheduledHotDisableDualThemesSessionDeleteAndRace(t *testing.T) {
	h := newUIHarness(t)

	task, err := h.plugin.Store().Create(domain.Task{
		Name:      "晨报任务",
		Prompt:    "整理当日待办",
		Enabled:   true,
		Kind:      domain.ScheduleDaily,
		DailyTime: "09:00",
	})
	if err != nil {
		t.Fatal(err)
	}
	ran, err := h.plugin.RunNow(context.Background(), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	// 会话失败后进入页面，应自动清除未查看失败角标但保留失败详情。
	h.reg.PublishEvent(stateplugins.SessionEvent{
		Kind:      stateplugins.EventTurnFinished,
		SessionID: ran.LastSessionID,
		Outcome:   "failed",
		Metadata:  map[string]string{"error": "disk full"},
	})
	if h.plugin.UnseenFailureCount() != 1 {
		t.Fatalf("expected 1 unseen failure before entering page, got %d", h.plugin.UnseenFailureCount())
	}

	// 明暗双主题 + 中英文渲染定时任务页。
	dark := false
	loc := "zh-Hans"
	tester := ui.NewTester(func(c *ui.Context) {
		pal := theme.Compute(dark, ui.Hex("#339cff"), 0.6)
		pal.Reduced = true
		h.plugin.BuildRailPage(c, pal, locales.In(loc), domain.RailPageID, 900, 620)
	}, 900, 620)
	tester.SetLocale(loc)
	tester.Frame()

	if h.plugin.UnseenFailureCount() != 0 {
		t.Fatalf("entering scheduled page must mark unseen failures as seen, got %d", h.plugin.UnseenFailureCount())
	}
	if !tester.HasText("运行失败") || !tester.HasText("disk full") {
		t.Fatalf("page card should still display failed badge & error text: %q", tester.Texts())
	}

	lightImg := tester.Image()
	dark = true
	loc = "en"
	tester.SetDark(true)
	tester.SetLocale("en")
	tester.Frame()
	if lightImg.RGBAAt(4, 4) == tester.Image().RGBAAt(4, 4) {
		t.Fatal("scheduled page dark theme background must differ from light theme")
	}
	if !tester.HasText("Scheduled") || !tester.HasText("New Scheduled Task") {
		t.Fatalf("English scheduled page missing labels: %q", tester.Texts())
	}

	// 会话删除事件应清理失效 LastSessionID。
	h.reg.PublishEvent(stateplugins.SessionEvent{
		Kind:      stateplugins.EventSessionDeleted,
		SessionID: ran.LastSessionID,
		Deleted:   true,
	})
	if afterDel, _ := h.plugin.Store().Get(task.ID); afterDel.LastSessionID != "" {
		t.Fatalf("EventSessionDeleted should clear LastSessionID, got %q", afterDel.LastSessionID)
	}

	// 热停用：调度器完全停止且定时器已回收，全部扩展槽贡献清零。
	oldSched := h.plugin.Scheduler()
	h.mu.Lock()
	oldTimer := h.lastTimer
	h.mu.Unlock()
	if oldSched == nil || !oldSched.IsRunning() {
		t.Fatal("expected scheduler running before hot disable")
	}
	if err := h.reg.SetEnabled(domain.PluginID, false, nil); err != nil {
		t.Fatalf("hot disable failed: %v", err)
	}
	if h.plugin.Scheduler() != nil || oldSched.IsRunning() {
		t.Fatal("hot disable must stop scheduler cleanly")
	}
	if oldTimer == nil || !oldTimer.Stopped() {
		t.Fatal("hot disable must stop startup catchup timer")
	}
	if len(h.reg.RailPages(locales.In("zh-Hans"))) != 0 || len(h.reg.CmdKEntries("", locales.In("zh-Hans"))) != 0 || len(h.reg.NotificationItems(theme.Palette{}, locales.In("zh-Hans"))) != 0 {
		t.Fatal("disabled plugin must not expose rail pages, Cmd+K, or notifications")
	}

	// 重新热启用：从磁盘恢复任务并重启调度器。
	if err := h.reg.SetEnabled(domain.PluginID, true, func(pid string) stateplugins.HostContext {
		return &stubHostCtx{app: h.app, reg: h.reg, pluginID: pid, ctx: h.app.RT.LifeCtx}
	}); err != nil {
		t.Fatalf("re-enable failed: %v", err)
	}
	if h.plugin.Scheduler() == nil || !h.plugin.Scheduler().IsRunning() {
		t.Fatal("re-enabled plugin must restart scheduler")
	}
	if len(h.plugin.Store().List()) != 1 {
		t.Fatalf("re-enabled plugin must restore persisted tasks, got %d", len(h.plugin.Store().List()))
	}

	// 并发安全验证（-race）。
	var wg sync.WaitGroup
	zh := locales.In("zh-Hans")
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				_ = h.plugin.RailPages(zh)
				_ = h.plugin.NotificationItems(theme.Palette{}, zh)
				_ = h.plugin.CmdKEntries("s1", zh)
				_ = h.plugin.UnseenFailureCount()
				h.plugin.OnSessionEvent(stateplugins.SessionEvent{Kind: stateplugins.EventTurnFinished, SessionID: "s-none", Outcome: "completed"})
			}
		}()
	}
	wg.Wait()
}

func TestOverlapGuardSubagentsBgJobsAndWaitingApprovalBadge(t *testing.T) {
	h := newUIHarness(t)
	st := h.plugin.Store()
	task, err := st.Create(domain.Task{
		Name:            "巡检任务",
		Prompt:          "检查回归",
		Kind:            domain.ScheduleInterval,
		IntervalMinutes: 15,
		Enabled:         true,
	})
	if err != nil {
		t.Fatal(err)
	}
	runRes, err := h.plugin.RunNow(context.Background(), task.ID)
	if err != nil {
		t.Fatalf("initial RunNow failed: %v", err)
	}
	sid := runRes.LastSessionID
	h.plugin.OnSessionEvent(stateplugins.SessionEvent{Kind: stateplugins.EventTurnFinished, SessionID: sid, Outcome: "completed"})

	host := schedHost{p: h.plugin}
	if host.IsSessionRunning(context.Background(), sid) {
		t.Fatal("idle session should not be considered running")
	}

	// 1. 未结束的子智能体（ChildTasks queued/running）阻塞叠跑。
	h.app.RT.ChildTasks.Enqueue(delivery.ChildTask{
		ID: "ct-sub-1", ParentID: sid, ChildID: "sub-child-1", Title: "后台审阅", Status: delivery.ChildTaskRunning,
	})
	if !host.IsSessionRunning(context.Background(), sid) {
		t.Fatal("active subagent task must mark parent session running for overlap guard")
	}
	h.app.RT.ChildTasks.Complete("ct-sub-1")
	if host.IsSessionRunning(context.Background(), sid) {
		t.Fatal("completed subagent task should release overlap guard")
	}

	// 2. 运行中的一次性后台命令阻塞叠跑；monitor、dev server 与 schedule_wakeup 不阻塞。
	bgMgr := bgjobs.NewManager(scratch.NewManager(t.TempDir()), nil, nil)
	t.Cleanup(func() { bgMgr.CloseAll() })
	h.app.RT.BgJobs = bgMgr

	// 2a. schedule_wakeup 唤醒定时器不阻塞。
	wMgr := wakeups.NewManager(nil, nil)
	t.Cleanup(func() { wMgr.Close() })
	h.app.RT.Wakeups = wMgr
	_, _, _ = wMgr.ScheduleWakeup(sid, "wc-1", 3600, "check status", "poll")
	if host.IsSessionRunning(context.Background(), sid) {
		t.Fatal("schedule_wakeup must NOT block scheduled overlap guard")
	}

	// 2b. monitor 任务（KindMonitor / Standing）不阻塞。
	monJob, err := bgMgr.Launch(bgjobs.LaunchRequest{
		SessionID: sid,
		Kind:      bgjobs.KindMonitor,
		Command:   "sleep 5",
		CWD:       t.TempDir(),
	})
	if err != nil {
		t.Fatalf("launch monitor job: %v", err)
	}
	if host.IsSessionRunning(context.Background(), sid) {
		t.Fatal("monitor background job must NOT block scheduled overlap guard")
	}
	_ = bgMgr.Kill(monJob.ID, true)

	// 2c. 一次性后台命令（KindCommand）运行中必须阻塞叠跑，结束后放行。
	cmdJob, err := bgMgr.Launch(bgjobs.LaunchRequest{
		SessionID: sid,
		Kind:      bgjobs.KindCommand,
		Command:   "sleep 5",
		CWD:       t.TempDir(),
	})
	if err != nil {
		t.Fatalf("launch one-shot command job: %v", err)
	}
	if !host.IsSessionRunning(context.Background(), sid) {
		t.Fatal("running one-shot background command must block scheduled overlap guard")
	}
	_ = bgMgr.Kill(cmdJob.ID, true)
	deadline := time.Now().Add(3 * time.Second)
	for host.IsSessionRunning(context.Background(), sid) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if host.IsSessionRunning(context.Background(), sid) {
		t.Fatal("stopped one-shot command should release overlap guard")
	}

	// 3. 卡片「等待你的批准」状态识别与徽标展示（覆盖审批请求与 ask_user 问答请求）。
	h.app.Overlays.Approvals = append(h.app.Overlays.Approvals, &state.PendingApproval{
		Req:      agent.ApprovalRequest{SessionID: sid, ToolName: "ask_user", Title: "请确认发布环境"},
		HumanReq: &workflow.HumanRequest{SessionID: sid},
	})
	tester := ui.NewTester(func(c *ui.Context) {
		pal := theme.Compute(false, theme.AccentBlue, 0.6)
		pal.Reduced = true
		h.plugin.BuildRailPage(c, pal, locales.In("zh-Hans"), domain.RailPageID, 760, 640)
	}, 760, 640)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	if !tester.HasText("等待你的批准") {
		t.Fatalf("scheduled card must display waiting-for-approval badge, texts=%q", tester.Texts())
	}
}

func TestScheduledDeactivateDuringIsSessionRunningNoDeadlock(t *testing.T) {
	h := newUIHarness(t)
	uiCh := make(chan func(), 8)
	h.app.RT.BindDispatch(func(fn func()) { uiCh <- fn })

	// 取出当前激活的调度器上下文，构造与生产一致的 schedHost 并让后台协程卡在 IsSessionRunning 的 UI 查询上。
	runCtx := h.plugin.activeRunCtx()
	host := schedHost{p: h.plugin, runCtx: runCtx}

	resCh := make(chan bool, 1)
	go func() {
		resCh <- host.IsSessionRunning(nil, "sess-deadlock-check")
	}()

	// 等待查询闭包确实已投递至 UI 队列，再在模拟 UI 主线程中直接调用 Deactivate（此时 UI 不消费队列）。
	select {
	case <-uiCh:
	case <-time.After(2 * time.Second):
		t.Fatal("IsSessionRunning 未将查询闭包投递到 UI 队列")
	}

	deactDone := make(chan error, 1)
	go func() {
		deactDone <- h.plugin.Deactivate(context.Background())
	}()

	select {
	case err := <-deactDone:
		if err != nil {
			t.Fatalf("Deactivate failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Deactivate 与后台 IsSessionRunning 发生互等死锁")
	}
	select {
	case running := <-resCh:
		if running {
			t.Fatal("Deactivate 取消后 IsSessionRunning 应返回 false")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Deactivate 取消后 IsSessionRunning 未及时解除阻塞")
	}
}
