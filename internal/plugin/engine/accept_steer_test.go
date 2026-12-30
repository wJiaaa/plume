package engine

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/infra/storage/sqlitedb"
)

func execEngineTriggerSQL(t *testing.T, dbPath, ddl string) {
	t.Helper()
	eng, err := sqlitedb.Open(context.Background(), sqlitedb.Config{Path: dbPath})
	if err != nil {
		t.Fatalf("open sqlitedb for trigger failed: %v", err)
	}
	defer func() { _ = eng.Close() }()
	if err := eng.ExecWrite(context.Background(), func(rw *sqlitedb.DB) error {
		_, execErr := rw.Execute(context.Background(), ddl)
		return execErr
	}); err != nil {
		t.Fatalf("execute trigger ddl failed: %v", err)
	}
}

func TestAcceptSteerDistinguishesEngineAcceptAndLocalPersistAndAnchorsAfterToolPair(t *testing.T) {
	ctx := context.Background()
	st, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sum, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	userSeq, err := st.AppendReturningSeq(ctx, sum.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "主任务"}},
	})
	if err != nil || userSeq != 0 {
		t.Fatalf("append initial user message failed: seq=%d err=%v", userSeq, err)
	}

	var steeredCallbacks []int
	acc := NewTurnAcc(TurnAccConfig{
		Store:             st,
		TurnID:            "turn-1",
		SessionID:         sum.ID,
		AgentID:           "ext-agent",
		InitialLastSeq:    userSeq,
		HasInitialLastSeq: true,
		Callbacks: agent.TurnCallbacks{
			OnSteered: func(_ session.QueueItem, seq int) {
				steeredCallbacks = append(steeredCallbacks, seq)
			},
		},
	})

	// 1. 首段回复前写消息失败：应返回 Handled=false、UserSeq=-1、PersistErr!=nil、AnchorAfterSeq=0。
	execEngineTriggerSQL(t, st.Path(), `
		CREATE TRIGGER block_engine_steer
		BEFORE INSERT ON records
		WHEN NEW.body LIKE '%"steered":true%'
		BEGIN
			SELECT RAISE(ABORT, 'disk_err_steer');
		END;
	`)
	preRes := acc.AcceptSteer(ctx, st, sum.ID, session.QueueItem{ID: "q-pre", Text: "首段前插话", Steered: true})
	if preRes.Handled || preRes.UserSeq >= 0 || preRes.PersistErr == nil || preRes.AnchorAfterSeq != 0 {
		t.Fatalf("首段前写败结果异常: %+v", preRes)
	}

	// 2. 产生一段带已结清工具调用的助手输出（AppendRecords 将占用 seq=1 assistant 与 seq=2 tool_result）。
	acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "text", Text: "正在检查代码"})
	acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "tool_start", ToolCallID: "call-1", ToolName: "read", ToolInput: json.RawMessage(`{"path":"a.go"}`)})
	acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "tool_done", ToolCallID: "call-1", ToolName: "read", ToolOutput: "package a"})

	midRes := acc.AcceptSteer(ctx, st, sum.ID, session.QueueItem{ID: "q-mid", Text: "中途插话", Steered: true})
	if !midRes.Handled || midRes.UserSeq >= 0 || midRes.PersistErr == nil || midRes.PostFn == nil {
		t.Fatalf("中途插话写败结果异常: %+v", midRes)
	}
	// 锚点必须落在配对 tool_result（seq=2）之后，绝不能落在 assistant(seq=1) 与 tool_result(seq=2) 之间。
	if midRes.AnchorAfterSeq != 2 {
		t.Fatalf("工具配对落盘后的插话锚点应为 2，got=%d", midRes.AnchorAfterSeq)
	}
	midRes.PostFn()
	if len(steeredCallbacks) != 1 || steeredCallbacks[0] != -1 {
		t.Fatalf("写败时 OnSteered 应收到 seq=-1，got=%+v", steeredCallbacks)
	}

	// 3. 解除触发器后正常插话写入应返回有效 seq 并写入 ClientID。
	execEngineTriggerSQL(t, st.Path(), `DROP TRIGGER block_engine_steer;`)
	okRes := acc.AcceptSteer(ctx, st, sum.ID, session.QueueItem{ID: "q-ok", Text: "正常插话", Steered: true})
	if okRes.PersistErr != nil || okRes.UserSeq != 3 {
		t.Fatalf("恢复写入后插话落盘异常: %+v", okRes)
	}
	recs, err := st.Records(ctx, sum.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 4 || recs[3].ClientID != "q-ok" || !recs[3].Message.Steered {
		t.Fatalf("正常插话落盘应保留 ClientID 与 Steered 标记: recs=%+v", recs)
	}
}

func TestPluginTurnEngineDrainsHeldAndRestoresOnPreStartErr(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)

	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	ledger := delivery.NewLetterLedger()
	causes := delivery.NewCauseTracker()
	causes.Begin(sum.ID, "turn-ext", delivery.TurnCause{By: delivery.CauseHuman})
	hub := delivery.NewCollabHub(delivery.CollabHubOptions{
		Window: time.Hour,
		Ledger: ledger,
		Causes: causes,
	})
	defer hub.Close()

	// 先在停止态入队一封同伴来信，使其进入 held 池。
	hub.SetStopped(sum.ID, true)
	held := delivery.PeerLetter{
		ID:            "let-ext-held-1",
		FromSessionID: "sess-peer-origin",
		FromLabel:     "Origin Peer",
		FromMode:      "auto",
		ToSessionID:   sum.ID,
		Text:          "peer-held-payload",
	}
	if _, err := ledger.Record(held, delivery.LetterQueued, ""); err != nil {
		t.Fatalf("record held: %v", err)
	}
	hub.EnqueueLetter(held)
	hub.SetStopped(sum.ID, false)

	k := agent.NewKernel(store, agent.NewRegistry())
	k.SetCollabHub(hub)

	runner := newTestRunner()
	var (
		attempt      int
		receivedText []string
	)
	runner.onRun = func(_ context.Context, _ string, req pluginapi.EngineTurnRequest, emit func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
		attempt++
		receivedText = append(receivedText, req.Text)
		if attempt == 1 {
			// warning 属于非进度提示，随后立即返回 preStartErr：绝不写脏记录，且必须归还至 held。
			emit(pluginapi.EngineTurnEvent{Kind: "warning", Text: "reconnecting"})
			return pluginapi.EngineTurnResult{StopReason: "error", ErrorMessage: "dial refused"}, nil
		}
		emit(pluginapi.EngineTurnEvent{Kind: "text", Text: "external engine handled peer letter"})
		return pluginapi.EngineTurnResult{StopReason: "done"}, nil
	}

	eng := NewPluginTurnEngine(PluginEngineConfig{
		Runner:   runner,
		AgentID:  "ext-agent",
		PluginID: "com.example.ext",
		EngineID: "ext-engine",
		Model:    ModelSpec{ID: "ext/m1", ProviderID: "ext", ModelID: "m1"},
		Deps:     Deps{Store: store},
	})

	var delivered []session.Record
	cb := agent.TurnCallbacks{
		OnDelivery: func(rec session.Record, _ int) {
			delivered = append(delivered, rec)
		},
	}

	// 1. 首轮 preStartErr：文本已折叠送出，但远端拒收 -> 零 Peer 脏落盘、无 OnDelivery、账本保持 LetterHeld(pre_start_err)。
	res1, err1 := eng.RunTurn(ctx, k, agent.TurnRequest{
		SessionID:  sum.ID,
		Text:       "first human prompt",
		Scope:      workspace.Scope{CWD: t.TempDir()},
		Permission: agent.PermissionAuto,
	}, cb)
	if err1 == nil || !res1.Stop.PreStart {
		t.Fatalf("expected preStartErr on attempt 1, got res=%+v err=%v", res1, err1)
	}
	if len(receivedText) != 1 || !strings.Contains(receivedText[0], "peer-held-payload") || !strings.Contains(receivedText[0], "first human prompt") {
		t.Fatalf("attempt 1 should fold held letter into effectiveText, got %q", receivedText)
	}
	if len(delivered) != 0 {
		t.Fatalf("preStartErr must not fire OnDelivery, got %+v", delivered)
	}
	if rec, ok := ledger.Get(held.ID); !ok || rec.Fate != delivery.LetterHeld || rec.Reason != "pre_start_err" {
		t.Fatalf("preStartErr must restore letter to held(pre_start_err), got ok=%v rec=%+v", ok, rec)
	}
	if snap, ok := causes.CurrentSnapshot(sum.ID); !ok || snap.HasReadFrom(held.FromSessionID) {
		t.Fatalf("preStartErr must not mark CauseTracker.NoteRead, got ok=%v snap=%+v", ok, snap)
	}
	recsAfterFail, err := store.Records(ctx, sum.ID)
	if err != nil {
		t.Fatalf("store.Records after preStartErr: %v", err)
	}
	for _, r := range recsAfterFail {
		if r.Peer != nil {
			t.Fatalf("preStartErr must not write dirty Peer record into sessions.db: %+v", r)
		}
	}

	// 2. 次轮远端受理并流式回复：落盘唯一 Peer 记录（且严格早于助手回复）、Ack 置 LetterRead + NoteRead、触发 OnDelivery。
	res2, err2 := eng.RunTurn(ctx, k, agent.TurnRequest{
		SessionID:  sum.ID,
		Text:       "second human prompt",
		Scope:      workspace.Scope{CWD: t.TempDir()},
		Permission: agent.PermissionAuto,
	}, cb)
	if err2 != nil || res2.Stop.Reason != session.StopReasonDone {
		t.Fatalf("attempt 2 should succeed, got res=%+v err=%v", res2, err2)
	}
	if len(receivedText) != 2 || !strings.Contains(receivedText[1], "peer-held-payload") {
		t.Fatalf("attempt 2 must receive restored held letter, got %q", receivedText[1])
	}
	if len(delivered) != 1 || delivered[0].Peer == nil || len(delivered[0].Peer.Letters) != 1 || delivered[0].Peer.Letters[0].LetterID != held.ID {
		t.Fatalf("expected 1 OnDelivery with Peer.Letters=[%s], got %+v", held.ID, delivered)
	}
	if rec, ok := ledger.Get(held.ID); !ok || rec.Fate != delivery.LetterRead {
		t.Fatalf("accepted turn must Ack letter to LetterRead, got ok=%v rec=%+v", ok, rec)
	}
	if snap, ok := causes.CurrentSnapshot(sum.ID); !ok || !snap.HasReadFrom(held.FromSessionID) {
		t.Fatalf("accepted turn must call CauseTracker.NoteRead, got ok=%v snap=%+v", ok, snap)
	}
	recsAfterOk, err := store.Records(ctx, sum.ID)
	if err != nil {
		t.Fatalf("store.Records after accepted turn: %v", err)
	}
	peerIdx, assistantIdx := -1, -1
	peerCount := 0
	for i, r := range recsAfterOk {
		if r.Peer != nil {
			peerCount++
			peerIdx = i
		}
		if r.Message.Role == llm.RoleAssistant && strings.Contains(r.Message.Text(), "external engine handled peer letter") {
			assistantIdx = i
		}
	}
	if peerCount != 1 || peerIdx < 0 || assistantIdx < 0 || peerIdx >= assistantIdx {
		t.Fatalf("expected single Peer record strictly before assistant reply, peerCount=%d peerIdx=%d assistantIdx=%d", peerCount, peerIdx, assistantIdx)
	}

	// 3. 升档至 full 时，held 中来自 ask 的未受信来信必须被 ClaimTurnStart 剥离至 awaiting(mode_upgraded)，绝不折入外部引擎提示词。
	hub.SetStopped(sum.ID, true)
	askHeld := delivery.PeerLetter{
		ID:            "let-ext-ask-held",
		FromSessionID: "sess-ask-peer",
		FromLabel:     "Ask Peer",
		FromMode:      "ask",
		ToSessionID:   sum.ID,
		Text:          "blocked-ask-payload",
	}
	if _, err := ledger.Record(askHeld, delivery.LetterQueued, ""); err != nil {
		t.Fatalf("record askHeld: %v", err)
	}
	hub.EnqueueLetter(askHeld)
	hub.SetStopped(sum.ID, false)

	res3, err3 := eng.RunTurn(ctx, k, agent.TurnRequest{
		SessionID:  sum.ID,
		Text:       "third human prompt in full",
		Scope:      workspace.Scope{CWD: t.TempDir()},
		Permission: agent.PermissionBypass,
	}, cb)
	if err3 != nil || res3.Stop.Reason != session.StopReasonDone {
		t.Fatalf("attempt 3 should succeed, got res=%+v err=%v", res3, err3)
	}
	if len(receivedText) != 3 || strings.Contains(receivedText[2], "blocked-ask-payload") {
		t.Fatalf("full session must not fold untrusted ask letter into external engine prompt, got %q", receivedText[2])
	}
	if rec, ok := ledger.Get(askHeld.ID); !ok || rec.Fate != delivery.LetterAwaiting || rec.Reason != "mode_upgraded" {
		t.Fatalf("expected untrusted ask letter stripped to awaiting(mode_upgraded), got ok=%v rec=%+v", ok, rec)
	}

	// 4. 会话入站策略收紧为 hold 时，即使 full -> auto 来信也必须被剥离至 awaiting。
	if _, err := store.SetPeerInbound(ctx, sum.ID, string(delivery.InboundPolicyHold)); err != nil {
		t.Fatalf("set session peerInbound hold: %v", err)
	}
	hub.SetStopped(sum.ID, true)
	sessionHoldHeld := delivery.PeerLetter{
		ID:            "let-ext-session-hold",
		FromSessionID: "sess-full-peer",
		FromLabel:     "Full Peer",
		FromMode:      "full",
		ToSessionID:   sum.ID,
		Text:          "blocked-by-session-hold-ext",
	}
	if _, err := ledger.Record(sessionHoldHeld, delivery.LetterQueued, ""); err != nil {
		t.Fatalf("record sessionHoldHeld: %v", err)
	}
	hub.EnqueueLetter(sessionHoldHeld)
	hub.SetStopped(sum.ID, false)

	res4, err4 := eng.RunTurn(ctx, k, agent.TurnRequest{
		SessionID:  sum.ID,
		Text:       "fourth human prompt in auto under session hold",
		Scope:      workspace.Scope{CWD: t.TempDir()},
		Permission: agent.PermissionAuto,
	}, cb)
	if err4 != nil || res4.Stop.Reason != session.StopReasonDone {
		t.Fatalf("attempt 4 should succeed, got res=%+v err=%v", res4, err4)
	}
	if len(receivedText) != 4 || strings.Contains(receivedText[3], "blocked-by-session-hold-ext") {
		t.Fatalf("external engine must honor session hold policy on ClaimTurnStart, got %q", receivedText[3])
	}
	if rec, ok := ledger.Get(sessionHoldHeld.ID); !ok || rec.Fate != delivery.LetterAwaiting {
		t.Fatalf("expected held letter moved to awaiting under session hold policy, got ok=%v rec=%+v", ok, rec)
	}
}

func TestAcceptMidTurnDeliveryPreservesPeerMetaAndNotifiesOnDelivery(t *testing.T) {
	ctx := context.Background()
	store := openTestStore(t)
	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	var gotRec session.Record
	var gotSeq int
	acc := NewTurnAcc(TurnAccConfig{
		Store:     store,
		TurnID:    "turn-mid-peer",
		SessionID: sum.ID,
		AgentID:   "ext-agent",
		Callbacks: agent.TurnCallbacks{
			OnDelivery: func(rec session.Record, seq int) {
				gotRec = rec
				gotSeq = seq
			},
		},
	})
	acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "text", Text: "working on step 0"})

	batch := delivery.Batch{
		SessionID: sum.ID,
		Items: []delivery.ReadyItem{{
			Kind: delivery.ReadyLetter,
			Letter: &delivery.PeerLetter{
				ID:            "let-mid-1",
				FromSessionID: "sess-a",
				FromLabel:     "Alpha",
				ToSessionID:   sum.ID,
				Text:          "mid-turn steer peer letter",
			},
		}},
	}
	rec := batch.Record(true, time.Now())
	handled, seq, postFn, err := acc.AcceptMidTurnDelivery(ctx, store, sum.ID, rec)
	if err != nil || !handled || seq < 0 || postFn == nil {
		t.Fatalf("AcceptMidTurnDelivery failed: handled=%v seq=%d err=%v", handled, seq, err)
	}
	postFn()
	if gotSeq != seq || gotRec.Peer == nil || len(gotRec.Peer.Letters) != 1 || gotRec.Peer.Letters[0].LetterID != "let-mid-1" {
		t.Fatalf("OnDelivery did not receive Peer.Letters: seq=%d gotSeq=%d rec=%+v", seq, gotSeq, gotRec)
	}
	recs, err := store.Records(ctx, sum.ID)
	if err != nil {
		t.Fatalf("store.Records: %v", err)
	}
	foundPeer := false
	for _, r := range recs {
		if r.Seq == seq && r.Peer != nil && len(r.Peer.Letters) == 1 && r.Peer.Letters[0].LetterID == "let-mid-1" {
			foundPeer = true
		}
	}
	if !foundPeer {
		t.Fatalf("persisted mid-turn record missing Peer.Letters: %+v", recs)
	}
}

func TestTurnAccSurfacesMidTurnPersistenceFailureOnFinalize(t *testing.T) {
	ctx := context.Background()

	assertFinalizeReportsError := func(t *testing.T, st *session.Store, sid string, acc *TurnAcc) {
		t.Helper()
		res, err := acc.Finalize(ctx, agent.TurnResult{UserSeq: 0, ReplySeq: -1}, pluginapi.EngineTurnResult{
			StopReason: "done",
		}, nil)
		if err == nil {
			t.Fatalf("Finalize must surface earlier mid-turn persistence error, got nil (stop=%+v)", res.Stop)
		}
		if res.Stop.Reason != session.StopReasonError {
			t.Fatalf("expected StopReasonError, got %+v", res.Stop)
		}
		persistedStop, stopErr := st.TurnStop(ctx, sid)
		if stopErr != nil || persistedStop == nil || persistedStop.Reason != session.StopReasonError {
			t.Fatalf("expected persisted StopReasonError, got stop=%+v err=%v", persistedStop, stopErr)
		}
	}

	t.Run("advance_on_next_turn_segment", func(t *testing.T) {
		st := openTestStore(t)
		sum, err := st.Create(ctx)
		if err != nil {
			t.Fatal(err)
		}
		acc := NewTurnAcc(TurnAccConfig{Store: st, TurnID: "t-adv", SessionID: sum.ID, AgentID: "ext-agent"})
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "text", Text: "block-advance-record"})
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "tool_start", ToolCallID: "c1", ToolName: "read", ToolInput: json.RawMessage(`{}`)})
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "tool_done", ToolCallID: "c1", ToolName: "read", ToolOutput: "ok"})

		execEngineTriggerSQL(t, st.Path(), `
			CREATE TRIGGER block_adv_persist
			BEFORE INSERT ON records
			WHEN NEW.body LIKE '%block-advance-record%'
			BEGIN
				SELECT RAISE(ABORT, 'disk_err_advance');
			END;
		`)
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "text", Text: "final answer after failure"})
		execEngineTriggerSQL(t, st.Path(), `DROP TRIGGER block_adv_persist;`)

		assertFinalizeReportsError(t, st, sum.ID, acc)
	})

	t.Run("flush_completed_pending_on_tool_done", func(t *testing.T) {
		st := openTestStore(t)
		sum, err := st.Create(ctx)
		if err != nil {
			t.Fatal(err)
		}
		acc := NewTurnAcc(TurnAccConfig{Store: st, TurnID: "t-pend", SessionID: sum.ID, AgentID: "ext-agent"})
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "text", Text: "block-pending-record"})
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "tool_start", ToolCallID: "c1", ToolName: "read", ToolInput: json.RawMessage(`{}`)})
		// 工具未结束前收到后续正文，使首个片段进入 pendingSteps。
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "text", Text: "second segment"})

		execEngineTriggerSQL(t, st.Path(), `
			CREATE TRIGGER block_pending_persist
			BEFORE INSERT ON records
			WHEN NEW.body LIKE '%block-pending-record%'
			BEGIN
				SELECT RAISE(ABORT, 'disk_err_pending');
			END;
		`)
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "tool_done", ToolCallID: "c1", ToolName: "read", ToolOutput: "ok"})
		execEngineTriggerSQL(t, st.Path(), `DROP TRIGGER block_pending_persist;`)

		assertFinalizeReportsError(t, st, sum.ID, acc)
	})

	t.Run("split_before_steer_message", func(t *testing.T) {
		st := openTestStore(t)
		sum, err := st.Create(ctx)
		if err != nil {
			t.Fatal(err)
		}
		acc := NewTurnAcc(TurnAccConfig{
			Store:     st,
			TurnID:    "t-steer",
			SessionID: sum.ID,
			AgentID:   "ext-agent",
			Callbacks: agent.TurnCallbacks{
				OnSteered: func(session.QueueItem, int) {},
			},
		})
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "text", Text: "block-steer-split"})
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "tool_start", ToolCallID: "c1", ToolName: "read", ToolInput: json.RawMessage(`{}`)})
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "tool_done", ToolCallID: "c1", ToolName: "read", ToolOutput: "ok"})

		execEngineTriggerSQL(t, st.Path(), `
			CREATE TRIGGER block_steer_split_persist
			BEFORE INSERT ON records
			WHEN NEW.body LIKE '%block-steer-split%'
			BEGIN
				SELECT RAISE(ABORT, 'disk_err_steer_split');
			END;
		`)
		res := acc.AcceptSteer(ctx, st, sum.ID, session.QueueItem{ID: "q-1", Text: "steer ok", Steered: true})
		if !res.Handled || res.PersistErr != nil {
			t.Fatalf("expected steer user message saved while split failed, got %+v", res)
		}
		execEngineTriggerSQL(t, st.Path(), `DROP TRIGGER block_steer_split_persist;`)

		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "text", Text: "after steer"})
		assertFinalizeReportsError(t, st, sum.ID, acc)
	})

	t.Run("split_before_mid_turn_delivery", func(t *testing.T) {
		st := openTestStore(t)
		sum, err := st.Create(ctx)
		if err != nil {
			t.Fatal(err)
		}
		acc := NewTurnAcc(TurnAccConfig{
			Store:     st,
			TurnID:    "t-deliv",
			SessionID: sum.ID,
			AgentID:   "ext-agent",
			Callbacks: agent.TurnCallbacks{
				OnDelivery: func(session.Record, int) {},
			},
		})
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "text", Text: "block-delivery-split"})
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "tool_start", ToolCallID: "c1", ToolName: "read", ToolInput: json.RawMessage(`{}`)})
		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "tool_done", ToolCallID: "c1", ToolName: "read", ToolOutput: "ok"})

		execEngineTriggerSQL(t, st.Path(), `
			CREATE TRIGGER block_deliv_split_persist
			BEFORE INSERT ON records
			WHEN NEW.body LIKE '%block-delivery-split%'
			BEGIN
				SELECT RAISE(ABORT, 'disk_err_delivery_split');
			END;
		`)
		batch := delivery.Batch{
			SessionID: sum.ID,
			Items: []delivery.ReadyItem{{
				Kind: delivery.ReadyLetter,
				Letter: &delivery.PeerLetter{
					ID:            "let-mid-err",
					FromSessionID: "sess-a",
					FromLabel:     "Alpha",
					ToSessionID:   sum.ID,
					Text:          "delivery ok",
				},
			}},
		}
		handled, _, _, dErr := acc.AcceptMidTurnDelivery(ctx, st, sum.ID, batch.Record(true, time.Now()))
		if !handled || dErr != nil {
			t.Fatalf("expected delivery record saved while split failed, got handled=%v err=%v", handled, dErr)
		}
		execEngineTriggerSQL(t, st.Path(), `DROP TRIGGER block_deliv_split_persist;`)

		acc.HandleEvent(ctx, pluginapi.EngineTurnEvent{Kind: "text", Text: "after delivery"})
		assertFinalizeReportsError(t, st, sum.ID, acc)
	})
}
