// spend_parts.go 实现 spend 账本 10 类 token 比例分摊估算、阶梯计费、语义段指纹快照与标准化缓存失效归因（含 1024 token 噪声下限）。
package compaction

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"sync"

	"plume/internal/core/llm"
	"plume/internal/core/session"
)

// CacheMissNoiseFloor 为计入缓存未命中统计的最小 token 落差阈值（低于此值视为抖动不记入）。
const CacheMissNoiseFloor = 1024

// SpendPrefixSnapshot 保存同一会话上一次主请求的输入前缀指纹，用于跨步判定缓存未命中原因并复用未变更前缀开销。
type SpendPrefixSnapshot struct {
	Provider, Model, SystemHash, ToolsHash string
	Segments                               []session.SegmentFingerprint
	MsgHashes                              []string
	PromptTokens, CompactionsCount         int
	ViewsAt                                int64
	WithheldCount                          int
	RevocationGen                          uint64
	CacheSeen                              bool

	// 以下缓存字段在放入 SpendPrefixTracker.last 后保持只读不可变，用于多步回合零分配复用前缀估算与哈希。
	lastAttr     session.TraceCacheAttribution
	prevSystem   string
	prevSections []SectionInput
	sectionRaw   [3]int
	prevTools    []llm.ToolDefinition
	toolsTokens  int
	prevMsgs     []llm.Message
	msgBuckets   [][4]int
	msgRawSum    [4]int
	turns        int
}

// SpendStepContext 承载单步主请求用于填充 spend 账本扩展列与语义段缓存归因的输入上下文。
type SpendStepContext struct {
	System           string
	Sections         []SectionInput
	Tools            []llm.ToolDefinition
	Messages         []llm.Message
	CompactionsCount int
	ViewsAt          int64
	WithheldCount    int
	RevocationGen    uint64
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

// LastAttribution 返回指定会话最近一次已记录主请求的标准化缓存归因副本（无记录时返回 false）。
func (t *SpendPrefixTracker) LastAttribution(sessionID string) (session.TraceCacheAttribution, bool) {
	if t == nil || sessionID == "" {
		return session.TraceCacheAttribution{}, false
	}
	t.mu.Lock()
	snap := t.last[sessionID]
	t.mu.Unlock()
	if snap == nil {
		return session.TraceCacheAttribution{}, false
	}
	cp := snap.lastAttr
	cp.Segments = cloneSegmentFingerprints(cp.Segments)
	return cp, true
}

// InspectStep 以只读方式计算当前步骤相对于上一步快照的语义段指纹、工具集哈希与细粒度缓存失效归因，
// 不修改会话快照状态（供步骤遥测在账本提交前无副作用采样）。
func (t *SpendPrefixTracker) InspectStep(
	sessionID, provider, model string,
	step *SpendStepContext,
	usage *llm.Usage,
) session.TraceCacheAttribution {
	var prev *SpendPrefixSnapshot
	if t != nil && sessionID != "" {
		t.mu.Lock()
		prev = t.last[sessionID]
		t.mu.Unlock()
	}
	var promptTotal, cacheRead int
	var curHasCache bool
	if usage != nil {
		inTok := max(0, usage.Input)
		crTok := max(0, usage.CacheRead)
		cwTok := max(0, usage.CacheWrite)
		promptTotal = inTok + crTok + cwTok
		cacheRead = crTok
		curHasCache = crTok > 0 || cwTok > 0
	}
	if step == nil {
		return computeStepAttribution(prev, nil, promptTotal, cacheRead, curHasCache)
	}
	cur, _ := buildCachedPrefixSnapshot(prev, provider, model, step, promptTotal, curHasCache, true)
	attr := computeStepAttribution(prev, cur, promptTotal, cacheRead, curHasCache)
	attr.Segments = cloneSegmentFingerprints(attr.Segments)
	return attr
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
		t.populateWithStep(rec, step, reply, promptTotal, pricing)
		return
	}
	rec.Parts = estimateAuxParts(reply, promptTotal, max(0, rec.Output))
}

func (t *SpendPrefixTracker) populateWithStep(
	rec *session.SpendRecord,
	step *SpendStepContext,
	reply llm.Message,
	promptTotal int,
	pricing *llm.ModelPricing,
) {
	var prev *SpendPrefixSnapshot
	if t != nil && rec.SessionID != "" {
		t.mu.Lock()
		prev = t.last[rec.SessionID]
		t.mu.Unlock()
	}

	needSnapshot := t != nil && rec.SessionID != "" && promptTotal > 0
	curHasCache := rec.CacheRead > 0 || rec.CacheWrite > 0
	cur, raw := buildCachedPrefixSnapshot(prev, rec.Provider, rec.Model, step, promptTotal, curHasCache, needSnapshot)

	var parts session.SpendParts
	if promptTotal > 0 {
		var scaled [8]float64
		scaleFloatPartsInto(scaled[:], raw[:], float64(promptTotal), 4)
		setPromptSpendPartsArray(&parts, &scaled)
	}
	applyOutputParts(&parts, reply, max(0, rec.Output))
	rec.Parts = parts

	turns := cur.turns
	rec.Turns = &turns
	if !needSnapshot {
		return
	}

	t.mu.Lock()
	// 并发同会话更新时以最新槽位作为 prev，确保归因与 CacheSeen 继承单调准确。
	latestPrev := t.last[rec.SessionID]
	if latestPrev != nil && sameModelEndpoint(latestPrev, cur) && latestPrev.CacheSeen {
		cur.CacheSeen = true
	}
	attr := computeStepAttribution(latestPrev, cur, promptTotal, rec.CacheRead, curHasCache)
	cur.lastAttr = attr
	t.last[rec.SessionID] = cur
	t.mu.Unlock()

	applyCacheMissFromAttribution(rec, attr, promptTotal, pricing)
}

func estimateAuxParts(reply llm.Message, promptTotal, outputTotal int) session.SpendParts {
	var parts session.SpendParts
	if promptTotal > 0 {
		var vals [8]float64
		vals[4] = float64(promptTotal)
		setPromptSpendPartsArray(&parts, &vals)
	}
	applyOutputParts(&parts, reply, outputTotal)
	return parts
}

func setPromptSpendPartsArray(parts *session.SpendParts, vals *[8]float64) {
	parts.System = &vals[0]
	parts.Instructions = &vals[1]
	parts.Skills = &vals[2]
	parts.ToolDefs = &vals[3]
	parts.User = &vals[4]
	parts.Injected = &vals[5]
	parts.Assistant = &vals[6]
	parts.ToolResults = &vals[7]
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
	raw := [2]int{thinkTok, replyTok}
	var scaled [2]float64
	scaleFloatPartsInto(scaled[:], raw[:], float64(outputTotal), 1)
	parts.OutputThinking = &scaled[0]
	parts.OutputReply = &scaled[1]
}

func classifySectionPart(id string) int {
	low := strings.ToLower(strings.TrimSpace(id))
	switch {
	case low == "projectinstructions" || low == "project_instructions" || low == "personalprojectinstructions" ||
		strings.HasPrefix(low, "conventions") ||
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
	for _, prefix := range []string{"<plume:event", "<env>", "<background_job", "<background_monitor", "<scheduled_wakeup", "<steering", "<system-reminder"} {
		if strings.HasPrefix(trimmed, prefix) {
			return true
		}
	}
	return false
}

func scaleFloatPartsInto(out []float64, raw []int, target float64, fallbackIdx int) {
	if target <= 0 {
		return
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
		return
	}
	ratio := target / float64(sum)
	for i, v := range raw {
		if v > 0 {
			out[i] = float64(v) * ratio
		}
	}
}

func applyCacheMissFromAttribution(
	rec *session.SpendRecord,
	attr session.TraceCacheAttribution,
	promptTotal int,
	pricing *llm.ModelPricing,
) {
	if !attr.CacheMetricsAvailable || attr.MissTokens < CacheMissNoiseFloor || attr.Cause == "" {
		return
	}
	mt := attr.MissTokens
	cause := attr.Cause.SpendMissCause()
	rec.MissTokens, rec.MissCause = &mt, &cause
	if pricing != nil {
		inRate, _, crRate, cwRate := resolveSpendRates(promptTotal, pricing)
		cwMissed := min(attr.MissTokens, max(0, rec.CacheWrite))
		inMissed := attr.MissTokens - cwMissed
		extra := (float64(cwMissed)*max(0.0, cwRate-crRate) + float64(inMissed)*max(0.0, inRate-crRate)) / 1_000_000.0
		rec.MissCost = fptr(max(0.0, extra))
	}
}

func computeStepAttribution(
	prev, cur *SpendPrefixSnapshot,
	promptTotal, cacheRead int,
	curHasCache bool,
) session.TraceCacheAttribution {
	if cur == nil {
		return session.TraceCacheAttribution{
			Cause:                 session.AttrCauseProviderUnknown,
			CacheMetricsAvailable: false,
		}
	}
	hasCacheMetrics := curHasCache || (prev != nil && prev.CacheSeen)
	attr := session.TraceCacheAttribution{
		CacheMetricsAvailable: hasCacheMetrics,
		SystemHash:            cur.SystemHash,
		ToolsHash:             cur.ToolsHash,
		Segments:              cur.Segments,
	}
	var div prefixDivergence
	if prev != nil {
		div = detectPrefixDivergence(prev, cur)
		if div.Diverged {
			attr.FirstDivergedID = div.ID
			attr.FirstDivergedLayer = div.Layer
			attr.FirstDivergedCategory = div.Category
		}
	}
	if !hasCacheMetrics {
		// 供应商或外部 CLI 未上报任何缓存读写指标时，诚实报告 provider_unknown，不伪造缓存漏命数量。
		attr.Cause = session.AttrCauseProviderUnknown
		return attr
	}
	if prev == nil || prev.PromptTokens < CacheMissNoiseFloor || promptTotal <= 0 {
		return attr
	}
	missed := max(0, min(prev.PromptTokens, promptTotal)-max(0, cacheRead))
	if missed < CacheMissNoiseFloor {
		return attr
	}
	attr.MissTokens = missed
	attr.Cause = div.Cause
	if attr.Cause == "" {
		attr.Cause = session.AttrCauseProviderUnknown
	}
	return attr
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

func buildCachedPrefixSnapshot(
	prev *SpendPrefixSnapshot,
	provider, model string,
	step *SpendStepContext,
	promptTotal int,
	cacheSeen bool,
	needHashes bool,
) (*SpendPrefixSnapshot, [8]int) {
	var raw [8]int

	// 1. 系统提示词、有序语义段指纹与分段 token 缓存复用。
	sysHash := ""
	if needHashes && step.System != "" {
		if prev != nil && prev.prevSystem == step.System && prev.SystemHash != "" {
			sysHash = prev.SystemHash
		} else {
			sysHash = hashString(step.System)
		}
	}
	var sectionRaw [3]int
	var cachedSections []SectionInput
	var segFingerprints []session.SegmentFingerprint
	sectionsMatched := prev != nil && sectionsEqual(prev.prevSections, step.Sections) && (len(step.Sections) > 0 || prev.prevSystem == step.System)
	if sectionsMatched {
		sectionRaw = prev.sectionRaw
		cachedSections = prev.prevSections
		if needHashes {
			if len(prev.Segments) > 0 || (len(step.Sections) == 0 && strings.TrimSpace(step.System) == "") {
				segFingerprints = prev.Segments
			} else {
				segFingerprints = buildSegmentFingerprints(step.Sections, step.System, sysHash)
			}
		}
	} else {
		if len(step.Sections) > 0 {
			for _, sec := range step.Sections {
				sectionRaw[classifySectionPart(sec.ID)] += EstimateTextTokens(sec.Text)
			}
			cachedSections = slices.Clone(step.Sections)
		} else if strings.TrimSpace(step.System) != "" {
			sectionRaw[0] = EstimateTextTokens(step.System)
		}
		if needHashes {
			segFingerprints = buildSegmentFingerprints(step.Sections, step.System, sysHash)
		}
	}
	if needHashes && sysHash == "" && len(segFingerprints) > 0 {
		sysHash = hashSegmentFingerprints(segFingerprints)
	}
	raw[0], raw[1], raw[2] = sectionRaw[0], sectionRaw[1], sectionRaw[2]

	// 2. 工具定义合并一次 Marshal 同时算出哈希与 token，未变更时零分配复用。
	toolsHash := ""
	toolsTokens := 0
	var cachedTools []llm.ToolDefinition
	if prev != nil && toolsEqual(prev.prevTools, step.Tools) && (!needHashes || len(step.Tools) == 0 || prev.ToolsHash != "") {
		toolsHash = prev.ToolsHash
		toolsTokens = prev.toolsTokens
		cachedTools = prev.prevTools
	} else if len(step.Tools) > 0 {
		if rawJSON, err := json.Marshal(step.Tools); err == nil {
			toolsTokens = EstimateTextTokens(string(rawJSON))
			if needHashes {
				toolsHash = hashBytes12(rawJSON)
			}
		} else {
			toolsTokens = len(step.Tools) * 80
		}
		if needHashes {
			cachedTools = cloneToolsSnapshot(step.Tools)
		}
	}
	raw[3] = toolsTokens

	// 3. 历史消息按前缀逐条零分配比对，仅对新增或改写消息重新编码哈希与扫描 token。
	allMsgsMatch := prev != nil && len(step.Messages) == len(prev.prevMsgs) && (!needHashes || len(step.Messages) == len(prev.MsgHashes))
	if allMsgsMatch {
		for i := range step.Messages {
			if !messagesEqual(prev.prevMsgs[i], step.Messages[i]) {
				allMsgsMatch = false
				break
			}
		}
	}

	var (
		msgHashes  []string
		cachedMsgs []llm.Message
		msgBuckets [][4]int
		msgRawSum  [4]int
		turns      int
	)
	if allMsgsMatch {
		msgHashes = prev.MsgHashes
		cachedMsgs = prev.prevMsgs
		msgBuckets = prev.msgBuckets
		msgRawSum = prev.msgRawSum
		turns = prev.turns
	} else {
		n := len(step.Messages)
		if needHashes && n > 0 {
			msgHashes = make([]string, n)
			cachedMsgs = make([]llm.Message, n)
			msgBuckets = make([][4]int, n)
		}
		rawTurns := 0
		for i, m := range step.Messages {
			if m.Role == llm.RoleUser && !m.Synthetic && !m.IsToolResultOnly() {
				rawTurns++
			}
			var bucket [4]int
			if prev != nil && i < len(prev.prevMsgs) && i < len(prev.msgBuckets) && messagesEqual(prev.prevMsgs[i], m) {
				bucket = prev.msgBuckets[i]
				if needHashes {
					if i < len(prev.MsgHashes) && prev.MsgHashes[i] != "" {
						msgHashes[i] = prev.MsgHashes[i]
					} else {
						msgHashes[i] = hashJSONStream(m)
					}
					cachedMsgs[i] = prev.prevMsgs[i]
					msgBuckets[i] = bucket
				}
			} else {
				var tmp [8]int
				classifyMessageTokens(m, &tmp)
				bucket = [4]int{tmp[4], tmp[5], tmp[6], tmp[7]}
				if needHashes {
					msgHashes[i] = hashJSONStream(m)
					cachedMsgs[i] = cloneMessageSnapshot(m)
					msgBuckets[i] = bucket
				}
			}
			msgRawSum[0] += bucket[0]
			msgRawSum[1] += bucket[1]
			msgRawSum[2] += bucket[2]
			msgRawSum[3] += bucket[3]
		}
		turns = max(1, rawTurns)
	}
	raw[4], raw[5], raw[6], raw[7] = msgRawSum[0], msgRawSum[1], msgRawSum[2], msgRawSum[3]

	snap := &SpendPrefixSnapshot{
		Provider:         strings.TrimSpace(provider),
		Model:            strings.TrimSpace(model),
		SystemHash:       sysHash,
		ToolsHash:        toolsHash,
		Segments:         segFingerprints,
		MsgHashes:        msgHashes,
		PromptTokens:     promptTotal,
		CompactionsCount: step.CompactionsCount,
		ViewsAt:          step.ViewsAt,
		WithheldCount:    step.WithheldCount,
		RevocationGen:    step.RevocationGen,
		CacheSeen:        cacheSeen,
		prevSystem:       step.System,
		prevSections:     cachedSections,
		sectionRaw:       sectionRaw,
		prevTools:        cachedTools,
		toolsTokens:      toolsTokens,
		prevMsgs:         cachedMsgs,
		msgBuckets:       msgBuckets,
		msgRawSum:        msgRawSum,
		turns:            turns,
	}
	return snap, raw
}

func hashString(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:12])
}

func fptr(v float64) *float64 {
	x := v
	return &x
}
