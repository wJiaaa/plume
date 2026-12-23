// spend_prefix_cache_test.go 覆盖 SpendPrefixTracker 前缀缓存复用及原地修改消息/工具 Schema 时的未命中归因准确性。
package compaction

import (
	"testing"

	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func TestSpendPrefixTrackerDetectsInPlaceMutations(t *testing.T) {
	makeStep := func() *SpendStepContext {
		return &SpendStepContext{
			System:   "sys-prompt",
			Sections: []SectionInput{{ID: "core", Text: "sys-prompt"}},
			Tools: []llm.ToolDefinition{{
				Name:        "bash",
				Description: "run shell",
				InputSchema: map[string]any{
					"type":     "object",
					"required": []string{"command"},
				},
			}},
			Messages: []llm.Message{
				{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "initial user prompt"}}},
				{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "initial assistant reply"}}},
			},
		}
	}

	t.Run("in-place message mutation reports rewrite", func(t *testing.T) {
		tr := NewSpendPrefixTracker()
		step := makeStep()
		r1 := session.SpendRecord{SessionID: "s-msg", Provider: "p", Model: "m", Input: 4000, CacheRead: 1000, Output: 50}
		tr.PopulateSpendRecord(&r1, step, llm.Message{}, nil)

		// 原地修改同一 slice 内消息文本，验证缓存快照已隔离且准确归类为 rewrite。
		step.Messages[0].Content[0].Text = "mutated in place"
		r2 := session.SpendRecord{SessionID: "s-msg", Provider: "p", Model: "m", Input: 4800, CacheRead: 200, Output: 50}
		tr.PopulateSpendRecord(&r2, step, llm.Message{}, nil)
		if r2.MissCause == nil || *r2.MissCause != session.MissCauseRewrite {
			t.Fatalf("原地修改历史消息应归类为 rewrite，got=%v", r2.MissCause)
		}
	})

	t.Run("in-place tool schema mutation reports tools", func(t *testing.T) {
		tr := NewSpendPrefixTracker()
		step := makeStep()
		r1 := session.SpendRecord{SessionID: "s-tool", Provider: "p", Model: "m", Input: 4000, CacheRead: 1000, Output: 50}
		tr.PopulateSpendRecord(&r1, step, llm.Message{}, nil)

		// 原地修改工具 InputSchema 内部 slice，验证深拷贝隔离能检出 tools 变更。
		req := step.Tools[0].InputSchema["required"].([]string)
		req[0] = "cmd"
		r2 := session.SpendRecord{SessionID: "s-tool", Provider: "p", Model: "m", Input: 4800, CacheRead: 200, Output: 50}
		tr.PopulateSpendRecord(&r2, step, llm.Message{}, nil)
		if r2.MissCause == nil || *r2.MissCause != session.MissCauseTools {
			t.Fatalf("原地修改工具 Schema 应归类为 tools，got=%v", r2.MissCause)
		}
	})
}
