// hydrate_test.go 验证 plume.spawn-session 的无 KV 重启恢复、分叉视图继承态隔离、
// 单次异步水合与 Launch 围栏及读后 launchRev 并发交错保护。
package spawnsession

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func waitUntilSpawn(t *testing.T, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	tk := time.NewTicker(5 * time.Millisecond)
	defer tk.Stop()
	for {
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s", desc)
		}
		<-tk.C
	}
}

func appendToolHistory(t *testing.T, ctx context.Context, store *session.Store, sid string, ts int64, call llm.Content, result llm.Content) {
	t.Helper()
	if err := store.Append(ctx, sid, llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{call}, Timestamp: ts}); err != nil {
		t.Fatalf("append tool_use %s: %v", call.ID, err)
	}
	if err := store.Append(ctx, sid, llm.Message{Role: llm.RoleUser, Content: []llm.Content{result}, Timestamp: ts + 1}); err != nil {
		t.Fatalf("append tool_result %s: %v", result.ToolUseID, err)
	}
}

// persistAnswer 等用户的答复送到，并像真实回合那样写进会话记录。
func (h *spawnTestHarness) persistAnswer(t *testing.T, sid string) {
	t.Helper()
	hub := h.rt.Collab.Hub()
	waitUntilSpawn(t, "offer answer", func() bool { return hub.ReadyCount(sid) > 0 })
	batch, _ := hub.Claim(sid, delivery.ClaimWake, delivery.InboundPolicyModeParity, "auto")
	if _, _, err := delivery.InjectBatch(context.Background(), h.store, hub, batch, false); err != nil {
		t.Fatalf("persist offer answer: %v", err)
	}
}

func TestSpawnRestartHydrationAndInheritedViewIsolation(t *testing.T) {
	ctx := context.Background()
	h := newSpawnTestHarness(t)
	originTS := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC).UnixMilli()
	top, err := h.store.CreateWithOptions(ctx, session.CreateOptions{ProjectID: "p1", CWD: "/repo", Title: "Main"})
	if err != nil {
		t.Fatal(err)
	}

	// 在 mod1 上运行 own_initiative、两步式 Offer、孤儿 Offer、失败 step2 Offer 与 hand_off_to_session，并写入 SQLite 历史。
	pendingCh := make(chan collabdata.OfferView, 4)
	commonGit := func(context.Context, string) (string, error) { return "/repo/.git", nil }
	mod1 := h.newModule(Options{
		Clock:          time.Now,
		OfferTimeout:   2 * time.Second,
		CommonDirFn:    commonGit,
		OnOfferPending: func(v collabdata.OfferView) { pendingCh <- v },
	})
	spawn1 := mod1.Tools()[0]
	ho1 := mod1.Tools()[1]

	ownedInput := json.RawMessage(`{"initiation":"own_initiative","title":"Owned card","summary":"Follow up","prompt":"Do owned task","background":"` + validBackground + `"}`)
	ownedOut := spawn1.Execute(ctx, &agent.ToolContext{SessionID: top.ID, CallID: "prop-owned"}, ownedInput)
	if ownedOut.IsError {
		t.Fatalf("own_initiative failed: %+v", ownedOut)
	}
	appendToolHistory(t, ctx, h.store, top.ID, originTS,
		llm.Content{Type: "tool_use", ID: "prop-owned", Name: ToolSpawnSession, Input: ownedInput},
		llm.Content{Type: "tool_result", ToolUseID: "prop-owned", Details: ownedOut.Details},
	)

	// 两步式 Offer（成功完成 step2）。
	step1Input := json.RawMessage(`{"initiation":"offer","title":"Two step task"}`)
	go func() {
		o := <-pendingCh
		mod1.ResolveOffer(o.OfferID, collabdata.SpawnOfferDecision{Action: collabdata.SpawnOfferAccept})
	}()
	step1Out := spawn1.Execute(ctx, &agent.ToolContext{SessionID: top.ID, CallID: "offer-two"}, step1Input)
	if step1Out.IsError {
		t.Fatalf("offer step1 failed: %+v", step1Out)
	}
	appendToolHistory(t, ctx, h.store, top.ID, originTS+10,
		llm.Content{Type: "tool_use", ID: "offer-two", Name: ToolSpawnSession, Input: step1Input},
		llm.Content{Type: "tool_result", ToolUseID: "offer-two", Details: step1Out.Details},
	)
	h.persistAnswer(t, top.ID)
	step2Input := json.RawMessage(`{"initiation":"offer","proposal_id":"offer-two","prompt":"Implement cache","background":"` + validBackground + `"}`)
	step2Out := spawn1.Execute(ctx, &agent.ToolContext{SessionID: top.ID, CallID: "call-two-launch"}, step2Input)
	if step2Out.IsError {
		t.Fatalf("offer step2 failed: %+v", step2Out)
	}
	appendToolHistory(t, ctx, h.store, top.ID, originTS+20,
		llm.Content{Type: "tool_use", ID: "call-two-launch", Name: ToolSpawnSession, Input: step2Input},
		llm.Content{Type: "tool_result", ToolUseID: "call-two-launch", Details: step2Out.Details},
	)
	var step2Det collabdata.SpawnProposalView
	if err := json.Unmarshal(step2Out.Details, &step2Det); err != nil || step2Det.StartedSessionID == "" {
		t.Fatalf("step2 details mismatch: err=%v det=%+v", err, step2Det)
	}

	// 孤儿 Offer（同意但无 step2）与失败 step2 Offer（重启后均须恢复为 pending）。
	orphanInput := json.RawMessage(`{"initiation":"offer","title":"Orphan task"}`)
	go func() {
		o := <-pendingCh
		mod1.ResolveOffer(o.OfferID, collabdata.SpawnOfferDecision{Action: collabdata.SpawnOfferAccept})
	}()
	orphanOut := spawn1.Execute(ctx, &agent.ToolContext{SessionID: top.ID, CallID: "offer-orphan"}, orphanInput)
	if orphanOut.IsError {
		t.Fatalf("orphan offer failed: %+v", orphanOut)
	}
	appendToolHistory(t, ctx, h.store, top.ID, originTS+30,
		llm.Content{Type: "tool_use", ID: "offer-orphan", Name: ToolSpawnSession, Input: orphanInput},
		llm.Content{Type: "tool_result", ToolUseID: "offer-orphan", Details: orphanOut.Details},
	)
	h.persistAnswer(t, top.ID)
	failStep1Input := json.RawMessage(`{"initiation":"offer","title":"Failed step2 task"}`)
	// 旧版本等用户选完才返回，选择直接写在工具结果里；升级后仍要认得。
	failStep1Details := json.RawMessage(`{"proposalId":"offer-fail-step2","callId":"offer-fail-step2","originSessionId":"` + top.ID +
		`","initiation":"offer","title":"Failed step2 task","context":"fresh","createdAt":` + strconv.FormatInt(originTS+35, 10) + `,"status":"offer_accepted"}`)
	appendToolHistory(t, ctx, h.store, top.ID, originTS+35,
		llm.Content{Type: "tool_use", ID: "offer-fail-step2", Name: ToolSpawnSession, Input: failStep1Input},
		llm.Content{Type: "tool_result", ToolUseID: "offer-fail-step2", Details: failStep1Details},
	)
	failStep2Input := json.RawMessage(`{"initiation":"offer","proposal_id":"offer-fail-step2","prompt":"Retry later","background":"` + validBackground + `"}`)
	appendToolHistory(t, ctx, h.store, top.ID, originTS+38,
		llm.Content{Type: "tool_use", ID: "call-fail-step2", Name: ToolSpawnSession, Input: failStep2Input},
		llm.Content{Type: "tool_result", ToolUseID: "call-fail-step2", IsError: true},
	)

	// hand_off_to_session 纳入统一提案机与历史扫描。
	hoInput := json.RawMessage(`{"title":"Handoff task","plan":"Finish migration"}`)
	hoOut := ho1.Execute(ctx, &agent.ToolContext{SessionID: top.ID, CallID: "call-ho"}, hoInput)
	if hoOut.IsError {
		t.Fatalf("hand_off_to_session failed: %+v", hoOut)
	}
	var hoDet collabdata.SpawnProposalView
	if err := json.Unmarshal(hoOut.Details, &hoDet); err != nil || hoDet.StartedSessionID == "" {
		t.Fatalf("hand_off details mismatch: err=%v det=%+v", err, hoDet)
	}
	if hoView, ok := mod1.ProposalView(ctx, top.ID, "call-ho"); !ok || !hoView.IsHandOff || hoView.Status != collabdata.ProposalStarted {
		t.Fatalf("hand_off must be stored in unified proposal map immediately, ok=%v view=%+v", ok, hoView)
	}
	appendToolHistory(t, ctx, h.store, top.ID, originTS+40,
		llm.Content{Type: "tool_use", ID: "call-ho", Name: ToolHandOffToSession, Input: hoInput},
		llm.Content{Type: "tool_result", ToolUseID: "call-ho", Details: hoOut.Details},
	)

	// 创建分叉会话，使其包含源会话提案历史（时间戳早于 forked.CreatedAt）。
	forked, err := h.store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID:  "p1",
		CWD:        "/repo",
		Title:      "Forked",
		ForkedFrom: top.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	appendToolHistory(t, ctx, h.store, forked.ID, originTS,
		llm.Content{Type: "tool_use", ID: "prop-owned", Name: ToolSpawnSession, Input: ownedInput},
		llm.Content{Type: "tool_result", ToolUseID: "prop-owned", Details: ownedOut.Details},
	)

	// 1. 验证 UI 读路径未水合时零同步扫库：仅投递异步任务，立即返回 false，执行后方可命中。
	queued := make(chan func(), 4)
	modUI := h.newModule(Options{
		CommonDirFn: commonGit,
		Spawn:       func(fn func()) { queued <- fn },
		BaseCtx:     func() context.Context { return ctx },
	})
	if _, ok := modUI.ProposalView(ctx, top.ID, "prop-owned"); ok {
		t.Fatal("unhydrated ProposalView must not synchronously scan SQLite")
	}
	select {
	case task := <-queued:
		task()
	default:
		t.Fatal("expected unhydrated ProposalView to schedule async hydration")
	}
	if v, ok := modUI.ProposalView(ctx, top.ID, "prop-owned"); !ok || v.Status != collabdata.ProposalPending {
		t.Fatalf("expected prop-owned hydrated after async task, ok=%v view=%+v", ok, v)
	}

	// 2. 重启后先从分叉子会话视图读取：共享状态严禁写入 ProposalInherited，源会话仍见 pending。
	mod2 := h.newModule(Options{
		CommonDirFn: commonGit,
		Spawn:       h.rt.Spawn,
		BaseCtx:     func() context.Context { return ctx },
	})
	_, _ = mod2.ProposalView(ctx, forked.ID, "prop-owned")
	waitUntilSpawn(t, "forked hydration", func() bool {
		v, ok := mod2.ProposalView(ctx, forked.ID, "prop-owned")
		return ok && v.Status == collabdata.ProposalInherited
	})
	if raw := mod2.loadState().proposals["prop-owned"]; raw.Status == collabdata.ProposalInherited {
		t.Fatalf("shared proposal state must never store ProposalInherited: %+v", raw)
	}
	if originView, ok := mod2.ProposalView(ctx, top.ID, "prop-owned"); !ok || originView.Status != collabdata.ProposalPending {
		t.Fatalf("origin session must still see pending after forked view read, ok=%v view=%+v", ok, originView)
	}

	// 3. 验证 hand_off_to_session 历史恢复、step1->step2 关联保持 offer_accepted 与孤儿/失败 step2 恢复 pending。
	mod2.OnTurnFinished(ctx, top.ID, "turn-after-restart", "completed")
	if vHO, ok := mod2.ProposalView(ctx, top.ID, "call-ho"); !ok || !vHO.IsHandOff || vHO.StartedSessionID != hoDet.StartedSessionID {
		t.Fatalf("expected hand_off recovered after restart, ok=%v view=%+v", ok, vHO)
	}
	if vTwo, ok := mod2.ProposalView(ctx, top.ID, "offer-two"); !ok || vTwo.Status != collabdata.ProposalOfferAccepted || vTwo.ErrorText != "" {
		t.Fatalf("launched two-step offer must stay offer_accepted after restart turn finish, ok=%v view=%+v", ok, vTwo)
	}
	if vOrphan, ok := mod2.ProposalView(ctx, top.ID, "offer-orphan"); !ok || vOrphan.Status != collabdata.ProposalPending || vOrphan.Context != string(ContextFork) || vOrphan.ErrorText == "" {
		t.Fatalf("orphaned offer must recover to pending fork card, ok=%v view=%+v", ok, vOrphan)
	}
	if vFailStep2, ok := mod2.ProposalView(ctx, top.ID, "offer-fail-step2"); !ok || vFailStep2.Status != collabdata.ProposalPending || vFailStep2.ErrorText == "" {
		t.Fatalf("offer whose step2 errored must recover to pending card, ok=%v view=%+v", ok, vFailStep2)
	}

	// 4. 验证重启后 st.links 从 SQLite SpawnedFromMeta 无 KV 水合（collectPromptLineage / Stats / Commands / OnSessionLive）。
	mod3 := h.newModule(Options{
		CommonDirFn: commonGit,
		Spawn:       h.rt.Spawn,
		BaseCtx:     func() context.Context { return ctx },
	})
	childCtx, err := mod3.ModelContextHook().TransformModelContext(ctx, agent.ModelContextInput{SessionID: step2Det.StartedSessionID})
	if err != nil || len(childCtx.Upsert) < 2 {
		t.Fatalf("expected child prompt lineage hydrated from SpawnedFromMeta, res=%+v err=%v", childCtx, err)
	}
	if st := mod3.Stats(); st.ActiveLinks < 2 {
		t.Fatalf("expected hydrated active links >= 2, got %+v", st)
	}
	mod3.OnSessionLive(step2Det.StartedSessionID, "t-live", 1, true, 0, false)
	if cmds := mod3.Commands(); len(cmds) < 2 || cmds[1].Name != CmdOpenPrefix+"1" {
		t.Fatalf("expected dynamic Cmd+K command for running hydrated link, got %+v", cmds)
	}

	// 5. 验证重启后 hasOwnedProposal 在路由前触发水合，不将既有 proposal_id 误判为新建 own_initiative。
	mod4 := h.newModule(Options{
		CommonDirFn: commonGit,
		Spawn:       h.rt.Spawn,
		BaseCtx:     func() context.Context { return ctx },
	})
	reuseInput := json.RawMessage(`{"initiation":"own_initiative","title":"Reuse owned","proposal_id":"prop-owned"}`)
	reuseOut := mod4.Tools()[0].Execute(ctx, &agent.ToolContext{SessionID: top.ID, CallID: "call-reuse"}, reuseInput)
	if reuseOut.IsError || !strings.Contains(reuseOut.Content, "Started") {
		t.Fatalf("hasOwnedProposal must hydrate before routing own_initiative with existing proposal_id, got %+v", reuseOut)
	}

	// 6. 验证 plume.worktree 停用时 WorktreeSupported 与 ProposalView 显式返回 &false。
	modOff := h.newModule(Options{
		CommonDirFn:       commonGit,
		WorktreeAvailable: func() bool { return false },
		Spawn:             h.rt.Spawn,
		BaseCtx:           func() context.Context { return ctx },
	})
	if wt := modOff.WorktreeSupported(ctx, top.ID); wt == nil || *wt {
		t.Fatalf("disabled plume.worktree must return explicit &false, got %v", wt)
	}
	modOff.ensureSessionHydrated(ctx, top.ID)
	if vOff, ok := modOff.ProposalView(ctx, top.ID, "offer-orphan"); !ok || vOff.WorktreeSupported == nil || *vOff.WorktreeSupported {
		t.Fatalf("ProposalView under disabled plume.worktree must carry explicit &false, ok=%v view=%+v", ok, vOff)
	}
}

func TestSpawnHydrationSkipsInFlightAndStaleLaunch(t *testing.T) {
	ctx := context.Background()
	h := newSpawnTestHarness(t)
	top, err := h.store.CreateWithOptions(ctx, session.CreateOptions{ProjectID: "p1", CWD: "/repo", Title: "Main"})
	if err != nil {
		t.Fatal(err)
	}
	mod := h.newModule(Options{
		Spawn:   h.rt.Spawn,
		BaseCtx: func() context.Context { return ctx },
	})
	rawIn := json.RawMessage(`{"initiation":"own_initiative","title":"Rollback race","summary":"Guard uncommitted child","prompt":"Do task","background":"` + validBackground + `"}`)
	out := mod.Tools()[0].Execute(ctx, &agent.ToolContext{SessionID: top.ID, CallID: "prop-inflight"}, rawIn)
	if out.IsError {
		t.Fatalf("own_initiative failed: %+v", out)
	}
	appendToolHistory(t, ctx, h.store, top.ID, time.Now().UnixMilli(),
		llm.Content{Type: "tool_use", ID: "prop-inflight", Name: ToolSpawnSession, Input: rawIn},
		llm.Content{Type: "tool_result", ToolUseID: "prop-inflight", Details: out.Details},
	)

	// 1. 模拟 Launch 持有在途围栏期间已将临时子会话写入 SQLite，但初始化脚本尚未完成且可能回滚。
	if existingID, busy := mod.acquireLaunchFence("prop-inflight", "call-step2-inflight"); existingID != "" || busy {
		t.Fatalf("acquireLaunchFence unexpected: existing=%q busy=%v", existingID, busy)
	}
	tempChild, err := h.store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "p1",
		CWD:       "/repo-wt",
		Title:     "Uncommitted child",
		SpawnedFrom: &session.SpawnedFromInfo{
			SessionID:  top.ID,
			ToolCallID: "call-step2-inflight",
			ReportBack: true,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	tempSingle, err := h.store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "p1",
		CWD:       "/repo-wt-single",
		Title:     "Uncommitted single child",
		SpawnedFrom: &session.SpawnedFromInfo{
			SessionID:  top.ID,
			ToolCallID: "prop-inflight",
			ReportBack: true,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	mod.hydrateLinksNow(ctx, false)
	mod.hydrateSessionNow(ctx, top.ID, false)
	if v, ok := mod.ProposalView(ctx, top.ID, "prop-inflight"); !ok || v.Status != collabdata.ProposalPending {
		t.Fatalf("hydration during in-flight Launch must keep proposal pending, ok=%v view=%+v", ok, v)
	}
	st := mod.loadState()
	if st.startedByProposal["prop-inflight"] != "" || st.startedByProposal["call-step2-inflight"] != "" {
		t.Fatalf("hydration must not record uncommitted startedByProposal: %+v", st.startedByProposal)
	}
	if _, ok := st.links[tempChild.ID]; ok {
		t.Fatalf("hydration must not link uncommitted step2 child %s", tempChild.ID)
	}
	if _, ok := st.links[tempSingle.ID]; ok {
		t.Fatalf("hydration must not link uncommitted single-step child %s", tempSingle.ID)
	}

	mod.recordLaunchFailure("prop-inflight", "call-step2-inflight", "simulated worktree init failure")
	mod.releaseLaunchFence("prop-inflight", "call-step2-inflight")
	if v, ok := mod.ProposalView(ctx, top.ID, "prop-inflight"); !ok || v.Status != collabdata.ProposalPending || !strings.Contains(v.ErrorText, "simulated worktree init failure") {
		t.Fatalf("after rollback proposal must stay pending with error text, ok=%v view=%+v", ok, v)
	}

	// 2. 注入读后切换交错屏障：在 hydrateSessionNow 读出包含未提交临时子会话的 SQLite 快照之后、
	// mutate 写回之前，完成 Launch 回滚并释放围栏（使 startingProposals 为空且 launchRev 递增），
	// 验证纯靠 st.launchRev != startRev 丢弃过期快照且不锁死 hydrated/linksHydrated。
	hRace := newSpawnTestHarness(t)
	topRace, err := hRace.store.CreateWithOptions(ctx, session.CreateOptions{ProjectID: "p1", CWD: "/repo", Title: "Main Race"})
	if err != nil {
		t.Fatal(err)
	}
	inReadBarrier := make(chan struct{})
	releaseReadBarrier := make(chan struct{})
	var armBarrier atomic.Bool
	hydrateDone := make(chan struct{}, 2)
	modRace := hRace.newModule(Options{
		CommonDirFn: func(context.Context, string) (string, error) {
			// hydrateSessionNow 在 store.List 与 store.Records 完成后、mutate 写回前调用 CommonDirFn，
			// 利用该已有依赖点精确制造 startRev 读后切换交错。
			if armBarrier.CompareAndSwap(true, false) {
				close(inReadBarrier)
				<-releaseReadBarrier
			}
			return "/repo/.git", nil
		},
		Spawn: func(fn func()) {
			go func() {
				fn()
				hydrateDone <- struct{}{}
			}()
		},
		BaseCtx: func() context.Context { return ctx },
	})
	staleIn := json.RawMessage(`{"initiation":"own_initiative","title":"Stale snapshot race","summary":"Verify startRev barrier","prompt":"Do task","background":"` + validBackground + `"}`)
	staleOut := modRace.Tools()[0].Execute(ctx, &agent.ToolContext{SessionID: topRace.ID, CallID: "prop-stale"}, staleIn)
	if staleOut.IsError {
		t.Fatalf("own_initiative failed: %+v", staleOut)
	}
	appendToolHistory(t, ctx, hRace.store, topRace.ID, time.Now().UnixMilli(),
		llm.Content{Type: "tool_use", ID: "prop-stale", Name: ToolSpawnSession, Input: staleIn},
		llm.Content{Type: "tool_result", ToolUseID: "prop-stale", Details: staleOut.Details},
	)
	tempStale, err := hRace.store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "p1",
		CWD:       "/repo-wt-stale",
		Title:     "Stale uncommitted child",
		SpawnedFrom: &session.SpawnedFromInfo{
			SessionID:  topRace.ID,
			ToolCallID: "prop-stale",
			ReportBack: true,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	armBarrier.Store(true)
	modRace.scheduleSessionHydration(ctx, topRace.ID)
	<-inReadBarrier

	// 在水合已读完 SQLite 后、写回内存前，模拟 Launch 回滚删除临时子会话并释放围栏。
	if existingID, busy := modRace.acquireLaunchFence("prop-stale", ""); existingID != "" || busy {
		t.Fatalf("acquireLaunchFence unexpected: existing=%q busy=%v", existingID, busy)
	}
	if err := hRace.store.Delete(ctx, tempStale.ID); err != nil {
		t.Fatalf("delete rolled-back child: %v", err)
	}
	modRace.recordLaunchFailure("prop-stale", "", "simulated worktree init failure")
	modRace.releaseLaunchFence("prop-stale", "")
	close(releaseReadBarrier)
	<-hydrateDone

	stRace := modRace.loadState()
	if stRace.hydrating[topRace.ID] {
		t.Fatal("stale hydration must clear hydrating flag")
	}
	if stRace.hydrated[topRace.ID] || stRace.linksHydrated {
		t.Fatalf("stale hydration must not lock hydrated/linksHydrated: hydrated=%v linksHydrated=%v", stRace.hydrated[topRace.ID], stRace.linksHydrated)
	}
	if stRace.startedByProposal["prop-stale"] != "" {
		t.Fatalf("stale snapshot must not write startedByProposal: %+v", stRace.startedByProposal)
	}
	if _, linked := stRace.links[tempStale.ID]; linked {
		t.Fatalf("stale snapshot must not link rolled-back child %s", tempStale.ID)
	}
	// 无并发切换时再次水合应正常锁定 hydrated，且提案保持 pending 并展示失败原因。
	modRace.hydrateSessionNow(ctx, topRace.ID, false)
	if !modRace.loadState().hydrated[topRace.ID] {
		t.Fatal("subsequent clean hydration must lock hydrated[sid]")
	}
	if v, ok := modRace.ProposalView(ctx, topRace.ID, "prop-stale"); !ok || v.Status != collabdata.ProposalPending || !strings.Contains(v.ErrorText, "simulated worktree init failure") {
		t.Fatalf("proposal must remain pending with failure text after stale snapshot discard, ok=%v view=%+v", ok, v)
	}
}
