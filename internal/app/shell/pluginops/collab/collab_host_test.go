package collab

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/shell/turnctl"
	turncollab "plume/internal/app/shell/turnctl/collab"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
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
		Models: []pane.ComposerModel{
			{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5", Name: "GPT-5"},
		},
		ModelIdx: 0,
	}
	return a, rt, reg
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

		svc := turncollab.New(turncollab.Deps{
			App:            a,
			Runtime:        rt,
			Store:          store,
			ReloadSessions: func() { reconciled.Add(1) },
			StartTurn: func(view *state.SessionView, _, _ string, _ []llm.Content, _ bool, _ pane.ComposerModel, _ delivery.TurnCause, _ ...llm.FileAttachment) bool {
				// 触发 StartTurn 拒启前关闭 store，使 LIFO 删库补偿失败并走 OnSessionReconcile。
				_ = store.Close()
				return false
			},
		})
		t.Cleanup(svc.Close)
		host := New(Deps{Service: svc})

		var capDeps capext.Deps
		capDeps.CollabSubsessionOps = host.SubsessionOps()
		capDeps.PeerSessionOps = host.PeerOps()
		_, launchErr := capDeps.CollabSubsessionOps.Launch(ctx, pluginapi.SubsessionLaunchRequest{
			ParentSessionID: parent.ID,
			Owner:           "plume.subagents",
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
		childExisting, err := store.CreateWithOptions(ctx, session.CreateOptions{ParentID: parent.ID, Owner: "plume.subagents"})
		if err != nil {
			t.Fatal(err)
		}
		childTransient, err := store.CreateWithOptions(ctx, session.CreateOptions{ParentID: parent.ID, Owner: "plume.subagents"})
		if err != nil {
			t.Fatal(err)
		}
		a.InsertSessionSummary(parent, 0)
		a.InsertSessionSummary(childExisting, 0)
		a.InsertSessionSummary(childTransient, 0)
		existingView, _ := a.EnsureSessionView(childExisting.ID)

		var startCalls atomic.Int32
		svc := turncollab.New(turncollab.Deps{
			App:     a,
			Runtime: rt,
			StartTurn: func(_ *state.SessionView, _, _ string, _ []llm.Content, _ bool, _ pane.ComposerModel, _ delivery.TurnCause, _ ...llm.FileAttachment) bool {
				startCalls.Add(1)
				return false
			},
		})
		t.Cleanup(svc.Close)

		// 1. 已有活视图拒启：保留原视图不置 Disposed。
		if _, err := svc.StartSubsessionTurn(ctx, turncollab.TurnRequest{SessionID: childExisting.ID, ParentSessionID: parent.ID, Prompt: "hi"}); err == nil {
			t.Fatal("StartTurn 拒绝时必须返回错误")
		}
		if existingView.Disposed || a.Views[childExisting.ID] != existingView {
			t.Fatalf("拒启不得摘除原本已存在的活视图: disposed=%v same=%v", existingView.Disposed, a.Views[childExisting.ID] == existingView)
		}

		// 2. 临时新建视图拒启：置 Disposed 并摘除。
		if _, err := svc.StartSubsessionTurn(ctx, turncollab.TurnRequest{SessionID: childTransient.ID, ParentSessionID: parent.ID, Prompt: "hi"}); err == nil {
			t.Fatal("StartTurn 拒绝时必须返回错误")
		}
		if a.Views[childTransient.ID] != nil {
			t.Fatal("拒启必须摘除本次临时新建的视图")
		}

		// 3. 已释放视图：直接拒绝且绝不调用 StartTurn。
		callsBefore := startCalls.Load()
		existingView.Disposed = true
		if _, err := svc.StartSubsessionTurn(ctx, turncollab.TurnRequest{SessionID: childExisting.ID, ParentSessionID: parent.ID, Prompt: "hi"}); err == nil {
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
			Models:  []pane.ComposerModel{{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5"}},
		}
		a.InsertSessionSummary(session.Summary{ID: "parent-wake", Title: "Parent"}, 0)
		a.InsertSessionSummary(session.Summary{ID: "archived-wake", Title: "Archived", Archived: true}, 0)

		sessCtl := sessionctl.New(a)
		turnCtl := turnctl.New(a, sessCtl)
		svc := turncollab.New(turncollab.Deps{App: a, Runtime: rt, Sessions: sessCtl, Turns: turnCtl})
		t.Cleanup(svc.Close)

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

		svc.WakeCollabSessionOnUI("parent-wake")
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
		svc.WakeCollabSessionOnUI("parent-wake")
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
		svc.WakeCollabSessionOnUI("archived-wake")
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
		Owner:    "plume.subagents",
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
	a.Models = []pane.ComposerModel{{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5"}}

	sessCtl := sessionctl.New(a)
	var (
		sawLoading     bool
		sawMsgCount    int
		sawFirstText   string
		sawSecondText  string
		startTurnCount int
	)
	svc := turncollab.New(turncollab.Deps{
		App:      a,
		Runtime:  rt,
		Sessions: sessCtl,
		StartTurn: func(view *state.SessionView, _, _ string, _ []llm.Content, _ bool, _ pane.ComposerModel, _ delivery.TurnCause, _ ...llm.FileAttachment) bool {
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
	t.Cleanup(svc.Close)

	turnID, err := svc.StartSubsessionTurn(ctx, turncollab.TurnRequest{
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
	a.Models = []pane.ComposerModel{{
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

	a.NewProviderModel = func(pane.ComposerModel) agent.Model {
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
	svc := turncollab.New(turncollab.Deps{
		App:       a,
		Runtime:   rt,
		Sessions:  sessCtl,
		Turns:     turnCtl,
		StartTurn: turnCtl.StartTurnAs,
	})
	t.Cleanup(svc.Close)

	turnID, err := svc.StartSubsessionTurn(ctx, turncollab.TurnRequest{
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

	peerOps := stubPeerApprovalOps{app: a, rt: rt}
	rt.Collab.SetApprovalProbe(func(ctx context.Context, sessionIDs []string) map[string]bool {
		live := peerOps.LiveStatuses(ctx, sessionIDs)
		if len(live) == 0 {
			return nil
		}
		waiting := make(map[string]bool, len(live))
		for sid, info := range live {
			if info.WaitingApproval {
				waiting[sid] = true
			}
		}
		return waiting
	})
	svc := turncollab.New(turncollab.Deps{App: a, Runtime: rt, Store: store})
	t.Cleanup(svc.Close)

	releasedCh := make(chan delivery.SpawnedReportItem, 2)
	rt.Collab.SpawnedReports().SetEnqueue(func(item delivery.SpawnedReportItem) {
		releasedCh <- item
	})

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
	a.Models = []pane.ComposerModel{{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5", Name: "GPT-5"}}

	sessCtl := sessionctl.New(a)
	turnCtl := turnctl.New(a, sessCtl)
	svc := turncollab.New(turncollab.Deps{App: a, Runtime: rt, Sessions: sessCtl, Turns: turnCtl, StartTurn: turnCtl.StartTurnAs})
	t.Cleanup(svc.Close)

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

	steered, _, err := svc.SteerSubsessionTurn(ctx, turncollab.SteerRequest{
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
	curReply := &statetranscript.ChatMessage{Id: 1}
	cb := turnhost.BuildTurnCallbacks(turnhost.CallbackDeps{
		App:                a,
		View:               childView,
		CurReply:           &curReply,
		SessionID:          childSum.ID,
		Update:             func(fn func()) { rt.Dispatch(fn) },
		UpdateAndNotify:    func(fn func()) { rt.Dispatch(fn) },
		NewMessage:         turnCtl.NewMessage,
		MarkWaitingRetries: func(*statetranscript.ChatMessage, string) {},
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

	if !svc.IsSessionWaitingApprovalSync(ctx, childSum.ID) {
		t.Fatal("IsSessionWaitingApprovalSync 必须返回 true")
	}
	if s2, _, sErr := svc.SteerSubsessionTurn(ctx, turncollab.SteerRequest{
		SessionID:       childSum.ID,
		ParentSessionID: parentSum.ID,
		CallerOwner:     "plume.subagents",
		Prompt:          "should be blocked",
	}); sErr == nil || s2 {
		t.Fatalf("卡人工审批时必须拒绝非人类插话: steered=%v err=%v", s2, sErr)
	}
	if stopped, sErr := svc.StopSessionExpectedTurnSync(ctx, childSum.ID, ""); sErr == nil || stopped {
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

	if stopped, sErr := svc.StopSessionExpectedTurnSync(ctx, childSum.ID, "turn-stale-999"); sErr == nil || stopped || canceled.Load() {
		t.Fatalf("expectedTurnID 不匹配时必须拒绝停轮: stopped=%v err=%v canceled=%v", stopped, sErr, canceled.Load())
	}
	if stopped, sErr := svc.StopSessionExpectedTurnSync(ctx, childSum.ID, ""); sErr != nil || !stopped || !canceled.Load() {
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

	steeredIdle, turnIdle, errIdle := svc.SteerSubsessionTurn(ctx, turncollab.SteerRequest{
		SessionID:       childSum.ID,
		ParentSessionID: parentSum.ID,
		CallerOwner:     "plume.subagents",
		Prompt:          "fallback to resume",
	})
	if errIdle != nil || steeredIdle || turnIdle != "" {
		t.Fatalf("空闲态插话必须返回 steered=false, err=nil 触发无缝 resume 回落: steered=%v turn=%q err=%v", steeredIdle, turnIdle, errIdle)
	}
}
