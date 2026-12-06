package compaction

import (
	"encoding/json"
	"strings"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/core/workspace/scratch"
)

func TestPruneTailToolResults_ExemptsSkillInstructions(t *testing.T) {
	store := scratch.NewManager(t.TempDir()).Artifacts()
	bigSkill := strings.Repeat("skill-rule-line\n", 800)  // > 8 KiB
	bigNormal := strings.Repeat("normal-log-line\n", 800) // > 8 KiB
	skillDetails, _ := json.Marshal(map[string]any{"instructions": true})

	tail := []llm.Message{
		{
			Role: llm.RoleAssistant,
			Content: []llm.Content{
				{Type: "tool_use", ID: "call-skill", Name: "skill", Input: json.RawMessage(`{"name":"demo"}`)},
				{Type: "tool_use", ID: "call-bash", Name: "bash", Input: json.RawMessage(`{"command":"cat log"}`)},
			},
		},
		{
			Role: llm.RoleUser,
			Content: []llm.Content{
				{Type: "tool_result", ToolUseID: "call-skill", Name: "skill", Result: bigSkill, Details: skillDetails},
				{Type: "tool_result", ToolUseID: "call-bash", Name: "bash", Result: bigNormal},
			},
		},
		{
			Role:    llm.RoleAssistant,
			Content: []llm.Content{{Type: "text", Text: "acknowledged"}},
		},
	}

	// 即使历史持久化里曾残留截断视图，instructions=true 也不得沿用旧视图。
	staleViews := map[string][]string{
		"call-skill": {"[stale truncated view]"},
	}
	views, changed := PruneForCompaction(tail, store, "sess-1", staleViews)
	if !changed {
		t.Fatalf("expected normal >8KiB tool result to be pruned and stale skill view dropped")
	}
	if _, prunedSkill := views["call-skill"]; prunedSkill {
		t.Fatalf("skill result with instructions=true must NOT be pruned or inherit stale view")
	}
	if len(views["call-bash"]) == 0 {
		t.Fatalf("expected non-instruction >8KiB bash result to be pruned")
	}
	if !IsInstructionDetails(skillDetails) || IsInstructionDetails(nil) {
		t.Fatalf("IsInstructionDetails returned unexpected result")
	}
}
