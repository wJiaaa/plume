// panels_actions_test.go 验证 collabbridge.Bridge 的任务投影选中同步、侧聊多实例标签复用/重绑、
// 常驻 BuiltinSpecs 声明、模型严格解析与跨会话跳转，以及 AttachRuntime 挂载与恢复 RoleResolver。
package collabbridge

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	chattranscript "plume/internal/app/chat/transcript"
	panelframe "plume/internal/app/panel/frame"
	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	"plume/internal/app/state/extensions/collabdata"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/delivery/rolepolicy"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func newBridgeTestStore(t *testing.T) *session.Store {
	t.Helper()
	store, err := session.Open(context.Background(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("open test store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func newBridgeTestState(t *testing.T, store *session.Store) (*state.App, *state.Runtime) {
	t.Helper()
	dataDir := t.TempDir()
	rt := state.NewRuntime(state.RuntimeOptions{
		DataDir: dataDir,
		Store:   store,
	})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	reg := agent.NewRegistry()
	rt.Agent = agent.NewKernel(store, reg)
	a := &state.App{
		RT:      rt,
		DataDir: dataDir,
		Prefs:   prefs.NewStore(prefs.DefaultPreferences()),
		Views:   map[string]*state.SessionView{},
		Models: []pane.ComposerModel{
			{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5", Name: "GPT-5"},
		},
		ModelIdx: 0,
	}
	return a, rt
}

func TestTaskProjectionAndSelectedSubagentTaskID(t *testing.T) {
	store := newBridgeTestStore(t)
	a, rt := newBridgeTestState(t, store)
	binder := turnhost.NewSubagentTabBinder()
	br := New(Deps{
		App:          a,
		SubagentTabs: binder,
	})
	t.Cleanup(br.Close)

	proj := chattranscript.NewTaskProjection(rt)
	parentID := "parent-1"

	var notified atomic.Int32
	unsub := proj.Subscribe(func(pid string) {
		if pid == parentID {
			notified.Add(1)
		}
	})
	defer unsub()

	ledger := rt.Collab.Tasks()
	_ = ledger.Upsert(delivery.TaskRecord{
		ID: "t-local", ParentSessionID: parentID, ChildSessionID: "c-local",
		Origin: delivery.TaskOriginLocal, Agent: "researcher", Description: "Inspect API", State: delivery.TaskRunning,
	})
	_ = ledger.Upsert(delivery.TaskRecord{
		ID: "t-native", ParentSessionID: parentID, Origin: delivery.TaskOriginProviderNative,
		Provider: "claude-code", Agent: "explorer", State: delivery.TaskRunning,
	})
	_ = ledger.Upsert(delivery.TaskRecord{
		ID: "t-spawn", ParentSessionID: parentID, Origin: delivery.TaskOriginSpawn, State: delivery.TaskRunning,
	})
	_ = ledger.Upsert(delivery.TaskRecord{
		ID: "t-side", ParentSessionID: parentID, Origin: delivery.TaskOriginSidechat, State: delivery.TaskRunning,
	})

	if proj.Version(parentID) == 0 || notified.Load() == 0 {
		t.Fatalf("TaskProjection 应反映账本版本与订阅通知: ver=%d notified=%d", proj.Version(parentID), notified.Load())
	}
	items := proj.ListTasks(parentID)
	if len(items) != 2 {
		t.Fatalf("任务胶囊只应包含 local 与 provider_native 两类记录，实际 %d: %+v", len(items), items)
	}
	byID := map[string]chattranscript.TaskCapsuleItem{}
	for _, it := range items {
		byID[it.ID] = it
	}
	if !byID["t-local"].CanStop || byID["t-local"].Origin != "" {
		t.Fatalf("local 活跃任务应允许停止且 Origin 为空: %+v", byID["t-local"])
	}
	if byID["t-native"].CanStop || byID["t-native"].Origin != chattranscript.TaskCapsuleOriginProviderNative {
		t.Fatalf("provider_native 任务不应允许本地强停且应标注 Origin: %+v", byID["t-native"])
	}

	br.SetSelectedSubagentTaskID(parentID, "t-local")
	if got := br.SelectedTaskID(parentID); got != "t-local" {
		t.Fatalf("SelectedTaskID 不符: got=%q", got)
	}
	if got := binder.SelectedTaskID(parentID); got != "t-local" {
		t.Fatalf("SubagentTabBinder 应同步选中任务 ID: got=%q", got)
	}
}

func TestSideChatPanelOpenReuseAndRebind(t *testing.T) {
	kindStr := string(statewf.PanelSideChat)
	if !IsBareSideChatTabKey(kindStr, "") || !IsBareSideChatTabKey(kindStr, kindStr) || !IsBareSideChatTabKey(kindStr, kindStr+":42") {
		t.Fatal("空键、裸 kind 及纯数字后缀应判定为 bare 侧聊标签键")
	}
	if IsBareSideChatTabKey(kindStr, kindStr+":sess-abc") {
		t.Fatal("绑定真实会话 ID 的侧聊标签键不应判定为 bare")
	}

	store := newBridgeTestStore(t)
	a, _ := newBridgeTestState(t, store)
	frameHost := &panelframe.Host{}
	fc := panelframe.NewController(a, frameHost)
	scope := statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "parent-1"}
	fc.ActivateScope(scope)

	// 先开一个空的侧聊裸标签，验证 OpenSideChatTab 原地复用并重绑稳定会话键。
	bareRef, ok := fc.Open(panelframe.OpenRequest{
		Kind: statewf.PanelSideChat, Scope: scope, Key: kindStr + ":1", Multiple: true, OpenPanel: true,
	})
	if !ok || bareRef.ID <= 0 {
		t.Fatal("创建初始空侧聊标签失败")
	}

	br := New(Deps{
		App:       a,
		PanelCtrl: func() *panelframe.Controller { return fc },
		FrameHost: frameHost,
	})
	t.Cleanup(br.Close)

	tabID, ok := br.OpenSideChatTab(SideChatOpenTabRequest{
		ParentSessionID: "parent-1",
		SideSessionID:   "side-42",
	})
	if !ok || tabID != bareRef.ID {
		t.Fatalf("OpenSideChatTab 应原地复用裸侧聊标签 %d，实际 ok=%v tabID=%d", bareRef.ID, ok, tabID)
	}
	wantKey := kindStr + ":side-42"
	if gotRef, found := fc.TabByID(tabID); !found || gotRef.Key != wantKey {
		t.Fatalf("空侧聊标签应重绑稳定键 %q: found=%v ref=%+v", wantKey, found, gotRef)
	}

	// 4 个协作核心模块均应声明为常驻（CanDisable=false）并保留设置入口。
	specs := br.BuiltinSpecs()
	if len(specs) != 4 {
		t.Fatalf("BuiltinSpecs 应包含 4 个协作核心模块，实际 %d", len(specs))
	}
	for _, spec := range specs {
		if spec.CanDisable {
			t.Fatalf("核心协作模块 %s 不应允许停用", spec.ID)
		}
		if spec.IsEnabled != nil || spec.SetEnabled != nil {
			t.Fatalf("常驻核心模块 %s 不应挂载启停回调", spec.ID)
		}
		if !spec.HasSettings {
			t.Fatalf("核心协作模块 %s 应保留设置入口", spec.ID)
		}
	}
}

func TestResolveTurnModelStrictNoFallbackAndOpenSession(t *testing.T) {
	store := newBridgeTestStore(t)
	a, _ := newBridgeTestState(t, store)
	a.ReplaceSessionList([]session.Summary{
		{ID: "parent-ext", HarnessID: "missing-harness", Model: "missing/m1"},
		{ID: "top-spawn", Model: "openai/gpt-5"},
	})
	sessCtl := sessionctl.New(a)
	var splitOpened string
	br := New(Deps{
		App:              a,
		Sessions:         sessCtl,
		OpenSplitSession: func(sid string) bool { splitOpened = sid; return true },
	})
	t.Cleanup(br.Close)

	if _, err := br.ResolveTurnModelOnUI("nonexistent/model", "child-1", "parent-ext", "", false); err == nil {
		t.Fatal("显式绑定模型不可用时必须报错并拒绝静默回退")
	}
	if _, err := br.ResolveTurnModelOnUI("", "child-1", "parent-ext", "missing-harness", false); err == nil {
		t.Fatal("父外部引擎不可用时必须报错并拒绝静默回退")
	}
	mdl, err := br.ResolveTurnModelOnUI("", "top-spawn", "parent-ext", "missing-harness", true)
	if err != nil || mdl.Id != "openai/gpt-5" {
		t.Fatalf("顶层派生会话应沿自身/默认链解析模型: mdl=%+v err=%v", mdl, err)
	}

	if err := br.OpenSession("", false); err == nil {
		t.Fatal("空会话 ID 应报错")
	}
	if err := br.OpenSession("missing-sid", false); err == nil {
		t.Fatal("不存在的会话应报错")
	}
	if err := br.OpenSession("top-spawn", true); err != nil || splitOpened != "top-spawn" {
		t.Fatalf("分屏打开应路由至 OpenSplitSession: err=%v opened=%q", err, splitOpened)
	}

	// WireCollabHub + 重复 WireCollabHub + Close 幂等性核验。
	br.WireCollabHub(nil)
	br.WireCollabHub(nil)
	br.Close()
	br.Close()
}

func TestAttachRuntimeWiresKernelRoleResolverAndRestoresOnDetach(t *testing.T) {
	store := newBridgeTestStore(t)
	a, rt := newBridgeTestState(t, store)

	br := New(Deps{App: a})
	t.Cleanup(br.Close)
	detach := br.AttachRuntime(store, nil)

	if rt.Agent.RoleResolver() == nil {
		t.Fatal("AttachRuntime must install RolePolicyStore.RoleBindingForSession on agent.Kernel")
	}
	_ = br.RolePolicies().Apply("sess-role-1", rolepolicy.RoleSpec{
		ID: "reviewer", ReadOnly: true, Duty: "Review carefully",
	})
	got := rt.Agent.RoleResolver()("sess-role-1")
	if got == nil || got.ID != "reviewer" || !got.ReadOnly || got.Duty != "Review carefully" {
		t.Fatalf("unexpected RoleBinding from Kernel.RoleResolver: %+v", got)
	}

	detach()
	if rt.Agent.RoleResolver() != nil {
		t.Fatal("detach must restore previous nil RoleResolver on agent.Kernel")
	}
}

func TestDeriveChildLiveMeta(t *testing.T) {
	t.Run("empty_session_id_returns_zero", func(t *testing.T) {
		got := deriveChildLiveMeta("  ", []*state.PendingApproval{{Req: agent.ApprovalRequest{SessionID: "c1"}}}, nil)
		if got != (collabdata.ChildLiveMeta{}) {
			t.Fatalf("expected zero meta, got %+v", got)
		}
	})

	t.Run("approval_reconnecting_active_tool_and_writing", func(t *testing.T) {
		approvals := []*state.PendingApproval{
			nil,
			{Req: agent.ApprovalRequest{SessionID: "other"}},
			{Req: agent.ApprovalRequest{SessionID: "child-1"}},
		}
		msgs := []*statetranscript.ChatMessage{
			{Mine: true, Text: "start"},
			{
				Mine:  false,
				Retry: &llm.RetryNotice{Attempt: 2},
				ToolCalls: []*statetranscript.ToolCallEntry{
					{Name: "read_file", Done: true, Summary: "done read"},
					{Name: "bash", Done: false, Input: json.RawMessage(`{"description":"running tests"}`), Summary: "fallback"},
				},
			},
		}
		got := deriveChildLiveMeta("child-1", approvals, msgs)
		if !got.WaitingApproval || !got.Reconnecting || got.CurrentActivity != "running tests" || !got.Writing {
			t.Fatalf("unexpected meta: %+v", got)
		}
		if msgs[1].ToolCalls[1].ParsedArgs.Valid {
			t.Fatal("deriveChildLiveMeta 不得改写输入 ToolCallEntry.ParsedArgs 缓存")
		}
	})

	t.Run("assistant_text_only_marks_writing_without_active_tool", func(t *testing.T) {
		msgs := []*statetranscript.ChatMessage{{Mine: false, Text: "streaming reply"}}
		got := deriveChildLiveMeta("child-2", nil, msgs)
		if got.WaitingApproval || got.Reconnecting || got.CurrentActivity != "" || !got.Writing {
			t.Fatalf("unexpected meta: %+v", got)
		}
	})

	t.Run("last_user_message_without_active_tool_not_writing", func(t *testing.T) {
		msgs := []*statetranscript.ChatMessage{
			{Mine: false, Text: "done", ToolCalls: []*statetranscript.ToolCallEntry{{Name: "bash", Done: true}}},
			{Mine: true, Text: "follow up"},
		}
		got := deriveChildLiveMeta("child-3", nil, msgs)
		if got.Writing || got.CurrentActivity != "" || got.WaitingApproval || got.Reconnecting {
			t.Fatalf("unexpected meta: %+v", got)
		}
	})
}
