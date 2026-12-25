// stop_failure_test.go 通过真实 SQLite 与对话循环验证异常停轮规范原因、工具取消与硬中断草稿恢复只读查询/精准清理。
package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
)

type auditStopModel struct {
	kind   string
	cancel context.CancelFunc
	calls  int
}

func (m *auditStopModel) Stream(ctx context.Context, history []llm.Message, emit func(string)) (llm.Message, error) {
	m.calls++
	switch m.kind {
	case "error":
		return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopError}, errors.New("audit upstream failure")
	case "aborted-empty", "interrupted":
		m.cancel()
		return llm.Message{}, nil
	case "aborted-content":
		m.cancel()
		return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "partial"}}}, nil
	case "max_turns", "stalled":
		return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopToolUse, Content: []llm.Content{{Type: "tool_use", ID: fmt.Sprintf("call-%d", m.calls), Name: "echo", Input: json.RawMessage(`{}`)}}}, nil
	default:
		return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopDone, Content: []llm.Content{{Type: "text", Text: "done"}}}, nil
	}
}

func TestStopFailureCanonicalReasons(t *testing.T) {
	for _, kind := range []string{"error", "aborted-empty", "aborted-content", "max_turns", "stalled", "interrupted", "done"} {
		t.Run(kind, func(t *testing.T) {
			store, sum := openStore(t)
			reg := agent.NewRegistry()
			reg.RegisterTool(noopTool{name: "echo"})
			k := agent.NewKernel(store, reg)
			ctx, cancelCause := context.WithCancelCause(context.Background())
			cancel := func() {
				if kind == "interrupted" {
					cancelCause(agent.ErrTurnInterrupted)
				} else {
					cancelCause(context.Canceled)
				}
			}
			defer cancel()
			m := &auditStopModel{kind: kind, cancel: cancel}
			steps := 20
			if kind == "max_turns" {
				steps = 1
			}
			res, _ := NewDefaultHarness(k).RunTurn(ctx, m, agent.TurnRequest{
				SessionID:  sum.ID,
				Text:       "audit",
				MaxSteps:   steps,
				Scope:      workspace.Scope{CWD: t.TempDir()},
				Permission: agent.PermissionAuto,
			}, agent.TurnCallbacks{})
			expected := kind
			if kind == "aborted-empty" || kind == "aborted-content" {
				expected = "aborted"
			}
			if res.Stop.Reason != session.TurnStopReason(expected) {
				t.Errorf("fixture ended %s, expected %s", res.Stop.Reason, expected)
			}
			rec, err := store.Context(context.Background(), sum.ID)
			if err != nil {
				t.Fatalf("store.Context: %v", err)
			}
			if rec.Stop == nil || rec.Stop.Reason != session.TurnStopReason(expected) {
				t.Errorf("persisted Stop=%+v, expected %s", rec.Stop, expected)
			}
		})
	}
}

type cancelDuringTool struct {
	name   string
	cancel context.CancelFunc
}

func (c *cancelDuringTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{Name: c.name, Description: "cancel mid-tool"}
}
func (c *cancelDuringTool) ReadOnly() bool { return true }
func (c *cancelDuringTool) Execute(_ context.Context, _ *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
	c.cancel()
	return agent.ToolOutput{Content: "interrupted"}
}

func TestRunTurnCancelDuringToolSetsStopAborted(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	turnCtx, turnCancel := context.WithCancel(ctx)
	defer turnCancel()

	reg := agent.NewRegistry()
	reg.RegisterTool(&cancelDuringTool{name: "slow_probe", cancel: turnCancel})
	h := NewDefaultHarness(agent.NewKernel(store, reg))

	model := &richFakeModel{
		fn: func(_ context.Context, _ []llm.Message, _ llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
			return llm.Message{
				Role: llm.RoleAssistant,
				Content: []llm.Content{{
					Type:  "tool_use",
					ID:    "call-1",
					Name:  "slow_probe",
					Input: json.RawMessage(`{}`),
				}},
				StopReason: llm.StopToolUse,
			}, nil
		},
	}

	res, err := h.RunTurn(turnCtx, model, agent.TurnRequest{
		SessionID:  sum.ID,
		Text:       "run tool",
		Permission: agent.PermissionBypass,
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatalf("工具期间取消应优雅结束而非报错: %v", err)
	}
	if res.Reply.StopReason != llm.StopAborted {
		t.Fatalf("工具期间取消必须返回 StopAborted 以防 finishReply 误续发队列，实际: %q", res.Reply.StopReason)
	}
}

func TestRecoveredDraftPeekAndClearStopFailureOnce(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sessions.db")
	store, err := session.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	if err := store.UpdateDraft(ctx, sum.ID, session.DraftHead{
		TurnID:     "hard-interrupted-turn",
		CWD:        cwd,
		Permission: "plan",
	}, []llm.Content{{Type: "text", Text: "partial"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	store, err = session.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	// 只读 PeekRecoveredStopFailures 重复读取不会清除记录（等待外部插件确认接收后再清库）。
	peek1, err := store.PeekRecoveredStopFailures(ctx)
	if err != nil || len(peek1) != 1 {
		t.Fatalf("PeekRecoveredStopFailures #1 = %+v (err=%v), want 1", peek1, err)
	}
	got := peek1[0]
	if got.SessionID != sum.ID || got.TurnID != "hard-interrupted-turn" || got.CWD != cwd || got.Permission != "plan" {
		t.Fatalf("恢复通知元数据错误：%+v", got)
	}
	if err := store.ClearRecoveredStopFailure(ctx, sum.ID, "hard-interrupted-turn"); err != nil {
		t.Fatalf("ClearRecoveredStopFailure: %v", err)
	}
	peek2, err := store.PeekRecoveredStopFailures(ctx)
	if err != nil || len(peek2) != 0 {
		t.Fatalf("清理后不应残留待恢复记录：%+v (err=%v)", peek2, err)
	}
	rec, err := store.Context(ctx, sum.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.PendingStopFailure != nil || rec.Stop == nil || rec.Stop.Reason != session.StopReasonInterrupted {
		t.Fatalf("清理后的持久化状态错误：%+v", rec)
	}
}
