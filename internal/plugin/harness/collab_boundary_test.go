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
	hub := delivery.NewCollabHub(delivery.CollabHubOptions{
		Window: 5 * time.Millisecond,
		Ledger: ledger,
	})
	defer hub.Close()

	// 1) 停止态来信进入 held，人下次开口时应先于新消息落库并把信件状态置为 LetterRead。
	hub.SetStopped(sum.ID, true)
	heldLetter := delivery.PeerLetter{ID: "let-held", FromSessionID: "peer-1", ToSessionID: sum.ID, Text: "held-msg"}
	ledger.Record(heldLetter, delivery.LetterQueued)
	hub.EnqueueLetter(heldLetter)
	if hub.HeldCount(sum.ID) != 1 {
		t.Fatalf("expected 1 held letter, got %d", hub.HeldCount(sum.ID))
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

	res, err := NewDefaultHarness(ag).RunTurn(context.Background(), mdl, agent.TurnRequest{
		SessionID: sum.ID,
		Text:      "human turn",
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatalf("SendTurn error: %v", err)
	}
	if res.Steps != 2 {
		t.Fatalf("expected 2 steps (boundary collab report consumed), got %d", res.Steps)
	}
	if hub.HeldCount(sum.ID) != 0 || hub.ReadyCount(sum.ID) != 0 {
		t.Fatalf("expected empty hub queues, got held=%d ready=%d", hub.HeldCount(sum.ID), hub.ReadyCount(sum.ID))
	}
	if fate, ok := ledger.Get("let-held"); !ok || fate.Fate != delivery.LetterRead {
		t.Fatalf("expected held letter marked LetterRead, got ok=%v fate=%q", ok, fate.Fate)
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
