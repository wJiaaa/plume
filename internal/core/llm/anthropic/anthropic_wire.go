// anthropic_wire.go 负责 Anthropic HTTP 请求构造、cache_control 断点、多模态 tool_result 编码与协议数据结构。
package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"plume/internal/core/llm"
	"strings"
)

var ephemeralCacheControl = &anthropicCacheControl{Type: "ephemeral"}

func (a *Anthropic) newRequest(ctx context.Context, history []llm.Message, opts llm.StreamOptions) (*http.Request, error) {
	codec := llm.NewToolNameCodec(opts.Tools, history)
	ep := a.compatEndpoint()
	replay := resolveAnthropicThinkingReplay(ep, opts.SessionID)
	req, _, err := a.newRequestCompat(ctx, ep, history, opts, codec, replay, llm.RequiredSessionHeaders(a.config.BaseURL, opts.SessionID))
	return req, err
}

func (a *Anthropic) newRequestCompat(
	ctx context.Context,
	ep llm.CompatEndpoint,
	history []llm.Message,
	opts llm.StreamOptions,
	codec *llm.ToolNameCodec,
	replay AnthropicThinkingReplay,
	requiredHeaders map[string]string,
) (*http.Request, llm.SentParams, error) {
	var sent llm.SentParams
	maxTokens := opts.MaxTokens
	if maxTokens <= 0 {
		maxTokens = a.config.MaxTokens
	}
	if maxTokens <= 0 {
		maxTokens = llm.DefaultMaxTokens
	}

	supportsThinking := opts.SupportsThinking == nil || *opts.SupportsThinking
	effort := llm.EffectiveThinking(opts.Thinking, supportsThinking, opts.ThinkingOptions)
	effort = llm.FitClampedEffort(ep, effort)
	dialect := llm.ResolveVendorThinking(a.config.BaseURL, a.config.Model)
	thinkingMode := llm.AnthropicThinkingMode(dialect, usesAdaptiveThinking(ep))

	var thinkingCfg *anthropicThinkingConfig
	var outputConfig *anthropicOutputConfig
	if supportsThinking && effort != "" && effort != llm.ThinkingOff {
		budget := 0
		customBudget := false
		for _, option := range opts.ThinkingOptions {
			if option.ID == effort && option.BudgetTokens > 0 {
				budget = option.BudgetTokens
				customBudget = true
				break
			}
		}
		if budget <= 0 {
			budget = llm.ThinkingBudget(effort)
		}
		mappedEffort := llm.MapAnthropicEffort(effort)
		switch thinkingMode {
		case llm.AnthropicThinkingAdaptive:
			thinkingCfg = &anthropicThinkingConfig{Type: "adaptive"}
			if mappedEffort != "" {
				outputConfig = &anthropicOutputConfig{Effort: mappedEffort}
				sent.Effort = mappedEffort
			}
		case llm.AnthropicThinkingEnabledEffort:
			thinkingCfg = &anthropicThinkingConfig{Type: "enabled"}
			if mappedEffort != "" {
				outputConfig = &anthropicOutputConfig{Effort: mappedEffort}
				sent.Effort = mappedEffort
			}
		case llm.AnthropicThinkingEffortOnly:
			if mappedEffort != "" {
				outputConfig = &anthropicOutputConfig{Effort: mappedEffort}
				sent.Effort = mappedEffort
			}
		default:
			if budget > 0 {
				if budget < 1024 {
					budget = 1024
				}
				if maxTokens <= budget {
					// 显式自定义预算大于小额 maxTokens（如测试或小默认上限）时保留留余扩容；
					// 当 maxTokens 已是模型真实输出上限（>= DefaultMaxTokens）时钳制 budget <= maxTokens-1，防顶超模型硬上限 400。
					if customBudget && maxTokens < llm.DefaultMaxTokens {
						maxTokens = budget + llm.DefaultMaxTokens
					} else if maxTokens > 1024 {
						budget = maxTokens - 1
					} else {
						maxTokens = budget + llm.DefaultMaxTokens
					}
				}
				thinkingCfg = &anthropicThinkingConfig{Type: "enabled", BudgetTokens: budget}
				sent.ThinkingBudget = true
				sent.Effort = string(effort)
			}
		}
	} else if supportsThinking && opts.SupportsThinking != nil && !dialect.AlwaysOn && !isThinkingOffRefused(ep) {
		thinkingCfg = &anthropicThinkingConfig{Type: "disabled"}
		sent.ThinkingOff = true
	}
	outputConfig, sent.ResponseFormat = applyAnthropicResponseFormat(ep, opts.ResponseFormat, outputConfig)

	curProvider := strings.TrimSpace(a.config.Provider)
	if curProvider == "" {
		curProvider = "anthropic"
	}
	supportsImages := llm.SupportsImagesFlag(opts.SupportsImages)
	allowRedacted := !isRedactedRefused(ep)
	liftToolImages := isAnthropicToolImagesLifted(ep)
	padThinking := padsAnthropicThinking(ep)

	sanitized := llm.SanitizeHistory(history)
	safeIDs := buildSafeAnthropicToolIDs(sanitized)
	latestAssistant := -1
	for i, m := range sanitized {
		if m.Role == llm.RoleAssistant && !isTruncatedThoughtOnly(m) {
			latestAssistant = i
		}
	}

	var curTurnIDs map[string]string
	messages := make([]anthropicMessage, 0, len(sanitized))
	for i, message := range sanitized {
		if message.Role == llm.RoleAssistant && isTruncatedThoughtOnly(message) {
			continue
		}
		if message.Role == llm.RoleAssistant {
			curTurnIDs = safeIDs.byTurn[i]
		}
		blocks, flags, err := encodeAnthropicBlocks(message, anthropicBlockEncodeOpts{
			mediaDir:        opts.MediaDir,
			supportsImages:  supportsImages,
			curProvider:     curProvider,
			codec:           codec,
			replay:          replay,
			isLatest:        i == latestAssistant,
			allowRedacted:   allowRedacted,
			liftToolImages:  liftToolImages,
			padToolThinking: padThinking,
			safeIDs:         safeIDs,
			turnIDs:         curTurnIDs,
		})
		if err != nil {
			return nil, sent, err
		}
		if flags.redacted {
			sent.RedactedThinking = true
		}
		if flags.inlineToolImage {
			sent.ToolImagesInline = true
		}
		if len(blocks) == 0 {
			continue
		}
		// 若中间某条纯图或截断思考消息被跳过，重新合并可能相邻的同角色消息并保持思考块前置。
		if n := len(messages); n > 0 && messages[n-1].Role == message.Role {
			messages[n-1].Content = append(messages[n-1].Content, blocks...)
			if message.Role == llm.RoleAssistant {
				messages[n-1].Content = llm.OrderThinkingFirst(messages[n-1].Content, isWireThinkingBlock)
			}
			continue
		}
		messages = append(messages, anthropicMessage{
			Role:    message.Role,
			Content: blocks,
		})
	}

	allowCacheControl := !llm.IsParamDropped(ep, llm.ParamCacheControl)
	var tools []anthropicTool
	toolsBreak := 0
	if len(opts.Tools) > 0 {
		tools = make([]anthropicTool, len(opts.Tools))
		for i, t := range opts.Tools {
			tools[i] = anthropicTool{
				Name:        codec.Encode(t.Name),
				Description: t.Description,
				InputSchema: normalizeAnthropicToolSchema(t.InputSchema),
			}
		}
		if allowCacheControl {
			tools[len(tools)-1].CacheControl = ephemeralCacheControl
			toolsBreak = 1
			sent.CacheControl = true
		}
	}

	// Anthropic 全请求最多允许 4 处 cache_control 断点：优先满足 tools 末项与 system 分段断点，剩余配额留给末尾消息。
	const maxTotalAnthropicCacheBreaks = 4
	maxSysBreaks := 0
	if allowCacheControl {
		maxSysBreaks = maxTotalAnthropicCacheBreaks - toolsBreak
		if len(messages) > 0 && maxSysBreaks > 2 {
			maxSysBreaks = maxTotalAnthropicCacheBreaks - toolsBreak - 1
		}
	}
	systemBlocks, sysBreaks := buildAnthropicSystemBlocks(opts.System, maxSysBreaks)
	if sysBreaks > 0 {
		sent.CacheControl = true
	}
	if allowCacheControl {
		msgBreaks := min(2, max(0, maxTotalAnthropicCacheBreaks-toolsBreak-sysBreaks))
		if applyAnthropicMessageCacheBreakpoints(messages, msgBreaks) > 0 {
			sent.CacheControl = true
		}
	}
	var meta *anthropicMetadata
	if userID := llm.AnthropicMetadataUserID(opts.SessionID); userID != "" {
		meta = &anthropicMetadata{UserID: userID}
	}

	body, err := json.Marshal(anthropicRequest{
		Model:        a.config.Model,
		MaxTokens:    maxTokens,
		System:       systemBlocks,
		Stream:       true,
		Thinking:     thinkingCfg,
		OutputConfig: outputConfig,
		Tools:        tools,
		Messages:     messages,
		Metadata:     meta,
	})
	if err != nil {
		return nil, sent, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, llm.JoinURL(a.config.BaseURL, "/v1/messages"), bytes.NewReader(body))
	if err != nil {
		return nil, sent, err
	}
	request.Header.Set("content-type", "application/json")
	request.Header.Set("accept", "text/event-stream")
	request.Header.Set("anthropic-version", "2023-06-01")
	request.Header.Set("user-agent", "Plume")
	apiKey, err := llm.ResolveAuthToken(ctx, a.config.APIKey, a.config.TokenSource)
	if err != nil {
		return nil, sent, err
	}
	applyAnthropicAuthHeader(request, apiKey)
	for k, v := range requiredHeaders {
		request.Header.Set(k, v)
	}
	// 仅在 budget_tokens 写法开启思考且端点未拒收 beta 头时附带交错思考头；adaptive 原生交错无需该头。
	if sent.ThinkingBudget && !isInterleavedRefused(ep) {
		request.Header.Set("anthropic-beta", interleavedThinkingBeta)
		sent.InterleavedBeta = true
	}
	return request, sent, nil
}

func applyAnthropicAuthHeader(req *http.Request, apiKey string) {
	if apiKey != "" {
		req.Header.Set("x-api-key", apiKey)
	}
}

func buildAnthropicSystemBlocks(segs []llm.SystemSegment, maxBreaks int) ([]anthropicSystemBlock, int) {
	if len(segs) == 0 {
		return nil, 0
	}
	blocks := make([]anthropicSystemBlock, 0, len(segs))
	wantBreaks := make([]bool, 0, len(segs))
	explicitBreaks := 0
	for _, seg := range segs {
		if strings.TrimSpace(seg.Text) == "" {
			continue
		}
		blocks = append(blocks, anthropicSystemBlock{
			Type: "text",
			Text: seg.Text,
		})
		wantBreaks = append(wantBreaks, seg.CacheBreak)
		if seg.CacheBreak {
			explicitBreaks++
		}
	}
	if len(blocks) == 0 || maxBreaks <= 0 {
		return blocks, 0
	}
	// 调用方未显式标注任何 CacheBreak 时，默认在最后一段末尾挂 1 处断点以保护前缀缓存。
	if explicitBreaks == 0 {
		blocks[len(blocks)-1].CacheControl = ephemeralCacheControl
		return blocks, 1
	}
	placed := 0
	for i := range blocks {
		if !wantBreaks[i] || placed >= maxBreaks {
			continue
		}
		blocks[i].CacheControl = ephemeralCacheControl
		placed++
	}
	return blocks, placed
}

func applyAnthropicMessageCacheBreakpoints(messages []anthropicMessage, maxBreakpoints int) int {
	placed := 0
	for i := len(messages) - 1; i >= 0 && placed < maxBreakpoints; i-- {
		blocks := messages[i].Content
		for j := len(blocks) - 1; j >= 0; j-- {
			if blocks[j].Type == "thinking" || blocks[j].Type == "redacted_thinking" {
				continue
			}
			// Anthropic 禁止对空内容块挂 cache_control（如空 tool_result 或空 text）。
			if isEmptyAnthropicBlock(blocks[j]) {
				continue
			}
			blocks[j].CacheControl = ephemeralCacheControl
			placed++
			break
		}
	}
	return placed
}

func isEmptyAnthropicBlock(b anthropicContentBlock) bool {
	switch b.Type {
	case "text":
		return strings.TrimSpace(b.Text) == ""
	case "tool_result":
		if s, ok := b.Content.(string); ok {
			return s == ""
		}
		return b.Content == nil
	default:
		return false
	}
}

type anthropicBlockEncodeOpts struct {
	mediaDir        string
	supportsImages  bool
	curProvider     string
	codec           *llm.ToolNameCodec
	replay          AnthropicThinkingReplay
	isLatest        bool
	allowRedacted   bool
	liftToolImages  bool
	padToolThinking bool
	safeIDs         safeToolIDMap
	turnIDs         map[string]string
}

type anthropicBlockEncodeFlags struct {
	redacted        bool
	inlineToolImage bool
}

func isTruncatedThoughtOnly(msg llm.Message) bool {
	if msg.StopReason != llm.StopLength && msg.StopReason != llm.StopError && msg.StopReason != llm.StopAborted {
		return false
	}
	for _, p := range msg.Content {
		if p.Type == "tool_use" || (p.Type == "text" && strings.TrimSpace(p.Text) != "") {
			return false
		}
	}
	return true
}

func untrustedAnthropicSignatureScope(msg llm.Message, isLatest bool) string {
	if msg.StopReason == llm.StopAborted || msg.StopReason == llm.StopError {
		return "last-block"
	}
	if msg.StopReason == llm.StopToolUse {
		return "none"
	}
	hasTool := false
	for _, p := range msg.Content {
		if p.Type == "tool_use" {
			hasTool = true
			break
		}
	}
	if !hasTool || isLatest {
		return "none"
	}
	return "all"
}

func strPtr(s string) *string {
	return &s
}

func encodeAnthropicBlocks(
	message llm.Message,
	opts anthropicBlockEncodeOpts,
) ([]anthropicContentBlock, anthropicBlockEncodeFlags, error) {
	blocks := make([]anthropicContentBlock, 0, len(message.Content))
	var hoistedImages []anthropicContentBlock
	var flags anthropicBlockEncodeFlags
	msgImageCount := countMessageImages(message.Content)

	sameProvider := message.Provider == "" || opts.curProvider == "" ||
		strings.EqualFold(strings.TrimSpace(message.Provider), strings.TrimSpace(opts.curProvider))
	sameAPI := message.API == "" || message.API == anthropicAPI
	untrusted := "none"
	if message.Role == llm.RoleAssistant {
		untrusted = untrustedAnthropicSignatureScope(message, opts.isLatest)
	}

	hasThinking := false
	hasToolUse := false
	for idx, part := range message.Content {
		switch part.Type {
		case "thinking":
			if message.Role != llm.RoleAssistant || opts.replay == thinkingReplayNone || !sameProvider || !sameAPI {
				continue
			}
			// 严禁把 Responses 推理块或 Chat 文本推理字段跨协议混入 Anthropic 思考块。
			if part.ReasoningField != "" || strings.HasPrefix(part.Signature, "rs_") {
				continue
			}
			if part.Redacted && part.EncryptedContent != "" {
				if !opts.allowRedacted {
					continue
				}
				blocks = append(blocks, anthropicContentBlock{
					Type: "redacted_thinking",
					Data: part.EncryptedContent,
				})
				flags.redacted = true
				hasThinking = true
				continue
			}
			if part.EncryptedContent != "" {
				continue
			}
			trustedSig := part.Signature
			if untrusted == "all" || (untrusted == "last-block" && idx == len(message.Content)-1) {
				trustedSig = ""
			}
			if trustedSig != "" && part.Thinking != "" {
				blocks = append(blocks, anthropicContentBlock{
					Type:      "thinking",
					Thinking:  part.Thinking,
					Signature: strPtr(trustedSig),
				})
				hasThinking = true
			} else if opts.replay == thinkingReplayUnsigned && strings.TrimSpace(part.Thinking) != "" {
				blocks = append(blocks, anthropicContentBlock{
					Type:      "thinking",
					Thinking:  part.Thinking,
					Signature: strPtr(""),
				})
				hasThinking = true
			}
		case "tool_use":
			if message.Role == llm.RoleAssistant && part.ID != "" && part.Name != "" {
				blocks = append(blocks, anthropicContentBlock{
					Type:  "tool_use",
					ID:    opts.safeIDs.resolve(opts.turnIDs, part.ID),
					Name:  opts.codec.Encode(part.Name),
					Input: llm.ReplayToolArguments(part),
				})
				hasToolUse = true
			}
		case "tool_result":
			if message.Role == llm.RoleUser && part.ToolUseID != "" {
				mappedPart := part
				mappedPart.ToolUseID = opts.safeIDs.resolve(opts.turnIDs, part.ToolUseID)
				block, hoisted, inlinedImg, err := encodeAnthropicToolResult(mappedPart, opts.mediaDir, opts.supportsImages, msgImageCount, opts.liftToolImages)
				if err != nil {
					return nil, flags, err
				}
				if inlinedImg {
					flags.inlineToolImage = true
				}
				blocks = append(blocks, block)
				hoistedImages = append(hoistedImages, hoisted...)
			}
		case "image":
			if message.Role != llm.RoleUser {
				continue
			}
			if !opts.supportsImages {
				blocks = append(blocks, anthropicContentBlock{Type: "text", Text: llm.VisionOmittedPlaceholder})
				continue
			}
			mt, data, err := llm.ResolveWireImageBase64Budget(part, opts.mediaDir, msgImageCount)
			if err != nil {
				return nil, flags, err
			}
			normMT, ok := llm.NormalizeAnthropicImageMediaType(mt)
			if !ok {
				if strings.TrimSpace(mt) != "" {
					blocks = append(blocks, anthropicContentBlock{Type: "text", Text: "[unsupported image: " + mt + "]"})
				}
				continue
			}
			if data == "" {
				continue
			}
			blocks = append(blocks, anthropicContentBlock{
				Type: "image",
				Source: &anthropicImageSource{
					Type:      "base64",
					MediaType: normMT,
					Data:      data,
				},
			})
		case "text":
			// Anthropic 拒收纯空白文本块，仅保留含可见字符的文本。
			if strings.TrimSpace(part.Text) != "" {
				blocks = append(blocks, anthropicContentBlock{Type: "text", Text: part.Text})
			}
		}
	}
	if message.Role == llm.RoleAssistant && opts.padToolThinking && hasToolUse && !hasThinking {
		padded := make([]anthropicContentBlock, 0, len(blocks)+1)
		padded = append(padded, anthropicContentBlock{
			Type:      "thinking",
			Thinking:  " ",
			Signature: strPtr(""),
		})
		blocks = append(padded, blocks...)
	}
	if len(hoistedImages) > 0 {
		blocks = append(blocks, hoistedImages...)
	}
	return blocks, flags, nil
}

func countMessageImages(parts []llm.Content) int {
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

func encodeAnthropicToolResult(
	part llm.Content, mediaDir string, supportsImages bool, batchCount int, liftImages bool,
) (anthropicContentBlock, []anthropicContentBlock, bool, error) {
	block := anthropicContentBlock{
		Type:      "tool_result",
		ToolUseID: part.ToolUseID,
		IsError:   part.IsError,
	}
	if len(part.Images) == 0 {
		text := part.Result
		if part.IsError && strings.TrimSpace(text) == "" {
			text = "Tool failed with no output."
		}
		block.Content = text
		return block, nil, false, nil
	}
	if !supportsImages {
		text := part.Result
		for range part.Images {
			if text != "" {
				text += "\n"
			}
			text += llm.VisionOmittedPlaceholder
		}
		block.Content = text
		return block, nil, false, nil
	}

	var imgBlocks []anthropicContentBlock
	var imgParts []anthropicToolResultPart
	resultText := part.Result
	for _, img := range part.Images {
		mt, data, err := llm.ResolveWireImageBase64Budget(img, mediaDir, batchCount)
		if err != nil {
			return anthropicContentBlock{}, nil, false, err
		}
		normMT, ok := llm.NormalizeAnthropicImageMediaType(mt)
		if !ok {
			if strings.TrimSpace(mt) != "" {
				if resultText != "" {
					resultText += "\n"
				}
				resultText += "[unsupported image: " + mt + "]"
			}
			continue
		}
		if data == "" {
			continue
		}
		src := &anthropicImageSource{Type: "base64", MediaType: normMT, Data: data}
		imgBlocks = append(imgBlocks, anthropicContentBlock{Type: "image", Source: src})
		imgParts = append(imgParts, anthropicToolResultPart{Type: "image", Source: src})
	}
	if len(imgParts) == 0 {
		text := resultText
		if part.IsError && strings.TrimSpace(text) == "" {
			text = "Tool failed with no output."
		}
		block.Content = text
		return block, nil, false, nil
	}
	// Anthropic API 不允许 is_error=true 的 tool_result 内嵌图片块，且部分兼容网关拒收任意内嵌工具图，统一提升至 tool_result 之后。
	if part.IsError || liftImages {
		text := resultText
		if strings.TrimSpace(text) == "" {
			if part.IsError {
				text = "Tool failed with no output."
			} else {
				text = "Image(s) attached after this tool result."
			}
		}
		block.Content = text
		return block, imgBlocks, false, nil
	}

	parts := make([]anthropicToolResultPart, 0, 1+len(imgParts))
	if resultText != "" {
		parts = append(parts, anthropicToolResultPart{Type: "text", Text: resultText})
	}
	parts = append(parts, imgParts...)
	block.Content = parts
	return block, nil, true, nil
}

func isWireThinkingBlock(b anthropicContentBlock) bool {
	return b.Type == "thinking" || b.Type == "redacted_thinking"
}

// applyAnthropicResponseFormat 仅映射 json_schema（Anthropic output_config.format 不支持无 Schema 的 json_object，且天然严格忽略 Strict）。
func applyAnthropicResponseFormat(
	ep llm.CompatEndpoint,
	rf *llm.ResponseFormat,
	cur *anthropicOutputConfig,
) (*anthropicOutputConfig, bool) {
	if rf == nil || strings.TrimSpace(rf.Type) != "json_schema" || len(rf.Schema) == 0 || llm.IsParamDropped(ep, llm.ParamResponseFormat) {
		return cur, false
	}
	var schemaMap map[string]any
	if err := json.Unmarshal(rf.Schema, &schemaMap); err != nil || len(schemaMap) == 0 {
		return cur, false
	}
	if cur == nil {
		cur = &anthropicOutputConfig{}
	}
	cur.Format = &anthropicOutputFormat{
		Type:   "json_schema",
		Schema: normalizeAnthropicToolSchema(schemaMap),
	}
	return cur, true
}
