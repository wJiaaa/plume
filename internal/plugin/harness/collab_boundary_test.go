package harness

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/approval"
)

type scriptModel struct {
	mu       sync.Mutex
	calls    int
	seenHist [][]llm.Message
	fn       func(step int, history []llm.Message) llm.Message
}

func (m *scriptModel) Stream(_ context.Context, history []llm.Message, _ func(string)) (llm.Message, error) {
	m.mu.Lock()
	step := m.calls
	m.calls++
	cp := append([]llm.Message(nil), history...)
	m.seenHist = append(m.seenHist, cp)
	m.mu.Unlock()
	return m.fn(step, cp), nil
}

type noopTool struct{ name string }

func (t noopTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{Name: t.name, InputSchema: map[string]any{"type": "object"}}
}
func (t noopTool) ReadOnly() bool { return true }
func (t noopTool) Execute(_ context.Context, _ *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
	return agent.ToolOutput{Content: "ok"}
}

func TestSendTurn_HookSessionMaxStepsEnforcesBudget(t *testing.T) {
	store, err := session.Open(context.Background(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = store.Close() }()
	sum, err := store.Create(context.Background())
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	reg := agent.NewRegistry()
	reg.RegisterTool(noopTool{name: "echo"})
	reg.RegisterHook(agent.Hook{
		Name: "test-budget",
		SessionMaxSteps: func(sessionID string) int {
			if sessionID == sum.ID {
				return 2
			}
			return 0
		},
	})
	ag := agent.NewKernel(store, reg)
	mdl := &scriptModel{
		fn: func(step int, _ []llm.Message) llm.Message {
			return llm.Message{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopToolUse,
				Content: []llm.Content{{
					Type:  "tool_use",
					ID:    "call-" + string(rune('a'+step)),
					Name:  "echo",
					Input: json.RawMessage(`{}`),
				}},
			}
		},
	}

	res, err := NewDefaultHarness(ag).RunTurn(context.Background(), mdl, agent.TurnRequest{
		SessionID: sum.ID,
		Text:      "loop",
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatalf("SendTurn error: %v", err)
	}
	if res.Steps != 2 {
		t.Fatalf("expected 2 steps from agent.Hook.SessionMaxSteps, got %d", res.Steps)
	}
	if res.Stop.Reason != session.StopReasonMaxTurns {
		t.Fatalf("expected StopReasonMaxTurns, got %q", res.Stop.Reason)
	}
}

func TestSendTurn_CollabHubBoundaryAndDrainHeld(t *testing.T) {
	store, err := session.Open(context.Background(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = store.Close() }()
	sum, err := store.Create(context.Background())
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	ledger := delivery.NewLetterLedger()
	causes := delivery.NewCauseTracker()
	causes.Begin(sum.ID, "turn-human", delivery.TurnCause{By: delivery.CauseHuman})
	hub := delivery.NewCollabHub(delivery.CollabHubOptions{
		Window: 5 * time.Millisecond,
		Ledger: ledger,
		Causes: causes,
	})
	defer hub.Close()

	// 1) 停止态来信进入 held，人下次开口时应先于新消息落库、通过 OnDelivery 携带 Peer.Letters，
	// 并把信件状态置为 LetterRead 且登记到 CauseTracker.NoteRead。
	hub.SetStopped(sum.ID, true)
	heldLetter := delivery.PeerLetter{ID: "let-held", FromSessionID: "peer-1", FromLabel: "Peer One", FromMode: "auto", ToSessionID: sum.ID, Text: "held-msg"}
	_, _ = ledger.Record(heldLetter, delivery.LetterQueued, "")
	hub.EnqueueLetter(heldLetter)
	if rec, ok := ledger.Get("let-held"); !ok || rec.Fate != delivery.LetterHeld {
		t.Fatalf("expected held letter fate LetterHeld, got ok=%v fate=%q", ok, rec.Fate)
	}
	hub.SetStopped(sum.ID, false)

	ag := agent.NewKernel(store, agent.NewRegistry())
	ag.SetCollabHub(hub)

	// 2) 首步结束前恰好有就绪报告到达，ending=true 边界消费继续执行第二步。
	woke := make(chan struct{}, 1)
	hub.SetCallbacks(delivery.CollabHubCallbacks{
		OnWake: func(_ string, _ delivery.ReadyKind) {
			select {
			case woke <- struct{}{}:
			default:
			}
		},
	})

	mdl := &scriptModel{
		fn: func(step int, history []llm.Message) llm.Message {
			if step == 0 {
				hub.EnqueueReport(delivery.ReportItem{
					ID:        "rep-1",
					SessionID: sum.ID,
					ChildID:   "child-1",
					Kind:      "subagent_done",
					Status:    "done",
					Title:     "subagent done",
					Summary:   "boundary-report-body",
				})
				<-woke
				return llm.Message{
					Role:       llm.RoleAssistant,
					StopReason: llm.StopDone,
					Content:    []llm.Content{{Type: "text", Text: "first answer"}},
				}
			}
			return llm.Message{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopDone,
				Content:    []llm.Content{{Type: "text", Text: "acknowledged report"}},
			}
		},
	}

	var delivered []session.Record
	res, err := NewDefaultHarness(ag).RunTurn(context.Background(), mdl, agent.TurnRequest{
		SessionID: sum.ID,
		Text:      "human turn",
	}, agent.TurnCallbacks{
		OnDelivery: func(rec session.Record, _ int) {
			delivered = append(delivered, rec)
		},
	})
	if err != nil {
		t.Fatalf("SendTurn error: %v", err)
	}
	if res.Steps != 2 {
		t.Fatalf("expected 2 steps (boundary collab report consumed), got %d", res.Steps)
	}
	if hub.ReadyCount(sum.ID) != 0 {
		t.Fatalf("expected empty hub ready queue, got ready=%d", hub.ReadyCount(sum.ID))
	}
	if fate, ok := ledger.Get("let-held"); !ok || fate.Fate != delivery.LetterRead {
		t.Fatalf("expected held letter marked LetterRead, got ok=%v fate=%q", ok, fate.Fate)
	}
	if snap, ok := causes.CurrentSnapshot(sum.ID); !ok || !snap.HasReadFrom("peer-1") {
		t.Fatalf("expected CauseTracker.NoteRead to record peer-1, got ok=%v snap=%+v", ok, snap)
	}
	if len(delivered) != 2 || delivered[0].Peer == nil || len(delivered[0].Peer.Letters) != 1 || delivered[0].Peer.Letters[0].LetterID != "let-held" {
		t.Fatalf("expected OnDelivery for held peer letter and boundary report, got %+v", delivered)
	}
	if len(mdl.seenHist) != 2 {
		t.Fatalf("expected 2 model calls, got %d", len(mdl.seenHist))
	}
	var step0All, step1All strings.Builder
	for _, m := range mdl.seenHist[0] {
		step0All.WriteString(m.Text())
	}
	for _, m := range mdl.seenHist[1] {
		step1All.WriteString(m.Text())
	}
	if !strings.Contains(step0All.String(), "held-msg") {
		t.Fatalf("step 0 missing drained held letter: %s", step0All.String())
	}
	if !strings.Contains(step1All.String(), "boundary-report-body") {
		t.Fatalf("step 1 missing boundary report: %s", step1All.String())
	}
}

type bigSkillTool struct{ body string }

func (b bigSkillTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{Name: "skill", InputSchema: map[string]any{"type": "object"}}
}
func (b bigSkillTool) ReadOnly() bool { return true }
func (b bigSkillTool) Execute(_ context.Context, _ *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
	return agent.ToolOutput{
		Content: b.body,
		Details: json.RawMessage(`{"instructions":true}`),
	}
}

func TestToolBatch_ExemptsOver32KiBSkillInstructionsFromFreshView(t *testing.T) {
	store, err := session.Open(context.Background(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = store.Close() }()
	sum, err := store.Create(context.Background())
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	// 构造 > 40 KiB 的技能正文（超过 FreshView 32 KiB 阈值），验证工具返回当下不会被 FreshView 截成头尾。
	hugeBody := strings.Repeat("SKILL-RULE-LINE-0123456789\n", 1600)
	reg := agent.NewRegistry()
	reg.RegisterTool(bigSkillTool{body: hugeBody})
	ag := agent.NewKernel(store, reg)

	mdl := &scriptModel{
		fn: func(step int, _ []llm.Message) llm.Message {
			if step == 0 {
				return llm.Message{
					Role:       llm.RoleAssistant,
					StopReason: llm.StopToolUse,
					Content:    []llm.Content{{Type: "tool_use", ID: "sk-1", Name: "skill", Input: json.RawMessage(`{}`)}},
				}
			}
			return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopDone, Content: []llm.Content{{Type: "text", Text: "loaded"}}}
		},
	}

	if _, err := NewDefaultHarness(ag).RunTurn(context.Background(), mdl, agent.TurnRequest{
		SessionID: sum.ID,
		Text:      "load big skill",
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("SendTurn error: %v", err)
	}
	if len(mdl.seenHist) < 2 {
		t.Fatalf("expected 2 model steps, got %d", len(mdl.seenHist))
	}
	var gotSkillResult string
	for _, msg := range mdl.seenHist[1] {
		for _, c := range msg.Content {
			if c.Type == "tool_result" && c.ToolUseID == "sk-1" {
				gotSkillResult = c.Result
			}
		}
	}
	if gotSkillResult != hugeBody {
		t.Fatalf("over-32KiB skill instructions must NOT be truncated by FreshView: got len=%d want len=%d", len(gotSkillResult), len(hugeBody))
	}
}

func TestHarnessWakeCollabBatchPersistsAcksAndRestoresOnBlock(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = store.Close() }()
	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	ledger := delivery.NewLetterLedger()
	causes := delivery.NewCauseTracker()
	causes.Begin(sum.ID, "turn-wake-1", delivery.TurnCause{By: delivery.CausePeer, SourceID: "peer-a"})
	hub := delivery.NewCollabHub(delivery.CollabHubOptions{
		Window: 5 * time.Millisecond,
		Ledger: ledger,
		Causes: causes,
	})
	defer hub.Close()

	woke := make(chan struct{}, 2)
	hub.SetCallbacks(delivery.CollabHubCallbacks{
		OnWake: func(_ string, _ delivery.ReadyKind) {
			select {
			case woke <- struct{}{}:
			default:
			}
		},
	})
	letter := delivery.PeerLetter{
		ID:            "let-wake-1",
		FromSessionID: "peer-a",
		FromLabel:     "Peer A",
		FromMode:      "auto",
		ToSessionID:   sum.ID,
		Text:          "wake payload",
	}
	_, _ = ledger.Record(letter, delivery.LetterQueued, "")
	hub.EnqueueLetter(letter)
	<-woke

	batch, ok := hub.Claim(sum.ID, delivery.ClaimWake, delivery.InboundPolicyModeParity, "auto")
	if !ok || batch.Empty() {
		t.Fatalf("expected ClaimWake to return letter batch")
	}

	// 1. PromptSubmit 阻断时必须 Restore 回 held，不写库也不 Ack。
	regBlock := agent.NewRegistry()
	regBlock.RegisterHook(agent.Hook{
		Name: "block-submit",
		BeforePromptSubmit: func(context.Context, agent.PromptSubmitInput) (agent.PromptSubmitResult, error) {
			return agent.PromptSubmitResult{Block: true, Reason: "blocked by policy"}, nil
		},
	})
	agBlock := agent.NewKernel(store, regBlock)
	agBlock.SetCollabHub(hub)
	mdl := &scriptModel{
		fn: func(_ int, _ []llm.Message) llm.Message {
			return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopDone, Content: []llm.Content{{Type: "text", Text: "handled"}}}
		},
	}
	if _, err := NewDefaultHarness(agBlock).RunTurn(ctx, mdl, agent.TurnRequest{
		SessionID: sum.ID,
		Text:      batch.Text,
		Collab:    &batch,
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("blocked RunTurn unexpected err: %v", err)
	}
	if rec, ok := ledger.Get(letter.ID); !ok || rec.Fate != delivery.LetterHeld {
		t.Fatalf("blocked wake turn must restore letter to LetterHeld, got ok=%v rec=%+v", ok, rec)
	}
	if recs, _ := store.Records(ctx, sum.ID); len(recs) != 0 {
		t.Fatalf("blocked wake turn must not write dirty records, got %d", len(recs))
	}

	// 2. 正常执行 wake turn：写入带 Peer.Letters 的记录、Ack 为 LetterRead 并登记 NoteRead。
	claimedAgain, ok := hub.Claim(sum.ID, delivery.ClaimTurnStart, delivery.InboundPolicyModeParity, "auto")
	if !ok || claimedAgain.Empty() {
		t.Fatalf("expected restored letter claimable via ClaimTurnStart")
	}
	agOK := agent.NewKernel(store, agent.NewRegistry())
	agOK.SetCollabHub(hub)
	res, err := NewDefaultHarness(agOK).RunTurn(ctx, mdl, agent.TurnRequest{
		SessionID: sum.ID,
		Text:      claimedAgain.Text,
		Collab:    &claimedAgain,
	}, agent.TurnCallbacks{})
	if err != nil || res.UserSeq < 0 {
		t.Fatalf("wake RunTurn failed: res=%+v err=%v", res, err)
	}
	if rec, ok := ledger.Get(letter.ID); !ok || rec.Fate != delivery.LetterRead {
		t.Fatalf("accepted wake turn must Ack letter to LetterRead, got ok=%v rec=%+v", ok, rec)
	}
	if snap, ok := causes.CurrentSnapshot(sum.ID); !ok || !snap.HasReadFrom("peer-a") {
		t.Fatalf("accepted wake turn must register CauseTracker.NoteRead, got ok=%v snap=%+v", ok, snap)
	}
	recs, err := store.Records(ctx, sum.ID)
	if err != nil || len(recs) < 2 || recs[0].Peer == nil || len(recs[0].Peer.Letters) != 1 || recs[0].Peer.Letters[0].LetterID != letter.ID {
		t.Fatalf("expected persisted Peer.Letters on wake record, got recs=%+v err=%v", recs, err)
	}
}

func TestHarnessClaimParityRecheckBlocksFullUpgrade(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions-parity.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = store.Close() }()
	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	ledger := delivery.NewLetterLedger()
	hub := delivery.NewCollabHub(delivery.CollabHubOptions{
		Window: 5 * time.Millisecond,
		Ledger: ledger,
	})
	defer hub.Close()

	// 停止态中收到一封来自 ask 会话的未受信来信并进入 held；随后用户将本会话升档至 full 并发送新消息，
	// 轮首 ClaimTurnStart 必须当场剥离该信件迁至 awaiting(mode_upgraded)，严禁顺带注入 full 会话。
	hub.SetStopped(sum.ID, true)
	heldLetter := delivery.PeerLetter{
		ID:            "let-ask-to-upgraded-full",
		FromSessionID: "peer-ask",
		FromLabel:     "Peer Ask",
		FromMode:      "ask",
		ToSessionID:   sum.ID,
		Text:          "must not enter full session",
	}
	if _, err := ledger.Record(heldLetter, delivery.LetterQueued, ""); err != nil {
		t.Fatalf("record heldLetter: %v", err)
	}
	hub.EnqueueLetter(heldLetter)
	hub.SetStopped(sum.ID, false)

	ag := agent.NewKernel(store, agent.NewRegistry())
	ag.SetCollabHub(hub)
	var seenHistory []llm.Message
	mdl := &scriptModel{
		fn: func(_ int, history []llm.Message) llm.Message {
			seenHistory = append([]llm.Message(nil), history...)
			return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopDone, Content: []llm.Content{{Type: "text", Text: "ok"}}}
		},
	}
	if _, err := NewDefaultHarness(ag).RunTurn(ctx, mdl, agent.TurnRequest{
		SessionID:  sum.ID,
		Text:       "human prompt in full",
		Permission: agent.PermissionAuto,
		LivePermission: func(string) (approval.PermissionResolution, uint64) {
			return approval.PermissionResolution{Mode: agent.PermissionBypass, MaxGrant: approval.GrantAlways}, 1
		},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if rec, ok := ledger.Get(heldLetter.ID); !ok || rec.Fate != delivery.LetterAwaiting || rec.Reason != "mode_upgraded" {
		t.Fatalf("expected held ask letter stripped to awaiting(mode_upgraded), got ok=%v rec=%+v", ok, rec)
	}
	for _, m := range seenHistory {
		if strings.Contains(m.Text(), "must not enter full session") {
			t.Fatalf("untrusted ask letter bypassed parity recheck into full session history: %+v", seenHistory)
		}
	}
}

func TestHarnessClaimHonorsSessionHoldAndRefusePolicy(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions-inbound-policy.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = store.Close() }()
	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	ledger := delivery.NewLetterLedger()
	hub := delivery.NewCollabHub(delivery.CollabHubOptions{
		Window: 5 * time.Millisecond,
		Ledger: ledger,
	})
	defer hub.Close()

	// 即使来信来自 full 会话且收件方为 auto（在 mode_parity 下本会放行），
	// 当会话入站策略收紧为 hold / refuse 时，轮首 ClaimTurnStart 仍须严格扣留或拒收。
	if _, err := store.SetPeerInbound(ctx, sum.ID, string(delivery.InboundPolicyHold)); err != nil {
		t.Fatalf("set session peerInbound hold: %v", err)
	}
	hub.SetStopped(sum.ID, true)
	holdLetter := delivery.PeerLetter{
		ID:            "let-session-hold",
		FromSessionID: "peer-full",
		FromLabel:     "Peer Full",
		FromMode:      "full",
		ToSessionID:   sum.ID,
		Text:          "blocked-by-session-hold",
	}
	_, _ = ledger.Record(holdLetter, delivery.LetterQueued, "")
	hub.EnqueueLetter(holdLetter)
	hub.SetStopped(sum.ID, false)

	ag := agent.NewKernel(store, agent.NewRegistry())
	ag.SetCollabHub(hub)
	var seenHistory []llm.Message
	mdl := &scriptModel{
		fn: func(_ int, history []llm.Message) llm.Message {
			seenHistory = append([]llm.Message(nil), history...)
			return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopDone, Content: []llm.Content{{Type: "text", Text: "ok"}}}
		},
	}
	if _, err := NewDefaultHarness(ag).RunTurn(ctx, mdl, agent.TurnRequest{
		SessionID:  sum.ID,
		Text:       "human turn under session hold",
		Permission: agent.PermissionAuto,
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("RunTurn under session hold failed: %v", err)
	}
	if rec, ok := ledger.Get(holdLetter.ID); !ok || rec.Fate != delivery.LetterAwaiting {
		t.Fatalf("expected session hold policy to move held letter to awaiting, got ok=%v rec=%+v", ok, rec)
	}
	for _, m := range seenHistory {
		if strings.Contains(m.Text(), "blocked-by-session-hold") {
			t.Fatalf("letter bypassed session hold policy into model history: %+v", seenHistory)
		}
	}

	if _, err := store.SetPeerInbound(ctx, sum.ID, string(delivery.InboundPolicyRefuse)); err != nil {
		t.Fatalf("set session peerInbound refuse: %v", err)
	}
	hub.SetStopped(sum.ID, true)
	refuseLetter := delivery.PeerLetter{
		ID:            "let-session-refuse",
		FromSessionID: "peer-full",
		FromLabel:     "Peer Full",
		FromMode:      "full",
		ToSessionID:   sum.ID,
		Text:          "blocked-by-session-refuse",
	}
	_, _ = ledger.Record(refuseLetter, delivery.LetterQueued, "")
	hub.EnqueueLetter(refuseLetter)
	hub.SetStopped(sum.ID, false)

	if _, err := NewDefaultHarness(ag).RunTurn(ctx, mdl, agent.TurnRequest{
		SessionID:  sum.ID,
		Text:       "human turn under session refuse",
		Permission: agent.PermissionAuto,
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("RunTurn under session refuse failed: %v", err)
	}
	if rec, ok := ledger.Get(refuseLetter.ID); !ok || rec.Fate != delivery.LetterRefused {
		t.Fatalf("expected session refuse policy to mark held letter refused, got ok=%v rec=%+v", ok, rec)
	}
	for _, m := range seenHistory {
		if strings.Contains(m.Text(), "blocked-by-session-refuse") {
			t.Fatalf("letter bypassed session refuse policy into model history: %+v", seenHistory)
		}
	}
}
