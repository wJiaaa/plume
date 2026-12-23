// service_tier_test.go 验证 OpenAI Responses 与 Chat Completions 协议的 service_tier 请求编码及 400 自动降级重试。
package openai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"plume/internal/core/llm"
)

func TestOpenAIResponsesServiceTierAndCompatFallback(t *testing.T) {
	llm.ResetCompatForTest()
	defer llm.ResetCompatForTest()

	var payloads []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		_ = json.Unmarshal(body, &decoded)
		payloads = append(payloads, decoded)

		if len(payloads) == 1 {
			w.Header().Set("content-type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Unsupported parameter: service_tier"}}`))
			return
		}
		w.Header().Set("content-type", "text/event-stream")
		_, _ = w.Write([]byte(
			"event: response.output_text.delta\ndata: {\"delta\":\"ok\"}\n\n" +
				"event: response.completed\ndata: {\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":4,\"output_tokens\":2}}}\n\n",
		))
	}))
	defer srv.Close()

	client := NewOpenAIResponses(OpenAIResponsesConfig{
		BaseURL:  srv.URL,
		APIKey:   "test-key",
		Provider: "relay-resp",
		Model:    "gpt-5.4",
		Retry:    &llm.RetryPolicy{},
	})
	hist := []llm.Message{{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}}}
	noRetry := llm.NoRetryPolicy()
	msg, err := client.StreamWithOptions(context.Background(), hist, llm.StreamOptions{
		ServiceTier: llm.ServiceTierPriority,
		Retry:       &noRetry,
	}, llm.StreamCallbacks{})
	if err != nil {
		t.Fatalf("StreamWithOptions failed after service_tier fallback: %v", err)
	}
	if msg.StopReason != llm.StopDone {
		t.Fatalf("stopReason = %q, want %q", msg.StopReason, llm.StopDone)
	}
	if len(payloads) != 2 {
		t.Fatalf("expected 2 requests (reject + retry), got %d", len(payloads))
	}
	if payloads[0]["service_tier"] != "priority" {
		t.Fatalf("first request service_tier = %v, want priority", payloads[0]["service_tier"])
	}
	if _, exists := payloads[1]["service_tier"]; exists {
		t.Fatalf("retry request should omit dropped service_tier, got %v", payloads[1]["service_tier"])
	}
}

func TestOpenAIChatServiceTierPayload(t *testing.T) {
	llm.ResetCompatForTest()
	defer llm.ResetCompatForTest()

	var payloads []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		_ = json.Unmarshal(body, &decoded)
		payloads = append(payloads, decoded)

		w.Header().Set("content-type", "text/event-stream")
		_, _ = w.Write([]byte(
			"data: {\"choices\":[{\"delta\":{\"content\":\"hi\"},\"finish_reason\":\"stop\"}]}\n\n" +
				"data: [DONE]\n\n",
		))
	}))
	defer srv.Close()

	client := NewOpenAIChat(OpenAIChatConfig{
		BaseURL:  srv.URL,
		APIKey:   "test-key",
		Provider: "openai-chat",
		Model:    "gpt-5.4",
	})
	hist := []llm.Message{{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}}}
	noRetry := llm.NoRetryPolicy()

	if _, err := client.StreamWithOptions(context.Background(), hist, llm.StreamOptions{
		ServiceTier: llm.ServiceTierPriority,
		Retry:       &noRetry,
	}, llm.StreamCallbacks{}); err != nil {
		t.Fatalf("priority chat stream failed: %v", err)
	}
	if _, err := client.StreamWithOptions(context.Background(), hist, llm.StreamOptions{
		ServiceTier: llm.ServiceTierStandard,
		Retry:       &noRetry,
	}, llm.StreamCallbacks{}); err != nil {
		t.Fatalf("standard chat stream failed: %v", err)
	}
	if len(payloads) != 2 {
		t.Fatalf("expected 2 requests, got %d", len(payloads))
	}
	if payloads[0]["service_tier"] != "priority" {
		t.Fatalf("priority request service_tier = %v, want priority", payloads[0]["service_tier"])
	}
	if _, exists := payloads[1]["service_tier"]; exists {
		t.Fatalf("standard request should omit service_tier, got %v", payloads[1]["service_tier"])
	}
}
