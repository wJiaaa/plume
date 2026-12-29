// openai_wire_compat.go 维护 OpenAI Chat 与 Responses 各自私有运行期兼容学习轴，按四元组端点严格隔离。
package openai

import (
	"net/url"
	"regexp"
	"strings"
	"sync"

	"plume/internal/core/llm"
)

const (
	chatFieldMaxTokens           = "max_tokens"
	chatFieldMaxCompletionTokens = "max_completion_tokens"

	responsesPairingGrouped     = "grouped"
	responsesPairingInterleaved = "interleaved"

	syntheticLeadingReasoningText = "No reasoning was recorded for this turn."
	continueFromAssistantPrompt   = "Continue."
)

var chatDroppedParamsAllowlist = []llm.DroppedParam{
	llm.ParamSampling,
	llm.ParamToolChoice,
	llm.ParamReasoningOff,
	llm.ParamCacheKey,
	llm.ParamCacheControl,
	llm.ParamServiceTier,
	llm.ParamResponseFormat,
}

var responsesDroppedParamsAllowlist = []llm.DroppedParam{
	llm.ParamReasoningOff,
	llm.ParamReasoningSummary,
	llm.ParamToolChoice,
	llm.ParamSampling,
	llm.ParamIncludeEncrypted,
	llm.ParamCacheKey,
	llm.ParamServiceTier,
	llm.ParamResponseFormat,
}

type openAIWireCompatRegistry struct {
	mu                   sync.RWMutex
	chatTokenField       map[string]string
	respToolImagesLifted map[string]bool
	respToolPairing      map[string]string
	respLeadingReasoning map[string]bool
	respTopInstructions  map[string]bool
}

var openAIWireCompat = newOpenAIWireCompatRegistry()

func newOpenAIWireCompatRegistry() *openAIWireCompatRegistry {
	return &openAIWireCompatRegistry{
		chatTokenField:       map[string]string{},
		respToolImagesLifted: map[string]bool{},
		respToolPairing:      map[string]string{},
		respLeadingReasoning: map[string]bool{},
		respTopInstructions:  map[string]bool{},
	}
}

func init() {
	llm.RegisterCompatReset(resetOpenAIWireCompat)
}

func resetOpenAIWireCompat() {
	openAIWireCompat.mu.Lock()
	defer openAIWireCompat.mu.Unlock()
	openAIWireCompat.chatTokenField = map[string]string{}
	openAIWireCompat.respToolImagesLifted = map[string]bool{}
	openAIWireCompat.respToolPairing = map[string]string{}
	openAIWireCompat.respLeadingReasoning = map[string]bool{}
	openAIWireCompat.respTopInstructions = map[string]bool{}
}

var (
	reChatUseFieldInstead   = regexp.MustCompile("(?i)\\buse\\s+['\"`]?(max_tokens|max_completion_tokens)['\"`]?(?:\\s+instead)?")
	reChatMaxTokensRejected = regexp.MustCompile("(?i)['\"`]?max_tokens['\"`]?[^.\\n]{0,40}?(?:is not supported|not supported|unsupported|unrecognized|unknown)")
	reClaudeOnChatModel     = regexp.MustCompile(`(?i)claude`)

	reRespToolImgRefused  = regexp.MustCompile(`(?i)tool[\s\S]{0,60}(?:image_url|input_image)[\s\S]{0,60}not supported|only text tool (?:outputs?|results?|messages?|content) (?:is |are )?(?:supported|allowed|accepted)|tool (?:outputs?|results?|messages?)(?: content)? (?:must|can only|may only) (?:be|contain) (?:plain )?text\b|\binput/\d+/output: must be string\b|requests ending with a model turn are not supported`)
	reRespNeedsInterleave = regexp.MustCompile(`(?i)tool_call_ids did not have response messages|must be followed by tool messages`)
	reRespLeadingMustBack = regexp.MustCompile(`(?i)reasoning_text.{0,40}must be passed back`)
	reRespDeveloperRefuse = regexp.MustCompile(`(?i)(?:invalid|unsupported|unknown)[^.\n]{0,40}['"\x60]?developer['"\x60]?|role[^.\n]{0,40}['"\x60]?developer['"\x60]?[^.\n]{0,40}(?:not supported|unsupported|invalid|not allowed)|['"\x60]?instructions['"\x60]?[^.\n]{0,40}(?:is required|required|must not be empty|cannot be empty)|missing required parameter[^.\n]{0,20}['"\x60]?instructions['"\x60]?`)
)

func isOfficialOpenAIHost(baseURL string) bool {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "openai.com" || strings.HasSuffix(host, ".openai.com")
}

func chatTokenFieldName(ep llm.CompatEndpoint) string {
	k := llm.CompatEndpointKey(ep)
	openAIWireCompat.mu.RLock()
	field := openAIWireCompat.chatTokenField[k]
	openAIWireCompat.mu.RUnlock()
	if field != "" {
		return field
	}
	if isOfficialOpenAIHost(ep.BaseURL) {
		return chatFieldMaxCompletionTokens
	}
	return chatFieldMaxTokens
}

func learnChatTokenField(ep llm.CompatEndpoint, errText string) bool {
	if strings.TrimSpace(errText) == "" {
		return false
	}
	cur := chatTokenFieldName(ep)
	next := cur
	if m := reChatUseFieldInstead.FindStringSubmatch(errText); len(m) >= 2 {
		next = strings.ToLower(m[1])
	} else if cur == chatFieldMaxTokens && reChatMaxTokensRejected.MatchString(errText) {
		next = chatFieldMaxCompletionTokens
	}
	if next == cur {
		return false
	}
	k := llm.CompatEndpointKey(ep)
	openAIWireCompat.mu.Lock()
	openAIWireCompat.chatTokenField[k] = next
	openAIWireCompat.mu.Unlock()
	return true
}

func wantsChatCacheBreakpoints(modelID string) bool {
	return reClaudeOnChatModel.MatchString(strings.TrimSpace(modelID))
}

func addChatMessageCacheBreakpoint(msg map[string]any) (map[string]any, bool) {
	ephemeral := map[string]any{"type": "ephemeral"}
	switch content := msg["content"].(type) {
	case string:
		if strings.TrimSpace(content) == "" {
			return msg, false
		}
		cp := make(map[string]any, len(msg))
		for k, v := range msg {
			cp[k] = v
		}
		cp["content"] = []map[string]any{
			{"type": "text", "text": content, "cache_control": ephemeral},
		}
		return cp, true
	case []map[string]any:
		lastText := -1
		for i := len(content) - 1; i >= 0; i-- {
			if typ, _ := content[i]["type"].(string); typ == "text" {
				if txt, _ := content[i]["text"].(string); strings.TrimSpace(txt) != "" {
					lastText = i
					break
				}
			}
		}
		if lastText < 0 {
			return msg, false
		}
		parts := make([]map[string]any, len(content))
		for i, p := range content {
			if i == lastText {
				pcp := make(map[string]any, len(p)+1)
				for k, v := range p {
					pcp[k] = v
				}
				pcp["cache_control"] = ephemeral
				parts[i] = pcp
			} else {
				parts[i] = p
			}
		}
		cp := make(map[string]any, len(msg))
		for k, v := range msg {
			cp[k] = v
		}
		cp["content"] = parts
		return cp, true
	default:
		return msg, false
	}
}

// applyChatCacheBreakpoints 为经 Chat Completions 中转的 Claude 模型在 system 与末尾至多 2 条有字消息上添加 ephemeral 缓存断点。
func applyChatCacheBreakpoints(msgs []map[string]any) ([]map[string]any, bool) {
	if len(msgs) == 0 {
		return msgs, false
	}
	out := make([]map[string]any, len(msgs))
	copy(out, msgs)
	applied := false
	start := 0
	if role, _ := out[0]["role"].(string); role == "system" {
		if marked, ok := addChatMessageCacheBreakpoint(out[0]); ok {
			out[0] = marked
			applied = true
		}
		start = 1
	}
	placed := 0
	for i := len(out) - 1; i >= start && placed < 2; i-- {
		if marked, ok := addChatMessageCacheBreakpoint(out[i]); ok {
			out[i] = marked
			applied = true
			placed++
		}
	}
	return out, applied
}

func isResponsesToolImagesLifted(ep llm.CompatEndpoint, explicitMode string) bool {
	if strings.EqualFold(strings.TrimSpace(explicitMode), "lifted") {
		return true
	}
	openAIWireCompat.mu.RLock()
	defer openAIWireCompat.mu.RUnlock()
	return openAIWireCompat.respToolImagesLifted[llm.CompatEndpointKey(ep)]
}

func learnResponsesToolImages(ep llm.CompatEndpoint, errText string, sent *llm.SentParams) bool {
	if sent != nil && !sent.ToolImagesInline {
		return false
	}
	if !reRespToolImgRefused.MatchString(errText) {
		return false
	}
	k := llm.CompatEndpointKey(ep)
	openAIWireCompat.mu.Lock()
	defer openAIWireCompat.mu.Unlock()
	if openAIWireCompat.respToolImagesLifted[k] {
		return false
	}
	openAIWireCompat.respToolImagesLifted[k] = true
	return true
}

func getResponsesToolPairing(ep llm.CompatEndpoint) string {
	openAIWireCompat.mu.RLock()
	p := openAIWireCompat.respToolPairing[llm.CompatEndpointKey(ep)]
	openAIWireCompat.mu.RUnlock()
	if p == "" {
		return responsesPairingGrouped
	}
	return p
}

func learnResponsesToolPairing(ep llm.CompatEndpoint, errText string) bool {
	if !reRespNeedsInterleave.MatchString(errText) {
		return false
	}
	k := llm.CompatEndpointKey(ep)
	openAIWireCompat.mu.Lock()
	defer openAIWireCompat.mu.Unlock()
	if openAIWireCompat.respToolPairing[k] == responsesPairingInterleaved {
		return false
	}
	openAIWireCompat.respToolPairing[k] = responsesPairingInterleaved
	return true
}

func needsLeadingReasoning(ep llm.CompatEndpoint, dialect llm.VendorThinkingDialect) bool {
	if dialect.LeadingReasoning {
		return true
	}
	openAIWireCompat.mu.RLock()
	defer openAIWireCompat.mu.RUnlock()
	return openAIWireCompat.respLeadingReasoning[llm.CompatEndpointKey(ep)]
}

func learnLeadingReasoning(ep llm.CompatEndpoint, dialect llm.VendorThinkingDialect, errText string) bool {
	if needsLeadingReasoning(ep, dialect) || !reRespLeadingMustBack.MatchString(errText) {
		return false
	}
	k := llm.CompatEndpointKey(ep)
	openAIWireCompat.mu.Lock()
	defer openAIWireCompat.mu.Unlock()
	if openAIWireCompat.respLeadingReasoning[k] {
		return false
	}
	openAIWireCompat.respLeadingReasoning[k] = true
	return true
}

func usesTopLevelInstructions(ep llm.CompatEndpoint) bool {
	openAIWireCompat.mu.RLock()
	defer openAIWireCompat.mu.RUnlock()
	return openAIWireCompat.respTopInstructions[llm.CompatEndpointKey(ep)]
}

func learnResponsesSystemFallback(ep llm.CompatEndpoint, errText string, sent *llm.SentParams) bool {
	if sent == nil || !sent.SystemAsDeveloper || !reRespDeveloperRefuse.MatchString(errText) {
		return false
	}
	k := llm.CompatEndpointKey(ep)
	openAIWireCompat.mu.Lock()
	defer openAIWireCompat.mu.Unlock()
	if openAIWireCompat.respTopInstructions[k] {
		return false
	}
	openAIWireCompat.respTopInstructions[k] = true
	return true
}
