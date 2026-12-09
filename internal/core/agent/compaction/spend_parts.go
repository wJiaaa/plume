// spend_parts.go 实现 spend 账本 10 类 token 比例分摊估算、阶梯计费与 8 类缓存未命中归因（含 1024 token 噪声下限）。
package compaction

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"sync"

	"plume/internal/core/llm"
	"plume/internal/core/session"
)

// CacheMissNoiseFloor 为计入缓存未命中统计的最小 token 落差阈值（低于此值视为抖动不记入）。
const CacheMissNoiseFloor = 1024

// SpendPrefixSnapshot 保存同一会话上一次主请求的输入前缀指纹，用于跨步判定缓存未命中原因。
type SpendPrefixSnapshot struct {
	Provider, Model, SystemHash, ToolsHash string
	MsgHashes                              []string
	PromptTokens, CompactionsCount         int
	ViewsAt                                int64
	WithheldCount                          int
	CacheSeen                              bool
}

// SpendStepContext 承载单步主请求用于填充 spend 账本扩展列的输入上下文。
type SpendStepContext struct {
	System           string
	Sections         []SectionInput
	Tools            []llm.ToolDefinition
	Messages         []llm.Message
	CompactionsCount int
	ViewsAt          int64
	WithheldCount    int
	DiscardedOutput  int
}

// SpendPrefixTracker 线程安全地维护各会话最近一次主请求的缓存前缀快照。
type SpendPrefixTracker struct {
	mu   sync.Mutex
	last map[string]*SpendPrefixSnapshot
}

// NewSpendPrefixTracker 构造会话级 spend 扩展元数据与缓存前缀跟踪器。
func NewSpendPrefixTracker() *SpendPrefixTracker {
	return &SpendPrefixTracker{
		last: map[string]*SpendPrefixSnapshot{},
	}
}

// Forget 清理已关闭或遗忘会话的缓存前缀快照。
func (t *SpendPrefixTracker) Forget(sessionID string) {
	if t == nil || sessionID == "" {
		return
	}
	t.mu.Lock()
	delete(t.last, sessionID)
	t.mu.Unlock()
}

// ComputeSpendCost 按模型基础/阶梯定价计算单步费用，并与缓存未命中成本共享同一费率解析口径。
func ComputeSpendCost(u llm.Usage, pricing *llm.ModelPricing) (float64, bool) {
	if pricing == nil {
		return 0, false
	}
	inTok := max(0, u.Input)
	outTok := max(0, u.Output)
	crTok := max(0, u.CacheRead)
	cwTok := max(0, u.CacheWrite)
	inRate, outRate, crRate, cwRate := resolveSpendRates(inTok+crTok+cwTok, pricing)
	cost := (float64(inTok)*inRate + float64(outTok)*outRate + float64(crTok)*crRate + float64(cwTok)*cwRate) / 1_000_000.0
	return cost, true
}

func resolveSpendRates(promptTotal int, pricing *llm.ModelPricing) (inRate, outRate, crRate, cwRate float64) {
	opt := func(v *float64, fb float64) float64 {
		if v != nil {
			return *v
		}
		return fb
	}
	inRate, outRate = pricing.Input, pricing.Output
	crRate = opt(pricing.CacheRead, pricing.Input)
	cwRate = opt(pricing.CacheWrite, pricing.Input)
	bestAbove := -1.0
	for _, tier := range pricing.Tiers {
		if float64(promptTotal) > tier.AboveTokens && tier.AboveTokens > bestAbove {
			bestAbove, inRate, outRate = tier.AboveTokens, tier.Input, tier.Output
			crRate = opt(tier.CacheRead, opt(pricing.CacheRead, tier.Input))
			cwRate = opt(tier.CacheWrite, opt(pricing.CacheWrite, tier.Input))
		}
	}
	return inRate, outRate, crRate, cwRate
}

// PopulateSpendRecord 为单条 SpendRecord 补全 AttemptOutput、Prompt、10 类 Parts、Turns 以及缓存未命中 3 列。
func (t *SpendPrefixTracker) PopulateSpendRecord(rec *session.SpendRecord, step *SpendStepContext, reply llm.Message, pricing *llm.ModelPricing) {
	if rec == nil {
		return
	}
	discarded := 0
	if step != nil && step.DiscardedOutput > 0 {
		discarded = step.DiscardedOutput
	}
	rec.AttemptOutput = max(0, rec.Output) + discarded
	promptTotal := max(0, rec.Input) + max(0, rec.CacheRead) + max(0, rec.CacheWrite)
	if promptTotal > 0 {
		p := promptTotal
		rec.Prompt = &p
	}
	if step != nil {
		rec.Parts = estimateSpendParts(step, reply, promptTotal, max(0, rec.Output))
		turns := countConversationTurns(step.Messages)
		rec.Turns = &turns
		t.applyCacheMiss(rec, step, promptTotal, pricing)
		return
	}
	rec.Parts = estimateAuxParts(reply, promptTotal, max(0, rec.Output))
}

func estimateSpendParts(step *SpendStepContext, reply llm.Message, promptTotal, outputTotal int) session.SpendParts {
	var raw [8]int
	if len(step.Sections) > 0 {
		for _, sec := range step.Sections {
			raw[classifySectionPart(sec.ID)] += EstimateTextTokens(sec.Text)
		}
	} else if strings.TrimSpace(step.System) != "" {
		raw[0] += EstimateTextTokens(step.System)
	}
	raw[3] = EstimateToolsTokens(step.Tools)
	for _, msg := range step.Messages {
		classifyMessageTokens(msg, &raw)
	}
	var parts session.SpendParts
	if promptTotal > 0 {
		s := scaleFloatParts(raw[:], float64(promptTotal), 4)
		setPromptSpendParts(&parts, s)
	}
	applyOutputParts(&parts, reply, outputTotal)
	return parts
}

func estimateAuxParts(reply llm.Message, promptTotal, outputTotal int) session.SpendParts {
	var parts session.SpendParts
	if promptTotal > 0 {
		vals := []float64{0, 0, 0, 0, float64(promptTotal), 0, 0, 0}
		setPromptSpendParts(&parts, vals)
	}
	applyOutputParts(&parts, reply, outputTotal)
	return parts
}

func setPromptSpendParts(parts *session.SpendParts, vals []float64) {
	parts.System = fptr(vals[0])
	parts.Instructions = fptr(vals[1])
	parts.Skills = fptr(vals[2])
	parts.ToolDefs = fptr(vals[3])
	parts.User = fptr(vals[4])
	parts.Injected = fptr(vals[5])
	parts.Assistant = fptr(vals[6])
	parts.ToolResults = fptr(vals[7])
}

func applyOutputParts(parts *session.SpendParts, reply llm.Message, outputTotal int) {
	if outputTotal <= 0 {
		return
	}
	var thinkTok, replyTok int
	for _, b := range reply.Content {
		if b.Type == "thinking" {
			thinkTok += EstimateTextTokens(b.Thinking)
		} else {
			replyTok += EstimateContentTokens(b)
		}
	}
	s := scaleFloatParts([]int{thinkTok, replyTok}, float64(outputTotal), 1)
	parts.OutputThinking, parts.OutputReply = fptr(s[0]), fptr(s[1])
}

func classifySectionPart(id string) int {
	low := strings.ToLower(strings.TrimSpace(id))
	switch {
	case low == "projectinstructions" || low == "project_instructions" || strings.HasPrefix(low, "conventions") ||
		low == "memory" || strings.HasPrefix(low, "memory:") || low == "custominstructions" || low == "custom_instructions":
		return 1
	case low == "skills" || strings.HasPrefix(low, "skills:") || low == "agents" || strings.HasPrefix(low, "agents:") ||
		low == "subagents" || strings.HasPrefix(low, "subagents:") || low == "persona" || low == "role":
		return 2
	default:
		return 0
	}
}

func classifyMessageTokens(msg llm.Message, raw *[8]int) {
	switch msg.Role {
	case llm.RoleAssistant:
		raw[6] += EstimateMessageTokens(msg)
	case "system":
		raw[5] += EstimateMessageTokens(msg)
	default:
		if msg.Synthetic {
			raw[5] += EstimateMessageTokens(msg)
			return
		}
		if len(msg.Content) == 0 {
			raw[4] += MessageFramingTokens
			return
		}
		framed := false
		for _, blk := range msg.Content {
			tok := EstimateContentTokens(blk)
			idx := 4
			if blk.Type == "tool_result" {
				idx = 7
			} else if blk.Type == "text" && isInjectedTextBlock(blk.Text) {
				idx = 5
			}
			if !framed {
				tok += MessageFramingTokens
				framed = true
			}
			raw[idx] += tok
		}
	}
}

func isInjectedTextBlock(text string) bool {
	trimmed := strings.TrimSpace(text)
	for _, prefix := range []string{"<system-update", "<env>", "<background_job", "<background_monitor", "<scheduled_wakeup", "<steering", "<system-reminder"} {
		if strings.HasPrefix(trimmed, prefix) {
			return true
		}
	}
	return false
}

func scaleFloatParts(raw []int, target float64, fallbackIdx int) []float64 {
	out := make([]float64, len(raw))
	if target <= 0 {
		return out
	}
	sum := 0
	for _, v := range raw {
		if v > 0 {
			sum += v
		}
	}
	if sum <= 0 {
		if fallbackIdx >= 0 && fallbackIdx < len(out) {
			out[fallbackIdx] = target
		}
		return out
	}
	ratio := target / float64(sum)
	for i, v := range raw {
		if v > 0 {
			out[i] = float64(v) * ratio
		}
	}
	return out
}

func countConversationTurns(messages []llm.Message) int {
	turns := 0
	for _, m := range messages {
		if m.Role == llm.RoleUser && !m.Synthetic && !m.IsToolResultOnly() {
			turns++
		}
	}
	return max(1, turns)
}

func (t *SpendPrefixTracker) applyCacheMiss(rec *session.SpendRecord, step *SpendStepContext, promptTotal int, pricing *llm.ModelPricing) {
	if t == nil || rec.SessionID == "" || promptTotal <= 0 {
		return
	}
	curHasCache := rec.CacheRead > 0 || rec.CacheWrite > 0
	cur := buildPrefixSnapshot(rec.Provider, rec.Model, step, promptTotal, curHasCache)
	t.mu.Lock()
	prev := t.last[rec.SessionID]
	if prev != nil && sameModelEndpoint(prev, cur) && prev.CacheSeen {
		cur.CacheSeen = true
	}
	t.last[rec.SessionID] = cur
	t.mu.Unlock()
	if prev == nil || prev.PromptTokens < CacheMissNoiseFloor {
		return
	}
	// 全程无缓存能力模型（连续未见 CacheRead/CacheWrite）跳过缓存未命中归因，避免伪报漏命。
	if !prev.CacheSeen && !curHasCache {
		return
	}
	missed := max(0, min(prev.PromptTokens, promptTotal)-max(0, rec.CacheRead))
	if missed < CacheMissNoiseFloor {
		return
	}
	cause := classifyCacheMissCause(prev, cur)
	mt := missed
	rec.MissTokens, rec.MissCause = &mt, &cause
	if pricing != nil {
		inRate, _, crRate, cwRate := resolveSpendRates(promptTotal, pricing)
		cwMissed := min(missed, max(0, rec.CacheWrite))
		inMissed := missed - cwMissed
		extra := (float64(cwMissed)*max(0.0, cwRate-crRate) + float64(inMissed)*max(0.0, inRate-crRate)) / 1_000_000.0
		rec.MissCost = fptr(max(0.0, extra))
	}
}

func sameModelEndpoint(a, b *SpendPrefixSnapshot) bool {
	if a == nil || b == nil {
		return false
	}
	if a.Model != b.Model {
		return false
	}
	return a.Provider == "" || b.Provider == "" || a.Provider == b.Provider
}

func buildPrefixSnapshot(provider, model string, step *SpendStepContext, promptTotal int, cacheSeen bool) *SpendPrefixSnapshot {
	msgHashes := make([]string, len(step.Messages))
	for i, m := range step.Messages {
		msgHashes[i] = hashJSON(m)
	}
	sysHash := ""
	if step.System != "" {
		sysHash = hashString(step.System)
	}
	toolsHash := ""
	if len(step.Tools) > 0 {
		toolsHash = hashJSON(step.Tools)
	}
	return &SpendPrefixSnapshot{
		Provider: strings.TrimSpace(provider), Model: strings.TrimSpace(model),
		SystemHash: sysHash, ToolsHash: toolsHash,
		MsgHashes: msgHashes, PromptTokens: promptTotal,
		CompactionsCount: step.CompactionsCount, ViewsAt: step.ViewsAt, WithheldCount: step.WithheldCount,
		CacheSeen: cacheSeen,
	}
}

func classifyCacheMissCause(prev, cur *SpendPrefixSnapshot) session.CacheMissCause {
	switch {
	case prev == nil || cur == nil:
		return session.MissCauseUnknown
	case prev.Model != cur.Model || (prev.Provider != "" && cur.Provider != "" && prev.Provider != cur.Provider):
		return session.MissCauseModel
	case cur.CompactionsCount > prev.CompactionsCount:
		return session.MissCauseCompaction
	case len(prev.MsgHashes) == 0 && prev.SystemHash == "" && prev.ToolsHash == "":
		return session.MissCauseUnknown
	case len(cur.MsgHashes) < len(prev.MsgHashes):
		return session.MissCauseRewind
	case prev.ToolsHash != cur.ToolsHash:
		return session.MissCauseTools
	case prev.SystemHash != cur.SystemHash:
		return session.MissCausePrompt
	case cur.ViewsAt != prev.ViewsAt || cur.WithheldCount != prev.WithheldCount || hasPrefixDiff(prev.MsgHashes, cur.MsgHashes):
		return session.MissCauseRewrite
	default:
		return session.MissCauseProvider
	}
}

func hasPrefixDiff(prev, cur []string) bool {
	for i := 0; i < min(len(prev), len(cur)); i++ {
		if prev[i] != cur[i] {
			return true
		}
	}
	return false
}

func hashString(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:12])
}

func hashJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:12])
}

func fptr(v float64) *float64 {
	x := v
	return &x
}
