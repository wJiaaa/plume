// vendor_dialect.go 定义按模型与端点先验查表的思考协议方言，统一三种线协议的前置规则单一事实源。
package llm

import (
	"regexp"
	"strings"
	"time"
)

// deepseekCacheHotWindow 是 DeepSeek KV 缓存实测可靠热窗（文档称数小时至数天，实测 1 小时内高命中）。
const deepseekCacheHotWindow = time.Hour

// AnthropicThinkingOn 描述 Anthropic Messages 协议开启思考时的线缆表达形态。
type AnthropicThinkingOn string

const (
	// AnthropicThinkingBudget 发送 thinking:{type:"enabled",budget_tokens}（默认形态）。
	AnthropicThinkingBudget AnthropicThinkingOn = "budget"
	// AnthropicThinkingAdaptive 发送 thinking:{type:"adaptive"} 与 output_config.effort。
	AnthropicThinkingAdaptive AnthropicThinkingOn = "adaptive"
	// AnthropicThinkingEnabledEffort 发送 thinking:{type:"enabled"} 与 output_config.effort（忽略 budget 的兼容端点）。
	AnthropicThinkingEnabledEffort AnthropicThinkingOn = "enabled-effort"
	// AnthropicThinkingEffortOnly 仅发送 output_config.effort、不发 thinking 字段（如 Kimi K3）。
	AnthropicThinkingEffortOnly AnthropicThinkingOn = "effort-only"
)

// VendorThinkingDialect 描述某端点与模型组合在三种线协议上的思考先验方言与厂商缓存热窗。
type VendorThinkingDialect struct {
	Anthropic            AnthropicThinkingOn
	ChatRefusesNone      bool
	ResponsesRefusesNone bool
	LeadingReasoning     bool
	AlwaysOn             bool
	CacheHotWindow       time.Duration
}

type vendorThinkingRule struct {
	model    *regexp.Regexp
	endpoint *regexp.Regexp
	apply    func(*VendorThinkingDialect)
	source   string
}

var (
	reClaudeAdaptive = regexp.MustCompile(`(?i)claude-(?:opus-(?:4-[7-9]|5)|sonnet-5|fable)|(?:^|/)fable-5`)
	reOpenAINoNone   = regexp.MustCompile(`(?i)(?:^|/)(?:o[134]|gpt-5)(?:-|$)`)
	reGeminiNoNone   = regexp.MustCompile(`(?i)gemini|gemma`)
	reGLM5Effort     = regexp.MustCompile(`(?i)glm-5\.[2-9]`)
	reGLM53AlwaysOn  = regexp.MustCompile(`(?i)glm-5\.3`)
	reKimiK3         = regexp.MustCompile(`(?i)(?:^|/)(?:kimi-)?k3(?:[-.\[]|$)`)
	reDeepSeek       = regexp.MustCompile(`(?i)deepseek`)
)

// vendorThinkingRules 仅收录「事先确证、且靠 400 学不会或必然首包 400」的极少量先验规则；
// 顺序即优先级，靠后规则覆写前面同一项字段。
var vendorThinkingRules = []vendorThinkingRule{
	{
		model: reClaudeAdaptive,
		apply: func(d *VendorThinkingDialect) {
			d.Anthropic = AnthropicThinkingAdaptive
		},
		source: "Anthropic 400: thinking.type.enabled is not supported for this model; use adaptive",
	},
	{
		model: reOpenAINoNone,
		apply: func(d *VendorThinkingDialect) {
			d.ResponsesRefusesNone = true
		},
		source: "OpenAI o1/o3/o4/pre-5.1 gpt-5 rejects reasoning.effort='none'",
	},
	{
		model: reGeminiNoNone,
		apply: func(d *VendorThinkingDialect) {
			d.ChatRefusesNone = true
			d.ResponsesRefusesNone = true
		},
		source: "Gemini/Vertex rejects effort='none' (including opaque relay invalid argument)",
	},
	{
		model: reGLM5Effort,
		apply: func(d *VendorThinkingDialect) {
			d.Anthropic = AnthropicThinkingEnabledEffort
		},
		source: "GLM-5.2+ ignores budget_tokens on Anthropic wire and reads output_config.effort",
	},
	{
		model: reGLM53AlwaysOn,
		apply: func(d *VendorThinkingDialect) {
			d.AlwaysOn = true
		},
		source: "GLM-5.3 rejects thinking.type='disabled'",
	},
	{
		model: reKimiK3,
		apply: func(d *VendorThinkingDialect) {
			d.Anthropic = AnthropicThinkingEffortOnly
			d.AlwaysOn = true
		},
		source: "Kimi K3 Messages schema has only output_config.effort and always thinks",
	},
	{
		model: reDeepSeek,
		apply: func(d *VendorThinkingDialect) {
			d.Anthropic = AnthropicThinkingEnabledEffort
			d.LeadingReasoning = true
			d.CacheHotWindow = deepseekCacheHotWindow
		},
		source: "DeepSeek Anthropic API ignores budget_tokens; Responses requires leading reasoning; KV cache stays hot ~1h",
	},
	{
		endpoint: reDeepSeek,
		apply: func(d *VendorThinkingDialect) {
			d.Anthropic = AnthropicThinkingEnabledEffort
			d.LeadingReasoning = true
			d.CacheHotWindow = deepseekCacheHotWindow
		},
		source: "DeepSeek host with aliased model names shares the same Anthropic/Responses dialect and 1h KV cache window",
	},
}

// ResolveVendorThinking 根据端点地址与模型 ID 解析思考协议先验方言。
func ResolveVendorThinking(endpoint, modelID string) VendorThinkingDialect {
	resolved := VendorThinkingDialect{
		Anthropic: AnthropicThinkingBudget,
	}
	ep := strings.TrimSpace(endpoint)
	mid := strings.TrimSpace(modelID)
	for _, rule := range vendorThinkingRules {
		if rule.model != nil && !rule.model.MatchString(mid) {
			continue
		}
		if rule.endpoint != nil && !rule.endpoint.MatchString(ep) {
			continue
		}
		rule.apply(&resolved)
	}
	return resolved
}

// ResolveVendorCacheHotWindow 返回指定端点与模型的前缀缓存热窗时长；无厂商特例时返回 0（由调用方采用默认热窗）。
func ResolveVendorCacheHotWindow(endpoint, modelID string) time.Duration {
	return ResolveVendorThinking(endpoint, modelID).CacheHotWindow
}

// AnthropicThinkingMode 结合先验方言与运行期学到的 adaptive 降级，返回本次请求实际采用的 Anthropic 思考写法。
func AnthropicThinkingMode(dialect VendorThinkingDialect, learnedAdaptive bool) AnthropicThinkingOn {
	if dialect.Anthropic == AnthropicThinkingBudget && learnedAdaptive {
		return AnthropicThinkingAdaptive
	}
	if dialect.Anthropic == "" {
		return AnthropicThinkingBudget
	}
	return dialect.Anthropic
}
