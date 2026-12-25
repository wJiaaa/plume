// openai_chat_delta.go 实现 OpenAI Chat Completions 入站分片的多厂商方言解码：
// finish_reason 归一化、DeepSeek 特殊 token 剥离、数组形态 content、重发/对象形态工具参数合并与非标流错误识别。
package openai

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

var (
	reDeepseekToken        = regexp.MustCompile(`<(?:｜|\|)[A-Za-z0-9_.｜|▁]{1,64}(?:｜|\|)>`)
	reDeepseekTokenAtStart = regexp.MustCompile(`^\s*<(?:｜|\|)[A-Za-z0-9_.｜|▁]{1,64}(?:｜|\|)>`)
	reDeepseekTokenAtEnd   = regexp.MustCompile(`<(?:｜|\|)[A-Za-z0-9_.｜|▁]{1,64}(?:｜|\|)>\s*$`)

	reChatFailedFinish   = regexp.MustCompile(`error|fail|abort|cancel|interrupt|timeout|timed_out|exceeded|insufficient|unavailable|overload|malformed|unexpected|^other$`)
	reChatFilteredFinish = regexp.MustCompile(`filter|safety|sensitive|recitation|prohibited|blocklist|spii|moderat`)
)

func stripDeepseekTokens(text string) string {
	stripped := reDeepseekToken.ReplaceAllString(text, "")
	if stripped == text {
		return text
	}
	if reDeepseekTokenAtStart.MatchString(text) {
		stripped = strings.TrimLeft(stripped, " \t\r\n")
	}
	if reDeepseekTokenAtEnd.MatchString(text) {
		stripped = strings.TrimRight(stripped, " \t\r\n")
	}
	return stripped
}

func trailingPartialDeepseekToken(text string) string {
	bestIdx := -1
	for _, delim := range []string{"<｜", "<|"} {
		if idx := strings.LastIndex(text, delim); idx > bestIdx {
			bestIdx = idx
		}
	}
	if bestIdx < 0 {
		if strings.HasSuffix(text, "<") {
			return "<"
		}
		return ""
	}
	tail := text[bestIdx:]
	if strings.Contains(tail, "｜>") || strings.Contains(tail, "|>") || len(tail) > 256 {
		return ""
	}
	return tail
}

func dedupChatReasoningDelta(accum, delta string, textStarted bool, snapshotMode *bool) string {
	if delta == "" {
		return ""
	}
	if accum == "" {
		return delta
	}
	// 部分兼容宿主（如 MiniMax）每次分片重发完整推理快照：
	// 未锁定快照且正文未开始前要求严格更长，避免误吞正常流里连续 "\n"+"\n" 或 "1"+"1" 等同长重复分片。
	if *snapshotMode || textStarted {
		if len(delta) >= len(accum) && strings.HasPrefix(delta, accum) {
			return delta[len(accum):]
		}
		return delta
	}
	if len(delta) > len(accum) && strings.HasPrefix(delta, accum) {
		*snapshotMode = true
		return delta[len(accum):]
	}
	return delta
}

func extractChatDeltaContent(raw json.RawMessage) (text, thinking string) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", ""
	}
	if trimmed[0] == '"' {
		var s string
		if json.Unmarshal(trimmed, &s) == nil {
			return s, ""
		}
		return "", ""
	}
	var items []any
	if trimmed[0] == '[' {
		if json.Unmarshal(trimmed, &items) != nil {
			return "", ""
		}
	} else if trimmed[0] == '{' {
		var single any
		if json.Unmarshal(trimmed, &single) != nil {
			return "", ""
		}
		items = []any{single}
	}
	var textBuf, thinkBuf strings.Builder
	for _, item := range items {
		switch v := item.(type) {
		case string:
			textBuf.WriteString(v)
		case map[string]any:
			typ, _ := v["type"].(string)
			switch typ {
			case "text", "output_text", "":
				if s, ok := v["text"].(string); ok {
					textBuf.WriteString(s)
				}
			case "thinking", "reasoning":
				if s, ok := v["thinking"].(string); ok {
					thinkBuf.WriteString(s)
				} else if s, ok := v["text"].(string); ok {
					thinkBuf.WriteString(s)
				} else if sub, ok := v["thinking"].([]any); ok {
					for _, child := range sub {
						if cm, ok := child.(map[string]any); ok {
							if s, ok := cm["text"].(string); ok {
								thinkBuf.WriteString(s)
							}
						}
					}
				}
			}
		}
	}
	return textBuf.String(), thinkBuf.String()
}

func isWholeJSONObjectString(s string) bool {
	trimmed := strings.TrimSpace(s)
	return len(trimmed) >= 2 && trimmed[0] == '{' && json.Valid([]byte(trimmed))
}

func mergeChatToolArguments(existing string, objMap map[string]any, raw json.RawMessage) (nextText string, deltaText string, nextObj map[string]any) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return existing, "", objMap
	}
	if trimmed[0] == '"' {
		var frag string
		if json.Unmarshal(trimmed, &frag) != nil || frag == "" {
			return existing, "", objMap
		}
		// 若宿主尾帧重发完整 JSON 快照，直接替换而不重复拼成 {...}{...}。
		if existing != "" && len(frag) >= len(existing) && strings.HasPrefix(frag, existing) &&
			isWholeJSONObjectString(existing) && isWholeJSONObjectString(frag) {
			return frag, frag[len(existing):], objMap
		}
		return existing + frag, frag, objMap
	}
	if trimmed[0] == '{' {
		var chunk map[string]any
		if json.Unmarshal(trimmed, &chunk) == nil && chunk != nil {
			merged := make(map[string]any, len(objMap)+len(chunk))
			for k, v := range objMap {
				merged[k] = v
			}
			for k, v := range chunk {
				merged[k] = v
			}
			b, err := json.Marshal(merged)
			if err == nil {
				s := string(b)
				return s, s, merged
			}
		}
	}
	s := string(trimmed)
	return existing + s, s, objMap
}

// isHTTPErrorCode 仅把 HTTP 错误码区间（400–599）视为流内错误，避免误杀携带 1/10000/"SUCCESS" 等自定义心跳码的健康流。
func isHTTPErrorCode(v any) bool {
	switch c := v.(type) {
	case float64:
		return c >= 400 && c <= 599 && c == float64(int(c))
	case string:
		s := strings.TrimSpace(c)
		if s == "" {
			return false
		}
		n, err := strconv.Atoi(s)
		return err == nil && n >= 400 && n <= 599
	default:
		return false
	}
}

func extractChatStreamError(raw []byte, sseEvent string, hasChoices bool) (errType, errMsg string, isErr bool) {
	var top map[string]any
	if json.Unmarshal(raw, &top) != nil || top == nil {
		return "", "", false
	}
	if errVal, exists := top["error"]; exists && errVal != nil {
		switch e := errVal.(type) {
		case string:
			if strings.TrimSpace(e) != "" {
				return "", strings.TrimSpace(e), true
			}
		case map[string]any:
			t, _ := e["type"].(string)
			m, _ := e["message"].(string)
			if strings.TrimSpace(m) != "" {
				return strings.TrimSpace(t), strings.TrimSpace(m), true
			}
			if !hasChoices {
				return strings.TrimSpace(t), string(raw), true
			}
		default:
			if !hasChoices {
				return "", string(raw), true
			}
		}
	}
	if sseEvent == "error" {
		return "error", string(raw), true
	}
	if hasChoices {
		return "", "", false
	}
	msg, _ := top["message"].(string)
	if strings.TrimSpace(msg) == "" {
		msg, _ = top["msg"].(string)
	}
	msg = strings.TrimSpace(msg)
	if success, ok := top["success"].(bool); ok && !success {
		if msg == "" {
			msg = string(raw)
		}
		return "error", msg, true
	}
	if msg != "" && isHTTPErrorCode(top["code"]) {
		return "error", msg, true
	}
	return "", "", false
}

// mapChatFinishReason 将多厂商 finish_reason 归一为标准终止原因或结构化失败。
func mapChatFinishReason(reason string, hasTools bool) (stopReason string, failErr error) {
	normalized := strings.ToLower(strings.TrimSpace(reason))
	switch normalized {
	case "stop", "end", "eos_token", "stop_sequence":
		if hasTools {
			return llm.StopToolUse, nil
		}
		return llm.StopDone, nil
	case "length", "max_tokens", "model_length":
		return llm.StopLength, nil
	case "tool_calls", "function_call":
		return llm.StopToolUse, nil
	case "content_filter", "sensitive":
		return "", llm.Failure{
			Kind:    llm.FailureFatal,
			Summary: locales.LlmServiceError(),
			Detail:  reason,
		}
	case "insufficient_system_resource", "error", "network_error":
		return "", llm.ClassifyStreamEventError(normalized, reason)
	default:
		if reChatFailedFinish.MatchString(normalized) {
			return "", llm.ClassifyStreamEventError(normalized, reason)
		}
		if reChatFilteredFinish.MatchString(normalized) {
			return "", llm.Failure{
				Kind:    llm.FailureFatal,
				Summary: locales.LlmServiceError(),
				Detail:  reason,
			}
		}
		if hasTools {
			return llm.StopToolUse, nil
		}
		return llm.StopDone, nil
	}
}
