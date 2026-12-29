// anthropic_compat.go 维护 Anthropic Messages 协议私有运行期自学习轴：
// 三层作用域签名回放降级、budget->adaptive 切换、interleaved-thinking beta 撤回、常开思考/密文块/工具图/DeepSeek 思考补位学习。
package anthropic

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"

	"plume/internal/core/llm"
)

const (
	interleavedThinkingBeta = "interleaved-thinking-2025-05-14"
	sessionReplayLimit      = 256
)

// AnthropicThinkingReplay 控制历史思考块在 Anthropic Messages 协议上的回放档位。
type AnthropicThinkingReplay string

const (
	// thinkingReplayUnsigned 连无签名思考块也以 signature:"" 回放（适配 DeepSeek/Z.AI/Moonshot 兼容端点）。
	thinkingReplayUnsigned AnthropicThinkingReplay = "unsigned"
	// thinkingReplaySignedOnly 仅回放带有效签名的思考块与密文块（官方 api.anthropic.com 默认）。
	thinkingReplaySignedOnly AnthropicThinkingReplay = "signed-only"
	// thinkingReplayNone 跳过全部历史思考块（最后兜底档）。
	thinkingReplayNone AnthropicThinkingReplay = "none"
)

var anthropicThinkingLadder = []AnthropicThinkingReplay{
	thinkingReplayUnsigned,
	thinkingReplaySignedOnly,
	thinkingReplayNone,
}

var anthropicDroppedParamsAllowlist = []llm.DroppedParam{
	llm.ParamCacheControl,
	llm.ParamSampling,
	llm.ParamResponseFormat,
}

type pendingReplayWitness struct {
	session string
	level   AnthropicThinkingReplay
}

type anthropicCompatRegistry struct {
	mu                sync.RWMutex
	learnedReplay     map[string]AnthropicThinkingReplay
	sessionReplay     map[string]AnthropicThinkingReplay
	sessionReplayKeys []string
	pendingReplay     map[string]pendingReplayWitness
	learnedAdaptive   map[string]bool
	refusedInterleave map[string]bool
	refusedThinkOff   map[string]bool
	refusedRedacted   map[string]bool
	liftedToolImages  map[string]bool
	paddedThinking    map[string]bool
}

var anthropicCompat = newAnthropicCompatRegistry()

func newAnthropicCompatRegistry() *anthropicCompatRegistry {
	return &anthropicCompatRegistry{
		learnedReplay:     map[string]AnthropicThinkingReplay{},
		sessionReplay:     map[string]AnthropicThinkingReplay{},
		pendingReplay:     map[string]pendingReplayWitness{},
		learnedAdaptive:   map[string]bool{},
		refusedInterleave: map[string]bool{},
		refusedThinkOff:   map[string]bool{},
		refusedRedacted:   map[string]bool{},
		liftedToolImages:  map[string]bool{},
		paddedThinking:    map[string]bool{},
	}
}

func init() {
	llm.RegisterCompatReset(resetAnthropicCompat)
}

func resetAnthropicCompat() {
	anthropicCompat.mu.Lock()
	defer anthropicCompat.mu.Unlock()
	anthropicCompat.learnedReplay = map[string]AnthropicThinkingReplay{}
	anthropicCompat.sessionReplay = map[string]AnthropicThinkingReplay{}
	anthropicCompat.sessionReplayKeys = nil
	anthropicCompat.pendingReplay = map[string]pendingReplayWitness{}
	anthropicCompat.learnedAdaptive = map[string]bool{}
	anthropicCompat.refusedInterleave = map[string]bool{}
	anthropicCompat.refusedThinkOff = map[string]bool{}
	anthropicCompat.refusedRedacted = map[string]bool{}
	anthropicCompat.liftedToolImages = map[string]bool{}
	anthropicCompat.paddedThinking = map[string]bool{}
}

var (
	reSignedAnthropicModel = regexp.MustCompile(`(?i)(?:^|[/.:-])(?:claude-|fable-)`)
	// 对齐 Electron SIGNING_GATEWAYS：Cloudflare AI Gateway / Vertex / Bedrock / Azure AI 均执行 Anthropic 签名协议。
	reAnthropicSigningGateways = []*regexp.Regexp{
		regexp.MustCompile(`(?i)gateway\.ai\.cloudflare\.com/.+/anthropic(?:/|$)`),
		regexp.MustCompile(`(?i)aiplatform\.googleapis\.com/.+/publishers/anthropic/`),
		regexp.MustCompile(`(?i)(?:^|//|\.)bedrock-runtime\.[a-z0-9-]+\.amazonaws\.com`),
		regexp.MustCompile(`(?i)(?:^|//|\.)[a-z0-9-]+\.(?:inference|services)\.ai\.azure\.com`),
	}
	reThinkingSigRejected = []*regexp.Regexp{
		regexp.MustCompile("(?i)invalid\\s+`?signature`?\\s+in\\s+`?thinking`?(?:\\s+block)?"),
		regexp.MustCompile(`(?i)thinking\.signature\b[^"\n]{0,32}\brequired\b`),
		regexp.MustCompile("(?i)thinking`?\\s+blocks?\\b[^.\\n]{0,80}\\bcannot be modified"),
	}
	reRequiresThinking = regexp.MustCompile(`(?i)(?:reasoning(?:_content|_text)?|thinking)\b.{0,40}must be passed back`)
	reAdaptiveRequired = []*regexp.Regexp{
		regexp.MustCompile(`(?i)thinking\.type\.adaptive`),
		regexp.MustCompile(`(?i)thinking\.type\.enabled[^.\n]{0,40}not supported`),
		regexp.MustCompile(`(?i)budget_tokens[^.\n]{0,60}(?:not supported|unsupported|deprecated|no longer|not permitted|not allowed|removed)`),
	}
	reInterleavedBetaRefused = regexp.MustCompile(`(?i)anthropic[-_]beta|interleaved[-_]thinking|\bbeta[ _-]?flag`)
	reThinkingOffRefused     = regexp.MustCompile(`(?i)always engages in thinking|不可关闭|enable_thinking[^.\n]{0,40}true|requires adaptive thinking|thinking\.type[^.\n]{0,30}disabled[^.\n]{0,40}(?:not supported|not allowed|unsupported|invalid)|does not support disabled thinking`)
	reRedactedRefused        = regexp.MustCompile(`(?i)redacted_thinking[^.\n]{0,80}(?:not supported|unsupported|unknown|invalid|unrecognized|not allowed)`)
	reAnthropicToolImgRefuse = regexp.MustCompile(`(?i)tool(?:_result)?[\s\S]{0,60}(?:image|image_url)[\s\S]{0,60}(?:not supported|not allowed|only text)|only text tool (?:outputs?|results?) (?:is |are )?(?:supported|allowed)`)
)

func isSignedAnthropicEndpoint(baseURL, modelID string) bool {
	if reSignedAnthropicModel.MatchString(strings.TrimSpace(modelID)) {
		return true
	}
	raw := strings.TrimSpace(baseURL)
	// 空地址或无法解析的地址按保守签名端处理，避免配置缺失时误发无签名思考块触发官方 400。
	if raw == "" {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return true
	}
	host := strings.ToLower(u.Hostname())
	if host == "anthropic.com" || strings.HasSuffix(host, ".anthropic.com") {
		return true
	}
	lowerRaw := strings.ToLower(raw)
	for _, re := range reAnthropicSigningGateways {
		if re.MatchString(lowerRaw) {
			return true
		}
	}
	return false
}

func defaultAnthropicThinkingReplay(baseURL, modelID string) AnthropicThinkingReplay {
	if isSignedAnthropicEndpoint(baseURL, modelID) {
		return thinkingReplaySignedOnly
	}
	return thinkingReplayUnsigned
}

func touchSessionReplayKeyLocked(sessKey string) {
	if idx := slices.Index(anthropicCompat.sessionReplayKeys, sessKey); idx >= 0 {
		anthropicCompat.sessionReplayKeys = append(anthropicCompat.sessionReplayKeys[:idx], anthropicCompat.sessionReplayKeys[idx+1:]...)
	}
	anthropicCompat.sessionReplayKeys = append(anthropicCompat.sessionReplayKeys, sessKey)
	for len(anthropicCompat.sessionReplayKeys) > sessionReplayLimit {
		oldest := anthropicCompat.sessionReplayKeys[0]
		anthropicCompat.sessionReplayKeys = anthropicCompat.sessionReplayKeys[1:]
		delete(anthropicCompat.sessionReplay, oldest)
	}
}

func deleteSessionReplayKeyLocked(sessKey string) {
	delete(anthropicCompat.sessionReplay, sessKey)
	if idx := slices.Index(anthropicCompat.sessionReplayKeys, sessKey); idx >= 0 {
		anthropicCompat.sessionReplayKeys = append(anthropicCompat.sessionReplayKeys[:idx], anthropicCompat.sessionReplayKeys[idx+1:]...)
	}
}

func resolveAnthropicThinkingReplay(ep llm.CompatEndpoint, sessionID string) AnthropicThinkingReplay {
	epKey := llm.CompatEndpointKey(ep)
	sid := strings.TrimSpace(sessionID)

	if sid != "" {
		sessKey := epKey + "\x00" + sid
		anthropicCompat.mu.Lock()
		level, ok := anthropicCompat.sessionReplay[sessKey]
		if ok {
			touchSessionReplayKeyLocked(sessKey)
			anthropicCompat.mu.Unlock()
			return level
		}
		if learned, hasLearned := anthropicCompat.learnedReplay[epKey]; hasLearned {
			anthropicCompat.mu.Unlock()
			return learned
		}
		anthropicCompat.mu.Unlock()
		return defaultAnthropicThinkingReplay(ep.BaseURL, ep.ModelID)
	}

	anthropicCompat.mu.RLock()
	defer anthropicCompat.mu.RUnlock()
	if level, ok := anthropicCompat.learnedReplay[epKey]; ok {
		return level
	}
	return defaultAnthropicThinkingReplay(ep.BaseURL, ep.ModelID)
}

func stepAnthropicThinkingReplay(now, fallback AnthropicThinkingReplay, errText string) (AnthropicThinkingReplay, string) {
	if reRequiresThinking.MatchString(errText) {
		if now == fallback {
			return "", ""
		}
		return fallback, "up"
	}
	matched := false
	for _, re := range reThinkingSigRejected {
		if re.MatchString(errText) {
			matched = true
			break
		}
	}
	if !matched {
		return "", ""
	}
	idx := slices.Index(anthropicThinkingLadder, now)
	if idx < 0 || idx+1 >= len(anthropicThinkingLadder) {
		return "", ""
	}
	return anthropicThinkingLadder[idx+1], "down"
}

// settleAnthropicThinkingReplay 仅在降级或恢复后的重发成功时提交状态：
// 单会话先记会话级，两个不同会话均印证后才升级为端点级进程记忆，避免单条坏历史污染全局会话。
func settleAnthropicThinkingReplay(ep llm.CompatEndpoint, sessionID string, level AnthropicThinkingReplay, direction string) {
	epKey := llm.CompatEndpointKey(ep)
	sid := strings.TrimSpace(sessionID)

	anthropicCompat.mu.Lock()
	defer anthropicCompat.mu.Unlock()

	if direction == "up" {
		if sid != "" {
			deleteSessionReplayKeyLocked(epKey + "\x00" + sid)
		}
		delete(anthropicCompat.learnedReplay, epKey)
		delete(anthropicCompat.pendingReplay, epKey)
		return
	}
	if sid == "" {
		return
	}
	sessKey := epKey + "\x00" + sid
	anthropicCompat.sessionReplay[sessKey] = level
	touchSessionReplayKeyLocked(sessKey)

	pending, hasPending := anthropicCompat.pendingReplay[epKey]
	if !hasPending || pending.session == sid {
		anthropicCompat.pendingReplay[epKey] = pendingReplayWitness{session: sid, level: level}
		return
	}
	// 两个不同会话各自印证后，取较浅一档提升到端点级，确保该档以上已被双重证明不可用。
	idxA := slices.Index(anthropicThinkingLadder, pending.level)
	idxB := slices.Index(anthropicThinkingLadder, level)
	agreedIdx := min(idxA, idxB)
	if agreedIdx >= 0 {
		agreed := anthropicThinkingLadder[agreedIdx]
		cur, exists := anthropicCompat.learnedReplay[epKey]
		if !exists || agreedIdx > slices.Index(anthropicThinkingLadder, cur) {
			anthropicCompat.learnedReplay[epKey] = agreed
		}
	}
	delete(anthropicCompat.pendingReplay, epKey)
}

func usesAdaptiveThinking(ep llm.CompatEndpoint) bool {
	anthropicCompat.mu.RLock()
	defer anthropicCompat.mu.RUnlock()
	return anthropicCompat.learnedAdaptive[llm.CompatEndpointKey(ep)]
}

func learnAdaptiveThinking(ep llm.CompatEndpoint, errText string, sent *llm.SentParams) bool {
	if sent != nil && !sent.ThinkingBudget {
		return false
	}
	matched := false
	for _, re := range reAdaptiveRequired {
		if re.MatchString(errText) {
			matched = true
			break
		}
	}
	if !matched {
		return false
	}
	k := llm.CompatEndpointKey(ep)
	anthropicCompat.mu.Lock()
	defer anthropicCompat.mu.Unlock()
	if anthropicCompat.learnedAdaptive[k] {
		return false
	}
	anthropicCompat.learnedAdaptive[k] = true
	return true
}

func isInterleavedRefused(ep llm.CompatEndpoint) bool {
	anthropicCompat.mu.RLock()
	defer anthropicCompat.mu.RUnlock()
	return anthropicCompat.refusedInterleave[llm.CompatEndpointKey(ep)]
}

func learnInterleavedRefused(ep llm.CompatEndpoint, errText string, sent *llm.SentParams) bool {
	if sent == nil || !sent.InterleavedBeta || !reInterleavedBetaRefused.MatchString(errText) {
		return false
	}
	k := llm.CompatEndpointKey(ep)
	anthropicCompat.mu.Lock()
	defer anthropicCompat.mu.Unlock()
	if anthropicCompat.refusedInterleave[k] {
		return false
	}
	anthropicCompat.refusedInterleave[k] = true
	return true
}

func isThinkingOffRefused(ep llm.CompatEndpoint) bool {
	anthropicCompat.mu.RLock()
	defer anthropicCompat.mu.RUnlock()
	return anthropicCompat.refusedThinkOff[llm.CompatEndpointKey(ep)]
}

func learnThinkingOffRefused(ep llm.CompatEndpoint, errText string, sent *llm.SentParams) bool {
	if sent == nil || !sent.ThinkingOff || !reThinkingOffRefused.MatchString(errText) {
		return false
	}
	k := llm.CompatEndpointKey(ep)
	anthropicCompat.mu.Lock()
	defer anthropicCompat.mu.Unlock()
	if anthropicCompat.refusedThinkOff[k] {
		return false
	}
	anthropicCompat.refusedThinkOff[k] = true
	return true
}

func isRedactedRefused(ep llm.CompatEndpoint) bool {
	anthropicCompat.mu.RLock()
	defer anthropicCompat.mu.RUnlock()
	return anthropicCompat.refusedRedacted[llm.CompatEndpointKey(ep)]
}

func learnRedactedRefused(ep llm.CompatEndpoint, errText string, sent *llm.SentParams) bool {
	if sent == nil || !sent.RedactedThinking || !reRedactedRefused.MatchString(errText) {
		return false
	}
	k := llm.CompatEndpointKey(ep)
	anthropicCompat.mu.Lock()
	defer anthropicCompat.mu.Unlock()
	if anthropicCompat.refusedRedacted[k] {
		return false
	}
	anthropicCompat.refusedRedacted[k] = true
	return true
}

func isAnthropicToolImagesLifted(ep llm.CompatEndpoint) bool {
	anthropicCompat.mu.RLock()
	defer anthropicCompat.mu.RUnlock()
	return anthropicCompat.liftedToolImages[llm.CompatEndpointKey(ep)]
}

func learnAnthropicToolImagesLifted(ep llm.CompatEndpoint, errText string, sent *llm.SentParams) bool {
	if sent == nil || !sent.ToolImagesInline || !reAnthropicToolImgRefuse.MatchString(errText) {
		return false
	}
	k := llm.CompatEndpointKey(ep)
	anthropicCompat.mu.Lock()
	defer anthropicCompat.mu.Unlock()
	if anthropicCompat.liftedToolImages[k] {
		return false
	}
	anthropicCompat.liftedToolImages[k] = true
	return true
}

func padsAnthropicThinking(ep llm.CompatEndpoint) bool {
	anthropicCompat.mu.RLock()
	defer anthropicCompat.mu.RUnlock()
	return anthropicCompat.paddedThinking[llm.CompatEndpointKey(ep)]
}

func learnAnthropicThinkingPadding(ep llm.CompatEndpoint, errText string) bool {
	if !reRequiresThinking.MatchString(errText) {
		return false
	}
	k := llm.CompatEndpointKey(ep)
	anthropicCompat.mu.Lock()
	defer anthropicCompat.mu.Unlock()
	if anthropicCompat.paddedThinking[k] {
		return false
	}
	anthropicCompat.paddedThinking[k] = true
	return true
}
