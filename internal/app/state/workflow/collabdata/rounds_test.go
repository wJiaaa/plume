// rounds_test.go 验证任务子集过滤、紧凑耗时格式化与工具/引擎名称规范化辅助。
package collabdata

import (
	"testing"
	"time"

	"plume/internal/core/agent/delivery"
)

func TestFilterTasksByIDsRespectsRoundScopedEmptySubset(t *testing.T) {
	tasks := []TaskSnapshot{
		{TaskRecord: delivery.TaskRecord{ID: "a"}},
		{TaskRecord: delivery.TaskRecord{ID: "b"}},
		{TaskRecord: delivery.TaskRecord{ID: "c"}},
	}

	if got := FilterTasksByIDs(tasks, nil, true); got != nil {
		t.Fatalf("roundScoped=true 且 allowed 为空时必须返回 nil，got=%+v", got)
	}
	if got := FilterTasksByIDs(tasks, nil, false); len(got) != 3 {
		t.Fatalf("roundScoped=false 且 allowed 为空时应返回全量任务，got=%d", len(got))
	}
	filtered := FilterTasksByIDs(tasks, []string{"c", "a"}, true)
	if len(filtered) != 2 || filtered[0].ID != "a" || filtered[1].ID != "c" {
		t.Fatalf("过滤应保持原任务顺序 [a c]，got=%+v", filtered)
	}
}

func TestFormatElapsed(t *testing.T) {
	if FormatElapsed(-5*time.Second) != "0s" ||
		FormatElapsed(15*time.Second) != "15s" ||
		FormatElapsed(4*time.Minute) != "4m" ||
		FormatElapsed(4*time.Minute+31*time.Second) != "4m 31s" ||
		FormatElapsed(time.Hour+5*time.Minute) != "1h 05m" {
		t.Fatal("FormatElapsed 格式化结果不符预期")
	}
}

func TestTaskToolMatchingAndProviderHumanization(t *testing.T) {
	for _, name := range []string{"task", "plume.subagents/task", "subagent", "Agent"} {
		if !MatchesTaskCardTool(name) {
			t.Fatalf("MatchesTaskCardTool(%q) 应返回 true", name)
		}
	}
	if MatchesTaskCardTool("bash") || !IsNativeSubagentTool("Agent") || IsNativeSubagentTool("task") {
		t.Fatal("工具名识别不符预期")
	}
	if got := ExtractTaskIDFromResult("Started sa-abc_123 in background"); got != "sa-abc_123" {
		t.Fatalf("ExtractTaskIDFromResult 失败：%q", got)
	}
	if NormalizeAgentName(" @Reviewer ") != "reviewer" || NormalizeAgentName("") != "general" {
		t.Fatal("NormalizeAgentName 结果不符预期")
	}
	if got := HumanizeProviderSlug("claude-code_cli"); got != "Claude Code Cli" {
		t.Fatalf("HumanizeProviderSlug 失败：%q", got)
	}
	if got := HumanizeProviderSlug("Claude Code"); got != "Claude Code" {
		t.Fatalf("已可读化的名称应原样保留：%q", got)
	}
}
