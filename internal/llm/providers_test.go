package llm

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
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

	chat := NewOpenAIChat(OpenAIChatConfig{
		BaseURL: "https://api.example.com/v1",
		APIKey:  "sk-test",
		Model:   "gpt-5.2-codex",
		Client:  client,
	})
	var gotText, gotThink string
	var gotTools []Content
	reply, err := chat.StreamWithOptions(context.Background(), []Message{{
		Role:    RoleUser,
		Content: []Content{{Type: "text", Text: "hi"}},
	}}, StreamOptions{}, StreamCallbacks{
		OnText:     func(s string) { gotText += s },
		OnThinking: func(s string) { gotThink += s },
		OnToolUse:  func(c Content) { gotTools = append(gotTools, c) },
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
	if reply.StopReason != StopToolUse || len(gotTools) != 1 || gotTools[0].Name != "read" {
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

	resp := NewOpenAIResponses(OpenAIResponsesConfig{
		BaseURL: "https://api.example.com",
		APIKey:  "sk-resp",
		Model:   "o3-pro",
		Client:  client,
	})
	reply, err := resp.Stream(context.Background(), []Message{{
		Role:    RoleUser,
		Content: []Content{{Type: "text", Text: "hi"}},
	}}, nil)
	if err != nil {
		t.Fatalf("Stream failed: %v", err)
	}
	if reply.Text() != "ok!" || reply.ThinkingText() != "step1" || reply.StopReason != StopDone {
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

	p := ProviderConfig{
		ID:      "openai",
		Name:    "OpenAI",
		API:     APIOpenAIChat,
		BaseURL: "https://api.example.com/v1",
		APIKey:  "sk-123",
		Enabled: true,
		Models:  []ProviderModel{DefaultProviderModel("https://api.openai.com/v1", "gpt-5.2-codex")},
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

func TestProvidersStoreAndTransferBundle(t *testing.T) {
	dir := t.TempDir()
	p1 := ProviderConfig{
		ID:      "openai",
		Name:    "OpenAI",
		API:     APIOpenAIChat,
		BaseURL: "https://api.openai.com/v1",
		APIKey:  "sk-secret",
		Enabled: true,
		Models:  []ProviderModel{DefaultProviderModel("https://api.openai.com/v1", "gpt-5.2-codex")},
	}
	pManaged := ProviderConfig{
		ID:        "magpie",
		Name:      "Magpie",
		API:       APIAnthropicMessages,
		BaseURL:   "http://127.0.0.1:1",
		Enabled:   true,
		ManagedBy: "Magpie",
	}
	if err := SaveProviders(dir, []ProviderConfig{p1, pManaged}); err != nil {
		t.Fatalf("SaveProviders failed: %v", err)
	}
	info, err := os.Stat(ProvidersPath(dir))
	if err != nil {
		t.Fatalf("stat providers.json: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("providers.json mode = %o, want 0600", info.Mode().Perm())
	}
	loaded, err := LoadProviders(dir)
	if err != nil || len(loaded) != 1 || loaded[0].ID != "openai" || loaded[0].APIKey != "sk-secret" {
		t.Fatalf("LoadProviders = %+v, err=%v", loaded, err)
	}

	bundle, hasSecrets, err := SerializeProviderBundle(loaded)
	if err != nil || !hasSecrets {
		t.Fatalf("SerializeProviderBundle hasSecrets=%v err=%v", hasSecrets, err)
	}
	preview := PreviewProviderImport(bundle, loaded)
	if !preview.OK || len(preview.Entries) != 1 || preview.Entries[0].Action != "replace" || !preview.Entries[0].HasAPIKey {
		t.Fatalf("unexpected import preview: %+v", preview)
	}
	merged := ApplyProviderImport(loaded, []ProviderConfig{preview.Entries[0].Provider})
	if len(merged) != 1 || merged[0].ID != "openai" {
		t.Fatalf("unexpected merged: %+v", merged)
	}
}
