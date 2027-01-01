package ops

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"plume/internal/core/llm"
	"plume/internal/core/llm/catalog"
	"plume/internal/core/llm/openai"
	"plume/internal/core/llm/transfer"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func fakeResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Status:     http.StatusText(status),
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestOpenAIChatStreamTextThinkingToolsAndUsage(t *testing.T) {
	sse := strings.Join([]string{
		`data: {"choices":[{"delta":{"reasoning_content":"plan "}}]}`,
		``,
		`data: {"choices":[{"delta":{"content":"Hello "}}]}`,
		``,
		`data: {"choices":[{"delta":{"content":"world","tool_calls":[{"index":0,"id":"call_1","function":{"name":"read","arguments":"{\"path\":"}}]}}]}`,
		``,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"a.go\"}"}}]},"finish_reason":"tool_calls"}]}`,
		``,
		`data: {"choices":[],"usage":{"prompt_tokens":100,"completion_tokens":20,"prompt_tokens_details":{"cached_tokens":10}}}`,
		``,
		`data: [DONE]`,
		``,
	}, "\n")

	var gotPath, gotAuth string
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("authorization")
		return fakeResponse(http.StatusOK, sse), nil
	})}

	chat := openai.NewOpenAIChat(openai.OpenAIChatConfig{
		BaseURL: "https://api.example.com/v1",
		APIKey:  "sk-test",
		Model:   "gpt-5.2-codex",
		Client:  client,
	})
	var gotText, gotThink string
	var gotTools []llm.Content
	reply, err := chat.StreamWithOptions(context.Background(), []llm.Message{{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "hi"}},
	}}, llm.StreamOptions{}, llm.StreamCallbacks{
		OnText:     func(s string) { gotText += s },
		OnThinking: func(s string) { gotThink += s },
		OnToolUse:  func(c llm.Content) { gotTools = append(gotTools, c) },
	})
	if err != nil {
		t.Fatalf("StreamWithOptions failed: %v", err)
	}
	if gotPath != "/v1/chat/completions" || gotAuth != "Bearer sk-test" {
		t.Fatalf("unexpected request path=%q auth=%q", gotPath, gotAuth)
	}
	if gotText != "Hello world" || gotThink != "plan " {
		t.Fatalf("got text=%q think=%q", gotText, gotThink)
	}
	if reply.StopReason != llm.StopToolUse || len(gotTools) != 1 || gotTools[0].Name != "read" {
		t.Fatalf("unexpected stop=%q tools=%+v", reply.StopReason, gotTools)
	}
	// OpenAI prompt_tokens(100) 已包含 cached_tokens(10)，归一化后真实未缓存 Input 为 90，防止与 CacheRead 重复计费。
	if reply.Usage.Input != 90 || reply.Usage.Output != 20 || reply.Usage.CacheRead != 10 || reply.Usage.Total != 120 {
		t.Fatalf("unexpected usage: %+v", reply.Usage)
	}
}

func TestOpenAIResponsesStreamAndToolCalls(t *testing.T) {
	sse := strings.Join([]string{
		`event: response.reasoning_summary_text.delta`,
		`data: {"type":"response.reasoning_summary_text.delta","delta":"step1"}`,
		``,
		`event: response.output_text.delta`,
		`data: {"type":"response.output_text.delta","delta":"ok!"}`,
		``,
		`event: response.completed`,
		`data: {"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":50,"output_tokens":12}}}`,
		``,
	}, "\n")

	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/v1/responses" {
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
		return fakeResponse(http.StatusOK, sse), nil
	})}

	resp := openai.NewOpenAIResponses(openai.OpenAIResponsesConfig{
		BaseURL: "https://api.example.com",
		APIKey:  "sk-resp",
		Model:   "o3-pro",
		Client:  client,
	})
	reply, err := resp.Stream(context.Background(), []llm.Message{{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "hi"}},
	}}, nil)
	if err != nil {
		t.Fatalf("Stream failed: %v", err)
	}
	if reply.Text() != "ok!" || reply.ThinkingText() != "step1" || reply.StopReason != llm.StopDone {
		t.Fatalf("unexpected reply: text=%q think=%q stop=%q", reply.Text(), reply.ThinkingText(), reply.StopReason)
	}
	if reply.Usage.Input != 50 || reply.Usage.Output != 12 {
		t.Fatalf("unexpected usage: %+v", reply.Usage)
	}
}

func TestFetchProviderModelsAndTestConnection(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/v1/models":
			return fakeResponse(http.StatusOK, `{"data":[{"id":"gpt-5.2-codex"},{"id":"o3-pro"}]}`), nil
		case "/v1/chat/completions":
			return fakeResponse(http.StatusOK, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"), nil
		default:
			return fakeResponse(http.StatusNotFound, "not found"), nil
		}
	})}

	p := llm.ProviderConfig{
		ID:      "openai",
		Name:    "OpenAI",
		API:     llm.APIOpenAIChat,
		BaseURL: "https://api.example.com/v1",
		APIKey:  "sk-123",
		Enabled: true,
		Models:  []llm.ProviderModel{catalog.DefaultProviderModel("https://api.openai.com/v1", "gpt-5.2-codex")},
	}
	listed := FetchProviderModels(context.Background(), p, client)
	if !listed.OK || len(listed.Models) != 2 || listed.Models[0] != "gpt-5.2-codex" {
		t.Fatalf("unexpected listed: %+v", listed)
	}
	res := TestProviderConnection(context.Background(), p, "gpt-5.2-codex", client)
	if !res.OK || res.LatencyMs <= 0 {
		t.Fatalf("expected ok probe result, got %+v", res)
	}
}

func TestProviderConnectionSkipsModelsListingWhenModelsConfiguredAndHonorsCancel(t *testing.T) {
	// 1. 供应商已配置模型时，不得先发多余的 /v1/models 阻塞探测。
	var paths []string
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		paths = append(paths, r.URL.Path)
		switch r.URL.Path {
		case "/v1/models":
			return fakeResponse(http.StatusGatewayTimeout, "slow models endpoint"), nil
		case "/v1/chat/completions":
			return fakeResponse(http.StatusOK, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"), nil
		default:
			return fakeResponse(http.StatusNotFound, "not found"), nil
		}
	})}
	p := llm.ProviderConfig{
		ID:      "openai",
		Name:    "OpenAI",
		API:     llm.APIOpenAIChat,
		BaseURL: "https://api.example.com/v1",
		APIKey:  "sk-123",
		Enabled: true,
		Models:  []llm.ProviderModel{catalog.DefaultProviderModel("https://api.openai.com/v1", "gpt-5.2-codex")},
	}
	res := TestProviderConnection(context.Background(), p, "", client)
	if !res.OK {
		t.Fatalf("已配置模型时供应商探测应成功，got=%+v", res)
	}
	for _, path := range paths {
		if path == "/v1/models" {
			t.Fatalf("已配置模型时不应再同步请求 /v1/models，实际请求路径=%v", paths)
		}
	}

	// 2. 未配置模型时，仍应回退使用 /v1/models 判断连通性。
	emptyProv := p
	emptyProv.Models = nil
	listClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/v1/models" {
			return fakeResponse(http.StatusOK, `{"data":[{"id":"gpt-5.2-codex"}]}`), nil
		}
		return fakeResponse(http.StatusNotFound, "not found"), nil
	})}
	emptyRes := TestProviderConnection(context.Background(), emptyProv, "", listClient)
	if !emptyRes.OK || len(emptyRes.Models) != 1 {
		t.Fatalf("无模型供应商应回退 /v1/models 成功，got=%+v", emptyRes)
	}

	// 3. 外部取消 context 时，必须立即中止阻塞中的探测请求而非等待超时。
	reqStarted := make(chan struct{})
	cancelClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		close(reqStarted)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan llm.ProviderTestResult, 1)
	go func() {
		done <- TestProviderConnection(ctx, p, "", cancelClient)
	}()
	select {
	case <-reqStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("探测请求未按预期发出")
	}
	cancel()
	select {
	case canceledRes := <-done:
		if canceledRes.OK {
			t.Fatalf("被取消的探测不应报成功：%+v", canceledRes)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("取消 context 后探测未能及时返回")
	}
}

func TestProvidersStoreAndTransferBundle(t *testing.T) {
	dir := t.TempDir()
	p1 := llm.ProviderConfig{
		ID:      "openai",
		Name:    "OpenAI",
		API:     llm.APIOpenAIChat,
		BaseURL: "https://api.openai.com/v1",
		APIKey:  "sk-secret",
		Enabled: true,
		Models:  []llm.ProviderModel{catalog.DefaultProviderModel("https://api.openai.com/v1", "gpt-5.2-codex")},
	}
	pManaged := llm.ProviderConfig{
		ID:        "magpie",
		Name:      "Magpie",
		API:       llm.APIAnthropicMessages,
		BaseURL:   "http://127.0.0.1:1",
		Enabled:   true,
		ManagedBy: "Magpie",
	}
	if err := llm.SaveProvidersStrippingSecrets(dir, []llm.ProviderConfig{p1, pManaged}); err != nil {
		t.Fatalf("SaveProvidersStrippingSecrets failed: %v", err)
	}
	info, err := os.Stat(llm.ProvidersPath(dir))
	if err != nil {
		t.Fatalf("stat providers.json: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("providers.json mode = %o, want 0600", info.Mode().Perm())
	}
	loaded, stripped, err := llm.LoadProvidersStrippingSecrets(dir)
	if err != nil || stripped != 0 || len(loaded) != 1 || loaded[0].ID != "openai" || loaded[0].APIKey != "" {
		t.Fatalf("LoadProvidersStrippingSecrets = %+v, stripped=%d, err=%v", loaded, stripped, err)
	}

	loaded[0].APIKey = "sk-secret"
	bundle, hasSecrets, err := transfer.SerializeProviderBundle(loaded)
	if err != nil || !hasSecrets {
		t.Fatalf("SerializeProviderBundle hasSecrets=%v err=%v", hasSecrets, err)
	}
	preview := transfer.PreviewProviderImport(bundle, loaded)
	if !preview.OK || len(preview.Entries) != 1 || preview.Entries[0].Action != "replace" || !preview.Entries[0].HasAPIKey {
		t.Fatalf("unexpected import preview: %+v", preview)
	}
	merged := transfer.ApplyProviderImport(loaded, []llm.ProviderConfig{preview.Entries[0].Provider})
	if len(merged) != 1 || merged[0].ID != "openai" {
		t.Fatalf("unexpected merged: %+v", merged)
	}
}

func TestFetchProviderModelsRejectsCrossOriginRedirect(t *testing.T) {
	var targetHits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		_, _ = w.Write([]byte(`{"data":[{"id":"leaked"}]}`))
	}))
	defer target.Close()

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", target.URL+"/v1/models")
		w.WriteHeader(http.StatusFound)
	}))
	defer origin.Close()

	res := FetchProviderModels(context.Background(), llm.ProviderConfig{
		ID:      "anthropic-proxy",
		API:     llm.APIAnthropicMessages,
		BaseURL: origin.URL,
		APIKey:  "sk-ant-models-secret",
	}, nil)
	if res.OK {
		t.Fatalf("expected FetchProviderModels to fail on cross-origin redirect, got OK=%v models=%v", res.OK, res.Models)
	}
	if got := targetHits.Load(); got != 0 {
		t.Fatalf("cross-origin target received %d request(s); x-api-key leaked", got)
	}
}

func TestFetchProviderModelsTruncatesUTF8ErrorSafely(t *testing.T) {
	body := strings.Repeat("错", 250)
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return fakeResponse(http.StatusBadGateway, body), nil
	})}
	res := FetchProviderModels(context.Background(), llm.ProviderConfig{
		ID:      "utf8-proxy",
		API:     llm.APIOpenAIChat,
		BaseURL: "https://api.example.com/v1",
	}, client)
	if res.OK {
		t.Fatal("expected HTTP 502 error")
	}
	if !utf8.ValidString(res.Error) || !strings.HasSuffix(res.Error, "…") {
		t.Fatalf("expected valid UTF-8 rune-truncated error, got %q", res.Error)
	}
}

func TestAnthropicProviderIDPropagated(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":10}}}\n\n")
		fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
		fmt.Fprint(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"hi\"}}\n\n")
		fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":2}}\n\n")
		fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
	}))
	defer srv.Close()

	c := NewProviderClient(llm.ProviderConfig{
		ID:      "my-relay",
		API:     llm.APIAnthropicMessages,
		BaseURL: srv.URL,
		APIKey:  "sk-test",
	}, "claude-sonnet-4-5", 4096, srv.Client())
	msg, err := c.Stream(context.Background(), []llm.Message{{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "ping"}},
	}}, func(string) {})
	if err != nil {
		t.Fatalf("Anthropic 流请求失败: %v", err)
	}
	if msg.Provider != "my-relay" {
		t.Fatalf("Anthropic 自定义中转商应保留真实 Provider ID，got=%q want=%q", msg.Provider, "my-relay")
	}
}

func TestNewProviderClientCapsFullContextMaxOutputTokens(t *testing.T) {
	protocols := []struct {
		name  string
		api   llm.APIFormat
		field string
		sse   string
	}{
		{
			name:  "openai-chat",
			api:   llm.APIOpenAIChat,
			field: "max_tokens",
			sse:   "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n",
		},
		{
			name:  "openai-responses",
			api:   llm.APIOpenAIResponses,
			field: "max_output_tokens",
			sse:   "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"status\":\"completed\",\"output\":[]}}\n\n",
		},
		{
			name:  "anthropic-messages",
			api:   llm.APIAnthropicMessages,
			field: "max_tokens",
			sse: "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":1}}}\n\n" +
				"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":1}}\n\n" +
				"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n",
		},
	}
	cases := []struct {
		name          string
		contextWindow int
		maxOutput     int
		wantSent      int
	}{
		{name: "full-context-500k-capped-to-128k", contextWindow: 500000, maxOutput: 500000, wantSent: 128000},
		{name: "sub-context-200k-unchanged", contextWindow: 500000, maxOutput: 200000, wantSent: 200000},
		{name: "small-context-8k-unchanged", contextWindow: 8192, maxOutput: 8192, wantSent: 8192},
	}

	for _, proto := range protocols {
		for _, tc := range cases {
			t.Run(proto.name+"/"+tc.name, func(t *testing.T) {
				var gotBody map[string]any
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					defer r.Body.Close()
					if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
						t.Errorf("decode request body: %v", err)
					}
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, proto.sse)
				}))
				defer srv.Close()

				cfg := llm.ProviderConfig{
					ID:      "custom-relay",
					API:     proto.api,
					BaseURL: srv.URL,
					APIKey:  "sk-test",
					Enabled: true,
					Models: []llm.ProviderModel{{
						ModelID:         "grok-4.7",
						ContextWindow:   tc.contextWindow,
						MaxOutputTokens: tc.maxOutput,
					}},
				}
				client := NewProviderClient(cfg, "grok-4.7", tc.maxOutput, srv.Client())
				_, err := client.Stream(context.Background(), []llm.Message{{
					Role:    llm.RoleUser,
					Content: []llm.Content{{Type: "text", Text: "hi"}},
				}}, func(string) {})
				if err != nil {
					t.Fatalf("Stream failed: %v", err)
				}
				gotVal, ok := gotBody[proto.field].(float64)
				if !ok {
					t.Fatalf("request body missing numeric %q: %+v", proto.field, gotBody)
				}
				if int(gotVal) != tc.wantSent {
					t.Fatalf("%s = %d, want %d (ctx=%d maxOut=%d)", proto.field, int(gotVal), tc.wantSent, tc.contextWindow, tc.maxOutput)
				}
			})
		}
	}
}
