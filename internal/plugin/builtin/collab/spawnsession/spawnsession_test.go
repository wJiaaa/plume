// spawnsession_test.go 验证 L1 建议卡状态机、三模式 initiation、防链式开会话、每轮上限、7 天过期、fork 继承禁点、worktree、延迟归档与 400 字汇报。
package spawnsession

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

type stubHost struct {
	mu            sync.Mutex
	store         *session.Store
	causes        *delivery.CauseTracker
	reports       *delivery.SpawnedReportTracker
	hub           *delivery.CollabHub
	wtRoot        string
	offersOn      bool
	now           time.Time
	startedTurns  []startedTurnCall
	wtInits       []wtInitCall
	wtInitErr     error
	archivedIDs   []string
	stateChanges  int
	stateCh       chan struct{}
	wakeCh        chan string
	wokenSessions []string
}

type startedTurnCall struct {
	SessionID string
	Prompt    string
	Model     string
	Effort    string
}

type wtInitCall struct {
	SessionID    string
	ProjectID    string
	ProjectRoot  string
	WorktreePath string
}

func newStubHost(t *testing.T) *stubHost {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	store, err := session.Open(ctx, filepath.Join(dir, "sessions.db"))
	if err != nil {
		t.Fatalf("open session store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	h := &stubHost{
		store:    store,
		causes:   delivery.NewCauseTracker(),
		reports:  delivery.NewSpawnedReportTracker(),
		wtRoot:   filepath.Join(dir, "worktrees"),
		offersOn: true,
		now:      time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC),
		stateCh:  make(chan struct{}, 32),
		wakeCh:   make(chan string, 16),
	}
	h.hub = delivery.NewCollabHub(delivery.CollabHubOptions{
		Window: 5 * time.Millisecond,
		OnWake: func(sessionID string, _ delivery.ReadyKind) {
			h.mu.Lock()
			h.wokenSessions = append(h.wokenSessions, sessionID)
			h.mu.Unlock()
			select {
			case h.wakeCh <- sessionID:
			default:
			}
		},
	})
	t.Cleanup(func() { h.hub.Close() })
	return h
}

func (h *stubHost) Store() *session.Store                          { return h.store }
func (h *stubHost) TurnCauses() *delivery.CauseTracker             { return h.causes }
func (h *stubHost) SpawnedReports() *delivery.SpawnedReportTracker { return h.reports }
func (h *stubHost) CollabHub() *delivery.CollabHub                 { return h.hub }
func (h *stubHost) WorktreeRootDir(_ session.Summary) string       { return h.wtRoot }
func (h *stubHost) OnStateChanged() {
	h.mu.Lock()
	h.stateChanges++
	h.mu.Unlock()
	select {
	case h.stateCh <- struct{}{}:
	default:
	}
}
func (h *stubHost) Now() time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.now
}
func (h *stubHost) OffersEnabled() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.offersOn
}
func (h *stubHost) SetOffersEnabled(on bool) {
	h.mu.Lock()
	h.offersOn = on
	h.mu.Unlock()
}
func (h *stubHost) StartSessionTurn(_ context.Context, sum session.Summary, prompt, model, effort string) error {
	h.mu.Lock()
	h.startedTurns = append(h.startedTurns, startedTurnCall{SessionID: sum.ID, Prompt: prompt, Model: model, Effort: effort})
	h.mu.Unlock()
	return nil
}
func (h *stubHost) RunWorktreeInit(_ context.Context, sessionID, projectID, projectRoot, worktreePath string) error {
	h.mu.Lock()
	h.wtInits = append(h.wtInits, wtInitCall{SessionID: sessionID, ProjectID: projectID, ProjectRoot: projectRoot, WorktreePath: worktreePath})
	err := h.wtInitErr
	h.mu.Unlock()
	return err
}
func (h *stubHost) ArchiveSession(ctx context.Context, sessionID string) error {
	if _, err := h.store.SetArchived(ctx, sessionID, true); err != nil {
		return err
	}
	h.mu.Lock()
	h.archivedIDs = append(h.archivedIDs, sessionID)
	h.mu.Unlock()
	return nil
}

func findTool(t *testing.T, svc *Service, name string) agent.Tool {
	t.Helper()
	for _, tl := range NewTools(svc) {
		if tl.Definition().Name == name {
			return tl
		}
	}
	t.Fatalf("tool %q not found", name)
	return nil
}

func TestSpawnSessionThreeInitiationsAndHumanGuard(t *testing.T) {
	ctx := context.Background()
	h := newStubHost(t)
	origin, err := h.store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "proj-1", CWD: t.TempDir(), Title: "Origin", Model: "p/m1", ThinkingEffort: "medium",
	})
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(h, nil, nil)
	spawnTool := findTool(t, svc, ToolSpawnSession)
	handOffTool := findTool(t, svc, ToolHandOffToSession)

	// 校验 ToolMeta 与 TopLevelOnly 契约。
	for _, tl := range NewTools(svc) {
		mp, ok := tl.(agent.ToolMetadataProvider)
		if !ok || mp.Meta().Plugin != PluginID || !mp.Meta().Builtin {
			t.Fatalf("unexpected ToolMeta on %s", tl.Definition().Name)
		}
		top, ok := tl.(agent.TopLevelOnlyTool)
		if !ok || !top.TopLevelOnly() {
			t.Fatalf("tool %s must be TopLevelOnly", tl.Definition().Name)
		}
	}

	// 1. 非人类唤醒（CausePeer / 未设置）：强拒 offer、user_asked、hand_off，并提示使用 own_initiative。
	h.causes.SetCause(origin.ID, delivery.TurnCause{By: delivery.CausePeer, SourceID: "other"})
	tcPeer := &agent.ToolContext{SessionID: origin.ID, TurnID: "turn-1", CallID: "c-peer", IsTopLevel: true}

	for _, tc := range []struct {
		tool agent.Tool
		raw  string
	}{
		{spawnTool, `{"initiation":"user_asked","title":"A","prompt":"do A"}`},
		{spawnTool, `{"initiation":"offer","title":"B"}`},
		{handOffTool, `{"title":"C","prompt":"do C"}`},
	} {
		out := tc.tool.Execute(ctx, tcPeer, json.RawMessage(tc.raw))
		if !out.IsError || !strings.Contains(out.Content, "own_initiative") {
			t.Fatalf("non-human turn must reject %s and suggest own_initiative, got: %+v", tc.tool.Definition().Name, out)
		}
	}

	// 非人类唤醒下 own_initiative 放行。
	longBg := strings.Repeat("这是完整背景说明，涵盖当前目标、已确认约束与该独立子任务衔接点。", 3)
	outProp := spawnTool.Execute(ctx, tcPeer, json.RawMessage(`{"initiation":"own_initiative","title":"Suggest Task","summary":"Split work","background":"`+longBg+`","prompt":"run check"}`))
	if outProp.IsError {
		t.Fatalf("own_initiative should be allowed on non-human turn: %+v", outProp)
	}

	// 2. 人类触发：user_asked 当场开启并写入 SpawnedFromMeta。
	h.causes.SetCause(origin.ID, delivery.TurnCause{By: delivery.CauseHuman})
	tcHuman := &agent.ToolContext{SessionID: origin.ID, TurnID: "turn-2", CallID: "c-user-asked", IsTopLevel: true}
	outAsked := spawnTool.Execute(ctx, tcHuman, json.RawMessage(`{"initiation":"user_asked","title":"Audit API","background":"`+longBg+`","prompt":"audit endpoints","name":"api-audit"}`))
	if outAsked.IsError {
		t.Fatalf("user_asked failed: %+v", outAsked)
	}
	var det SpawnToolDetails
	if err := json.Unmarshal(outAsked.Details, &det); err != nil || det.StartedSessionID == "" {
		t.Fatalf("expected startedSessionId in details: %s", string(outAsked.Details))
	}
	spawned, err := h.store.Get(ctx, det.StartedSessionID)
	if err != nil {
		t.Fatal(err)
	}
	if spawned.SpawnedFromMeta == nil || spawned.SpawnedFromMeta.SessionID != origin.ID ||
		spawned.SpawnedFromMeta.ToolCallID != "c-user-asked" || spawned.SpawnedFromMeta.Name != "api-audit" ||
		!spawned.SpawnedFromMeta.ReportBack {
		t.Fatalf("unexpected SpawnedFromMeta: %+v", spawned.SpawnedFromMeta)
	}

	// 非法 name 拒绝。
	badName := spawnTool.Execute(ctx, tcHuman, json.RawMessage(`{"initiation":"user_asked","title":"Bad","prompt":"x","name":"Bad_Name!"}`))
	if !badName.IsError {
		t.Fatalf("invalid name must fail: %+v", badName)
	}

	// 3. offer 两步流：先不带 prompt 询问 -> 用户同意选模型与档位 -> 再带 proposal_id+prompt 启动。
	offerOutCh := make(chan agent.ToolOutput, 1)
	go func() {
		tcOffer := &agent.ToolContext{SessionID: origin.ID, TurnID: "turn-2", CallID: "c-offer-1", IsTopLevel: true}
		offerOutCh <- spawnTool.Execute(ctx, tcOffer, json.RawMessage(`{"initiation":"offer","title":"Refactor Auth","summary":"Separate auth cleanup"}`))
	}()
	var pending PendingOffer
	waitOffer := func(sid string) PendingOffer {
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		for {
			if p, ok := svc.PendingOfferFor(sid); ok {
				return p
			}
			select {
			case <-h.stateCh:
			case <-timer.C:
				t.Fatalf("timed out waiting for pending offer on %s", sid)
			}
		}
	}
	pending = waitOffer(origin.ID)
	if !svc.ResolveOffer(pending.ID, OfferDecision{Action: OfferAccept, Model: "p/m2", ThinkingEffort: "high"}) {
		t.Fatal("ResolveOffer failed")
	}
	offerOut := <-offerOutCh
	if offerOut.IsError || !strings.Contains(offerOut.Content, pending.ID) {
		t.Fatalf("unexpected offer accept output: %+v", offerOut)
	}
	// 第二步带 proposal_id 与 prompt 启动，应沿用用户选定的 p/m2 与 high。
	tcStep2 := &agent.ToolContext{SessionID: origin.ID, TurnID: "turn-2", CallID: "c-offer-2", IsTopLevel: true}
	step2Out := spawnTool.Execute(ctx, tcStep2, json.RawMessage(`{"initiation":"user_asked","proposal_id":"`+pending.ID+`","title":"Refactor Auth","context":"fork","prompt":"clean up auth module"}`))
	if step2Out.IsError {
		t.Fatalf("offer step2 failed: %+v", step2Out)
	}
	h.mu.Lock()
	lastTurn := h.startedTurns[len(h.startedTurns)-1]
	h.mu.Unlock()
	if lastTurn.Model != "p/m2" || lastTurn.Effort != "high" {
		t.Fatalf("expected user-selected model/effort p/m2+high, got %+v", lastTurn)
	}

	// 4. offer 选择「以后不再问」关闭 OffersEnabled。
	neverCh := make(chan agent.ToolOutput, 1)
	go func() {
		tcNever := &agent.ToolContext{SessionID: origin.ID, TurnID: "turn-2", CallID: "c-offer-never", IsTopLevel: true}
		neverCh <- spawnTool.Execute(ctx, tcNever, json.RawMessage(`{"initiation":"offer","title":"Another"}`))
	}()
	neverID := waitOffer(origin.ID).ID
	svc.ResolveOffer(neverID, OfferDecision{Action: OfferNeverAsk})
	<-neverCh
	if h.OffersEnabled() {
		t.Fatal("OfferNeverAsk must disable OffersEnabled")
	}
}

func TestProposalLimitsExpirationInheritedAndDismissedCap(t *testing.T) {
	ctx := context.Background()
	h := newStubHost(t)
	origin, err := h.store.CreateWithOptions(ctx, session.CreateOptions{CWD: t.TempDir(), Title: "Origin"})
	if err != nil {
		t.Fatal(err)
	}
	var savedDismissed []string
	svc := NewService(h, nil, func(ids []string) { savedDismissed = ids })
	spawnTool := findTool(t, svc, ToolSpawnSession)
	dismissTool := findTool(t, svc, ToolDismissTask)

	// 1. 每轮 own_initiative ≤ 3 张硬约束。
	for i := 1; i <= 3; i++ {
		tc := &agent.ToolContext{SessionID: origin.ID, TurnID: "turn-limit", CallID: "call-p-" + string(rune('0'+i)), IsTopLevel: true}
		out := spawnTool.Execute(ctx, tc, json.RawMessage(`{"initiation":"own_initiative","title":"Idea","summary":"Short card summary","context":"fork","prompt":"do idea"}`))
		if out.IsError {
			t.Fatalf("proposal %d should succeed: %+v", i, out)
		}
	}
	tc4 := &agent.ToolContext{SessionID: origin.ID, TurnID: "turn-limit", CallID: "call-p-4", IsTopLevel: true}
	if out4 := spawnTool.Execute(ctx, tc4, json.RawMessage(`{"initiation":"own_initiative","title":"Idea 4","summary":"Short card summary","context":"fork","prompt":"do idea 4"}`)); !out4.IsError {
		t.Fatalf("4th own_initiative proposal in same turn must be rejected: %+v", out4)
	}

	// 2. 7 天过期与 dismiss_task 撤回。
	createdAt := h.Now().UnixMilli()
	detPending, _ := json.Marshal(SpawnToolDetails{
		ProposalID: "p-exp", Initiation: InitiationOwnInitiative, Title: "Old Idea",
		OriginSessionID: origin.ID, CreatedAt: createdAt, Status: string(ProposalPending),
	})
	recMsg := llm.Message{
		Role: llm.RoleAssistant, Timestamp: createdAt,
		Content: []llm.Content{{Type: "tool_use", ID: "p-exp", Name: ToolSpawnSession, Input: json.RawMessage(`{"initiation":"own_initiative","title":"Old Idea"}`)}},
	}
	resMsg := llm.Message{
		Role: llm.RoleUser, Timestamp: createdAt,
		Content: []llm.Content{{Type: "tool_result", ToolUseID: "p-exp", Name: ToolSpawnSession, Details: detPending}},
	}
	_ = h.store.Append(ctx, origin.ID, recMsg)
	_ = h.store.Append(ctx, origin.ID, resMsg)

	recs, _ := h.store.Records(ctx, origin.ID)
	statesNow := DeriveProposalStates(origin, recs, []session.Summary{origin}, svc.Dismissed(), h.Now())
	if statesNow["p-exp"].Status != ProposalPending || !statesNow["p-exp"].CanStart() {
		t.Fatalf("expected pending before 7d, got %+v", statesNow["p-exp"])
	}
	statesLater := DeriveProposalStates(origin, recs, []session.Summary{origin}, svc.Dismissed(), h.Now().Add(ProposalTTL+time.Second))
	if statesLater["p-exp"].Status != ProposalExpired || statesLater["p-exp"].CanStart() {
		t.Fatalf("expected expired after 7d, got %+v", statesLater["p-exp"])
	}

	// 3. fork / hand_off 继承来的旧建议卡标为 inherited 且 StartProposal 拒绝开启。
	h.causes.SetCause(origin.ID, delivery.TurnCause{By: delivery.CauseHuman})
	handOff := findTool(t, svc, ToolHandOffToSession)
	hoOut := handOff.Execute(ctx, &agent.ToolContext{SessionID: origin.ID, TurnID: "turn-ho", CallID: "c-ho", IsTopLevel: true},
		json.RawMessage(`{"title":"Handed Task","prompt":"continue work"}`))
	if hoOut.IsError {
		t.Fatalf("hand_off_to_session failed: %+v", hoOut)
	}
	var hoDet HandOffToolDetails
	_ = json.Unmarshal(hoOut.Details, &hoDet)
	childSum, err := h.store.Get(ctx, hoDet.StartedSessionID)
	if err != nil {
		t.Fatal(err)
	}
	childRecs, _ := h.store.Records(ctx, childSum.ID)
	inheritedStates := DeriveProposalStates(childSum, childRecs, []session.Summary{origin, childSum}, svc.Dismissed(), h.Now())
	inheritedProp := inheritedStates["p-exp"]
	if inheritedProp.Status != ProposalInherited || inheritedProp.CanStart() {
		t.Fatalf("forked proposal must be inherited and non-startable, got %+v", inheritedProp)
	}
	if _, err := svc.StartProposal(ctx, childSum.ID, inheritedProp, "", "", false); !errors.Is(err, ErrProposalNotStartable) {
		t.Fatalf("StartProposal on inherited card must fail with ErrProposalNotStartable, got %v", err)
	}

	// 4. dismiss_task 撤回 + dismissed 集合上限 200 条 FIFO 淘汰。
	dOut := dismissTool.Execute(ctx, &agent.ToolContext{SessionID: origin.ID, CallID: "c-dis", IsTopLevel: true},
		json.RawMessage(`{"proposal_id":"p-exp"}`))
	if dOut.IsError || !svc.Dismissed().Has("p-exp") {
		t.Fatalf("dismiss_task failed: %+v", dOut)
	}
	for i := 0; i < MaxDismissedIDs+25; i++ {
		svc.Dismissed().Add("bulk-" + string(rune('a'+(i%26))) + "-" + time.Duration(i).String())
	}
	if got := len(svc.Dismissed().Snapshot()); got != MaxDismissedIDs {
		t.Fatalf("dismissed store must cap at %d, got %d", MaxDismissedIDs, got)
	}
	if len(savedDismissed) != MaxDismissedIDs || svc.Dismissed().Has("p-exp") {
		t.Fatalf("expected FIFO eviction of oldest entry and persisted callback len=%d", len(savedDismissed))
	}
}

func TestArchiveSessionDelayedAndReportBackAndPromptHook(t *testing.T) {
	ctx := context.Background()
	h := newStubHost(t)
	origin, err := h.store.CreateWithOptions(ctx, session.CreateOptions{CWD: t.TempDir(), Title: "Origin"})
	if err != nil {
		t.Fatal(err)
	}
	// 在来源会话写入对应 tool_use，便于 reportBack 校验 toolCallId 存活。
	_ = h.store.Append(ctx, origin.ID, llm.Message{
		Role:    llm.RoleAssistant,
		Content: []llm.Content{{Type: "tool_use", ID: "c-spawn-rep", Name: ToolSpawnSession}},
	})
	svc := NewService(h, nil, nil)
	h.causes.SetCause(origin.ID, delivery.TurnCause{By: delivery.CauseHuman})

	res, err := svc.LaunchNewSession(ctx, LaunchParams{
		OriginSessionID: origin.ID, ToolCallID: "c-spawn-rep", Title: "Worker", Prompt: "do work", Name: "worker-1", ReportBack: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	childID := res.Session.ID

	// 1. PromptHook 为 ReportBack 会话注入 childSection，普通会话不注入。
	hook := NewPromptHook(svc)
	secs := hook.PromptHook.StaticPromptSections(agent.PromptHookContext{SessionID: childID})
	if len(secs) != 1 || !strings.Contains(secs[0].Text, origin.ID) || !strings.Contains(secs[0].Text, "worker-1") || !strings.Contains(secs[0].Text, "400") {
		t.Fatalf("unexpected childSection: %+v", secs)
	}
	if origSecs := hook.PromptHook.StaticPromptSections(agent.PromptHookContext{SessionID: origin.ID}); len(origSecs) != 0 {
		t.Fatalf("non-reportBack session should not get childSection: %+v", origSecs)
	}

	// 2. archive_session 仅在正常完成时归档；取消时不归档。
	archTool := findTool(t, svc, ToolArchiveSession)
	out := archTool.Execute(ctx, &agent.ToolContext{SessionID: childID, CallID: "c-arch", IsTopLevel: true}, nil)
	if out.IsError || out.Terminate != "done" || !svc.IsPendingArchive(childID) {
		t.Fatalf("archive_session output mismatch: %+v", out)
	}
	svc.OnTurnStarted(childID)
	if _, archived, err := svc.OnTurnFinished(ctx, childID, "cancelled"); err != nil || archived {
		t.Fatalf("cancelled turn must not archive: archived=%v err=%v", archived, err)
	}

	// 再次登记并在子会话写入超 400 字回复后正常结束：既汇报 400 字又自动归档。
	_ = h.store.Append(ctx, childID, llm.Message{
		Role:    llm.RoleAssistant,
		Content: []llm.Content{{Type: "text", Text: strings.Repeat("结", 450)}},
	})
	svc.MarkPendingArchive(childID)
	h.causes.SetCause(childID, delivery.TurnCause{By: delivery.CauseLaunch, SourceID: origin.ID})
	svc.OnTurnStarted(childID)
	reported, archived, err := svc.OnTurnFinished(ctx, childID, "completed")
	if err != nil || !reported || !archived {
		t.Fatalf("expected reported=true archived=true, got reported=%v archived=%v err=%v", reported, archived, err)
	}
	after, _ := h.store.Get(ctx, childID)
	if !after.Archived {
		t.Fatal("child session should be archived in store")
	}
	// 等待聚批唤醒通道通知，消费批次验证 400 字正文截断与 <session-report> 包装。
	select {
	case wokeID := <-h.wakeCh:
		if wokeID != origin.ID {
			t.Fatalf("expected wake for %s, got %s", origin.ID, wokeID)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for CollabHub wake")
	}
	batch, ok := h.hub.ConsumeBoundary(origin.ID, false, nil, false)
	if !ok || len(batch.Items) == 0 || batch.Items[0].Spawned == nil {
		t.Fatalf("expected spawned report in CollabHub, got ok=%v batch=%+v", ok, batch)
	}
	sp := batch.Items[0].Spawned
	if sp.Title != "Worker" || sp.Name != "worker-1" || sp.Status != "done" ||
		!strings.HasSuffix(sp.Body, "…") || len([]rune(sp.Body)) != delivery.ReportMaxChars+1 {
		t.Fatalf("expected 400-rune + ellipsis report with human title Worker, got %+v", sp)
	}
	if !strings.Contains(batch.Text, delivery.SpawnedReportHead) ||
		!strings.Contains(batch.Text, `name="worker-1" title="Worker" status="done"`) ||
		!strings.Contains(batch.Text, delivery.SpawnedReportTailEnd) {
		t.Fatalf("expected Electron report framing in batch text, got %q", batch.Text)
	}
}

func TestSpawnSessionWorktreeAndConcurrentRace(t *testing.T) {
	ctx := context.Background()
	repoDir := initTempGitRepo(t)
	h := newStubHost(t)
	origin, err := h.store.CreateWithOptions(ctx, session.CreateOptions{ProjectID: "p-git", CWD: repoDir, Title: "Git Origin"})
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(h, nil, nil)
	h.causes.SetCause(origin.ID, delivery.TurnCause{By: delivery.CauseHuman})

	// 1. use_worktree=true 创建隔离 worktree 并调用 RunWorktreeInit。
	res, err := svc.LaunchNewSession(ctx, LaunchParams{
		OriginSessionID: origin.ID, ToolCallID: "c-wt", Title: "Isolated Fix", Prompt: "fix bug", Name: "iso-fix", UseWorktree: true, ReportBack: true,
	})
	if err != nil {
		t.Fatalf("LaunchNewSession with worktree failed: %v", err)
	}
	if res.WorktreePath == "" || res.WorktreePath == repoDir || res.Session.CWD != res.WorktreePath {
		t.Fatalf("expected isolated worktree path, got %+v", res)
	}
	if _, err := os.Stat(filepath.Join(res.WorktreePath, "README.md")); err != nil {
		t.Fatalf("worktree missing repo file: %v", err)
	}
	h.mu.Lock()
	wtInits := append([]wtInitCall(nil), h.wtInits...)
	h.mu.Unlock()
	if len(wtInits) != 1 || wtInits[0].SessionID != res.Session.ID || wtInits[0].WorktreePath != res.WorktreePath {
		t.Fatalf("expected RunWorktreeInit called with new session & worktree path, got %+v", wtInits)
	}

	// 2. RunWorktreeInit 失败时回滚会话与 worktree。
	h.mu.Lock()
	h.wtInitErr = errors.New("init script boom")
	h.mu.Unlock()
	if _, err := svc.LaunchNewSession(ctx, LaunchParams{
		OriginSessionID: origin.ID, ToolCallID: "c-wt-fail", Title: "Fail WT", Prompt: "x", UseWorktree: true, ReportBack: true,
	}); err == nil {
		t.Fatal("expected error when RunWorktreeInit fails")
	}

	// 3. 并发竞态压测（-race）：多协程同时抢占 own_initiative 槽位、读写 dismissed、挂起与释放 offer。
	var wg sync.WaitGroup
	var okCount int
	var mu sync.Mutex
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if err := svc.reserveOwnInitiativeSlot(ctx, origin.ID, "race-turn"); err == nil {
				mu.Lock()
				okCount++
				mu.Unlock()
			}
			svc.Dismissed().Add("race-dis-" + string(rune('a'+idx)))
			_ = svc.Dismissed().Snapshot()
		}(i)
	}
	wg.Wait()
	if okCount != MaxProposalsPerTurn {
		t.Fatalf("concurrent own_initiative slots must strictly allow %d, got %d", MaxProposalsPerTurn, okCount)
	}
}

func TestDismissedStoreConcurrentAddNeverDeliversStaleSnapshot(t *testing.T) {
	const total = 32
	var cbMu sync.Mutex
	var prevSnap []string
	var lastSnap []string
	var orderErr string

	store := NewDismissedStore(nil, func(ids []string) {
		cbMu.Lock()
		defer cbMu.Unlock()
		if len(ids) < len(prevSnap) {
			orderErr = "snapshot length regressed"
		}
		for i, oldID := range prevSnap {
			if i >= len(ids) || ids[i] != oldID {
				orderErr = "snapshot prefix diverged or regressed"
				break
			}
		}
		prevSnap = append([]string(nil), ids...)
		lastSnap = append([]string(nil), ids...)
	})

	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < total; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			store.Add(fmt.Sprintf("prop-%02d", idx))
		}(i)
	}
	close(start)
	wg.Wait()

	cbMu.Lock()
	defer cbMu.Unlock()
	if orderErr != "" {
		t.Fatalf("并发 Add 回调出现乱序旧快照：%s", orderErr)
	}
	final := store.Snapshot()
	if len(final) != total || len(lastSnap) != total {
		t.Fatalf("最终回调快照必须包含全部 %d 条忽略记录：store=%d callback=%d", total, len(final), len(lastSnap))
	}
	for i := range final {
		if lastSnap[i] != final[i] {
			t.Fatalf("最终回调快照与最新集合不一致：got=%v want=%v", lastSnap, final)
		}
	}
}

func initTempGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	run("init")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "README.md")
	run("commit", "-m", "init")
	return dir
}
