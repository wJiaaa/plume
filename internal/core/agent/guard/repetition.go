// repetition.go 实现双轨工具调用死循环检测（规范化同错/只读重复 + 短周期乒乓振荡）与翻页打转提醒，
// 并在保留原文窗口安全前提下折叠完全一致的重复工具输出。
package guard

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

const (
	// RepeatNudgeAt 相同调用与结果连续出现达到该次数时发出内部提醒并标记后续重复可折叠。
	RepeatNudgeAt = 3
	// RepeatHaltAt 相同调用与结果连续出现达到该次数时强制判定停滞（stalled）停轮。
	RepeatHaltAt = 10
	// PageNudgeAt 剥离翻页参数后连续查询同一资源达到该次数时发出提醒。
	PageNudgeAt = 12
	// CycleNudgeRepeats 短周期动作振荡（如改坏→测挂→改回）连续出现该轮数时发出提醒。
	CycleNudgeRepeats = 3
	// CycleHaltRepeats 短周期动作振荡连续出现该轮数时强制判定停滞停轮。
	CycleHaltRepeats = 5

	maxCyclePeriod           = 6
	cycleWindowCap           = maxCyclePeriod * CycleHaltRepeats
	maxErrorFingerprintBytes = 32 * 1024
)

var (
	pageStripKeys = map[string]bool{
		"offset": true,
		"limit":  true,
		"page":   true,
		"cursor": true,
		"after":  true,
		"before": true,
		"start":  true,
		"end":    true,
		"from":   true,
	}

	errTimestampRe = regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?\b|\b\d{2}:\d{2}:\d{2}(?:\.\d+)?\b`)
	errDurationRe  = regexp.MustCompile(`\b\d+(?:\.\d+)?\s*(?:ns|µs|us|ms|s)\b`)
	errPIDPortRe   = regexp.MustCompile(`(?i)\b(?:pid|port)[=:\s]+\d+\b|127\.0\.0\.1:\d+|localhost:\d+`)
	// 仅折叠系统随机临时目录（/var/folders/... 或 /tmp 下含数字/随机段路径），避免误将 /tmp/proj/a.go 与 /tmp/proj/b.go 折成同一错误。
	errTmpPathRe = regexp.MustCompile(`(?:/var/folders/[^\s"'` + "`" + `]+/|/private/var/folders/[^\s"'` + "`" + `]+/|/tmp/[A-Za-z0-9_.-]*\d[A-Za-z0-9_.-]*/)[^\s"'` + "`" + `:]+`)
)

// RepeatOutcome 描述记录单次工具结果后的重复检测决策。
type RepeatOutcome struct {
	Nudge   string
	Stalled bool
	Reason  string
}

type repeatEntry struct {
	callKey string
	count   int
	isError bool
}

type repeatRef struct {
	originToolUseID string
	attempt         int
}

// RepetitionWatch 按会话维度追踪工具重复调用、短周期乒乓振荡与翻页打转；点「继续」复用同一实例不重置计数。
type RepetitionWatch struct {
	mu           sync.Mutex
	exact        map[string]*repeatEntry
	rawOrigins   map[string]string
	replaced     map[string]repeatRef // duplicateToolUseID -> {originToolUseID, attempt}
	recent       []string
	nudgedCycles map[string]bool
	pageKey      string
	pageCount    int
	pageNotified bool
}

// NewRepetitionWatch 创建新的重复检测观察器。
func NewRepetitionWatch() *RepetitionWatch {
	return &RepetitionWatch{
		exact:        map[string]*repeatEntry{},
		rawOrigins:   map[string]string{},
		replaced:     map[string]repeatRef{},
		nudgedCycles: map[string]bool{},
	}
}

// ResetForNewUserTurn 在用户发起全新的非 Synthetic 提问时重置状态。
func (w *RepetitionWatch) ResetForNewUserTurn() {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.exact = map[string]*repeatEntry{}
	w.rawOrigins = map[string]string{}
	w.replaced = map[string]repeatRef{}
	w.recent = nil
	w.nudgedCycles = map[string]bool{}
	w.pageKey = ""
	w.pageCount = 0
	w.pageNotified = false
}

// Record 记录单次工具执行结果：
// 1. 成功写/改仅重置非报错重复与翻页计数，保留报错累计与近期动作窗口，防「改坏→测挂→改回」乒乓绕过；
// 2. 同名同参工具调用一旦成功返回（!isError），自动清零该调用先前的报错累计，避免跨子任务历史报错误杀；
// 3. 报错结果经瞬态噪声归一后计重复，但上下文折叠仅在原始输出逐字节一致时生效；
// 4. 滑动窗口纳入规范化后的输入与输出摘要检测周期 2..6 的振荡，既拦死循环又不误杀结果持续推进的正常多步任务。
func (w *RepetitionWatch) Record(toolUseID, name, kind string, input json.RawMessage, resultText string, images []llm.Content, isError bool) RepeatOutcome {
	if w == nil {
		return RepeatOutcome{}
	}
	// 在锁外完成正则归一与 SHA-256 指纹计算，避免大体积报错输出长时间持有互斥锁。
	normResult := clipForFingerprint(resultText)
	if isError {
		normResult = normalizeErrorFingerprintText(normResult)
	}
	callKey := toolCallKey(name, input)
	stepSig := actionStepSignature(name, input, normResult, images, isError)
	exactKey := exactCallFingerprint(name, input, normResult, images, isError)
	rawKey := exactCallFingerprint(name, input, resultText, images, isError)
	pageKey, hadPageArg := pageCallFingerprint(name, input)

	w.mu.Lock()
	defer w.mu.Unlock()

	cycleOutcome := w.recordCycleLocked(stepSig)
	if cycleOutcome.Stalled {
		return cycleOutcome
	}

	if !isError {
		w.clearErrorExactForCallLocked(callKey)
	}
	if !isError && (kind == "create" || kind == "modify") {
		w.clearNonErrorExactLocked()
		w.pageKey = ""
		w.pageCount = 0
		w.pageNotified = false
		return cycleOutcome
	}

	exactOutcome := w.recordExactLocked(toolUseID, name, callKey, exactKey, rawKey, isError)
	if exactOutcome.Stalled {
		return exactOutcome
	}
	pageNudge := w.recordPageLocked(name, pageKey, hadPageArg)

	outcome := exactOutcome
	if outcome.Nudge == "" {
		outcome.Nudge = cycleOutcome.Nudge
	}
	if outcome.Nudge == "" {
		outcome.Nudge = pageNudge
	}
	return outcome
}

func (w *RepetitionWatch) clearNonErrorExactLocked() {
	for k, ent := range w.exact {
		if !ent.isError {
			delete(w.exact, k)
		}
	}
}

func (w *RepetitionWatch) clearErrorExactForCallLocked(callKey string) {
	for k, ent := range w.exact {
		if ent.isError && ent.callKey == callKey {
			delete(w.exact, k)
		}
	}
}

func (w *RepetitionWatch) recordExactLocked(
	toolUseID, name, callKey, key, rawKey string, isError bool,
) RepeatOutcome {
	rawOrigin := w.rawOrigins[rawKey]
	if rawOrigin == "" && toolUseID != "" {
		w.rawOrigins[rawKey] = toolUseID
		rawOrigin = toolUseID
	}

	ent := w.exact[key]
	if ent == nil {
		ent = &repeatEntry{callKey: callKey, count: 1, isError: isError}
		w.exact[key] = ent
	} else {
		ent.count++
		if ent.count >= RepeatNudgeAt && toolUseID != "" && rawOrigin != "" && toolUseID != rawOrigin {
			w.replaced[toolUseID] = repeatRef{originToolUseID: rawOrigin, attempt: ent.count}
		}
	}
	if ent.count >= RepeatHaltAt {
		return RepeatOutcome{Stalled: true, Reason: locales.LoopStalled()}
	}
	if ent.count == RepeatNudgeAt {
		return RepeatOutcome{
			Nudge: fmt.Sprintf(
				"Notice: tool %q has been called %d times with identical arguments and returned identical results. Change your approach instead of repeating the same call.",
				name, ent.count,
			),
		}
	}
	return RepeatOutcome{}
}

func (w *RepetitionWatch) recordCycleLocked(stepSig string) RepeatOutcome {
	w.recent = append(w.recent, stepSig)
	if len(w.recent) > cycleWindowCap {
		w.recent = append([]string(nil), w.recent[len(w.recent)-cycleWindowCap:]...)
	}
	cycleSig, period, repeats := detectTailCycle(w.recent)
	if repeats >= CycleHaltRepeats {
		return RepeatOutcome{Stalled: true, Reason: locales.LoopStalled()}
	}
	if repeats >= CycleNudgeRepeats && !w.nudgedCycles[cycleSig] {
		w.nudgedCycles[cycleSig] = true
		return RepeatOutcome{
			Nudge: fmt.Sprintf(
				"Notice: you have repeated the same %d-step tool sequence %d times without making progress. Stop oscillating and change your approach.",
				period, repeats,
			),
		}
	}
	return RepeatOutcome{}
}

func (w *RepetitionWatch) recordPageLocked(name, pKey string, hadPageArg bool) string {
	if !hadPageArg || pKey == "" {
		w.pageKey = ""
		w.pageCount = 0
		w.pageNotified = false
		return ""
	}
	if pKey == w.pageKey {
		w.pageCount++
	} else {
		w.pageKey = pKey
		w.pageCount = 1
		w.pageNotified = false
	}
	if w.pageCount >= PageNudgeAt && !w.pageNotified {
		w.pageNotified = true
		return fmt.Sprintf(
			"Notice: you have paged through %q %d consecutive times. Consider narrowing your query with search/grep or summarizing what you already found.",
			name, w.pageCount,
		)
	}
	return ""
}

func detectTailCycle(seq []string) (cycleSig string, period, repeats int) {
	n := len(seq)
	for p := 2; p <= maxCyclePeriod; p++ {
		if n < p*CycleNudgeRepeats {
			continue
		}
		tail := seq[n-p:]
		if allEqualStrings(tail) {
			continue
		}
		count := 1
		for off := n - 2*p; off >= 0; off -= p {
			if !equalStringSlice(seq[off:off+p], tail) {
				break
			}
			count++
		}
		if count > repeats {
			repeats = count
			period = p
			cycleSig = canonicalCycleSignature(tail)
		}
	}
	return cycleSig, period, repeats
}

// canonicalCycleSignature 将周期序列规范化为其全部循环移位中的字典序最小表示，
// 防止同一周期 [A,B,C,D] 在下一拍移位成 [B,C,D,A] 后重复刷屏发送 Nudge。
func canonicalCycleSignature(tail []string) string {
	p := len(tail)
	if p <= 1 {
		return strings.Join(tail, "|")
	}
	best := strings.Join(tail, "|")
	rot := make([]string, p)
	for shift := 1; shift < p; shift++ {
		copy(rot, tail[shift:])
		copy(rot[p-shift:], tail[:shift])
		cand := strings.Join(rot, "|")
		if cand < best {
			best = cand
		}
	}
	return best
}

func allEqualStrings(xs []string) bool {
	for i := 1; i < len(xs); i++ {
		if xs[i] != xs[0] {
			return false
		}
	}
	return true
}

func equalStringSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func toolCallKey(name string, input json.RawMessage) string {
	return strings.TrimSpace(name) + "\x00" + llm.CanonicalToolArguments(string(input))
}

func actionStepSignature(name string, input json.RawMessage, normResult string, images []llm.Content, isError bool) string {
	h := sha256.New()
	_, _ = h.Write([]byte(strings.TrimSpace(name)))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(llm.CanonicalToolArguments(string(input))))
	_, _ = h.Write([]byte{0})
	if isError {
		_, _ = h.Write([]byte("err:"))
	} else {
		_, _ = h.Write([]byte("ok:"))
	}
	_, _ = h.Write([]byte(normResult))
	for _, img := range images {
		_, _ = h.Write([]byte{1})
		_, _ = h.Write([]byte(img.MediaType))
		_, _ = h.Write([]byte{2})
		if img.Data != "" {
			_, _ = h.Write([]byte(img.Data))
		} else {
			_, _ = h.Write([]byte(img.Path))
		}
	}
	return hex.EncodeToString(h.Sum(nil)[:12])
}

func clipForFingerprint(text string) string {
	if len(text) <= maxErrorFingerprintBytes {
		return text
	}
	half := maxErrorFingerprintBytes / 2
	return text[:half] + "\n...\n" + text[len(text)-half:]
}

func normalizeErrorFingerprintText(text string) string {
	s := errTimestampRe.ReplaceAllString(text, "<ts>")
	s = errDurationRe.ReplaceAllString(s, "<dur>")
	s = errPIDPortRe.ReplaceAllString(s, "<id>")
	s = errTmpPathRe.ReplaceAllString(s, "<tmp>")
	return strings.TrimSpace(s)
}

// ReplaceRepeats 在发往模型的消息副本上，将重复工具结果的冗长正文替换为极简引用；
// 仅当对应的首次原始结果（originToolUseID）仍在当前发送窗口内且未被剪枝/临时收起时才执行替换，避免丢失原文。
func (w *RepetitionWatch) ReplaceRepeats(messages []llm.Message, excludedOriginSets ...map[string]bool) []llm.Message {
	if w == nil || len(messages) == 0 {
		return messages
	}
	w.mu.Lock()
	if len(w.replaced) == 0 {
		w.mu.Unlock()
		return messages
	}
	snap := make(map[string]repeatRef, len(w.replaced))
	for k, v := range w.replaced {
		snap[k] = v
	}
	w.mu.Unlock()

	excluded := func(id string) bool {
		for _, set := range excludedOriginSets {
			if set[id] {
				return true
			}
		}
		return false
	}

	present := map[string]bool{}
	for _, msg := range messages {
		for _, part := range msg.Content {
			if part.Type == "tool_result" && part.ToolUseID != "" && !excluded(part.ToolUseID) {
				present[part.ToolUseID] = true
			}
		}
	}

	var out []llm.Message
	for i, msg := range messages {
		var copiedContent []llm.Content
		for j, part := range msg.Content {
			if part.Type != "tool_result" || part.ToolUseID == "" {
				continue
			}
			ref, isDup := snap[part.ToolUseID]
			if !isDup || !present[ref.originToolUseID] {
				continue
			}
			if out == nil {
				out = make([]llm.Message, len(messages))
				copy(out, messages)
			}
			if copiedContent == nil {
				copiedContent = make([]llm.Content, len(msg.Content))
				copy(copiedContent, msg.Content)
			}
			copiedContent[j].Result = fmt.Sprintf(
				"[Duplicate tool output omitted (attempt #%d) — identical to earlier tool result %s still in context.]",
				ref.attempt, ref.originToolUseID,
			)
			copiedContent[j].Images = nil
		}
		if copiedContent != nil {
			out[i].Content = copiedContent
		}
	}
	if out == nil {
		return messages
	}
	return out
}

func exactCallFingerprint(name string, input json.RawMessage, resultText string, images []llm.Content, isError bool) string {
	h := sha256.New()
	_, _ = h.Write([]byte(strings.TrimSpace(name)))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(llm.CanonicalToolArguments(string(input))))
	_, _ = h.Write([]byte{0})
	if isError {
		_, _ = h.Write([]byte("err:"))
	} else {
		_, _ = h.Write([]byte("ok:"))
	}
	_, _ = h.Write([]byte(resultText))
	for _, img := range images {
		_, _ = h.Write([]byte{1})
		_, _ = h.Write([]byte(img.MediaType))
		_, _ = h.Write([]byte{2})
		if img.Data != "" {
			_, _ = h.Write([]byte(img.Data))
		} else {
			_, _ = h.Write([]byte(img.Path))
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func pageCallFingerprint(name string, input json.RawMessage) (string, bool) {
	if len(input) == 0 {
		return "", false
	}
	var obj map[string]any
	if err := json.Unmarshal(input, &obj); err != nil || len(obj) == 0 {
		return "", false
	}
	stripped := make(map[string]any, len(obj))
	hadPage := false
	for k, v := range obj {
		if pageStripKeys[strings.ToLower(k)] {
			hadPage = true
			continue
		}
		stripped[k] = v
	}
	if !hadPage {
		return "", false
	}
	b, err := json.Marshal(stripped)
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(name) + "\x00" + string(b), true
}
