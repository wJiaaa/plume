// wire_capture_test.go 提供零网络、确定性的三厂商 HTTP Wire 请求捕获夹具
// （Anthropic Messages、OpenAI Chat Completions、OpenAI Responses），
// 并验证分段系统缓存断点、工具 Schema 规范化键序、跨厂商签名/加密思考剥离与端点级兼容隔离。
package llm_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/core/llm/anthropic"
	"plume/internal/core/llm/openai"
)

// capturedWireRequest 记录单次发往模型端点的原始 HTTP 方法、路径、请求头与解码后 JSON 请求体。
type capturedWireRequest struct {
	Method  string
	Path    string
	Headers http.Header
	RawBody []byte
	JSON    map[string]any
}

// wireCaptureServer 是可复用的本地 HTTP SSE 桩服务器，按顺序捕获所有出站请求并返回脚本化流式响应。
type wireCaptureServer struct {
	mu       sync.Mutex
	requests []capturedWireRequest
	server   *httptest.Server
}

func newWireCaptureServer(t *testing.T, responder func(idx int, req capturedWireRequest) string) *wireCaptureServer {
	t.Helper()
	w := &wireCaptureServer{}
	w.server = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
			http.Error(rw, "read failed", http.StatusBadRequest)
			return
		}
		var parsed map[string]any
		if err := json.Unmarshal(raw, &parsed); err != nil {
			t.Errorf("unmarshal request body: %v (raw=%s)", err, string(raw))
		}
		rec := capturedWireRequest{
			Method:  r.Method,
			Path:    r.URL.Path,
			Headers: r.Header.Clone(),
			RawBody: raw,
			JSON:    parsed,
		}
		w.mu.Lock()
		idx := len(w.requests)
		w.requests = append(w.requests, rec)
		w.mu.Unlock()

		rw.Header().Set("content-type", "text/event-stream")
		fmt.Fprint(rw, responder(idx, rec))
	}))
	t.Cleanup(w.server.Close)
	return w
}

func (w *wireCaptureServer) Requests() []capturedWireRequest {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]capturedWireRequest, len(w.requests))
	copy(out, w.requests)
	return out
}

func anthropicTextSSE(text string) string {
	return strings.Join([]string{
		`event: message_start`,
		`data: {"type":"message_start","message":{"usage":{"input_tokens":18,"output_tokens":1,"cache_read_input_tokens":10}}}`,
		``,
		`event: content_block_delta`,
		fmt.Sprintf(`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":%q}}`, text),
		``,
		`event: message_delta`,
		`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":4}}`,
		``,
		`event: message_stop`,
		`data: {"type":"message_stop"}`,
		``,
	}, "\n")
}

func openAIChatTextSSE(text string) string {
	return strings.Join([]string{
		fmt.Sprintf(`data: {"id":"chatcmpl-1","choices":[{"index":0,"delta":{"role":"assistant","content":%q},"finish_reason":null}]}`, text),
		``,
		`data: {"id":"chatcmpl-1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":20,"completion_tokens":5,"total_tokens":25,"prompt_tokens_details":{"cached_tokens":12}}}`,
		``,
		`data: [DONE]`,
		``,
	}, "\n")
}

func openAIResponsesTextSSE(text string) string {
	return strings.Join([]string{
		`event: response.output_text.delta`,
		fmt.Sprintf(`data: {"type":"response.output_text.delta","delta":%q}`, text),
		``,
		`event: response.completed`,
		`data: {"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":24,"output_tokens":6,"input_tokens_details":{"cached_tokens":16}}}}`,
		``,
	}, "\n")
}

func TestWireCaptureAnthropicMessages(t *testing.T) {
	capSrv := newWireCaptureServer(t, func(idx int, _ capturedWireRequest) string {
		return anthropicTextSSE(fmt.Sprintf("reply-%d", idx))
	})
	model := anthropic.NewAnthropic(anthropic.AnthropicConfig{
		BaseURL: capSrv.server.URL,
		APIKey:  "test-key",
		Model:   "claude-sonnet-test",
	})
	reply, err := model.StreamWithOptions(context.Background(), []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "inspect wire"}}},
	}, llm.StreamOptions{
		System: llm.SingleSystemSegment("charter", "kernel charter"),
		Tools: []llm.ToolDefinition{{
			Name:        "read",
			Description: "read file",
			InputSchema: map[string]any{"type": "object"},
		}},
	}, llm.StreamCallbacks{})
	if err != nil {
		t.Fatalf("Anthropic StreamWithOptions failed: %v", err)
	}
	if reply.Text() != "reply-0" || reply.StopReason != llm.StopDone {
		t.Fatalf("unexpected Anthropic reply: text=%q stop=%q", reply.Text(), reply.StopReason)
	}
	reqs := capSrv.Requests()
	if len(reqs) != 1 || reqs[0].Path != "/v1/messages" {
		t.Fatalf("unexpected Anthropic captured requests: %+v", reqs)
	}
	raw := string(reqs[0].RawBody)
	if !strings.Contains(raw, "kernel charter") || !strings.Contains(raw, `"read"`) || !strings.Contains(raw, "inspect wire") {
		t.Fatalf("captured Anthropic wire body missing expected fields: %s", raw)
	}
}

func TestWireCaptureOpenAIChat(t *testing.T) {
	capSrv := newWireCaptureServer(t, func(idx int, _ capturedWireRequest) string {
		return openAIChatTextSSE(fmt.Sprintf("chat-%d", idx))
	})
	model := openai.NewOpenAIChat(openai.OpenAIChatConfig{
		BaseURL:  capSrv.server.URL,
		APIKey:   "test-key",
		Model:    "gpt-test-chat",
		Provider: "openai",
	})
	reply, err := model.StreamWithOptions(context.Background(), []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hello chat"}}},
	}, llm.StreamOptions{
		System: llm.SingleSystemSegment("rules", "system rules"),
		Tools: []llm.ToolDefinition{{
			Name:        "grep",
			Description: "search files",
			InputSchema: map[string]any{"type": "object"},
		}},
	}, llm.StreamCallbacks{})
	if err != nil {
		t.Fatalf("OpenAI Chat StreamWithOptions failed: %v", err)
	}
	if reply.Text() != "chat-0" || reply.StopReason != llm.StopDone {
		t.Fatalf("unexpected OpenAI Chat reply: text=%q stop=%q", reply.Text(), reply.StopReason)
	}
	reqs := capSrv.Requests()
	if len(reqs) != 1 || reqs[0].Path != "/v1/chat/completions" {
		t.Fatalf("unexpected OpenAI Chat captured requests: %+v", reqs)
	}
	raw := string(reqs[0].RawBody)
	if !strings.Contains(raw, "system rules") || !strings.Contains(raw, `"grep"`) || !strings.Contains(raw, "hello chat") {
		t.Fatalf("captured OpenAI Chat wire body missing expected fields: %s", raw)
	}
}

func TestWireCaptureOpenAIResponses(t *testing.T) {
	capSrv := newWireCaptureServer(t, func(idx int, _ capturedWireRequest) string {
		return openAIResponsesTextSSE(fmt.Sprintf("resp-%d", idx))
	})
	model := openai.NewOpenAIResponses(openai.OpenAIResponsesConfig{
		BaseURL:  capSrv.server.URL,
		APIKey:   "test-key",
		Model:    "gpt-test-responses",
		Provider: "openai",
	})
	reply, err := model.StreamWithOptions(context.Background(), []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hello responses"}}},
	}, llm.StreamOptions{
		System:    llm.SingleSystemSegment("instructions", "responses instructions"),
		SessionID: "sess-wire-1",
		Tools: []llm.ToolDefinition{{
			Name:        "glob",
			Description: "find paths",
			InputSchema: map[string]any{"type": "object"},
		}},
	}, llm.StreamCallbacks{})
	if err != nil {
		t.Fatalf("OpenAI Responses StreamWithOptions failed: %v", err)
	}
	if reply.Text() != "resp-0" || reply.StopReason != llm.StopDone {
		t.Fatalf("unexpected OpenAI Responses reply: text=%q stop=%q", reply.Text(), reply.StopReason)
	}
	reqs := capSrv.Requests()
	if len(reqs) != 1 || reqs[0].Path != "/v1/responses" {
		t.Fatalf("unexpected OpenAI Responses captured requests: %+v", reqs)
	}
	raw := string(reqs[0].RawBody)
	if !strings.Contains(raw, "responses instructions") || !strings.Contains(raw, `"glob"`) || !strings.Contains(raw, "hello responses") {
		t.Fatalf("captured OpenAI Responses wire body missing expected fields: %s", raw)
	}
	if _, hasInst := reqs[0].JSON["instructions"]; hasInst {
		t.Fatalf("standard OpenAI Responses wire body should carry system prompt in developer input instead of top-level instructions: %s", raw)
	}
	inputArr, _ := reqs[0].JSON["input"].([]any)
	if len(inputArr) < 2 {
		t.Fatalf("expected developer + user items in Responses input, got: %#v", reqs[0].JSON["input"])
	}
	devItem, _ := inputArr[0].(map[string]any)
	if devItem["role"] != "developer" {
		t.Fatalf("expected input[0] role=developer, got: %#v", devItem)
	}
}

func TestWireAnthropicDualSystemBreakpointsAndForeignSignatureStrip(t *testing.T) {
	capSrv := newWireCaptureServer(t, func(_ int, _ capturedWireRequest) string {
		return anthropicTextSSE("ok")
	})
	model := anthropic.NewAnthropic(anthropic.AnthropicConfig{
		BaseURL:  capSrv.server.URL,
		APIKey:   "k",
		Model:    "claude-sonnet-4",
		Provider: "anthropic",
	})

	history := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "step 1"}}},
		// 来自 OpenAI Responses 的加密思考块与不同供应商的 Anthropic 签名，切到官方 Anthropic 时必须全部剥离。
		{
			Role:     llm.RoleAssistant,
			API:      string(llm.APIOpenAIResponses),
			Provider: "openai",
			Content: []llm.Content{
				{Type: "thinking", Thinking: "OPENAI_PRIVATE_THOUGHT", Signature: "rs_foreign_1", EncryptedContent: "enc_blob_1", ReasoningField: llm.ResponsesReasoningField},
				{Type: "tool_use", ID: "tu_1", Name: "read", Input: json.RawMessage(`{"path":"a.go"}`)},
			},
		},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", ToolUseID: "tu_1", Result: "file content"}}},
		{
			Role:     llm.RoleAssistant,
			API:      string(llm.APIAnthropicMessages),
			Provider: "thirdparty-relay",
			Content: []llm.Content{
				{Type: "thinking", Thinking: "RELAY_FOREIGN_THOUGHT", Signature: "sig_foreign_relay"},
				{Type: "text", Text: "relay reply"},
			},
		},
		{
			Role:     llm.RoleUser,
			Content:  []llm.Content{{Type: "text", Text: "step 2"}},
			Provider: "anthropic",
		},
	}

	_, err := model.StreamWithOptions(context.Background(), history, llm.StreamOptions{
		System: []llm.SystemSegment{
			{ID: "S0_charter", Text: "S0 kernel charter", CacheBreak: true},
			{ID: "S1_persona", Text: "S1 persona", CacheBreak: false},
			{ID: "S3_index", Text: "S3 knowledge index", CacheBreak: true},
		},
		Tools: []llm.ToolDefinition{{
			Name:        "read",
			Description: "read file",
			InputSchema: map[string]any{"type": "object"},
		}},
	}, llm.StreamCallbacks{})
	if err != nil {
		t.Fatalf("Anthropic StreamWithOptions failed: %v", err)
	}

	reqs := capSrv.Requests()
	if len(reqs) != 1 {
		t.Fatalf("expected 1 request, got %d", len(reqs))
	}
	raw := string(reqs[0].RawBody)
	for _, forbidden := range []string{"OPENAI_PRIVATE_THOUGHT", "enc_blob_1", "rs_foreign_1", "RELAY_FOREIGN_THOUGHT", "sig_foreign_relay"} {
		if strings.Contains(raw, forbidden) {
			t.Fatalf("foreign thinking/signature %q leaked into Anthropic wire request: %s", forbidden, raw)
		}
	}

	// 验证 Anthropic 系统段双缓存断点（S0 与 S3 挂 ephemeral，中间 S1 不挂）且全请求总断点不超过 4 处。
	sysArr, _ := reqs[0].JSON["system"].([]any)
	if len(sysArr) != 3 {
		t.Fatalf("expected 3 ordered system blocks, got %d (%#v)", len(sysArr), sysArr)
	}
	b0, _ := sysArr[0].(map[string]any)
	b1, _ := sysArr[1].(map[string]any)
	b2, _ := sysArr[2].(map[string]any)
	if b0["text"] != "S0 kernel charter" || b0["cache_control"] == nil {
		t.Fatalf("S0 block missing expected text/cache_control: %#v", b0)
	}
	if b1["text"] != "S1 persona" || b1["cache_control"] != nil {
		t.Fatalf("S1 block should not have cache_control: %#v", b1)
	}
	if b2["text"] != "S3 knowledge index" || b2["cache_control"] == nil {
		t.Fatalf("S3 block missing expected text/cache_control: %#v", b2)
	}
	if totalBreaks := strings.Count(raw, `"cache_control"`); totalBreaks != 4 {
		t.Fatalf("expected exactly 4 total cache_control breakpoints (tools + S0 + S3 + trailing msg), got %d", totalBreaks)
	}
}

func TestWireOpenAICanonicalSchemaAndForeignSignatureStrip(t *testing.T) {
	chatSrv := newWireCaptureServer(t, func(_ int, _ capturedWireRequest) string {
		return openAIChatTextSSE("ok")
	})
	respSrv := newWireCaptureServer(t, func(_ int, _ capturedWireRequest) string {
		return openAIResponsesTextSSE("ok")
	})

	chatModel := openai.NewOpenAIChat(openai.OpenAIChatConfig{
		BaseURL:  chatSrv.server.URL,
		APIKey:   "k",
		Model:    "gpt-5",
		Provider: "openai",
	})
	respModel := openai.NewOpenAIResponses(openai.OpenAIResponsesConfig{
		BaseURL:  respSrv.server.URL,
		APIKey:   "k",
		Model:    "gpt-5",
		Provider: "openai",
	})

	// 语义完全等价但嵌套 json.RawMessage 键序相反的两份工具 Schema，线协议输出必须逐字节一致。
	toolOrderA := []llm.ToolDefinition{{
		Name:        "search",
		Description: "search items",
		InputSchema: map[string]any{
			"type":       "object",
			"properties": json.RawMessage(`{"zeta":{"type":"string","description":"z"},"alpha":{"type":"integer","minimum":1}}`),
			"required":   []string{"alpha"},
		},
	}}
	toolOrderB := []llm.ToolDefinition{{
		Name:        "search",
		Description: "search items",
		InputSchema: map[string]any{
			"required": []string{"alpha"},
			"properties": map[string]any{
				"alpha": map[string]any{"minimum": 1, "type": "integer"},
				"zeta":  map[string]any{"description": "z", "type": "string"},
			},
			"type": "object",
		},
	}}

	claudeHistory := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "ask"}}},
		{
			Role:     llm.RoleAssistant,
			API:      string(llm.APIAnthropicMessages),
			Provider: "anthropic",
			Content: []llm.Content{
				{Type: "thinking", Thinking: "CLAUDE_SECRET_THINK", Signature: "ErUB_anthropic_sig"},
				{Type: "text", Text: "claude answer"},
			},
		},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "continue on openai"}}},
	}

	sysSegs := []llm.SystemSegment{
		{ID: "S0", Text: "Charter block", CacheBreak: true},
		{ID: "S1", Text: "Role block", CacheBreak: true},
	}

	for _, tools := range [][]llm.ToolDefinition{toolOrderA, toolOrderB} {
		opts := llm.StreamOptions{
			System:    sysSegs,
			SessionID: "sess-canonical-1",
			Tools:     tools,
		}
		if _, err := chatModel.StreamWithOptions(context.Background(), claudeHistory, opts, llm.StreamCallbacks{}); err != nil {
			t.Fatalf("OpenAI Chat failed: %v", err)
		}
		if _, err := respModel.StreamWithOptions(context.Background(), claudeHistory, opts, llm.StreamCallbacks{}); err != nil {
			t.Fatalf("OpenAI Responses failed: %v", err)
		}
	}

	chatReqs := chatSrv.Requests()
	respReqs := respSrv.Requests()
	if !bytes.Equal(chatReqs[0].RawBody, chatReqs[1].RawBody) {
		t.Fatalf("OpenAI Chat equivalent schemas produced different wire bytes:\nA=%s\nB=%s", chatReqs[0].RawBody, chatReqs[1].RawBody)
	}
	if !bytes.Equal(respReqs[0].RawBody, respReqs[1].RawBody) {
		t.Fatalf("OpenAI Responses equivalent schemas produced different wire bytes:\nA=%s\nB=%s", respReqs[0].RawBody, respReqs[1].RawBody)
	}

	for name, req := range map[string]capturedWireRequest{"chat": chatReqs[0], "responses": respReqs[0]} {
		raw := string(req.RawBody)
		if req.JSON["prompt_cache_key"] != "sess-canonical-1" {
			t.Fatalf("%s missing prompt_cache_key: %#v", name, req.JSON["prompt_cache_key"])
		}
		if !strings.Contains(raw, "Charter block\\n\\nRole block") {
			t.Fatalf("%s did not deterministically join SystemSegments: %s", name, raw)
		}
		for _, forbidden := range []string{"CLAUDE_SECRET_THINK", "ErUB_anthropic_sig", "reasoning_content"} {
			if strings.Contains(raw, forbidden) {
				t.Fatalf("%s leaked foreign Anthropic thinking/signature %q: %s", name, forbidden, raw)
			}
		}
	}
}

func TestWireEndpointCompatIsolationAcrossGateways(t *testing.T) {
	llm.ResetCompatForTest()
	defer llm.ResetCompatForTest()

	// 第三方兼容网关拒绝 prompt_cache_key 与 service_tier，而官方端点两者均支持。
	gatewaySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		if _, ok := payload["prompt_cache_key"]; ok {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Unknown parameter: 'prompt_cache_key'"}}`))
			return
		}
		if _, ok := payload["service_tier"]; ok {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Unknown parameter: 'service_tier'"}}`))
			return
		}
		w.Header().Set("content-type", "text/event-stream")
		fmt.Fprint(w, openAIChatTextSSE("gateway-ok"))
	}))
	defer gatewaySrv.Close()

	officialCap := newWireCaptureServer(t, func(_ int, _ capturedWireRequest) string {
		return openAIChatTextSSE("official-ok")
	})

	opts := llm.StreamOptions{
		System:      llm.SingleSystemSegment("s0", "rules"),
		SessionID:   "sess-compat-iso",
		ServiceTier: llm.ServiceTierPriority,
	}
	hist := []llm.Message{{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}}}

	// 1. 先打第三方网关（使用完全相同的 Provider="openai" 与 Model="gpt-5"），触发降级学习。
	gwModel := openai.NewOpenAIChat(openai.OpenAIChatConfig{
		BaseURL:  gatewaySrv.URL,
		APIKey:   "k",
		Model:    "gpt-5",
		Provider: "openai",
	})
	if reply, err := gwModel.StreamWithOptions(context.Background(), hist, opts, llm.StreamCallbacks{}); err != nil || reply.Text() != "gateway-ok" {
		t.Fatalf("gateway request failed: reply=%q err=%v", reply.Text(), err)
	}

	// 2. 再打官方端点（相同 Provider="openai" 与 Model="gpt-5"，不同 BaseURL）：
	// prompt_cache_key 与 service_tier 必须原样保留，绝不被第三方网关降级污染。
	offModel := openai.NewOpenAIChat(openai.OpenAIChatConfig{
		BaseURL:  officialCap.server.URL,
		APIKey:   "k",
		Model:    "gpt-5",
		Provider: "openai",
	})
	if reply, err := offModel.StreamWithOptions(context.Background(), hist, opts, llm.StreamCallbacks{}); err != nil || reply.Text() != "official-ok" {
		t.Fatalf("official request failed: reply=%q err=%v", reply.Text(), err)
	}
	offReqs := officialCap.Requests()
	if len(offReqs) != 1 {
		t.Fatalf("expected 1 official request, got %d", len(offReqs))
	}
	if offReqs[0].JSON["prompt_cache_key"] != "sess-compat-iso" {
		t.Fatalf("gateway downgrade polluted official endpoint prompt_cache_key: %#v", offReqs[0].JSON)
	}
	if offReqs[0].JSON["service_tier"] != "priority" {
		t.Fatalf("gateway downgrade polluted official endpoint service_tier: %#v", offReqs[0].JSON)
	}
}
