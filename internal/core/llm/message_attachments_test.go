package llm_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/core/llm/anthropic"
	"plume/internal/core/llm/openai"
)

type attRoundTripFunc func(*http.Request) (*http.Response, error)

func (f attRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func attFakeResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestMessageAttachmentsJSONRoundTrip(t *testing.T) {
	withAtt := llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: "请查看附件"}},
		Timestamp: 1700000000000,
		Attachments: []llm.FileAttachment{
			{Name: "notes.md", Path: "/tmp/work/notes.md"},
		},
	}
	raw, err := json.Marshal(withAtt)
	if err != nil {
		t.Fatalf("序列化含 Attachments 消息失败: %v", err)
	}
	if !strings.Contains(string(raw), `"attachments"`) {
		t.Fatalf("序列化结果应保留 attachments 字段: %s", string(raw))
	}
	var decoded llm.Message
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("反序列化失败: %v", err)
	}
	if len(decoded.Attachments) != 1 || decoded.Attachments[0].Name != "notes.md" || decoded.Attachments[0].Path != "/tmp/work/notes.md" {
		t.Fatalf("反序列化后 Attachments 不一致: %+v", decoded.Attachments)
	}

	withoutAtt := llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: "无附件"}},
		Timestamp: 1700000000001,
	}
	rawEmpty, err := json.Marshal(withoutAtt)
	if err != nil {
		t.Fatalf("序列化无 Attachments 消息失败: %v", err)
	}
	if strings.Contains(string(rawEmpty), `"attachments"`) {
		t.Fatalf("空 Attachments 应由 omitempty 省略: %s", string(rawEmpty))
	}
}

func TestWireEncodersExcludeMessageAttachments(t *testing.T) {
	const secretPath = "/Users/demo/private/secret-reference.txt"
	history := []llm.Message{
		{
			Role:      llm.RoleUser,
			Content:   []llm.Content{{Type: "text", Text: "帮我总结这份文档"}},
			Timestamp: 1700000000000,
			Attachments: []llm.FileAttachment{
				{Name: "secret-reference.txt", Path: secretPath},
			},
		},
		{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: "好的，请说具体问题。"}},
			StopReason: llm.StopDone,
			Timestamp:  1700000001000,
		},
		{
			Role:      llm.RoleUser,
			Content:   []llm.Content{{Type: "text", Text: "列出核心结论"}},
			Timestamp: 1700000002000,
			Attachments: []llm.FileAttachment{
				{Name: "second.go", Path: "/Users/demo/private/second.go"},
			},
		},
	}

	assertCleanWireBody := func(t *testing.T, proto string, raw []byte) {
		t.Helper()
		body := string(raw)
		if len(raw) == 0 {
			t.Fatalf("%s 未捕获到请求体", proto)
		}
		if strings.Contains(body, `"attachments"`) {
			t.Fatalf("%s 请求体不应包含 attachments 字段: %s", proto, body)
		}
		if strings.Contains(body, secretPath) || strings.Contains(body, "/Users/demo/private/second.go") {
			t.Fatalf("%s 请求体不应泄露本地附件路径: %s", proto, body)
		}
	}

	t.Run("Anthropic", func(t *testing.T) {
		var rawBody []byte
		client := &http.Client{Transport: attRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			rawBody, _ = io.ReadAll(r.Body)
			return attFakeResponse(http.StatusOK,
				"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"ok\"}}\n\n"+
					"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n"), nil
		})}
		model := anthropic.NewAnthropic(anthropic.AnthropicConfig{
			BaseURL: "https://api.example.com/v1",
			APIKey:  "k",
			Model:   "claude-sonnet-4",
			Client:  client,
		})
		if _, err := model.StreamWithOptions(context.Background(), history, llm.StreamOptions{}, llm.StreamCallbacks{}); err != nil {
			t.Fatalf("Anthropic StreamWithOptions 失败: %v", err)
		}
		assertCleanWireBody(t, "Anthropic", rawBody)
	})

	t.Run("OpenAIChat", func(t *testing.T) {
		var rawBody []byte
		client := &http.Client{Transport: attRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			rawBody, _ = io.ReadAll(r.Body)
			return attFakeResponse(http.StatusOK,
				"data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"), nil
		})}
		model := openai.NewOpenAIChat(openai.OpenAIChatConfig{
			BaseURL: "https://api.example.com/v1",
			APIKey:  "k",
			Model:   "gpt-4o",
			Client:  client,
		})
		if _, err := model.StreamWithOptions(context.Background(), history, llm.StreamOptions{}, llm.StreamCallbacks{}); err != nil {
			t.Fatalf("OpenAIChat StreamWithOptions 失败: %v", err)
		}
		assertCleanWireBody(t, "OpenAIChat", rawBody)
	})

	t.Run("OpenAIResponses", func(t *testing.T) {
		var rawBody []byte
		client := &http.Client{Transport: attRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			rawBody, _ = io.ReadAll(r.Body)
			return attFakeResponse(http.StatusOK,
				"event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\n"+
					"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n"), nil
		})}
		model := openai.NewOpenAIResponses(openai.OpenAIResponsesConfig{
			BaseURL: "https://api.example.com/v1",
			APIKey:  "k",
			Model:   "gpt-5",
			Client:  client,
		})
		if _, err := model.StreamWithOptions(context.Background(), history, llm.StreamOptions{}, llm.StreamCallbacks{}); err != nil {
			t.Fatalf("OpenAIResponses StreamWithOptions 失败: %v", err)
		}
		assertCleanWireBody(t, "OpenAIResponses", rawBody)
	})
}

func TestCloneMessageDeepIsolatesAllFields(t *testing.T) {
	orig := llm.Message{
		Role:        llm.RoleAssistant,
		Usage:       &llm.Usage{Input: 10, Output: 20, CacheRead: 5, CacheWrite: 3, Total: 38},
		FileChanges: &llm.FileChangeRef{IDs: []string{"id-1"}, Paths: []string{"x.go"}, Warning: "w"},
		Attachments: []llm.FileAttachment{{Name: "a.txt", Path: "/tmp/a.txt"}},
		Content: []llm.Content{{
			Type:          "tool_result",
			Phase:         "commentary",
			Redacted:      true,
			StartedAt:     1234,
			Input:         json.RawMessage(`{"a":1}`),
			Details:       json.RawMessage(`{"b":2}`),
			ResolvedName:  "read",
			ResolvedInput: json.RawMessage(`{"path":"x.go"}`),
			Changes:       &llm.FileChangeRef{IDs: []string{"c-1"}, Paths: []string{"y.go"}},
			Images: []llm.Content{{
				Type:          "image",
				Data:          "raw-img",
				ResolvedInput: json.RawMessage(`{"nested":true}`),
				Changes:       &llm.FileChangeRef{IDs: []string{"img-1"}},
			}},
		}},
	}

	cp := llm.CloneMessage(orig)
	cp.Usage.Input = 999
	cp.FileChanges.IDs[0] = "mut"
	cp.FileChanges.Paths[0] = "mut.go"
	cp.Attachments[0].Name = "mut.txt"
	cp.Content[0].Input[0] = 'X'
	cp.Content[0].Details[0] = 'Y'
	cp.Content[0].ResolvedInput[0] = 'Z'
	cp.Content[0].Changes.IDs[0] = "mut-c"
	cp.Content[0].Images[0].Data = "mut-img"
	cp.Content[0].Images[0].ResolvedInput[0] = 'Q'
	cp.Content[0].Images[0].Changes.IDs[0] = "mut-img-1"

	if orig.Usage.Input != 10 || orig.FileChanges.IDs[0] != "id-1" || orig.FileChanges.Paths[0] != "x.go" || orig.Attachments[0].Name != "a.txt" {
		t.Fatalf("CloneMessage 顶层引用字段串写：%+v", orig)
	}
	c0 := orig.Content[0]
	if string(c0.Input) != `{"a":1}` || string(c0.Details) != `{"b":2}` || string(c0.ResolvedInput) != `{"path":"x.go"}` || c0.Changes.IDs[0] != "c-1" {
		t.Fatalf("CloneMessage Content 嵌套字段串写：%+v", c0)
	}
	if c0.Images[0].Data != "raw-img" || string(c0.Images[0].ResolvedInput) != `{"nested":true}` || c0.Images[0].Changes.IDs[0] != "img-1" {
		t.Fatalf("CloneMessage Images 递归字段串写：%+v", c0.Images[0])
	}
	if llm.CloneMessages(nil) != nil || llm.CloneFileChangeRef(nil) != nil {
		t.Fatal("nil 输入应返回 nil")
	}
}
