package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

type hookTool struct {
	name string
	run  func(ctx context.Context, tc *agent.ToolContext, raw json.RawMessage) agent.ToolOutput
}

func (t hookTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{Name: t.name, InputSchema: map[string]any{"type": "object"}}
}
func (t hookTool) ReadOnly() bool { return true }
func (t hookTool) Execute(ctx context.Context, tc *agent.ToolContext, raw json.RawMessage) agent.ToolOutput {
	return t.run(ctx, tc, raw)
}

func TestHarnessConsumesFourBackgroundJobsAtStepBoundaryWithoutQueuePollution(t *testing.T) {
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
	var ag *agent.Kernel
	reg.RegisterTool(hookTool{
		name: "long_step",
		run: func(context.Context, *agent.ToolContext, json.RawMessage) agent.ToolOutput {
			// 模拟长工具步期间 4 个后台 job 陆续退出并推送系统通知。
			for i := 1; i <= 4; i++ {
				ag.DeliveryBus().PushBackgroundNotice(delivery.SystemNotice{
					SessionID: sum.ID,
					SourceID:  fmt.Sprintf("job-%d", i),
					Kind:      "bg_job",
					Payload:   fmt.Sprintf(`<background_job id="job-%d" command="cmd-%d" status="exited">out-%d</background_job>`, i, i, i),
				})
			}
			return agent.ToolOutput{Content: "tool done"}
		},
	})
	ag = agent.NewKernel(store, reg)

	mdl := &scriptModel{
		fn: func(step int, _ []llm.Message) llm.Message {
			if step == 0 {
				return llm.Message{
					Role:       llm.RoleAssistant,
					StopReason: llm.StopToolUse,
					Content: []llm.Content{{
						Type:  "tool_use",
						ID:    "call-1",
						Name:  "long_step",
						Input: json.RawMessage(`{}`),
					}},
				}
			}
			return llm.Message{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopDone,
				Content:    []llm.Content{{Type: "text", Text: "all 4 jobs absorbed in same turn"}},
			}
		},
	}

	var mu sync.Mutex
	var delivered []string
	res, err := NewDefaultHarness(ag).RunTurn(context.Background(), mdl, agent.TurnRequest{
		SessionID: sum.ID,
		Text:      "run checks",
	}, agent.TurnCallbacks{
		OnDelivery: func(rec session.Record, _ int) {
			mu.Lock()
			if rec.Delivery != nil {
				delivered = append(delivered, rec.Delivery.Kind+":"+rec.Message.Text())
			}
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if res.Steps != 2 {
		t.Fatalf("expected 2 steps in single turn, got %d", res.Steps)
	}
	if ag.DeliveryBus().PendingBackgroundNoticeCount(sum.ID) != 0 {
		t.Fatalf("step boundary should drain all 4 notices, remaining=%d", ag.DeliveryBus().PendingBackgroundNoticeCount(sum.ID))
	}

	// 验证模型第 1 步同轮直接看到了全部 4 个后台 job，且 SQLite 中标记为 Synthetic:true, MidTurn:true。
	if len(mdl.seenHist) != 2 {
		t.Fatalf("expected 2 model calls, got %d", len(mdl.seenHist))
	}
	var step1Buf strings.Builder
	for _, m := range mdl.seenHist[1] {
		step1Buf.WriteString(m.Text())
	}
	for i := 1; i <= 4; i++ {
		want := fmt.Sprintf(`id="job-%d"`, i)
		if !strings.Contains(step1Buf.String(), want) {
			t.Fatalf("step 1 context missing %s: %s", want, step1Buf.String())
		}
	}

	recs, err := store.Records(context.Background(), sum.ID)
	if err != nil {
		t.Fatalf("Records failed: %v", err)
	}
	foundMidTurn := false
	for _, r := range recs {
		if r.Message.Synthetic && r.Message.MidTurn && r.Delivery != nil && r.Delivery.Kind == "bg_job" {
			foundMidTurn = true
		}
	}
	if !foundMidTurn {
		t.Fatalf("expected persisted Synthetic+MidTurn bg_job record, got %d records", len(recs))
	}
	mu.Lock()
	if len(delivered) != 1 || !strings.HasPrefix(delivered[0], "bg_job:") {
		t.Fatalf("expected single coalesced OnDelivery callback with bg_job meta, got %v", delivered)
	}
	mu.Unlock()
}

func TestHarnessRetractBeforeStepBoundaryProducesZeroDuplicateDelivery(t *testing.T) {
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
	var ag *agent.Kernel
	reg.RegisterTool(hookTool{
		name: "bash_output",
		run: func(context.Context, *agent.ToolContext, json.RawMessage) agent.ToolOutput {
			// 先有 job-7 退出推入通知槽，随后本步内 bash_output 读走终态并触发 Retract。
			ag.DeliveryBus().PushBackgroundNotice(delivery.SystemNotice{
				SessionID: sum.ID,
				SourceID:  "job-7",
				Kind:      "bg_job",
				Payload:   `<background_job id="job-7" command="go test" status="exited">PASS</background_job>`,
			})
			ag.DeliveryBus().RetractBackgroundNotice(sum.ID, "job-7")
			return agent.ToolOutput{Content: "PASS (read directly by bash_output)"}
		},
	})
	ag = agent.NewKernel(store, reg)

	mdl := &scriptModel{
		fn: func(step int, _ []llm.Message) llm.Message {
			if step == 0 {
				return llm.Message{
					Role:       llm.RoleAssistant,
					StopReason: llm.StopToolUse,
					Content: []llm.Content{{
						Type:  "tool_use",
						ID:    "call-read",
						Name:  "bash_output",
						Input: json.RawMessage(`{"job_id":"job-7"}`),
					}},
				}
			}
			return llm.Message{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopDone,
				Content:    []llm.Content{{Type: "text", Text: "already read job-7"}},
			}
		},
	}

	onDeliveryHits := 0
	res, err := NewDefaultHarness(ag).RunTurn(context.Background(), mdl, agent.TurnRequest{
		SessionID: sum.ID,
		Text:      "check job-7",
	}, agent.TurnCallbacks{
		OnDelivery: func(session.Record, int) { onDeliveryHits++ },
	})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if res.Steps != 2 || onDeliveryHits != 0 {
		t.Fatalf("已撤回通知不应产生重复投递：steps=%d onDeliveryHits=%d", res.Steps, onDeliveryHits)
	}
	if ag.DeliveryBus().PendingBackgroundNoticeCount(sum.ID) != 0 {
		t.Fatalf("轮末待消费通知必须为 0，got=%d", ag.DeliveryBus().PendingBackgroundNoticeCount(sum.ID))
	}
	for _, m := range mdl.seenHist[1] {
		if strings.Contains(m.Text(), "<background_job ") {
			t.Fatalf("已被 bash_output 撤回的通知不得再注入模型上下文：%q", m.Text())
		}
	}
}

func TestHarnessEndingCheckpointConsumesLateBackgroundNoticeInSameTurn(t *testing.T) {
	store, err := session.Open(context.Background(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = store.Close() }()
	sum, err := store.Create(context.Background())
	if err != nil {
		t.Fatalf("create session: %v", err)
	}

	ag := agent.NewKernel(store, agent.NewRegistry())
	mdl := &scriptModel{
		fn: func(step int, _ []llm.Message) llm.Message {
			if step == 0 {
				ag.DeliveryBus().PushBackgroundNotice(delivery.SystemNotice{
					SessionID: sum.ID,
					SourceID:  "job-late",
					Kind:      "bg_job",
					Payload:   `<background_job id="job-late" command="make build" status="exited">built ok</background_job>`,
				})
				return llm.Message{
					Role:       llm.RoleAssistant,
					StopReason: llm.StopDone,
					Content:    []llm.Content{{Type: "text", Text: "draft answer"}},
				}
			}
			return llm.Message{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopDone,
				Content:    []llm.Content{{Type: "text", Text: "final answer with late job"}},
			}
		},
	}

	res, err := NewDefaultHarness(ag).RunTurn(context.Background(), mdl, agent.TurnRequest{
		SessionID: sum.ID,
		Text:      "wait for build",
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}
	if res.Steps != 2 {
		t.Fatalf("ending 检查点应同轮消费晚到后台通知并推进第 2 步，got steps=%d", res.Steps)
	}
	if ag.DeliveryBus().PendingBackgroundNoticeCount(sum.ID) != 0 {
		t.Fatalf("消费后通知槽应为空")
	}
}

func TestHarnessPreservesStepNoteWhenStepBoundaryConsumesReminder(t *testing.T) {
	runScenario := func(
		t *testing.T,
		guidance string,
		toolRun func(ag *agent.Kernel, sessionID string),
		reqMut func(*agent.TurnRequest),
	) string {
		t.Helper()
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
		var ag *agent.Kernel
		reg.RegisterTool(hookTool{
			name: "step_probe",
			run: func(context.Context, *agent.ToolContext, json.RawMessage) agent.ToolOutput {
				if toolRun != nil {
					toolRun(ag, sum.ID)
				}
				return agent.ToolOutput{Content: "probe done"}
			},
		})
		reg.RegisterHook(agent.Hook{
			Name: "step-note-injector",
			AfterStepEnd: func(_ context.Context, in agent.StepEndInput) (agent.StepEndResult, error) {
				if in.HadToolCalls && in.Step == 0 {
					return agent.StepEndResult{
						Action:   agent.StepEndContinue,
						Guidance: guidance,
					}, nil
				}
				return agent.StepEndResult{}, nil
			},
		})
		ag = agent.NewKernel(store, reg)

		mdl := &scriptModel{
			fn: func(step int, _ []llm.Message) llm.Message {
				if step == 0 {
					return llm.Message{
						Role:       llm.RoleAssistant,
						StopReason: llm.StopToolUse,
						Content: []llm.Content{{
							Type:  "tool_use",
							ID:    "call-probe",
							Name:  "step_probe",
							Input: json.RawMessage(`{}`),
						}},
					}
				}
				return llm.Message{
					Role:       llm.RoleAssistant,
					StopReason: llm.StopDone,
					Content:    []llm.Content{{Type: "text", Text: "final"}},
				}
			},
		}

		req := agent.TurnRequest{
			SessionID: sum.ID,
			Text:      "trigger tool step",
			MaxSteps:  4,
		}
		if reqMut != nil {
			reqMut(&req)
		}
		res, err := NewDefaultHarness(ag).RunTurn(context.Background(), mdl, req, agent.TurnCallbacks{})
		if err != nil {
			t.Fatalf("RunTurn failed: %v", err)
		}
		if res.Steps != 2 || len(mdl.seenHist) != 2 {
			t.Fatalf("expected 2 steps and 2 model calls, got steps=%d calls=%d", res.Steps, len(mdl.seenHist))
		}
		var step1Buf strings.Builder
		for _, m := range mdl.seenHist[1] {
			step1Buf.WriteString(m.Text())
			step1Buf.WriteByte('\n')
		}
		return step1Buf.String()
	}

	t.Run("background_notice_and_after_step_end", func(t *testing.T) {
		got := runScenario(
			t,
			"AFTER_STEP_END_REMINDER_BG",
			func(ag *agent.Kernel, sessionID string) {
				ag.DeliveryBus().PushBackgroundNotice(delivery.SystemNotice{
					SessionID: sessionID,
					SourceID:  "job-boundary",
					Kind:      "bg_job",
					Payload:   `<background_job id="job-boundary" command="go test" status="exited">PASS</background_job>`,
				})
			},
			nil,
		)
		if !strings.Contains(got, `id="job-boundary"`) {
			t.Fatalf("step 1 messages missing consumed background notice: %s", got)
		}
		if !strings.Contains(got, "AFTER_STEP_END_REMINDER_BG") {
			t.Fatalf("step 1 messages dropped stepNote after consuming background notice: %s", got)
		}
	})

	t.Run("steered_input_and_after_step_end", func(t *testing.T) {
		consumed := false
		got := runScenario(
			t,
			"AFTER_STEP_END_REMINDER_STEER",
			nil,
			func(req *agent.TurnRequest) {
				req.ConsumeSteered = func() (session.QueueItem, func(), bool) {
					if consumed {
						return session.QueueItem{}, nil, false
					}
					consumed = true
					return session.QueueItem{
						ID:   "steer-boundary",
						Text: "USER_STEERED_BOUNDARY_NOTE",
					}, nil, true
				}
			},
		)
		if !strings.Contains(got, "USER_STEERED_BOUNDARY_NOTE") {
			t.Fatalf("step 1 messages missing steered user message: %s", got)
		}
		if !strings.Contains(got, delivery.SteerNoteText) {
			t.Fatalf("step 1 messages missing steering wrapper note: %s", got)
		}
		if !strings.Contains(got, "AFTER_STEP_END_REMINDER_STEER") {
			t.Fatalf("step 1 messages dropped stepNote after consuming steered message: %s", got)
		}
	})

	t.Run("no_boundary_still_delivers_step_note", func(t *testing.T) {
		got := runScenario(t, "STANDALONE_STEP_NOTE", nil, nil)
		if !strings.Contains(got, "STANDALONE_STEP_NOTE") {
			t.Fatalf("step 1 messages missing standalone stepNote when no boundary consumed: %s", got)
		}
	})
}
