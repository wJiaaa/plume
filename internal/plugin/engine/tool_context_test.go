// 验证默认内核与外部引擎对工具上下文的子代理判定一致。
package engine

import (
	"testing"

	"plume/internal/core/agent"
)

func TestToolContextIdentifiesSubagents(t *testing.T) {
	k := agent.NewKernel(nil, agent.NewRegistry())
	for _, c := range []struct {
		prompt agent.PromptConfig
		want   bool
	}{
		{agent.PromptConfig{}, false},
		{agent.PromptConfig{Control: agent.ControlChild}, true},
		{agent.PromptConfig{ParentID: "parent"}, true},
		{agent.PromptConfig{Control: agent.ControlSidechat, ParentID: "parent"}, false},
	} {
		req := agent.TurnRequest{Prompt: c.prompt}
		perm := agent.PermissionAuto
		for _, tc := range []*agent.ToolContext{
			k.NewTurnToolContext(t.Context(), &req, &perm, false, false),
			BuildToolContext(t.Context(), "turn", nil, k, nil, req, false),
			BuildToolContext(t.Context(), "turn", nil, nil, nil, req, false),
		} {
			if tc.IsSubagent != c.want {
				t.Fatalf("control=%v parent=%q IsSubagent=%v", c.prompt.Control, c.prompt.ParentID, tc.IsSubagent)
			}
		}
	}
}
