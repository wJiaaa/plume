package collab

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	chattranscript "plume/internal/app/chat/transcript"
	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/shell/turnctl"
	turncollab "plume/internal/app/shell/turnctl/collab"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	collabsidechat "plume/internal/plugin/builtin/collab/sidechat"
	collabsubagents "plume/internal/plugin/builtin/collab/subagents"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/plugin/runtime/capext"
)

func newCollabTestStore(t *testing.T) *session.Store {
	t.Helper()
	store, err := session.Open(context.Background(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("open test store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func newCollabTestState(t *testing.T, store *session.Store) (*state.App, *state.Runtime, *agent.Registry) {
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
		Views:   map[string]*state.SessionView{},
		Models: []state.ComposerModel{
			{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5", Name: "GPT-5"},
		},
		ModelIdx: 0,
	}
	return a, rt, reg
}

func TestSideChatDefaultModelReadsAndWritesCurrentKV(t *testing.T) {
	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestState(t, store)

	pluginRT := pluginruntime.NewWithOptions(a.DataDir, rt.Dispatch, func(string) bool { return true })
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = pluginRT.Close(ctx)
	})
	sideM, sideRun := collabsidechat.ContractSpec(pluginapi.Identity{
		ID:      collabsidechat.PluginID,
		Version: collabsidechat.DefaultVersion,
	})
	if err := pluginRT.RegisterBuiltinContractPlugin(pluginruntime.BuiltinContractSpec{
		Manifest:  sideM,
		RunStream: sideRun,
	}); err != nil {
		t.Fatalf("register sidechat plugin: %v", err)
	}

	host := New(Deps{
		App:           a,
		Runtime:       rt,
		PluginRuntime: func() *pluginruntime.Runtime { return pluginRT },
	})
	t.Cleanup(host.Close)

	// K016 / G017 断言 1：当前 KV 尚无 settings 键时，严禁回读旧 Prefs 的 legacy/old-model。
	if gotModel, enabled := host.SideChatDefaultModel(); gotModel != "" || !enabled {
		t.Fatalf("KV 尚无 settings 时不得回读旧偏好: gotModel=%q enabled=%v", gotModel, enabled)
	}

	waitSideChatSync := func() {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for host.sideChatModelSyncing.Load() && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		if host.sideChatModelSyncing.Load() {
			t.Fatal("等待侧边聊天默认模型异步同步收敛超时")
		}
	}

	// K016 / G017 断言 2：写入当前 KV 后读取最新 KV 值，与旧偏好完全隔离。
	if err := host.SetSideChatDefaultModel("openai/gpt-5"); err != nil {
		t.Fatalf("SetSideChatDefaultModel: %v", err)
	}
	waitSideChatSync()
	if gotModel, enabled := host.SideChatDefaultModel(); gotModel != "openai/gpt-5" || !enabled {
		t.Fatalf("更新 KV 后应返回新值: gotModel=%q enabled=%v", gotModel, enabled)
	}

	// K016 / G017 断言 3：用户将当前 KV 重置为空字符串后，依然返回空，绝不回落至旧偏好。
	if err := host.SetSideChatDefaultModel(""); err != nil {
		t.Fatalf("SetSideChatDefaultModel empty: %v", err)
	}
	waitSideChatSync()
	if gotModel, _ := host.SideChatDefaultModel(); gotModel != "" {
		t.Fatalf("清空当前 KV 后绝不可回读旧偏好: gotModel=%q", gotModel)
	}

	// 核对底层 KV 确实已写入空 defaultModelId。
	rawKV, ok, err := pluginRT.ReadPluginStoreKey(collabsidechat.PluginID, "settings")
	if err != nil || !ok {
		t.Fatalf("ReadPluginStoreKey: ok=%v err=%v", ok, err)
	}
	var persisted collabsidechat.Settings
	if err := json.Unmarshal(rawKV, &persisted); err != nil || persisted.DefaultModelID != "" {
		t.Fatalf("持久化 KV 内容不符: raw=%s err=%v", string(rawKV), err)
	}
}

func TestTaskProjectionAndSelectedSubagentTaskID(t *testing.T) {
	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestState(t, store)
	binder := turnhost.NewSubagentTabBinder()
	host := New(Deps{
		App:          a,
		Runtime:      rt,
		SubagentTabs: binder,
	})
	t.Cleanup(host.Close)

	proj := host.TaskProjection()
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
		ID:              "t-local",
		ParentSessionID: parentID,
		ChildSessionID:  "c-local",
		Origin:          delivery.TaskOriginLocal,
		Agent:           "researcher",
		Description:     "Inspect API",
		State:           delivery.TaskRunning,
	})
	_ = ledger.Upsert(delivery.TaskRecord{
		ID:              "t-native",
		ParentSessionID: parentID,
		Origin:          delivery.TaskOriginProviderNative,
		Provider:        "claude-code",
		Agent:           "explorer",
		State:           delivery.TaskRunning,
	})
	_ = ledger.Upsert(delivery.TaskRecord{
		ID:              "t-spawn",
		ParentSessionID: parentID,
		Origin:          delivery.TaskOriginSpawn,
		State:           delivery.TaskRunning,
	})
	_ = ledger.Upsert(delivery.TaskRecord{
		ID:              "t-side",
		ParentSessionID: parentID,
		Origin:          delivery.TaskOriginSidechat,
		State:           delivery.TaskRunning,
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

	host.SetSelectedSubagentTaskID(parentID, "t-local")
	if got := host.TaskProjection().SelectedTaskID(parentID); got != "t-local" {
		t.Fatalf("SelectedTaskID 不符: got=%q", got)
	}
	if got := binder.SelectedTaskID(parentID); got != "t-local" {
		t.Fatalf("SubagentTabBinder 应同步选中任务 ID: got=%q", got)
	}
}

func TestSideChatPanelOpenReuseRebindAndCloseSubsessionPanels(t *testing.T) {
	kindStr := prefs.CanonicalPanelKindSideChat
	if !IsBareSideChatTabKey(kindStr, "") || !IsBareSideChatTabKey(kindStr, kindStr) || !IsBareSideChatTabKey(kindStr, kindStr+":42") {
		t.Fatal("空键、裸 kind 及纯数字后缀应判定为 bare 侧聊标签键")
	}
	if IsBareSideChatTabKey(kindStr, kindStr+":sess-abc") {
		t.Fatal("绑定真实会话 ID 的侧聊标签键不应判定为 bare")
	}
	if got := ParseSideChatPanelTabID(kindStr, kindStr+":17", nil); got != 17 {
		t.Fatalf("ParseSideChatPanelTabID surfaceId 解析错误: got=%d", got)
	}
	if got := ParseSideChatPanelTabID(kindStr, "", map[string]any{"panelTabId": 29}); got != 29 {
		t.Fatalf("ParseSideChatPanelTabID payload 解析错误: got=%d", got)
	}

	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestState(t, store)

	var (
		reboundID   int
		reboundKey  string
		openedReq   PanelOpenRequest
		closedMain  []int
		closedPopup []int
	)
	host := New(Deps{
		App:     a,
		Runtime: rt,
		Panels: PanelBridge{
			CurrentScope: func() statewf.PanelOwnerKey {
				return statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "parent-1"}
			},
			LayoutSnapshot: func(string) PanelLayoutSnapshot {
				return PanelLayoutSnapshot{
					Open:        true,
					ActiveTabID: 7,
					Tabs: []statewf.PanelTabRef{
						{ID: 7, Kind: kindStr, Key: kindStr + ":1"},
					},
				}
			},
			RebindTabKey: func(tabID int, newKey string) bool {
				reboundID, reboundKey = tabID, newKey
				return true
			},
			OpenTab: func(req PanelOpenRequest) (statewf.PanelTabRef, bool) {
				openedReq = req
				return statewf.PanelTabRef{ID: 7, Kind: string(req.Kind), Key: req.Key}, true
			},
			MainTabIDsByKind: func(kind state.PanelTabKind) []int {
				if kind == state.PanelTabKind(kindStr) {
					return []int{7, 8}
				}
				return nil
			},
			ForceCloseMainTab: func(tabID int) { closedMain = append(closedMain, tabID) },
			PopoutTabRefs: func() []statewf.PanelTabRef {
				return []statewf.PanelTabRef{
					{ID: 99, Kind: kindStr},
					{ID: 100, Kind: prefs.CanonicalPanelKindSubagents},
				}
			},
			CloseTab: func(tabID int, force bool) {
				if force {
					closedPopup = append(closedPopup, tabID)
				}
			},
		},
	})
	t.Cleanup(host.Close)

	res := map[string]any{}
	if !host.HandleSideChatOpenPanelAction(collabsidechat.PluginID, collabsidechat.PanelSlotID, map[string]any{
		"parentSessionId": "parent-1",
		"sideSessionId":   "side-42",
	}, res) {
		t.Fatal("HandleSideChatOpenPanelAction 应成功处理侧聊打开请求")
	}
	wantKey := kindStr + ":side-42"
	if reboundID != 7 || reboundKey != wantKey || openedReq.Key != wantKey {
		t.Fatalf("空侧聊标签应原地复用并重绑稳定键: rebound=(%d,%q) opened=%+v", reboundID, reboundKey, openedReq)
	}
	if res["surfaceId"] != kindStr+":7" || res["sessionId"] != "side-42" {
		t.Fatalf("返回载荷不符: %+v", res)
	}

	host.CloseSubsessionPanelsOnUI(collabsidechat.PluginID)
	if len(closedMain) != 2 || len(closedPopup) != 1 || closedPopup[0] != 99 {
		t.Fatalf("CloseSubsessionPanelsOnUI 应精准关闭主窗与弹出窗同类标签: main=%v popout=%v", closedMain, closedPopup)
	}
	// 无关插件应忽略。
	host.CloseSubsessionPanelsOnUI("plume.unknown")
	if len(closedPopup) != 1 {
		t.Fatalf("未知插件不应触发面板关闭: %v", closedPopup)
	}
	// 确认 subagents 也可精准清理。
	host.CloseSubsessionPanelsOnUI(collabsubagents.PluginID)
	if len(closedPopup) != 2 || closedPopup[1] != 100 {
		t.Fatalf("subagents 停用应关闭其弹出窗标签: %v", closedPopup)
	}
}

func TestResolveTurnModelStrictNoFallbackAndOpenSession(t *testing.T) {
	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestState(t, store)
	a.ReplaceSessionList([]session.Summary{
		{ID: "parent-ext", HarnessID: "missing-harness", Model: "missing/m1"},
		{ID: "top-spawn", Model: "openai/gpt-5"},
	})
	sessCtl := sessionctl.New(a)
	var splitOpened string
	host := New(Deps{
		App:              a,
		Runtime:          rt,
		Sessions:         sessCtl,
		OpenSplitSession: func(sid string) bool { splitOpened = sid; return true },
	})
	t.Cleanup(host.Close)

	if _, err := host.ResolveTurnModelOnUI("nonexistent/model", "child-1", "parent-ext", "", false); err == nil {
		t.Fatal("显式绑定模型不可用时必须报错并拒绝静默回退")
	}
	if _, err := host.ResolveTurnModelOnUI("", "child-1", "parent-ext", "missing-harness", false); err == nil {
		t.Fatal("父外部引擎不可用时必须报错并拒绝静默回退")
	}
	mdl, err := host.ResolveTurnModelOnUI("", "top-spawn", "parent-ext", "missing-harness", true)
	if err != nil || mdl.Id != "openai/gpt-5" {
		t.Fatalf("顶层派生会话应沿自身/默认链解析模型: mdl=%+v err=%v", mdl, err)
	}

	if err := host.OpenSession("", false); err == nil {
		t.Fatal("空会话 ID 应报错")
	}
	if err := host.OpenSession("missing-sid", false); err == nil {
		t.Fatal("不存在的会话应报错")
	}
	if err := host.OpenSession("top-spawn", true); err != nil || splitOpened != "top-spawn" {
		t.Fatalf("分屏打开应路由至 OpenSplitSession: err=%v opened=%q", err, splitOpened)
	}

	// WireCollabHub + 重复 WireCollabHub + Close 幂等性核验。
	host.WireCollabHub(nil)
	host.WireCollabHub(nil)
	host.Close()
	host.Close()
}

func TestCollabSubsessionLifecycleCompensationAndWake(t *testing.T) {
	ctx := context.Background()

	t.Run("launch_delete_rollback_failure_triggers_on_session_reconcile", func(t *testing.T) {
		store := newCollabTestStore(t)
		a, rt, _ := newCollabTestState(t, store)
		rt.BindDispatch(func(fn func()) { fn() })
		parent, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "Parent"})
		if err != nil {
			t.Fatal(err)
		}
		a.InsertSessionSummary(parent, 0)
		var reconciled atomic.Int32

		host := New(Deps{
			App:            a,
			Runtime:        rt,
			ReloadSessions: func() { reconciled.Add(1) },
			StartTurn: func(view *state.SessionView, _ string, _ []llm.Content, _ bool, _ state.ComposerModel, _ delivery.TurnCause, _ ...llm.FileAttachment) bool {
				// 触发 StartTurn 拒启前关闭 store，使 LIFO 删库补偿失败并走 OnSessionReconcile。
				_ = store.Close()
				return false
			},
		})
		t.Cleanup(host.Close)

		var capDeps capext.Deps
		host.BindCapextDeps(&capDeps, store)
		_, launchErr := capDeps.CollabSubsessionOps.Launch(ctx, pluginapi.SubsessionLaunchRequest{
			ParentSessionID: parent.ID,
			Owner:           collabsubagents.PluginID,
			Kind:            "subagent",
			StartTurn:       true,
			Prompt:          "fail rollback delete",
		})
		if launchErr == nil || !strings.Contains(launchErr.Error(), "rollback delete session") {
			t.Fatalf("删库补偿失败应保留主错误并附带回滚错误，got=%v", launchErr)
		}
		if reconciled.Load() != 1 {
			t.Fatalf("删库补偿失败必须经 OnSessionReconcile 触发权威重读，reconciled=%d", reconciled.Load())
		}
	})

	t.Run("start_subsession_turn_reject_detaches_only_transient_view_and_blocks_disposed", func(t *testing.T) {
		store := newCollabTestStore(t)
		a, rt, _ := newCollabTestState(t, store)
		rt.BindDispatch(func(fn func()) { fn() })
		parent, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "Parent"})
		if err != nil {
			t.Fatal(err)
		}
		childExisting, err := store.CreateWithOptions(ctx, session.CreateOptions{ParentID: parent.ID, Owner: collabsubagents.PluginID})
		if err != nil {
			t.Fatal(err)
		}
		childTransient, err := store.CreateWithOptions(ctx, session.CreateOptions{ParentID: parent.ID, Owner: collabsubagents.PluginID})
		if err != nil {
			t.Fatal(err)
		}
		a.InsertSessionSummary(parent, 0)
		a.InsertSessionSummary(childExisting, 0)
		a.InsertSessionSummary(childTransient, 0)
		existingView, _ := a.EnsureSessionView(childExisting.ID)

		var startCalls atomic.Int32
		host := New(Deps{
			App:     a,
			Runtime: rt,
			StartTurn: func(_ *state.SessionView, _ string, _ []llm.Content, _ bool, _ state.ComposerModel, _ delivery.TurnCause, _ ...llm.FileAttachment) bool {
				startCalls.Add(1)
				return false
			},
		})
		t.Cleanup(host.Close)

		// 1. 已有活视图拒启：保留原视图不置 Disposed。
		if _, err := host.StartSubsessionTurn(ctx, turncollab.TurnRequest{SessionID: childExisting.ID, ParentSessionID: parent.ID, Prompt: "hi"}); err == nil {
			t.Fatal("StartTurn 拒绝时必须返回错误")
		}
		if existingView.Disposed || a.Views[childExisting.ID] != existingView {
			t.Fatalf("拒启不得摘除原本已存在的活视图: disposed=%v same=%v", existingView.Disposed, a.Views[childExisting.ID] == existingView)
		}

		// 2. 临时新建视图拒启：置 Disposed 并摘除。
		if _, err := host.StartSubsessionTurn(ctx, turncollab.TurnRequest{SessionID: childTransient.ID, ParentSessionID: parent.ID, Prompt: "hi"}); err == nil {
			t.Fatal("StartTurn 拒绝时必须返回错误")
		}
		if a.Views[childTransient.ID] != nil {
			t.Fatal("拒启必须摘除本次临时新建的视图")
		}

		// 3. 已释放视图：直接拒绝且绝不调用 StartTurn。
		callsBefore := startCalls.Load()
		existingView.Disposed = true
		if _, err := host.StartSubsessionTurn(ctx, turncollab.TurnRequest{SessionID: childExisting.ID, ParentSessionID: parent.ID, Prompt: "hi"}); err == nil {
			t.Fatal("已释放视图必须拒绝启动轮次")
		}
		if startCalls.Load() != callsBefore {
			t.Fatal("已释放视图拦截路径不得调用 StartTurn")
		}
	})

	t.Run("wake_collab_session_restores_held_batch_and_detaches_transient_view_on_reject", func(t *testing.T) {
		dataDir := t.TempDir()
		rt := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir})
		t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
		rt.BindDispatch(func(fn func()) { fn() })
		// 保持 rt.Agent == nil，使 DeliverBackgroundBatchToView 返回 false 以验证拒收归还与临时视图清理。
		a := &state.App{
			RT:      rt,
			DataDir: dataDir,
			Views:   map[string]*state.SessionView{},
			Models:  []state.ComposerModel{{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5"}},
		}
		a.InsertSessionSummary(session.Summary{ID: "parent-wake", Title: "Parent"}, 0)
		a.InsertSessionSummary(session.Summary{ID: "archived-wake", Title: "Archived", Archived: true}, 0)

		sessCtl := sessionctl.New(a)
		turnCtl := turnctl.New(a, sessCtl)
		host := New(Deps{App: a, Runtime: rt, Sessions: sessCtl, Turns: turnCtl})
		t.Cleanup(host.Close)

		hub := rt.Collab.Hub()
		hub.Restore(delivery.Batch{
			SessionID: "parent-wake",
			Items: []delivery.ReadyItem{{
				Kind: delivery.ReadyOther,
				Report: &delivery.ReportItem{
					ID:        "rep-1",
					SessionID: "parent-wake",
					ChildID:   "child-1",
					Title:     "Worker",
					Status:    "done",
					Summary:   "all good",
				},
			}},
		}, false, "")
		if hub.ReadyCount("parent-wake") == 0 {
			t.Fatal("前置条件失败：CollabHub 未入队就绪汇报")
		}

		host.WakeCollabSessionOnUI("parent-wake")
		if restored, ok := hub.Claim("parent-wake", delivery.ClaimTurnStart, delivery.InboundPolicyModeParity, "auto"); !ok || restored.Empty() {
			t.Fatal("StartCollabTurn 拒收时必须经 Restore 归还批次至 held 队列")
		}
		if a.Views["parent-wake"] != nil {
			t.Fatal("StartCollabTurn 拒收时必须摘除本次临时新建的视图")
		}

		// D17：目标视图存在人类待发排队消息时，唤醒必须将批次留在 Hub，绝不塞入人类队列或强行消费。
		queuedView, _ := a.EnsureSessionView("parent-wake")
		queuedView.Queue = []session.QueueItem{{ID: "q-human-1", Text: "human pending"}}
		hub.Restore(delivery.Batch{
			SessionID: "parent-wake",
			Items: []delivery.ReadyItem{{
				Kind: delivery.ReadyLetter,
				Letter: &delivery.PeerLetter{
					ID:            "let-queued-guard",
					FromSessionID: "peer-1",
					ToSessionID:   "parent-wake",
					Text:          "stay in hub",
				},
			}},
		}, false, "")
		host.WakeCollabSessionOnUI("parent-wake")
		if len(queuedView.Queue) != 1 || hub.ReadyCount("parent-wake") == 0 {
			t.Fatalf("存在人类队列时不得消费协作批次或污染人类队列: queue=%d ready=%d", len(queuedView.Queue), hub.ReadyCount("parent-wake"))
		}

		// 归档会话不得被唤醒、不得新建视图，也不得消费批次。
		hub.Restore(delivery.Batch{
			SessionID: "archived-wake",
			Items: []delivery.ReadyItem{{
				Kind: delivery.ReadyOther,
				Report: &delivery.ReportItem{
					ID:        "rep-2",
					SessionID: "archived-wake",
					ChildID:   "child-2",
					Status:    "done",
					Summary:   "skip archived",
				},
			}},
		}, false, "")
		host.WakeCollabSessionOnUI("archived-wake")
		if a.Views["archived-wake"] != nil || hub.ReadyCount("archived-wake") == 0 {
			t.Fatalf("归档会话不得新建视图或消费就绪批次: view=%v ready=%d", a.Views["archived-wake"], hub.ReadyCount("archived-wake"))
		}
	})
}

func TestStartSubsessionTurnHydratesPersistedHistoryBeforeStart(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestState(t, store)

	// 启动单线程 UI 泵，模拟真实桌面端主线程调度。
	uiCh := make(chan func(), 64)
	stopUI := make(chan struct{})
	uiDone := make(chan struct{})
	go func() {
		defer close(uiDone)
		for {
			select {
			case fn := <-uiCh:
				fn()
			case <-stopUI:
				return
			}
		}
	}()
	t.Cleanup(func() {
		close(stopUI)
		<-uiDone
	})
	rt.BindDispatch(func(fn func()) { uiCh <- fn })

	parentSum, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "Parent"})
	if err != nil {
		t.Fatal(err)
	}
	childSum, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ParentID: parentSum.ID,
		Owner:    collabsubagents.PluginID,
		Title:    "Worker",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, childSum.ID, llm.Message{
		Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "重启前任务指令"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, childSum.ID, llm.Message{
		Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "重启前阶段结论"}},
	}); err != nil {
		t.Fatal(err)
	}
	childSum, err = store.Get(ctx, childSum.ID)
	if err != nil || childSum.MessageCount < 2 {
		t.Fatalf("expected persisted child history >= 2, got sum=%+v err=%v", childSum, err)
	}

	// 模拟冷重启：Sessions 中存在摘要，但 Views[childID] 为空（用户尚未打开子面板）。
	a.ReplaceSessionList([]session.Summary{parentSum, childSum})
	a.Views = map[string]*state.SessionView{}
	a.Models = []state.ComposerModel{{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5"}}

	sessCtl := sessionctl.New(a)
	var (
		sawLoading     bool
		sawMsgCount    int
		sawFirstText   string
		sawSecondText  string
		startTurnCount int
	)
	host := New(Deps{
		App:      a,
		Runtime:  rt,
		Sessions: sessCtl,
		StartTurn: func(view *state.SessionView, _ string, _ []llm.Content, _ bool, _ state.ComposerModel, _ delivery.TurnCause, _ ...llm.FileAttachment) bool {
			startTurnCount++
			sawLoading = view.Loading
			sawMsgCount = len(view.Messages)
			if len(view.Messages) >= 2 {
				sawFirstText = view.Messages[0].Text
				sawSecondText = view.Messages[1].Text
			}
			return true
		},
	})
	t.Cleanup(host.Close)

	turnID, err := host.StartSubsessionTurn(ctx, turncollab.TurnRequest{
		SessionID:       childSum.ID,
		ParentSessionID: parentSum.ID,
		Prompt:          "继续完成剩余检查",
		IsContinue:      true,
	})
	if err != nil || turnID == "" {
		t.Fatalf("StartSubsessionTurn failed: turnID=%q err=%v", turnID, err)
	}
	if startTurnCount != 1 || sawLoading || sawMsgCount != 2 || sawFirstText != "重启前任务指令" || sawSecondText != "重启前阶段结论" {
		t.Fatalf("StartSubsessionTurn must hydrate persisted history before StartTurn: calls=%d loading=%v count=%d msgs=[%q, %q]",
			startTurnCount, sawLoading, sawMsgCount, sawFirstText, sawSecondText)
	}
}

type stubSubsessionModel struct {
	onStream func(ctx context.Context)
}

func (m stubSubsessionModel) Stream(ctx context.Context, _ []llm.Message, _ func(string)) (llm.Message, error) {
	if m.onStream != nil {
		m.onStream(ctx)
	}
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: "ok"}},
		StopReason: llm.StopDone,
	}, nil
}

func TestSubsessionTurnIsLaunchNotHuman(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestState(t, store)

	uiCh := make(chan func(), 64)
	stopUI := make(chan struct{})
	uiDone := make(chan struct{})
	go func() {
		defer close(uiDone)
		for {
			select {
			case fn := <-uiCh:
				fn()
			case <-stopUI:
				return
			}
		}
	}()
	t.Cleanup(func() {
		close(stopUI)
		<-uiDone
	})
	rt.BindDispatch(func(fn func()) {
		select {
		case uiCh <- fn:
		case <-stopUI:
		}
	})

	parentSum, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "Parent"})
	if err != nil {
		t.Fatal(err)
	}
	spawnedSum, err := store.CreateWithOptions(ctx, session.CreateOptions{
		Title: "Spawned Worker",
		SpawnedFrom: &session.SpawnedFromInfo{
			SessionID: parentSum.ID,
			Name:      "worker",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	a.ReplaceSessionList([]session.Summary{parentSum, spawnedSum})
	a.Models = []state.ComposerModel{{
		Id:         "openai/gpt-5",
		ProviderID: "openai",
		ModelID:    "gpt-5",
		Name:       "GPT-5",
	}}

	type observedCause struct {
		canAutoSpawn bool
		hasCause     bool
		cause        delivery.TurnCause
	}
	observedCh := make(chan observedCause, 1)
	finishedCh := make(chan struct{}, 1)

	a.NewProviderModel = func(state.ComposerModel) agent.Model {
		return stubSubsessionModel{
			onStream: func(context.Context) {
				cause, has := rt.Collab.Causes().Current(spawnedSum.ID)
				observedCh <- observedCause{
					canAutoSpawn: rt.Collab.Causes().CanAutoSpawn(spawnedSum.ID),
					hasCause:     has,
					cause:        cause,
				}
			},
		}
	}

	sessCtl := sessionctl.New(a)
	turnCtl := turnctl.New(a, sessCtl)
	turnCtl.OnTurnFinished = func(sid, _ string) {
		if sid == spawnedSum.ID {
			select {
			case finishedCh <- struct{}{}:
			default:
			}
		}
	}
	host := New(Deps{
		App:       a,
		Runtime:   rt,
		Sessions:  sessCtl,
		Turns:     turnCtl,
		StartTurn: turnCtl.StartTurnAs,
	})
	t.Cleanup(host.Close)

	turnID, err := host.StartSubsessionTurn(ctx, turncollab.TurnRequest{
		SessionID:       spawnedSum.ID,
		ParentSessionID: parentSum.ID,
		Prompt:          "inspect repository status",
	})
	if err != nil || turnID == "" {
		t.Fatalf("StartSubsessionTurn failed: turnID=%q err=%v", turnID, err)
	}

	var obs observedCause
	select {
	case obs = <-observedCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for subsession model stream to observe turn cause")
	}
	select {
	case <-finishedCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for subsession turn completion")
	}

	if obs.canAutoSpawn {
		t.Fatalf("P0-5: subsession launch turn must not grant CanAutoSpawn (cause=%+v, has=%v)", obs.cause, obs.hasCause)
	}
	if !obs.hasCause || obs.cause.By != delivery.CauseLaunch || obs.cause.SourceID != parentSum.ID {
		t.Fatalf("subsession launch turn must record CauseLaunch with parent source: got has=%v cause=%+v wantSource=%q",
			obs.hasCause, obs.cause, parentSum.ID)
	}
}

type stubPeerApprovalOps struct {
	app *state.App
	rt  *state.Runtime
}

func (s stubPeerApprovalOps) LiveStatuses(ctx context.Context, sessionIDs []string) map[string]capext.PeerLiveInfo {
	out := make(map[string]capext.PeerLiveInfo, len(sessionIDs))
	_ = s.rt.CallUI(ctx, func() {
		for _, sid := range sessionIDs {
			for _, pa := range s.app.AgentRuntime.Approvals {
				if pa != nil && pa.Req.SessionID == sid {
					out[sid] = capext.PeerLiveInfo{WaitingApproval: true}
					break
				}
			}
		}
	})
	return out
}

func (stubPeerApprovalOps) OnLetterSent(delivery.PeerLetter, delivery.LetterReceipt) {}

func TestApprovalChangeReleasesReadySiblingReportImmediately(t *testing.T) {
	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestState(t, store)

	uiCh := make(chan func(), 64)
	stopUI := make(chan struct{})
	uiDone := make(chan struct{})
	go func() {
		defer close(uiDone)
		for {
			select {
			case fn := <-uiCh:
				fn()
			case <-stopUI:
				return
			}
		}
	}()
	t.Cleanup(func() {
		close(stopUI)
		<-uiDone
	})
	rt.BindDispatch(func(fn func()) {
		select {
		case uiCh <- fn:
		case <-stopUI:
		}
	})

	host := New(Deps{App: a, Runtime: rt})
	t.Cleanup(host.Close)

	releasedCh := make(chan delivery.SpawnedReportItem, 2)
	rt.Collab.SpawnedReports().SetEnqueue(func(item delivery.SpawnedReportItem) {
		releasedCh <- item
	})

	deps := capext.Deps{PeerOps: stubPeerApprovalOps{app: a, rt: rt}}
	host.BindCapextDeps(&deps, store)

	sr := rt.Collab.SpawnedReports()
	sr.RegisterSibling("origin-1", "sib-a", "Worker A")
	sr.RegisterSibling("origin-1", "sib-b", "Worker B")

	// sib-a 完成时 sib-b 仍在正常运行且未卡审，应当暂缓等待 sib-b。
	st := sr.MarkSiblingFinished(context.Background(), "sib-a")
	if !st.ShouldWait {
		t.Fatalf("sib-b 运行中且未卡审时应当暂缓 sib-a 汇报: %+v", st)
	}
	sr.Defer("origin-1", delivery.SpawnedReportItem{
		ID:        "rep-sib-a",
		OriginID:  "origin-1",
		SpawnedID: "sib-a",
		Title:     "Worker A",
		Status:    "done",
		Body:      "A finished",
		Wake:      true,
	})

	// 在主线程模拟 sib-b 进入人工审批并触发 SyncHumanWaitMetrics：不得主线程自锁，且须立即释放 sib-a 汇报并附带卡审兄弟尾注。
	synced := make(chan struct{})
	rt.Dispatch(func() {
		a.AgentRuntime.Approvals = append(a.AgentRuntime.Approvals, &state.PendingApproval{
			Req: agent.ApprovalRequest{ID: "ap-sib-b", SessionID: "sib-b", ToolName: "bash"},
		})
		a.SyncHumanWaitMetrics("sib-b", time.Now())
		close(synced)
	})
	select {
	case <-synced:
	case <-time.After(3 * time.Second):
		t.Fatal("SyncHumanWaitMetrics 在主线程触发 OnApprovalChanged 时发生死锁或超时")
	}

	select {
	case item := <-releasedCh:
		if item.ID != "rep-sib-a" || len(item.WaitingLabels) != 1 || !strings.Contains(item.WaitingLabels[0], "Worker B") {
			t.Fatalf("释放的汇报不符合预期: %+v", item)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("剩余唯一活跃兄弟进入审批态后，已就绪兄弟汇报未立即释放")
	}
}

func TestSubsessionAISteerNeverPromotesCauseHumanAndStopGuard(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestState(t, store)

	uiCh := make(chan func(), 128)
	stopUI := make(chan struct{})
	uiDone := make(chan struct{})
	go func() {
		defer close(uiDone)
		for {
			select {
			case fn := <-uiCh:
				fn()
			case <-stopUI:
				return
			}
		}
	}()
	t.Cleanup(func() {
		close(stopUI)
		<-uiDone
	})
	rt.BindDispatch(func(fn func()) {
		select {
		case uiCh <- fn:
		case <-stopUI:
		}
	})

	parentSum, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "Parent"})
	if err != nil {
		t.Fatal(err)
	}
	childSum, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ParentID: parentSum.ID,
		Owner:    "plume.subagents",
		Title:    "Child Worker",
	})
	if err != nil {
		t.Fatal(err)
	}
	a.ReplaceSessionList([]session.Summary{parentSum, childSum})
	a.Models = []state.ComposerModel{{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5", Name: "GPT-5"}}

	sessCtl := sessionctl.New(a)
	turnCtl := turnctl.New(a, sessCtl)
	host := New(Deps{App: a, Runtime: rt, Sessions: sessCtl, Turns: turnCtl, StartTurn: turnCtl.StartTurnAs})
	t.Cleanup(host.Close)

	// 1. 模拟正在运行的 CauseLaunch 子智能体会话，验证非人类插话走 DeliveryBus 且绝不升格 CauseHuman、不污染人类队列。
	canceled := atomic.Bool{}
	childView := &state.SessionView{
		Id:            childSum.ID,
		GroupExpanded: map[string]bool{},
		Cancel:        func() { canceled.Store(true) },
	}
	a.AttachSessionView(childSum.ID, childView)
	a.SyncAnyRunning()
	endTurn := rt.Agent.DeliveryBus().BeginTurn(childSum.ID)
	rt.Collab.Causes().Begin(childSum.ID, "turn-launch-1", delivery.TurnCause{
		By:       delivery.CauseLaunch,
		SourceID: parentSum.ID,
		PluginID: "plume.subagents",
	})

	steered, _, err := host.SteerSubsessionTurn(ctx, turncollab.SteerRequest{
		SessionID:       childSum.ID,
		ParentSessionID: parentSum.ID,
		CallerOwner:     "plume.subagents",
		Prompt:          "focus on edge cases only",
		TaskID:          "task-1",
	})
	if err != nil || !steered {
		t.Fatalf("运行中子会话非人类插话应成功受理: steered=%v err=%v", steered, err)
	}
	if len(childView.Queue) != 0 {
		t.Fatalf("非人类插话绝不能写入人类可编辑 view.Queue: %+v", childView.Queue)
	}
	if rt.Collab.Causes().CanAutoSpawn(childSum.ID) {
		t.Fatal("非人类插话后子会话绝不能被提权为 CauseHuman")
	}
	peeked, confirm, ok := rt.Agent.DeliveryBus().PeekSteered(childSum.ID)
	if !ok || peeked.Origin != turnctl.SubsessionSteerOrigin || peeked.FromPlugin != "plume.subagents" || peeked.Text != "focus on edge cases only" {
		t.Fatalf("DeliveryBus 插话项元数据不符合预期: ok=%v item=%+v", ok, peeked)
	}
	confirm()

	// 验证 turnhost.OnSteered 消费非人类插话项时同样不升格 CauseHuman，但消费人类项（Origin/FromPlugin 为空）仍正常升格。
	curReply := &state.ChatMessage{Id: 1}
	cb := turnhost.BuildTurnCallbacks(turnhost.CallbackDeps{
		App:                a,
		View:               childView,
		CurReply:           &curReply,
		SessionID:          childSum.ID,
		Update:             func(fn func()) { rt.Dispatch(fn) },
		UpdateAndNotify:    func(fn func()) { rt.Dispatch(fn) },
		NewMessage:         turnCtl.NewMessage,
		MarkWaitingRetries: func(*state.ChatMessage, string) {},
	})
	cb.OnSteered(peeked, 2)
	if rt.Collab.Causes().CanAutoSpawn(childSum.ID) {
		t.Fatal("cb.OnSteered 消费非人类子会话插话时绝不能调用 PromoteHumanSteer")
	}
	cb.OnSteered(session.QueueItem{ID: "q-human-1", Text: "human override", Steered: true}, 3)
	if !rt.Collab.Causes().CanAutoSpawn(childSum.ID) {
		t.Fatal("cb.OnSteered 消费人类插话时必须正常升格为 CauseHuman")
	}

	// 2. 卡人工审批态同时阻断 SteerSubsessionTurn 与 StopSessionExpectedTurnSync。
	addApprovalDone := make(chan struct{})
	rt.Dispatch(func() {
		a.AgentRuntime.Approvals = append(a.AgentRuntime.Approvals, &state.PendingApproval{
			Req: agent.ApprovalRequest{ID: "ap-child-1", SessionID: childSum.ID, ToolName: "bash"},
		})
		a.BumpApprovals()
		close(addApprovalDone)
	})
	<-addApprovalDone

	if !host.IsSessionWaitingApprovalSync(ctx, childSum.ID) {
		t.Fatal("IsSessionWaitingApprovalSync 必须返回 true")
	}
	if s2, _, sErr := host.SteerSubsessionTurn(ctx, turncollab.SteerRequest{
		SessionID:       childSum.ID,
		ParentSessionID: parentSum.ID,
		CallerOwner:     "plume.subagents",
		Prompt:          "should be blocked",
	}); sErr == nil || s2 {
		t.Fatalf("卡人工审批时必须拒绝非人类插话: steered=%v err=%v", s2, sErr)
	}
	if stopped, sErr := host.StopSessionExpectedTurnSync(ctx, childSum.ID, ""); sErr == nil || stopped {
		t.Fatalf("卡人工审批时必须拒绝 StopSessionExpectedTurnSync: stopped=%v err=%v", stopped, sErr)
	}

	// 3. 清除审批后：校验过期 expectedTurnID 拒绝停轮、不匹配停轮被阻断、匹配/空 expectedTurnID 成功停轮。
	clearApprovalDone := make(chan struct{})
	rt.Dispatch(func() {
		a.AgentRuntime.Approvals = nil
		a.BumpApprovals()
		close(clearApprovalDone)
	})
	<-clearApprovalDone

	if stopped, sErr := host.StopSessionExpectedTurnSync(ctx, childSum.ID, "turn-stale-999"); sErr == nil || stopped || canceled.Load() {
		t.Fatalf("expectedTurnID 不匹配时必须拒绝停轮: stopped=%v err=%v canceled=%v", stopped, sErr, canceled.Load())
	}
	if stopped, sErr := host.StopSessionExpectedTurnSync(ctx, childSum.ID, ""); sErr != nil || !stopped || !canceled.Load() {
		t.Fatalf("非卡审且合法停轮必须取消运行: stopped=%v err=%v canceled=%v", stopped, sErr, canceled.Load())
	}

	// 4. 目标落回空闲后：SteerSubsessionTurn 返回 steered=false, err=nil 供上层无缝回落普通 resume。
	idleDone := make(chan struct{})
	rt.Dispatch(func() {
		childView.Cancel = nil
		close(idleDone)
	})
	<-idleDone
	endTurn()

	steeredIdle, turnIdle, errIdle := host.SteerSubsessionTurn(ctx, turncollab.SteerRequest{
		SessionID:       childSum.ID,
		ParentSessionID: parentSum.ID,
		CallerOwner:     "plume.subagents",
		Prompt:          "fallback to resume",
	})
	if errIdle != nil || steeredIdle || turnIdle != "" {
		t.Fatalf("空闲态插话必须返回 steered=false, err=nil 触发无缝 resume 回落: steered=%v turn=%q err=%v", steeredIdle, turnIdle, errIdle)
	}
}
