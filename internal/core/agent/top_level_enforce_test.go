// top_level_enforce_test.go 回归验证内核层在 BeforeTool 与 Execute 之前强制拒绝子会话调用 TopLevelOnlyTool。
package agent

import (
	"context"
	"encoding/json"
	"testing"

	"plume/internal/core/llm"
)

type topOnlyStubTool struct {
	executed bool
}

func (t *topOnlyStubTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{Name: "top_only_stub", Description: "stub", InputSchema: map[string]any{"type": "object"}}
}
func (t *topOnlyStubTool) ReadOnly() bool     { return false }
func (t *topOnlyStubTool) TopLevelOnly() bool { return true }
func (t *topOnlyStubTool) Execute(_ context.Context, _ *ToolContext, _ json.RawMessage) ToolOutput {
	t.executed = true
	return ToolOutput{Content: "ran"}
}

func TestKernelBlocksTopLevelOnlyToolBeforeHooksForChildSession(t *testing.T) {
	reg := NewRegistry()
	stub := &topOnlyStubTool{}
	reg.RegisterPluginTool("", stub)
	ag := &Agent{registry: reg}

	beforeRan := false
	hooks := []Hook{{
		Name: "probe",
		BeforeTool: func(_ context.Context, _ *ToolContext, _ llm.Content) *ToolOutput {
			beforeRan = true
			return nil
		},
	}}

	call := llm.Content{Type: "tool_use", ID: "c1", Name: "top_only_stub", Input: json.RawMessage(`{}`)}
	out := ag.runSingleTool(context.Background(), &ToolContext{SessionID: "child-1", IsTopLevel: false}, call, hooks)
	if !out.IsError || out.Status != "denied" {
		t.Fatalf("expected denied error for child session, got %+v", out)
	}
	if beforeRan || stub.executed {
		t.Fatalf("BeforeTool (%v) and Execute (%v) must not run for blocked TopLevelOnlyTool", beforeRan, stub.executed)
	}

	// 顶层会话正常放行。
	topOut := ag.runSingleTool(context.Background(), &ToolContext{SessionID: "top-1", IsTopLevel: true}, call, hooks)
	if topOut.IsError || !beforeRan || !stub.executed {
		t.Fatalf("expected top-level session to execute tool, got %+v before=%v exec=%v", topOut, beforeRan, stub.executed)
	}
}
