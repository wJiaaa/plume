// repetition.go 实现工具调用死循环与翻页打转检测，并在保留原文窗口安全前提下折叠重复工具输出。
package guard

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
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
)

var pageStripKeys = map[string]bool{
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

// RepeatOutcome 描述记录单次工具结果后的重复检测决策。
type RepeatOutcome struct {
	Nudge   string
	Stalled bool
	Reason  string
}

type repeatEntry struct {
	originToolUseID string
	count           int
}

type repeatRef struct {
	originToolUseID string
	attempt         int
}

// RepetitionWatch 按会话维度追踪连续相同工具调用/结果与翻页打转；点「继续」复用同一实例不重置计数。
type RepetitionWatch struct {
	mu           sync.Mutex
	exact        map[string]*repeatEntry
	replaced     map[string]repeatRef // duplicateToolUseID -> {originToolUseID, attempt}
	pageKey      string
	pageCount    int
	pageNotified bool
}

// NewRepetitionWatch 创建新的重复检测观察器。
func NewRepetitionWatch() *RepetitionWatch {
	return &RepetitionWatch{
		exact:    map[string]*repeatEntry{},
		replaced: map[string]repeatRef{},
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
	w.replaced = map[string]repeatRef{}
	w.pageKey = ""
	w.pageCount = 0
	w.pageNotified = false
}

// Record 记录单次工具执行结果；写/改成功会清零连续重复计数，但保留已记录的 replaced 映射。
func (w *RepetitionWatch) Record(toolUseID, name, kind string, input json.RawMessage, resultText string, images []llm.Content, isError bool) RepeatOutcome {
	if w == nil {
		return RepeatOutcome{}
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	if !isError && (kind == "create" || kind == "modify") {
		w.exact = map[string]*repeatEntry{}
		w.pageKey = ""
		w.pageCount = 0
		w.pageNotified = false
		return RepeatOutcome{}
	}

	key := exactCallFingerprint(name, input, resultText, images, isError)
	ent := w.exact[key]
	if ent == nil {
		ent = &repeatEntry{originToolUseID: toolUseID, count: 1}
		w.exact[key] = ent
	} else {
		ent.count++
		if ent.count >= RepeatNudgeAt && toolUseID != "" && ent.originToolUseID != "" && toolUseID != ent.originToolUseID {
			w.replaced[toolUseID] = repeatRef{originToolUseID: ent.originToolUseID, attempt: ent.count}
		}
	}

	if ent.count >= RepeatHaltAt {
		return RepeatOutcome{
			Stalled: true,
			Reason:  locales.LoopStalled(),
		}
	}

	var outcome RepeatOutcome
	if ent.count == RepeatNudgeAt {
		outcome.Nudge = fmt.Sprintf(
			"Notice: tool %q has been called %d times with identical arguments and returned identical results. Change your approach instead of repeating the same call.",
			name, ent.count,
		)
	}

	// 检测剥离分页参数后的连续翻页打转。
	pKey, hadPageArg := pageCallFingerprint(name, input)
	if hadPageArg && pKey != "" {
		if pKey == w.pageKey {
			w.pageCount++
		} else {
			w.pageKey = pKey
			w.pageCount = 1
			w.pageNotified = false
		}
		if w.pageCount >= PageNudgeAt && !w.pageNotified {
			w.pageNotified = true
			if outcome.Nudge == "" {
				outcome.Nudge = fmt.Sprintf(
					"Notice: you have paged through %q %d consecutive times. Consider narrowing your query with search/grep or summarizing what you already found.",
					name, w.pageCount,
				)
			}
		}
	} else {
		w.pageKey = ""
		w.pageCount = 0
		w.pageNotified = false
	}

	return outcome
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
	_, _ = h.Write([]byte(canonicalJSONBytes(input)))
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

func canonicalJSONBytes(raw json.RawMessage) []byte {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return []byte("{}")
	}
	var v any
	if err := json.Unmarshal([]byte(trimmed), &v); err != nil {
		return []byte(trimmed)
	}
	var b strings.Builder
	writeCanonicalValue(&b, v)
	return []byte(b.String())
}

func writeCanonicalValue(b *strings.Builder, v any) {
	switch val := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(val))
		for k := range val {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			kb, _ := json.Marshal(k)
			b.Write(kb)
			b.WriteByte(':')
			writeCanonicalValue(b, val[k])
		}
		b.WriteByte('}')
	case []any:
		b.WriteByte('[')
		for i, item := range val {
			if i > 0 {
				b.WriteByte(',')
			}
			writeCanonicalValue(b, item)
		}
		b.WriteByte(']')
	default:
		enc, _ := json.Marshal(val)
		b.Write(enc)
	}
}
