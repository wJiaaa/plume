// panels_actions_test.go 验证 collabbridge.Bridge 的任务投影选中同步、侧聊多实例标签复用/重绑、
// 常驻 BuiltinSpecs 声明、模型严格解析与跨会话跳转，以及 AttachRuntime 挂载与恢复 RoleResolver。
package collabbridge

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	chattranscript "plume/internal/app/chat/transcript"
	panelframe "plume/internal/app/panel/frame"
	panelsidechat "plume/internal/app/panel/sidechat"
	"plume/internal/app/shell/sessionctl"
	turncollab "plume/internal/app/shell/turnctl/collab"
	collabsubagents "plume/internal/app/shell/turnctl/collab/subagents"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/delivery/rolepolicy"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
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
	}
	a.ReplaceModels([]pane.ComposerModel{
		{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5", Name: "GPT-5"},
	})
	a.SetModelIdx(0)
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

func TestSideChatPanelOpenReuseAndBoundIsolation(t *testing.T) {
	store := newBridgeTestStore(t)
	a, _ := newBridgeTestState(t, store)
	sideHost := &panelsidechat.Host{}
	frameHost := &panelframe.Host{SideChat: sideHost}
	fc := panelframe.NewController(a, frameHost)
	scope := statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "parent-1"}
	fc.ActivateScope(scope)

	// 先开一个未绑定子会话的侧聊标签，验证 OpenSideChatTab 原地复用并写入唯一绑定真源。
	emptyRef, ok := fc.Open(panelframe.OpenRequest{
		Kind: statewf.PanelSideChat, Scope: scope, Multiple: true, OpenPanel: true,
	})
	if !ok || emptyRef.ID <= 0 {
		t.Fatal("创建初始空侧聊标签失败")
	}

	br := New(Deps{
		App:          a,
		PanelCtrl:    func() *panelframe.Controller { return fc },
		FrameHost:    frameHost,
		SideChatHost: sideHost,
	})
	t.Cleanup(br.Close)

	tabID, ok := br.OpenSideChatTab(SideChatOpenTabRequest{
		ParentSessionID: "parent-1",
		SideSessionID:   "side-42",
	})
	if !ok || tabID != emptyRef.ID {
		t.Fatalf("OpenSideChatTab 应原地复用未绑定侧聊标签 %d，实际 ok=%v tabID=%d", emptyRef.ID, ok, tabID)
	}
	if gotChild := panelsidechat.BoundChildSessionID(sideHost, tabID); gotChild != "side-42" {
		t.Fatalf("复用后的侧聊标签应绑定 side-42，实际 %q", gotChild)
	}

	// 已绑定子会话的标签即使保留框架分配的裸布局键 "side-chat"，打开新子会话时绝不得覆写它，必须新开独立标签。
	tab2ID, ok := br.OpenSideChatTab(SideChatOpenTabRequest{
		ParentSessionID: "parent-1",
		SideSessionID:   "side-99",
	})
	if !ok || tab2ID <= 0 || tab2ID == tabID {
		t.Fatalf("已绑定侧聊标签不得被覆写，预期新开独立标签：tab1=%d tab2=%d ok=%v", tabID, tab2ID, ok)
	}
	if panelsidechat.BoundChildSessionID(sideHost, tabID) != "side-42" || panelsidechat.BoundChildSessionID(sideHost, tab2ID) != "side-99" {
		t.Fatalf("两标签子会话绑定必须彼此独立：tab1=%q tab2=%q",
			panelsidechat.BoundChildSessionID(sideHost, tabID),
			panelsidechat.BoundChildSessionID(sideHost, tab2ID))
	}

	// 再次请求已有 SideSessionID 时直接聚焦原标签，不克隆重复标签。
	refocused, ok := br.OpenSideChatTab(SideChatOpenTabRequest{
		ParentSessionID: "parent-1",
		SideSessionID:   "side-42",
	})
	if !ok || refocused != tabID || len(fc.MainTabIDsByKind(statewf.PanelSideChat)) != 2 {
		t.Fatalf("重复打开已绑定子会话应聚焦原标签 %d 且不新增标签：got=%d tabs=%v", tabID, refocused, fc.MainTabIDsByKind(statewf.PanelSideChat))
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

func TestSideChatBridgeGuardsPaneGenOverlayAndTruncateIsolation(t *testing.T) {
	ctx := context.Background()
	store := newBridgeTestStore(t)
	a, rt := newBridgeTestState(t, store)
	rt.BindDispatch(func(fn func()) { fn() })

	sideHost := &panelsidechat.Host{}
	frameHost := &panelframe.Host{SideChat: sideHost}
	fc := panelframe.NewController(a, frameHost)
	br := New(Deps{
		App:          a,
		PanelCtrl:    func() *panelframe.Controller { return fc },
		FrameHost:    frameHost,
		SideChatHost: sideHost,
	})
	t.Cleanup(br.Close)

	// 1. Popout 侧聊页签也可被 AskInSideChatFromSelection 命中并投递引文。
	parent, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "Parent"})
	if err != nil {
		t.Fatal(err)
	}
	subChild, err := store.CreateWithOptions(ctx, session.CreateOptions{ParentID: parent.ID, Owner: "plume.subagents", Title: "Sub"})
	if err != nil {
		t.Fatal(err)
	}
	sideChild, err := store.CreateWithOptions(ctx, session.CreateOptions{ParentID: parent.ID, Owner: "plume.side-chat", Title: "Side"})
	if err != nil {
		t.Fatal(err)
	}
	a.ReplaceSessionList([]session.Summary{parent, subChild, sideChild})

	topID, err := br.resolveSideChatTopParent(subChild.ID)
	if err != nil || topID != parent.ID {
		t.Fatalf("resolveSideChatTopParent must fold child to top parent: id=%q err=%v", topID, err)
	}
	archivedParent := parent
	archivedParent.ID = "sess-archived-parent"
	archivedParent.Archived = true
	cycleA := session.Summary{ID: "sess-cycle-a", ParentSessionID: "sess-cycle-b", Owner: "plume.side-chat"}
	cycleB := session.Summary{ID: "sess-cycle-b", ParentSessionID: "sess-cycle-a", Owner: "plume.side-chat"}
	a.ReplaceSessionList([]session.Summary{parent, subChild, sideChild, archivedParent, cycleA, cycleB})
	if _, archErr := br.resolveSideChatTopParent(archivedParent.ID); archErr == nil || archErr.Error() != locales.SideChatArchivedParentForbidden() {
		t.Fatalf("archived parent must return localized error %q, got %v", locales.SideChatArchivedParentForbidden(), archErr)
	}
	if _, cycErr := br.resolveSideChatTopParent(cycleA.ID); cycErr == nil || cycErr.Error() != locales.SideChatParentCycle() {
		t.Fatalf("cyclic parent chain must return localized error %q, got %v", locales.SideChatParentCycle(), cycErr)
	}
	a.ReplaceSessionList([]session.Summary{parent, subChild, sideChild})
	scope := statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: parent.ID}
	fc.ActivateScope(scope)
	tabRef, ok := fc.Open(panelframe.OpenRequest{Kind: statewf.PanelSideChat, Scope: scope, Multiple: true, OpenPanel: true})
	if !ok {
		t.Fatal("open sidechat tab failed")
	}
	panelsidechat.BindChildSession(sideHost, tabRef.ID, sideChild.ID, "Side")
	if _, ok := fc.Detach(tabRef.ID, "panel-popout-1"); !ok {
		t.Fatal("detach sidechat tab failed")
	}
	if gotTarget := br.findAskInSideChatTargetTab(fc, parent.ID); gotTarget != tabRef.ID {
		t.Fatalf("expected detached popout sidechat tab %d targeted by AskInSideChatFromSelection, got %d", tabRef.ID, gotTarget)
	}

	// 2. PaneID 按 (WindowID, MountSeq) 代际隔离。
	mainPane := formatSideChatPaneID(tabRef.ID, state.MainWindowID, 1, sideChild.ID)
	popPane := formatSideChatPaneID(tabRef.ID, "panel-popout-1", 2, sideChild.ID)
	if mainPane == popPane {
		t.Fatalf("expected distinct pane IDs across window/mount generations, both=%q", mainPane)
	}

	// 3. BuildSideChatCardHost.OnOverlayChange 必须已接线且推进面板帧信号。
	cardHost := br.BuildSideChatCardHost()
	if cardHost.OnOverlayChange == nil {
		t.Fatal("BuildSideChatCardHost must wire OnOverlayChange")
	}
	beforeFrame := a.PanelSignals().WatchFrame()
	cardHost.OnOverlayChange(true)
	if afterFrame := a.PanelSignals().WatchFrame(); afterFrame <= beforeFrame {
		t.Fatalf("OnOverlayChange must bump panel frame signal: before=%d after=%d", beforeFrame, afterFrame)
	}

	// 4. CascadeParentTruncated 跳过 TaskOriginSidechat 子会话，不停止也不归档独立侧聊。
	ledger := rt.Collab.Tasks()
	_ = ledger.Upsert(delivery.TaskRecord{
		ID: "side-task-trunc", ParentSessionID: parent.ID, ChildSessionID: sideChild.ID,
		ToolCallID: "tc-side-1", Owner: "plume.side-chat", Origin: delivery.TaskOriginSidechat, State: delivery.TaskRunning,
	})
	truncRes, err := br.CascadeParentTruncated(ctx, parent.ID, []string{"tc-side-1"})
	if err != nil {
		t.Fatalf("CascadeParentTruncated failed: %v", err)
	}
	for _, archID := range truncRes.ArchivedSessionIDs {
		if archID == sideChild.ID {
			t.Fatal("CascadeParentTruncated must not archive independent sidechat child session")
		}
	}
	for _, stopID := range truncRes.StoppedSessionIDs {
		if stopID == sideChild.ID {
			t.Fatal("CascadeParentTruncated must not stop independent sidechat child session")
		}
	}
	afterSide, err := store.Get(ctx, sideChild.ID)
	if err != nil || afterSide.Archived {
		t.Fatalf("independent sidechat session must stay unarchived after parent truncation: sum=%+v err=%v", afterSide, err)
	}

	// 5. ResolveTurnModelOnUI 不得绕过空模型派生会话的父缺失引擎校验。
	a.PatchSessionSummary(parent.ID, func(s *session.Summary) { s.HarnessID = "missing-engine" })
	spawnEmpty, err := store.CreateWithOptions(ctx, session.CreateOptions{
		Title:       "Spawn Empty",
		SpawnedFrom: &session.SpawnedFromInfo{SessionID: parent.ID, Name: "w"},
	})
	if err != nil {
		t.Fatal(err)
	}
	a.InsertSessionSummary(spawnEmpty, 0)
	if _, err := br.ResolveTurnModelOnUI("", spawnEmpty.ID, parent.ID, "missing-engine", false); err == nil {
		t.Fatal("spawned session with empty own model/harness must not bypass missing parent harness guard")
	}
}

func TestSubagentModelEntriesAsyncUIDispatchAndSyncFallback(t *testing.T) {
	// 1. 同步无头模式（!IsAsyncUI）直接读取 App.Models。
	storeSync := newBridgeTestStore(t)
	aSync, _ := newBridgeTestState(t, storeSync)
	brSync := New(Deps{App: aSync})
	t.Cleanup(brSync.Close)

	syncEntries := brSync.subagentModelEntries()
	if len(syncEntries) != 1 || syncEntries[0].ID != "openai/gpt-5" {
		t.Fatalf("同步模式 subagentModelEntries 返回异常: %+v", syncEntries)
	}

	// 2. 异步 UI 模式：UI 泵并发改写 App.Models，多后台协程并发读取必须经 CallUI 串行化零竞态。
	storeAsync := newBridgeTestStore(t)
	uiCh := make(chan func(), 64)
	stopPump := make(chan struct{})
	pumpDone := make(chan struct{})
	rtAsync := state.NewRuntime(state.RuntimeOptions{
		DataDir:  t.TempDir(),
		Store:    storeAsync,
		Dispatch: func(fn func()) { uiCh <- fn },
	})
	aAsync := &state.App{
		RT:    rtAsync,
		Prefs: prefs.NewStore(prefs.DefaultPreferences()),
		Views: map[string]*state.SessionView{},
	}
	aAsync.ReplaceModels([]pane.ComposerModel{
		{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5", Name: "GPT-5", SupportsThinking: true},
	})
	brAsync := New(Deps{App: aAsync, LifeCtx: func() context.Context { return rtAsync.LifeCtx }})
	t.Cleanup(brAsync.Close)

	go func() {
		defer close(pumpDone)
		toggle := false
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case fn := <-uiCh:
				fn()
			case <-tick.C:
				toggle = !toggle
				if toggle {
					aAsync.ReplaceModels([]pane.ComposerModel{
						{Id: "anthropic/claude", ProviderID: "anthropic", ModelID: "claude", Name: "Claude"},
					})
				} else {
					aAsync.ReplaceModels([]pane.ComposerModel{
						{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5", Name: "GPT-5", SupportsThinking: true},
					})
				}
			case <-stopPump:
				return
			}
		}
	}()

	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 20 {
				entries := brAsync.subagentModelEntries()
				if len(entries) != 1 || entries[0].ID == "" {
					t.Errorf("异步 UI 读取 subagentModelEntries 返回异常: %+v", entries)
					return
				}
			}
		})
	}
	wg.Wait()
	close(stopPump)
	<-pumpDone

	// 3. Runtime.Close 后不得在后台线程内联读 App.Models，必须直接返回 nil。
	rtAsync.Close(time.Second, nil, nil)
	if got := brAsync.subagentModelEntries(); got != nil {
		t.Fatalf("Runtime.Close 后 subagentModelEntries 应返回 nil，实际=%+v", got)
	}
}

func TestCancelParentSubagentsOnUIReleasesImmediateTerminalRuns(t *testing.T) {
	ctx := context.Background()
	store := newBridgeTestStore(t)
	a, rt := newBridgeTestState(t, store)
	rt.BindDispatch(func(fn func()) { fn() })

	parent, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "Parent Cancel", CWD: a.DataDir})
	if err != nil {
		t.Fatal(err)
	}
	a.ReplaceSessionList([]session.Summary{parent})

	svc := turncollab.New(turncollab.Deps{
		App:     a,
		Runtime: rt,
		Store:   store,
		DataDir: a.DataDir,
		StartTurn: func(
			_ *state.SessionView,
			_, _ string,
			_ []llm.Content,
			_ bool,
			_ pane.ComposerModel,
			_ delivery.TurnCause,
			_ ...llm.FileAttachment,
		) bool {
			return true
		},
	})
	t.Cleanup(svc.Close)
	mod := collabsubagents.NewModule(svc, a.DataDir)
	t.Cleanup(mod.Close)
	br := &Bridge{
		Service:   svc,
		subagents: mod,
	}

	var taskTool agent.Tool
	for _, tl := range br.subagents.Tools() {
		if tl.Definition().Name == "task" {
			taskTool = tl
			break
		}
	}
	if taskTool == nil {
		t.Fatal("subagents task tool missing")
	}
	out := taskTool.Execute(ctx, &agent.ToolContext{SessionID: parent.ID, CallID: "c-bridge-cancel"}, json.RawMessage(`{"agent":"explore","prompt":"inspect"}`))
	if out.IsError {
		t.Fatalf("dispatch subagent failed: %s", out.Content)
	}
	var det struct {
		ID             string `json:"id"`
		ChildSessionID string `json:"childSessionId"`
	}
	if err := json.Unmarshal(out.Details, &det); err != nil || det.ID == "" {
		t.Fatalf("decode dispatch details failed: %v raw=%s", err, string(out.Details))
	}

	// 无活跃后台轮次时，CancelParentSubagentsOnUI 必须即时收敛账本为 TaskStopped 并释放旧运行态槽位，
	// 随后立刻 ResumeTask + HandleTurnFinished 必须成功落为 TaskDone 而非被旧 Cancelling 态截停。
	affected := br.CancelParentSubagentsOnUI(parent.ID, delivery.TaskStopParentStopped)
	if affected != 1 {
		t.Fatalf("expected 1 cancelled subagent task, got %d", affected)
	}
	recStopped, ok := rt.Collab.Tasks().Get(det.ID)
	if !ok || recStopped.State != delivery.TaskStopped {
		t.Fatalf("expected immediate TaskStopped after batch cancel, got ok=%v rec=%+v", ok, recStopped)
	}

	resumed, err := br.subagents.ResumeTask(ctx, parent.ID, det.ID, "resume immediately")
	if err != nil {
		t.Fatalf("ResumeTask immediately after CancelParentSubagentsOnUI failed: %v", err)
	}
	if resumed.State != delivery.TaskRunning {
		t.Fatalf("expected TaskRunning after ResumeTask, got %+v", resumed)
	}
	br.subagents.HandleTurnFinished(ctx, det.ChildSessionID, "completed", "done", "")
	recDone, ok := rt.Collab.Tasks().Get(det.ID)
	if !ok || recDone.State != delivery.TaskDone {
		t.Fatalf("resumed subagent must finish as TaskDone, got ok=%v rec=%+v", ok, recDone)
	}
}
