package anthropic

import (
	"encoding/json"
	"testing"

	"plume/internal/core/llm"
)

func TestAnthropicCustomThinkingBudgetRoom(t *testing.T) {
	custom := []llm.ThinkingOption{{ID: llm.ThinkingEffort("deep"), BudgetTokens: 5000}}
	client := NewAnthropic(AnthropicConfig{BaseURL: "https://example.com", Model: "custom-model", MaxTokens: 4000})
	supportsThinking := true
	request, err := client.newRequest(t.Context(), nil, llm.StreamOptions{
		Thinking:         llm.ThinkingEffort("deep"),
		SupportsThinking: &supportsThinking,
		ThinkingOptions:  custom,
	})
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	thinking, ok := body["thinking"].(map[string]any)
	if !ok || thinking["budget_tokens"] != float64(5000) {
		t.Fatalf("custom budget not applied: %+v", body)
	}
	if body["max_tokens"] != float64(custom[0].BudgetTokens+llm.DefaultMaxTokens) {
		t.Fatalf("max_tokens should leave room for budget: %+v", body)
	}
}

func TestAnthropicWire_BlocksForeignResponsesReasoningHandle(t *testing.T) {
	// 即使 Responses 推理块无 EncryptedContent 且 ReasoningField 为空，带 rs_ 前缀或非 Anthropic API 标记时也绝不能当作 Claude 签名发出。
	hist := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}},
		{
			Role:     llm.RoleAssistant,
			API:      string(llm.APIOpenAIResponses),
			Provider: "openai",
			Content: []llm.Content{
				{Type: "thinking", Thinking: "plan from responses", Signature: "rs_abc123"},
				{Type: "text", Text: "ok"},
			},
		},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "next"}}},
	}
	client := NewAnthropic(AnthropicConfig{BaseURL: "https://example.com", Model: "claude-sonnet-4-6", MaxTokens: 4000})
	req, err := client.newRequest(t.Context(), hist, llm.StreamOptions{})
	if err != nil {
		t.Fatalf("newRequest: %v", err)
	}
	var body map[string]any
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	raw, _ := json.Marshal(body)
	if containsSubstring(string(raw), "rs_abc123") {
		t.Fatalf("foreign Responses reasoning signature leaked into Anthropic payload: %s", string(raw))
	}
}

func containsSubstring(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
