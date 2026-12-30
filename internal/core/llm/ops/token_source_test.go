// token_source_test.go 验证 OpenAI Chat、Anthropic、模型拉取与生图探测均动态消费 TokenSource。
package ops

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/core/llm/images"
)

func TestTokenSourceFlowsAcrossChatAnthropicAndModelListing(t *testing.T) {
	t.Run("openai-chat", func(t *testing.T) {
		var seq atomic.Int32
		var seenAuth []string
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			seenAuth = append(seenAuth, r.Header.Get("authorization"))
			sse := strings.Join([]string{
				`data: {"choices":[{"delta":{"content":"hi"},"finish_reason":"stop"}]}`,
				``,
				`data: [DONE]`,
				``,
			}, "\n")
			return fakeResponse(http.StatusOK, sse), nil
		})}
		model := NewProviderClient(llm.ProviderConfig{
			ID:      "ext-chat",
			API:     llm.APIOpenAIChat,
			BaseURL: "https://example.com",
			TokenSource: func(context.Context) (string, error) {
				return fmt.Sprintf("chat-tok-%d", seq.Add(1)), nil
			},
		}, "gpt-4o", 512, client)
		for range 2 {
			if _, err := model.StreamWithOptions(context.Background(), []llm.Message{
				{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}},
			}, llm.StreamOptions{}, llm.StreamCallbacks{}); err != nil {
				t.Fatalf("chat stream failed: %v", err)
			}
		}
		if len(seenAuth) != 2 || seenAuth[0] != "Bearer chat-tok-1" || seenAuth[1] != "Bearer chat-tok-2" {
			t.Fatalf("OpenAI Chat 未动态解析 TokenSource: %v", seenAuth)
		}
	})

	t.Run("anthropic", func(t *testing.T) {
		var seq atomic.Int32
		var seenKeys []string
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			seenKeys = append(seenKeys, r.Header.Get("x-api-key"))
			sse := strings.Join([]string{
				`event: message_start`,
				`data: {"type":"message_start","message":{"usage":{"input_tokens":1}}}`,
				``,
				`event: content_block_start`,
				`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
				``,
				`event: content_block_delta`,
				`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"ok"}}`,
				``,
				`event: message_delta`,
				`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`,
				``,
				`event: message_stop`,
				`data: {"type":"message_stop"}`,
				``,
			}, "\n")
			return fakeResponse(http.StatusOK, sse), nil
		})}
		model := NewProviderClient(llm.ProviderConfig{
			ID:      "ext-anth",
			API:     llm.APIAnthropicMessages,
			BaseURL: "https://example.com",
			TokenSource: func(context.Context) (string, error) {
				return fmt.Sprintf("anth-tok-%d", seq.Add(1)), nil
			},
		}, "claude-sonnet-4-6", 512, client)
		for range 2 {
			if _, err := model.StreamWithOptions(context.Background(), []llm.Message{
				{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}},
			}, llm.StreamOptions{}, llm.StreamCallbacks{}); err != nil {
				t.Fatalf("anthropic stream failed: %v", err)
			}
		}
		if len(seenKeys) != 2 || seenKeys[0] != "anth-tok-1" || seenKeys[1] != "anth-tok-2" {
			t.Fatalf("Anthropic 未动态解析 TokenSource: %v", seenKeys)
		}
	})

	t.Run("fetch-models", func(t *testing.T) {
		var gotHeader string
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			gotHeader = r.Header.Get("x-api-key")
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       fakeResponse(http.StatusOK, `{"data":[{"id":"claude-sonnet-4-6"}]}`).Body,
			}, nil
		})}
		res := FetchProviderModels(context.Background(), llm.ProviderConfig{
			ID:      "ext-anth",
			API:     llm.APIAnthropicMessages,
			BaseURL: "https://example.com",
			TokenSource: func(context.Context) (string, error) {
				return "list-tok", nil
			},
		}, client)
		if !res.OK || gotHeader != "list-tok" {
			t.Fatalf("FetchProviderModels 未消费 TokenSource: res=%+v header=%q", res, gotHeader)
		}
	})

	t.Run("image-probe-and-client", func(t *testing.T) {
		var seenAuth []string
		client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			seenAuth = append(seenAuth, r.Header.Get("authorization"))
			body := `{"data":[{"b64_json":"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="}]}`
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       fakeResponse(http.StatusOK, body).Body,
			}, nil
		})}
		imgOut := true
		probeRes := TestProviderConnection(context.Background(), llm.ProviderConfig{
			ID:      "ext-img",
			API:     llm.APIOpenAIChat,
			BaseURL: "https://example.com/v1",
			Models:  []llm.ProviderModel{{ModelID: "gpt-image-1", ImageOutput: &imgOut}},
			TokenSource: func(context.Context) (string, error) {
				return "img-probe-tok", nil
			},
		}, "gpt-image-1", client)
		if !probeRes.OK {
			t.Fatalf("生图探测应成功消费 TokenSource: %+v", probeRes)
		}
		imgClient := images.NewClient(client)
		if _, err := imgClient.Generate(context.Background(), images.Request{
			BaseURL: "https://example.com/v1",
			ModelID: "gpt-image-1",
			Prompt:  "a fox",
			TokenSource: func(context.Context) (string, error) {
				return "img-gen-tok", nil
			},
		}); err != nil {
			t.Fatalf("实际生图调用应消费 TokenSource: %v", err)
		}
		if len(seenAuth) != 2 || seenAuth[0] != "Bearer img-probe-tok" || seenAuth[1] != "Bearer img-gen-tok" {
			t.Fatalf("生图探测/调用未动态消费 TokenSource: %v", seenAuth)
		}
	})

	t.Run("cancel-during-token-source-returns-stop-aborted", func(t *testing.T) {
		for _, api := range []llm.APIFormat{llm.APIOpenAIChat, llm.APIAnthropicMessages} {
			ctx, cancel := context.WithCancel(context.Background())
			model := NewProviderClient(llm.ProviderConfig{
				ID:      "ext-cancel",
				API:     api,
				BaseURL: "https://example.com",
				TokenSource: func(tctx context.Context) (string, error) {
					cancel()
					return "", tctx.Err()
				},
			}, "test-model", 512, &http.Client{})
			reply, err := model.StreamWithOptions(ctx, []llm.Message{
				{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}},
			}, llm.StreamOptions{}, llm.StreamCallbacks{})
			if err != nil || reply.StopReason != llm.StopAborted {
				t.Fatalf("api=%s 令牌阶段取消应归类为 StopAborted 且 err=nil，got stop=%q err=%v", api, reply.StopReason, err)
			}
		}
	})

	t.Run("empty-models-surfaces-token-auth-error", func(t *testing.T) {
		res := TestProviderConnection(context.Background(), llm.ProviderConfig{
			ID:      "ext-empty",
			API:     llm.APIOpenAIChat,
			BaseURL: "https://example.com",
			TokenSource: func(context.Context) (string, error) {
				return "", errors.New("oauth token expired")
			},
		}, "", &http.Client{})
		if res.OK || !strings.Contains(res.Message, "oauth token expired") {
			t.Fatalf("无模型供应商鉴权失败必须透出真实原因，got: %+v", res)
		}
	})
}
