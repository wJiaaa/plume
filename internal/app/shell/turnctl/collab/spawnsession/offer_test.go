// offer_test.go 验证「要不要另开会话」的询问：问完立即返回，用户选了、关掉或过期后把答复投递给会话，
// 以及重复询问、停止、归档、删除、撤回消息和应用重启时询问怎么了结。
package spawnsession

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

// newOfferHarness 用独立协程充当界面主线程：询问的收尾在后台进行，界面状态只能在主线程上读写。
func newOfferHarness(t *testing.T) *spawnTestHarness {
	t.Helper()
	h := newSpawnTestHarness(t)
	calls, stop, stopped := make(chan func(), 256), make(chan struct{}), make(chan struct{})
	h.rt.BindDispatch(func(fn func()) {
		select {
		case calls <- fn:
		case <-stop:
		}
	})
	go func() {
		defer close(stopped)
		for {
			select {
			case fn := <-calls:
				fn()
			case <-stop:
				return
			}
		}
	}()
	// 等主线程协程真正退出，迟到的回调才不会和下一个用例抢同一份界面状态。
	t.Cleanup(func() {
		close(stop)
		<-stopped
	})
	return h
}

// onUI 在界面主线程上执行并等它做完。
func (h *spawnTestHarness) onUI(fn func()) {
	h.rt.CallUI(context.Background(), fn)
}

func (h *spawnTestHarness) approvals() []*state.PendingApproval {
	var out []*state.PendingApproval
	h.onUI(func() { out = slices.Clone(h.app.AgentRuntime.Approvals()) })
	return out
}

func (h *spawnTestHarness) newTopSession(t *testing.T) string {
	t.Helper()
	top, err := h.store.CreateWithOptions(context.Background(), session.CreateOptions{ProjectID: "p1", CWD: "/repo", Title: "Main"})
	if err != nil {
		t.Fatal(err)
	}
	return top.ID
}

// ask 发起一次询问；extra 可带上完整任务说明。询问必须立即返回，超过一秒就算占住了回合。
func (h *spawnTestHarness) ask(t *testing.T, mod *Module, sid, callID, title string, extra map[string]any) agent.ToolOutput {
	t.Helper()
	args := map[string]any{"initiation": "offer", "title": title}
	for k, v := range extra {
		args[k] = v
	}
	raw, _ := json.Marshal(args)
	done := make(chan agent.ToolOutput, 1)
	go func() {
		done <- mod.Tools()[0].Execute(context.Background(), &agent.ToolContext{SessionID: sid, CallID: callID}, raw)
	}()
	select {
	case out := <-done:
		return out
	case <-time.After(time.Second):
		t.Fatal("询问应立即返回，不能占住这一轮等用户")
		return agent.ToolOutput{}
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	tick := time.NewTicker(2 * time.Millisecond)
	defer tick.Stop()
	for !cond() {
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("等待超时：%s", what)
		}
	}
}

// answer 等答复到达并按空闲唤醒的方式领取，领取后视为已写进会话。
func (h *spawnTestHarness) answer(t *testing.T, sid string) delivery.Batch {
	t.Helper()
	hub := h.rt.Collab.Hub()
	waitFor(t, "询问的答复送到会话", func() bool { return hub.ReadyCount(sid) > 0 })
	batch, _ := hub.Claim(sid, delivery.ClaimWake, delivery.InboundPolicyModeParity, "auto")
	hub.Ack(batch)
	return batch
}

// heldText 取出不唤醒会话、等用户下次开口才送达的内容。
func (h *spawnTestHarness) heldText(sid string) string {
	hub := h.rt.Collab.Hub()
	batch, _ := hub.Claim(sid, delivery.ClaimTurnStart, delivery.InboundPolicyModeParity, "auto")
	hub.Ack(batch)
	return batch.Text
}

func (h *spawnTestHarness) cards() int { return len(h.approvals()) }

func offerStatus(t *testing.T, mod *Module, sid, offerID string) collabdata.ProposalStatus {
	t.Helper()
	view, ok := mod.ProposalView(context.Background(), sid, offerID)
	if !ok {
		t.Fatalf("找不到询问 %s", offerID)
	}
	return view.Status
}

func TestOfferReturnsAtOnceAndAnswerArrivesLater(t *testing.T) {
	if DefaultOfferTimeout != 10*time.Minute {
		t.Fatalf("DefaultOfferTimeout must be 10m, got %v", DefaultOfferTimeout)
	}
	h := newOfferHarness(t)
	sid := h.newTopSession(t)
	var offersOn atomic.Bool
	offersOn.Store(true)
	mod := h.newModule(Options{Clock: time.Now, OffersEnabled: offersOn.Load, SetOffersEnabled: offersOn.Store})
	t.Cleanup(mod.Close)

	for _, tc := range []struct {
		callID, title string
		settle        func(offerID string)
		status        collabdata.ProposalStatus
		text          string
	}{
		{"offer-new", "Refactor parser", func(id string) {
			mod.ResolveOffer(id, collabdata.SpawnOfferDecision{Action: collabdata.SpawnOfferAccept})
		}, collabdata.ProposalOfferAccepted, `proposal_id "offer-new"`},
		{"offer-here", "Rename flags", func(id string) {
			mod.ResolveOffer(id, collabdata.SpawnOfferDecision{Action: collabdata.SpawnOfferDecline})
		}, collabdata.ProposalOfferDeclined, "done here"},
		{"offer-closed", "Bump deps", func(string) { h.onUI(func() { h.app.AgentRuntime.Approvals()[0].OnDismiss() }) }, collabdata.ProposalDismissed, "did not choose"},
		{"offer-never", "Sort imports", func(id string) {
			mod.ResolveOffer(id, collabdata.SpawnOfferDecision{Action: collabdata.SpawnOfferNeverAsk})
		}, collabdata.ProposalOfferDeclined, "does not want to be asked"},
	} {
		out := h.ask(t, mod, sid, tc.callID, tc.title, nil)
		var det collabdata.SpawnProposalView
		if out.IsError || json.Unmarshal(out.Details, &det) != nil || det.Status != collabdata.ProposalOfferWaiting || det.ExpiresAt == 0 {
			t.Fatalf("%s: 工具结果应说明已经问了、还没答复：%+v", tc.callID, out)
		}
		if !strings.Contains(out.Content, "new message") || !strings.Contains(out.Content, tc.title) {
			t.Fatalf("%s: 应告诉模型答复会作为新消息到达：%q", tc.callID, out.Content)
		}
		approvals := h.approvals()
		if len(approvals) != 1 || approvals[0].Kind != statewf.RequestKindOffer || approvals[0].BlocksTurn() {
			t.Fatalf("%s: 询问卡应在队列里且不占回合：%+v", tc.callID, approvals)
		}
		if _, ok := mod.PendingOfferForSession(sid); !ok {
			t.Fatalf("%s: 应能查到等待中的询问", tc.callID)
		}

		tc.settle(tc.callID)
		batch := h.answer(t, sid)
		if !strings.Contains(batch.Text, delivery.OfferAnswerLead) || !strings.Contains(batch.Text, tc.text) || !strings.Contains(batch.Text, tc.title) {
			t.Fatalf("%s: 答复正文不符：%q", tc.callID, batch.Text)
		}
		if !batch.WakeCause().IsHuman() {
			t.Fatalf("%s: 用户点出来的答复应按用户发起处理：%+v", tc.callID, batch.WakeCause())
		}
		if got := offerStatus(t, mod, sid, tc.callID); got != tc.status || h.cards() != 0 {
			t.Fatalf("%s: 状态 %s 应为 %s，剩余卡片 %d", tc.callID, got, tc.status, h.cards())
		}
		if _, again := mod.ResolveOffer(tc.callID, collabdata.SpawnOfferDecision{Action: collabdata.SpawnOfferAccept}); again {
			t.Fatalf("%s: 已经答复的询问不能再答一次", tc.callID)
		}
	}

	if offersOn.Load() {
		t.Fatal("选了以后不再问应关掉询问")
	}
	skipped := h.ask(t, mod, sid, "offer-skip", "Skipped", nil)
	if skipped.IsError || !strings.Contains(skipped.Content, "turned these offers off") || h.cards() != 0 {
		t.Fatalf("关掉询问后不应再弹卡：%+v", skipped)
	}
}

func TestOfferExpiryWakesSessionWithoutActingAsPerson(t *testing.T) {
	h := newOfferHarness(t)
	sid := h.newTopSession(t)
	mod := h.newModule(Options{Clock: time.Now, OfferTimeout: 20 * time.Millisecond})
	h.ask(t, mod, sid, "offer-exp", "Expire test", nil)
	batch := h.answer(t, sid)
	if batch.WakeCause().IsHuman() || !strings.Contains(batch.Text, "did not choose") {
		t.Fatalf("过期没有人在场，不能算用户操作：%+v %q", batch.WakeCause(), batch.Text)
	}
	if got := offerStatus(t, mod, sid, "offer-exp"); got != collabdata.ProposalExpired || h.cards() != 0 {
		t.Fatalf("过期后应收起卡片：status=%s cards=%d", got, h.cards())
	}
}

func TestAcceptedOfferLaunchesThroughSecondCall(t *testing.T) {
	ctx := context.Background()
	h := newOfferHarness(t)
	sid := h.newTopSession(t)
	mod := h.newModule(Options{Clock: time.Now})
	t.Cleanup(mod.Close)
	second := func(callID, proposalID string) agent.ToolOutput {
		raw, _ := json.Marshal(map[string]any{
			"initiation": "offer", "proposal_id": proposalID, "prompt": "Implement LRU cache layer.", "background": validBackground,
		})
		return mod.Tools()[0].Execute(ctx, &agent.ToolContext{SessionID: sid, CallID: callID}, raw)
	}

	h.ask(t, mod, sid, "offer-two", "Build cache layer", nil)
	if early := second("call-early", "offer-two"); !early.IsError || !strings.Contains(early.Content, "not answered") || h.started.Load() != 0 {
		t.Fatalf("用户还没答复时不能替他开会话：%+v", early)
	}
	mod.ResolveOffer("offer-two", collabdata.SpawnOfferDecision{
		Action: collabdata.SpawnOfferAccept, Model: "openai/gpt-5", HasModelSet: true, ThinkingEffort: "medium", HasEffortSet: true,
	})
	// 答复还没送到模型手里，提问的那一轮先结束了，不能当成「同意了却没开成」。
	mod.OnTurnStarted(sid, "turn-ask")
	mod.OnTurnFinished(ctx, sid, "turn-ask", "completed")
	if got := offerStatus(t, mod, sid, "offer-two"); got != collabdata.ProposalOfferAccepted {
		t.Fatalf("答复在途时应保持已同意，实际 %s", got)
	}
	h.answer(t, sid)
	launched := second("call-two-launch", "offer-two")
	var det collabdata.SpawnProposalView
	if launched.IsError || json.Unmarshal(launched.Details, &det) != nil || det.StartedSessionID == "" || det.Model != "openai/gpt-5" {
		t.Fatalf("第二次调用应按用户选的模型开出会话：%+v det=%+v", launched, det)
	}

	// 收到答复的那一轮没做第二步时，恢复成可以自己点开始的卡片。
	h.ask(t, mod, sid, "offer-orphan", "Orphaned offer", nil)
	mod.ResolveOffer("offer-orphan", collabdata.SpawnOfferDecision{Action: collabdata.SpawnOfferAccept})
	h.answer(t, sid)
	mod.OnTurnStarted(sid, "turn-orphan")
	mod.OnTurnFinished(ctx, sid, "turn-orphan", "completed")
	view, ok := mod.ProposalView(ctx, sid, "offer-orphan")
	if !ok || view.Status != collabdata.ProposalPending || view.Context != string(ContextFork) || view.ErrorText == "" {
		t.Fatalf("没开成的应恢复成待开启卡片：ok=%v view=%+v", ok, view)
	}
}

func TestAcceptedOfferWithFullBriefStartsImmediately(t *testing.T) {
	h := newOfferHarness(t)
	sid := h.newTopSession(t)
	mod := h.newModule(Options{Clock: time.Now})
	t.Cleanup(mod.Close)
	brief := map[string]any{"prompt": "Do it", "background": validBackground}

	h.ask(t, mod, sid, "offer-full", "Write docs", brief)
	if h.started.Load() != 0 {
		t.Fatal("用户同意之前不能开会话")
	}
	mod.ResolveOffer("offer-full", collabdata.SpawnOfferDecision{Action: collabdata.SpawnOfferAccept})
	batch := h.answer(t, sid)
	if h.started.Load() != 1 || !strings.Contains(batch.Text, "Started") || offerStatus(t, mod, sid, "offer-full") != collabdata.ProposalStarted {
		t.Fatalf("说明齐全时一同意就该开出会话：started=%d text=%q", h.started.Load(), batch.Text)
	}

	h.failStart.Store(true)
	h.ask(t, mod, sid, "offer-fail", "Broken start", brief)
	mod.ResolveOffer("offer-fail", collabdata.SpawnOfferDecision{Action: collabdata.SpawnOfferAccept})
	if text := h.answer(t, sid).Text; !strings.Contains(text, "did not start") {
		t.Fatalf("没开成要如实告诉模型：%q", text)
	}
	if view, _ := mod.ProposalView(context.Background(), sid, "offer-fail"); view.Status != collabdata.ProposalPending || view.ErrorText == "" {
		t.Fatalf("没开成时卡片应可重试：%+v", view)
	}
}

func TestNewOfferReplacesUnansweredOne(t *testing.T) {
	h := newOfferHarness(t)
	sid := h.newTopSession(t)
	mod := h.newModule(Options{Clock: time.Now})
	t.Cleanup(mod.Close)
	h.ask(t, mod, sid, "offer-a", "First idea", nil)
	out := h.ask(t, mod, sid, "offer-b", "Second idea", nil)
	if !strings.Contains(out.Content, "First idea") || !strings.Contains(out.Content, "replaced") {
		t.Fatalf("应当场告诉模型旧询问已收回：%q", out.Content)
	}
	if approvals := h.approvals(); len(approvals) != 1 || approvals[0].Req.ID != "offer-b" {
		t.Fatalf("只应留下最新一张卡：%+v", approvals)
	}
	if got := offerStatus(t, mod, sid, "offer-a"); got != collabdata.ProposalWithdrawn {
		t.Fatalf("旧询问应为已撤回，实际 %s", got)
	}
	if _, ok := mod.ResolveOffer("offer-a", collabdata.SpawnOfferDecision{Action: collabdata.SpawnOfferAccept}); ok {
		t.Fatal("旧询问不能再被接受")
	}
	mod.ResolveOffer("offer-b", collabdata.SpawnOfferDecision{Action: collabdata.SpawnOfferDecline})
	if text := h.answer(t, sid).Text; strings.Contains(text, "First idea") || !strings.Contains(text, "Second idea") {
		t.Fatalf("只应收到新询问的答复：%q", text)
	}
}

func TestModelCanWithdrawWaitingOffer(t *testing.T) {
	h := newOfferHarness(t)
	sid := h.newTopSession(t)
	mod := h.newModule(Options{Clock: time.Now})
	mod.Register(h.reg)
	h.ask(t, mod, sid, "offer-w", "Answered in chat", nil)
	out := mustFindSpawnTool(t, h.reg, ToolDismissTask).Execute(context.Background(),
		&agent.ToolContext{SessionID: sid, CallID: "call-dismiss"}, json.RawMessage(`{"proposal_id":"offer-w"}`))
	if out.IsError || h.cards() != 0 || offerStatus(t, mod, sid, "offer-w") != collabdata.ProposalWithdrawn {
		t.Fatalf("用户在对话里答了以后模型应能收回卡片：%+v cards=%d", out, h.cards())
	}
	if h.rt.Collab.Hub().ReadyCount(sid) != 0 || h.heldText(sid) != "" {
		t.Fatal("模型自己收回的询问不需要再告诉它一次")
	}
}

func TestStopClosesOnlyTheAskingTurnsOffer(t *testing.T) {
	h := newOfferHarness(t)
	sid := h.newTopSession(t)
	mod := h.newModule(Options{Clock: time.Now})
	t.Cleanup(mod.Close)

	mod.OnTurnStarted(sid, "turn-1")
	h.ask(t, mod, sid, "offer-s", "Stop me", nil)
	h.rt.Collab.OnSessionStopped(sid)
	mod.OnSessionStopped(sid)
	waitFor(t, "停止后收起卡片", func() bool { return h.cards() == 0 })
	if h.rt.Collab.Hub().ReadyCount(sid) != 0 {
		t.Fatal("停止后不应唤醒会话")
	}
	waitFor(t, "补上询问没有结果的说明", func() bool { return mod.svc.OfferAnswerUndelivered(sid, "offer-s") })
	h.rt.Collab.BeginTurn(sid, "turn-2", delivery.TurnCause{By: delivery.CauseHuman})
	if text := h.heldText(sid); !strings.Contains(text, "closed without an answer") {
		t.Fatalf("用户再开口时应让模型知道不用再等：%q", text)
	}

	// 之前那一轮问的，停掉后来的回合不影响；用户仍可以点卡片，点了就继续。
	mod.OnTurnFinished(context.Background(), sid, "turn-1", "cancelled")
	mod.OnTurnStarted(sid, "turn-2")
	h.ask(t, mod, sid, "offer-k", "Keep me", nil)
	mod.OnTurnFinished(context.Background(), sid, "turn-2", "completed")
	mod.OnTurnStarted(sid, "turn-3")
	h.rt.Collab.OnSessionStopped(sid)
	mod.OnSessionStopped(sid)
	if _, ok := mod.PendingOfferForSession(sid); !ok || h.cards() != 1 {
		t.Fatal("停掉后来的回合不应收走之前的询问")
	}
	mod.ResolveOffer("offer-k", collabdata.SpawnOfferDecision{Action: collabdata.SpawnOfferDecline})
	if text := h.answer(t, sid).Text; !strings.Contains(text, "Keep me") {
		t.Fatalf("停止过的会话在用户点卡片后应继续：%q", text)
	}
}

func TestOfferEndsWithItsSessionOrMessage(t *testing.T) {
	ctx := context.Background()
	h := newOfferHarness(t)
	mod := h.newModule(Options{Clock: time.Now})
	t.Cleanup(mod.Close)
	quiet := func(what, sid string) {
		t.Helper()
		waitFor(t, what+"后收起卡片", func() bool { return h.cards() == 0 })
		if _, ok := mod.PendingOfferForSession(sid); ok || h.rt.Collab.Hub().ReadyCount(sid) != 0 {
			t.Fatalf("%s后不应再等答复或唤醒会话", what)
		}
	}

	archived := h.newTopSession(t)
	h.ask(t, mod, archived, "offer-arch", "Archived", nil)
	if _, err := h.store.SetArchived(ctx, archived, true); err != nil {
		t.Fatal(err)
	}
	mod.OnSessionArchived(archived, true)
	quiet("归档", archived)

	deleted := h.newTopSession(t)
	h.ask(t, mod, deleted, "offer-del", "Deleted", nil)
	if err := h.store.Delete(ctx, deleted); err != nil {
		t.Fatal(err)
	}
	h.onUI(func() {
		h.app.DismissApprovalsForSession(deleted)
		mod.OnSessionDeleted(deleted)
	})
	quiet("删除", deleted)

	edited := h.newTopSession(t)
	h.ask(t, mod, edited, "offer-edit", "Edited away", nil)
	mod.OnSessionTruncated(edited, []string{"call-other"})
	if h.cards() != 1 {
		t.Fatal("撤回别的消息不应收走询问")
	}
	mod.OnSessionTruncated(edited, []string{"offer-edit"})
	quiet("撤回提问的消息", edited)
}

// persistOffer 像真实回合那样把询问的调用和结果写进会话记录。
func (h *spawnTestHarness) persistOffer(t *testing.T, sid, callID string, out agent.ToolOutput) {
	t.Helper()
	for _, msg := range []llm.Message{
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: callID, Name: ToolSpawnSession, Input: json.RawMessage(`{"initiation":"offer","title":"Across restart"}`)}}},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", ToolUseID: callID, Name: ToolSpawnSession, Result: out.Content, Details: out.Details}}},
	} {
		msg.Timestamp = time.Now().UnixMilli()
		if err := h.store.Append(context.Background(), sid, msg); err != nil {
			t.Fatal(err)
		}
	}
}

func TestUnansweredOfferSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	h := newOfferHarness(t)
	sid := h.newTopSession(t)
	before := h.newModule(Options{Clock: time.Now})
	h.persistOffer(t, sid, "offer-r", h.ask(t, before, sid, "offer-r", "Across restart", nil))
	before.Close()
	h.onUI(h.app.AgentRuntime.ClearApprovals)

	// 重启后重新打开会话：没过期的询问重新挂出同一张卡，答复照样送到。
	after := h.newModule(Options{Clock: time.Now})
	t.Cleanup(after.Close)
	after.RestoreOffers(sid)
	waitFor(t, "重新挂出询问卡", func() bool { return h.cards() == 1 })
	after.RestoreOffers(sid)
	offer, ok := after.PendingOfferForSession(sid)
	if !ok || offer.OfferID != "offer-r" || offer.Title != "Across restart" {
		t.Fatalf("恢复出的询问不符：%+v ok=%v", offer, ok)
	}
	after.ResolveOffer("offer-r", collabdata.SpawnOfferDecision{Action: collabdata.SpawnOfferAccept})
	hub := h.rt.Collab.Hub()
	waitFor(t, "答复送到会话", func() bool { return hub.ReadyCount(sid) > 0 })
	batch, _ := hub.Claim(sid, delivery.ClaimWake, delivery.InboundPolicyModeParity, "auto")
	if _, _, err := delivery.InjectBatch(ctx, h.store, hub, batch, false); err != nil {
		t.Fatal(err)
	}

	// 答复写进会话以后再重启，不再问第二遍，状态也认得出来。
	third := h.newModule(Options{Clock: time.Now})
	t.Cleanup(third.Close)
	third.ensureSessionHydrated(ctx, sid)
	if got := offerStatus(t, third, sid, "offer-r"); got != collabdata.ProposalOfferAccepted {
		t.Fatalf("重启后应认得已经同意，实际 %s", got)
	}
	recs, err := h.store.Records(ctx, sid)
	if err != nil || lastUnansweredOffer(recs, sid) != "" {
		t.Fatalf("已有答复的询问不应再算没答复：err=%v", err)
	}
}

func TestOfferExpiredWhileClosedIsNotAskedAgain(t *testing.T) {
	h := newOfferHarness(t)
	sid := h.newTopSession(t)
	start := time.Now()
	before := h.newModule(Options{Clock: func() time.Time { return start }})
	h.persistOffer(t, sid, "offer-old", h.ask(t, before, sid, "offer-old", "Across restart", nil))
	before.Close()
	h.onUI(h.app.AgentRuntime.ClearApprovals)

	after := h.newModule(Options{Clock: func() time.Time { return start.Add(DefaultOfferTimeout + time.Minute) }})
	t.Cleanup(after.Close)
	after.RestoreOffers(sid)
	waitFor(t, "补上询问没有结果的说明", func() bool { return after.svc.OfferAnswerUndelivered(sid, "offer-old") })
	if h.cards() != 0 || h.rt.Collab.Hub().ReadyCount(sid) != 0 {
		t.Fatal("应用关着时过期的询问不应再弹卡或唤醒会话")
	}
	if got := offerStatus(t, after, sid, "offer-old"); got != collabdata.ProposalExpired {
		t.Fatalf("应显示已过期，实际 %s", got)
	}
	if text := h.heldText(sid); !strings.Contains(text, "closed without an answer") {
		t.Fatalf("用户再开口时应让模型知道不用再等：%q", text)
	}
}

func TestAnswerDuringAnotherTurnCountsAsPersonInput(t *testing.T) {
	h := newOfferHarness(t)
	sid := h.newTopSession(t)
	mod := h.newModule(Options{Clock: time.Now})
	t.Cleanup(mod.Close)
	h.ask(t, mod, sid, "offer-mid", "Mid turn", nil)

	// 会话正被子智能体结果唤醒着跑，用户这时点了同意：这一轮要允许模型接着开会话。
	causes := h.rt.Collab.Causes()
	h.rt.Collab.BeginTurn(sid, "turn-report", delivery.TurnCause{By: delivery.CauseReport, SourceID: "child"})
	if causes.CanAutoSpawn(sid) {
		t.Fatal("前置条件：汇报唤醒的回合不允许开会话")
	}
	mod.ResolveOffer("offer-mid", collabdata.SpawnOfferDecision{Action: collabdata.SpawnOfferAccept})
	waitFor(t, "答复就绪", func() bool { return h.rt.Collab.Hub().ReadyCount(sid) > 0 })
	if !causes.CanAutoSpawn(sid) {
		t.Fatal("用户点了卡片以后，正在跑的回合应按用户发起处理")
	}
	batch, ok := h.rt.Collab.Hub().Claim(sid, delivery.ClaimStep, delivery.InboundPolicyModeParity, "auto")
	if !ok || !strings.Contains(batch.Text, "Mid turn") {
		t.Fatalf("正在跑的回合应在步骤边界读到答复：%q", batch.Text)
	}
}
