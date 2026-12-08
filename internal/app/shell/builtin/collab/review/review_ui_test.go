// review_ui_test.go 使用 ui.NewTester 无头真渲染与 -race 验证 /review 触发、ReviewBriefCard 预览回调、设置页力度持久化、热停用退场与明暗双主题。
package review

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/commands"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	prefstore "plume/internal/infra/storage/prefs"
	reviewdomain "plume/internal/plugin/builtin/collab/review"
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

type stubDelegateTool struct {
	name string
}

func (s stubDelegateTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{Name: s.name, Description: "delegate stub"}
}
func (s stubDelegateTool) ReadOnly() bool { return false }
func (s stubDelegateTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: s.name, Kind: reviewdomain.DelegateToolKind, Plugin: "plume.subagents", Builtin: true}
}
func (s stubDelegateTool) Execute(_ context.Context, _ *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
	return agent.ToolOutput{Content: "ok"}
}

type testPrefStore struct {
	app      *state.App
	pluginID string
	mu       sync.Mutex
}

func (s *testPrefStore) Load(dst any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.app.Prefs.LoadPluginSettings(s.pluginID, dst)
}

func (s *testPrefStore) Save(src any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.app.Prefs.SavePluginSettings(s.pluginID, src); err != nil {
		return err
	}
	if s.app.RT.PrefsWriter != nil {
		s.app.SavePreferences()
	}
	return nil
}

type testHostCtx struct {
	app      *state.App
	reg      *stateplugins.Registry
	pluginID string
	prefs    *testPrefStore
	repaints int
	mu       sync.Mutex
}

func (h *testHostCtx) Context() context.Context            { return context.Background() }
func (h *testHostCtx) PluginID() string                    { return h.pluginID }
func (h *testHostCtx) Prefs() stateplugins.PluginPrefStore { return h.prefs }
func (h *testHostCtx) DataDir() string                     { return h.app.DataDir }
func (h *testHostCtx) IsPluginEnabled(id string) bool      { return h.reg.IsEnabled(id) }
func (h *testHostCtx) OpenSession(string, stateplugins.OpenSessionOptions) {
}
func (h *testHostCtx) EmitEvent(ev stateplugins.SessionEvent) { h.reg.PublishEvent(ev) }
func (h *testHostCtx) NotifyToast(text string, isError bool) {
	kind := ""
	if isError {
		kind = "error"
	}
	h.app.PushToast(ui.Toast{Title: text, Type: kind})
}
func (h *testHostCtx) RequestRepaint() {
	h.mu.Lock()
	h.repaints++
	h.mu.Unlock()
}
func (h *testHostCtx) RegisterAgentTool(t agent.Tool) {
	if h.app.RT.Agent != nil && h.app.RT.Agent.Registry() != nil {
		h.app.RT.Agent.Registry().RegisterPluginTool(h.pluginID, t)
	}
}
func (h *testHostCtx) RegisterAgentHook(hk agent.Hook) {
	if h.app.RT.Agent != nil && h.app.RT.Agent.Registry() != nil {
		h.app.RT.Agent.Registry().RegisterPluginHook(h.pluginID, hk)
	}
}

type reviewTestHarness struct {
	app         *state.App
	reg         *stateplugins.Registry
	agentReg    *agent.Registry
	plugin      *Plugin
	dir         string
	sentPrompts []string
	sentViews   []*state.SessionView
	openedPaths []string
}

func newReviewTestHarness(t *testing.T) *reviewTestHarness {
	t.Helper()
	dir := t.TempDir()
	writer := prefstore.NewWriter(dir, nil)
	t.Cleanup(func() { writer.Close() })

	agentReg := agent.NewRegistry()
	ag := agent.NewWithRegistry(nil, agentReg)
	reg := stateplugins.NewRegistry()

	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dir})
	rt.Agent = ag
	rt.Plugins = reg
	rt.PrefsWriter = writer
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })

	a := &state.App{
		RT:        rt,
		DataDir:   dir,
		CurrentID: "s1",
		Sessions: []session.Summary{
			{ID: "s1", Title: "Main Session"},
			{ID: "s-child", ParentSessionID: "s1", Owner: "plume.subagents", Title: "Review Worker"},
			{ID: "s-side", ParentSessionID: "s1", Owner: "plume.side-chat", Kind: "sidechat", Title: "Side Chat"},
		},
		Views: map[string]*state.SessionView{
			"s1":     {Id: "s1"},
			"s-side": {Id: "s-side"},
		},
		Drafts: map[string]state.SessionDraft{},
	}
	a.Prefs.ReduceMotion = "on"

	h := &reviewTestHarness{app: a, reg: reg, agentReg: agentReg, dir: dir}
	plg := New(a, &Host{
		SendMessageToViewWithDelivery: func(view *state.SessionView, _ bool, rawText string, _ []state.PendingAttachment, _ []state.DraftQuote, _ commands.Delivery, _ bool) {
			h.sentViews = append(h.sentViews, view)
			h.sentPrompts = append(h.sentPrompts, rawText)
		},
		OpenFilePreview: func(filePath string) {
			h.openedPaths = append(h.openedPaths, filePath)
		},
	})
	h.plugin = plg
	if err := reg.Register(plg); err != nil {
		t.Fatal(err)
	}
	for _, tool := range plg.AgentTools() {
		agentReg.RegisterPluginTool(reviewdomain.PluginID, tool)
	}
	ag.SetSessionToolFilter(reg.SessionToolFilter())
	reg.SetStateChangeHook(func(id string, enabled bool) {
		agentReg.SetPluginEnabled(id, enabled)
	})
	if err := reg.ActivateAll(func(pid string) stateplugins.HostContext {
		return &testHostCtx{
			app:      a,
			reg:      reg,
			pluginID: pid,
			prefs:    &testPrefStore{app: a, pluginID: pid},
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = reg.ShutdownAll(context.Background())
	})
	return h
}

func TestSlashReviewCmdKDelegateDiscoveryAndHotDisable(t *testing.T) {
	h := newReviewTestHarness(t)

	// 1. 注册自定义 delegate 工具名，验证 /review 动态发现而不硬编码 "task"。
	h.agentReg.RegisterPluginTool("plume.subagents", stubDelegateTool{name: "subagent_dispatch"})

	zh := locales.In("zh-Hans")
	en := locales.In("en")
	slashZH := h.reg.SlashCommands(zh)
	if len(slashZH) != 1 || slashZH[0].Name != "review" || slashZH[0].Source != reviewdomain.PluginID {
		t.Fatalf("unexpected zh slash commands: %+v", slashZH)
	}
	cmdkEN := h.reg.CmdKEntries("s1", en)
	if len(cmdkEN) != 1 || cmdkEN[0].Title != "Code Review" {
		t.Fatalf("unexpected en Cmd+K entries: %+v", cmdkEN)
	}
	cmdkZH := h.reg.CmdKEntries("s1", zh)
	if len(cmdkZH) != 1 || cmdkZH[0].Title != "代码审阅" {
		t.Fatalf("unexpected zh Cmd+K entries: %+v", cmdkZH)
	}

	// 2. 触发 /review #55 --comment（审 PR 自动默认 high 力度，且不再要求调用 review_brief）。
	if !h.reg.ExecuteSlashCommand("s1", "review", "#55 --comment") {
		t.Fatal("ExecuteSlashCommand should consume /review")
	}
	if len(h.sentPrompts) != 1 {
		t.Fatalf("expected 1 sent prompt, got %d", len(h.sentPrompts))
	}
	got := h.sentPrompts[0]
	if !strings.Contains(got, "`subagent_dispatch`") || !strings.Contains(got, "`#55`") || !strings.Contains(got, "Effort: `high`") || !strings.Contains(got, "Comment mode: enabled") || !strings.Contains(got, "CONFIRMED") {
		t.Fatalf("unexpected delegated PR review prompt:\n%s", got)
	}
	if strings.Contains(got, "`review_brief`") {
		t.Fatalf("PR review prompt must NOT require review_brief:\n%s", got)
	}

	// 2b. 子智能体会话内敲 /review：拒绝审自身改动并提示回主对话（不发消息）。
	if !h.reg.ExecuteSlashCommand("s-child", "review", "") {
		t.Fatal("subagent /review should be consumed with rejection toast")
	}
	if len(h.sentPrompts) != 1 || len(h.app.PendingToasts) == 0 || !strings.Contains(h.app.PendingToasts[len(h.app.PendingToasts)-1].Title, "主对话") {
		t.Fatalf("subagent /review must reject with return-to-main toast: prompts=%d toasts=%+v", len(h.sentPrompts), h.app.PendingToasts)
	}

	// 2c. 侧边聊天内敲 /review：审主对话改动、按 low 力度自读一遍且只报告不修。
	if !h.reg.ExecuteSlashCommand("s-side", "review", "--effort high") {
		t.Fatal("side-chat /review should be consumed")
	}
	if len(h.sentPrompts) != 2 || !strings.Contains(h.sentPrompts[1], "side-chat") || !strings.Contains(h.sentPrompts[1], "`low`") || !strings.Contains(h.sentPrompts[1], "report only") {
		t.Fatalf("side-chat /review must deliver low-effort read-only prompt, got:\n%v", h.sentPrompts)
	}

	// 3. 停用子智能体插件后，再次触发 /review 不再单会话自审，而是弹明确提示引导去「设置 › 智能体」开启。
	h.agentReg.SetPluginEnabled("plume.subagents", false)
	cmdkZH[0].Run()
	if len(h.sentPrompts) != 2 || len(h.app.PendingToasts) == 0 || !strings.Contains(h.app.PendingToasts[len(h.app.PendingToasts)-1].Title, "设置 › 智能体") {
		t.Fatalf("expected Settings › Agents guidance toast without sending prompt when delegate disabled, prompts=%d toasts=%+v", len(h.sentPrompts), h.app.PendingToasts)
	}

	// 4. 非法 effort 报错：弹错误 Toast 且不投递消息。
	if !h.reg.ExecuteSlashCommand("s1", "review", "--effort invalid") {
		t.Fatal("invalid /review should still be consumed")
	}
	if len(h.sentPrompts) != 2 || len(h.app.PendingToasts) == 0 || h.app.PendingToasts[len(h.app.PendingToasts)-1].Type != "error" {
		t.Fatalf("invalid /review must emit error toast without sending: prompts=%d toasts=%+v", len(h.sentPrompts), h.app.PendingToasts)
	}

	// 5. AllowToolForSession：顶层允许 review_brief，子会话拒绝，其他工具不干扰。
	if !h.plugin.AllowToolForSession("s1", reviewdomain.BriefToolName) {
		t.Fatal("top-level session s1 must allow review_brief")
	}
	if h.plugin.AllowToolForSession("s-child", reviewdomain.BriefToolName) {
		t.Fatal("child session must not allow review_brief")
	}
	if !h.plugin.AllowToolForSession("s-child", "read") {
		t.Fatal("review plugin must not block unrelated tools")
	}

	// 6. 热停用退场：命令、Cmd+K、工具卡片匹配、斜杠执行与 Agent 工具全部注销，再热启恢复。
	if err := h.reg.SetEnabled(reviewdomain.PluginID, false, nil); err != nil {
		t.Fatalf("hot disable failed: %v", err)
	}
	if len(h.reg.SlashCommands(zh)) != 0 || len(h.reg.CmdKEntries("s1", zh)) != 0 {
		t.Fatal("disabled plugin must not expose slash or Cmd+K entries")
	}
	if h.plugin.MatchToolCard(stateplugins.ToolCardReq{ToolName: reviewdomain.BriefToolName}) {
		t.Fatal("disabled plugin must not match tool card")
	}
	if h.reg.ExecuteSlashCommand("s1", "review", "") {
		t.Fatal("disabled plugin must not intercept /review")
	}
	if _, ok := h.agentReg.LookupFor("s1", reviewdomain.BriefToolName, h.reg.SessionToolFilter()); ok {
		t.Fatal("disabled plugin tool must be hidden from agent registry")
	}

	if err := h.reg.SetEnabled(reviewdomain.PluginID, true, func(pid string) stateplugins.HostContext {
		return &testHostCtx{app: h.app, reg: h.reg, pluginID: pid, prefs: &testPrefStore{app: h.app, pluginID: pid}}
	}); err != nil {
		t.Fatalf("re-enable failed: %v", err)
	}
	if len(h.reg.SlashCommands(zh)) != 1 || !h.plugin.MatchToolCard(stateplugins.ToolCardReq{ToolName: reviewdomain.BriefToolName}) {
		t.Fatal("re-enabled plugin must restore slash command and tool card")
	}
}

func TestReviewBriefCardRenderPreviewCallbackAndDualThemes(t *testing.T) {
	h := newReviewTestHarness(t)
	intentPath := filepath.Join(h.dir, "scratch", "s1", "review", "intent.md")
	detJSON, _ := json.Marshal(reviewdomain.BriefDetails{
		Path:            filepath.ToSlash(intentPath),
		RelPath:         reviewdomain.IntentRelPath,
		SessionID:       "s1",
		Background:      "重构 OAuth 刷新锁以避免并发竞争",
		Focus:           "检查取消上下文时是否存在协程泄漏",
		Files:           []string{"a.go", "b.go", "c.go", "d.go", "e.go"},
		FileCount:       5,
		HasApprovedPlan: true,
	})
	req := stateplugins.ToolCardReq{
		SessionID: "s1",
		CallID:    "call-brief-1",
		ToolName:  reviewdomain.BriefToolName,
		Details:   detJSON,
		Done:      true,
	}
	if !h.plugin.MatchToolCard(req) {
		t.Fatal("expected MatchToolCard true for review_brief")
	}

	darkSig := ui.NewSignal(false)
	localeSig := ui.NewSignal("zh-Hans")
	tester := ui.NewTester(func() {
		ui.Dynamic(func() {
			pal := theme.Compute(darkSig.Get(), s.Hex("#339cff"), 0.6)
			pal.Reduced = true
			m := locales.In(localeSig.Get())
			ui.Column().Key("brief-card-root").Style(
				s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Background(pal.Shell),
			).Children(func() {
				h.plugin.BuildToolCard(pal, m, req)
			})
		})
	}, 620, 320)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	for _, want := range []string{
		"审阅简报",
		"5 个文件",
		"含已批准计划",
		"重构 OAuth 刷新锁以避免并发竞争",
		"检查取消上下文时是否存在协程泄漏",
		"+1",
		"预览 intent.md",
	} {
		if !tester.HasText(want) {
			t.Fatalf("ReviewBriefCard missing %q in %q", want, tester.Texts())
		}
	}
	if _, ok := h.plugin.LastBrief("s1"); !ok {
		t.Fatal("expected LastBrief recorded for s1")
	}

	// 点击「预览 intent.md」触发 Bus.OpenFilePreview。
	if err := tester.Click("预览 intent.md"); err != nil {
		t.Fatalf("click preview button failed: %v", err)
	}
	tester.Frame()
	if len(h.openedPaths) != 1 || filepath.ToSlash(h.openedPaths[0]) != filepath.ToSlash(intentPath) {
		t.Fatalf("OpenFilePreview mismatch: got=%v want=%s", h.openedPaths, intentPath)
	}

	// 验证亮暗双主题正常渲染且背景像素明显切换。
	lightImg := tester.Image()
	darkSig.Set(true)
	tester.SetDark(true)
	tester.Frame()
	darkImg := tester.Image()
	if lightImg.RGBAAt(4, 4) == darkImg.RGBAAt(4, 4) {
		t.Fatal("expected dark theme background pixel to differ from light theme")
	}

	// 切英文文案渲染并验证点击路径行同样触发预览。
	localeSig.Set("en")
	tester.SetLocale("en")
	tester.Frame()
	for _, want := range []string{"Review Brief", "5 files", "Approved Plan", "Preview intent.md"} {
		if !tester.HasText(want) {
			t.Fatalf("English ReviewBriefCard missing %q in %q", want, tester.Texts())
		}
	}
	if err := tester.Click(reviewdomain.IntentRelPath); err != nil {
		t.Fatalf("click path link failed: %v", err)
	}
	if len(h.openedPaths) != 2 {
		t.Fatalf("clicking intent.md path link should also invoke OpenFilePreview, got %v", h.openedPaths)
	}
	assertCleanReactive(t, tester)

	// 验证 pending 态（仅 Input 无 Details）与 error 态均无报错渲染。
	pendingReq := stateplugins.ToolCardReq{
		SessionID: "s1",
		CallID:    "call-brief-pending",
		ToolName:  reviewdomain.BriefToolName,
		Input:     json.RawMessage(`{"background":"Pending brief bg","implementation":"wip","files":["x.go"]}`),
		Pending:   true,
	}
	errReq := stateplugins.ToolCardReq{
		SessionID: "s1",
		CallID:    "call-brief-err",
		ToolName:  reviewdomain.BriefToolName,
		Result:    "scratch boundary escape rejected",
		Done:      true,
		IsError:   true,
	}
	stateTester := ui.NewTester(func() {
		pal := theme.Compute(false, s.Hex("#339cff"), 0.6)
		pal.Reduced = true
		m := locales.In("zh-Hans")
		ui.Column().Key("brief-states-root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(8)).Children(func() {
			h.plugin.BuildToolCard(pal, m, pendingReq)
			h.plugin.BuildToolCard(pal, m, errReq)
		})
	}, 620, 320)
	stateTester.SetLocale("zh-Hans")
	stateTester.Frame()
	for _, want := range []string{"正在写入简报…", "Pending brief bg", "写入失败", "scratch boundary escape rejected"} {
		if !stateTester.HasText(want) {
			t.Fatalf("pending/error ReviewBriefCard missing %q in %q", want, stateTester.Texts())
		}
	}
	assertCleanReactive(t, stateTester)

	// 会话删除事件清理临时简报缓存。
	h.reg.PublishEvent(stateplugins.SessionEvent{Kind: stateplugins.EventSessionDeleted, SessionID: "s1", Deleted: true})
	if _, ok := h.plugin.LastBrief("s1"); ok {
		t.Fatal("EventSessionDeleted should clear cached brief for s1")
	}
}

func TestSettingsEffortTogglePersistenceAndConcurrency(t *testing.T) {
	h := newReviewTestHarness(t)
	if h.plugin.DefaultEffort() != reviewdomain.EffortMedium {
		t.Fatalf("initial default effort should be medium, got %q", h.plugin.DefaultEffort())
	}

	darkSig := ui.NewSignal(false)
	tester := ui.NewTester(func() {
		ui.Dynamic(func() {
			pal := theme.Compute(darkSig.Get(), s.Hex("#339cff"), 0.6)
			pal.Reduced = true
			m := locales.In("zh-Hans")
			ui.Column().Key("settings-root").Style(
				s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Background(pal.Shell),
			).Children(func() {
				h.plugin.BuildSettingsBody(pal, m)
			})
		})
	}, 640, 220)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	if !tester.HasText("默认审阅力度") || !tester.HasText("标准") {
		t.Fatalf("settings missing default effort labels: %q", tester.Texts())
	}

	// 点击「深度」切换至 high 并持久化到 preferences.json。
	if err := tester.Click("深度"); err != nil {
		t.Fatalf("click high effort failed: %v", err)
	}
	tester.Frame()
	if h.plugin.DefaultEffort() != reviewdomain.EffortHigh {
		t.Fatalf("expected effort high after click, got %q", h.plugin.DefaultEffort())
	}
	if !tester.HasText("全面多路审阅") {
		t.Fatalf("expected effort description to update reactively to high, got %q", tester.Texts())
	}

	h.app.RT.PrefsWriter.Close()
	rawPrefs, err := os.ReadFile(prefstore.Path(h.dir))
	if err != nil || !strings.Contains(string(rawPrefs), `"defaultEffort": "high"`) {
		t.Fatalf("expected defaultEffort=high persisted on disk: err=%v raw=%s", err, string(rawPrefs))
	}
	nextWriter := prefstore.NewWriter(h.dir, nil)
	h.app.RT.PrefsWriter = nextWriter
	t.Cleanup(func() { nextWriter.Close() })

	// 重建插件实例验证偏好恢复。
	reloaded := New(h.app, nil)
	if reloaded.DefaultEffort() != reviewdomain.EffortHigh {
		t.Fatalf("reloaded plugin should restore high effort, got %q", reloaded.DefaultEffort())
	}

	// 切换暗色主题点击「轻量」并确认零报错。
	darkSig.Set(true)
	tester.SetDark(true)
	tester.Frame()
	if err := tester.Click("轻量"); err != nil {
		t.Fatalf("click low effort in dark mode failed: %v", err)
	}
	tester.Frame()
	if h.plugin.DefaultEffort() != reviewdomain.EffortLow {
		t.Fatalf("expected effort low after dark-mode click, got %q", h.plugin.DefaultEffort())
	}
	assertCleanReactive(t, tester)

	// 并发竞态校验。
	var wg sync.WaitGroup
	efforts := []reviewdomain.Effort{reviewdomain.EffortLow, reviewdomain.EffortMedium, reviewdomain.EffortHigh}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				_ = h.plugin.SetDefaultEffort(efforts[(idx+j)%len(efforts)])
				_ = h.plugin.DefaultEffort()
				_ = h.plugin.SlashCommands(locales.In("zh-Hans"))
				_ = h.plugin.CmdKEntries("s1", locales.In("en"))
				_ = h.plugin.AllowToolForSession("s1", reviewdomain.BriefToolName)
				h.plugin.OnSessionEvent(stateplugins.SessionEvent{Kind: stateplugins.EventSessionDeleted, SessionID: "s-tmp"})
			}
		}(i)
	}
	wg.Wait()
}

func TestReviewSetDefaultEffortPersistsWhileDisabled(t *testing.T) {
	h := newReviewTestHarness(t)
	if err := h.reg.SetEnabled(reviewdomain.PluginID, false, nil); err != nil {
		t.Fatalf("hot disable failed: %v", err)
	}
	if err := h.plugin.SetDefaultEffort(reviewdomain.EffortHigh); err != nil {
		t.Fatalf("SetDefaultEffort while disabled failed: %v", err)
	}
	// 重新启用时 Activate 会从插件偏好重新加载，必须读回停用期间保存的 high 力度而非回退旧值。
	if err := h.reg.SetEnabled(reviewdomain.PluginID, true, func(pid string) stateplugins.HostContext {
		return &testHostCtx{app: h.app, reg: h.reg, pluginID: pid, prefs: &testPrefStore{app: h.app, pluginID: pid}}
	}); err != nil {
		t.Fatalf("re-enable failed: %v", err)
	}
	if got := h.plugin.DefaultEffort(); got != reviewdomain.EffortHigh {
		t.Fatalf("停用期间保存的默认审阅力度应在重新启用后保留，got=%q want=%q", got, reviewdomain.EffortHigh)
	}
}
