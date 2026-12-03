package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAnthropicCacheBreakpointsAndToolResultImages(t *testing.T) {
	var gotReq map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&gotReq); err != nil {
			t.Errorf("解码请求 JSON 失败：%v", err)
		}
		w.Header().Set("content-type", "text/event-stream")
		fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"ok\"}}\n\nevent: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n")
	}))
	defer server.Close()

	history := []Message{
		{Role: RoleUser, Content: []Content{{Type: "text", Text: "第一轮"}}},
		{Role: RoleAssistant, Content: []Content{
			{Type: "thinking", Thinking: "思考", Signature: "sig1"},
			{Type: "tool_use", ID: "t1", Name: "shot", Input: json.RawMessage(`{}`)},
			{Type: "tool_use", ID: "t2", Name: "errshot", Input: json.RawMessage(`{}`)},
		}},
		{Role: RoleUser, Content: []Content{
			{
				Type:      "tool_result",
				ToolUseID: "t1",
				Result:    "截图成功",
				Images:    []Content{{Type: "image", MediaType: "image/jpg", Data: "AAAA"}},
			},
			{
				Type:      "tool_result",
				ToolUseID: "t2",
				Result:    "",
				IsError:   true,
				Images:    []Content{{Type: "image", MediaType: "image/png", Data: "BBBB"}},
			},
		}},
	}

	model := NewAnthropic(AnthropicConfig{BaseURL: server.URL, APIKey: "k", Model: "claude-sonnet-4"})
	if _, err := model.StreamWithOptions(context.Background(), history, StreamOptions{
		System:    "系统提示词",
		SessionID: "sess-cache-1",
		Tools: []ToolDefinition{
			{Name: "a", Description: "d1", InputSchema: map[string]any{"type": "object"}},
			{Name: "b", Description: "d2", InputSchema: map[string]any{"type": "object"}},
		},
	}, StreamCallbacks{}); err != nil {
		t.Fatalf("StreamWithOptions 失败：%v", err)
	}

	// 1. 校验 4 处 cache_control 断点：system、tools 末项、最后 2 条消息末块。
	sysArr, ok := gotReq["system"].([]any)
	if !ok || len(sysArr) != 1 || sysArr[0].(map[string]any)["cache_control"] == nil {
		t.Fatalf("system 应编为带 cache_control 的块数组：%#v", gotReq["system"])
	}
	toolsArr := gotReq["tools"].([]any)
	if toolsArr[0].(map[string]any)["cache_control"] != nil || toolsArr[1].(map[string]any)["cache_control"] == nil {
		t.Fatalf("tools 应仅在末项挂 cache_control：%#v", toolsArr)
	}
	meta := gotReq["metadata"].(map[string]any)
	if meta["user_id"] != "sess-cache-1" {
		t.Fatalf("metadata.user_id 不符：%#v", meta)
	}

	msgs := gotReq["messages"].([]any)
	// msgs[1] (assistant) 末块 tool_use 与 msgs[2] (user) 末块均应挂 cache_control；msgs[0] 不挂。
	if msgs[0].(map[string]any)["content"].([]any)[0].(map[string]any)["cache_control"] != nil {
		t.Fatalf("超出 2 处消息断点限制，msgs[0] 不应挂 cache_control")
	}
	userBlocks := msgs[2].(map[string]any)["content"].([]any)
	// userBlocks 应包含：tool_result(t1 内联数组含 image/jpeg)、tool_result(t2 文本回退 Tool failed...)、提升后的独立 image(BBBB)！
	if len(userBlocks) != 3 {
		t.Fatalf("is_error 工具图片应提升为第 3 个独立 image 块，got=%d %#v", len(userBlocks), userBlocks)
	}
	tr1Parts, ok := userBlocks[0].(map[string]any)["content"].([]any)
	if !ok || len(tr1Parts) != 2 || tr1Parts[1].(map[string]any)["source"].(map[string]any)["media_type"] != "image/jpeg" {
		t.Fatalf("正常 tool_result 图片应内联编码且 image/jpg 归一化为 image/jpeg：%#v", userBlocks[0])
	}
	if userBlocks[1].(map[string]any)["content"] != "Tool failed with no output." {
		t.Fatalf("is_error 空文本 tool_result 应补齐失败提示：%#v", userBlocks[1])
	}
	if userBlocks[2].(map[string]any)["type"] != "image" || userBlocks[2].(map[string]any)["cache_control"] == nil {
		t.Fatalf("提升后的末尾 image 块应存在并携带 cache_control：%#v", userBlocks[2])
	}

	// 2. SupportsImages = false 降级文本占位。
	noImg := false
	if _, err := model.StreamWithOptions(context.Background(), history, StreamOptions{SupportsImages: &noImg}, StreamCallbacks{}); err != nil {
		t.Fatalf("禁用视觉模式请求失败：%v", err)
	}
	noImgBlocks := gotReq["messages"].([]any)[2].(map[string]any)["content"].([]any)
	if !strings.Contains(fmt.Sprint(noImgBlocks[0].(map[string]any)["content"]), visionOmittedPlaceholder) {
		t.Fatalf("SupportsImages=false 时图片应降级为占位文案：%#v", noImgBlocks[0])
	}
}

func TestOpenAIChatAndResponsesMultimodalToolResultAndStoreFalse(t *testing.T) {
	history := []Message{
		{Role: RoleAssistant, Content: []Content{{Type: "tool_use", ID: "call_img", Name: "capture", Input: json.RawMessage(`{}`)}}},
		{Role: RoleUser, Content: []Content{{
			Type:      "tool_result",
			ToolUseID: "call_img",
			Result:    "captured",
			Images:    []Content{{Type: "image", MediaType: "image/png", Data: "iVBOR"}},
		}}},
	}

	// 1. OpenAI Chat：tool 留占位 + 紧跟 user 消息附 image_url，且无正文 assistant 发 content: ""。
	var chatReq map[string]any
	chatClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		_ = json.NewDecoder(r.Body).Decode(&chatReq)
		return fakeResponse(http.StatusOK, "data: {\"choices\":[{\"delta\":{\"content\":\"done\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"), nil
	})}
	chat := NewOpenAIChat(OpenAIChatConfig{BaseURL: "https://api.example.com/v1", APIKey: "k", Model: "gpt-4o", Client: chatClient})
	if _, err := chat.StreamWithOptions(context.Background(), history, StreamOptions{SessionID: "s-chat"}, StreamCallbacks{}); err != nil {
		t.Fatalf("OpenAIChat 失败：%v", err)
	}
	chatMsgs := chatReq["messages"].([]any)
	if chatMsgs[0].(map[string]any)["content"] != "" {
		t.Fatalf("无正文带 tool_calls 的 assistant 应发空串 content，got=%#v", chatMsgs[0].(map[string]any)["content"])
	}
	if !strings.Contains(fmt.Sprint(chatMsgs[1].(map[string]any)["content"]), "[image image/png: attached in the next message]") {
		t.Fatalf("Chat tool 消息应含图片占位说明：%#v", chatMsgs[1])
	}
	if chatMsgs[2].(map[string]any)["role"] != "user" {
		t.Fatalf("Chat 含图 tool_result 后应紧跟 user 图片消息：%#v", chatMsgs)
	}

	// 2. OpenAI Responses：store=false、默认 inline 内联数组、lifted 模式紧跟 user、cached_tokens 扣除与 summary 段间换行。
	var respReq map[string]any
	respClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		_ = json.NewDecoder(r.Body).Decode(&respReq)
		sse := strings.Join([]string{
			`event: response.reasoning_summary_text.delta`,
			`data: {"type":"response.reasoning_summary_text.delta","delta":"part1"}`,
			``,
			`event: response.reasoning_summary_part.added`,
			`data: {"type":"response.reasoning_summary_part.added"}`,
			``,
			`event: response.reasoning_summary_text.delta`,
			`data: {"type":"response.reasoning_summary_text.delta","delta":"part2"}`,
			``,
			`event: response.output_text.delta`,
			`data: {"type":"response.output_text.delta","delta":"ok"}`,
			``,
			`event: response.completed`,
			`data: {"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":200,"output_tokens":30,"input_tokens_details":{"cached_tokens":150}}}}`,
			``,
		}, "\n")
		return fakeResponse(http.StatusOK, sse), nil
	})}
	resp := NewOpenAIResponses(OpenAIResponsesConfig{BaseURL: "https://api.example.com", APIKey: "k", Model: "o3", Client: respClient})
	reply, err := resp.StreamWithOptions(context.Background(), history, StreamOptions{}, StreamCallbacks{})
	if err != nil {
		t.Fatalf("OpenAIResponses inline 失败：%v", err)
	}
	if respReq["store"] != false {
		t.Fatalf("Responses 请求必须显式设置 store=false：%#v", respReq["store"])
	}
	if reply.ThinkingText() != "part1\n\npart2" {
		t.Fatalf("reasoning_summary_part.added 应在段间补换行，got=%q", reply.ThinkingText())
	}
	if reply.Usage.Input != 50 || reply.Usage.CacheRead != 150 || reply.Usage.Total != 230 {
		t.Fatalf("Responses cached_tokens 扣除归一化错误：%+v", reply.Usage)
	}
	inlineItems := respReq["input"].([]any)
	fco := inlineItems[1].(map[string]any)
	if arr, ok := fco["output"].([]any); !ok || len(arr) != 2 || arr[1].(map[string]any)["type"] != "input_image" {
		t.Fatalf("Responses 默认 inline 应编为 [input_text, input_image] 数组：%#v", fco["output"])
	}

	// lifted 模式切换验证。
	if _, err := resp.StreamWithOptions(context.Background(), history, StreamOptions{ResponsesImageMode: "lifted"}, StreamCallbacks{}); err != nil {
		t.Fatalf("OpenAIResponses lifted 失败：%v", err)
	}
	liftedItems := respReq["input"].([]any)
	if len(liftedItems) != 3 || liftedItems[2].(map[string]any)["role"] != "user" {
		t.Fatalf("Responses lifted 模式应在 function_call_output 后追加 user 消息：%#v", liftedItems)
	}
}

func TestToolUseMalformedJSONFlagAcrossThreeProtocols(t *testing.T) {
	// 1. ParseToolArguments 双重编码解包与截断判定。
	norm, bad := ParseToolArguments(`"{\"k\":\"v\"}"`)
	if bad || string(norm) != `{"k":"v"}` {
		t.Fatalf("双重编码 JSON 应正常解包：norm=%s bad=%v", norm, bad)
	}
	norm2, bad2 := ParseToolArguments(`{"path":"a.go`)
	if !bad2 || string(norm2) != `{}` {
		t.Fatalf("截断 JSON 应标记 malformed=true 且归一化 {}：norm=%s bad=%v", norm2, bad2)
	}
	if got := string(ReplayToolArguments(Content{RawInput: `{"broken`, InputMalformed: true})); got != "{}" {
		t.Fatalf("畸形 tool_use 回放必须退回 {}，got=%s", got)
	}

	// 2. Anthropic（含省略 content_block_stop 时仍补发 OnToolUse 并保留 InputMalformed）。
	antSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		fmt.Fprint(w, strings.Join([]string{
			`event: content_block_start`,
			`data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"t_trunc","name":"write"}}`,
			``,
			`event: content_block_delta`,
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"content\":\"half"}}`,
			``,
			`event: message_delta`,
			`data: {"type":"message_delta","delta":{"stop_reason":"max_tokens"}}`,
			``,
		}, "\n"))
	}))
	defer antSrv.Close()
	var antTool Content
	antReply, err := NewAnthropic(AnthropicConfig{BaseURL: antSrv.URL, APIKey: "k", Model: "m"}).StreamWithOptions(
		context.Background(), nil, StreamOptions{}, StreamCallbacks{OnToolUse: func(c Content) { antTool = c }},
	)
	if err != nil || antReply.StopReason != StopLength || !antTool.InputMalformed || antTool.RawInput != `{"content":"half` {
		t.Fatalf("Anthropic 截断 tool_use 标志或回调异常：stop=%q tool=%+v err=%v", antReply.StopReason, antTool, err)
	}

	// 3. OpenAI Chat 截断 JSON。
	chatClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return fakeResponse(http.StatusOK, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"c1\",\"function\":{\"name\":\"write\",\"arguments\":\"{\\\"x\\\":\"}}]},\"finish_reason\":\"length\"}]}\n\ndata: [DONE]\n\n"), nil
	})}
	chatReply, err := NewOpenAIChat(OpenAIChatConfig{BaseURL: "https://e", APIKey: "k", Model: "m", Client: chatClient}).Stream(context.Background(), nil, nil)
	if err != nil || len(chatReply.ToolUses()) != 1 || !chatReply.ToolUses()[0].InputMalformed {
		t.Fatalf("OpenAIChat 截断 tool_use 未标记 InputMalformed：%+v err=%v", chatReply.ToolUses(), err)
	}

	// 4. OpenAI Responses 截断 JSON。
	respClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		sse := strings.Join([]string{
			`event: response.output_item.added`,
			`data: {"type":"response.output_item.added","item":{"id":"i1","type":"function_call","call_id":"c2","name":"write"}}`,
			``,
			`event: response.function_call_arguments.delta`,
			`data: {"type":"response.function_call_arguments.delta","item_id":"i1","delta":"{\"a\":1"}`,
			``,
			`event: response.incomplete`,
			`data: {"type":"response.incomplete","response":{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"}}}`,
			``,
		}, "\n")
		return fakeResponse(http.StatusOK, sse), nil
	})}
	respReply, err := NewOpenAIResponses(OpenAIResponsesConfig{BaseURL: "https://e", APIKey: "k", Model: "m", Client: respClient}).Stream(context.Background(), nil, nil)
	if err != nil || respReply.StopReason != StopLength || len(respReply.ToolUses()) != 1 || !respReply.ToolUses()[0].InputMalformed {
		t.Fatalf("OpenAIResponses 截断 tool_use 未标记 InputMalformed：stop=%q tools=%+v err=%v", respReply.StopReason, respReply.ToolUses(), err)
	}
}

func TestFailureContextTooLongAndRetryAfterParsing(t *testing.T) {
	// 1. 413 与中英文上下文超长分类为 FailureContextTooLong（不可重试）。
	for _, tc := range []struct {
		code int
		body string
	}{
		{http.StatusRequestEntityTooLarge, `{"error":{"message":"payload too large"}}`},
		{http.StatusBadRequest, `{"error":{"message":"prompt is too long: 210000 tokens > 200000 maximum"}}`},
		{http.StatusBadRequest, `{"error":{"message":"This model's maximum context length is 128000 tokens"}}`},
		{http.StatusBadRequest, `{"error":{"message":"输入内容太长，超出上下文窗口上限"}}`},
	} {
		f := classifyHTTPFailure(tc.code, http.StatusText(tc.code), nil, tc.body)
		if !f.IsContextTooLong() || f.Kind != FailureContextTooLong || f.Retryable() {
			t.Fatalf("应归类为 FailureContextTooLong 且不可重试：body=%s got=%+v", tc.body, f)
		}
	}

	// 2. HTTP 429 与 TPM 限流负向保护，绝不误判为上下文超长。
	f429 := classifyHTTPFailure(http.StatusTooManyRequests, "429 Too Many Requests", http.Header{
		"Retry-After": []string{"480"},
	}, `{"error":{"message":"Rate limit reached: too many tokens per minute"}}`)
	if f429.IsContextTooLong() || f429.Kind != FailureUpstream || f429.RetryAfter != MaxRetryAfterWait {
		t.Fatalf("429 应归 FailureUpstream 且 Retry-After 封顶 5min，got=%+v", f429)
	}

	// 3. x-should-retry: false 忽略服务端等待头；响应体与限流重置头解析。
	now := time.Now()
	if d := parseServerRetryDelay(http.Header{"X-Should-Retry": []string{"false"}, "Retry-After": []string{"60"}}, "", now); d != 0 {
		t.Fatalf("x-should-retry=false 时应忽略延迟，got=%v", d)
	}
	if d := parseServerRetryDelay(http.Header{"Retry-After-Ms": []string{"1500"}}, "", now); d != 1500*time.Millisecond {
		t.Fatalf("retry-after-ms 解析失败：got=%v", d)
	}
	if d := parseServerRetryDelay(http.Header{
		"X-Ratelimit-Remaining-Requests": []string{"0"},
		"X-Ratelimit-Reset-Requests":     []string{"1m30s"},
	}, "", now); d != 90*time.Second {
		t.Fatalf("x-ratelimit-reset-requests 解析失败：got=%v", d)
	}
	if d := parseServerRetryDelay(nil, `{"error":{"message":"please retry in 45s"}}`, now); d != 45*time.Second {
		t.Fatalf("正文 retry in 45s 解析失败：got=%v", d)
	}

	// 4. TLS 证书错误与代理 407 归 FailureFatal 不误判网络故障。
	if f := classifyTransportError(errors.New("x509: certificate signed by unknown authority")); f.Kind != FailureFatal {
		t.Fatalf("TLS 证书错误应归 FailureFatal，got=%+v", f)
	}
	if f := classifyHTTPFailure(http.StatusProxyAuthRequired, "407 Proxy Auth", nil, "proxy auth"); f.Kind != FailureFatal {
		t.Fatalf("407 应归 FailureFatal，got=%+v", f)
	}
}

func TestDualTrackRetryInfiniteHotReloadMidStreamResetAndIdleTimeout(t *testing.T) {
	origJitter := jitterFactorFn
	jitterFactorFn = func() float64 { return 1.1 }
	defer func() { jitterFactorFn = origJitter }()

	// 1. 双轨独立计数 + fixed ±20% / linear 递增 + 流中途断连经 OnReset 恢复。
	var hits atomic.Int32
	var resets atomic.Int32
	var notices []RetryNotice
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch hits.Add(1) {
		case 1:
			return nil, errors.New("connection reset by peer") // 网络轨第 1 次
		case 2:
			return fakeResponse(http.StatusServiceUnavailable, `{"error":{"message":"overloaded"}}`), nil // 上游轨第 1 次
		case 3:
			// 半截流（吐出半截文本后无 finish_reason 也无 [DONE]）-> 上游轨第 2 次，走 OnReset 清空后重发！
			return fakeResponse(http.StatusOK, "data: {\"choices\":[{\"delta\":{\"content\":\"half\"}}]}\n\n"), nil
		case 4:
			return nil, errors.New("dial tcp timeout") // 网络轨第 2 次
		default:
			return fakeResponse(http.StatusOK, "data: {\"choices\":[{\"delta\":{\"content\":\"clean-ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"), nil
		}
	})}

	policy := RetryPolicy{
		Enabled: true,
		Network: &RetryRule{
			Retries:     RetryCount(2),
			Strategy:    RetryStrategyLinear,
			Interval:    5 * time.Second,
			MaxInterval: 30 * time.Second,
		},
		Upstream: &RetryRule{
			Retries:     RetryCount(2),
			Strategy:    RetryStrategyFixed,
			Interval:    5 * time.Second,
			MaxInterval: 30 * time.Second,
		},
		MaxServerWait: MaxRetryAfterWait,
	}

	var buf strings.Builder
	chat := NewOpenAIChat(OpenAIChatConfig{
		BaseURL: "https://api.example.com/v1",
		APIKey:  "k",
		Model:   "gpt-4o",
		Client:  client,
		Retry:   &policy,
		Sleep:   func(context.Context, time.Duration) error { return nil },
	})
	reply, err := chat.StreamWithOptions(context.Background(), nil, StreamOptions{}, StreamCallbacks{
		OnText:  func(s string) { buf.WriteString(s) },
		OnReset: func() { resets.Add(1); buf.Reset() },
		OnRetry: func(n RetryNotice) { notices = append(notices, n) },
	})
	if err != nil || reply.Text() != "clean-ok" || buf.String() != "clean-ok" || resets.Load() != 1 {
		t.Fatalf("双轨重试/流中断重置结果异常：text=%q buf=%q resets=%d err=%v", reply.Text(), buf.String(), resets.Load(), err)
	}
	if len(notices) != 4 {
		t.Fatalf("应触发 4 次双轨独立重试，got=%d %+v", len(notices), notices)
	}
	if notices[0].Track != FailureNetwork || notices[0].Delay != 5*time.Second ||
		notices[1].Track != FailureUpstream || notices[1].Delay != 5500*time.Millisecond ||
		notices[3].Track != FailureNetwork || notices[3].Attempt != 2 || notices[3].Delay != 10*time.Second {
		t.Fatalf("双轨延迟或独立计数不符合预期：%+v", notices)
	}

	// 2. 无限重试 + 在途热生效（RetryProvider）：第 3 次重试后在途关闭重试开关，第 4 次失败立刻停止。
	var enabled atomic.Bool
	enabled.Store(true)
	var hotHits atomic.Int32
	hotClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		hotHits.Add(1)
		return fakeResponse(http.StatusServiceUnavailable, `{"error":{"message":"busy"}}`), nil
	})}
	hotChat := NewOpenAIChat(OpenAIChatConfig{
		BaseURL: "https://api.example.com/v1",
		APIKey:  "k",
		Model:   "gpt-4o",
		Client:  hotClient,
		RetryProvider: func() RetryPolicy {
			return RetryPolicy{
				Enabled: enabled.Load(),
				Upstream: &RetryRule{
					Retries:  InfiniteRetries(),
					Strategy: RetryStrategyFixed,
					Interval: time.Second,
				},
			}
		},
		Sleep: func(context.Context, time.Duration) error {
			if hotHits.Load() >= 3 {
				enabled.Store(false)
			}
			return nil
		},
	})
	var infSeen bool
	_, err = hotChat.StreamWithOptions(context.Background(), nil, StreamOptions{}, StreamCallbacks{
		OnRetry: func(n RetryNotice) {
			if n.Infinite {
				infSeen = true
			}
		},
	})
	if err == nil || !infSeen || hotHits.Load() != 4 {
		t.Fatalf("无限重试在途热生效关闭异常：hits=%d infSeen=%v err=%v", hotHits.Load(), infSeen, err)
	}

	// 3. SSE 空闲超时自动断流并触发网络轨重试成功。
	var idleHits atomic.Int32
	idleClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if idleHits.Add(1) == 1 {
			pr, pw := io.Pipe()
			go func() {
				// 故意不写入也不关闭，等待 IdleTimeout 主动关闭 pr 触发断流。
				<-r.Context().Done()
				_ = pw.Close()
			}()
			return &http.Response{
				StatusCode: http.StatusOK,
				Status:     "200 OK",
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       pr,
			}, nil
		}
		return fakeResponse(http.StatusOK, "data: {\"choices\":[{\"delta\":{\"content\":\"recovered\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"), nil
	})}
	idleChat := NewOpenAIChat(OpenAIChatConfig{
		BaseURL: "https://api.example.com/v1",
		APIKey:  "k",
		Model:   "gpt-4o",
		Client:  idleClient,
		Sleep:   func(context.Context, time.Duration) error { return nil },
	})
	idleReply, err := idleChat.StreamWithOptions(context.Background(), nil, StreamOptions{
		IdleTimeout: 35 * time.Millisecond,
	}, StreamCallbacks{})
	if err != nil || idleReply.Text() != "recovered" || idleHits.Load() != 2 {
		t.Fatalf("SSE 空闲超时重连恢复失败：text=%q hits=%d err=%v", idleReply.Text(), idleHits.Load(), err)
	}
}

func TestProtocolAndClassifierEdgeRegressions(t *testing.T) {
	// 1. P1-4 回归：流异常中断（无 stopReason / 无 finish_reason+DONE）绝不可提前派发半截 OnToolUse。
	disconnSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"tool_use\",\"id\":\"t1\",\"name\":\"bash\"}}\n\n")
	}))
	defer disconnSrv.Close()
	var prematureTools int
	noRetry := RetryPolicy{Enabled: false}
	_, err := NewAnthropic(AnthropicConfig{BaseURL: disconnSrv.URL, APIKey: "k", Model: "m", Retry: &noRetry}).StreamWithOptions(
		context.Background(), nil, StreamOptions{}, StreamCallbacks{OnToolUse: func(Content) { prematureTools++ }},
	)
	if err == nil || prematureTools != 0 {
		t.Fatalf("P1-4 回归：未到终态断流不应提前派发 OnToolUse：tools=%d err=%v", prematureTools, err)
	}

	// 2. P1-5 回归：OpenAI Chat 同为 index:0 但 id 不同时不可串台合并。
	chatClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		sse := strings.Join([]string{
			`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","function":{"name":"read","arguments":"{\"p\":\"a\"}"}}]}}]}`,
			``,
			`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c2","function":{"name":"write","arguments":"{\"p\":\"b\"}"}}]},"finish_reason":"tool_calls"}]}`,
			``,
			`data: [DONE]`,
			``,
		}, "\n")
		return fakeResponse(http.StatusOK, sse), nil
	})}
	chatReply, err := NewOpenAIChat(OpenAIChatConfig{BaseURL: "https://e", APIKey: "k", Model: "m", Client: chatClient}).Stream(context.Background(), nil, nil)
	if err != nil || len(chatReply.ToolUses()) != 2 || chatReply.ToolUses()[0].Name != "read" || chatReply.ToolUses()[1].Name != "write" {
		t.Fatalf("P1-5 回归：共享 index:0 的两个不同 id 工具调用不应串台：%+v err=%v", chatReply.ToolUses(), err)
	}

	// 3. P1-6 回归：OpenAI Responses 助手历史 [text, tool_use] 编码保持块序不倒置，且 output_item.added 跳过初始 {}。
	history := []Message{
		{Role: RoleAssistant, Content: []Content{
			{Type: "text", Text: "先读文件"},
			{Type: "tool_use", ID: "c1", Name: "read", Input: json.RawMessage(`{"p":"a"}`)},
		}},
		{Role: RoleUser, Content: []Content{{Type: "tool_result", ToolUseID: "c1", Result: "ok"}}},
	}
	encoded, err := encodeOpenAIResponsesInput(history, "", true, "")
	if err != nil || len(encoded) != 3 || encoded[0]["type"] != "message" || encoded[1]["type"] != "function_call" || encoded[2]["type"] != "function_call_output" {
		t.Fatalf("P1-6 回归：Responses 助手块序不应倒置：%#v err=%v", encoded, err)
	}
	respClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		sse := strings.Join([]string{
			`event: response.output_item.added`,
			`data: {"type":"response.output_item.added","item":{"id":"i1","type":"function_call","call_id":"c1","name":"read","arguments":"{}"}}`,
			``,
			`event: response.function_call_arguments.delta`,
			`data: {"type":"response.function_call_arguments.delta","item_id":"i1","delta":"{\"p\":\"a\"}"}`,
			``,
			`event: response.completed`,
			`data: {"type":"response.completed","response":{}}`,
			``,
		}, "\n")
		return fakeResponse(http.StatusOK, sse), nil
	})}
	respReply, err := NewOpenAIResponses(OpenAIResponsesConfig{BaseURL: "https://e", APIKey: "k", Model: "m", Client: respClient}).Stream(context.Background(), nil, nil)
	if err != nil || len(respReply.ToolUses()) != 1 || respReply.ToolUses()[0].InputMalformed || string(respReply.ToolUses()[0].Input) != `{"p":"a"}` {
		t.Fatalf("P1-6 回归：初始 {} 跳过与空 status 默认 completed 失败：%+v err=%v", respReply, err)
	}

	// 4. P1-8 回归：x-should-retry:false 归 FailureFatal、Responses 终局码、"retry after 2 messages" 不误判 2min、超大数值不溢出、毫秒时间戳正确解析。
	if f := classifyHTTPFailure(http.StatusServiceUnavailable, "503", http.Header{"X-Should-Retry": []string{"false"}}, "busy"); f.Retryable() {
		t.Fatalf("P1-8 回归：x-should-retry=false 必须不可重试：%+v", f)
	}
	if f := classifyStreamEventError("insufficient_quota", "quota exceeded"); f.Retryable() {
		t.Fatalf("P1-8 回归：Responses insufficient_quota 必须不可重试：%+v", f)
	}
	if f := classifyHTTPFailure(http.StatusBadRequest, "400", nil, `{"error":{"code":"context_length_exceeded","message":"bad request"}}`); !f.IsContextTooLong() {
		t.Fatalf("P1-8 回归：error.code=context_length_exceeded 应归类上下文超长：%+v", f)
	}
	if d := parseBodyRetryDelay(`{"error":{"message":"please retry after 2 messages"}}`); d != 0 {
		t.Fatalf("P1-8 回归：'retry after 2 messages' 不应误判为 2 分钟，got=%v", d)
	}
	if d := parseServerRetryDelay(http.Header{"Retry-After-Ms": []string{"1e18"}}, "", time.Now()); d != MaxRetryAfterWait {
		t.Fatalf("P1-8 回归：超大 retry-after-ms 不应溢出变负，应封顶 5min，got=%v", d)
	}
	now := time.Now()
	msTarget := fmt.Sprintf("%d", now.Add(25*time.Second).UnixMilli())
	if d := parseRateLimitResetHeader(http.Header{
		"X-Ratelimit-Remaining": []string{"0"},
		"X-Ratelimit-Reset":     []string{msTarget},
	}, now); d < 20*time.Second || d > 30*time.Second {
		t.Fatalf("P1-8 回归：毫秒时间戳限流头解析错误，got=%v", d)
	}
}
