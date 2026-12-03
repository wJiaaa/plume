// stop_tool_regression_test.go 覆盖工具执行期间取消返回 StopAborted 与自动标题定价透传回归。
package agent

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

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
func (c *cancelDuringTool) Execute(_ context.Context, _ *ToolContext, _ json.RawMessage) ToolOutput {
	c.cancel()
	return ToolOutput{Content: "interrupted"}
}

func TestSendTurnCancelDuringToolSetsStopAborted(t *testing.T) {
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

	reg := NewRegistry()
	reg.RegisterTool(&cancelDuringTool{name: "slow_probe", cancel: turnCancel})
	a := NewWithRegistry(store, reg)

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

	res, err := a.SendTurn(turnCtx, model, TurnRequest{
		SessionID:  sum.ID,
		Text:       "run tool",
		Permission: PermissionFull,
	}, TurnCallbacks{})
	if err != nil {
		t.Fatalf("工具期间取消应优雅结束而非报错: %v", err)
	}
	if res.Reply.StopReason != llm.StopAborted {
		t.Fatalf("工具期间取消必须返回 StopAborted 以防 finishReply 误续发队列，实际: %q", res.Reply.StopReason)
	}
}

func TestGenerateTitleWithMetaRecordsPricingAndProvider(t *testing.T) {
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
	a := New(store)
	model := &richFakeModel{
		fn: func(_ context.Context, _ []llm.Message, _ llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
			return llm.Message{
				Role:       llm.RoleAssistant,
				Content:    []llm.Content{{Type: "text", Text: "排查渲染缓存失效"}},
				StopReason: llm.StopDone,
				Usage:      &llm.Usage{Input: 1000, Output: 500, Total: 1500},
			}, nil
		},
	}
	pricing := &llm.ModelPricing{Input: 3.0, Output: 15.0}
	updated, ok, err := a.GenerateTitleWithMeta(ctx, model, sum.ID, "请帮我详细排查一下当前渲染缓存为何在切换字体后没有失效的问题", "custom-prov", "custom-model", pricing)
	if err != nil || !ok || updated.Title != "排查渲染缓存失效" {
		t.Fatalf("自动标题生成失败: ok=%v title=%q err=%v", ok, updated.Title, err)
	}

	recs, err := store.ListSpend(ctx, sum.ID)
	if err != nil || len(recs) != 1 {
		t.Fatalf("应记录 1 条标题 spend 账本，实际 len=%d err=%v", len(recs), err)
	}
	if recs[0].Provider != "custom-prov" || recs[0].Model != "custom-model" || !recs[0].Priced || recs[0].Cost <= 0 {
		t.Fatalf("标题 spend 应透传供应商/模型与定价：%+v", recs[0])
	}
}
