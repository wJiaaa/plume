// provider_id_propagation_test.go 验证 Anthropic 自定义中转商流式响应保留真实 Provider ID。
package ops_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/core/llm/ops"
)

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

	c := ops.NewProviderClient(llm.ProviderConfig{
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
