// openai_wire.go 提供 OpenAI Chat Completions 与 Responses 协议共享的消息编码、tool_result 多模态图片适配与 Data URI 辅助。
package openai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

func encodeOpenAIChatMessages(system string, history []llm.Message, mediaDir string, supportsImages bool) ([]map[string]any, error) {
	return encodeOpenAIChatMessagesCompat(system, history, mediaDir, supportsImages, "", llm.ReasoningReplayAll, false, nil)
}

// pruneChatEmptyAssistants 裁掉无有效文本也无工具调用的纯思考助手轮及其紧随的 synthetic 提示消息，
// 避免 Chat Completions 发送空 content 助手消息或残余孤立 synthetic user 触发网关 400。
func pruneChatEmptyAssistants(messages []llm.Message) []llm.Message {
	out := make([]llm.Message, 0, len(messages))
	droppedEmpty := make(map[int]bool)
	for i, msg := range messages {
		switch msg.Role {
		case llm.RoleAssistant:
			hasText := false
			hasTools := false
			for _, c := range msg.Content {
				if c.Type == "text" && strings.TrimSpace(c.Text) != "" {
					hasText = true
				} else if c.Type == "tool_use" && c.ID != "" && c.Name != "" {
					hasTools = true
				}
			}
			if !hasText && !hasTools {
				droppedEmpty[i] = true
				continue
			}
		case llm.RoleUser:
			if droppedEmpty[i-1] && msg.Synthetic {
				hasToolResult := false
				for _, c := range msg.Content {
					if c.Type == "tool_result" {
						hasToolResult = true
						break
					}
				}
				if !hasToolResult {
					continue
				}
			}
		}
		out = append(out, msg)
	}
	return out
}

func encodeOpenAIChatMessagesCompat(
	system string,
	history []llm.Message,
	mediaDir string,
	supportsImages bool,
	curProvider string,
	replay llm.ReasoningReplay,
	padMissing bool,
	codec *llm.ToolNameCodec,
) ([]map[string]any, error) {
	out := make([]map[string]any, 0, len(history)+1)
	if strings.TrimSpace(system) != "" {
		out = append(out, map[string]any{"role": "system", "content": system})
	}
	for _, msg := range pruneChatEmptyAssistants(llm.SanitizeHistory(history)) {
		switch msg.Role {
		case llm.RoleUser:
			msgImgCount := countOpenAIMessageImages(msg.Content)
			var parts []map[string]any
			var toolResults []llm.Content
			for _, c := range msg.Content {
				switch c.Type {
				case "text":
					if c.Text != "" {
						parts = append(parts, map[string]any{"type": "text", "text": c.Text})
					}
				case "image":
					if !supportsImages {
						parts = append(parts, map[string]any{"type": "text", "text": llm.VisionOmittedPlaceholder})
						continue
					}
					dataURI, _, err := encodeImageDataURIWithMIME(c, mediaDir, msgImgCount)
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
			var hoistedToolImages []map[string]any
			for _, tr := range toolResults {
				contentText := tr.Result
				if len(tr.Images) > 0 {
					for _, img := range tr.Images {
						if !supportsImages {
							contentText = appendLineText(contentText, llm.VisionOmittedPlaceholder)
							continue
						}
						dataURI, mt, err := encodeImageDataURIWithMIME(img, mediaDir, msgImgCount)
						if err != nil {
							return nil, err
						}
						if dataURI == "" {
							continue
						}
						contentText = appendLineText(contentText, fmt.Sprintf("[image %s: attached in the next message]", mt))
						hoistedToolImages = append(hoistedToolImages, map[string]any{
							"type":      "image_url",
							"image_url": map[string]any{"url": dataURI},
						})
					}
				}
				out = append(out, map[string]any{
					"role":         "tool",
					"tool_call_id": tr.ToolUseID,
					"content":      contentText,
				})
			}
			if len(hoistedToolImages) > 0 {
				imgMsgParts := make([]map[string]any, 0, 1+len(hoistedToolImages)+len(parts))
				imgMsgParts = append(imgMsgParts, map[string]any{
					"type": "text",
					"text": "Image(s) returned by the tool results above:",
				})
				imgMsgParts = append(imgMsgParts, hoistedToolImages...)
				// 若同一条 user 消息既含带图 tool_result 又含用户追问，合并为单条 user 消息避免连续双 user 触网关 400。
				imgMsgParts = append(imgMsgParts, parts...)
				out = append(out, map[string]any{"role": "user", "content": imgMsgParts})
			} else if len(parts) == 1 && parts[0]["type"] == "text" {
				out = append(out, map[string]any{"role": "user", "content": parts[0]["text"]})
			} else if len(parts) > 0 {
				out = append(out, map[string]any{"role": "user", "content": parts})
			}
		case llm.RoleAssistant:
			var text strings.Builder
			var toolCalls []map[string]any
			for _, c := range msg.Content {
				switch c.Type {
				case "text":
					text.WriteString(c.Text)
				case "tool_use":
					if c.ID != "" && c.Name != "" {
						toolCalls = append(toolCalls, map[string]any{
							"id":   c.ID,
							"type": "function",
							"function": map[string]any{
								"name":      codec.Encode(c.Name),
								"arguments": string(llm.ReplayToolArguments(c)),
							},
						})
					}
				}
			}
			if text.Len() == 0 && len(toolCalls) == 0 {
				continue
			}
			item := map[string]any{
				"role":    "assistant",
				"content": text.String(),
			}
			if len(toolCalls) > 0 {
				item["tool_calls"] = toolCalls
			}
			attachChatAssistantReasoning(item, msg, curProvider, len(toolCalls) > 0, replay, padMissing)
			out = append(out, item)
		}
	}
	return out, nil
}

type responsesInputEncodeOpts struct {
	mediaDir         string
	supportsImages   bool
	liftedImages     bool
	toolNamespace    string
	curProvider      string
	curModel         string
	replay           llm.ReasoningReplay
	toolPairing      string
	leadingReasoning bool
	codec            *llm.ToolNameCodec
}

func isUnfinishedResponsesReasoning(msg llm.Message, blockIdx int) bool {
	if msg.StopReason != llm.StopAborted && msg.StopReason != llm.StopError {
		return false
	}
	return blockIdx == len(msg.Content)-1 && msg.Content[blockIdx].Type == "thinking"
}

func validResponsesMessagePhase(phase string) string {
	switch phase {
	case "commentary", "final_answer":
		return phase
	default:
		return ""
	}
}

func encodeOpenAIResponsesInput(history []llm.Message, mediaDir string, supportsImages bool, imageMode string, toolNamespace string) ([]map[string]any, error) {
	items, _, err := encodeOpenAIResponsesInputCompat(history, responsesInputEncodeOpts{
		mediaDir:       mediaDir,
		supportsImages: supportsImages,
		liftedImages:   strings.EqualFold(strings.TrimSpace(imageMode), "lifted"),
		toolNamespace:  toolNamespace,
		replay:         llm.ReasoningReplayAll,
		toolPairing:    responsesPairingGrouped,
	})
	return items, err
}

func encodeOpenAIResponsesInputCompat(
	history []llm.Message,
	opts responsesInputEncodeOpts,
) ([]map[string]any, bool, error) {
	sanitized := llm.SanitizeHistory(history)
	interleaved := opts.toolPairing == responsesPairingInterleaved
	out := make([]map[string]any, 0, len(sanitized))
	hasInlineToolImage := false

	for idx := 0; idx < len(sanitized); idx++ {
		msg := sanitized[idx]
		switch msg.Role {
		case llm.RoleUser:
			items, inlineImg, err := encodeResponsesUserMessage(msg, opts)
			if err != nil {
				return nil, false, err
			}
			if inlineImg {
				hasInlineToolImage = true
			}
			out = append(out, items...)
		case llm.RoleAssistant:
			// 检查紧跟在后的 user 消息是否承载本轮工具调用的结果，以便在 interleaved 模式下逐个紧邻配对。
			var nextResults map[string]llm.Content
			var nextUser *llm.Message
			if interleaved && idx+1 < len(sanitized) && sanitized[idx+1].Role == llm.RoleUser {
				nextUser = &sanitized[idx+1]
				for _, part := range nextUser.Content {
					if part.Type == "tool_result" && part.ToolUseID != "" {
						if nextResults == nil {
							nextResults = map[string]llm.Content{}
						}
						if _, exists := nextResults[part.ToolUseID]; !exists {
							nextResults[part.ToolUseID] = part
						}
					}
				}
			}
			turnStart := len(out)
			hasReasoning := false
			var parts []map[string]any
			var curPhase string
			var liftedAfter []map[string]any
			consumedResults := map[string]bool{}
			flushAssistantText := func() {
				if len(parts) > 0 {
					msgItem := map[string]any{"type": "message", "role": "assistant", "content": parts}
					if curPhase != "" {
						msgItem["phase"] = curPhase
					}
					out = append(out, msgItem)
					parts = nil
					curPhase = ""
				}
			}
			nextImgCount := 1
			if nextUser != nil {
				nextImgCount = countOpenAIMessageImages(nextUser.Content)
			}
			for blockIdx, c := range msg.Content {
				switch c.Type {
				case "thinking":
					if isUnfinishedResponsesReasoning(msg, blockIdx) {
						continue
					}
					if rItem, ok := encodeResponsesReasoningItem(c, opts.replay, msg.API, msg.Provider, msg.Model, opts.curProvider, opts.curModel); ok {
						flushAssistantText()
						out = append(out, rItem)
						hasReasoning = true
					}
				case "text":
					if c.Text != "" {
						p := validResponsesMessagePhase(c.Phase)
						if len(parts) > 0 && p != curPhase {
							flushAssistantText()
						}
						curPhase = p
						parts = append(parts, map[string]any{"type": "output_text", "text": c.Text})
					}
				case "tool_use":
					if c.ID != "" && c.Name != "" {
						// 保持原始块顺序：先输出之前的助手文本消息，再追加 function_call，避免块序倒置。
						flushAssistantText()
						callItem := map[string]any{
							"type":      "function_call",
							"call_id":   c.ID,
							"name":      opts.codec.Encode(c.Name),
							"arguments": string(llm.ReplayToolArguments(c)),
						}
						if opts.toolNamespace != "" {
							callItem["namespace"] = opts.toolNamespace
						}
						out = append(out, callItem)
						if interleaved && nextResults != nil {
							if tr, ok := nextResults[c.ID]; ok {
								outputVal, extraImgs, inlined, err := encodeResponsesToolResultOutput(tr, opts.mediaDir, responsesImageOpts{
									supportsImages: opts.supportsImages,
									lifted:         opts.liftedImages,
									batchCount:     nextImgCount,
								})
								if err != nil {
									return nil, false, err
								}
								if inlined {
									hasInlineToolImage = true
								}
								out = append(out, map[string]any{
									"type":    "function_call_output",
									"call_id": tr.ToolUseID,
									"output":  outputVal,
								})
								liftedAfter = append(liftedAfter, extraImgs...)
								consumedResults[c.ID] = true
							}
						}
					}
				}
			}
			flushAssistantText()
			if opts.leadingReasoning && opts.replay == llm.ReasoningReplayAll && len(out) > turnStart && !hasReasoning {
				synth := map[string]any{
					"type":    "reasoning",
					"summary": []any{},
					"content": []map[string]any{{"type": "reasoning_text", "text": syntheticLeadingReasoningText}},
				}
				out = append(out[:turnStart], append([]map[string]any{synth}, out[turnStart:]...)...)
			}
			if interleaved && nextUser != nil && len(consumedResults) > 0 {
				items, inlineImg, err := encodeResponsesUserMessageRemainder(*nextUser, opts, consumedResults, liftedAfter)
				if err != nil {
					return nil, false, err
				}
				if inlineImg {
					hasInlineToolImage = true
				}
				out = append(out, items...)
				idx++
			}
		}
	}
	// Responses 协议发出的每一轮都是新请求而非续写助手文本，且部分端点（如 DeepSeek）拒收以助手消息收尾的 input，防御性无条件补引导 user 项。
	if len(out) > 0 {
		last := out[len(out)-1]
		if typ, _ := last["type"].(string); typ == "message" {
			if role, _ := last["role"].(string); role == llm.RoleAssistant {
				out = append(out, map[string]any{
					"type": "message",
					"role": llm.RoleUser,
					"content": []map[string]any{
						{"type": "input_text", "text": continueFromAssistantPrompt},
					},
				})
			}
		}
	}
	return out, hasInlineToolImage, nil
}

func encodeResponsesUserMessage(msg llm.Message, opts responsesInputEncodeOpts) ([]map[string]any, bool, error) {
	return encodeResponsesUserMessageRemainder(msg, opts, nil, nil)
}

func encodeResponsesUserMessageRemainder(
	msg llm.Message,
	opts responsesInputEncodeOpts,
	skipToolResults map[string]bool,
	initialLifted []map[string]any,
) ([]map[string]any, bool, error) {
	msgImgCount := countOpenAIMessageImages(msg.Content)
	var out []map[string]any
	var parts []map[string]any
	liftedImages := append([]map[string]any(nil), initialLifted...)
	hasInlineToolImage := false

	for _, c := range msg.Content {
		switch c.Type {
		case "text":
			if c.Text != "" {
				parts = append(parts, map[string]any{"type": "input_text", "text": c.Text})
			}
		case "image":
			if !opts.supportsImages {
				parts = append(parts, map[string]any{"type": "input_text", "text": llm.ResponsesVisionOmittedPlaceholder})
				continue
			}
			dataURI, _, err := encodeImageDataURIWithMIME(c, opts.mediaDir, msgImgCount)
			if err != nil {
				return nil, false, err
			}
			if dataURI != "" {
				parts = append(parts, map[string]any{"type": "input_image", "image_url": dataURI})
			}
		case "tool_result":
			if c.ToolUseID == "" || skipToolResults[c.ToolUseID] {
				continue
			}
			outputVal, extraImgs, inlined, err := encodeResponsesToolResultOutput(c, opts.mediaDir, responsesImageOpts{
				supportsImages: opts.supportsImages,
				lifted:         opts.liftedImages,
				batchCount:     msgImgCount,
			})
			if err != nil {
				return nil, false, err
			}
			if inlined {
				hasInlineToolImage = true
			}
			out = append(out, map[string]any{
				"type":    "function_call_output",
				"call_id": c.ToolUseID,
				"output":  outputVal,
			})
			liftedImages = append(liftedImages, extraImgs...)
		}
	}
	if len(liftedImages) > 0 {
		msgParts := make([]map[string]any, 0, 1+len(liftedImages)+len(parts))
		msgParts = append(msgParts, map[string]any{
			"type": "input_text",
			"text": "Image(s) returned by the tool results above:",
		})
		msgParts = append(msgParts, liftedImages...)
		msgParts = append(msgParts, parts...)
		out = append(out, map[string]any{"type": "message", "role": "user", "content": msgParts})
	} else if len(parts) > 0 {
		out = append(out, map[string]any{"type": "message", "role": "user", "content": parts})
	}
	return out, hasInlineToolImage, nil
}

func countOpenAIMessageImages(parts []llm.Content) int {
	n := 0
	for _, p := range parts {
		if p.Type == "image" {
			n++
		} else if p.Type == "tool_result" {
			n += len(p.Images)
		}
	}
	return max(1, n)
}

type responsesImageOpts struct {
	supportsImages bool
	lifted         bool
	batchCount     int
}

func encodeResponsesToolResultOutput(tr llm.Content, mediaDir string, opts responsesImageOpts) (any, []map[string]any, bool, error) {
	if len(tr.Images) == 0 {
		return tr.Result, nil, false, nil
	}
	if !opts.supportsImages {
		text := tr.Result
		for range tr.Images {
			text = appendLineText(text, llm.ResponsesVisionOmittedPlaceholder)
		}
		return text, nil, false, nil
	}
	if opts.lifted {
		text := tr.Result
		var hoisted []map[string]any
		for _, img := range tr.Images {
			dataURI, mt, err := encodeImageDataURIWithMIME(img, mediaDir, opts.batchCount)
			if err != nil {
				return nil, nil, false, err
			}
			if dataURI == "" {
				continue
			}
			text = appendLineText(text, fmt.Sprintf("[image %s: attached in the next message]", mt))
			hoisted = append(hoisted, map[string]any{"type": "input_image", "image_url": dataURI})
		}
		return text, hoisted, false, nil
	}

	var items []map[string]any
	if tr.Result != "" {
		items = append(items, map[string]any{"type": "input_text", "text": tr.Result})
	}
	hasImage := false
	for _, img := range tr.Images {
		dataURI, _, err := encodeImageDataURIWithMIME(img, mediaDir, opts.batchCount)
		if err != nil {
			return nil, nil, false, err
		}
		if dataURI == "" {
			continue
		}
		hasImage = true
		items = append(items, map[string]any{"type": "input_image", "image_url": dataURI})
	}
	if !hasImage {
		return tr.Result, nil, false, nil
	}
	return items, nil, true, nil
}

func encodeImageDataURIWithMIME(part llm.Content, mediaDir string, batchCount int) (string, string, error) {
	mt, data, err := llm.ResolveWireImageBase64Budget(part, mediaDir, batchCount)
	if err != nil || data == "" {
		return "", "", err
	}
	return "data:" + mt + ";base64," + data, mt, nil
}

func appendLineText(base, extra string) string {
	if base == "" {
		return extra
	}
	return base + "\n" + extra
}

func combineSSEErrorMessage(errCode, errType, message string) string {
	msg := strings.TrimSpace(message)
	if errType == "" || strings.EqualFold(errCode, errType) || strings.Contains(strings.ToLower(msg), strings.ToLower(errType)) {
		return msg
	}
	if msg == "" {
		return errType
	}
	return errType + ": " + msg
}

type httpStatusCoder interface {
	HTTPStatusCode() int
}

func resolveResponsesBearer(ctx context.Context, staticKey string, source func(context.Context) (string, error)) (string, error) {
	if source == nil {
		return staticKey, nil
	}
	tok, err := source(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		var urlErr *url.Error
		if errors.As(err, &urlErr) || errors.Is(err, context.DeadlineExceeded) {
			return "", llm.ClassifyTransportError(err)
		}
		var statusErr httpStatusCoder
		if errors.As(err, &statusErr) {
			code := statusErr.HTTPStatusCode()
			if code == http.StatusTooManyRequests || code >= 500 {
				return "", llm.ClassifyHTTPFailure(code, http.StatusText(code), nil, err.Error())
			}
		}
		return "", llm.Failure{Kind: llm.FailureFatal, Summary: locales.LlmAuthFailed(http.StatusUnauthorized), Detail: err.Error(), StatusCode: http.StatusUnauthorized}
	}
	return strings.TrimSpace(tok), nil
}

func buildResponsesToolsPayload(tools []llm.ToolDefinition, isChatGPTPlan bool, codec *llm.ToolNameCodec) []map[string]any {
	if len(tools) == 0 {
		return nil
	}
	wireTools := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		wireTools = append(wireTools, map[string]any{
			"type":        "function",
			"name":        codec.Encode(t.Name),
			"description": t.Description,
			"parameters":  llm.HoistLocalRefs(llm.CanonicalizeSchema(t.InputSchema)),
			"strict":      false,
		})
	}
	if isChatGPTPlan {
		return []map[string]any{{
			"type":        "namespace",
			"name":        "plume",
			"description": "Tools available in this Plume session.",
			"tools":       wireTools,
		}}
	}
	return wireTools
}
