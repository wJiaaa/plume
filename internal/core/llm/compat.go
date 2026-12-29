// compat.go 实现进程内 LLM 运行期 400 参数自适应降级、推理回放梯子/补空串学习与流式 <think> 拆分器。
// 所有学习结论仅驻留内存不落盘，严格按端点四元组 (providerID, normalizedBaseURL, wireProtocol, modelID) 隔离，
// 防止第三方兼容网关的参数降级污染官方直连端点。
package llm

import (
	"net/url"
	"path"
	"regexp"
	"strings"
	"sync"
)

// CompatEndpoint 唯一标识运行期参数与推理兼容学习的隔离端点，确保同一模型名在不同网关或协议下互不污染。
type CompatEndpoint struct {
	ProviderID   string
	BaseURL      string
	WireProtocol APIFormat
	ModelID      string
}

// NormalizeCompatBaseURL 规范化端点 BaseURL（小写 scheme/host、剥离默认端口与尾斜杠、去除 query/fragment），
// 使等价端点写法共享同一学习键、不同代理网关严格隔离。
func NormalizeCompatBaseURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return strings.TrimRight(strings.ToLower(trimmed), "/")
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Host)
	if (scheme == "https" && strings.HasSuffix(host, ":443")) || (scheme == "http" && strings.HasSuffix(host, ":80")) {
		host = strings.TrimSuffix(strings.TrimSuffix(host, ":443"), ":80")
	}
	cleanPath := ""
	if p := strings.TrimSpace(u.Path); p != "" && p != "/" {
		cleanPath = strings.TrimRight(path.Clean("/"+p), "/")
		if cleanPath == "/" {
			cleanPath = ""
		}
	}
	return scheme + "://" + host + cleanPath
}

// DroppedParam 表示端点拒绝后可在后续请求中安全撤回的非必需请求参数。
type DroppedParam string

// ParamReasoningOff 等常量标识因兼容目标模型而在请求编码阶段被主动降级丢弃的参数项。
const (
	ParamReasoningOff     DroppedParam = "reasoning-off"
	ParamReasoningSummary DroppedParam = "reasoning-summary"
	ParamToolChoice       DroppedParam = "tool-choice"
	ParamSampling         DroppedParam = "sampling"
	ParamIncludeEncrypted DroppedParam = "include-encrypted"
	ParamCacheKey         DroppedParam = "cache-key"
	ParamCacheControl     DroppedParam = "cache-control"
	ParamServiceTier      DroppedParam = "service-tier"
	ParamResponseFormat   DroppedParam = "response-format"
)

// SentParams 记录本次请求实际发出的易被拒绝参数或形态，防止未发对应字段时误学降级。
type SentParams struct {
	ReasoningOff      bool
	ServiceTier       bool
	CacheControl      bool
	ToolChoice        bool
	Sampling          bool
	ResponseFormat    bool
	Effort            string
	InterleavedBeta   bool
	ThinkingOff       bool
	ThinkingBudget    bool
	RedactedThinking  bool
	ToolImagesInline  bool
	SystemAsDeveloper bool
}

// ReasoningReplay 表示助手历史推理块在下一轮请求里的回放档位（从严到宽单调降级）。
type ReasoningReplay string

// ReasoningReplayAll 等常量控制多轮对话中历史推理块的回传与保留策略。
const (
	ReasoningReplayAll     ReasoningReplay = "replay"
	ReasoningReplayHandled ReasoningReplay = "handled"
	ReasoningReplayOmit    ReasoningReplay = "omit"
)

// ThinkTagField 标记由正文开头内联 <think>...</think> 切出的思考块（回放时原样包回正文前）。
const ThinkTagField = "<think>"

// ResponsesReasoningField 标记来自 OpenAI Responses 协议的推理块，防止被误当作 Anthropic 原生签名块回发。
const ResponsesReasoningField = "responses"

type paramSignal struct {
	pattern *regexp.Regexp
	drop    DroppedParam
}

var requestParamSignals = []paramSignal{
	{
		pattern: regexp.MustCompile(`(?i)none is not a valid ThinkingLevel|(?:Invalid|Unsupported) value: ['"]none['"]|reasoning[._]effort[^.\n]{0,40}?['"` + "`" + `]none['"` + "`" + `][^.\n]{0,40}?(?:not supported|unsupported|invalid|not a valid|not allowed)|reasoning[._]effort['"` + "`" + `]?[^.\n]{0,40}?(?:does not support|not supported|unsupported|invalid|not allowed)[^.\n]{0,20}?['"` + "`" + `]none['"` + "`" + `]|thinking_level'[^'\n]{0,200}?\\?"none\\?"`),
		drop:    ParamReasoningOff,
	},
	{
		pattern: regexp.MustCompile(`(?i)must be verified to generate reasoning summar|reasoning\.summary`),
		drop:    ParamReasoningSummary,
	},
	{
		pattern: regexp.MustCompile(`(?i)tool_choice`),
		drop:    ParamToolChoice,
	},
	{
		pattern: regexp.MustCompile(`(?i)(?:unsupported\s+(?:value|parameter)\s*:\s*)?["'` + "`" + `]?(?:temperature|top_p|top_k|min_p|frequency_penalty|presence_penalty|repetition_penalty)["'` + "`" + `]?[^.]{0,60}?(?:does not support|is not supported|not supported with this model|only the default)`),
		drop:    ParamSampling,
	},
	{
		pattern: regexp.MustCompile(`(?i)include.{0,30}encrypted_content|encrypted_content.{0,30}(?:not supported|unsupported|invalid)`),
		drop:    ParamIncludeEncrypted,
	},
	{
		pattern: regexp.MustCompile(`(?i)prompt_cache_key`),
		drop:    ParamCacheKey,
	},
	{
		pattern: regexp.MustCompile(`(?i)cache_control`),
		drop:    ParamCacheControl,
	},
	{
		pattern: regexp.MustCompile(`(?i)\bservice_tier\b`),
		drop:    ParamServiceTier,
	},
	{
		pattern: regexp.MustCompile(`(?i)(?:response_format|text\.format|output_config\.format|json_schema)[^.\n]{0,80}?(?:not supported|unsupported|unknown|unrecognized|invalid|extra_forbidden|not permitted|not allowed)`),
		drop:    ParamResponseFormat,
	},
}

var (
	reasoningRequiresRe = regexp.MustCompile(`(?i)reasoning(?:_content|_text)?.{0,40}must be passed back`)
	reasoningRejectsRe  = []*regexp.Regexp{
		regexp.MustCompile(`(?i)thinking\.(?:thinking|signature).{0,20}(?:required|missing)`),
		regexp.MustCompile(`(?i)Expected a\(n\) 'messages' array element to be an object`),
		regexp.MustCompile(`(?i)maximum length 0`),
	}
	reasoningRejectsFieldRe = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\breasoning_(?:content|text)\b[\s\S]{0,60}?(?:extra inputs are not permitted|extra_forbidden|unsupported|not supported|unrecognized|unknown|not permitted|not allowed)`),
		regexp.MustCompile(`(?i)(?:extra_forbidden|unknown field|unrecognized (?:request )?argument|unknown (?:parameter|argument|property))[\s\S]{0,80}?\breasoning_(?:content|text)\b`),
		regexp.MustCompile(`(?i)messages[^\]]{0,30}?\breasoning(?:[^.\w]|$)[\s\S]{0,60}?(?:extra inputs are not permitted|extra_forbidden|unsupported|not supported|unrecognized|unknown|not permitted|not allowed)`),
	}
)

type compatRegistry struct {
	mu            sync.RWMutex
	dropped       map[string]map[DroppedParam]bool
	replay        map[string]ReasoningReplay
	retried       map[string]bool
	padded        map[string]bool
	effortAllowed map[string][]ThinkingOption
	resetHooks    []func()
}

var globalCompat = &compatRegistry{
	dropped:       map[string]map[DroppedParam]bool{},
	replay:        map[string]ReasoningReplay{},
	retried:       map[string]bool{},
	padded:        map[string]bool{},
	effortAllowed: map[string][]ThinkingOption{},
}

// RegisterCompatReset 注册子包私有学习表的清空回调，使 ResetCompatForTest 一键重置全部协议学习状态。
func RegisterCompatReset(fn func()) {
	if fn == nil {
		return
	}
	globalCompat.mu.Lock()
	globalCompat.resetHooks = append(globalCompat.resetHooks, fn)
	globalCompat.mu.Unlock()
}

// CompatEndpointKey 返回端点四元组的规范化隔离键，供各协议私有学习表复用同一键空间。
func CompatEndpointKey(ep CompatEndpoint) string {
	return strings.ToLower(strings.TrimSpace(ep.ProviderID)) +
		"\x00" + NormalizeCompatBaseURL(ep.BaseURL) +
		"\x00" + strings.ToLower(strings.TrimSpace(string(ep.WireProtocol))) +
		"\x00" + strings.ToLower(strings.TrimSpace(ep.ModelID))
}

// IsParamDropped 报告该端点是否已学到应撤回指定请求参数。
func IsParamDropped(ep CompatEndpoint, param DroppedParam) bool {
	k := CompatEndpointKey(ep)
	globalCompat.mu.RLock()
	defer globalCompat.mu.RUnlock()
	return globalCompat.dropped[k][param]
}

// LearnDroppedParam 根据 400 错误文本识别并记住被端点拒绝的参数；仅在学到新降级时返回 true。
func LearnDroppedParam(ep CompatEndpoint, errText string, sent *SentParams) bool {
	return LearnDroppedParamFor(ep, errText, sent)
}

// LearnDroppedParamFor 按调用方协议白名单（allowed 为空表示不限）从 400 文本学习被拒参数，
// 避免一条协议学到自己压根未发的另一协议字段而触发无意义原样重发。
func LearnDroppedParamFor(ep CompatEndpoint, errText string, sent *SentParams, allowed ...DroppedParam) bool {
	if strings.TrimSpace(errText) == "" {
		return false
	}
	var allowSet map[DroppedParam]bool
	if len(allowed) > 0 {
		allowSet = make(map[DroppedParam]bool, len(allowed))
		for _, p := range allowed {
			allowSet[p] = true
		}
	}
	var hits []DroppedParam
	for _, sig := range requestParamSignals {
		if allowSet != nil && !allowSet[sig.drop] {
			continue
		}
		if !sig.pattern.MatchString(errText) {
			continue
		}
		if sig.drop == ParamReasoningOff && sent != nil && !sent.ReasoningOff {
			continue
		}
		if sig.drop == ParamServiceTier && sent != nil && !sent.ServiceTier {
			continue
		}
		if sig.drop == ParamCacheControl && sent != nil && !sent.CacheControl {
			continue
		}
		if sig.drop == ParamToolChoice && sent != nil && !sent.ToolChoice {
			continue
		}
		if sig.drop == ParamSampling && sent != nil && !sent.Sampling {
			continue
		}
		if sig.drop == ParamResponseFormat && sent != nil && !sent.ResponseFormat {
			continue
		}
		hits = append(hits, sig.drop)
	}
	if len(hits) == 0 {
		return false
	}
	k := CompatEndpointKey(ep)
	globalCompat.mu.Lock()
	defer globalCompat.mu.Unlock()
	set := globalCompat.dropped[k]
	if set == nil {
		set = map[DroppedParam]bool{}
		globalCompat.dropped[k] = set
	}
	changed := false
	for _, hit := range hits {
		if !set[hit] {
			set[hit] = true
			changed = true
		}
	}
	return changed
}

// GetReasoningReplay 返回指定端点当前应采用的推理回放档位（缺省为 ReasoningReplayAll）。
func GetReasoningReplay(ep CompatEndpoint) ReasoningReplay {
	k := CompatEndpointKey(ep)
	globalCompat.mu.RLock()
	defer globalCompat.mu.RUnlock()
	if v, ok := globalCompat.replay[k]; ok {
		return v
	}
	return ReasoningReplayAll
}

// PadsMissingReasoning 返回 Chat Completions 历史工具助手轮缺推理时是否应补空串 reasoning_content。
func PadsMissingReasoning(ep CompatEndpoint) bool {
	k := CompatEndpointKey(ep)
	globalCompat.mu.RLock()
	defer globalCompat.mu.RUnlock()
	return globalCompat.padded[k]
}

// LearnReasoningPadding 当端点报 reasoning_content must be passed back 且已在顶格档位时学会补空串。
func LearnReasoningPadding(ep CompatEndpoint, errText string) bool {
	if !reasoningRequiresRe.MatchString(errText) {
		return false
	}
	k := CompatEndpointKey(ep)
	globalCompat.mu.Lock()
	defer globalCompat.mu.Unlock()
	cur := globalCompat.replay[k]
	if cur == "" {
		cur = ReasoningReplayAll
	}
	if cur != ReasoningReplayAll || globalCompat.padded[k] {
		return false
	}
	globalCompat.padded[k] = true
	return true
}

// LearnReasoningCompat 根据端点错误文本调整推理回放梯子（all -> handled -> omit 或一步直退 omit）。
func LearnReasoningCompat(ep CompatEndpoint, errText string) bool {
	if strings.TrimSpace(errText) == "" {
		return false
	}
	k := CompatEndpointKey(ep)
	globalCompat.mu.Lock()
	defer globalCompat.mu.Unlock()
	cur := globalCompat.replay[k]
	if cur == "" {
		cur = ReasoningReplayAll
	}
	if reasoningRequiresRe.MatchString(errText) {
		if cur != ReasoningReplayAll {
			globalCompat.replay[k] = ReasoningReplayAll
			return true
		}
		if !globalCompat.retried[k] {
			globalCompat.retried[k] = true
			return true
		}
		return false
	}
	for _, re := range reasoningRejectsFieldRe {
		if re.MatchString(errText) {
			if cur == ReasoningReplayOmit {
				return false
			}
			globalCompat.replay[k] = ReasoningReplayOmit
			return true
		}
	}
	for _, re := range reasoningRejectsRe {
		if re.MatchString(errText) {
			switch cur {
			case ReasoningReplayAll:
				globalCompat.replay[k] = ReasoningReplayHandled
				return true
			case ReasoningReplayHandled:
				globalCompat.replay[k] = ReasoningReplayOmit
				return true
			default:
				return false
			}
		}
	}
	return false
}

// ResetCompatForTest 清空全部公共与子包私有运行期兼容学习表，仅供单元测试隔离使用。
func ResetCompatForTest() {
	globalCompat.mu.Lock()
	globalCompat.dropped = map[string]map[DroppedParam]bool{}
	globalCompat.replay = map[string]ReasoningReplay{}
	globalCompat.retried = map[string]bool{}
	globalCompat.padded = map[string]bool{}
	globalCompat.effortAllowed = map[string][]ThinkingOption{}
	hooks := append([]func(){}, globalCompat.resetHooks...)
	globalCompat.mu.Unlock()
	for _, fn := range hooks {
		fn()
	}
}

// ThinkSegment 表示流式 <think> 拆分器切出的单段思考或正文增量。
type ThinkSegment struct {
	Thinking bool
	Text     string
}

const (
	thinkOpenTag  = "<think>"
	thinkCloseTag = "</think>"
)

// ThinkTagSplitter 将回复最开头（允许前导空白）的内联 <think>...</think> 流式切分为思考与正文，
// 正确处理跨 SSE chunk 切割的标签边界，并忽略正文中间出现的讨论性 <think> 文本。
type ThinkTagSplitter struct {
	state uint8 // 0=start, 1=inside, 2=after, 3=text
	held  string
}

// NewThinkTagSplitter 构造一个新的流式 <think> 拆分器。
func NewThinkTagSplitter() *ThinkTagSplitter { return &ThinkTagSplitter{} }

// Push 消费单个流式正文增量并返回可立即派发的思考/正文片段。
func (s *ThinkTagSplitter) Push(chunk string) []ThinkSegment {
	if chunk == "" {
		return nil
	}
	if s.state == 3 {
		return []ThinkSegment{{Thinking: false, Text: chunk}}
	}
	var out []ThinkSegment
	rest := chunk
	if s.state == 0 {
		buffered := s.held + rest
		trimmed := strings.TrimLeft(buffered, " \t\r\n")
		if strings.HasPrefix(trimmed, thinkOpenTag) {
			s.state = 1
			s.held = ""
			rest = trimmed[len(thinkOpenTag):]
		} else if strings.HasPrefix(thinkOpenTag, trimmed) {
			s.held = buffered
			return out
		} else {
			s.state = 3
			s.held = ""
			return []ThinkSegment{{Thinking: false, Text: buffered}}
		}
	}
	if s.state == 1 {
		buffered := s.held + rest
		idx := strings.Index(buffered, thinkCloseTag)
		if idx < 0 {
			keep := partialTagSuffix(buffered, thinkCloseTag)
			s.held = buffered[len(buffered)-keep:]
			if thinking := buffered[:len(buffered)-keep]; thinking != "" {
				out = append(out, ThinkSegment{Thinking: true, Text: thinking})
			}
			return out
		}
		s.held = ""
		if idx > 0 {
			out = append(out, ThinkSegment{Thinking: true, Text: buffered[:idx]})
		}
		s.state = 2
		rest = buffered[idx+len(thinkCloseTag):]
	}
	if s.state == 2 {
		rest = strings.TrimLeft(rest, " \t\r\n")
		if rest == "" {
			return out
		}
		s.state = 3
	}
	out = append(out, ThinkSegment{Thinking: false, Text: rest})
	return out
}

// End 在流结束时冲刷残留缓冲（未闭合 <think> 内的残留按思考交出）。
func (s *ThinkTagSplitter) End() []ThinkSegment {
	held := s.held
	s.held = ""
	if held == "" {
		return nil
	}
	return []ThinkSegment{{Thinking: s.state == 1, Text: held}}
}

func partialTagSuffix(text, tag string) int {
	maxLen := min(len(tag)-1, len(text))
	for l := maxLen; l > 0; l-- {
		if strings.HasSuffix(text, tag[:l]) {
			return l
		}
	}
	return 0
}
