package anthropic

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"plume/internal/core/llm"
)

func TestAnthropicAdaptiveAndInterleavedCompatRetry(t *testing.T) {
	llm.ResetCompatForTest()
	defer llm.ResetCompatForTest()

	var mu sync.Mutex
	var bodies []map[string]any
	var betas []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		attempt := len(bodies) + 1
		bodies = append(bodies, body)
		betas = append(betas, r.Header.Get("anthropic-beta"))
		mu.Unlock()

		switch attempt {
		case 1:
			http.Error(w, `{"error":{"message":"unsupported beta header: interleaved-thinking-2025-05-14"}}`, http.StatusBadRequest)
		case 2:
			http.Error(w, `{"error":{"message":"thinking.type.enabled is not supported for this model. Use thinking.type.adaptive"}}`, http.StatusBadRequest)
		default:
			w.Header().Set("content-type", "text/event-stream")
			_, _ = fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"ok\"}}\n\nevent: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n")
		}
	}))
	defer server.Close()

	supports := true
	client := NewAnthropic(AnthropicConfig{
		BaseURL: server.URL,
		APIKey:  "k",
		Model:   "claude-sonnet-4-6",
		Sleep:   func(context.Context, time.Duration) error { return nil },
	})
	reply, err := client.StreamWithOptions(context.Background(), []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}},
	}, llm.StreamOptions{
		Thinking:         llm.ThinkingHigh,
		SupportsThinking: &supports,
	}, llm.StreamCallbacks{})
	if err != nil {
		t.Fatalf("expected compat retry to succeed: %v", err)
	}
	if reply.Text() != "ok" {
		t.Fatalf("reply text = %q, want ok", reply.Text())
	}

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 3 {
		t.Fatalf("expected 3 attempts, got %d", len(bodies))
	}
	if betas[0] != interleavedThinkingBeta || betas[1] != "" || betas[2] != "" {
		t.Fatalf("unexpected anthropic-beta progression: %v", betas)
	}
	th2, _ := bodies[2]["thinking"].(map[string]any)
	oc2, _ := bodies[2]["output_config"].(map[string]any)
	if th2["type"] != "adaptive" || oc2["effort"] != "high" {
		t.Fatalf("attempt 3 should switch to adaptive + output_config.effort=high, got %#v", bodies[2])
	}
}

func TestAnthropicThreeTierSignatureReplayScope(t *testing.T) {
	llm.ResetCompatForTest()
	defer llm.ResetCompatForTest()

	var mu sync.Mutex
	var reqCount int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content []struct {
					Type      string  `json:"type"`
					Signature *string `json:"signature"`
				} `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		reqCount++
		mu.Unlock()

		hasUnsignedThinking := false
		for _, m := range body.Messages {
			for _, b := range m.Content {
				if b.Type == "thinking" && b.Signature != nil && *b.Signature == "" {
					hasUnsignedThinking = true
				}
			}
		}
		if hasUnsignedThinking {
			http.Error(w, `{"error":{"message":"Invalid signature in thinking block"}}`, http.StatusBadRequest)
			return
		}
		w.Header().Set("content-type", "text/event-stream")
		_, _ = fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"done\"}}\n\nevent: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n")
	}))
	defer server.Close()

	// 第三方非 Claude 模型名默认从 unsigned 起步，携带无签名思考块。
	client := NewAnthropic(AnthropicConfig{
		BaseURL:  server.URL,
		APIKey:   "k",
		Provider: "relay",
		Model:    "custom-thinker",
		Sleep:    func(context.Context, time.Duration) error { return nil },
	})
	history := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "q1"}}},
		{Role: llm.RoleAssistant, API: anthropicAPI, Provider: "relay", Content: []llm.Content{
			{Type: "thinking", Thinking: "unsigned thought"},
			{Type: "text", Text: "a1"},
		}},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "q2"}}},
	}

	// 会话 1：撞一次 400 -> 降为 signed-only 成功 -> 仅记会话 1，不升进程级。
	if _, err := client.StreamWithOptions(context.Background(), history, llm.StreamOptions{SessionID: "sess-1"}, llm.StreamCallbacks{}); err != nil {
		t.Fatalf("sess-1 failed: %v", err)
	}
	if _, err := client.StreamWithOptions(context.Background(), history, llm.StreamOptions{SessionID: "sess-1"}, llm.StreamCallbacks{}); err != nil {
		t.Fatalf("sess-1 turn 2 failed: %v", err)
	}
	mu.Lock()
	afterSess1 := reqCount
	mu.Unlock()
	if afterSess1 != 3 {
		t.Fatalf("sess-1 should take 2+1=3 requests, got %d", afterSess1)
	}

	// 会话 2：尚未升进程级，先撞一次 400 -> 降级成功后双重印证升为端点级。
	if _, err := client.StreamWithOptions(context.Background(), history, llm.StreamOptions{SessionID: "sess-2"}, llm.StreamCallbacks{}); err != nil {
		t.Fatalf("sess-2 failed: %v", err)
	}
	// 会话 3：直接读端点级 signed-only，一次 200 通过不撞 400。
	if _, err := client.StreamWithOptions(context.Background(), history, llm.StreamOptions{SessionID: "sess-3"}, llm.StreamCallbacks{}); err != nil {
		t.Fatalf("sess-3 failed: %v", err)
	}
	mu.Lock()
	total := reqCount
	mu.Unlock()
	if total != 6 {
		t.Fatalf("expected 3 (sess-1) + 2 (sess-2) + 1 (sess-3) = 6 requests, got %d", total)
	}
}

func TestAnthropicRedactedThinkingRoundTripAndStopReasons(t *testing.T) {
	llm.ResetCompatForTest()
	defer llm.ResetCompatForTest()

	var captured []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		captured = append(captured, body)
		w.Header().Set("content-type", "text/event-stream")
		_, _ = fmt.Fprint(w, strings.Join([]string{
			`event: content_block_start`,
			`data: {"type":"content_block_start","index":0,"content_block":{"type":"redacted_thinking","data":"opaque_redacted_payload"}}`,
			``,
			`event: content_block_start`,
			`data: {"type":"content_block_start","index":1,"content_block":{"type":"thinking","thinking":"part1","signature":"start_sig"}}`,
			``,
			`event: content_block_delta`,
			`data: {"type":"content_block_delta","index":1,"delta":{"type":"signature_delta","signature":"final_sig"}}`,
			``,
			`event: content_block_start`,
			`data: {"type":"content_block_start","index":2,"content_block":{"type":"text","text":"hello"}}`,
			``,
			`event: message_delta`,
			`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"}}`,
			``,
			`event: message_stop`,
			`data: {"type":"message_stop"}`,
			``,
		}, "\n"))
	}))
	defer server.Close()

	client := NewAnthropic(AnthropicConfig{BaseURL: server.URL, APIKey: "k", Provider: "anthropic", Model: "claude-sonnet-4-6"})
	turn1, err := client.StreamWithOptions(context.Background(), []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "start"}}},
	}, llm.StreamOptions{}, llm.StreamCallbacks{})
	if err != nil {
		t.Fatalf("turn1 failed: %v", err)
	}
	if len(turn1.Content) != 3 || !turn1.Content[0].Redacted || turn1.Content[0].EncryptedContent != "opaque_redacted_payload" {
		t.Fatalf("redacted_thinking not captured properly: %+v", turn1.Content)
	}
	if turn1.Content[1].Signature != "final_sig" {
		t.Fatalf("signature_delta must replace start signature without duplication, got %q", turn1.Content[1].Signature)
	}

	// 第 2 轮应原样回放 redacted_thinking 块。
	history2 := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "start"}}},
		turn1,
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "follow up"}}},
	}
	if _, err := client.StreamWithOptions(context.Background(), history2, llm.StreamOptions{}, llm.StreamCallbacks{}); err != nil {
		t.Fatalf("turn2 failed: %v", err)
	}
	raw2, _ := json.Marshal(captured[1])
	if !strings.Contains(string(raw2), `"type":"redacted_thinking"`) || !strings.Contains(string(raw2), `"data":"opaque_redacted_payload"`) {
		t.Fatalf("turn2 did not replay redacted_thinking verbatim: %s", string(raw2))
	}

	// 验证 refusal 与 model_context_window_exceeded 终态分类。
	stopServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		reason := "refusal"
		if len(body.Messages) > 0 && len(body.Messages[0].Content) > 0 && body.Messages[0].Content[0].Text == "overflow" {
			reason = "model_context_window_exceeded"
		}
		w.Header().Set("content-type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":%q}}\n\n", reason)
	}))
	defer stopServer.Close()

	stopClient := NewAnthropic(AnthropicConfig{BaseURL: stopServer.URL, APIKey: "k", Model: "claude-sonnet-4-6"})
	_, refusalErr := stopClient.StreamWithOptions(context.Background(), []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "refuse"}}},
	}, llm.StreamOptions{}, llm.StreamCallbacks{})
	var fail llm.Failure
	if refusalErr == nil || !errorsAsFailure(refusalErr, &fail) || fail.Kind != llm.FailureFatal {
		t.Fatalf("refusal should be FailureFatal, got %v", refusalErr)
	}

	_, overflowErr := stopClient.StreamWithOptions(context.Background(), []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "overflow"}}},
	}, llm.StreamOptions{}, llm.StreamCallbacks{})
	if overflowErr == nil || !errorsAsFailure(overflowErr, &fail) || !fail.IsContextTooLong() {
		t.Fatalf("model_context_window_exceeded should be FailureContextTooLong, got %v", overflowErr)
	}
}

func TestAnthropicCacheControlDropAndTruncatedThoughtSkip(t *testing.T) {
	llm.ResetCompatForTest()
	defer llm.ResetCompatForTest()

	var bodies []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var raw map[string]any
		_ = json.NewDecoder(r.Body).Decode(&raw)
		encoded, _ := json.Marshal(raw)
		bodies = append(bodies, string(encoded))
		if len(bodies) == 1 {
			http.Error(w, `{"error":{"message":"unknown field cache_control"}}`, http.StatusBadRequest)
			return
		}
		w.Header().Set("content-type", "text/event-stream")
		_, _ = fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"ok\"}}\n\nevent: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n")
	}))
	defer server.Close()

	client := NewAnthropic(AnthropicConfig{BaseURL: server.URL, APIKey: "k", Model: "claude-sonnet-4-6"})
	history := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "q1"}}},
		{Role: llm.RoleAssistant, StopReason: llm.StopLength, Content: []llm.Content{{Type: "thinking", Thinking: "cut off", Signature: "sig"}}},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "q2"}}},
	}
	if _, err := client.StreamWithOptions(context.Background(), history, llm.StreamOptions{
		System: llm.SingleSystemSegment("sys", "rules"),
	}, llm.StreamCallbacks{}); err != nil {
		t.Fatalf("expected cache_control fallback retry to succeed: %v", err)
	}
	if len(bodies) != 2 || !strings.Contains(bodies[0], "cache_control") || strings.Contains(bodies[1], "cache_control") {
		t.Fatalf("expected cache_control sent on attempt 1 and stripped on attempt 2: %v", bodies)
	}
	if strings.Contains(bodies[1], "cut off") {
		t.Fatalf("truncated thought-only assistant turn must be omitted: %s", bodies[1])
	}
}

func errorsAsFailure(err error, target *llm.Failure) bool {
	if err == nil {
		return false
	}
	f, ok := err.(llm.Failure)
	if ok {
		*target = f
		return true
	}
	return false
}

func TestAnthropicBudgetClampSafeToolIDsAndSchemaNormalize(t *testing.T) {
	llm.ResetCompatForTest()
	defer llm.ResetCompatForTest()

	supports := true
	client := NewAnthropic(AnthropicConfig{
		BaseURL:   "https://api.anthropic.com",
		APIKey:    "k",
		Model:     "claude-sonnet-4-6",
		MaxTokens: 32000,
	})
	history := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "run"}}},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: "bash:0", Name: "bash", Input: json.RawMessage(`{}`)}}},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", ToolUseID: "bash:0", Result: "ok1"}}},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: "bash:0", Name: "bash", Input: json.RawMessage(`{}`)}}},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", ToolUseID: "bash:0", Result: "ok2"}}},
	}
	req, err := client.newRequest(context.Background(), history, llm.StreamOptions{
		Thinking:         llm.ThinkingUltra,
		SupportsThinking: &supports,
		Tools: []llm.ToolDefinition{{
			Name:        "search",
			Description: "search items",
			InputSchema: map[string]any{
				"type": "object",
				"definitions": map[string]any{
					"Filter": map[string]any{"type": "string", "pattern": "^[a-z]+$", "format": "slug"},
				},
				"properties": map[string]any{
					"filter": map[string]any{"$ref": "#/definitions/Filter"},
					"tags":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "minItems": 2},
					"choice": map[string]any{"oneOf": []any{map[string]any{"type": "string"}}},
				},
			},
		}},
	})
	if err != nil {
		t.Fatalf("newRequest: %v", err)
	}
	var payload anthropicRequest
	if err := json.NewDecoder(req.Body).Decode(&payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	// 1. budget_tokens 必须钳制在 maxTokens-1（31999），绝不能把 max_tokens 抬超 32000 模型上限。
	if payload.MaxTokens != 32000 || payload.Thinking == nil || payload.Thinking.BudgetTokens != 31999 {
		t.Fatalf("budget must clamp under model max_tokens=32000: max=%d thinking=%+v", payload.MaxTokens, payload.Thinking)
	}
	// 2. 两轮 bash:0 必须映射为合法且全局唯一的 bash_0 与 bash_0_2，并与其 tool_result 一致配对。
	id1 := payload.Messages[1].Content[0].ID
	res1 := payload.Messages[2].Content[0].ToolUseID
	id2 := payload.Messages[3].Content[0].ID
	res2 := payload.Messages[4].Content[0].ToolUseID
	if id1 != "bash_0" || res1 != "bash_0" || id2 != "bash_0_2" || res2 != "bash_0_2" {
		t.Fatalf("unexpected safe tool IDs: turn1=(%q,%q) turn2=(%q,%q)", id1, res1, id2, res2)
	}
	// 3. Schema 本地引用已提升到 $defs，且 pattern/slug/minItems=2/oneOf 已移入 description。
	schema := payload.Tools[0].InputSchema
	defs := schema["$defs"].(map[string]any)
	filter := defs["Filter"].(map[string]any)
	if _, hasPat := filter["pattern"]; hasPat {
		t.Fatalf("pattern must be spilled to description: %#v", filter)
	}
	if _, hasFmt := filter["format"]; hasFmt {
		t.Fatalf("unsupported format=slug must be spilled to description: %#v", filter)
	}
	if !strings.Contains(fmt.Sprint(filter["description"]), "pattern") || !strings.Contains(fmt.Sprint(filter["description"]), "slug") {
		t.Fatalf("expected spilled pattern/format in Filter description: %#v", filter)
	}
	props := schema["properties"].(map[string]any)
	tags := props["tags"].(map[string]any)
	if _, hasMin := tags["minItems"]; hasMin {
		t.Fatalf("minItems=2 must be spilled to description: %#v", tags)
	}
	choice := props["choice"].(map[string]any)
	if _, hasOneOf := choice["oneOf"]; hasOneOf {
		t.Fatalf("oneOf must be spilled to description: %#v", choice)
	}
}

func TestAnthropicSignedEndpointsAndSessionReplayLRU(t *testing.T) {
	llm.ResetCompatForTest()
	defer llm.ResetCompatForTest()

	signedCases := []struct {
		baseURL string
		modelID string
		want    bool
	}{
		{baseURL: "", modelID: "custom", want: true},
		{baseURL: "://bad-url", modelID: "custom", want: true},
		{baseURL: "https://api.anthropic.com", modelID: "custom", want: true},
		{baseURL: "https://api.anthropic.com.evil.com", modelID: "custom", want: false},
		{baseURL: "https://gateway.ai.cloudflare.com/v1/acc/gw/anthropic", modelID: "custom", want: true},
		{baseURL: "https://us-east5-aiplatform.googleapis.com/v1/projects/p/locations/us/publishers/anthropic/models", modelID: "custom", want: true},
		{baseURL: "https://bedrock-runtime.us-east-1.amazonaws.com", modelID: "custom", want: true},
		{baseURL: "https://my-res.services.ai.azure.com/anthropic", modelID: "custom", want: true},
		{baseURL: "https://api.deepseek.com/anthropic", modelID: "deepseek-reasoner", want: false},
	}
	for _, tc := range signedCases {
		if got := isSignedAnthropicEndpoint(tc.baseURL, tc.modelID); got != tc.want {
			t.Fatalf("isSignedAnthropicEndpoint(%q, %q) = %v, want %v", tc.baseURL, tc.modelID, got, tc.want)
		}
	}

	// 验证会话级回放表按 LRU 淘汰：命中 sess-0 后再塞入第 257 个会话，应保留 sess-0 而淘汰最冷的 sess-1。
	ep := llm.CompatEndpoint{
		ProviderID:   "relay",
		BaseURL:      "https://api.deepseek.com/anthropic",
		WireProtocol: llm.APIAnthropicMessages,
		ModelID:      "deepseek-reasoner",
	}
	// 先写入 256 个不同会话，期间仅测试会话级 LRU 映射行为，先用单个会话键模式写入避免提前触发进程级升级干扰判定。
	for i := 0; i < sessionReplayLimit; i++ {
		sessKey := llm.CompatEndpointKey(ep) + "\x00" + fmt.Sprintf("sess-%d", i)
		anthropicCompat.mu.Lock()
		anthropicCompat.sessionReplay[sessKey] = thinkingReplaySignedOnly
		touchSessionReplayKeyLocked(sessKey)
		anthropicCompat.mu.Unlock()
	}
	// 读取 sess-0 将其提升到 LRU 尾部。
	if got := resolveAnthropicThinkingReplay(ep, "sess-0"); got != thinkingReplaySignedOnly {
		t.Fatalf("sess-0 before eviction = %q, want signed-only", got)
	}
	// 新增第 257 个会话触发淘汰。
	settleAnthropicThinkingReplay(ep, "sess-256", thinkingReplaySignedOnly, "down")
	if got := resolveAnthropicThinkingReplay(ep, "sess-0"); got != thinkingReplaySignedOnly {
		t.Fatalf("recently used sess-0 must survive LRU eviction, got %q", got)
	}
	if got := resolveAnthropicThinkingReplay(ep, "sess-1"); got != thinkingReplayUnsigned {
		t.Fatalf("coldest sess-1 should be evicted back to default unsigned, got %q", got)
	}
}

func TestAnthropicSynthesizesMissingToolUseID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		_, _ = fmt.Fprint(w, strings.Join([]string{
			`event: content_block_start`,
			`data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"","name":"read","input":{}}}`,
			``,
			`event: content_block_delta`,
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"path\":\"a.go\"}"}}`,
			``,
			`event: content_block_stop`,
			`data: {"type":"content_block_stop","index":0}`,
			``,
			`event: content_block_start`,
			`data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","name":"list","input":{}}}`,
			``,
			`event: content_block_stop`,
			`data: {"type":"content_block_stop","index":1}`,
			``,
			`event: message_delta`,
			`data: {"type":"message_delta","delta":{"stop_reason":"tool_use"}}`,
			``,
		}, "\n"))
	}))
	defer server.Close()

	var startedIDs []string
	var finishedIDs []string
	client := NewAnthropic(AnthropicConfig{BaseURL: server.URL, APIKey: "k", Model: "claude-sonnet-4-6"})
	msg, err := client.StreamWithOptions(context.Background(), []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "run"}}},
	}, llm.StreamOptions{}, llm.StreamCallbacks{
		OnToolUseStart: func(id, _ string) { startedIDs = append(startedIDs, id) },
		OnToolUse:      func(c llm.Content) { finishedIDs = append(finishedIDs, c.ID) },
	})
	if err != nil {
		t.Fatalf("StreamWithOptions: %v", err)
	}
	if msg.StopReason != llm.StopToolUse {
		t.Fatalf("StopReason = %q, want tool_use", msg.StopReason)
	}
	calls := msg.ToolUses()
	if len(calls) != 2 || calls[0].ID == "" || calls[1].ID == "" || calls[0].ID == calls[1].ID {
		t.Fatalf("expected 2 distinct synthesized tool_use IDs, got %+v", calls)
	}
	if len(startedIDs) != 2 || len(finishedIDs) != 2 {
		t.Fatalf("expected start/finish callbacks for both synthesized calls: started=%v finished=%v", startedIDs, finishedIDs)
	}
}

func TestAnthropicSchemaStringSliceUnionAndUnsupportedToolResultImageMIME(t *testing.T) {
	// 1. Go 字面量 []string 联合类型应正确识别为 string，原样保留合法 format=date-time。
	normalized := normalizeAnthropicToolSchema(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"ts": map[string]any{
				"type":   []string{"string", "null"},
				"format": "date-time",
			},
		},
	})
	props := normalized["properties"].(map[string]any)
	ts := props["ts"].(map[string]any)
	if ts["format"] != "date-time" {
		t.Fatalf("[]string union type should preserve valid format=date-time natively, got %#v", ts)
	}

	// 2. tool_result 内含不支持的图片 MIME（如 image/svg+xml）时应附加文本占位说明，不静默丢弃。
	block, lifted, inlined, err := encodeAnthropicToolResult(llm.Content{
		Type:      "tool_result",
		ToolUseID: "call_1",
		Result:    "done",
		Images:    []llm.Content{{Type: "image", MediaType: "image/svg+xml", Data: "PHN2Zz48L3N2Zz4="}},
	}, "", true, 1, false)
	if err != nil {
		t.Fatalf("encodeAnthropicToolResult: %v", err)
	}
	if len(lifted) != 0 || inlined {
		t.Fatalf("unsupported MIME must not emit image block: lifted=%d inlined=%v", len(lifted), inlined)
	}
	if text, _ := block.Content.(string); !strings.Contains(text, "[unsupported image: image/svg+xml]") {
		t.Fatalf("expected unsupported image placeholder in tool_result content, got %#v", block.Content)
	}
}
