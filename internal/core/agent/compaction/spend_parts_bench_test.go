package compaction

import (
	"fmt"
	"strings"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/core/session"
)

// BenchmarkPopulateSpendRecordLongHistory 测量 40 条历史消息与 20 个工具定义在多步回合中单步用量分项与缓存未命中归因开销。
func BenchmarkPopulateSpendRecordLongHistory(b *testing.B) {
	msgs := make([]llm.Message, 40)
	body := strings.Repeat("History context line with code and tool output details.\n", 20)
	for i := range msgs {
		role := llm.RoleUser
		if i%2 == 1 {
			role = llm.RoleAssistant
		}
		msgs[i] = llm.Message{
			Role:      role,
			Timestamp: int64(1_700_000_000_000 + i*1000),
			Content:   []llm.Content{{Type: "text", Text: fmt.Sprintf("#%d %s", i, body)}},
		}
	}
	tools := make([]llm.ToolDefinition, 20)
	for i := range tools {
		tools[i] = llm.ToolDefinition{
			Name:        fmt.Sprintf("tool_%02d", i),
			Description: "Execute structured workspace operation with validated parameters.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path":    map[string]any{"type": "string"},
					"content": map[string]any{"type": "string"},
				},
			},
		}
	}
	step := &SpendStepContext{
		System:   strings.Repeat("System instruction prompt section.\n", 80),
		Sections: []SectionInput{{ID: "system", Text: strings.Repeat("System instruction prompt section.\n", 80)}},
		Tools:    tools,
		Messages: msgs,
	}
	reply := llm.Message{
		Role:    llm.RoleAssistant,
		Content: []llm.Content{{Type: "text", Text: "Completed analysis and prepared next step."}},
	}
	tracker := NewSpendPrefixTracker()

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		rec := session.SpendRecord{
			SessionID: "bench-sess",
			Provider:  "anthropic",
			Model:     "claude-sonnet",
			Input:     12000,
			Output:    400,
			CacheRead: 10000,
		}
		tracker.PopulateSpendRecord(&rec, step, reply, nil)
	}
}
