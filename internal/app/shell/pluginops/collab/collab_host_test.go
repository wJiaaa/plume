package collab

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	chattranscript "plume/internal/app/chat/transcript"
	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/shell/turnctl"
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
	"plume/internal/plugin/runtime/capext/subsessions"
)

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
	if got := host.SelectedSubagentTaskID(parentID); got != "t-local" {
		t.Fatalf("SelectedSubagentTaskID 不符: got=%q", got)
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

	t.Run("on_session_created_dedupes_and_deleted_protects_running_view", func(t *testing.T) {
		store := newCollabTestStore(t)
		a, rt, _ := newCollabTestState(t, store)
		rt.BindDispatch(func(fn func()) { fn() })
		var reloaded atomic.Int32
		host := New(Deps{App: a, Runtime: rt, ReloadSessions: func() { reloaded.Add(1) }})
		t.Cleanup(host.Close)

		// 1. 已有较新摘要与活视图时，迟到的 OnSessionCreated 绝不覆盖新标题或替换视图指针。
		newer := session.Summary{ID: "child-live", ParentSessionID: "parent-1", Owner: collabsubagents.PluginID, Title: "User Renamed"}
		a.InsertSessionSummary(newer, 0)
		liveView, _ := a.EnsureSessionView(newer.ID)
		liveView.Messages = append(liveView.Messages, &state.ChatMessage{Text: "keep"})

		host.onSubsessionCreatedUI(session.Summary{ID: "child-live", ParentSessionID: "parent-1", Owner: collabsubagents.PluginID, Title: "Stale Title"})
		got, ok := a.FindSession("child-live")
		if !ok || got.Title != "User Renamed" || a.Views["child-live"] != liveView || len(liveView.Messages) != 1 {
			t.Fatalf("OnSessionCreated 不得用过期整行覆盖已有摘要或视图: sum=%+v view=%p msgs=%d", got, a.Views["child-live"], len(liveView.Messages))
		}

		// 2. OnSessionDeleted 对未启轮视图置 Disposed 并摘除，对已启轮活视图拒绝误摘并触发对账。
		idle := session.Summary{ID: "child-idle", ParentSessionID: "parent-1", Owner: collabsubagents.PluginID}
		a.InsertSessionSummary(idle, 0)
		idleView, _ := a.EnsureSessionView(idle.ID)
		host.onSubsessionDeletedUI(idle.ID)
		if !idleView.Disposed || a.Views[idle.ID] != nil {
			t.Fatalf("未启轮补偿视图应置 Disposed 并摘除: disposed=%v inMap=%v", idleView.Disposed, a.Views[idle.ID] != nil)
		}
		if _, still := a.FindSession(idle.ID); still {
			t.Fatal("OnSessionDeleted 后未启轮摘要应从列表移除")
		}

		liveView.Cancel = func() {}
		host.onSubsessionDeletedUI(newer.ID)
		if liveView.Disposed || a.Views[newer.ID] != liveView {
			t.Fatalf("存在活跃轮次的视图绝不可被补偿回调强摘: disposed=%v inMap=%v", liveView.Disposed, a.Views[newer.ID] == liveView)
		}
		if reloaded.Load() == 0 {
			t.Fatal("遇到已运行活视图时应触发对账重读")
		}
	})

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
			StartTurn: func(view *state.SessionView, _, _ string, _ []llm.Content, _ bool, _ state.ComposerModel, _ delivery.TurnCause, _ ...llm.FileAttachment) bool {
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
			StartTurn: func(_ *state.SessionView, _, _ string, _ []llm.Content, _ bool, _ state.ComposerModel, _ delivery.TurnCause, _ ...llm.FileAttachment) bool {
				startCalls.Add(1)
				return false
			},
		})
		t.Cleanup(host.Close)

		// 1. 已有活视图拒启：保留原视图不置 Disposed。
		if _, err := host.StartSubsessionTurn(ctx, subsessions.SubsessionTurnRequest{SessionID: childExisting.ID, ParentSessionID: parent.ID, Prompt: "hi"}); err == nil {
			t.Fatal("StartTurn 拒绝时必须返回错误")
		}
		if existingView.Disposed || a.Views[childExisting.ID] != existingView {
			t.Fatalf("拒启不得摘除原本已存在的活视图: disposed=%v same=%v", existingView.Disposed, a.Views[childExisting.ID] == existingView)
		}

		// 2. 临时新建视图拒启：置 Disposed 并摘除。
		if _, err := host.StartSubsessionTurn(ctx, subsessions.SubsessionTurnRequest{SessionID: childTransient.ID, ParentSessionID: parent.ID, Prompt: "hi"}); err == nil {
			t.Fatal("StartTurn 拒绝时必须返回错误")
		}
		if a.Views[childTransient.ID] != nil {
			t.Fatal("拒启必须摘除本次临时新建的视图")
		}

		// 3. 已释放视图：直接拒绝且绝不调用 StartTurn。
		callsBefore := startCalls.Load()
		existingView.Disposed = true
		if _, err := host.StartSubsessionTurn(ctx, subsessions.SubsessionTurnRequest{SessionID: childExisting.ID, ParentSessionID: parent.ID, Prompt: "hi"}); err == nil {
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

type manualCollabTimer struct{ stopped bool }

func (m *manualCollabTimer) Stop() bool {
	if m.stopped {
		return false
	}
	m.stopped = true
	return true
}

func TestCollabHubWiringGenerationAndCloseSuppression(t *testing.T) {
	dataDir := t.TempDir()
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })

	var pendingTimers []func()
	coord := delivery.NewCoordinator(delivery.CoordinatorOptions{
		Hub: delivery.CollabHubOptions{
			Window: time.Millisecond,
			AfterFunc: func(_ time.Duration, fn func()) delivery.Timer {
				mt := &manualCollabTimer{}
				pendingTimers = append(pendingTimers, func() {
					if !mt.stopped {
						fn()
					}
				})
				return mt
			},
		},
	})
	rt.Collab.Coordinator = coord
	rt.Collab.Waiters = coord

	var queuedDispatches []func()
	rt.BindDispatch(func(fn func()) {
		queuedDispatches = append(queuedDispatches, fn)
	})
	drainDispatches := func() int {
		n := 0
		for len(queuedDispatches) > 0 {
			batch := queuedDispatches
			queuedDispatches = nil
			for _, fn := range batch {
				fn()
				n++
			}
		}
		return n
	}
	fireTimers := func() {
		batch := pendingTimers
		pendingTimers = nil
		for _, fn := range batch {
			fn()
		}
	}

	a := &state.App{
		RT:      rt,
		DataDir: dataDir,
		Views:   map[string]*state.SessionView{},
		Models:  []state.ComposerModel{{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5"}},
	}
	a.InsertSessionSummary(session.Summary{ID: "parent-gen", Title: "Parent Gen"}, 0)

	sessCtl := sessionctl.New(a)
	turnCtl := turnctl.New(a, sessCtl)
	host := New(Deps{App: a, Runtime: rt, Sessions: sessCtl, Turns: turnCtl})
	t.Cleanup(host.Close)

	// 1. collab.Host 自身绝不得直接改写兄弟控制器 turns.WakeCollabSession 或 sessions.OnSessionLoaded。
	detachNil := host.WireCollabHub(nil)
	if turnCtl.WakeCollabSession != nil || sessCtl.OnSessionLoaded != nil {
		t.Fatalf("collab.Host.WireCollabHub 不得直接写入兄弟控制器回调: wake=%v loaded=%v",
			turnCtl.WakeCollabSession != nil, sessCtl.OnSessionLoaded != nil)
	}
	detachNil()

	// 2. 双次接线：gen1 先释放，gen2 接管，旧代 detach1 绝不误清 gen2，且世代号严格单调递增不归零。
	var rel1, rel2 atomic.Int32
	var active1, active2 func() bool
	detach1 := host.WireCollabHub(func(isActive func() bool, _ *delivery.CollabHub) func() {
		active1 = isActive
		return func() { rel1.Add(1) }
	})
	gen1 := host.hubWireGen.Load()
	if gen1 == 0 || !active1() {
		t.Fatalf("gen1 应激活且世代号非零: gen=%d active=%v", gen1, active1())
	}

	detach2 := host.WireCollabHub(func(isActive func() bool, _ *delivery.CollabHub) func() {
		active2 = isActive
		return func() { rel2.Add(1) }
	})
	gen2 := host.hubWireGen.Load()
	if rel1.Load() != 1 || active1() || !active2() || gen2 <= gen1 {
		t.Fatalf("双次接线应先释放 gen1 并单调推进至 gen2: rel1=%d active1=%v active2=%v gen1=%d gen2=%d",
			rel1.Load(), active1(), active2(), gen1, gen2)
	}

	// 旧代 detach1 重复调用必须幂等且不干扰 gen2。
	detach1()
	detach1()
	if rel1.Load() != 1 || rel2.Load() != 0 || !active2() {
		t.Fatalf("旧代 detach1 不得干扰 gen2: rel1=%d rel2=%d active2=%v", rel1.Load(), rel2.Load(), active2())
	}

	// 3. 在活跃期触发 OnWake 入队 rt.Dispatch，但在排空前调用 Close()；排空后旧唤醒必须是 no-op。
	hub := rt.Collab.Hub()
	hub.EnqueueReport(delivery.ReportItem{
		ID:        "rep-stale",
		SessionID: "parent-gen",
		ChildID:   "child-1",
		Title:     "Worker",
		Status:    "done",
		Summary:   "stale wake must not run",
	})
	fireTimers()
	if len(queuedDispatches) == 0 {
		t.Fatal("前置条件失败：活跃期 OnWake 应已入队 UI Dispatch")
	}
	host.Close()
	detach2()
	if rel2.Load() != 1 || active2() || host.hubWireGen.Load() <= gen2 {
		t.Fatalf("Close 后应释放 gen2 并单调推进世代号: rel2=%d active2=%v gen=%d",
			rel2.Load(), active2(), host.hubWireGen.Load())
	}
	drainDispatches()
	if hub.ReadyCount("parent-gen") == 0 || a.Views["parent-gen"] != nil {
		t.Fatalf("Close 后迟到 OnWake Dispatch 必须被屏蔽，不得消费批次或建视图: ready=%d view=%v",
			hub.ReadyCount("parent-gen"), a.Views["parent-gen"])
	}

	// 4. 在活跃期触发 OnAutoWakeLimitHit 入队 toast Dispatch，在排空前 detach3；排空后不得推送 Toast。
	var rel3 atomic.Int32
	detach3 := host.WireCollabHub(func(_ func() bool, _ *delivery.CollabHub) func() {
		return func() { rel3.Add(1) }
	})
	// 消费掉此前 report 并凑齐 AutoWakeLimit 轮连续自动唤醒（同因果链），使下一封信触发 OnAutoWakeLimitHit。
	if b, ok := hub.Claim("parent-gen", delivery.ClaimWake, delivery.InboundPolicyModeParity, "auto"); ok {
		hub.Ack(b)
	}
	const testChain = "chain-limit-test"
	for i := range delivery.AutoWakeLimit {
		hub.EnqueueLetter(delivery.PeerLetter{
			ID:            "let-warmup-" + string(rune('a'+i)),
			FromSessionID: "peer-1",
			ToSessionID:   "parent-gen",
			Text:          "ping",
			Chain:         testChain,
		})
		fireTimers()
		queuedDispatches = nil
		if b, ok := hub.Claim("parent-gen", delivery.ClaimWake, delivery.InboundPolicyModeParity, "auto"); ok {
			hub.Ack(b)
		}
	}
	hub.EnqueueLetter(delivery.PeerLetter{
		ID:            "let-limit-hit",
		FromSessionID: "peer-1",
		ToSessionID:   "parent-gen",
		Text:          "over limit",
		Chain:         testChain,
	})
	fireTimers()
	if len(queuedDispatches) == 0 {
		t.Fatal("前置条件失败：达到自动唤醒上限后 OnAutoWakeLimitHit 应入队 Dispatch")
	}
	detach3()
	if rel3.Load() != 1 {
		t.Fatalf("detach3 应触发 gen3 清理，got=%d", rel3.Load())
	}
	drainDispatches()
	if len(a.PendingToasts) != 0 {
		t.Fatalf("detach 后迟到 OnAutoWakeLimitHit Dispatch 不得再推送 Toast: toasts=%+v", a.PendingToasts)
	}

	// 5. 对已关闭的 Runtime 调用 WireCollabHub 必须经 rt.OnClose 同步回滚，不残留活跃绑定。
	rt.Close(time.Second, nil, nil)
	var relClosed atomic.Int32
	var activeClosed func() bool
	host.WireCollabHub(func(isActive func() bool, _ *delivery.CollabHub) func() {
		activeClosed = isActive
		return func() { relClosed.Add(1) }
	})
	if relClosed.Load() != 1 || activeClosed() {
		t.Fatalf("对已关闭 Runtime 接线必须立即回滚: rel=%d active=%v", relClosed.Load(), activeClosed())
	}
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
		StartTurn: func(view *state.SessionView, _, _ string, _ []llm.Content, _ bool, _ state.ComposerModel, _ delivery.TurnCause, _ ...llm.FileAttachment) bool {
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

	turnID, err := host.StartSubsessionTurn(ctx, subsessions.SubsessionTurnRequest{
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

	turnID, err := host.StartSubsessionTurn(ctx, subsessions.SubsessionTurnRequest{
		SessionID:       spawnedSum.ID,
		ParentSessionID: parentSum.ID,
		Prompt:          "inspect repository status",
		DisplayText:     "看一下仓库状态",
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
	// 界面显示 DisplayText，模型收到的仍是 Prompt。
	msgs, err := store.Messages(ctx, spawnedSum.ID)
	if err != nil || len(msgs) == 0 || msgs[0].Text() != "inspect repository status" || msgs[0].DisplayText != "看一下仓库状态" {
		t.Fatalf("subsession prompt must persist with its display text: msgs=%+v err=%v", msgs, err)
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

func TestPeerInboxMustAskHumanApproveRefuseRejudge(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestState(t, store)

	// 启动真实单线程 UI 泵，覆盖主线程与后台协程并发交互。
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

	targetSum, err := store.CreateWithOptions(ctx, session.CreateOptions{
		Title:          "Bypass Access Session",
		PermissionMode: string(agent.PermissionBypass),
	})
	if err != nil {
		t.Fatal(err)
	}
	a.Prefs.SetPermissionMode(string(agent.PermissionBypass))
	a.ReplaceSessionList([]session.Summary{targetSum})

	sessCtl := sessionctl.New(a)
	turnCtl := turnctl.New(a, sessCtl)
	host := New(Deps{App: a, Runtime: rt, Sessions: sessCtl, Turns: turnCtl})
	t.Cleanup(host.Close)
	detachHub := host.WireCollabHub(nil)
	t.Cleanup(detachHub)

	waitCond := func(desc string, fn func() bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			var ok bool
			done := make(chan struct{})
			rt.Dispatch(func() {
				ok = fn()
				close(done)
			})
			<-done
			if ok {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timeout waiting for: %s", desc)
	}

	findApproval := func(letterID string) *state.PendingApproval {
		wantID := peerLetterApprovalID(letterID)
		for _, pa := range a.AgentRuntime.Approvals {
			if pa != nil && pa.Req.ID == wantID {
				return pa
			}
		}
		return nil
	}

	hub := rt.Collab.Hub()
	ledger := rt.Collab.Ledger()

	// 1. Awaiting 来信必须浮现为 MustAskHuman=true、AllowAlways=false 的受保护审批卡，且被驱逐后保持 awaiting 并在会话重开时重挂。
	if _, err := hub.Submit(delivery.PeerLetter{
		ID:            "let-approve",
		FromSessionID: "sess-low",
		FromLabel:     "Low Perm",
		ToSessionID:   targetSum.ID,
		FromMode:      string(agent.PermissionAuto),
		Text:          "please check deployment",
		SentAt:        time.Now(),
	}, delivery.VerdictAwait, "mode_parity"); err != nil {
		t.Fatalf("submit awaiting letter: %v", err)
	}

	var paApprove *state.PendingApproval
	waitCond("let-approve 审批卡入队", func() bool {
		paApprove = findApproval("let-approve")
		return paApprove != nil
	})
	if paApprove.Kind != statewf.RequestKindApproval || !paApprove.Req.MustAskHuman || paApprove.Req.AllowAlways || paApprove.Req.ToolName != delivery.PeerLetterApprovalTool {
		t.Fatalf("待审来信卡必须是 MustAskHuman=true 受保护审批卡: %+v", paApprove.Req)
	}

	// 模拟视图驱逐（DismissApprovalsForSession）：不得误判为用户拒收，必须维持 awaiting，且重开会话时可重挂。
	evictDone := make(chan struct{})
	rt.Dispatch(func() {
		a.DismissApprovalsForSession(targetSum.ID)
		close(evictDone)
	})
	<-evictDone
	waitCond("驱逐后清理活跃卡句柄", func() bool {
		_, still := host.peerCards.Load("let-approve")
		return !still
	})
	if rec, ok := ledger.Get("let-approve"); !ok || rec.Fate != delivery.LetterAwaiting {
		t.Fatalf("视图驱逐后必须保持 LetterAwaiting，不得误拒: ok=%v rec=%+v", ok, rec)
	}
	host.SyncAwaitingForSession(targetSum.ID)
	waitCond("重开会话后重新浮现 let-approve 审批卡", func() bool {
		paApprove = findApproval("let-approve")
		return paApprove != nil
	})

	// 2. 用户放行（VerdictAllowOnce）后迁为 queued + Trusted=true 并进入 Hub。
	paApprove.RespCh <- agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce, Source: agent.SourceHuman}
	waitCond("放行后 let-approve 迁为 queued 并撤卡", func() bool {
		rec, ok := ledger.Get("let-approve")
		return ok && rec.Fate == delivery.LetterQueued && rec.Letter.Trusted && findApproval("let-approve") == nil
	})

	// 3. 用户拒收（VerdictDeny 且未驱逐）后迁为 refused("refused_by_user")。
	if _, err := hub.Submit(delivery.PeerLetter{
		ID:            "let-refuse",
		FromSessionID: "sess-low",
		FromLabel:     "Low Perm",
		ToSessionID:   targetSum.ID,
		FromMode:      string(agent.PermissionAsk),
		Text:          "untrusted request",
		SentAt:        time.Now(),
	}, delivery.VerdictAwait, "mode_parity"); err != nil {
		t.Fatalf("submit refuse letter: %v", err)
	}
	var paRefuse *state.PendingApproval
	waitCond("let-refuse 审批卡入队", func() bool {
		paRefuse = findApproval("let-refuse")
		return paRefuse != nil
	})
	paRefuse.RespCh <- agent.ApprovalDecision{Verdict: agent.VerdictDeny, Source: agent.SourceHuman}
	waitCond("拒收后 let-refuse 迁为 refused_by_user", func() bool {
		rec, ok := ledger.Get("let-refuse")
		return ok && rec.Fate == delivery.LetterRefused && rec.Reason == "refused_by_user" && findApproval("let-refuse") == nil
	})

	// 4. 将会话权限档位从 full 降为 auto 触发 RejudgeAllAwaitingOnUI -> 自动放行并撤卡。
	if _, err := hub.Submit(delivery.PeerLetter{
		ID:            "let-rejudge",
		FromSessionID: "sess-low",
		FromLabel:     "Low Perm",
		ToSessionID:   targetSum.ID,
		FromMode:      string(agent.PermissionAuto),
		Text:          "rejudge on permission mode downgrade",
		SentAt:        time.Now(),
	}, delivery.VerdictAwait, "mode_parity"); err != nil {
		t.Fatalf("submit rejudge letter: %v", err)
	}
	waitCond("let-rejudge 审批卡入队", func() bool { return findApproval("let-rejudge") != nil })
	rejudgeDone := make(chan struct{})
	rt.Dispatch(func() {
		a.Prefs.SetPermissionMode(string(agent.PermissionAuto))
		host.RejudgeAllAwaitingOnUI()
		close(rejudgeDone)
	})
	<-rejudgeDone
	waitCond("权限降档为 auto 后 Rejudge 自动放行并撤下审批卡", func() bool {
		rec, ok := ledger.Get("let-rejudge")
		return ok && rec.Fate == delivery.LetterQueued && findApproval("let-rejudge") == nil
	})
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

	steered, _, err := host.SteerSubsessionTurn(ctx, subsessions.SubsessionSteerRequest{
		SessionID:       childSum.ID,
		ParentSessionID: parentSum.ID,
		CallerPluginID:  "plume.subagents",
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
	if s2, _, sErr := host.SteerSubsessionTurn(ctx, subsessions.SubsessionSteerRequest{
		SessionID:       childSum.ID,
		ParentSessionID: parentSum.ID,
		CallerPluginID:  "plume.subagents",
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

	steeredIdle, turnIdle, errIdle := host.SteerSubsessionTurn(ctx, subsessions.SubsessionSteerRequest{
		SessionID:       childSum.ID,
		ParentSessionID: parentSum.ID,
		CallerPluginID:  "plume.subagents",
		Prompt:          "fallback to resume",
	})
	if errIdle != nil || steeredIdle || turnIdle != "" {
		t.Fatalf("空闲态插话必须返回 steered=false, err=nil 触发无缝 resume 回落: steered=%v turn=%q err=%v", steeredIdle, turnIdle, errIdle)
	}
}
