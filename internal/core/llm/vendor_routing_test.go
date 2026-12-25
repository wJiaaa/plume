package llm

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestResolveVendorThinkingDialect(t *testing.T) {
	cases := []struct {
		name      string
		endpoint  string
		model     string
		wantAnth  AnthropicThinkingOn
		wantChatN bool
		wantRespN bool
		wantLead  bool
		wantAlwOn bool
	}{
		{
			name:     "default_claude_sonnet_4_6",
			endpoint: "https://api.anthropic.com",
			model:    "claude-sonnet-4-6",
			wantAnth: AnthropicThinkingBudget,
		},
		{
			name:     "claude_opus_4_7_adaptive",
			endpoint: "https://api.anthropic.com",
			model:    "claude-opus-4-7",
			wantAnth: AnthropicThinkingAdaptive,
		},
		{
			name:      "openai_o3_refuses_responses_none",
			endpoint:  "https://api.openai.com/v1",
			model:     "o3",
			wantAnth:  AnthropicThinkingBudget,
			wantRespN: true,
		},
		{
			name:      "openai_gpt5_refuses_responses_none",
			endpoint:  "https://api.openai.com/v1",
			model:     "gpt-5",
			wantAnth:  AnthropicThinkingBudget,
			wantRespN: true,
		},
		{
			name:     "openai_gpt5_1_allows_responses_none",
			endpoint: "https://api.openai.com/v1",
			model:    "gpt-5.1",
			wantAnth: AnthropicThinkingBudget,
		},
		{
			name:      "gemini_refuses_none_both",
			endpoint:  "https://relay.example.com/v1",
			model:     "gemini-2.5-pro",
			wantAnth:  AnthropicThinkingBudget,
			wantChatN: true,
			wantRespN: true,
		},
		{
			name:     "glm_5_2_enabled_effort",
			endpoint: "https://open.bigmodel.cn",
			model:    "glm-5.2",
			wantAnth: AnthropicThinkingEnabledEffort,
		},
		{
			name:      "glm_5_3_enabled_effort_and_always_on",
			endpoint:  "https://open.bigmodel.cn",
			model:     "glm-5.3-flash",
			wantAnth:  AnthropicThinkingEnabledEffort,
			wantAlwOn: true,
		},
		{
			name:      "kimi_k3_effort_only_always_on",
			endpoint:  "https://api.moonshot.cn",
			model:     "kimi-k3",
			wantAnth:  AnthropicThinkingEffortOnly,
			wantAlwOn: true,
		},
		{
			name:     "deepseek_by_endpoint_alias",
			endpoint: "https://api.deepseek.com/anthropic",
			model:    "custom-alias",
			wantAnth: AnthropicThinkingEnabledEffort,
			wantLead: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveVendorThinking(tc.endpoint, tc.model)
			if got.Anthropic != tc.wantAnth ||
				got.ChatRefusesNone != tc.wantChatN ||
				got.ResponsesRefusesNone != tc.wantRespN ||
				got.LeadingReasoning != tc.wantLead ||
				got.AlwaysOn != tc.wantAlwOn {
				t.Fatalf("ResolveVendorThinking(%q, %q) = %+v", tc.endpoint, tc.model, got)
			}
		})
	}
}

func TestCacheRoutingKeysAndHeaders(t *testing.T) {
	// 长前缀共享的主会话与子代理键，压缩到 64 字节后必须区分开。
	base := strings.Repeat("session-prefix-", 5)
	mainKey := FitRoutingKey(base+"main", 64)
	subKey := FitRoutingKey(base+"sub-1", 64)
	if len(mainKey) > 64 || len(subKey) > 64 || mainKey == subKey {
		t.Fatalf("routing keys collided or exceeded limit: main=%q sub=%q", mainKey, subKey)
	}

	bodyKey, hdrs := OpenAICacheRouting("sess-123", false)
	if bodyKey != "sess-123" || hdrs["x-session-id"] != "sess-123" || hdrs["session_id"] != "sess-123" {
		t.Fatalf("unexpected OpenAI cache routing: body=%q hdrs=%+v", bodyKey, hdrs)
	}
	droppedBody, hdrsDropped := OpenAICacheRouting("sess-123", true)
	if droppedBody != "" || hdrsDropped["x-session-id"] != "sess-123" || hdrsDropped["session_id"] != "sess-123" {
		t.Fatalf("dropped cache-key should omit body only: body=%q hdrs=%+v", droppedBody, hdrsDropped)
	}

	rawMeta := AnthropicMetadataUserID("sess-abc")
	var parsed struct {
		DeviceID  string `json:"device_id"`
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal([]byte(rawMeta), &parsed); err != nil || parsed.SessionID != "sess-abc" || len(parsed.DeviceID) != 64 {
		t.Fatalf("unexpected AnthropicMetadataUserID: %q", rawMeta)
	}

	goHdrs := RequiredSessionHeaders("https://opencode.ai/zen/go/v1", "")
	if goHdrs["x-opencode-session"] == "" {
		t.Fatalf("expected x-opencode-session for OpenCode Go endpoint: %+v", goHdrs)
	}
	if zenHdrs := RequiredSessionHeaders("https://opencode.ai/zen/v1", "s1"); len(zenHdrs) != 0 {
		t.Fatalf("regular Zen endpoint should not require x-opencode-session: %+v", zenHdrs)
	}
}

func TestLearnEffortClampAndAllowlist(t *testing.T) {
	ResetCompatForTest()
	defer ResetCompatForTest()

	ep := CompatEndpoint{ProviderID: "relay", BaseURL: "https://relay.example/v1", WireProtocol: APIOpenAIResponses, ModelID: "m1"}
	errCN := "不支持的 reasoning.effort: 'xhigh' (可选: high, low, medium, minimal)"
	if !LearnEffortClamp(ep, errCN, &SentParams{Effort: "xhigh"}) {
		t.Fatal("expected Chinese effort refusal to be learned")
	}
	if got := FitClampedEffort(ep, ThinkingXHigh); got != ThinkingHigh {
		t.Fatalf("FitClampedEffort(xhigh) = %q, want high", got)
	}
	if got := FitClampedEffort(ep, ThinkingMedium); got != ThinkingMedium {
		t.Fatalf("FitClampedEffort(medium) = %q, want medium", got)
	}

	// 白名单门控：Chat 允许列表不应学习 Responses 专属的 include-encrypted。
	chatEP := CompatEndpoint{ProviderID: "relay", BaseURL: "https://relay.example/v1", WireProtocol: APIOpenAIChat, ModelID: "m1"}
	if LearnDroppedParamFor(chatEP, "include reasoning.encrypted_content is not supported", &SentParams{}, ParamCacheKey, ParamSampling) {
		t.Fatal("Chat allowlist must not learn ParamIncludeEncrypted")
	}
	if IsParamDropped(chatEP, ParamIncludeEncrypted) {
		t.Fatal("ParamIncludeEncrypted must not be marked dropped on Chat endpoint")
	}
	// 未发送 tool_choice / sampling 时不得误学。
	if LearnDroppedParamFor(chatEP, "tool_choice is unsupported", &SentParams{ToolChoice: false}, ParamToolChoice) {
		t.Fatal("must not learn ParamToolChoice when not sent")
	}
	if LearnDroppedParamFor(chatEP, "temperature is not supported with this model", &SentParams{Sampling: false}, ParamSampling) {
		t.Fatal("must not learn ParamSampling when not sent")
	}
}

func TestHoistLocalRefsToRootDefs(t *testing.T) {
	plain := map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"type": "string"}}}
	if got := HoistLocalRefs(plain); got["$defs"] != nil {
		t.Fatalf("schema without local refs should stay untouched: %#v", got)
	}

	raw := map[string]any{
		"type": "object",
		"definitions": map[string]any{
			"Stop": map[string]any{"type": "string", "enum": []any{"a", "b"}},
		},
		"properties": map[string]any{
			"first":  map[string]any{"$ref": "#/definitions/Stop"},
			"origin": map[string]any{"type": "integer"},
			"copy":   map[string]any{"$ref": "#/properties/origin"},
		},
	}
	hoisted := HoistLocalRefs(raw)
	if _, hasOldDefs := hoisted["definitions"]; hasOldDefs {
		t.Fatalf("empty definitions should be removed after hoisting: %#v", hoisted)
	}
	defs, ok := hoisted["$defs"].(map[string]any)
	if !ok || defs["Stop"] == nil || defs["origin"] == nil {
		t.Fatalf("expected Stop and origin hoisted into $defs: %#v", hoisted)
	}
	props := hoisted["properties"].(map[string]any)
	if props["first"].(map[string]any)["$ref"] != "#/$defs/Stop" || props["copy"].(map[string]any)["$ref"] != "#/$defs/origin" {
		t.Fatalf("refs not rewritten to #/$defs/*: %#v", props)
	}
}

func TestAlwaysOnThinkingOptionsAndDeepSeekCacheHotWindow(t *testing.T) {
	// AlwaysOn 模型自动剔除 off 档并保持有效默认档。
	glmOpts := ModelThinkingOptions("", "glm-5.3", true, nil)
	for _, opt := range glmOpts {
		if opt.ID == ThinkingOff {
			t.Fatalf("glm-5.3 must not expose off option: %+v", glmOpts)
		}
	}
	if len(glmOpts) != 3 || !hasDefaultThinkingOption(glmOpts) {
		t.Fatalf("unexpected glm-5.3 options: %+v", glmOpts)
	}

	// 若历史保存配置把 off 设为默认档，剔除 off 后必须把默认档落到剩余有效档位上。
	rawOffDefault := json.RawMessage(`[{"id":"off","isDefault":true},{"id":"low"},{"id":"high"}]`)
	kimiOpts := ModelThinkingOptions("", "kimi-k3", true, rawOffDefault)
	if len(kimiOpts) != 2 || kimiOpts[0].ID != ThinkingLow || !hasDefaultThinkingOption(kimiOpts) {
		t.Fatalf("kimi-k3 must drop off and repair default: %+v", kimiOpts)
	}

	// 仅配置了 off 时不清空整个列表，保留原项兜底。
	rawOnlyOff := json.RawMessage(`[{"id":"off","isDefault":true}]`)
	onlyOff := ModelThinkingOptions("", "glm-5.3", true, rawOnlyOff)
	if len(onlyOff) != 1 || onlyOff[0].ID != ThinkingOff {
		t.Fatalf("single off-only config must not collapse to empty: %+v", onlyOff)
	}

	// 非 AlwaysOn 模型保持原样含 off。
	claudeOpts := ModelThinkingOptions("https://api.anthropic.com", "claude-sonnet-4-6", true, nil)
	if len(claudeOpts) != 4 || claudeOpts[0].ID != ThinkingOff {
		t.Fatalf("non-alwaysOn model should keep off option: %+v", claudeOpts)
	}

	// DeepSeek 按模型名或端点域名均返回 1 小时热缓存窗口，其余模型返回 0（使用调用方默认热窗）。
	if got := ResolveVendorCacheHotWindow("https://relay.example.com", "deepseek-reasoner"); got != time.Hour {
		t.Fatalf("deepseek model cache hot window = %v, want 1h", got)
	}
	if got := ResolveVendorCacheHotWindow("https://api.deepseek.com/v1", "custom-alias"); got != time.Hour {
		t.Fatalf("deepseek endpoint cache hot window = %v, want 1h", got)
	}
	if got := ResolveVendorCacheHotWindow("https://api.openai.com/v1", "gpt-5.4"); got != 0 {
		t.Fatalf("non-deepseek cache hot window = %v, want 0", got)
	}
}

func TestFailureDetailPreservesUpTo2000Runes(t *testing.T) {
	marker := "CRITICAL_PARAM_REASON_AT_TAIL"
	body1500 := strings.Repeat("x", 1200) + marker + strings.Repeat("y", 100)
	f := ClassifyHTTPFailure(http.StatusBadRequest, "400 Bad Request", nil, body1500)
	if !strings.Contains(f.Detail, marker) {
		t.Fatalf("HTTP failure detail truncated decisive tail before 2000 runes: len=%d", len([]rune(f.Detail)))
	}

	body2500 := strings.Repeat("a", 2500)
	fLong := ClassifyHTTPFailure(http.StatusBadRequest, "400 Bad Request", nil, body2500)
	if n := len([]rune(fLong.Detail)); n > 2001 || n < 1995 {
		t.Fatalf("expected detail capped near 2000 runes, got %d", n)
	}
}

func TestSanitizeHistoryOrdersToolResultsByToolUseOrder(t *testing.T) {
	hist := []Message{
		{Role: RoleUser, Content: []Content{{Type: "text", Text: "go"}}},
		{Role: RoleAssistant, Content: []Content{
			{Type: "tool_use", ID: "call_a", Name: "read", Input: json.RawMessage(`{}`)},
			{Type: "tool_use", ID: "call_b", Name: "grep", Input: json.RawMessage(`{}`)},
			{Type: "tool_use", ID: "call_c", Name: "list", Input: json.RawMessage(`{}`)},
		}},
		{Role: RoleUser, Content: []Content{
			{Type: "tool_result", ToolUseID: "call_c", Result: "res_c"},
			{Type: "tool_result", ToolUseID: "orphan_x", Result: "drop"},
			{Type: "tool_result", ToolUseID: "call_a", Result: "res_a"},
			{Type: "tool_result", ToolUseID: "call_a", Result: "dup_a"},
			{Type: "text", Text: "next"},
		}},
	}
	got := SanitizeHistory(hist)
	if len(got) != 3 {
		t.Fatalf("expected 3 messages, got %d", len(got))
	}
	userParts := got[2].Content
	if len(userParts) != 4 {
		t.Fatalf("expected 3 ordered tool_results + 1 text, got %+v", userParts)
	}
	if userParts[0].ToolUseID != "call_a" || userParts[0].Result != "res_a" ||
		userParts[1].ToolUseID != "call_b" || !userParts[1].IsError ||
		userParts[2].ToolUseID != "call_c" || userParts[2].Result != "res_c" ||
		userParts[3].Type != "text" || userParts[3].Text != "next" {
		t.Fatalf("unexpected reordered user content: %+v", userParts)
	}
}

func TestReplayToolArgumentsScrubsLoneSurrogates(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "plain_ascii", raw: `{"path":"a.go"}`, want: `{"path":"a.go"}`},
		{name: "valid_surrogate_pair", raw: `{"emoji":"\uD83D\uDE00"}`, want: `{"emoji":"\uD83D\uDE00"}`},
		{name: "escaped_backslash_literal", raw: `{"lit":"\\uD83D"}`, want: `{"lit":"\\uD83D"}`},
		{name: "lone_high_surrogate", raw: `{"bad":"\uD83D"}`, want: `{"bad":"\uFFFD"}`},
		{name: "lone_low_surrogate", raw: `{"bad":"\uDE00"}`, want: `{"bad":"\uFFFD"}`},
		{name: "high_followed_by_bmp", raw: `{"bad":"\uD83D\u0041"}`, want: `{"bad":"\uFFFD\u0041"}`},
		{name: "lone_high_before_valid_pair", raw: `{"bad":"\uD83D\uD83D\uDE00"}`, want: `{"bad":"\uFFFD\uD83D\uDE00"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := string(ReplayToolArguments(Content{Type: "tool_use", RawInput: tc.raw}))
			if got != tc.want {
				t.Fatalf("ReplayToolArguments(%s) = %s, want %s", tc.raw, got, tc.want)
			}
		})
	}
}
