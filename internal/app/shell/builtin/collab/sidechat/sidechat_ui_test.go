// sidechat_ui_test.go 使用 ui.NewTester 无头真渲染验证侧边聊天顶层多标签（无嵌套子标签栏）、居中空态、顶栏未读点、审批认领/释放、关标签确认（仅已有消息时弹窗 + 不再询问 + DeleteTree）、极简 TaskStrip、热停用退场与明暗双主题。
package sidechat

import (
	"context"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/builtin/childchat"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/commands"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	sidechatdomain "plume/internal/plugin/builtin/collab/sidechat"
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

type memPrefStore struct {
	raw []byte
}

func (m *memPrefStore) Load(dst any) error {
	if len(m.raw) == 0 {
		return nil
	}
	return json.Unmarshal(m.raw, dst)
}

func (m *memPrefStore) Save(src any) error {
	b, err := json.Marshal(src)
	if err != nil {
		return err
	}
	m.raw = b
	return nil
}

type fakeHostContext struct {
	dataDir      string
	prefs        *memPrefStore
	opened       []string
	repaints     int
	pluginID     string
	emittedEvent []stateplugins.SessionEvent
}

func (h *fakeHostContext) Context() context.Context            { return context.Background() }
func (h *fakeHostContext) PluginID() string                    { return h.pluginID }
func (h *fakeHostContext) Prefs() stateplugins.PluginPrefStore { return h.prefs }
func (h *fakeHostContext) DataDir() string                     { return h.dataDir }
func (h *fakeHostContext) IsPluginEnabled(string) bool         { return true }
func (h *fakeHostContext) OpenSession(sid string, _ stateplugins.OpenSessionOptions) {
	h.opened = append(h.opened, sid)
}
func (h *fakeHostContext) EmitEvent(ev stateplugins.SessionEvent) {
	h.emittedEvent = append(h.emittedEvent, ev)
}
func (h *fakeHostContext) NotifyToast(string, bool)     {}
func (h *fakeHostContext) RequestRepaint()              { h.repaints++ }
func (h *fakeHostContext) RegisterAgentTool(agent.Tool) {}
func (h *fakeHostContext) RegisterAgentHook(agent.Hook) {}

type sentRecord struct {
	SessionID string
	Text      string
	Atts      []state.PendingAttachment
	Quotes    []state.DraftQuote
}

type sideChatHarness struct {
	app    *state.App
	store  *session.Store
	reg    *stateplugins.Registry
	plugin *Plugin
	host   *fakeHostContext
	parent session.Summary
	peer   session.Summary
	sent   []sentRecord
}

func newSideChatHarness(t *testing.T) *sideChatHarness {
	t.Helper()
	dir := t.TempDir()
	store, err := session.Open(context.Background(), filepath.Join(dir, "sessions.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	parent, err := store.CreateWithOptions(context.Background(), session.CreateOptions{
		ProjectID: "proj-main",
		CWD:       dir,
		Title:     "主开发会话",
		Model:     "claude-sonnet",
	})
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}
	peer, err := store.CreateWithOptions(context.Background(), session.CreateOptions{
		ProjectID: "proj-main",
		CWD:       dir,
		Title:     "兄弟 API 会话",
		Model:     "claude-sonnet",
	})
	if err != nil {
		t.Fatalf("create peer: %v", err)
	}

	reg := stateplugins.NewRegistry()
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dir, Store: store})
	rt.Ext.Plugins = reg
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	a := &state.App{
		RT:        rt,
		DataDir:   dir,
		CurrentID: parent.ID,
		Prefs:     state.DefaultPreferences(),
		Sessions:  []session.Summary{parent, peer},
		Views: map[string]*state.SessionView{
			parent.ID: {Id: parent.ID},
			peer.ID:   {Id: peer.ID},
		},
		Models: []state.ComposerModel{
			{Id: "claude-sonnet", Name: "Claude Sonnet", ContextTokens: 200000},
			{Id: "gpt-5", Name: "GPT-5", ContextTokens: 200000},
		},
	}
	a.Prefs.ReduceMotion = "on"
	a.Composer.Panes.EnsureInit()
	a.Composer.Panes.Primary.SessionID = parent.ID

	h := &sideChatHarness{
		app:    a,
		store:  store,
		reg:    reg,
		parent: parent,
		peer:   peer,
		host: &fakeHostContext{
			dataDir:  dir,
			prefs:    &memPrefStore{},
			pluginID: sidechatdomain.PluginID,
		},
	}
	sendWithDelivery := func(v *state.SessionView, _ bool, rawText string, atts []state.PendingAttachment, quotes []state.DraftQuote, _ commands.Delivery, _ bool) {
		sid := ""
		if v != nil {
			sid = v.Id
		}
		h.sent = append(h.sent, sentRecord{SessionID: sid, Text: rawText, Atts: atts, Quotes: quotes})
	}
	openSession := func(sid string) {
		h.host.opened = append(h.host.opened, sid)
	}

	plg := New(a, &Host{
		ChildChat: &childchat.Host{
			Composer: &childchat.ComposerHost{
				SendMessageToViewWithDelivery: sendWithDelivery,
			},
			OpenSession: openSession,
		},
		SendMessageToViewWithDelivery: sendWithDelivery,
		OpenSession:                   openSession,
	})
	h.plugin = plg
	if err := reg.Register(plg); err != nil {
		t.Fatalf("register plugin: %v", err)
	}
	if err := reg.ActivateAll(func(string) stateplugins.HostContext { return h.host }); err != nil {
		t.Fatalf("activate plugin: %v", err)
	}
	t.Cleanup(func() {
		_ = reg.ShutdownAll(context.Background())
		if a.RT.Collab.Hub() != nil {
			a.RT.Collab.Hub().Close()
		}
	})
	return h
}

func TestSideChatTopLevelMultiTabsEmptyStateUnreadCloseConfirmAndTaskStrip(t *testing.T) {
	h := newSideChatHarness(t)
	mZH := locales.In("zh-Hans")

	// 0. 规格声明：Multiple=true（顶层多标签）且仅在已有会话时可用。
	specs := h.plugin.PanelSpecs(mZH)
	if len(specs) != 1 || !specs[0].Multiple {
		t.Fatalf("side-chat 必须声明为 Multiple=true 顶层多标签，got=%+v", specs)
	}
	if specs[0].IsAvailable(stateplugins.PanelAvailabilityContext{Session: false, CWD: h.parent.CWD}) {
		t.Fatal("新对话（Session=false）时 side-chat 面板必须不可用")
	}
	if !specs[0].IsAvailable(stateplugins.PanelAvailabilityContext{Session: true}) {
		t.Fatal("已有会话（Session=true）时 side-chat 面板应可用")
	}

	tab1, side1, err := h.plugin.openNewSidePanelTab(h.parent.ID, sideMessages{en: false})
	if err != nil || tab1 == nil || side1 == "" {
		t.Fatalf("openNewSidePanelTab 1 failed: tab=%+v side=%q err=%v", tab1, side1, err)
	}

	darkSig := ui.NewSignal(false)
	locSig := ui.NewSignal("zh-Hans")
	tester := ui.NewTester(func() {
		ui.DynamicOn(func() [2]any {
			return [2]any{darkSig.Get(), locSig.Get()}
		}, func([2]any) {
			p := theme.Compute(darkSig.Peek(), s.RGB(59, 130, 246), 1.0)
			p.Reduced = true
			m := locales.In(locSig.Peek())
			ui.DynamicOn(func() [2]any {
				_ = h.app.Signals.Watch(kit.DomainPanel)
				active := h.app.ActivePanelTab()
				if active == nil || active.Kind != state.PanelTabKind(sidechatdomain.PanelKind) {
					return [2]any{0, false}
				}
				return [2]any{active.Id, h.app.Panels.PanelOpen}
			}, func(key [2]any) {
				tabID := key[0].(int)
				shown := key[1].(bool)
				if tabID == 0 {
					return
				}
				h.plugin.BuildPanelBody(m, stateplugins.PanelBodyReq{
					TabID:     tabID,
					Kind:      sidechatdomain.PanelKind,
					SessionID: h.parent.ID,
					CWD:       h.parent.CWD,
					PanelW:    360,
					PanelH:    640,
					Shown:     shown,
				})
			})
			h.plugin.BuildPanelTabOverlay(m)
		})
	}, 360, 640)
	tester.SetLocale("zh-Hans")

	// 1. 首帧验证：无嵌套次级标签栏（「侧边 1」不存在）、展示 Electron 风格居中空态「围绕当前对话聊一聊」，认领审批并严格隔离工具。
	tester.Frame()
	tester.Frame()
	if tester.HasText("侧边 1") {
		t.Fatalf("面板内部不应再绘制嵌套次级标签栏，texts=%q", tester.Texts())
	}
	if !tester.HasText("侧边聊天") || !tester.HasText("围绕当前对话聊一聊") {
		t.Fatalf("空侧边聊天应渲染居中空态，texts=%q", tester.Texts())
	}
	if !h.app.RT.Collab.ApprovalClaims.IsClaimed(side1) {
		t.Fatalf("expected side1 %s approval claimed while visible", side1)
	}
	if !h.plugin.AllowToolForSession(side1, sidechatdomain.ToolReadMainChat) {
		t.Fatal("side1 must be allowed side-chat tools")
	}
	if h.plugin.AllowToolForSession(h.parent.ID, sidechatdomain.ToolReadMainChat) {
		t.Fatal("main session must NOT be allowed side-chat tools")
	}

	// 2. 再开第 2 个顶层侧边聊天标签页：两个独立 PanelTab，各自绑定独立子会话。
	tab2, side2, err := h.plugin.openNewSidePanelTab(h.parent.ID, sideMessages{en: false})
	if err != nil || tab2 == nil || side2 == "" || side2 == side1 {
		t.Fatalf("openNewSidePanelTab 2 failed: tab=%+v side2=%q side1=%q err=%v", tab2, side2, side1, err)
	}
	if len(h.app.Panels.PanelTabs) != 2 {
		t.Fatalf("期望右侧顶栏存在 2 个独立 side-chat 标签页，实际=%d", len(h.app.Panels.PanelTabs))
	}
	tester.Frame()
	tester.Frame()
	if !h.app.RT.Collab.ApprovalClaims.IsClaimed(side2) {
		t.Fatalf("expected active tab2 side2 %s approval claimed", side2)
	}

	// 3. 后台第 1 个标签收到 TurnFinished：经 PanelTabMeta 向顶栏标签暴露 Unread=true 与动态标题；切回 tab1 后清零未读。
	for i := range h.app.Sessions {
		if h.app.Sessions[i].ID == side1 {
			h.app.Sessions[i].Title = "排查超时原因"
		}
	}
	h.plugin.OnSessionEvent(stateplugins.SessionEvent{
		Kind:      stateplugins.EventTurnFinished,
		SessionID: side1,
		ParentID:  h.parent.ID,
		Outcome:   "completed",
	})
	meta1, ok := h.plugin.PanelTabMeta(tab1.Id, sidechatdomain.PanelKind, mZH)
	if !ok || !meta1.Unread || meta1.Title != "排查超时原因" {
		t.Fatalf("后台 tab1 的 PanelTabMeta 应暴露动态标题与 Unread=true，got=%+v ok=%v", meta1, ok)
	}
	h.app.Panels.ActivePanelTabID = tab1.Id
	h.plugin.notifyDomains(kit.DomainPanel)
	tester.Frame()
	if h.plugin.IsUnread(side1) {
		t.Fatal("切回 tab1 并可见后应清除未读点")
	}

	// 4. 极简无边框 TaskStrip：无「交办给主会话」折叠卡片头，直接展示任务标题并支持撤回。
	h.app.RT.Collab.ChildTasks().Enqueue(delivery.ChildTask{
		ID:          "ct-1",
		ParentID:    h.parent.ID,
		ChildID:     side1,
		Title:       "补齐边界单测",
		Instruction: "为 bindings.go 补充并发测试",
		Status:      delivery.ChildTaskQueued,
	})
	tester.Frame()
	if tester.HasText("交办给主会话") {
		t.Fatalf("TaskStrip 应按 Electron 样式取消卡片折叠头，texts=%q", tester.Texts())
	}
	if !tester.HasText("补齐边界单测") {
		t.Fatalf("expected TaskStrip task text, texts=%q", tester.Texts())
	}
	if err := tester.Click("撤回这个任务"); err != nil {
		t.Fatalf("click withdraw task failed: %v", err)
	}
	tester.Frame()
	if tk, ok := h.app.RT.Collab.ChildTasks().Get("ct-1"); !ok || tk.Status != delivery.ChildTaskCancelled {
		t.Fatalf("expected ct-1 cancelled, got %+v ok=%v", tk, ok)
	}

	// 5. 明暗双主题无额外只读提示条且零 panic。
	h.app.AgentRuntime.Workflow.EnsureInit()
	h.app.AgentRuntime.Workflow.PlanModeBySess[h.parent.ID] = true
	darkSig.Set(true)
	tester.SetDark(true)
	tester.Frame()
	if dir := os.Getenv("PLUME_DUMP_VISUAL_DIR"); dir != "" {
		dumpSideChatPNG(t, filepath.Join(dir, "sidechat_empty_and_taskstrip_dark.png"), tester.Image())
	}
	if tester.HasText("主会话处于计划模式") {
		t.Fatalf("Electron 对齐样式不应额外渲染顶部只读横幅，texts=%q", tester.Texts())
	}
	darkSig.Set(false)
	tester.SetDark(false)
	tester.Frame()

	// 6. 收起侧边聊天面板（⌥⌘S）自动释放全部审批认领。
	h.plugin.ToggleSideChatPanel(h.parent.ID)
	if h.app.Panels.PanelOpen || h.app.RT.Collab.ApprovalClaims.IsClaimed(side1) || h.app.RT.Collab.ApprovalClaims.IsClaimed(side2) {
		t.Fatalf("closing panel must release all approval claims: open=%v c1=%v c2=%v",
			h.app.Panels.PanelOpen, h.app.RT.Collab.ApprovalClaims.IsClaimed(side1), h.app.RT.Collab.ApprovalClaims.IsClaimed(side2))
	}
	h.plugin.ToggleSideChatPanel(h.parent.ID)
	tester.Frame()

	// 7. 关闭空侧边聊天 tab2（尚无消息）：按 Electron 规则不弹确认框直接删除。
	if intercepted := h.plugin.InterceptClosePanelTab(tab2.Id, sidechatdomain.PanelKind, func() {}); intercepted {
		t.Fatal("尚未说过话的空侧边聊天关闭时不应弹确认框")
	}
	if _, err := h.store.Get(context.Background(), side2); err == nil {
		t.Fatal("空侧边聊天关闭后应立即经 DeleteTree 删除子会话")
	}

	// 8. 关闭已有消息的 tab1：触发 InterceptClosePanelTab 确认框（含「不再询问」持久化）并调用回调与 DeleteTree。
	h.app.Views[side1].Messages = append(h.app.Views[side1].Messages, &state.ChatMessage{Mine: true, Text: "帮我看看这段日志"})
	closedCallback := false
	if intercepted := h.plugin.InterceptClosePanelTab(tab1.Id, sidechatdomain.PanelKind, func() {
		closedCallback = true
	}); !intercepted {
		t.Fatal("已有消息的侧边聊天关闭时应弹出确认框拦截关闭")
	}
	tester.Frame()
	if !tester.HasText("关闭侧边聊天？") {
		t.Fatalf("expected close confirm dialog, texts=%q", tester.Texts())
	}
	if err := tester.Click("不再询问"); err != nil {
		t.Fatalf("toggle don't ask again failed: %v", err)
	}
	tester.Frame()
	if err := tester.Click("关闭侧边聊天"); err != nil {
		t.Fatalf("click confirm close failed: %v", err)
	}
	tester.Frame()
	if !closedCallback {
		t.Fatal("确认关闭后应触发 confirmClose 回调摘除顶层面板标签")
	}
	if _, err := h.store.Get(context.Background(), side1); err == nil {
		t.Fatal("expected side1 permanently deleted via DeleteTree")
	}
	if !strings.Contains(string(h.host.prefs.raw), `"confirmCloseTab":false`) {
		t.Fatalf("expected confirmCloseTab=false persisted, raw=%s", string(h.host.prefs.raw))
	}

	assertCleanReactive(t, tester)

	// 9. 热停用退场：释放审批认领、清理 PanelTabs、禁止工具暴露。
	if err := h.plugin.Deactivate(context.Background()); err != nil {
		t.Fatalf("Deactivate failed: %v", err)
	}
	if h.app.FindPanelTabByKind(state.PanelTabKind(sidechatdomain.PanelKind)) != nil {
		t.Fatal("Deactivate must prune side-chat panel tab")
	}
	if h.plugin.AllowToolForSession(side1, sidechatdomain.ToolReadMainChat) {
		t.Fatal("disabled plugin must reject side-chat tools")
	}
}

func dumpSideChatPNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	if img == nil {
		return
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create %s: %v", path, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode %s: %v", path, err)
	}
}
