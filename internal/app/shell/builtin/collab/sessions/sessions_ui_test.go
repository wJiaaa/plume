// sessions_ui_test.go 使用 ui.NewTester 无头真渲染与 -race 验证 SentRow 五态渲染/展开/跳转/分屏切焦、设置页、Cmd+K、事件结清、热停用退场与亮暗双主题。
package sessions

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	sessionsdomain "plume/internal/plugin/builtin/collab/sessions"
	"plume/internal/ui/tokens/theme"
)

func assertCleanReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("存在未追踪信号读取 Untracked=%v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("存在视图/绑定内写信号 OwnedWrites=%v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("存在静态无依赖副作用 StaticEffects=%v", se)
	}
}

type mockHostContext struct {
	mu         sync.Mutex
	pluginID   string
	openedIDs  []string
	openedOpts []stateplugins.OpenSessionOptions
	toasts     []string
	repaints   atomic.Int32
	onOpen     func(sessionID string, opts stateplugins.OpenSessionOptions)
	reg        *stateplugins.Registry
}

func (h *mockHostContext) Context() context.Context            { return context.Background() }
func (h *mockHostContext) PluginID() string                    { return h.pluginID }
func (h *mockHostContext) Prefs() stateplugins.PluginPrefStore { return nil }
func (h *mockHostContext) DataDir() string                     { return "" }
func (h *mockHostContext) IsPluginEnabled(id string) bool      { return h.reg.IsEnabled(id) }
func (h *mockHostContext) OpenSession(sessionID string, opts stateplugins.OpenSessionOptions) {
	h.mu.Lock()
	h.openedIDs = append(h.openedIDs, sessionID)
	h.openedOpts = append(h.openedOpts, opts)
	cb := h.onOpen
	h.mu.Unlock()
	if cb != nil {
		cb(sessionID, opts)
	}
}
func (h *mockHostContext) EmitEvent(ev stateplugins.SessionEvent) { h.reg.PublishEvent(ev) }
func (h *mockHostContext) NotifyToast(text string, _ bool) {
	h.mu.Lock()
	h.toasts = append(h.toasts, text)
	h.mu.Unlock()
}
func (h *mockHostContext) RequestRepaint()              { h.repaints.Add(1) }
func (h *mockHostContext) RegisterAgentTool(agent.Tool) {}
func (h *mockHostContext) RegisterAgentHook(agent.Hook) {}

func (h *mockHostContext) snapshotOpened() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.openedIDs...)
}

func (h *mockHostContext) snapshotToasts() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.toasts...)
}

type uiTestHarness struct {
	app    *state.App
	reg    *stateplugins.Registry
	plugin *Plugin
	host   *mockHostContext
}

func newUITestHarness(t *testing.T) *uiTestHarness {
	t.Helper()
	reg := stateplugins.NewRegistry()
	a := &state.App{
		CurrentID: "s-main",
		Sessions: []session.Summary{
			{ID: "s-main", Title: "主开发会话", ProjectID: "proj-1", CreatedAt: 100},
			{
				ID:        "s-worker",
				Title:     "后台联调",
				ProjectID: "proj-1",
				SpawnedFromMeta: &session.SpawnedFromInfo{
					SessionID:  "s-main",
					ToolCallID: "tc-spawn-1",
					Name:       "worker-1",
					ReportBack: true,
				},
				CreatedAt: 200,
			},
			{ID: "s-child", Title: "子智能体", ProjectID: "proj-1", ParentSessionID: "s-main", Owner: "subagents", CreatedAt: 220},
			{ID: "s-arch", Title: "已归档会话", ProjectID: "proj-1", Archived: true, CreatedAt: 240},
		},
		Views: map[string]*state.SessionView{
			"s-main":   {Id: "s-main"},
			"s-worker": {Id: "s-worker"},
		},
		RT: func() *state.Runtime {
			rt := state.NewRuntime(state.RuntimeOptions{DataDir: t.TempDir()})
			rt.Ext.Plugins = reg
			t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
			return rt
		}(),
	}
	a.Prefs.ReduceMotion = "on"

	plg := New(a, nil)
	if err := reg.Register(plg); err != nil {
		t.Fatalf("register plugin failed: %v", err)
	}
	host := &mockHostContext{pluginID: sessionsdomain.PluginID, reg: reg}
	if err := reg.ActivateAll(func(string) stateplugins.HostContext { return host }); err != nil {
		t.Fatalf("activate plugin failed: %v", err)
	}
	t.Cleanup(func() {
		_ = reg.ShutdownAll(context.Background())
		if a.RT.Collab.Hub() != nil {
			a.RT.Collab.Hub().Close()
		}
	})
	return &uiTestHarness{app: a, reg: reg, plugin: plg, host: host}
}

func TestSentRowFiveStatesJumpSplitFocusAndThemes(t *testing.T) {
	h := newUITestHarness(t)
	ledger := h.app.RT.Collab.Ledger()

	// 模拟双分屏：左屏 s-main（当前焦点），右屏 s-worker（另一屏）。
	mgr := h.app.EnsurePanes()
	mgr.Primary.SessionID = "s-main"
	mgr.OpenSecondary("s-worker")
	mgr.SetActive(pane.PrimaryID)
	h.app.CurrentID = "s-main"

	// 宿主 OpenSession 行为：双分屏中目标在另一屏时原地切焦不破坏分屏。
	h.host.onOpen = func(targetID string, _ stateplugins.OpenSessionOptions) {
		if h.app.Composer.Panes.IsSplit() {
			if other := h.app.Composer.Panes.PaneForSession(targetID); other != nil {
				h.app.Composer.Panes.SetActive(other.ID)
				h.app.CurrentID = targetID
			}
		}
	}

	letter := delivery.PeerLetter{
		ID:            "let-ui-5state",
		FromSessionID: "s-main",
		FromLabel:     "主开发会话",
		ToSessionID:   "s-worker",
		Text:          "请核对数据库索引与迁移版本",
	}
	ledger.Record(letter, delivery.LetterQueued)

	detRaw, _ := json.Marshal(sessionsdomain.SendMessageDetails{
		LetterID:    letter.ID,
		FromSession: "s-main",
		ToSession:   "s-worker",
		ToLabel:     "worker-1",
		ToName:      "worker-1",
		Preview:     "请核对数据库索引与迁移版本",
		Fate:        delivery.LetterQueued,
	})
	req := stateplugins.ToolCardReq{
		PaneID:    pane.PrimaryID,
		SessionID: "s-main",
		CallID:    "call-send-1",
		ToolName:  sessionsdomain.ToolSendMessage,
		Input:     json.RawMessage(`{"to":"worker-1","message":"请核对数据库索引与迁移版本"}`),
		Details:   detRaw,
		Done:      true,
	}

	if !h.plugin.MatchToolCard(req) {
		t.Fatal("MatchToolCard must match send_message while enabled")
	}
	if h.plugin.MatchToolCard(stateplugins.ToolCardReq{ToolName: sessionsdomain.ToolListSessions}) {
		t.Fatal("MatchToolCard must not claim list_sessions")
	}

	darkSig := ui.NewSignal(false)
	locSig := ui.NewSignal("zh-Hans")
	reqSig := ui.NewSignal(&req)

	tester := ui.NewTester(func() {
		ui.Dynamic(func() {
			pal := theme.Compute(darkSig.Get(), s.Hex("#339cff"), 0.6)
			pal.Reduced = true
			m := locales.In(locSig.Get())
			cur := *reqSig.Get()
			ui.Box().Key("sent-row-root").Style(
				s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Background(pal.Shell),
			).Children(func() {
				h.plugin.BuildToolCard(m, cur)
			})
		})
	}, 640, 260)
	tester.SetLocale("zh-Hans")

	// 1. 排队中（queued）
	tester.Frame()
	if !tester.HasText("发给 worker-1") || !tester.HasText("排队中") {
		t.Fatalf("expected queued SentRow, got=%q", tester.Texts())
	}

	// 2. 等对方开口（held）+ 点击展开查看正文与暂存原因（仅依赖 Signal 原地刷新，不重建顶层树）
	ledger.SetFate(letter.ID, delivery.LetterHeld, "session_stopped")
	tester.Frame()
	if !tester.HasText("等对方开口") {
		t.Fatalf("expected held state '等对方开口', got=%q", tester.Texts())
	}
	if err := tester.Click("发给 worker-1"); err != nil {
		t.Fatalf("click SentRow toggle failed: %v", err)
	}
	tester.Frame()
	if !tester.HasText("对方会话已停止") {
		t.Fatalf("expanded SentRow must show held reason, got=%q", tester.Texts())
	}

	// 3. 已送达（read）
	ledger.SetFate(letter.ID, delivery.LetterRead, "")
	tester.Frame()
	if !tester.HasText("已送达") {
		t.Fatalf("expected delivered state '已送达', got=%q", tester.Texts())
	}

	// 4. 已回复（经 reportBack 会话轮次收尾事件自动触发 MarkReplied）
	h.plugin.OnSessionEvent(stateplugins.SessionEvent{
		Kind:      stateplugins.EventTurnFinished,
		SessionID: "s-worker",
		TurnID:    "turn-worker-1",
		Outcome:   "completed",
	})
	tester.Frame()
	if !tester.HasText("已回复") {
		t.Fatalf("expected replied state '已回复' after reportBack turn finish, got=%q", tester.Texts())
	}

	// 5. 未送达（closed / error）
	ledger.SetFate(letter.ID, delivery.LetterClosed, "session_archived")
	tester.Frame()
	if !tester.HasText("未送达") {
		t.Fatalf("expected undelivered state '未送达', got=%q", tester.Texts())
	}

	// 6. 点击行尾 ArrowUpRight 跳转目标会话 -> 触发 OpenSession 并在双分屏原地切焦至右屏 s-worker
	if err := tester.Click("前往目标会话"); err != nil {
		t.Fatalf("click ArrowUpRight jump button failed: %v", err)
	}
	tester.Frame()
	opened := h.host.snapshotOpened()
	if len(opened) != 1 || opened[0] != "s-worker" {
		t.Fatalf("expected OpenSession(s-worker), got=%v", opened)
	}
	if !h.app.Composer.Panes.IsSplit() || h.app.Composer.Panes.ActiveID != pane.SecondaryID || h.app.CurrentID != "s-worker" {
		t.Fatalf("split view must focus Secondary pane in-place without closing split: split=%v active=%q cur=%q",
			h.app.Composer.Panes.IsSplit(), h.app.Composer.Panes.ActiveID, h.app.CurrentID)
	}

	// 7. 切暗色主题与英文文案双验证（无 panic 且浅暗色背景像素明显变化）
	lightBg := tester.Image().RGBAAt(4, 4)
	darkSig.Set(true)
	locSig.Set("en")
	tester.SetDark(true)
	tester.SetLocale("en")
	tester.Frame()
	tester.Frame()
	darkBg := tester.Image().RGBAAt(4, 4)
	if lightBg == darkBg {
		t.Fatalf("expected light vs dark theme pixel contrast: light=%v dark=%v", lightBg, darkBg)
	}
	if !tester.HasText("Sent to worker-1") || !tester.HasText("Undelivered") {
		t.Fatalf("expected English SentRow texts, got=%q", tester.Texts())
	}

	// 8. 无账本记录但工具报错时也显示未送达。
	errReq := stateplugins.ToolCardReq{
		CallID:   "call-send-err",
		ToolName: sessionsdomain.ToolSendMessage,
		Input:    json.RawMessage(`{"to":"worker-1","message":"bad"}`),
		Result:   "rate limit exceeded",
		IsError:  true,
		Done:     true,
	}
	reqSig.Set(&errReq)
	tester.Frame()
	if !tester.HasText("Undelivered") {
		t.Fatalf("error tool call must render Undelivered, got=%q", tester.Texts())
	}
	assertCleanReactive(t, tester)
}

func TestSettingsPanelCmdKDeactivateAndLifecycleEvents(t *testing.T) {
	h := newUITestHarness(t)
	ledger := h.app.RT.Collab.Ledger()
	pacer := h.app.RT.Collab.PeerPacer

	// 验证 Manifest 与 AgentContributor 工具隔离策略。
	mf := h.plugin.Manifest()
	if mf.ID != sessionsdomain.PluginID || mf.Category != stateplugins.CategoryCollaboration || !mf.DefaultEnabled || !mf.CanDisable {
		t.Fatalf("unexpected manifest: %+v", mf)
	}
	if mf.DisplayName(locales.In("zh-Hans")) != "会话互通" || mf.DisplayName(locales.In("en")) != "Session Messaging" {
		t.Fatalf("unexpected bilingual manifest names: zh=%q en=%q",
			mf.DisplayName(locales.In("zh-Hans")), mf.DisplayName(locales.In("en")))
	}
	if len(h.plugin.AgentTools()) != 3 || len(h.plugin.AgentHooks()) != 1 {
		t.Fatalf("expected 3 tools and 1 hook, got tools=%d hooks=%d", len(h.plugin.AgentTools()), len(h.plugin.AgentHooks()))
	}
	if !h.plugin.AllowToolForSession("s-main", sessionsdomain.ToolSendMessage) {
		t.Fatal("top-level session must be allowed to use send_message")
	}
	if h.plugin.AllowToolForSession("s-child", sessionsdomain.ToolSendMessage) {
		t.Fatal("child session must be denied send_message")
	}
	if h.plugin.AllowToolForSession("s-arch", sessionsdomain.ToolListSessions) {
		t.Fatal("archived session must be denied list_sessions")
	}
	if !h.plugin.AllowToolForSession("s-child", "read") {
		t.Fatal("AllowToolForSession must NOT block unrelated core tools")
	}

	// 写入 5 态回执与 1 条限流配对记录用于设置页与 Cmd+K 统计。
	ledger.Record(delivery.PeerLetter{ID: "r1", FromSessionID: "s-main", ToSessionID: "s-worker", Text: "m1"}, delivery.LetterQueued)
	ledger.Record(delivery.PeerLetter{ID: "r2", FromSessionID: "s-main", ToSessionID: "s-worker", Text: "m2"}, delivery.LetterHeld)
	ledger.Record(delivery.PeerLetter{ID: "r3", FromSessionID: "s-main", ToSessionID: "s-worker", Text: "m3"}, delivery.LetterRead)
	ledger.Record(delivery.PeerLetter{ID: "r4", FromSessionID: "s-main", ToSessionID: "s-worker", Text: "m4"}, delivery.LetterReplied)
	ledger.Record(delivery.PeerLetter{ID: "r5", FromSessionID: "s-main", ToSessionID: "s-worker", Text: "m5"}, delivery.LetterClosed)
	pacer.Commit("s-main", "s-worker", "m1")

	// 1. 渲染设置页（中/英 + 亮/暗双主题）
	darkSig := ui.NewSignal(false)
	locSig := ui.NewSignal("zh-Hans")
	settingsTester := ui.NewTester(func() {
		ui.Dynamic(func() {
			pal := theme.Compute(darkSig.Get(), s.Hex("#339cff"), 0.6)
			pal.Reduced = true
			ui.Box().Key("settings-root").Style(
				s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Background(pal.Shell),
			).Children(func() {
				h.plugin.BuildSettingsBody(locales.In(locSig.Get()))
			})
		})
	}, 680, 420)
	settingsTester.SetLocale("zh-Hans")
	settingsTester.Frame()

	for _, want := range []string{
		"活跃回执统计",
		"回执 5 / 500",
		"限流会话对 1 / 256",
		"排队中 1",
		"等对方开口 1",
		"已送达 1",
		"已回复 1",
		"未送达 1",
		"可见性隔离规则",
		"限流与防循环护栏",
		"20,000",
		"30s",
		"12,000",
	} {
		if !settingsTester.HasText(want) {
			t.Fatalf("settings page missing %q in %q", want, settingsTester.Texts())
		}
	}

	darkSig.Set(true)
	locSig.Set("en")
	settingsTester.SetDark(true)
	settingsTester.SetLocale("en")
	settingsTester.Frame()
	for _, want := range []string{"Active Receipt Statistics", "Receipts 5 / 500", "Visibility Isolation Rules", "Rate Limits & Safety Guardrails"} {
		if !settingsTester.HasText(want) {
			t.Fatalf("English dark settings page missing %q in %q", want, settingsTester.Texts())
		}
	}
	assertCleanReactive(t, settingsTester)

	// 2. Cmd+K 命令执行并输出互通状态摘要 Toast。
	entries := h.plugin.CmdKEntries("s-main", locales.In("zh-Hans"))
	if len(entries) != 1 || entries[0].ID != "sessions-inspect-status" {
		t.Fatalf("unexpected CmdKEntries: %+v", entries)
	}
	entries[0].Run()
	toasts := h.host.snapshotToasts()
	if len(toasts) == 0 || !strings.Contains(toasts[0], "可见 1 个同级会话") || !strings.Contains(toasts[0], "同源关联 1 个") {
		t.Fatalf("unexpected CmdK inspect toast: %v", toasts)
	}

	// 3. 删除/归档事件清理状态：未读来信结清为 LetterClosed，删除同步清理 PeerPacer。
	h.plugin.OnSessionEvent(stateplugins.SessionEvent{
		Kind:      stateplugins.EventSessionArchived,
		SessionID: "s-worker",
		Archived:  true,
	})
	if r1, _ := ledger.Get("r1"); r1.Fate != delivery.LetterClosed {
		t.Fatalf("archive event must close queued letter r1, got=%+v", r1)
	}
	if r2, _ := ledger.Get("r2"); r2.Fate != delivery.LetterClosed {
		t.Fatalf("archive event must close held letter r2, got=%+v", r2)
	}
	h.plugin.OnSessionEvent(stateplugins.SessionEvent{
		Kind:      stateplugins.EventSessionDeleted,
		SessionID: "s-worker",
		Deleted:   true,
	})
	if pacer.PairCount() != 0 {
		t.Fatalf("delete event must clear PeerPacer pairs, got=%d", pacer.PairCount())
	}

	// 4. 热停用优雅退场与重新热启用恢复。
	if err := h.reg.SetEnabled(sessionsdomain.PluginID, false, nil); err != nil {
		t.Fatalf("hot disable failed: %v", err)
	}
	if h.plugin.MatchToolCard(stateplugins.ToolCardReq{ToolName: sessionsdomain.ToolSendMessage}) {
		t.Fatal("MatchToolCard must return false after hot deactivation")
	}
	if got := h.plugin.CmdKEntries("s-main", locales.In("zh-Hans")); len(got) != 0 {
		t.Fatalf("CmdKEntries must be empty after deactivation, got=%+v", got)
	}
	if h.plugin.AllowToolForSession("s-main", sessionsdomain.ToolSendMessage) {
		t.Fatal("AllowToolForSession must deny plugin tools after deactivation")
	}

	// 停用后账本变更不应再触发旧宿主重绘。
	beforeRepaint := h.host.repaints.Load()
	ledger.Record(delivery.PeerLetter{ID: "r-after-off", FromSessionID: "s-main", ToSessionID: "s-worker", Text: "x"}, delivery.LetterQueued)
	if h.host.repaints.Load() != beforeRepaint {
		t.Fatal("deactivated plugin must detach ledger callback and stop requesting repaints")
	}

	// 重新热启用后恢复全部扩展点。
	if err := h.reg.SetEnabled(sessionsdomain.PluginID, true, func(string) stateplugins.HostContext { return h.host }); err != nil {
		t.Fatalf("hot re-enable failed: %v", err)
	}
	if !h.plugin.MatchToolCard(stateplugins.ToolCardReq{ToolName: sessionsdomain.ToolSendMessage}) {
		t.Fatal("MatchToolCard must recover after re-enable")
	}
}

func TestPluginConcurrentEventsAndStatsRace(t *testing.T) {
	h := newUITestHarness(t)
	ledger := h.app.RT.Collab.Ledger()

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		gid := g
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 10; i++ {
				id := fmt.Sprintf("race-%d-%d", gid, i)
				ledger.Record(delivery.PeerLetter{
					ID:            id,
					FromSessionID: "s-main",
					ToSessionID:   "s-worker",
					Text:          "concurrent ping",
				}, delivery.LetterQueued)
				h.plugin.OnSessionEvent(stateplugins.SessionEvent{
					Kind:      stateplugins.EventTurnStarted,
					SessionID: "s-worker",
				})
				h.plugin.OnSessionEvent(stateplugins.SessionEvent{
					Kind:      stateplugins.EventTurnFinished,
					SessionID: "s-worker",
					Outcome:   "completed",
				})
				_ = h.plugin.ReceiptStats()
				_ = h.plugin.AllowToolForSession("s-main", sessionsdomain.ToolSendMessage)
			}
		}()
	}
	wg.Wait()
}
