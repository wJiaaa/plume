package openai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"plume/internal/core/llm"
)

func TestOpenAIRejectsNonSSEHTTP200Response(t *testing.T) {
	cases := []struct {
		name        string
		contentType string
		body        string
		wantSnippet string
	}{
		{
			name:        "text_html",
			contentType: "text/html; charset=utf-8",
			body:        "<html><body>gateway timeout page</body></html>",
			wantSnippet: "gateway timeout page",
		},
		{
			name:        "application_json",
			contentType: "application/json",
			body:        `{"error":{"message":"proxy returned json"}}`,
			wantSnippet: "proxy returned json",
		},
	}

	noRetry := llm.NoRetryPolicy()
	history := []llm.Message{{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}}}

	for _, tc := range cases {
		t.Run("chat/"+tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				w.WriteHeader(http.StatusOK)
				_, _ = fmt.Fprint(w, tc.body)
			}))
			defer srv.Close()

			client := NewOpenAIChat(OpenAIChatConfig{
				BaseURL: srv.URL,
				APIKey:  "k",
				Model:   "gpt-4o",
				Retry:   &noRetry,
			})
			reply, err := client.StreamWithOptions(context.Background(), history, llm.StreamOptions{}, llm.StreamCallbacks{})
			var fail llm.Failure
			if !errors.As(err, &fail) || fail.Kind != llm.FailureUpstream || fail.StatusCode != http.StatusOK {
				t.Fatalf("OpenAIChat 200 %s 应返回 FailureUpstream(200)，got err=%v", tc.contentType, err)
			}
			if !strings.Contains(fail.Detail, tc.wantSnippet) {
				t.Fatalf("OpenAIChat Detail 应包含响应体摘要 %q，got=%q", tc.wantSnippet, fail.Detail)
			}
			if reply.StopReason != llm.StopError {
				t.Fatalf("OpenAIChat StopReason 应为 StopError，got=%q", reply.StopReason)
			}
		})

		t.Run("responses/"+tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				w.WriteHeader(http.StatusOK)
				_, _ = fmt.Fprint(w, tc.body)
			}))
			defer srv.Close()

			client := NewOpenAIResponses(OpenAIResponsesConfig{
				BaseURL: srv.URL,
				APIKey:  "k",
				Model:   "gpt-5",
				Retry:   &noRetry,
			})
			reply, err := client.StreamWithOptions(context.Background(), history, llm.StreamOptions{}, llm.StreamCallbacks{})
			var fail llm.Failure
			if !errors.As(err, &fail) || fail.Kind != llm.FailureUpstream || fail.StatusCode != http.StatusOK {
				t.Fatalf("OpenAIResponses 200 %s 应返回 FailureUpstream(200)，got err=%v", tc.contentType, err)
			}
			if !strings.Contains(fail.Detail, tc.wantSnippet) {
				t.Fatalf("OpenAIResponses Detail 应包含响应体摘要 %q，got=%q", tc.wantSnippet, fail.Detail)
			}
			if reply.StopReason != llm.StopError {
				t.Fatalf("OpenAIResponses StopReason 应为 StopError，got=%q", reply.StopReason)
			}
		})
	}
}

func TestOpenAIChatCorruptSSEJSONFailsAndKeepaliveCommentIgnored(t *testing.T) {
	noRetry := llm.NoRetryPolicy()
	history := []llm.Message{{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}}}

	t.Run("corrupt_json_chunk_returns_upstream_failure", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			_, _ = fmt.Fprint(w, strings.Join([]string{
				`data: {"choices":[{"delta":{"content":"hello "}}]}`,
				``,
				`data: {corrupt-json-chunk`,
				``,
				`data: {"choices":[{"delta":{"content":"world"},"finish_reason":"stop"}]}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n"))
		}))
		defer srv.Close()

		client := NewOpenAIChat(OpenAIChatConfig{
			BaseURL: srv.URL,
			APIKey:  "k",
			Model:   "gpt-4o",
			Retry:   &noRetry,
		})
		reply, err := client.StreamWithOptions(context.Background(), history, llm.StreamOptions{}, llm.StreamCallbacks{})
		var fail llm.Failure
		if !errors.As(err, &fail) || fail.Kind != llm.FailureUpstream {
			t.Fatalf("损坏 SSE JSON 数据块必须返回 FailureUpstream，got err=%v", err)
		}
		if fail.Detail == "" {
			t.Fatalf("损坏 SSE JSON 失败应保留解析错误详情：%+v", fail)
		}
		if reply.StopReason != llm.StopError {
			t.Fatalf("损坏 SSE JSON 后 StopReason 应为 StopError，got=%q", reply.StopReason)
		}
	})

	t.Run("sse_keepalive_comment_safely_ignored", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			_, _ = fmt.Fprint(w, strings.Join([]string{
				`: keepalive`,
				``,
				`data: {"choices":[{"delta":{"content":"ok"}}]}`,
				``,
				`: keepalive`,
				`data: {"choices":[{"delta":{"content":"!"},"finish_reason":"stop"}]}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n"))
		}))
		defer srv.Close()

		client := NewOpenAIChat(OpenAIChatConfig{
			BaseURL: srv.URL,
			APIKey:  "k",
			Model:   "gpt-4o",
			Retry:   &noRetry,
		})
		reply, err := client.StreamWithOptions(context.Background(), history, llm.StreamOptions{}, llm.StreamCallbacks{})
		if err != nil {
			t.Fatalf("合法 SSE 注释心跳行不应触发错误，got=%v", err)
		}
		if reply.StopReason != llm.StopDone || reply.Text() != "ok!" {
			t.Fatalf("心跳注释流解析结果异常：stop=%q text=%q", reply.StopReason, reply.Text())
		}
	})
}

func TestResponsesCompletedOnlyUnsupportedOutputItemFails(t *testing.T) {
	noRetry := llm.NoRetryPolicy()
	history := []llm.Message{{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, strings.Join([]string{
			`event: response.completed`,
			`data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"computer_call"}]}}`,
			``,
		}, "\n"))
	}))
	defer srv.Close()

	client := NewOpenAIResponses(OpenAIResponsesConfig{
		BaseURL: srv.URL,
		APIKey:  "k",
		Model:   "gpt-4o",
		Retry:   &noRetry,
	})
	_, err := client.StreamWithOptions(context.Background(), history, llm.StreamOptions{}, llm.StreamCallbacks{})
	if err == nil || !strings.Contains(err.Error(), "unsupported responses output item: computer_call") {
		t.Fatalf("仅在 response.completed 携带未知输出项时必须返回致命失败，got=%v", err)
	}
}
