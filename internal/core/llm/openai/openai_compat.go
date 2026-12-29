// openai_compat.go 实现 OpenAI Chat/Responses 回复终态收束、
// reasoning_content/<think> 跨轮回放与 Responses encrypted_content 往返编解码。
package openai

import (
	"encoding/json"
	"strings"
	"time"

	"plume/internal/core/llm"
)

// finalizeOpenAIReply 统一收束已组装好的 OpenAI 回复：写入同一时刻的时间戳、空内容占位、用量四项合计、停止原因与错误消息。
func finalizeOpenAIReply(reply llm.Message, content []llm.Content, stopReason string, err error) llm.Message {
	nowMs := time.Now().UnixMilli()
	reply.Timestamp = nowMs
	reply.FinishedAt = nowMs
	if len(content) == 0 {
		content = []llm.Content{{Type: "text", Text: ""}}
	}
	reply.Content = content
	if reply.Usage != nil {
		reply.Usage.Total = reply.Usage.Input + reply.Usage.Output + reply.Usage.CacheRead + reply.Usage.CacheWrite
	}
	reply.StopReason = stopReason
	if err != nil && stopReason == llm.StopError {
		reply.ErrorMessage = err.Error()
	}
	return reply
}

const (
	openaiThinkingOutputHeadroom = 8192
	openaiMaxAutoThinkingTokens  = 65536
)

// resolveOpenAIMaxTokens 计算 OpenAI Chat / Responses 请求的输出上限：
// 开启思考档位时为内部推理预算预留至少 8K 正文留余（安全上限 64K），避免高思考在默认小上限下耗尽正文空间；
// 小额短请求（<=1024，如探活/提交信息）或未开启思考时保持原值不变。
func resolveOpenAIMaxTokens(configuredMax int, opts llm.StreamOptions) int {
	maxTokens := opts.MaxTokens
	if maxTokens <= 0 {
		maxTokens = configuredMax
	}
	if maxTokens <= 0 {
		maxTokens = llm.DefaultMaxTokens
	}
	if opts.MaxTokens > 0 && opts.MaxTokens <= 1024 {
		return maxTokens
	}
	supportsThinking := opts.SupportsThinking == nil || *opts.SupportsThinking
	effort := llm.EffectiveThinking(opts.Thinking, supportsThinking, opts.ThinkingOptions)
	if !supportsThinking || effort == llm.ThinkingOff {
		return maxTokens
	}
	budget := 0
	for _, option := range opts.ThinkingOptions {
		if option.ID == effort {
			budget = option.BudgetTokens
			break
		}
	}
	if budget <= 0 {
		budget = llm.ThinkingBudget(effort)
	}
	if budget <= 0 {
		return maxTokens
	}
	needed := min(budget+openaiThinkingOutputHeadroom, openaiMaxAutoThinkingTokens)
	if maxTokens < needed {
		maxTokens = needed
	}
	return maxTokens
}

func applyChatCompatParams(payload map[string]any, ep llm.CompatEndpoint, opts llm.StreamOptions) (llm.SentParams, map[string]string) {
	var sent llm.SentParams
	bodyKey, cacheHeaders := llm.OpenAICacheRouting(opts.SessionID, llm.IsParamDropped(ep, llm.ParamCacheKey))
	if bodyKey != "" {
		payload["prompt_cache_key"] = bodyKey
	}
	if tier := llm.NormalizeServiceTier(opts.ServiceTier); tier != llm.ServiceTierStandard &&
		!llm.IsParamDropped(ep, llm.ParamServiceTier) {
		payload["service_tier"] = string(tier)
		sent.ServiceTier = true
	}
	dialect := llm.ResolveVendorThinking(ep.BaseURL, ep.ModelID)
	supportsThinking := opts.SupportsThinking == nil || *opts.SupportsThinking
	effort := llm.EffectiveThinking(opts.Thinking, supportsThinking, opts.ThinkingOptions)
	effort = llm.FitClampedEffort(ep, effort)
	if supportsThinking && effort != "" && effort != llm.ThinkingOff {
		payload["reasoning_effort"] = string(effort)
		sent.Effort = string(effort)
	} else if supportsThinking &&
		!dialect.AlwaysOn &&
		!dialect.ChatRefusesNone &&
		!llm.IsParamDropped(ep, llm.ParamReasoningOff) &&
		opts.SupportsThinking != nil {
		payload["reasoning_effort"] = "none"
		sent.ReasoningOff = true
	}
	if rf := buildOpenAIChatResponseFormat(opts.ResponseFormat); rf != nil && !llm.IsParamDropped(ep, llm.ParamResponseFormat) {
		payload["response_format"] = rf
		sent.ResponseFormat = true
	}
	return sent, cacheHeaders
}

func buildOpenAIChatResponseFormat(rf *llm.ResponseFormat) map[string]any {
	if rf == nil {
		return nil
	}
	switch strings.TrimSpace(rf.Type) {
	case "json_object":
		return map[string]any{"type": "json_object"}
	case "json_schema":
		schemaMap := decodeResponseSchemaMap(rf.Schema)
		if schemaMap == nil {
			return nil
		}
		name := strings.TrimSpace(rf.Name)
		if name == "" {
			name = "response"
		}
		return map[string]any{
			"type": "json_schema",
			"json_schema": map[string]any{
				"name":   name,
				"schema": schemaMap,
				"strict": rf.Strict,
			},
		}
	default:
		return nil
	}
}

func buildOpenAIResponsesTextFormat(rf *llm.ResponseFormat) map[string]any {
	if rf == nil {
		return nil
	}
	switch strings.TrimSpace(rf.Type) {
	case "json_object":
		return map[string]any{"type": "json_object"}
	case "json_schema":
		schemaMap := decodeResponseSchemaMap(rf.Schema)
		if schemaMap == nil {
			return nil
		}
		name := strings.TrimSpace(rf.Name)
		if name == "" {
			name = "response"
		}
		return map[string]any{
			"type":   "json_schema",
			"name":   name,
			"schema": schemaMap,
			"strict": rf.Strict,
		}
	default:
		return nil
	}
}

func decodeResponseSchemaMap(raw json.RawMessage) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil || len(m) == 0 {
		return nil
	}
	return llm.HoistLocalRefs(llm.CanonicalizeSchema(m))
}

func applyResponsesCompatParams(payload map[string]any, ep llm.CompatEndpoint, opts llm.StreamOptions, _ bool) (llm.SentParams, map[string]string) {
	var sent llm.SentParams
	bodyKey, cacheHeaders := llm.OpenAICacheRouting(opts.SessionID, llm.IsParamDropped(ep, llm.ParamCacheKey))
	if bodyKey != "" {
		payload["prompt_cache_key"] = bodyKey
	}
	if tier := llm.NormalizeServiceTier(opts.ServiceTier); tier != llm.ServiceTierStandard &&
		!llm.IsParamDropped(ep, llm.ParamServiceTier) {
		payload["service_tier"] = string(tier)
		sent.ServiceTier = true
	}
	dialect := llm.ResolveVendorThinking(ep.BaseURL, ep.ModelID)
	supportsThinking := opts.SupportsThinking == nil || *opts.SupportsThinking
	effort := llm.EffectiveThinking(opts.Thinking, supportsThinking, opts.ThinkingOptions)
	effort = llm.FitClampedEffort(ep, effort)
	if supportsThinking && effort != "" && effort != llm.ThinkingOff {
		reasoning := map[string]any{"effort": string(effort)}
		if !llm.IsParamDropped(ep, llm.ParamReasoningSummary) {
			reasoning["summary"] = "auto"
		}
		payload["reasoning"] = reasoning
		sent.Effort = string(effort)
		if !llm.IsParamDropped(ep, llm.ParamIncludeEncrypted) {
			payload["include"] = []string{"reasoning.encrypted_content"}
		}
	} else if supportsThinking &&
		!dialect.AlwaysOn &&
		!dialect.ResponsesRefusesNone &&
		!llm.IsParamDropped(ep, llm.ParamReasoningOff) &&
		opts.SupportsThinking != nil {
		payload["reasoning"] = map[string]any{"effort": "none"}
		sent.ReasoningOff = true
	}
	if tf := buildOpenAIResponsesTextFormat(opts.ResponseFormat); tf != nil && !llm.IsParamDropped(ep, llm.ParamResponseFormat) {
		payload["text"] = map[string]any{"format": tf}
		sent.ResponseFormat = true
	}
	return sent, cacheHeaders
}

// attachChatAssistantReasoning 按当前推理回放档位为 Chat Completions 助手消息原样回放或补空 reasoning 字段 / <think>，
// 严格剥离来自 Anthropic Messages 或 OpenAI Responses 或异源供应商的加密/签名思考块，绝不转为普通文本。
func attachChatAssistantReasoning(item map[string]any, msg llm.Message, curProvider string, _ bool, replay llm.ReasoningReplay, padMissing bool) {
	if replay == llm.ReasoningReplayOmit {
		return
	}
	sameAPI := msg.API == "" || msg.API == string(llm.APIOpenAIChat)
	sameProv := msg.Provider == "" || curProvider == "" || strings.EqualFold(strings.TrimSpace(msg.Provider), strings.TrimSpace(curProvider))
	if !sameAPI || !sameProv {
		if padMissing && replay == llm.ReasoningReplayAll {
			item["reasoning_content"] = ""
		}
		return
	}
	var thinkText, inlineThink strings.Builder
	fieldName := ""
	hasHandle := false
	for _, c := range msg.Content {
		if c.Type != "thinking" || c.Thinking == "" {
			continue
		}
		// 严禁将 Anthropic 原生签名块或 Responses 加密推理块混入 OpenAI Chat reasoning 字段。
		if c.ReasoningField == llm.ResponsesReasoningField || c.EncryptedContent != "" {
			continue
		}
		if c.Signature != "" && c.ReasoningField == "" {
			continue
		}
		if c.Signature != "" || c.EncryptedContent != "" {
			hasHandle = true
		}
		if c.ReasoningField == llm.ThinkTagField {
			if inlineThink.Len() > 0 {
				inlineThink.WriteString("\n")
			}
			inlineThink.WriteString(c.Thinking)
		} else {
			if fieldName == "" {
				switch c.ReasoningField {
				case "reasoning", "reasoning_text", "reasoning_content":
					fieldName = c.ReasoningField
				}
			}
			if thinkText.Len() > 0 {
				thinkText.WriteString("\n")
			}
			thinkText.WriteString(c.Thinking)
		}
	}
	if replay == llm.ReasoningReplayHandled && !hasHandle {
		return
	}
	if inlineThink.Len() > 0 && replay == llm.ReasoningReplayAll {
		existing, _ := item["content"].(string)
		wrapped := "<think>" + inlineThink.String() + "</think>"
		if existing != "" {
			item["content"] = wrapped + "\n" + existing
		} else {
			item["content"] = wrapped
		}
		return
	}
	if thinkText.Len() > 0 {
		if fieldName == "" {
			fieldName = "reasoning_content"
		}
		item[fieldName] = thinkText.String()
		return
	}
	if padMissing && replay == llm.ReasoningReplayAll {
		item["reasoning_content"] = ""
	}
}

func isUsableResponsesItemID(id string) bool {
	if id == "" {
		return false
	}
	for i := 0; i < len(id); i++ {
		ch := id[i]
		isAlphaNum := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9')
		if !isAlphaNum && ch != '_' && ch != '-' {
			return false
		}
	}
	return true
}

// encodeResponsesReasoningItem 按当前回放档位将同源 Responses 助手 thinking 块编码为 reasoning input item，
// 严格校验同供应商且同模型，拦截 Anthropic 签名、非法字符句柄、空壳 ID 与跨协议密文串漏。
func encodeResponsesReasoningItem(
	c llm.Content,
	replay llm.ReasoningReplay,
	msgAPI, msgProvider, msgModel, curProvider, curModel string,
) (map[string]any, bool) {
	if replay == llm.ReasoningReplayOmit {
		return nil, false
	}
	sameAPI := msgAPI == "" || msgAPI == string(llm.APIOpenAIResponses)
	sameProv := msgProvider == "" || curProvider == "" || strings.EqualFold(strings.TrimSpace(msgProvider), strings.TrimSpace(curProvider))
	sameModel := msgModel == "" || curModel == "" || strings.EqualFold(strings.TrimSpace(msgModel), strings.TrimSpace(curModel))
	if !sameAPI || !sameProv || !sameModel {
		return nil, false
	}
	// 严禁把 Anthropic 签名（非 rs_ 且无 Responses 标记）或 Chat 文本推理混入 Responses 推理项。
	if c.Redacted {
		return nil, false
	}
	if c.ReasoningField != "" && c.ReasoningField != llm.ResponsesReasoningField {
		return nil, false
	}
	if msgAPI == "" && c.Signature != "" && !strings.HasPrefix(c.Signature, "rs_") && c.ReasoningField != llm.ResponsesReasoningField {
		return nil, false
	}

	handle := ""
	if isUsableResponsesItemID(c.Signature) {
		handle = c.Signature
	}
	enc := c.EncryptedContent
	text := strings.TrimSpace(c.Thinking)

	if handle != "" {
		// store:false 下只有 id、既无密文也无思考文本的空壳块会触发 OpenAI "Item not found" 400。
		if enc == "" && text == "" {
			return nil, false
		}
		item := map[string]any{
			"type": "reasoning",
			"id":   handle,
		}
		summary := []map[string]any{}
		if text != "" {
			summary = append(summary, map[string]any{"type": "summary_text", "text": c.Thinking})
		}
		item["summary"] = summary
		if enc != "" {
			item["encrypted_content"] = enc
		} else if text != "" {
			item["content"] = []map[string]any{{"type": "reasoning_text", "text": c.Thinking}}
		}
		return item, true
	}

	// 无句柄推理块：handled 档跳过（只发带句柄块），replay 档在存在文本或密文时回放。
	if enc == "" && text == "" {
		return nil, false
	}
	if replay == llm.ReasoningReplayHandled {
		return nil, false
	}
	item := map[string]any{"type": "reasoning"}
	summary := []map[string]any{}
	if text != "" {
		summary = append(summary, map[string]any{"type": "summary_text", "text": c.Thinking})
		item["content"] = []map[string]any{{"type": "reasoning_text", "text": c.Thinking}}
	}
	item["summary"] = summary
	if enc != "" {
		item["encrypted_content"] = enc
	}
	return item, true
}

// applyChatThinkSegments 将流式 <think> 拆分结果统一写入 thinkBuf/textBuf 并触发对应流式回调。
func applyChatThinkSegments(
	segs []llm.ThinkSegment,
	thinkBuf, textBuf *strings.Builder,
	thinkField *string,
	firstWordAt *int64,
	emitted *bool,
	cb llm.StreamCallbacks,
) {
	for _, seg := range segs {
		*emitted = true
		if seg.Thinking {
			*thinkField = llm.ThinkTagField
			thinkBuf.WriteString(seg.Text)
			if cb.OnThinking != nil {
				cb.OnThinking(seg.Text)
			}
			continue
		}
		if *firstWordAt == 0 {
			*firstWordAt = time.Now().UnixMilli()
		}
		textBuf.WriteString(seg.Text)
		if cb.OnText != nil {
			cb.OnText(seg.Text)
		}
	}
}

// buildResponsesPayload 构造 OpenAI Responses /v1/responses 请求体并返回 SentParams 与粘性路由头供 400 降级守卫使用。
func buildResponsesPayload(
	ep llm.CompatEndpoint,
	route string,
	maxTokens int,
	history []llm.Message,
	opts llm.StreamOptions,
	codec *llm.ToolNameCodec,
) (map[string]any, llm.SentParams, map[string]string, error) {
	isChatGPTPlan := route == llm.ProviderRouteChatGPTPlan
	toolNamespace := ""
	if isChatGPTPlan {
		toolNamespace = "plume"
	}
	dialect := llm.ResolveVendorThinking(ep.BaseURL, ep.ModelID)
	replay := llm.GetReasoningReplay(ep)
	input, inlineToolImg, err := encodeOpenAIResponsesInputCompat(history, responsesInputEncodeOpts{
		mediaDir:         opts.MediaDir,
		supportsImages:   llm.SupportsImagesFlag(opts.SupportsImages),
		liftedImages:     isResponsesToolImagesLifted(ep, opts.ResponsesImageMode),
		toolNamespace:    toolNamespace,
		curProvider:      ep.ProviderID,
		curModel:         ep.ModelID,
		replay:           replay,
		toolPairing:      getResponsesToolPairing(ep),
		leadingReasoning: needsLeadingReasoning(ep, dialect),
		codec:            codec,
	})
	if err != nil {
		return nil, llm.SentParams{}, nil, err
	}
	sys := llm.JoinSystemSegments(opts.System)
	useTopInstructions := !isChatGPTPlan && usesTopLevelInstructions(ep)
	sentDevSystem := false
	if sys != "" && !useTopInstructions {
		// 因为 OpenAI Responses 的顶层 instructions 在 GPT-6.2+ 按单轮动态参数处理、不进入前缀缓存，
		// 所以默认将固定系统提示词前置为 input 首条 developer 消息；仅在旧/非 OpenAI 网关 400 拒收时自动回退顶层 instructions。
		devMsg := map[string]any{
			"type": "message",
			"role": "developer",
			"content": []map[string]any{
				{"type": "input_text", "text": sys},
			},
		}
		prefixed := make([]map[string]any, 0, len(input)+1)
		prefixed = append(prefixed, devMsg)
		input = append(prefixed, input...)
		sentDevSystem = !isChatGPTPlan
	}
	payload := map[string]any{
		"model":  ep.ModelID,
		"input":  input,
		"stream": true,
		"store":  false,
	}
	// chatgpt-plan 订阅通道禁止发送 max_output_tokens / temperature / top_p，
	// 且 ChatGPT Codex 后端要求顶层 instructions 字段存在（系统提示词已放在首条 developer 消息中，此处置空串即可）。
	if !isChatGPTPlan {
		payload["max_output_tokens"] = maxTokens
		if sys != "" && useTopInstructions {
			payload["instructions"] = sys
		}
	} else {
		payload["instructions"] = ""
	}
	sent, cacheHeaders := applyResponsesCompatParams(payload, ep, opts, isChatGPTPlan)
	sent.ToolImagesInline = inlineToolImg
	sent.SystemAsDeveloper = sentDevSystem
	if wireTools := buildResponsesToolsPayload(opts.Tools, isChatGPTPlan, codec); len(wireTools) > 0 {
		payload["tools"] = wireTools
	}
	return payload, sent, cacheHeaders, nil
}
