// prompt_context_test.go 验证上下文估算工具分类口径，确保官方外部插件（如 plume.image）正确归入 PluginTools。
package harness

import (
	"testing"
	"time"

	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
)

func TestBuildContextBreakdownInputClassifiesOfficialExternalPluginTools(t *testing.T) {
	prepared := preparedStepContext{
		ToolMetas: []prompt.ToolMeta{
			{Name: "read", Builtin: true, Plugin: "plume.tools"},
			{Name: "mcp__docs__search", Category: "mcp", Plugin: "plume.mcp"},
			{Name: "subagent_spawn", Builtin: true, Plugin: "plume.subagents"},
			{Name: "plume.image/generate_image", Builtin: false, Plugin: "plume.image"},
			{Name: "com.acme.notes/search", Builtin: false, Plugin: "com.acme.notes"},
		},
	}
	toolDefs := []llm.ToolDefinition{
		{Name: "read"},
		{Name: "mcp__docs__search"},
		{Name: "subagent_spawn"},
		{Name: "plume.image/generate_image"},
		{Name: "com.acme.notes/search"},
	}

	got := buildContextBreakdownInput(prepared, toolDefs, 0, time.Unix(1_700_000_000, 0))

	if len(got.BuiltinTools) != 1 || got.BuiltinTools[0].Name != "read" {
		t.Fatalf("BuiltinTools = %+v, want [read]", got.BuiltinTools)
	}
	if len(got.MCPTools) != 1 || got.MCPTools[0].Name != "mcp__docs__search" {
		t.Fatalf("MCPTools = %+v, want [mcp__docs__search]", got.MCPTools)
	}
	if len(got.SubagentTools) != 1 || got.SubagentTools[0].Name != "subagent_spawn" {
		t.Fatalf("SubagentTools = %+v, want [subagent_spawn]", got.SubagentTools)
	}
	if len(got.PluginTools) != 2 ||
		got.PluginTools[0].Name != "plume.image/generate_image" ||
		got.PluginTools[1].Name != "com.acme.notes/search" {
		t.Fatalf("PluginTools = %+v, want [plume.image/generate_image com.acme.notes/search]", got.PluginTools)
	}
}
