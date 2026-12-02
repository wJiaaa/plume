package llm

import (
	"encoding/json"
	"testing"
)

func TestThinkingOptionsCompatibilityAndNearestFallback(t *testing.T) {
	legacy := json.RawMessage(`["off","low","medium","custom"]`)
	options := DecodeThinkingOptions(legacy)
	if len(options) != 4 || options[3].ID != ThinkingEffort("custom") {
		t.Fatalf("legacy thinking options = %+v", options)
	}
	if got := EffectiveThinking(ThinkingHigh, true, options); got != ThinkingMedium {
		t.Fatalf("missing high should fall back to medium, got %q", got)
	}
	if got := EffectiveThinking(ThinkingMedium, false, options); got != ThinkingOff {
		t.Fatalf("unsupported model should disable thinking, got %q", got)
	}
	levels := ThinkingOptionsWithLevels(nil, []ThinkingEffort{ThinkingLow, ThinkingHigh})
	if len(levels) != 2 || !levels[1].IsDefault {
		t.Fatalf("default should choose the deeper nearest level: %+v", levels)
	}
}

func TestThinkingBudgets(t *testing.T) {
	cases := map[ThinkingEffort]int{
		ThinkingMinimal: 1024,
		ThinkingLow:     4096,
		ThinkingMedium:  12288,
		ThinkingHigh:    24576,
		ThinkingXHigh:   32768,
		ThinkingMax:     65536,
		ThinkingUltra:   131072,
	}
	for level, want := range cases {
		if got := ThinkingBudget(level); got != want {
			t.Errorf("ThinkingBudget(%q) = %d, want %d", level, got, want)
		}
	}
}

func TestProtocolThinkingDisableAndCustomBudget(t *testing.T) {
	falseValue := false
	chat := NewOpenAIChat(OpenAIChatConfig{BaseURL: "https://example.com", Model: "gpt-5"})
	chatReq, err := chat.newRequest(t.Context(), nil, StreamOptions{Thinking: ThinkingOff, SupportsThinking: &falseValue})
	if err != nil {
		t.Fatal(err)
	}
	var chatBody map[string]any
	if err := json.NewDecoder(chatReq.Body).Decode(&chatBody); err != nil {
		t.Fatal(err)
	}
	if _, ok := chatBody["reasoning_effort"]; ok {
		t.Fatalf("unsupported model must not receive reasoning_effort: %+v", chatBody)
	}

	custom := []ThinkingOption{{ID: ThinkingEffort("deep"), BudgetTokens: 5000}}
	anthropic := NewAnthropic(AnthropicConfig{BaseURL: "https://example.com", Model: "custom-model", MaxTokens: 4000})
	supportsThinking := true
	request, err := anthropic.newRequest(t.Context(), nil, StreamOptions{
		Thinking:         ThinkingEffort("deep"),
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
	if body["max_tokens"] != float64(custom[0].BudgetTokens+defaultMaxTokens) {
		t.Fatalf("max_tokens should leave room for budget: %+v", body)
	}
}
