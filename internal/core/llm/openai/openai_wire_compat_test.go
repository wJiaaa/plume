package openai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"plume/internal/core/llm"
)

func TestOpenAIChatTokenFieldAndCacheControlAndKimiUsage(t *testing.T) {
	llm.ResetCompatForTest()
	defer llm.ResetCompatForTest()

	// 1. OpenAI 官方域名默认直接选 max_completion_tokens。
	officialEP := llm.CompatEndpoint{ProviderID: "openai", BaseURL: "https://api.openai.com/v1", WireProtocol: llm.APIOpenAIChat, ModelID: "o3"}
	if got := chatTokenFieldName(officialEP); got != chatFieldMaxCompletionTokens {
		t.Fatalf("official OpenAI host should default to max_completion_tokens, got %q", got)
	}

	// 2. 第三方中转默认 max_tokens -> 400 要求 max_completion_tokens -> 自动切换，
	//    同时为 Claude 中转模型加 cache_control 并在拒收时撤回，且识别 Kimi 顶层 cached_tokens 与粘性会话头。
	var mu sync.Mutex
	var bodies []map[string]any
	var sessionHeaders []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		attempt := len(bodies) + 1
		bodies = append(bodies, body)
		sessionHeaders = append(sessionHeaders, r.Header.Get("x-session-id")+"|"+r.Header.Get("session_id"))
		mu.Unlock()

		switch attempt {
		case 1:
			http.Error(w, `{"error":{"message":"Unsupported parameter: 'max_tokens' is not supported with this model. Use 'max_completion_tokens' instead."}}`, http.StatusBadRequest)
		case 2:
			http.Error(w, `{"error":{"message":"unknown field cache_control"}}`, http.StatusBadRequest)
		default:
			w.Header().Set("content-type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"done\"},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":100,\"completion_tokens\":20,\"cached_tokens\":60}}\n\ndata: [DONE]\n\n")
		}
	}))
	defer server.Close()

	client := NewOpenAIChat(OpenAIChatConfig{
		BaseURL:   server.URL,
		APIKey:    "k",
		Provider:  "relay",
		Model:     "claude-sonnet-4",
		MaxTokens: 4096,
		Sleep:     func(context.Context, time.Duration) error { return nil },
	})
	reply, err := client.StreamWithOptions(context.Background(), []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hello"}}},
	}, llm.StreamOptions{
		System:    llm.SingleSystemSegment("sys", "rules"),
		SessionID: "sess-chat-1",
	}, llm.StreamCallbacks{})
	if err != nil {
		t.Fatalf("StreamWithOptions failed: %v", err)
	}
	if reply.Usage.CacheRead != 60 || reply.Usage.Input != 40 || reply.Usage.Output != 20 {
		t.Fatalf("Kimi top-level cached_tokens not normalized: %+v", *reply.Usage)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 3 {
		t.Fatalf("expected 3 attempts, got %d", len(bodies))
	}
	if _, hasOld := bodies[0]["max_tokens"]; !hasOld {
		t.Fatalf("attempt 1 should send max_tokens on relay: %#v", bodies[0])
	}
	if _, hasNew := bodies[1]["max_completion_tokens"]; !hasNew {
		t.Fatalf("attempt 2 should switch to max_completion_tokens: %#v", bodies[1])
	}
	raw1, _ := json.Marshal(bodies[1]["messages"])
	raw2, _ := json.Marshal(bodies[2]["messages"])
	if !strings.Contains(string(raw1), "cache_control") || strings.Contains(string(raw2), "cache_control") {
		t.Fatalf("expected cache_control on attempt 2 and stripped on attempt 3: a2=%s a3=%s", string(raw1), string(raw2))
	}
	if sessionHeaders[0] != "sess-chat-1|sess-chat-1" {
		t.Fatalf("expected x-session-id and session_id headers, got %q", sessionHeaders[0])
	}
}

func TestOpenAIResponsesAutoCompatAxesAndBackfill(t *testing.T) {
	llm.ResetCompatForTest()
	defer llm.ResetCompatForTest()

	var mu sync.Mutex
	var bodies []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		attempt := len(bodies) + 1
		bodies = append(bodies, body)
		mu.Unlock()

		switch attempt {
		case 1:
			http.Error(w, `{"error":{"message":"role 'developer' is not supported"}}`, http.StatusBadRequest)
		case 2:
			http.Error(w, `{"error":{"message":"messages[2]: tool content: part type \"input_image\" is not supported"}}`, http.StatusBadRequest)
		case 3:
			http.Error(w, `{"error":{"message":"an assistant message with 'tool_calls' must be followed by tool messages responding to each 'tool_call_id'. The following tool_call_ids did not have response messages: call_1"}}`, http.StatusBadRequest)
		default:
			w.Header().Set("content-type", "text/event-stream")
			// 模拟有损中转跳过 output_text.delta 与 function_call.added，使用 OpenResponses 推理事件名并在 response.completed 回填。
			_, _ = fmt.Fprint(w, "event: response.reasoning.delta\ndata: {\"type\":\"response.reasoning.delta\",\"item_id\":\"rs_1\",\"output_index\":0,\"delta\":\"thinking\"}\n\n")
			_, _ = fmt.Fprint(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"content\":[{\"type\":\"output_text\",\"text\":\"backfilled text\"}]}],\"usage\":{\"input_tokens\":50,\"output_tokens\":10}}}\n\n")
		}
	}))
	defer server.Close()

	client := NewOpenAIResponses(OpenAIResponsesConfig{
		BaseURL:  server.URL,
		APIKey:   "k",
		Provider: "relay",
		Model:    "compat-model",
		Sleep:    func(context.Context, time.Duration) error { return nil },
	})
	history := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "run two tools"}}},
		{Role: llm.RoleAssistant, Content: []llm.Content{
			{Type: "tool_use", ID: "call_1", Name: "t1", Input: json.RawMessage(`{}`)},
			{Type: "tool_use", ID: "call_2", Name: "t2", Input: json.RawMessage(`{}`)},
		}},
		{Role: llm.RoleUser, Content: []llm.Content{
			{Type: "tool_result", ToolUseID: "call_1", Result: "r1", Images: []llm.Content{{Type: "image", MediaType: "image/png", Data: "AAAA"}}},
			{Type: "tool_result", ToolUseID: "call_2", Result: "r2"},
		}},
	}

	reply, err := client.StreamWithOptions(context.Background(), history, llm.StreamOptions{
		System: llm.SingleSystemSegment("sys", "system rules"),
	}, llm.StreamCallbacks{})
	if err != nil {
		t.Fatalf("StreamWithOptions failed: %v", err)
	}
	if reply.ThinkingText() != "thinking" || reply.Text() != "backfilled text" {
		t.Fatalf("unexpected reply after OpenResponses delta & backfill: think=%q text=%q", reply.ThinkingText(), reply.Text())
	}

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 4 {
		t.Fatalf("expected 4 attempts across 3 compat axes, got %d", len(bodies))
	}
	// Attempt 4 应已同时应用：顶层 instructions + lifted 图片 user 消息 + interleaved 成对排列。
	final := bodies[3]
	if final["instructions"] != "system rules" {
		t.Fatalf("attempt 4 should fallback to top-level instructions, got %#v", final["instructions"])
	}
	items, _ := final["input"].([]any)
	// 期望顺序：user -> call_1 -> output_1 -> call_2 -> output_2 -> lifted user(image)
	var seq []string
	for _, raw := range items {
		m := raw.(map[string]any)
		tag, _ := m["type"].(string)
		if tag == "function_call" || tag == "function_call_output" {
			tag += ":" + fmt.Sprint(m["call_id"])
		} else if tag == "message" {
			tag += ":" + fmt.Sprint(m["role"])
		}
		seq = append(seq, tag)
	}
	wantSeq := "message:user|function_call:call_1|function_call_output:call_1|function_call:call_2|function_call_output:call_2|message:user"
	if strings.Join(seq, "|") != wantSeq {
		t.Fatalf("unexpected final Responses input sequence:\ngot:  %s\nwant: %s", strings.Join(seq, "|"), wantSeq)
	}
}

func TestOpenAIResponsesDeepSeekLeadingReasoningAndTrailingAssistantGuard(t *testing.T) {
	llm.ResetCompatForTest()
	defer llm.ResetCompatForTest()

	ep := llm.CompatEndpoint{
		ProviderID:   "deepseek",
		BaseURL:      "https://api.deepseek.com/v1",
		WireProtocol: llm.APIOpenAIResponses,
		ModelID:      "deepseek-reasoner",
	}
	history := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "answer without reasoning"}}},
	}
	payload, _, _, err := buildResponsesPayload(ep, "", 4096, history, llm.StreamOptions{}, nil)
	if err != nil {
		t.Fatalf("buildResponsesPayload: %v", err)
	}
	items := payload["input"].([]map[string]any)
	if len(items) != 4 {
		t.Fatalf("expected user + synthetic reasoning + assistant + trailing user (4 items), got %d: %#v", len(items), items)
	}
	if items[1]["type"] != "reasoning" {
		t.Fatalf("expected synthetic leading reasoning before assistant turn, got %#v", items[1])
	}
	if items[3]["type"] != "message" || items[3]["role"] != llm.RoleUser {
		t.Fatalf("expected defensive trailing user message for DeepSeek Responses, got %#v", items[3])
	}
}

func TestOpenAIChatFinishReasonDeepSeekTokensAndMultiShapeDelta(t *testing.T) {
	llm.ResetCompatForTest()
	defer llm.ResetCompatForTest()

	// 1. 校验 finish_reason 映射（含 tool_calls+stop、大小写、内容策略、可重试资源不足、上下文超长）。
	if stop, err := mapChatFinishReason("stop", true); err != nil || stop != llm.StopToolUse {
		t.Fatalf("stop with tools = (%q, %v), want StopToolUse", stop, err)
	}
	if stop, err := mapChatFinishReason("MAX_TOKENS", false); err != nil || stop != llm.StopLength {
		t.Fatalf("MAX_TOKENS = (%q, %v), want StopLength", stop, err)
	}
	if _, err := mapChatFinishReason("SAFETY", false); err == nil {
		t.Fatal("SAFETY should fail")
	}
	if _, err := mapChatFinishReason("model_context_window_exceeded", false); err == nil {
		t.Fatal("model_context_window_exceeded should fail")
	}

	// 2. 流式端到端验证：DeepSeek 跨片特殊 token 剥离、数组 content、对象 arguments 合并、重发完整 JSON 去重、choices[0].usage 与 Mistral/LiteLLM 别名。
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		_, _ = fmt.Fprint(w, strings.Join([]string{
			`data: {"choices":[{"delta":{"content":[{"type":"thinking","thinking":[{"type":"text","text":"step1"}]},{"type":"text","text":"hi <｜tool"}]}}]}`,
			``,
			`data: {"choices":[{"delta":{"content":"▁calls▁begin｜> world","tool_calls":[{"index":0,"id":"c1","function":{"name":"read","arguments":{"path":"a.go"}}}]}}]}`,
			``,
			`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":{"limit":10}}}]},"finish_reason":"stop","usage":{"prompt_tokens":100,"completion_tokens":20,"prompt_token_details":{"cached_tokens":50},"cache_creation_input_tokens":10}}]}`,
			``,
			`data: [DONE]`,
			``,
		}, "\n"))
	}))
	defer server.Close()

	client := NewOpenAIChat(OpenAIChatConfig{BaseURL: server.URL, APIKey: "k", Model: "m1"})
	reply, err := client.StreamWithOptions(context.Background(), []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "go"}}},
	}, llm.StreamOptions{}, llm.StreamCallbacks{})
	if err != nil {
		t.Fatalf("StreamWithOptions failed: %v", err)
	}
	if reply.StopReason != llm.StopToolUse {
		t.Fatalf("stop with tool_calls should yield StopToolUse, got %q", reply.StopReason)
	}
	if reply.ThinkingText() != "step1" || reply.Text() != "hi world" {
		t.Fatalf("unexpected think=%q text=%q", reply.ThinkingText(), reply.Text())
	}
	tools := reply.ToolUses()
	if len(tools) != 1 || !strings.Contains(string(tools[0].Input), `"path":"a.go"`) || !strings.Contains(string(tools[0].Input), `"limit":10`) {
		t.Fatalf("merged object tool arguments mismatch: %+v", tools)
	}
	if reply.Usage.CacheRead != 50 || reply.Usage.CacheWrite != 10 || reply.Usage.Input != 40 {
		t.Fatalf("choices[0].usage + Mistral/LiteLLM aliases mismatch: %+v", *reply.Usage)
	}
}

func TestOpenAIResponsesStrictFalseReasoningHomeAndPhase(t *testing.T) {
	llm.ResetCompatForTest()
	defer llm.ResetCompatForTest()

	// 1. Responses 工具声明必须带 strict: false 且提升本地 $ref。
	wireTools := buildResponsesToolsPayload([]llm.ToolDefinition{{
		Name: "t",
		InputSchema: map[string]any{
			"type":        "object",
			"definitions": map[string]any{"Item": map[string]any{"type": "string"}},
			"properties":  map[string]any{"x": map[string]any{"$ref": "#/definitions/Item"}},
		},
	}}, false, nil)
	if len(wireTools) != 1 || wireTools[0]["strict"] != false {
		t.Fatalf("Responses tool must set strict:false: %#v", wireTools)
	}
	params := wireTools[0]["parameters"].(map[string]any)
	if _, ok := params["$defs"].(map[string]any); !ok {
		t.Fatalf("Responses tool schema should hoist local refs: %#v", params)
	}

	// 2. 推理回放模型隔离、空壳 ID 拦截、handled 与 replay 档区分、aborted 末尾未完成推理跳过。
	hist := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "q1"}}},
		{
			Role: llm.RoleAssistant, API: string(llm.APIOpenAIResponses), Provider: "p1", Model: "model-a", StopReason: llm.StopAborted,
			Content: []llm.Content{
				{Type: "thinking", Thinking: "completed thought", Signature: "rs_ok", EncryptedContent: "enc1"},
				{Type: "thinking", Thinking: "no handle thought"},
				{Type: "thinking", Signature: "rs_empty_shell"},
				{Type: "text", Text: "interim", Phase: "commentary"},
				{Type: "thinking", Thinking: "aborted tail", Signature: "rs_tail"},
			},
		},
	}
	// 同模型 + replay 档：保留 rs_ok 与无句柄块，拦截 rs_empty_shell 与 aborted 末尾 rs_tail，保留 phase=commentary。
	itemsReplay, _, err := encodeOpenAIResponsesInputCompat(hist, responsesInputEncodeOpts{
		curProvider: "p1", curModel: "model-a", replay: llm.ReasoningReplayAll, toolPairing: responsesPairingGrouped,
	})
	if err != nil {
		t.Fatalf("encode replay: %v", err)
	}
	rawReplay, _ := json.Marshal(itemsReplay)
	if !strings.Contains(string(rawReplay), "rs_ok") ||
		!strings.Contains(string(rawReplay), "no handle thought") ||
		strings.Contains(string(rawReplay), "rs_empty_shell") ||
		strings.Contains(string(rawReplay), "rs_tail") ||
		!strings.Contains(string(rawReplay), `"phase":"commentary"`) {
		t.Fatalf("unexpected replay encoding: %s", string(rawReplay))
	}

	// 同模型 + handled 档：跳过无句柄块，仅留带句柄 rs_ok。
	itemsHandled, _, _ := encodeOpenAIResponsesInputCompat(hist, responsesInputEncodeOpts{
		curProvider: "p1", curModel: "model-a", replay: llm.ReasoningReplayHandled, toolPairing: responsesPairingGrouped,
	})
	rawHandled, _ := json.Marshal(itemsHandled)
	if !strings.Contains(string(rawHandled), "rs_ok") || strings.Contains(string(rawHandled), "no handle thought") {
		t.Fatalf("handled mode must skip handle-less reasoning: %s", string(rawHandled))
	}

	// 同供应商不同模型：严格隔离，不回放旧模型任何推理块。
	itemsOtherModel, _, _ := encodeOpenAIResponsesInputCompat(hist, responsesInputEncodeOpts{
		curProvider: "p1", curModel: "model-b", replay: llm.ReasoningReplayAll, toolPairing: responsesPairingGrouped,
	})
	rawOther, _ := json.Marshal(itemsOtherModel)
	if strings.Contains(string(rawOther), `"type":"reasoning"`) {
		t.Fatalf("different model under same provider must not receive foreign reasoning: %s", string(rawOther))
	}

	// 3. 流式解析：phase 捕获 + 省略 item_id 时按 output_index 槽位接住参数增量。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		_, _ = fmt.Fprint(w, strings.Join([]string{
			`event: response.output_item.added`,
			`data: {"type":"response.output_item.added","output_index":0,"item":{"id":"msg_1","type":"message","phase":"final_answer"}}`,
			``,
			`event: response.output_text.delta`,
			`data: {"type":"response.output_text.delta","output_index":0,"delta":"done"}`,
			``,
			`event: response.output_item.added`,
			`data: {"type":"response.output_item.added","output_index":1,"item":{"id":"fc_1","call_id":"call_9","type":"function_call","name":"run"}}`,
			``,
			`event: response.function_call_arguments.delta`,
			`data: {"type":"response.function_call_arguments.delta","output_index":1,"delta":"{\"k\":\"v\"}"}`,
			``,
			`event: response.completed`,
			`data: {"type":"response.completed","response":{"status":"completed"}}`,
			``,
		}, "\n"))
	}))
	defer srv.Close()

	respClient := NewOpenAIResponses(OpenAIResponsesConfig{BaseURL: srv.URL, APIKey: "k", Model: "gpt-6.2"})
	outMsg, err := respClient.StreamWithOptions(context.Background(), []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "go"}}},
	}, llm.StreamOptions{}, llm.StreamCallbacks{})
	if err != nil {
		t.Fatalf("StreamWithOptions: %v", err)
	}
	if len(outMsg.Content) < 2 || outMsg.Content[0].Phase != "final_answer" {
		t.Fatalf("expected phase=final_answer preserved on text block: %+v", outMsg.Content)
	}
	if calls := outMsg.ToolUses(); len(calls) != 1 || string(calls[0].Input) != `{"k":"v"}` {
		t.Fatalf("expected output_index fallback to capture tool arguments: %+v", calls)
	}
}

func TestOpenAIChatFinishReasonGracePeriodAndPreFinishTimeout(t *testing.T) {
	llm.ResetCompatForTest()
	defer llm.ResetCompatForTest()

	origGrace := chatFinishGrace
	chatFinishGrace = 40 * time.Millisecond
	t.Cleanup(func() { chatFinishGrace = origGrace })

	// 1. 收到 finish_reason 后代理再发一条 usage chunk 然后挂住不发 [DONE]/EOF：宽限期满后应正常成功收尾并保留 usage。
	var attempts sync.Mutex
	reqCount := 0
	graceSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Lock()
		reqCount++
		attempts.Unlock()
		flusher, _ := w.(http.Flusher)
		w.Header().Set("content-type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"done\"},\"finish_reason\":\"stop\"}]}\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		_, _ = fmt.Fprint(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":12,\"completion_tokens\":7}}\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		// 挂住直到客户端在宽限期满后主动断开。
		<-r.Context().Done()
	}))
	defer graceSrv.Close()

	client := NewOpenAIChat(OpenAIChatConfig{
		BaseURL: graceSrv.URL,
		APIKey:  "k",
		Model:   "gpt-4o",
		Sleep:   func(context.Context, time.Duration) error { return nil },
	})
	msg, err := client.StreamWithOptions(context.Background(), []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}},
	}, llm.StreamOptions{IdleTimeout: 5 * time.Second}, llm.StreamCallbacks{})
	if err != nil {
		t.Fatalf("expected post-finish_reason grace to settle cleanly, got %v", err)
	}
	if msg.StopReason != llm.StopDone || msg.Text() != "done" || msg.Usage.Input != 12 || msg.Usage.Output != 7 {
		t.Fatalf("unexpected reply after finish grace: stop=%q text=%q usage=%+v", msg.StopReason, msg.Text(), msg.Usage)
	}
	attempts.Lock()
	gotCount := reqCount
	attempts.Unlock()
	if gotCount != 1 {
		t.Fatalf("post-finish grace must not trigger retry, got %d requests", gotCount)
	}

	// 2. 尚未收到 finish_reason 时挂住：仍必须触发空闲超时故障。
	hangSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher, _ := w.(http.Flusher)
		w.Header().Set("content-type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"half\"}}]}\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		<-r.Context().Done()
	}))
	defer hangSrv.Close()

	noRetry := llm.NoRetryPolicy()
	hangClient := NewOpenAIChat(OpenAIChatConfig{
		BaseURL: hangSrv.URL,
		APIKey:  "k",
		Model:   "gpt-4o",
		Retry:   &noRetry,
	})
	_, hangErr := hangClient.StreamWithOptions(context.Background(), []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}},
	}, llm.StreamOptions{IdleTimeout: 40 * time.Millisecond}, llm.StreamCallbacks{})
	if !llm.IsStreamIdleTimeout(hangErr) {
		t.Fatalf("stall before finish_reason must fail with stream idle timeout, got %v", hangErr)
	}
}

func TestOpenAIChatEmptyAssistantPruningAndResponsesTrailingAssistantGuard(t *testing.T) {
	// 1. Chat：纯思考助手轮及其紧随的 synthetic 提示一起裁剪，保留正常用户消息。
	chatHist := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "q1"}}},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "thinking", Thinking: "only thought"}}},
		{Role: llm.RoleUser, Synthetic: true, Content: []llm.Content{{Type: "text", Text: "please continue"}}},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "   "}}},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "q2"}}},
	}
	chatMsgs, err := encodeOpenAIChatMessagesCompat("", chatHist, "", true, "openai", llm.ReasoningReplayAll, false, nil)
	if err != nil {
		t.Fatalf("encodeOpenAIChatMessagesCompat: %v", err)
	}
	rawChat, _ := json.Marshal(chatMsgs)
	if strings.Contains(string(rawChat), "please continue") || strings.Contains(string(rawChat), `"role":"assistant"`) {
		t.Fatalf("thinking-only assistant and following synthetic nudge must be pruned: %s", string(rawChat))
	}
	if !strings.Contains(string(rawChat), "q1") || !strings.Contains(string(rawChat), "q2") {
		t.Fatalf("real user turns must be preserved: %s", string(rawChat))
	}

	// 2. Responses：无论是否 DeepSeek（leadingReasoning=false），末尾助手消息都无条件补引导 user 项。
	respHist := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "start"}}},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "draft"}}},
	}
	respItems, _, err := encodeOpenAIResponsesInputCompat(respHist, responsesInputEncodeOpts{
		curProvider:      "openai",
		curModel:         "gpt-6.2",
		replay:           llm.ReasoningReplayAll,
		toolPairing:      responsesPairingGrouped,
		leadingReasoning: false,
	})
	if err != nil {
		t.Fatalf("encodeOpenAIResponsesInputCompat: %v", err)
	}
	if len(respItems) == 0 {
		t.Fatal("expected non-empty Responses input")
	}
	last := respItems[len(respItems)-1]
	if last["type"] != "message" || last["role"] != llm.RoleUser {
		t.Fatalf("trailing assistant message must append synthetic user continue item unconditionally: %+v", respItems)
	}
}

func TestOpenAIChatHeartbeatCodesReasoningRepeatsAndUsageEarlyStop(t *testing.T) {
	llm.ResetCompatForTest()
	defer llm.ResetCompatForTest()

	// 1. 心跳码 / 非 HTTP 范围状态码（1 / 10000 / "SUCCESS_CODE"）不得误判为流错；HTTP 400-599 仍判定为流错。
	for _, benign := range []string{
		`{"code":10000,"msg":"ok"}`,
		`{"code":1,"message":"heartbeat"}`,
		`{"code":"SUCCESS_CODE","msg":"ping"}`,
	} {
		if _, _, isErr := extractChatStreamError([]byte(benign), "", false); isErr {
			t.Fatalf("benign status frame %s must not be classified as stream error", benign)
		}
	}
	for _, bad := range []string{
		`{"code":429,"message":"rate limited"}`,
		`{"code":"502","msg":"bad gateway"}`,
	} {
		if _, _, isErr := extractChatStreamError([]byte(bad), "", false); !isErr {
			t.Fatalf("HTTP-range error frame %s must be classified as stream error", bad)
		}
	}

	// 2. 正常增量推理里连续同长重复片（"\n"+"\n"、"1"+"1"）不得被吞掉，而快照式重发仍去重。
	incSnap := false
	var incBuf strings.Builder
	for _, chunk := range []string{"\n", "\n", "1", "1"} {
		incBuf.WriteString(dedupChatReasoningDelta(incBuf.String(), chunk, false, &incSnap))
	}
	if incBuf.String() != "\n\n11" || incSnap {
		t.Fatalf("incremental repeated reasoning chunks corrupted: got %q snapshot=%v", incBuf.String(), incSnap)
	}
	snapMode := false
	var snapBuf strings.Builder
	for _, chunk := range []string{"step 1", "step 1 and 2", "step 1 and 2"} {
		snapBuf.WriteString(dedupChatReasoningDelta(snapBuf.String(), chunk, false, &snapMode))
	}
	if snapBuf.String() != "step 1 and 2" || !snapMode {
		t.Fatalf("snapshot reasoning chunks not deduplicated: got %q snapshot=%v", snapBuf.String(), snapMode)
	}

	// 3. 收到 finish_reason 且再收到纯 usage 尾帧时应立即停读（无需等 2s 宽限期），无 usage 挂起时再走短宽限期。
	origGrace := chatFinishGrace
	chatFinishGrace = 3 * time.Second
	t.Cleanup(func() { chatFinishGrace = origGrace })

	earlySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher, _ := w.(http.Flusher)
		w.Header().Set("content-type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"fast\"},\"finish_reason\":\"stop\"}]}\n\n")
		_, _ = fmt.Fprint(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":9,\"completion_tokens\":4}}\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		<-r.Context().Done()
	}))
	defer earlySrv.Close()

	start := time.Now()
	earlyClient := NewOpenAIChat(OpenAIChatConfig{BaseURL: earlySrv.URL, APIKey: "k", Model: "gpt-4o"})
	earlyMsg, err := earlyClient.StreamWithOptions(context.Background(), []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}},
	}, llm.StreamOptions{IdleTimeout: 5 * time.Second}, llm.StreamCallbacks{})
	if err != nil {
		t.Fatalf("early stop on trailing usage failed: %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("trailing usage after finish_reason waited %v instead of stopping immediately", time.Since(start))
	}
	if earlyMsg.Text() != "fast" || earlyMsg.Usage.Input != 9 || earlyMsg.Usage.Output != 4 {
		t.Fatalf("unexpected early-stop reply: text=%q usage=%+v", earlyMsg.Text(), earlyMsg.Usage)
	}

	// 无 usage 尾帧直接挂住时，宽限期生效正常收尾。
	chatFinishGrace = 40 * time.Millisecond
	noUsageSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher, _ := w.(http.Flusher)
		w.Header().Set("content-type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"grace\"},\"finish_reason\":\"stop\"}]}\n\n")
		if flusher != nil {
			flusher.Flush()
		}
		<-r.Context().Done()
	}))
	defer noUsageSrv.Close()

	noUsageClient := NewOpenAIChat(OpenAIChatConfig{BaseURL: noUsageSrv.URL, APIKey: "k", Model: "gpt-4o"})
	noUsageMsg, err := noUsageClient.StreamWithOptions(context.Background(), []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}},
	}, llm.StreamOptions{IdleTimeout: 5 * time.Second}, llm.StreamCallbacks{})
	if err != nil || noUsageMsg.StopReason != llm.StopDone || noUsageMsg.Text() != "grace" {
		t.Fatalf("no-usage post-finish grace failed: msg=%+v err=%v", noUsageMsg, err)
	}
}

func TestOpenAIResponsesMultiMessagePhasesLossyBackfillAndUnsupportedAfterReasoning(t *testing.T) {
	// 1. 多条 message 各自保留独立 phase，且有损流里第 2 条仅在 completed 出现时也能按项回填且不重复第 1 条。
	multiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		_, _ = fmt.Fprint(w, strings.Join([]string{
			`event: response.output_item.added`,
			`data: {"type":"response.output_item.added","output_index":0,"item":{"id":"msg_1","type":"message","phase":"commentary"}}`,
			``,
			`event: response.output_text.delta`,
			`data: {"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"delta":"working..."}`,
			``,
			`event: response.completed`,
			`data: {"type":"response.completed","response":{"status":"completed","output":[{"id":"msg_1","type":"message","phase":"commentary","content":[{"type":"output_text","text":"working..."}]},{"id":"msg_2","type":"message","phase":"final_answer","content":[{"type":"output_text","text":"all done"}]}]}}`,
			``,
		}, "\n"))
	}))
	defer multiSrv.Close()

	var streamed []string
	client := NewOpenAIResponses(OpenAIResponsesConfig{BaseURL: multiSrv.URL, APIKey: "k", Model: "gpt-6.2"})
	msg, err := client.StreamWithOptions(context.Background(), []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "go"}}},
	}, llm.StreamOptions{}, llm.StreamCallbacks{
		OnText: func(s string) { streamed = append(streamed, s) },
	})
	if err != nil {
		t.Fatalf("multi-message stream failed: %v", err)
	}
	if len(msg.Content) != 2 ||
		msg.Content[0].Text != "working..." || msg.Content[0].Phase != "commentary" ||
		msg.Content[1].Text != "all done" || msg.Content[1].Phase != "final_answer" {
		t.Fatalf("expected 2 distinct phased text blocks without duplication, got %+v", msg.Content)
	}
	if strings.Join(streamed, "|") != "working...|all done" {
		t.Fatalf("unexpected OnText stream callbacks: %v", streamed)
	}

	// 2. 推理模型先输出 reasoning 再输出不支持的内置工具项（image_generation_call）且无正文：必须返回 FailureFatal。
	unsupSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		_, _ = fmt.Fprint(w, strings.Join([]string{
			`event: response.output_item.added`,
			`data: {"type":"response.output_item.added","output_index":0,"item":{"id":"rs_1","type":"reasoning"}}`,
			``,
			`event: response.reasoning_summary_text.delta`,
			`data: {"type":"response.reasoning_summary_text.delta","item_id":"rs_1","output_index":0,"delta":"let me draw"}`,
			``,
			`event: response.output_item.added`,
			`data: {"type":"response.output_item.added","output_index":1,"item":{"id":"ig_1","type":"image_generation_call"}}`,
			``,
			`event: response.completed`,
			`data: {"type":"response.completed","response":{"status":"completed"}}`,
			``,
		}, "\n"))
	}))
	defer unsupSrv.Close()

	noRetry := llm.NoRetryPolicy()
	unsupClient := NewOpenAIResponses(OpenAIResponsesConfig{BaseURL: unsupSrv.URL, APIKey: "k", Model: "gpt-6.2", Retry: &noRetry})
	_, unsupErr := unsupClient.StreamWithOptions(context.Background(), []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "draw a cat"}}},
	}, llm.StreamOptions{}, llm.StreamCallbacks{})
	var fail llm.Failure
	if unsupErr == nil || !errors.As(unsupErr, &fail) || fail.Kind != llm.FailureFatal || !strings.Contains(fail.Detail, "image_generation_call") {
		t.Fatalf("unsupported output item after reasoning must fail as FailureFatal, got %v", unsupErr)
	}
}
