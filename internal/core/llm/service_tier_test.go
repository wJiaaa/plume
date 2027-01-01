// service_tier_test.go 验证 ServiceTier 规范化、通道能力默认推导、手动覆写优先级与 400 降级学习守卫。
package llm

import "testing"

func TestNormalizeAndEffectiveServiceTier(t *testing.T) {
	cases := []struct {
		in   ServiceTier
		want ServiceTier
	}{
		{"", ServiceTierStandard},
		{"default", ServiceTierStandard},
		{"standard", ServiceTierStandard},
		{"auto", ServiceTierStandard},
		{"priority", ServiceTierPriority},
		{"PRIORITY", ServiceTierPriority},
		{"fast", ServiceTierPriority},
		{"unknown", ServiceTierStandard},
	}
	for _, tc := range cases {
		if got := NormalizeServiceTier(tc.in); got != tc.want {
			t.Fatalf("NormalizeServiceTier(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if !IsFastServiceTier(ServiceTierPriority) {
		t.Fatal("IsFastServiceTier(priority) should be true")
	}
	if IsFastServiceTier(ServiceTierStandard) {
		t.Fatal("IsFastServiceTier(standard) should be false")
	}
	if got := EffectiveServiceTier(ServiceTierPriority, false); got != ServiceTierStandard {
		t.Fatalf("unsupported model should drop priority tier, got %q", got)
	}
	if got := EffectiveServiceTier(ServiceTierPriority, true); got != ServiceTierPriority {
		t.Fatalf("supported model should preserve priority tier, got %q", got)
	}
}

func TestSupportsFastModeRoutingAndOverride(t *testing.T) {
	boolPtr := func(v bool) *bool { return &v }

	officialOpenAI := ProviderConfig{API: APIOpenAIResponses, BaseURL: "https://api.openai.com/v1"}
	chatGPTPlan := ProviderConfig{API: APIOpenAIResponses, BaseURL: "https://chatgpt.com/backend-api/codex", Route: ProviderRouteChatGPTPlan}
	relayOpenAI := ProviderConfig{API: APIOpenAIResponses, BaseURL: "https://relay.example.com/v1"}
	anthropicProv := ProviderConfig{API: APIAnthropicMessages, BaseURL: "https://api.anthropic.com"}

	if !SupportsFastMode(officialOpenAI, ProviderModel{ModelID: "gpt-5.4"}) {
		t.Fatal("official OpenAI gpt-5.4 should default to supporting fast mode")
	}
	if !SupportsFastMode(chatGPTPlan, ProviderModel{ModelID: "gpt-5.3-codex"}) {
		t.Fatal("chatgpt-plan gpt-5.3-codex should default to supporting fast mode")
	}
	if SupportsFastMode(officialOpenAI, ProviderModel{ModelID: "gpt-4o-mini-tts"}) {
		t.Fatal("non-text TTS model should not default to supporting fast mode")
	}
	if SupportsFastMode(officialOpenAI, ProviderModel{ModelID: "gpt-image-1"}) {
		t.Fatal("image model should not support fast mode")
	}
	if SupportsFastMode(relayOpenAI, ProviderModel{ModelID: "gpt-5.4"}) {
		t.Fatal("third-party relay should default to false for fast mode")
	}
	if !SupportsFastMode(relayOpenAI, ProviderModel{ModelID: "gpt-5.4", SupportsFastMode: boolPtr(true)}) {
		t.Fatal("explicit supportsFastMode=true should enable fast mode on custom relay")
	}
	if SupportsFastMode(officialOpenAI, ProviderModel{ModelID: "gpt-5.4", SupportsFastMode: boolPtr(false)}) {
		t.Fatal("explicit supportsFastMode=false should disable fast mode on official model")
	}
	if SupportsFastMode(anthropicProv, ProviderModel{ModelID: "claude-sonnet-4-6", SupportsFastMode: boolPtr(true)}) {
		t.Fatal("anthropic protocol should never enable OpenAI service_tier fast mode")
	}
}

func TestLearnDroppedServiceTierRequiresSentFlag(t *testing.T) {
	ResetCompatForTest()
	defer ResetCompatForTest()

	ep := CompatEndpoint{
		ProviderID:   "relay",
		BaseURL:      "https://relay.example.com/v1",
		WireProtocol: APIOpenAIChat,
		ModelID:      "gpt-5.4",
	}
	errMsg := `400 Bad Request: Unknown parameter: 'service_tier'`
	if LearnDroppedParamFor(ep, errMsg, &SentParams{ServiceTier: false}) {
		t.Fatal("should not learn ParamServiceTier when service_tier was not sent")
	}
	if IsParamDropped(ep, ParamServiceTier) {
		t.Fatal("ParamServiceTier should remain unset before sent=true")
	}
	if !LearnDroppedParamFor(ep, errMsg, &SentParams{ServiceTier: true}) {
		t.Fatal("should learn ParamServiceTier when service_tier was sent and rejected")
	}
	if !IsParamDropped(ep, ParamServiceTier) {
		t.Fatal("ParamServiceTier should be marked dropped after learning")
	}
}
