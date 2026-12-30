package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"plume/internal/core/llm"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAnthropicStream(t *testing.T) {
	var got anthropicRequest
	var gotPath, gotAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("x-api-key")
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("请求体不是 JSON：%v", err)
		}
		w.Header().Set("content-type", "text/event-stream")
		fmt.Fprint(w, strings.Join([]string{
			`event: message_start`,
			`data: {"type":"message_start","message":{"usage":{"input_tokens":12,"output_tokens":1}}}`,
			``,
			`event: content_block_delta`,
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"你好"}}`,
			``,
			`event: ping`,
			`data: {"type":"ping"}`,
			``,
			`event: content_block_delta`,
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"，世界"}}`,
			``,
			`event: message_delta`,
			`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`,
			``,
			`event: message_stop`,
			`data: {"type":"message_stop"}`,
			``,
		}, "\n"))
	}))
	defer server.Close()

	model := NewAnthropic(AnthropicConfig{BaseURL: server.URL + "/v1/", APIKey: "token", Model: "test-model"})
	history := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "第一句"}}},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: ""}}, StopReason: llm.StopAborted},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "第二句"}}},
	}
	var deltas []string
	reply, err := model.Stream(context.Background(), history, func(text string) { deltas = append(deltas, text) })
	if err != nil {
		t.Fatal(err)
	}

	if gotPath != "/v1/messages" {
		t.Errorf("请求路径 %q，应避开 /v1 重复", gotPath)
	}
	if gotAuth != "token" {
		t.Errorf("x-api-key 是 %q", gotAuth)
	}
	if !got.Stream || got.Model != "test-model" || len(got.Messages) != 1 ||
		got.Messages[0].Role != llm.RoleUser || len(got.Messages[0].Content) != 2 ||
		got.Messages[0].Content[0].Text != "第一句" || got.Messages[0].Content[1].Text != "第二句" {
		t.Errorf("请求体 %+v，空回复应被跳过且相邻用户消息应合并", got)
	}
	if strings.Join(deltas, "|") != "你好|，世界" {
		t.Errorf("增量 %q", deltas)
	}
	if reply.Text() != "你好，世界" || reply.StopReason != llm.StopDone {
		t.Errorf("回复 %q，结束原因 %q", reply.Text(), reply.StopReason)
	}
	if reply.Usage.Input != 12 || reply.Usage.Output != 5 || reply.Usage.Total != 17 {
		t.Errorf("用量 %+v", *reply.Usage)
	}
	if reply.StartedAt == 0 || reply.FirstWordAt == 0 || reply.FinishedAt == 0 {
		t.Errorf("应记录计时元数据：%+v", reply)
	}
}

func TestAnthropicThinkingAndImages(t *testing.T) {
	mediaDir := llm.MediaRoot(t.TempDir())
	imgBytes := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a}
	if err := os.MkdirAll(llm.MediaBlobsDir(mediaDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(llm.MediaBlobsDir(mediaDir), "shot.png"), imgBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	var got anthropicRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("解码请求失败：%v", err)
		}
		w.Header().Set("content-type", "text/event-stream")
		fmt.Fprint(w, strings.Join([]string{
			`event: content_block_delta`,
			`data: {"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"先分析"}}`,
			``,
			`event: content_block_delta`,
			`data: {"type":"content_block_delta","delta":{"type":"signature_delta","signature":"sig-1"}}`,
			``,
			`event: content_block_delta`,
			`data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"结论"}}`,
			``,
			`event: message_delta`,
			`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"}}`,
			``,
		}, "\n"))
	}))
	defer server.Close()

	model := NewAnthropic(AnthropicConfig{BaseURL: server.URL, APIKey: "k", Model: "m"})
	history := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{
			{Type: "image", MediaType: "image/png", Path: "shot.png", Name: "shot.png"},
			{Type: "text", Text: "看图说话"},
		}},
	}
	var gotThink, gotText string
	reply, err := model.StreamWithOptions(context.Background(), history, llm.StreamOptions{
		Thinking: llm.ThinkingMedium,
		MediaDir: mediaDir,
	}, llm.StreamCallbacks{
		OnThinking: func(s string) { gotThink += s },
		OnText:     func(s string) { gotText += s },
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Thinking == nil || got.Thinking.BudgetTokens != llm.ThinkingMedium.BudgetTokens() || got.MaxTokens <= got.Thinking.BudgetTokens {
		t.Fatalf("thinking 请求配置异常：thinking=%+v maxTokens=%d", got.Thinking, got.MaxTokens)
	}
	if len(got.Messages) != 1 || len(got.Messages[0].Content) != 2 || got.Messages[0].Content[0].Type != "image" || got.Messages[0].Content[0].Source == nil {
		t.Fatalf("图片块未正确编码：%+v", got.Messages)
	}
	if gotThink != "先分析" || gotText != "结论" {
		t.Fatalf("回调结果异常：think=%q text=%q", gotThink, gotText)
	}
	if reply.ThinkingText() != "先分析" || reply.Text() != "结论" {
		t.Fatalf("回复内容异常：%+v", reply.Content)
	}
}

func TestAnthropicRetryableAndFatal(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if n <= 2 {
			w.Header().Set("Retry-After", "2")
			http.Error(w, `{"error":{"message":"rate limited"}}`, http.StatusTooManyRequests)
			return
		}
		w.Header().Set("content-type", "text/event-stream")
		fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"重试成功\"}}\n\nevent: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n")
	}))
	defer server.Close()

	var notices []llm.RetryNotice
	model := NewAnthropic(AnthropicConfig{
		BaseURL: server.URL,
		APIKey:  "key",
		Model:   "m",
		Sleep:   func(context.Context, time.Duration) error { return nil },
	})
	shortPolicy := llm.DefaultRetryPolicy()
	shortPolicy.Upstream.IntervalMs = 1_000
	reply, err := model.StreamWithOptions(context.Background(), nil, llm.StreamOptions{Retry: &shortPolicy}, llm.StreamCallbacks{
		OnRetry: func(n llm.RetryNotice) { notices = append(notices, n) },
	})
	if err != nil {
		t.Fatalf("429 应自动重试并成功：%v", err)
	}
	if reply.Text() != "重试成功" || len(notices) != 2 || notices[0].Delay != 2*time.Second {
		t.Fatalf("重试状态异常：text=%q notices=%+v", reply.Text(), notices)
	}
}

func TestAnthropicStreamHTTPError(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, `{"error":{"message":"bad key"}}`, http.StatusUnauthorized)
	}))
	defer server.Close()

	model := NewAnthropic(AnthropicConfig{
		BaseURL: server.URL,
		APIKey:  "key",
		Model:   "m",
		Sleep:   func(context.Context, time.Duration) error { return nil },
	})
	reply, err := model.Stream(context.Background(), nil, func(string) {})
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("错误 %v，应带上状态码", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("401 为终局错误不应重试，实际请求 %d 次", hits.Load())
	}
	if reply.StopReason != llm.StopError || reply.ErrorMessage == "" {
		t.Errorf("回复 %+v，应记成出错", reply)
	}
}

func TestAnthropicStreamCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/event-stream")
		fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"一半\"}}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()

	model := NewAnthropic(AnthropicConfig{BaseURL: server.URL, APIKey: "key", Model: "m"})
	reply, err := model.Stream(ctx, nil, func(string) { cancel() })
	if err != nil {
		t.Fatalf("停下不算出错：%v", err)
	}
	if reply.StopReason != llm.StopAborted || reply.Text() != "一半" {
		t.Errorf("回复 %q，结束原因 %q", reply.Text(), reply.StopReason)
	}
}

func TestAnthropicToolUseAndSanitizeHistory(t *testing.T) {
	// 1. 历史清洗：孤立 tool_result 被去掉，未配对的 tool_use 自动补齐合成中止结果。
	dirty := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", ToolUseID: "orphan", Result: "x"}, {Type: "text", Text: "问"}}},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", ID: "t1", Name: "read", Input: json.RawMessage(`{"path":"a.go"}`)}}},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "追问"}}},
	}
	clean := llm.SanitizeHistory(dirty)
	if len(clean) != 3 {
		t.Fatalf("清洗后消息数应为 3，实际 %d：%+v", len(clean), clean)
	}
	if len(clean[0].Content) != 1 || clean[0].Content[0].Type != "text" {
		t.Fatalf("孤立 tool_result 应被移除：%+v", clean[0].Content)
	}
	if len(clean[2].Content) != 2 || clean[2].Content[0].Type != "tool_result" || clean[2].Content[0].ToolUseID != "t1" || !clean[2].Content[0].IsError {
		t.Fatalf("缺失的 tool_result 应自动补齐到用户消息前：%+v", clean[2].Content)
	}

	// 2. 流式 tool_use 编码与解析。
	var got anthropicRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("解码请求失败：%v", err)
		}
		w.Header().Set("content-type", "text/event-stream")
		fmt.Fprint(w, strings.Join([]string{
			`event: content_block_start`,
			`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			``,
			`event: content_block_delta`,
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"我来看一下"}}`,
			``,
			`event: content_block_stop`,
			`data: {"type":"content_block_stop","index":0}`,
			``,
			`event: content_block_start`,
			`data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"call_1","name":"read"}}`,
			``,
			`event: content_block_delta`,
			`data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"path\":"}}`,
			``,
			`event: content_block_delta`,
			`data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"\"main.go\"}"}}`,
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

	model := NewAnthropic(AnthropicConfig{BaseURL: server.URL, APIKey: "k", Model: "m"})
	var seenTool llm.Content
	reply, err := model.StreamWithOptions(context.Background(), clean, llm.StreamOptions{
		System: llm.SingleSystemSegment("assistant", "你是代码助手"),
		Tools:  []llm.ToolDefinition{{Name: "read", Description: "读文件", InputSchema: map[string]any{"type": "object"}}},
	}, llm.StreamCallbacks{
		OnToolUse: func(c llm.Content) { seenTool = c },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.System) != 1 || got.System[0].Text != "你是代码助手" || got.System[0].CacheControl == nil || len(got.Tools) != 1 || got.Tools[0].Name != "read" || got.Tools[0].CacheControl == nil {
		t.Fatalf("请求未携带带缓存断点的 system/tools：%+v", got)
	}
	if reply.StopReason != llm.StopToolUse || len(reply.ToolUses()) != 1 {
		t.Fatalf("应返回 StopToolUse 和 1 个工具调用：%+v", reply)
	}
	if seenTool.ID != "call_1" || seenTool.Name != "read" || string(seenTool.Input) != `{"path":"main.go"}` {
		t.Fatalf("工具调用解析异常：%+v", seenTool)
	}
}

func TestWireToolNameAnthropic(t *testing.T) {
	const canonical = "plume.browser/browser_act"
	const wire = "plume_browser__browser_act_dc7d5aa8"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body anthropicRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		if len(body.Tools) != 2 || body.Tools[0].Name != "read" || body.Tools[1].Name != wire || body.Tools[1].CacheControl == nil {
			t.Errorf("工具声明或缓存断点异常 %+v", body.Tools)
		}
		if len(body.Messages) < 2 || len(body.Messages[1].Content) != 1 || body.Messages[1].Content[0].Name != wire {
			t.Errorf("历史工具调用异常 %+v", body.Messages)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, `data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"call","name":%q,"input":{}}}

data: {"type":"content_block_stop","index":0}

data: {"type":"message_delta","delta":{"stop_reason":"tool_use"}}

`, wire)
	}))
	defer server.Close()

	client := NewAnthropic(AnthropicConfig{BaseURL: server.URL})
	history := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "run"}}},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "tool_use", Name: canonical, ID: "old"}}},
	}
	opts := llm.StreamOptions{Tools: []llm.ToolDefinition{{Name: "read"}, {Name: canonical}}}
	var events []string
	reply, err := client.StreamWithOptions(t.Context(), history, opts, llm.StreamCallbacks{
		OnToolUseStart: func(id, name string) { events = append(events, "start:"+id+":"+name) },
		OnToolUse:      func(c llm.Content) { events = append(events, "use:"+c.ID+":"+c.Name) },
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"start:call:" + canonical, "use:call:" + canonical}
	if calls := reply.ToolUses(); !slices.Equal(events, want) || len(calls) != 1 || calls[0].Name != canonical {
		t.Errorf("回调 %v，回复中的工具调用 %+v", events, calls)
	}
}

func TestAnthropicRejectsNonSSEHTTP200Response(t *testing.T) {
	cases := []struct {
		name        string
		contentType string
		body        string
		wantSnippet string
	}{
		{
			name:        "html_gateway_page",
			contentType: "text/html; charset=utf-8",
			body:        "<html><body>502 Bad Gateway</body></html>",
			wantSnippet: "502 Bad Gateway",
		},
		{
			name:        "json_error_payload",
			contentType: "application/json",
			body:        `{"error":{"message":"upstream gateway unavailable"}}`,
			wantSnippet: "upstream gateway unavailable",
		},
	}

	noRetry := llm.NoRetryPolicy()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				w.WriteHeader(http.StatusOK)
				_, _ = fmt.Fprint(w, tc.body)
			}))
			defer srv.Close()

			client := NewAnthropic(AnthropicConfig{
				BaseURL: srv.URL,
				APIKey:  "k",
				Model:   "claude-sonnet-4",
				Retry:   &noRetry,
			})
			reply, err := client.StreamWithOptions(
				context.Background(),
				[]llm.Message{{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}}},
				llm.StreamOptions{},
				llm.StreamCallbacks{},
			)
			var fail llm.Failure
			if !errors.As(err, &fail) || fail.Kind != llm.FailureUpstream || fail.StatusCode != http.StatusOK {
				t.Fatalf("HTTP 200 %s 应返回 FailureUpstream(200)，got err=%v", tc.contentType, err)
			}
			if !strings.Contains(fail.Detail, tc.wantSnippet) {
				t.Fatalf("Detail 应包含响应体摘要 %q，got=%q", tc.wantSnippet, fail.Detail)
			}
			if reply.StopReason != llm.StopError {
				t.Fatalf("StopReason 应为 StopError，got=%q", reply.StopReason)
			}
		})
	}
}
