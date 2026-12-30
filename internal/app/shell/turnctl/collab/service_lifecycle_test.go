// service_lifecycle_test.go 验证 L3 原生协作核心服务的原子派生 LIFO 回滚、策略对等、任务归属校验、
// 删前捕获级联清理父队列、模块热停用全量收尾、CollabHub 单调世代、Offer 播尾等待、PeerInbox 审批及回调并发安全。
package collab

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/shell/turnctl"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	corescripts "plume/internal/core/workspace/project/scripts"
)

func TestSubsessionLaunchAtomicLIFORollbackForkAndDeleteReconcile(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestApp(t, store)

	parent, err := store.CreateWithOptions(ctx, session.CreateOptions{ProjectID: "proj-1", CWD: "/repo/app", Title: "Parent"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, parent.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "parent context message"}},
	}); err != nil {
		t.Fatal(err)
	}
	a.InsertSessionSummary(parent, 0)

	// 1. 失败注入在 StartTurn：校验 LIFO 逆序回滚移除工作树、清空角色策略、移除任务账本并删除 SQLite 会话（零孤儿）。
	var events []string
	var createdSID string
	svc := New(Deps{
		App:     a,
		Runtime: rt,
		Store:   store,
		CreateWorktree: func(_ context.Context, req WorktreeCreateRequest) (WorktreeCreateResult, error) {
			createdSID = req.SessionID
			events = append(events, "create_wt")
			return WorktreeCreateResult{CWD: "/wt/" + req.SessionID, Root: "/wt/" + req.SessionID, Branch: "plume/wt"}, nil
		},
		RemoveWorktree: func(_ context.Context, sid string) error {
			events = append(events, "remove_wt:"+sid)
			return nil
		},
		RunWorktreeInit: func(_ context.Context, _ corescripts.WorktreeInitRequest) error {
			events = append(events, "init_wt")
			return nil
		},
		StartTurn: func(_ *state.SessionView, _, _ string, _ []llm.Content, _ bool, _ pane.ComposerModel, _ delivery.TurnCause, _ ...llm.FileAttachment) bool {
			events = append(events, "start_turn_fail")
			return false
		},
	})
	t.Cleanup(svc.Close)

	_, launchErr := svc.Launch(ctx, LaunchRequest{
		CallerOwner:       "plume.subagents",
		ParentSessionID:   parent.ID,
		Owner:             "plume.subagents",
		CWD:               "/repo/app",
		Title:             "Rollback Worker",
		ForkFromSessionID: parent.ID,
		UseWorktree:       true,
		RunWorktreeInit:   true,
		ReportBack:        true,
		ReadOnly:          true,
		TaskID:            "task-rb-1",
		StartTurn:         true,
		Prompt:            "do work",
	})
	if launchErr == nil {
		t.Fatal("expected Launch failure when StartTurn rejects")
	}
	if createdSID == "" {
		t.Fatal("expected worktree created before rollback")
	}
	if _, err := store.Get(ctx, createdSID); err == nil {
		t.Fatalf("LIFO rollback leaked orphan session %s", createdSID)
	}
	if svc.RolePolicies().Has(createdSID) {
		t.Fatalf("LIFO rollback leaked role policy for %s", createdSID)
	}
	if _, ok := rt.Collab.Tasks().Get("task-rb-1"); ok {
		t.Fatal("LIFO rollback leaked task record task-rb-1")
	}
	if !slices.Contains(events, "remove_wt:"+createdSID) {
		t.Fatalf("LIFO rollback did not remove worktree: events=%v", events)
	}

	// 2. 正常派生 + Fork + StartTurn 成功：保留历史与 ReportBack 登记。
	var startedCount atomic.Int32
	svcOK := New(Deps{
		App:     a,
		Runtime: rt,
		Store:   store,
		StartTurn: func(_ *state.SessionView, _, _ string, _ []llm.Content, _ bool, _ pane.ComposerModel, _ delivery.TurnCause, _ ...llm.FileAttachment) bool {
			startedCount.Add(1)
			return true
		},
	})
	t.Cleanup(svcOK.Close)

	res, err := svcOK.Launch(ctx, LaunchRequest{
		CallerOwner:       "plume.subagents",
		ParentSessionID:   parent.ID,
		Owner:             "plume.subagents",
		CWD:               "/repo/app",
		Title:             "Healthy Fork",
		ForkFromSessionID: parent.ID,
		PermissionMode:    "auto",
		ApprovalScope:     "plume.subagents/team-1",
		PeerInbound:       "mode_parity",
		StartTurn:         true,
		Prompt:            "analyze",
	})
	if err != nil {
		t.Fatalf("healthy Launch failed: %v", err)
	}
	if startedCount.Load() != 1 {
		t.Fatalf("expected StartTurn called once, got=%d", startedCount.Load())
	}
	recs, err := store.Records(ctx, res.SessionID)
	if err != nil || len(recs) != 1 {
		t.Fatalf("expected forked history copied into child session: len=%d err=%v", len(recs), err)
	}
	childSum, err := store.Get(ctx, res.SessionID)
	if err != nil || childSum.PermissionMode != "auto" || childSum.ApprovalScope != "plume.subagents/team-1" || childSum.PeerInbound != "mode_parity" {
		t.Fatalf("persisted launch policy mismatch: sum=%+v err=%v", childSum, err)
	}

	// 3. 受限会话缺失策略时 Start 必须 fail-closed 拒绝；Start 尝试自报 accept 必须拒绝。
	restrictedChild, err := store.CreateWithOptions(ctx, session.CreateOptions{
		Owner:      "com.acme.bot",
		Title:      "Restricted Bot",
		Restricted: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svcOK.Start(ctx, StartRequest{
		CallerOwner: "com.acme.bot",
		SessionID:   restrictedChild.ID,
		Prompt:      "must fail closed",
	}); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("restricted session without role policy must fail-closed on Start, got=%v", err)
	}
	if _, err := svcOK.Start(ctx, StartRequest{
		SessionID:   res.SessionID,
		Prompt:      "try loosen",
		PeerInbound: "accept",
	}); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("Start with PeerInbound=accept must fail with ErrPermissionDenied, got=%v", err)
	}
}

func TestTaskLedgerOwnerEnforcementOnRegisterUpdateCancel(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestApp(t, store)
	svc := New(Deps{App: a, Runtime: rt, Store: store})
	t.Cleanup(svc.Close)

	// 1. 禁止插件冒充异主 Owner 注册任务。
	if _, _, err := svc.RegisterTask(ctx, "com.plugin.alpha", delivery.TaskRecord{
		ID:              "task-forged",
		ParentSessionID: "parent-1",
		Owner:           "com.plugin.beta",
		State:           delivery.TaskRunning,
	}); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("forging foreign owner in RegisterTask must fail with ErrPermissionDenied, got=%v", err)
	}

	// 2. 合法归属注册成功（queued 态以验证 AppendPrompt 与异主拒改）。
	saved, _, err := svc.RegisterTask(ctx, "com.plugin.alpha", delivery.TaskRecord{
		ID:              "task-alpha-1",
		ParentSessionID: "parent-1",
		ChildSessionID:  "child-alpha-1",
		State:           delivery.TaskQueued,
		Prompt:          "initial prompt",
	})
	if err != nil || saved.Owner != "com.plugin.alpha" {
		t.Fatalf("legitimate RegisterTask failed: saved=%+v err=%v", saved, err)
	}

	// 3. 异主插件不可借 RegisterTask 覆盖、不可 UpdateTask、不可 AppendPrompt、不可 CancelTask。
	if _, _, err := svc.RegisterTask(ctx, "com.plugin.beta", delivery.TaskRecord{
		ID:              "task-alpha-1",
		ParentSessionID: "parent-1",
		State:           delivery.TaskDone,
	}); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("overwriting another plugin's task via RegisterTask must fail, got=%v", err)
	}
	if _, _, err := svc.UpdateTask(ctx, "com.plugin.beta", UpdateTaskRequest{
		TaskID:       "task-alpha-1",
		State:        delivery.TaskDone,
		AppendPrompt: "injected prompt",
	}); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("foreign UpdateTask must fail with ErrPermissionDenied, got=%v", err)
	}
	if _, err := svc.CancelTask(ctx, "com.plugin.beta", CancelTaskRequest{
		TaskID: "task-alpha-1",
		Reason: "sabotage",
	}); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("foreign CancelTask must fail with ErrPermissionDenied, got=%v", err)
	}

	// 4. 归属插件自身更新与取消正常放行。
	updated, _, err := svc.UpdateTask(ctx, "com.plugin.alpha", UpdateTaskRequest{
		TaskID:       "task-alpha-1",
		AppendPrompt: "extra instructions",
	})
	if err != nil || !strings.Contains(updated.Prompt, "extra instructions") {
		t.Fatalf("owner UpdateTask failed: updated=%+v err=%v", updated, err)
	}
	cancelled, err := svc.CancelTask(ctx, "com.plugin.alpha", CancelTaskRequest{
		TaskID: "task-alpha-1",
		Reason: "done_by_owner",
	})
	if err != nil || cancelled.Cancelled != 1 {
		t.Fatalf("owner CancelTask failed: res=%+v err=%v", cancelled, err)
	}
}

func TestSessionDeleteCapturesParentAndPurgesParentQueue(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestApp(t, store)

	parent, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "Parent"})
	if err != nil {
		t.Fatal(err)
	}
	childA, err := store.CreateWithOptions(ctx, session.CreateOptions{ParentID: parent.ID, Owner: "plume.side-chat", Title: "Side A"})
	if err != nil {
		t.Fatal(err)
	}
	childB, err := store.CreateWithOptions(ctx, session.CreateOptions{ParentID: parent.ID, Owner: "plume.side-chat", Title: "Side B"})
	if err != nil {
		t.Fatal(err)
	}

	svc := New(Deps{App: a, Runtime: rt, Store: store})
	t.Cleanup(svc.Close)
	detach := svc.AttachRuntime(store, nil, nil)
	t.Cleanup(detach)

	// 在父会话排队两条分别源自 childA 与 childB 的队列项，并登记 childA 任务。
	enqA, err := svc.EnqueueParent(ctx, "plume.side-chat", ParentEnqueueRequest{
		ParentSessionID: parent.ID,
		ChildID:         childA.ID,
		TaskID:          "task-child-a",
		Text:            "from child A",
	})
	if err != nil {
		t.Fatalf("EnqueueParent A failed: %v", err)
	}
	enqB, err := svc.EnqueueParent(ctx, "plume.side-chat", ParentEnqueueRequest{
		ParentSessionID: parent.ID,
		ChildID:         childB.ID,
		TaskID:          "task-child-b",
		Text:            "from child B",
	})
	if err != nil {
		t.Fatalf("EnqueueParent B failed: %v", err)
	}
	if _, _, err := svc.RegisterTask(ctx, "plume.side-chat", delivery.TaskRecord{
		ID:              "task-child-a",
		ParentSessionID: parent.ID,
		ChildSessionID:  childA.ID,
		State:           delivery.TaskRunning,
	}); err != nil {
		t.Fatal(err)
	}

	// 删除子会话 childA：删前捕获的 ParentSessionID 经 OnDeletedWithInfo 级联清理父队列中属于 childA 的条目与任务，
	// 同时完好保留 childB 的父队列条目。
	if err := store.Delete(ctx, childA.ID); err != nil {
		t.Fatalf("store.Delete(childA) failed: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		items, lErr := store.ListQueue(ctx, parent.ID)
		if lErr == nil && len(items) == 1 && items[0].ID == enqB.QueueItemID {
			if _, still := rt.Collab.Tasks().Get("task-child-a"); !still {
				return
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	items, _ := store.ListQueue(ctx, parent.ID)
	t.Fatalf("deleting childA must cascade purge enqA(%s) and keep enqB(%s), got items=%+v", enqA.QueueItemID, enqB.QueueItemID, items)
}

func TestHotDisableModuleCleansRunningChildrenOffersTasksQueueAndBlocksWake(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestApp(t, store)

	const modID = "com.example.collab-mod"
	parent, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "Parent"})
	if err != nil {
		t.Fatal(err)
	}
	child, err := store.CreateWithOptions(ctx, session.CreateOptions{ParentID: parent.ID, Owner: modID, Title: "Running Child"})
	if err != nil {
		t.Fatal(err)
	}
	otherChild, err := store.CreateWithOptions(ctx, session.CreateOptions{ParentID: parent.ID, Owner: "com.other.mod", Title: "Other Child"})
	if err != nil {
		t.Fatal(err)
	}
	a.ReplaceSessionList([]session.Summary{parent, child, otherChild})

	// 模拟运行中子会话 Cancel 句柄 + 父会话 UI 队列。
	var childCanceled atomic.Bool
	childView, _ := a.EnsureSessionView(child.ID)
	childView.Cancel = func() { childCanceled.Store(true) }

	parentView, _ := a.EnsureSessionView(parent.ID)
	sessCtl := sessionctl.New(a)
	turnCtl := turnctl.New(a, sessCtl)
	svc := New(Deps{App: a, Runtime: rt, Store: store, Sessions: sessCtl, Turns: turnCtl})
	t.Cleanup(svc.Close)

	// 1. 登记活跃任务、挂起 Offer 审批、未出队父队列项、以及 CollabHub 就绪批次。
	if _, _, err := svc.RegisterTask(ctx, modID, delivery.TaskRecord{
		ID:              "task-mod-1",
		ParentSessionID: parent.ID,
		ChildSessionID:  child.ID,
		State:           delivery.TaskRunning,
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.OfferPending(ctx, OfferPendingRequest{
		OfferID:   "offer-mod-1",
		SessionID: parent.ID,
		Owner:     modID,
		Title:     "Pending offer from disabled module",
	}); err != nil {
		t.Fatalf("OfferPending failed: %v", err)
	}
	if len(a.AgentRuntime.Approvals()) != 1 {
		t.Fatalf("expected 1 pending offer approval, got=%d", len(a.AgentRuntime.Approvals()))
	}
	modQ, err := svc.EnqueueParent(ctx, modID, ParentEnqueueRequest{
		ParentSessionID: parent.ID,
		ChildID:         child.ID,
		Text:            "queued from disabled module",
	})
	if err != nil {
		t.Fatal(err)
	}
	otherQ, err := svc.EnqueueParent(ctx, "com.other.mod", ParentEnqueueRequest{
		ParentSessionID: parent.ID,
		ChildID:         otherChild.ID,
		Text:            "queued from unrelated module",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(parentView.Queue) != 2 {
		t.Fatalf("expected 2 items synced to parentView.Queue, got=%d", len(parentView.Queue))
	}

	rt.Collab.Hub().Restore(delivery.Batch{
		SessionID: child.ID,
		Items: []delivery.ReadyItem{{
			Kind: delivery.ReadyLetter,
			Letter: &delivery.PeerLetter{
				ID:            "let-mod-wake",
				FromSessionID: parent.ID,
				ToSessionID:   child.ID,
				Text:          "must not wake after disable",
			},
		}},
	}, false, "")

	// 2. 执行热停用收口。
	res := svc.HotDisableModule(ctx, modID)
	if !svc.IsModuleDisabled(modID) {
		t.Fatal("module must be marked disabled")
	}
	if !childCanceled.Load() || !slices.Contains(res.StoppedSessionIDs, child.ID) {
		t.Fatalf("HotDisableModule must cancel running child session: canceled=%v res=%+v", childCanceled.Load(), res)
	}
	if len(a.AgentRuntime.Approvals()) != 0 || !slices.Contains(res.WithdrawnOfferIDs, "offer-mod-1") {
		t.Fatalf("HotDisableModule must withdraw pending offers: approvals=%d res=%+v", len(a.AgentRuntime.Approvals()), res)
	}
	taskAfter, ok := rt.Collab.Tasks().Get("task-mod-1")
	if !ok || taskAfter.State != delivery.TaskStopped || taskAfter.StopReason != TaskStopModuleDisabled {
		t.Fatalf("HotDisableModule must converge active task to stopped(module_disabled): ok=%v task=%+v", ok, taskAfter)
	}
	sqlItems, err := store.ListQueue(ctx, parent.ID)
	if err != nil || len(sqlItems) != 1 || sqlItems[0].ID != otherQ.QueueItemID {
		t.Fatalf("HotDisableModule must purge mod queue(%s) and keep other(%s): sql=%+v err=%v", modQ.QueueItemID, otherQ.QueueItemID, sqlItems, err)
	}
	if len(parentView.Queue) != 1 || parentView.Queue[0].ID != otherQ.QueueItemID {
		t.Fatalf("HotDisableModule must remove mod queue item from UI view.Queue: %+v", parentView.Queue)
	}

	// 3. 停用后阻断 Launch、OfferPending 与自动唤醒。
	if _, err := svc.Launch(ctx, LaunchRequest{CallerOwner: modID, Owner: modID, Title: "blocked"}); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("Launch for disabled module must be blocked with ErrPermissionDenied, got=%v", err)
	}
	if err := svc.OfferPending(ctx, OfferPendingRequest{OfferID: "offer-after", SessionID: parent.ID, Owner: modID}); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("OfferPending for disabled module must be blocked with ErrPermissionDenied, got=%v", err)
	}
	childView.Cancel = nil
	// 既有子会话的 CollabHub 槽位已被 HotDisableModule 止停；另建同模块待唤醒会话验证 WakeCollabSessionOnUI 拒绝消费批次。
	freshChild := session.Summary{ID: "child-post-disable", ParentSessionID: parent.ID, Owner: modID, Title: "Post Disable"}
	a.InsertSessionSummary(freshChild, 0)
	rt.Collab.Hub().Restore(delivery.Batch{
		SessionID: freshChild.ID,
		Items: []delivery.ReadyItem{{
			Kind:   delivery.ReadyLetter,
			Letter: &delivery.PeerLetter{ID: "let-post-disable", FromSessionID: parent.ID, ToSessionID: freshChild.ID, Text: "blocked"},
		}},
	}, false, "")
	if rt.Collab.Hub().ReadyCount(freshChild.ID) != 1 {
		t.Fatalf("precondition: freshChild hub slot should have 1 ready item, got=%d", rt.Collab.Hub().ReadyCount(freshChild.ID))
	}
	svc.WakeCollabSessionOnUI(freshChild.ID)
	if rt.Collab.Hub().ReadyCount(freshChild.ID) != 1 || a.Views[freshChild.ID] != nil {
		t.Fatal("WakeCollabSessionOnUI must NOT consume ready batch or create view for a disabled module's session")
	}

	// 4. 重新启用后恢复可入队 Offer。
	svc.EnableModule(modID)
	if svc.IsModuleDisabled(modID) {
		t.Fatal("EnableModule must clear disabled state")
	}
	if err := svc.OfferPending(ctx, OfferPendingRequest{OfferID: "offer-re-enabled", SessionID: parent.ID, Owner: modID}); err != nil {
		t.Fatalf("OfferPending after EnableModule failed: %v", err)
	}
}

func TestOfferPendingWaitsForMountedReplyReveal(t *testing.T) {
	uiCh := make(chan func(), 64)
	rt := state.NewRuntime(state.RuntimeOptions{
		DataDir:  t.TempDir(),
		Dispatch: func(fn func()) { uiCh <- fn },
	})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	p := prefs.DefaultPreferences()
	p.ReduceMotion = "off"
	reply := &statetranscript.ChatMessage{
		Id:             2,
		Mine:           false,
		Text:           strings.Repeat("先向用户说明新开子会话的用途，", 24),
		Streamed:       true,
		RevealedPrefix: 12,
		Pace:           &anim.StreamPace{},
	}
	reply.AcquireLiveRevealMount()
	const sid = "sess-offer-reveal"
	view := &state.SessionView{
		Id: sid,
		Messages: []*statetranscript.ChatMessage{
			{Id: 1, Mine: true, Done: true, Text: "帮我拆个子任务"},
			reply,
		},
	}
	a := &state.App{
		RT:        rt,
		CurrentID: sid,
		Prefs:     prefs.NewStore(p),
		Views:     map[string]*state.SessionView{sid: view},
	}
	svc := New(Deps{App: a, Runtime: rt})
	t.Cleanup(svc.Close)

	errCh := make(chan error, 1)
	go func() {
		errCh <- svc.OfferPending(context.Background(), OfferPendingRequest{
			OfferID:    "offer-reveal-1",
			SessionID:  sid,
			ToolCallID: "tc-offer-1",
			Title:      "另开会话执行代码审计？",
		})
	}()

	drainUntil := func(desc string, cond func() bool) {
		t.Helper()
		deadline := time.NewTimer(2 * time.Second)
		defer deadline.Stop()
		for !cond() {
			select {
			case fn := <-uiCh:
				fn()
			case <-deadline.C:
				t.Fatalf("等待超时: %s", desc)
			}
		}
	}

	drainUntil("等待另开会话卡触发快收尾", func() bool { return reply.RevealGate.FastTail })
	for {
		select {
		case fn := <-uiCh:
			fn()
		default:
			goto drained
		}
	}
drained:
	if len(a.AgentRuntime.Approvals()) != 0 {
		t.Fatalf("流式正文尚未播完前另开会话询问卡不应提前入队，got=%d", len(a.AgentRuntime.Approvals()))
	}

	reply.Pace = nil
	reply.RevealedPrefix = len(reply.Text)
	reply.SetLiveRevealSettled(true, nil)

	drainUntil("等待播完后另开会话卡入队", func() bool {
		approvals := a.AgentRuntime.Approvals()
		return len(approvals) == 1 && approvals[0].Kind == statewf.RequestKindOffer
	})
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("OfferPending 应成功返回，got=%v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("等待 OfferPending 返回超时")
	}
}

type manualCollabTimer struct{ stopped bool }

func (m *manualCollabTimer) Stop() bool {
	if m.stopped {
		return false
	}
	m.stopped = true
	return true
}

func TestCollabHubWiringGenerationAndViewProtection(t *testing.T) {
	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestApp(t, store)

	// 1. onSubsessionCreatedUI 不覆盖较新摘要/活视图，onSubsessionDeletedUI 保护运行中视图。
	var reloaded atomic.Int32
	svcView := New(Deps{App: a, Runtime: rt, ReloadSessions: func() { reloaded.Add(1) }})
	t.Cleanup(svcView.Close)

	newer := session.Summary{ID: "child-live", ParentSessionID: "parent-1", Owner: "plume.subagents", Title: "User Renamed"}
	a.InsertSessionSummary(newer, 0)
	liveView, _ := a.EnsureSessionView(newer.ID)
	liveView.Messages = append(liveView.Messages, &statetranscript.ChatMessage{Text: "keep"})
	svcView.onSubsessionCreatedUI(session.Summary{ID: "child-live", ParentSessionID: "parent-1", Owner: "plume.subagents", Title: "Stale"})
	got, ok := a.FindSession("child-live")
	if !ok || got.Title != "User Renamed" || a.Views["child-live"] != liveView || len(liveView.Messages) != 1 {
		t.Fatalf("onSubsessionCreatedUI overwrote live session/view: sum=%+v msgs=%d", got, len(liveView.Messages))
	}
	idle := session.Summary{ID: "child-idle", ParentSessionID: "parent-1", Owner: "plume.subagents"}
	a.InsertSessionSummary(idle, 0)
	idleView, _ := a.EnsureSessionView(idle.ID)
	svcView.onSubsessionDeletedUI(idle.ID)
	if !idleView.Disposed || a.Views[idle.ID] != nil {
		t.Fatal("idle view must be disposed and detached on delete")
	}
	liveView.Cancel = func() {}
	svcView.onSubsessionDeletedUI(newer.ID)
	if liveView.Disposed || a.Views[newer.ID] != liveView || reloaded.Load() == 0 {
		t.Fatal("running view must never be detached on rollback delete and must trigger reload")
	}

	// 2. WireCollabHub 单调世代号、旧代 detach 不误清、Close 屏蔽迟到 Dispatch。
	dataDir2 := t.TempDir()
	rt2 := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir2})
	t.Cleanup(func() { rt2.Close(time.Second, nil, nil) })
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
	rt2.Collab.Coordinator = coord
	rt2.Collab.Waiters = coord
	var queuedDispatches []func()
	rt2.BindDispatch(func(fn func()) { queuedDispatches = append(queuedDispatches, fn) })

	a2 := &state.App{
		RT:      rt2,
		DataDir: dataDir2,
		Views:   map[string]*state.SessionView{},
	}
	a2.ReplaceModels([]pane.ComposerModel{{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5"}})
	a2.InsertSessionSummary(session.Summary{ID: "parent-gen", Title: "Parent Gen"}, 0)
	sessCtl := sessionctl.New(a2)
	turnCtl := turnctl.New(a2, sessCtl)
	svc := New(Deps{App: a2, Runtime: rt2, Sessions: sessCtl, Turns: turnCtl})
	t.Cleanup(svc.Close)

	var rel1, rel2 atomic.Int32
	var active1, active2 func() bool
	detach1 := svc.WireCollabHub(func(isActive func() bool, _ *delivery.CollabHub) func() {
		active1 = isActive
		return func() { rel1.Add(1) }
	})
	gen1 := svc.hubWireGen.Load()
	detach2 := svc.WireCollabHub(func(isActive func() bool, _ *delivery.CollabHub) func() {
		active2 = isActive
		return func() { rel2.Add(1) }
	})
	gen2 := svc.hubWireGen.Load()
	if rel1.Load() != 1 || active1() || !active2() || gen2 <= gen1 {
		t.Fatalf("expected monotonic hub gen transition: rel1=%d active1=%v active2=%v gen1=%d gen2=%d",
			rel1.Load(), active1(), active2(), gen1, gen2)
	}
	detach1()
	if rel2.Load() != 0 || !active2() {
		t.Fatal("stale detach1 must not disturb gen2")
	}

	coord.Hub().EnqueueReport(delivery.ReportItem{
		ID: "rep-stale", SessionID: "parent-gen", ChildID: "c1", Title: "Worker", Status: "done", Summary: "stale report",
	})
	for _, fn := range pendingTimers {
		fn()
	}
	pendingTimers = nil
	svc.Close()
	detach2()
	if rel2.Load() != 1 || active2() || svc.hubWireGen.Load() <= gen2 {
		t.Fatal("Close must release gen2 and advance generation")
	}
	for _, fn := range queuedDispatches {
		fn()
	}
	if coord.Hub().ReadyCount("parent-gen") == 0 || a2.Views["parent-gen"] != nil {
		t.Fatal("stale OnWake dispatch after Close must be ignored")
	}

	// 3. OnAutoWakeLimitHit 保留接收事件、UI Dispatch 执行与点击 onJump 三次世代守卫。
	var limitEvents []struct {
		sid    string
		title  string
		limit  int
		onJump func()
	}
	var limitDispatches []func()
	dataDir3 := t.TempDir()
	rt3 := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir3})
	t.Cleanup(func() { rt3.Close(time.Second, nil, nil) })
	rt3.BindDispatch(func(fn func()) { limitDispatches = append(limitDispatches, fn) })
	a3 := &state.App{RT: rt3, DataDir: dataDir3, Views: map[string]*state.SessionView{}}
	a3.InsertSessionSummary(session.Summary{ID: "s-limit", Title: "Limit Session"}, 0)
	sessCtl3 := sessionctl.New(a3)
	svc3 := New(Deps{
		App:      a3,
		Runtime:  rt3,
		Sessions: sessCtl3,
		OnAutoWakeLimitHit: func(sid, title string, limit int, onJump func()) {
			limitEvents = append(limitEvents, struct {
				sid    string
				title  string
				limit  int
				onJump func()
			}{sid: sid, title: title, limit: limit, onJump: onJump})
		},
	})
	t.Cleanup(svc3.Close)
	var limitActive atomic.Bool
	limitActive.Store(true)
	cb := svc3.buildHubCallbacks(limitActive.Load)
	cb.OnAutoWakeLimitHit("s-limit")
	limitActive.Store(false)
	cb.OnAutoWakeLimitHit("s-limit")
	if len(limitDispatches) != 1 {
		t.Fatalf("接收事件时失活应跳过 Dispatch，got=%d", len(limitDispatches))
	}
	limitDispatches[0]()
	if len(limitEvents) != 0 {
		t.Fatalf("UI Dispatch 执行时失活应丢弃超限回调，got=%d", len(limitEvents))
	}
	limitActive.Store(true)
	cb.OnAutoWakeLimitHit("s-limit")
	limitDispatches[1]()
	if len(limitEvents) != 1 || limitEvents[0].sid != "s-limit" || limitEvents[0].title != "Limit Session" || limitEvents[0].limit != delivery.AutoWakeLimit {
		t.Fatalf("活跃世代应透传会话标题与上限，got=%+v", limitEvents)
	}
	limitActive.Store(false)
	limitEvents[0].onJump()
	if a3.CurrentID != "" {
		t.Fatalf("点击旧代 Toast onJump 必须被世代守卫拦截，got current=%q", a3.CurrentID)
	}
}

func TestPeerInboxMustAskHumanApproveRefuseAndRejudge(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestApp(t, store)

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
		Title:          "Bypass Session",
		PermissionMode: string(agent.PermissionBypass),
	})
	if err != nil {
		t.Fatal(err)
	}
	a.Prefs.SetPermissionMode(string(agent.PermissionBypass))
	a.ReplaceSessionList([]session.Summary{targetSum})

	sessCtl := sessionctl.New(a)
	turnCtl := turnctl.New(a, sessCtl)
	svc := New(Deps{App: a, Runtime: rt, Sessions: sessCtl, Turns: turnCtl})
	t.Cleanup(svc.Close)
	detachHub := svc.WireCollabHub(nil)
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
		for _, pa := range a.AgentRuntime.Approvals() {
			if pa != nil && pa.Req.ID == wantID {
				return pa
			}
		}
		return nil
	}

	hub := rt.Collab.Hub()
	ledger := rt.Collab.Ledger()

	if _, err := hub.Submit(delivery.PeerLetter{
		ID: "let-approve", FromSessionID: "sess-low", FromLabel: "Low Perm",
		ToSessionID: targetSum.ID, FromMode: string(agent.PermissionAuto), Text: "check deploy", SentAt: time.Now(),
	}, delivery.VerdictAwait, "mode_parity"); err != nil {
		t.Fatalf("submit awaiting letter: %v", err)
	}
	var paApprove *state.PendingApproval
	waitCond("let-approve card", func() bool { paApprove = findApproval("let-approve"); return paApprove != nil })
	if paApprove.Kind != statewf.RequestKindApproval || !paApprove.Req.MustAskHuman || paApprove.Req.AllowAlways {
		t.Fatalf("peer inbox card must require human approval without AllowAlways: %+v", paApprove.Req)
	}

	// 驱逐不误拒，重挂恢复，放行迁为 queued + Trusted。
	evictDone := make(chan struct{})
	rt.Dispatch(func() { a.DismissApprovalsForSession(targetSum.ID); close(evictDone) })
	<-evictDone
	waitCond("evicted card handle cleared", func() bool { _, still := svc.peerCards.Load("let-approve"); return !still })
	if rec, ok := ledger.Get("let-approve"); !ok || rec.Fate != delivery.LetterAwaiting {
		t.Fatalf("eviction must preserve awaiting state: ok=%v rec=%+v", ok, rec)
	}
	svc.SyncAwaitingForSession(targetSum.ID)
	waitCond("re-surfaced card", func() bool { paApprove = findApproval("let-approve"); return paApprove != nil })
	paApprove.RespCh <- agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce, Source: agent.SourceHuman}
	waitCond("approved -> queued", func() bool {
		rec, ok := ledger.Get("let-approve")
		return ok && rec.Fate == delivery.LetterQueued && rec.Letter.Trusted && findApproval("let-approve") == nil
	})

	// 权限降档触发 RejudgeAllAwaitingOnUI 自动放行。
	if _, err := hub.Submit(delivery.PeerLetter{
		ID: "let-rejudge", FromSessionID: "sess-low", FromLabel: "Low Perm",
		ToSessionID: targetSum.ID, FromMode: string(agent.PermissionAuto), Text: "rejudge", SentAt: time.Now(),
	}, delivery.VerdictAwait, "mode_parity"); err != nil {
		t.Fatalf("submit rejudge letter: %v", err)
	}
	waitCond("let-rejudge card", func() bool { return findApproval("let-rejudge") != nil })
	rejudgeDone := make(chan struct{})
	rt.Dispatch(func() {
		a.Prefs.SetPermissionMode(string(agent.PermissionAuto))
		svc.RejudgeAllAwaitingOnUI()
		close(rejudgeDone)
	})
	<-rejudgeDone
	waitCond("rejudge -> queued", func() bool {
		rec, ok := ledger.Get("let-rejudge")
		return ok && rec.Fate == delivery.LetterQueued && findApproval("let-rejudge") == nil
	})
}

func TestInjectedRuntimeCallbacksConcurrentSafety(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestApp(t, store)
	top, err := store.CreateWithOptions(ctx, session.CreateOptions{ProjectID: "p1", CWD: "/repo", Title: "Top"})
	if err != nil {
		t.Fatal(err)
	}

	svc := New(Deps{
		App:     a,
		Runtime: rt,
		Store:   store,
		ListTools: func(context.Context, string) ([]ToolMetaSummary, error) {
			return []ToolMetaSummary{{Name: "read"}, {Name: "bash", Category: "shell"}}, nil
		},
		PeerLiveStatuses: func(context.Context, []string) map[string]PeerLiveInfo {
			return map[string]PeerLiveInfo{top.ID: {Permission: "auto"}}
		},
		PeerOnLetterSent: func(delivery.PeerLetter, delivery.LetterReceipt) {},
	})
	t.Cleanup(svc.Close)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 50 {
			_, _ = svc.ListTools(ctx, ListToolsRequest{SessionID: top.ID, ReadOnly: true})
		}
	}()
	go func() {
		defer wg.Done()
		for range 50 {
			_, _ = svc.PeerList(ctx, top.ID, PeerListRequest{})
		}
	}()
	wg.Wait()
}

func TestApplyLaunchRoleAndTaskHandlesNilRolesAndForwardsBranch(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestApp(t, store)
	parent, err := store.CreateWithOptions(ctx, session.CreateOptions{ProjectID: "p1", CWD: "/repo", Title: "Parent"})
	if err != nil {
		t.Fatal(err)
	}
	var gotBranch string
	svc := New(Deps{
		App:     a,
		Runtime: rt,
		Store:   store,
		CreateWorktree: func(_ context.Context, req WorktreeCreateRequest) (WorktreeCreateResult, error) {
			gotBranch = req.Branch
			return WorktreeCreateResult{CWD: "/wt", Root: "/wt", Branch: req.Branch}, nil
		},
	})
	t.Cleanup(svc.Close)
	svc.roles = nil

	res, err := svc.Launch(ctx, LaunchRequest{
		CallerOwner:     "plume.custom",
		ParentSessionID: parent.ID,
		CWD:             "/repo",
		UseWorktree:     true,
		WorktreeBranch:  "feat/custom-branch",
	})
	if err != nil {
		t.Fatalf("Launch with nil roles failed: %v", err)
	}
	if gotBranch != "feat/custom-branch" || res.WorktreeBranch != "feat/custom-branch" {
		t.Fatalf("expected custom worktree branch forwarded, got req=%q res=%q", gotBranch, res.WorktreeBranch)
	}
}

func TestLaunchWithForkDefersEmptySessionViewUntilHydration(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestApp(t, store)

	// 用单 goroutine 通道模拟真实主 UI 事件循环，避免同步内联 Dispatch 在并发水合回包时与 CallUI 竞争。
	uiCh := make(chan func(), 64)
	uiDone := make(chan struct{})
	go func() {
		defer close(uiDone)
		for fn := range uiCh {
			if fn != nil {
				fn()
			}
		}
	}()
	rt.BindDispatch(func(fn func()) { uiCh <- fn })
	t.Cleanup(func() {
		rt.Close(time.Second, nil, nil)
		close(uiCh)
		<-uiDone
	})

	parent, err := store.CreateWithOptions(ctx, session.CreateOptions{ProjectID: "p1", CWD: "/repo", Title: "Parent"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, parent.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "forked context seed"}},
	}); err != nil {
		t.Fatal(err)
	}

	sessCtl := sessionctl.New(a)
	var hydratedOnStart atomic.Int32
	svc := New(Deps{
		App:      a,
		Runtime:  rt,
		Store:    store,
		Sessions: sessCtl,
		StartTurn: func(view *state.SessionView, _, _ string, _ []llm.Content, _ bool, _ pane.ComposerModel, _ delivery.TurnCause, _ ...llm.FileAttachment) bool {
			hydratedOnStart.Store(int32(len(view.Messages)))
			return true
		},
	})
	t.Cleanup(svc.Close)

	// 1. 不启动首轮的 Fork 派生：插入带真实 MessageCount 的摘要，但严禁预建空 SessionView。
	resDeferred, err := svc.Launch(ctx, LaunchRequest{
		CallerOwner:       "plume.subagents",
		ParentSessionID:   parent.ID,
		Owner:             "plume.subagents",
		CWD:               "/repo",
		Title:             "Deferred Fork",
		ForkFromSessionID: parent.ID,
	})
	if err != nil {
		t.Fatalf("deferred fork Launch failed: %v", err)
	}
	var (
		preView *state.SessionView
		sum     session.Summary
		ok      bool
	)
	rt.CallUI(ctx, func() {
		preView = a.Views[resDeferred.SessionID]
		sum, ok = a.FindSession(resDeferred.SessionID)
	})
	if preView != nil {
		t.Fatalf("Launch with ForkFromSessionID must not pre-create empty SessionView: %+v", preView)
	}
	if !ok || sum.MessageCount != 1 || sum.ForkedFrom != parent.ID {
		t.Fatalf("forked summary must reflect copied history count=1 and ForkedFrom=%q, got=%+v ok=%v", parent.ID, sum, ok)
	}
	if err := sessCtl.EnsureSessionLoaded(ctx, resDeferred.SessionID); err != nil {
		t.Fatalf("EnsureSessionLoaded failed: %v", err)
	}
	var hydratedCount int
	var hydratedText string
	rt.CallUI(ctx, func() {
		if v := a.Views[resDeferred.SessionID]; v != nil {
			hydratedCount = len(v.Messages)
			if hydratedCount > 0 {
				hydratedText = v.Messages[0].Text
			}
		}
	})
	if hydratedCount != 1 || hydratedText != "forked context seed" {
		t.Fatalf("EnsureSessionLoaded must hydrate forked history from SQLite, got count=%d text=%q", hydratedCount, hydratedText)
	}

	// 2. 启动首轮的 Fork 派生：StartSubsessionTurn 在发首轮前必须看到已水合的 Fork 历史而非空视图。
	resStarted, err := svc.Launch(ctx, LaunchRequest{
		CallerOwner:       "plume.subagents",
		ParentSessionID:   parent.ID,
		Owner:             "plume.subagents",
		CWD:               "/repo",
		Title:             "Started Fork",
		ForkFromSessionID: parent.ID,
		StartTurn:         true,
		Prompt:            "continue from fork",
	})
	if err != nil {
		t.Fatalf("started fork Launch failed: %v", err)
	}
	if hydratedOnStart.Load() != 1 {
		t.Fatalf("StartTurn for forked launch must receive hydrated history (1 msg), got=%d (sid=%s)", hydratedOnStart.Load(), resStarted.SessionID)
	}
}
