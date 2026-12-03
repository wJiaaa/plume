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
