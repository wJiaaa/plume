// stop_tool_regression_test.go 覆盖工具执行期间取消返回 StopAborted 回归测试。
package harness

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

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
		Permission: agent.PermissionFull,
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatalf("工具期间取消应优雅结束而非报错: %v", err)
	}
	if res.Reply.StopReason != llm.StopAborted {
		t.Fatalf("工具期间取消必须返回 StopAborted 以防 finishReply 误续发队列，实际: %q", res.Reply.StopReason)
	}
}
