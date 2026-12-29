package openai

import (
	"context"
	"encoding/json"
	"io"
	"testing"

	"plume/internal/core/llm"
)

func TestOpenAIChatAndResponsesEncodeResponseFormatAndCompatDrop(t *testing.T) {
	llm.ResetCompatForTest()
	defer llm.ResetCompatForTest()

	schema := json.RawMessage(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"]}`)
	opts := llm.StreamOptions{
		ResponseFormat: &llm.ResponseFormat{
			Type:   "json_schema",
			Name:   "check",
			Schema: schema,
			Strict: true,
		},
	}
	history := []llm.Message{{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "hi"}}}}

	// 1. OpenAI Chat 编码 response_format
	chat := NewOpenAIChat(OpenAIChatConfig{BaseURL: "https://api.example.com", Model: "gpt-4o", Provider: "openai"})
	req, sent, err := chat.newRequestCompat(context.Background(), "openai", history, opts, llm.NewToolNameCodec(nil, history), nil)
	if err != nil {
		t.Fatalf("chat newRequestCompat failed: %v", err)
	}
	if !sent.ResponseFormat {
		t.Fatalf("expected sent.ResponseFormat=true for chat")
	}
	body, _ := io.ReadAll(req.Body)
	var chatPayload map[string]any
	if err := json.Unmarshal(body, &chatPayload); err != nil {
		t.Fatalf("unmarshal chat payload: %v", err)
	}
	rf, _ := chatPayload["response_format"].(map[string]any)
	if rf["type"] != "json_schema" {
		t.Fatalf("expected chat response_format.type=json_schema, got %+v", chatPayload["response_format"])
	}

	// 触发 400 降级后不再发送 response_format
	epChat := chat.compatEndpoint("openai")
	if !llm.LearnDroppedParamFor(epChat, "response_format is not supported by this model", &sent, chatDroppedParamsAllowlist...) {
		t.Fatalf("expected LearnDroppedParamFor to learn ParamResponseFormat")
	}
	req2, sent2, err := chat.newRequestCompat(context.Background(), "openai", history, opts, llm.NewToolNameCodec(nil, history), nil)
	if err != nil {
		t.Fatalf("chat newRequestCompat retry failed: %v", err)
	}
	if sent2.ResponseFormat {
		t.Fatalf("expected response_format dropped after learning")
	}
	body2, _ := io.ReadAll(req2.Body)
	var chatPayload2 map[string]any
	_ = json.Unmarshal(body2, &chatPayload2)
	if _, exists := chatPayload2["response_format"]; exists {
		t.Fatalf("expected response_format omitted after drop, got %+v", chatPayload2["response_format"])
	}

	// 2. OpenAI Responses 编码 text.format
	respClient := NewOpenAIResponses(OpenAIResponsesConfig{BaseURL: "https://api.example.com", Model: "gpt-5", Provider: "openai"})
	rReq, rSent, err := respClient.newRequestCompat(context.Background(), "openai", history, opts, llm.NewToolNameCodec(nil, history), nil)
	if err != nil {
		t.Fatalf("responses newRequestCompat failed: %v", err)
	}
	if !rSent.ResponseFormat {
		t.Fatalf("expected sent.ResponseFormat=true for responses")
	}
	rBody, _ := io.ReadAll(rReq.Body)
	var rPayload map[string]any
	if err := json.Unmarshal(rBody, &rPayload); err != nil {
		t.Fatalf("unmarshal responses payload: %v", err)
	}
	textObj, _ := rPayload["text"].(map[string]any)
	fmtObj, _ := textObj["format"].(map[string]any)
	if fmtObj["type"] != "json_schema" || fmtObj["name"] != "check" {
		t.Fatalf("expected responses text.format json_schema, got %+v", rPayload["text"])
	}
}
