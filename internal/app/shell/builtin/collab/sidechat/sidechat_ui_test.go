// sidechat_ui_test.go 使用 ui.NewTester 无头真渲染验证侧边聊天多标签、未读点、审批认领/释放、关标签确认（含不再询问与 DeleteTree）、TaskStrip、热停用退场与明暗双主题。
package sidechat

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/commands"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	sidechatdomain "plume/internal/plugin/builtin/collab/sidechat"
	"plume/internal/ui/tokens/theme"
)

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
	a := &state.App{
		DataDir:   dir,
		Store:     store,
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
		AgentRuntime: state.AgentRuntimeState{Plugins: reg},
	}
	a.Prefs.ReduceMotion = "on"
	a.Panes.EnsureInit()
	a.Panes.Primary.SessionID = parent.ID
	a.AgentRuntime.EnsureCollabRuntime()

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
	a.Bus.SendMessageToViewWithDelivery = func(v *state.SessionView, _ bool, rawText string, atts []state.PendingAttachment, quotes []state.DraftQuote, _ commands.Delivery, _ bool) {
		sid := ""
		if v != nil {
			sid = v.Id
		}
		h.sent = append(h.sent, sentRecord{SessionID: sid, Text: rawText, Atts: atts, Quotes: quotes})
	}
	a.Bus.OpenSession = func(sid string) {
		h.host.opened = append(h.host.opened, sid)
	}

	plg := New(a)
	h.plugin = plg
	if err := reg.Register(plg); err != nil {
		t.Fatalf("register plugin: %v", err)
	}
	if err := reg.ActivateAll(func(string) stateplugins.HostContext { return h.host }); err != nil {
		t.Fatalf("activate plugin: %v", err)
	}
	t.Cleanup(func() {
		_ = reg.ShutdownAll(context.Background())
		if a.AgentRuntime.CollabHub != nil {
			a.AgentRuntime.CollabHub.Close()
		}
	})
	return h
}

func TestSideChatMultiTabsUnreadApprovalsCloseConfirmTaskStripAndThemes(t *testing.T) {
	h := newSideChatHarness(t)
	h.plugin.EnsurePanelOpen(nil, sideMessages{en: false})
	tab := h.app.FindPanelTabByKind(state.PanelTabKind(sidechatdomain.PanelKind))
	if tab == nil {
		t.Fatal("expected side-chat panel tab created")
	}

	dark := false
	loc := "zh-Hans"
	tester := ui.NewTester(func(c *ui.Context) {
		p := theme.Compute(dark, ui.RGB(59, 130, 246), 1.0)
		p.Reduced = true
		m := locales.In(loc)
		h.plugin.BuildPanelBody(c, p, m, stateplugins.PanelBodyReq{
			TabID:     tab.Id,
			Kind:      sidechatdomain.PanelKind,
			SessionID: h.parent.ID,
			CWD:       h.parent.CWD,
			PanelW:    360,
			PanelH:    640,
		})
	}, 360, 640)
	tester.SetLocale("zh-Hans")

	// 1. 首帧自动开第 1 个标签并创建真子会话，认领该子会话审批。
	tester.Frame()
	tester.Frame()
	tabs := h.plugin.Bindings().TabsForParent(h.parent.ID)
	if len(tabs) != 1 || tabs[0].Binding.SideID() == "" {
		t.Fatalf("expected 1 bound side tab, got %+v", tabs)
	}
	side1 := tabs[0].Binding.SideID()
	if !h.app.AgentRuntime.ApprovalClaims.IsClaimed(side1) {
		t.Fatalf("expected side1 %s approval claimed while visible", side1)
	}
	if !h.plugin.AllowToolForSession(side1, sidechatdomain.ToolReadMainChat) {
		t.Fatal("side1 must be allowed side-chat tools")
	}
	if h.plugin.AllowToolForSession(h.parent.ID, sidechatdomain.ToolReadMainChat) {
		t.Fatal("main session must NOT be allowed side-chat tools")
	}

	// 2. 点击「+」新建第 2 个标签：立即建第 2 个真子会话，审批认领平滑切换到 side2，释放 side1。
	if err := tester.Click("新建侧边聊天标签"); err != nil {
		t.Fatalf("click add tab failed: %v", err)
	}
	tester.Frame()
	tester.Frame()
	tabs = h.plugin.Bindings().TabsForParent(h.parent.ID)
	if len(tabs) != 2 {
		t.Fatalf("expected 2 side tabs after +, got %d", len(tabs))
	}
	side2 := tabs[1].Binding.SideID()
	if !h.app.AgentRuntime.ApprovalClaims.IsClaimed(side2) || h.app.AgentRuntime.ApprovalClaims.IsClaimed(side1) {
		t.Fatalf("switching to side2 must claim side2 and release side1: claim1=%v claim2=%v",
			h.app.AgentRuntime.ApprovalClaims.IsClaimed(side1), h.app.AgentRuntime.ApprovalClaims.IsClaimed(side2))
	}

	// 3. 后台第 1 个标签收到 TurnFinished：点亮未读点；切回第 1 个标签后清除未读点。
	h.plugin.OnSessionEvent(stateplugins.SessionEvent{
		Kind:      stateplugins.EventTurnFinished,
		SessionID: side1,
		ParentID:  h.parent.ID,
		Outcome:   "completed",
	})
	if !h.plugin.IsUnread(side1) {
		t.Fatal("expected background side1 marked unread after TurnFinished")
	}
	tester.Frame()
	if _, ok := tester.Find("有新回复"); !ok {
		t.Fatalf("expected unread dot accessible label in tab bar, texts=%q", tester.Texts())
	}
	if err := tester.Click("侧边 1"); err != nil {
		t.Fatalf("click tab 1 failed: %v", err)
	}
	tester.Frame()
	if h.plugin.IsUnread(side1) {
		t.Fatal("selecting tab 1 must clear unread dot")
	}

	// 4. TaskStrip 在子会话输入框上方实时渲染 ChildTasks 五态回执，并支持取消排队任务。
	h.app.AgentRuntime.ChildTasks.Enqueue(delivery.ChildTask{
		ID:          "ct-1",
		ParentID:    h.parent.ID,
		ChildID:     side1,
		Title:       "补齐边界单测",
		Instruction: "为 bindings.go 补充并发测试",
		Status:      delivery.ChildTaskQueued,
	})
	tester.Frame()
	if !tester.HasText("补齐边界单测") || !tester.HasText("排队中") {
		t.Fatalf("expected TaskStrip task and status, texts=%q", tester.Texts())
	}
	if err := tester.Click("取消交办任务"); err != nil {
		t.Fatalf("click cancel task failed: %v", err)
	}
	tester.Frame()
	if tk, ok := h.app.AgentRuntime.ChildTasks.Get("ct-1"); !ok || tk.Status != delivery.ChildTaskCancelled {
		t.Fatalf("expected ct-1 cancelled, got %+v ok=%v", tk, ok)
	}

	// 5. 明暗双主题与主会话 Plan 只读提示条渲染零 panic。
	h.app.AgentRuntime.Workflow.EnsureInit()
	h.app.AgentRuntime.Workflow.PlanModeBySess[h.parent.ID] = true
	dark = true
	tester.Frame()
	if !tester.HasText("主会话处于计划模式，侧边聊天已同步只读") {
		t.Fatalf("expected parent plan read-only sync banner, texts=%q", tester.Texts())
	}
	dark = false
	tester.Frame()

	// 6. 收起侧边聊天面板（⌥⌘S）自动释放全部审批认领，退回主输入框上方。
	h.plugin.ToggleSideChatPanel(nil, h.parent.ID)
	if h.app.PanelOpen || h.app.AgentRuntime.ApprovalClaims.IsClaimed(side1) || h.app.AgentRuntime.ApprovalClaims.IsClaimed(side2) {
		t.Fatalf("closing panel must release all approval claims: open=%v c1=%v c2=%v",
			h.app.PanelOpen, h.app.AgentRuntime.ApprovalClaims.IsClaimed(side1), h.app.AgentRuntime.ApprovalClaims.IsClaimed(side2))
	}
	h.plugin.ToggleSideChatPanel(nil, h.parent.ID)
	tester.Frame()

	// 7. 关标签弹确认（含「不再询问」持久化）并调用 DeleteTree 删除子会话。
	if err := tester.Click("关闭侧边聊天标签 侧边 2"); err != nil {
		t.Fatalf("click close tab 2 failed: %v", err)
	}
	tester.Frame()
	if !tester.HasText("关闭这个侧边聊天？") {
		t.Fatalf("expected close confirm dialog, texts=%q", tester.Texts())
	}
	if err := tester.Click("以后不再询问"); err != nil {
		t.Fatalf("toggle don't ask again failed: %v", err)
	}
	tester.Frame()
	if err := tester.Click("关闭并删除"); err != nil {
		t.Fatalf("click confirm close failed: %v", err)
	}
	tester.Frame()
	if _, err := h.store.Get(context.Background(), side2); err == nil {
		t.Fatal("expected side2 permanently deleted via DeleteTree")
	}
	if !strings.Contains(string(h.host.prefs.raw), `"confirmCloseTab":false`) {
		t.Fatalf("expected confirmCloseTab=false persisted, raw=%s", string(h.host.prefs.raw))
	}

	// 再次关闭侧边 1：由于已勾选「不再询问」，不再弹窗直接删子会话。
	if err := tester.Click("关闭侧边聊天标签 侧边 1"); err != nil {
		t.Fatalf("click close tab 1 failed: %v", err)
	}
	if _, err := h.store.Get(context.Background(), side1); err == nil {
		t.Fatal("expected side1 deleted immediately without confirm dialog")
	}

	// 8. 热停用退场：释放审批认领、清理 PanelTabs、禁止工具暴露。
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
