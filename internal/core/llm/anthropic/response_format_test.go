package anthropic

import (
	"context"
	"encoding/json"
	"io"
	"testing"

	"plume/internal/core/llm"
)

func TestAnthropicResponseFormatAndCompatDrop(t *testing.T) {
	llm.ResetCompatForTest()
	defer llm.ResetCompatForTest()

	schema := json.RawMessage(`{"type":"object","properties":{"answer":{"type":"string"}},"required":["answer"]}`)
	opts := llm.StreamOptions{
		ResponseFormat: &llm.ResponseFormat{
			Type:   "json_schema",
			Name:   "ans",
			Schema: schema,
			Strict: true,
		},
	}
	history := []llm.Message{{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}}}

	client := NewAnthropic(AnthropicConfig{BaseURL: "https://api.example.com", Model: "claude-sonnet", Provider: "anthropic"})
	ep := client.compatEndpoint()
	req, sent, err := client.newRequestCompat(context.Background(), ep, history, opts, llm.NewToolNameCodec(nil, history), thinkingReplaySignedOnly, nil)
	if err != nil {
		t.Fatalf("anthropic newRequestCompat failed: %v", err)
	}
	if !sent.ResponseFormat {
		t.Fatalf("expected sent.ResponseFormat=true")
	}
	body, _ := io.ReadAll(req.Body)
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	outCfg, _ := payload["output_config"].(map[string]any)
	fmtObj, _ := outCfg["format"].(map[string]any)
	if fmtObj["type"] != "json_schema" {
		t.Fatalf("expected output_config.format.type=json_schema, got %+v", payload["output_config"])
	}

	if !llm.LearnDroppedParamFor(ep, "output_config.format is not supported", &sent, anthropicDroppedParamsAllowlist...) {
		t.Fatalf("expected LearnDroppedParamFor to learn ParamResponseFormat")
	}
	req2, sent2, err := client.newRequestCompat(context.Background(), ep, history, opts, llm.NewToolNameCodec(nil, history), thinkingReplaySignedOnly, nil)
	if err != nil {
		t.Fatalf("anthropic retry newRequestCompat failed: %v", err)
	}
	if sent2.ResponseFormat {
		t.Fatalf("expected response format dropped after 400 learning")
	}
	body2, _ := io.ReadAll(req2.Body)
	var payload2 map[string]any
	_ = json.Unmarshal(body2, &payload2)
	if _, exists := payload2["output_config"]; exists {
		t.Fatalf("expected output_config omitted after drop, got %+v", payload2["output_config"])
	}
}
