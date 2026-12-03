// openai_wire.go 提供 OpenAI Chat Completions 与 Responses 协议共享的消息编码与图片 Data URI 工具。
package llm

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"plume/internal/locales"
)

func encodeOpenAIChatMessages(system string, history []Message, mediaDir string) ([]map[string]any, error) {
	out := make([]map[string]any, 0, len(history)+1)
	if strings.TrimSpace(system) != "" {
		out = append(out, map[string]any{"role": "system", "content": system})
	}
	for _, msg := range SanitizeHistory(history) {
		switch msg.Role {
		case RoleUser:
			var parts []map[string]any
			var toolResults []Content
			for _, c := range msg.Content {
				switch c.Type {
				case "text":
					if c.Text != "" {
						parts = append(parts, map[string]any{"type": "text", "text": c.Text})
					}
				case "image":
					dataURI, err := encodeImageDataURI(c, mediaDir)
					if err != nil {
						return nil, err
					}
					if dataURI != "" {
						parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{"url": dataURI}})
					}
				case "tool_result":
					if c.ToolUseID != "" {
						toolResults = append(toolResults, c)
					}
				}
			}
			for _, tr := range toolResults {
				out = append(out, map[string]any{
					"role":         "tool",
					"tool_call_id": tr.ToolUseID,
					"content":      tr.Result,
				})
			}
			if len(parts) == 1 && parts[0]["type"] == "text" {
				out = append(out, map[string]any{"role": "user", "content": parts[0]["text"]})
			} else if len(parts) > 0 {
				out = append(out, map[string]any{"role": "user", "content": parts})
			}
		case RoleAssistant:
			var text strings.Builder
			var toolCalls []map[string]any
			for _, c := range msg.Content {
				switch c.Type {
				case "text":
					text.WriteString(c.Text)
				case "tool_use":
					if c.ID != "" && c.Name != "" {
						args := strings.TrimSpace(string(c.Input))
						if args == "" || !json.Valid([]byte(args)) {
							args = "{}"
						}
						toolCalls = append(toolCalls, map[string]any{
							"id":   c.ID,
							"type": "function",
							"function": map[string]any{
								"name":      c.Name,
								"arguments": args,
							},
						})
					}
				}
			}
			if text.Len() == 0 && len(toolCalls) == 0 {
				continue
			}
			item := map[string]any{"role": "assistant"}
			if text.Len() > 0 {
				item["content"] = text.String()
			} else {
				item["content"] = nil
			}
			if len(toolCalls) > 0 {
				item["tool_calls"] = toolCalls
			}
			out = append(out, item)
		}
	}
	return out, nil
}

func encodeOpenAIResponsesInput(history []Message, mediaDir string) ([]map[string]any, error) {
	var out []map[string]any
	for _, msg := range SanitizeHistory(history) {
		switch msg.Role {
		case RoleUser:
			var parts []map[string]any
			for _, c := range msg.Content {
				switch c.Type {
				case "text":
					if c.Text != "" {
						parts = append(parts, map[string]any{"type": "input_text", "text": c.Text})
					}
				case "image":
					dataURI, err := encodeImageDataURI(c, mediaDir)
					if err != nil {
						return nil, err
					}
					if dataURI != "" {
						parts = append(parts, map[string]any{"type": "input_image", "image_url": dataURI})
					}
				case "tool_result":
					if c.ToolUseID != "" {
						out = append(out, map[string]any{
							"type":    "function_call_output",
							"call_id": c.ToolUseID,
							"output":  c.Result,
						})
					}
				}
			}
			if len(parts) > 0 {
				out = append(out, map[string]any{"type": "message", "role": "user", "content": parts})
			}
		case RoleAssistant:
			var parts []map[string]any
			for _, c := range msg.Content {
				switch c.Type {
				case "text":
					if c.Text != "" {
						parts = append(parts, map[string]any{"type": "output_text", "text": c.Text})
					}
				case "tool_use":
					if c.ID != "" && c.Name != "" {
						args := strings.TrimSpace(string(c.Input))
						if args == "" || !json.Valid([]byte(args)) {
							args = "{}"
						}
						out = append(out, map[string]any{
							"type":      "function_call",
							"call_id":   c.ID,
							"name":      c.Name,
							"arguments": args,
						})
					}
				}
			}
			if len(parts) > 0 {
				out = append(out, map[string]any{"type": "message", "role": "assistant", "content": parts})
			}
		}
	}
	return out, nil
}

func encodeImageDataURI(part Content, mediaDir string) (string, error) {
	data := part.Data
	if data == "" && part.Path != "" && mediaDir != "" {
		raw, err := os.ReadFile(filepath.Join(mediaDir, filepath.Base(part.Path)))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return "", nil
			}
			return "", locales.Wrap(locales.LlmReadImageFailed(err.Error()), err)
		}
		data = base64.StdEncoding.EncodeToString(raw)
	}
	if data == "" {
		return "", nil
	}
	mt := part.MediaType
	if mt == "" {
		mt = "image/png"
	}
	return "data:" + mt + ";base64," + data, nil
}
