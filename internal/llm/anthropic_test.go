package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
	history := []Message{
		{Role: RoleUser, Content: []Content{{Type: "text", Text: "第一句"}}},
		{Role: RoleAssistant, Content: []Content{{Type: "text", Text: ""}}, StopReason: StopAborted},
		{Role: RoleUser, Content: []Content{{Type: "text", Text: "第二句"}}},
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
	if !got.Stream || got.Model != "test-model" || len(got.Messages) != 2 {
		t.Errorf("请求体 %+v，空回复应被跳过", got)
	}
	if strings.Join(deltas, "|") != "你好|，世界" {
		t.Errorf("增量 %q", deltas)
	}
	if reply.Text() != "你好，世界" || reply.StopReason != StopDone {
		t.Errorf("回复 %q，结束原因 %q", reply.Text(), reply.StopReason)
	}
	if reply.Usage.Input != 12 || reply.Usage.Output != 5 || reply.Usage.Total != 17 {
		t.Errorf("用量 %+v", *reply.Usage)
	}
}

func TestAnthropicStreamHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":{"message":"bad key"}}`, http.StatusUnauthorized)
	}))
	defer server.Close()

	model := NewAnthropic(AnthropicConfig{BaseURL: server.URL, APIKey: "key", Model: "m"})
	reply, err := model.Stream(context.Background(), nil, func(string) {})
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("错误 %v，应带上状态码", err)
	}
	if reply.StopReason != StopError || reply.ErrorMessage == "" {
		t.Errorf("回复 %+v，应记成出错", reply)
	}
}

func TestAnthropicStreamCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	if reply.StopReason != StopAborted || reply.Text() != "一半" {
		t.Errorf("回复 %q，结束原因 %q", reply.Text(), reply.StopReason)
	}
}
