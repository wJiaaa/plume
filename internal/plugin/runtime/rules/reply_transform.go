// reply_transform.go 实现零 IPC 的助手回复展示副本正则改写引擎（线性时间 Go RE2），
// 按 prose/code/all 作用域切分围栏代码块与行内代码跨度，严格限制规则数与文本字节上限。
package rules

import (
	"regexp"
	"strings"

	"github.com/wJiaaa/plume/pkg/uischema"
)

const (
	// MaxReplyTransformRules 是全应用同时生效的零 IPC 回复改写规则硬上限。
	MaxReplyTransformRules = 64
	// MaxReplyTransformInputBytes 是单条回复应用正则改写的输入字节上限（256 KiB），超限直接透传原文。
	MaxReplyTransformInputBytes = 256 * 1024
)

type compiledReplyRule struct {
	scope   uischema.ReplyTransformScope
	re      *regexp.Regexp
	replace string
}

// SetReplyTransformRules 注册或替换指定插件的零 IPC 回复改写规则集合；传空等价于清除该插件规则。
func (st *Store) SetReplyTransformRules(owner string, rules []uischema.ReplyTransformRule) {
	if st == nil || owner == "" {
		return
	}
	if len(rules) == 0 {
		st.RemoveReplyTransformRules(owner)
		return
	}
	compiled := make([]compiledReplyRule, 0, len(rules))
	for _, r := range rules {
		if r.Validate() != nil {
			continue
		}
		re, err := regexp.Compile(r.Match)
		if err != nil {
			continue
		}
		compiled = append(compiled, compiledReplyRule{
			scope:   r.EffectiveScope(),
			re:      re,
			replace: r.Replace,
		})
	}
	if len(compiled) == 0 {
		st.RemoveReplyTransformRules(owner)
		return
	}
	if st.replyRulesByOwner == nil {
		st.replyRulesByOwner = make(map[string][]compiledReplyRule)
	}
	st.replyRulesByOwner[owner] = compiled
	st.replyRuleOwners = moveOwnerToTail(st.replyRuleOwners, owner)
	st.rebuildReplyRules()
}

// RemoveReplyTransformRules 移除指定插件注册的全部回复改写规则。
func (st *Store) RemoveReplyTransformRules(owner string) {
	if st == nil || owner == "" || st.replyRulesByOwner == nil {
		return
	}
	if _, exists := st.replyRulesByOwner[owner]; !exists {
		return
	}
	delete(st.replyRulesByOwner, owner)
	st.replyRuleOwners = removeOwner(st.replyRuleOwners, owner)
	st.rebuildReplyRules()
}

func (st *Store) rebuildReplyRules() {
	st.replyRuleVersion++
	if len(st.replyRuleOwners) == 0 {
		st.replyRules = nil
		return
	}
	out := make([]compiledReplyRule, 0, min(MaxReplyTransformRules, len(st.replyRuleOwners)*2))
	for _, owner := range st.replyRuleOwners {
		for _, r := range st.replyRulesByOwner[owner] {
			if len(out) >= MaxReplyTransformRules {
				st.replyRules = out
				return
			}
			out = append(out, r)
		}
	}
	st.replyRules = out
}

// ReplyTransformVersion 返回当前回复改写规则集的单调版本号，供转录拆块签名缓存失效。
func (st *Store) ReplyTransformVersion() uint64 {
	if st == nil {
		return 0
	}
	return st.replyRuleVersion
}

// HasReplyTransforms 报告当前是否存在至少一条已生效的零 IPC 回复改写规则。
func (st *Store) HasReplyTransforms() bool {
	return st != nil && len(st.replyRules) > 0
}

// ApplyReplyTransforms 仅对助手回复展示副本顺序执行全部已启用改写规则；无规则或超过 256 KiB 时零分配原样返回。
func (st *Store) ApplyReplyTransforms(text string) string {
	if st == nil || len(st.replyRules) == 0 || text == "" || len(text) > MaxReplyTransformInputBytes {
		return text
	}
	const maxOutBytes = MaxReplyTransformInputBytes * 2
	cur := text
	var spans []mdSpan
	spansValid := false
	for _, rule := range st.replyRules {
		var next string
		changed := false
		switch rule.scope {
		case uischema.ReplyScopeAll:
			if rule.re.MatchString(cur) {
				next = rule.re.ReplaceAllString(cur, rule.replace)
				changed = next != cur
			}
		case uischema.ReplyScopeCode:
			if !spansValid {
				spans = splitMarkdownCodeSpans(cur)
				spansValid = true
			}
			next, changed = transformMarkdownSpans(cur, spans, true, rule)
		default: // ReplyScopeProse
			if !spansValid {
				spans = splitMarkdownCodeSpans(cur)
				spansValid = true
			}
			next, changed = transformMarkdownSpans(cur, spans, false, rule)
		}
		if changed && len(next) <= maxOutBytes {
			cur = next
			spansValid = false
		}
	}
	return cur
}

type mdSpan struct {
	start, end int
	isCode     bool
}

func transformMarkdownSpans(src string, spans []mdSpan, targetCode bool, rule compiledReplyRule) (string, bool) {
	var b strings.Builder
	changed := false
	for _, sp := range spans {
		seg := src[sp.start:sp.end]
		if sp.isCode != targetCode {
			if changed {
				b.WriteString(seg)
			}
			continue
		}
		if !rule.re.MatchString(seg) {
			if changed {
				b.WriteString(seg)
			}
			continue
		}
		replaced := rule.re.ReplaceAllString(seg, rule.replace)
		if !changed {
			if replaced == seg {
				continue
			}
			b.Grow(len(src))
			b.WriteString(src[:sp.start])
			changed = true
		}
		b.WriteString(replaced)
	}
	if !changed {
		return src, false
	}
	return b.String(), true
}

// splitMarkdownCodeSpans 将 Markdown 文本切分为零拷贝字节区间（散文段与代码段：围栏代码块 ```/~~~ 与行内反引号跨度），
// 完整保留所有原始字符并彻底消除多行围栏块的 O(L^2) 字符串拼接。
func splitMarkdownCodeSpans(src string) []mdSpan {
	var out []mdSpan
	appendSpan := func(start, end int, isCode bool) {
		if end <= start {
			return
		}
		if n := len(out); n > 0 && out[n-1].isCode == isCode && out[n-1].end == start {
			out[n-1].end = end
			return
		}
		out = append(out, mdSpan{start: start, end: end, isCode: isCode})
	}

	flushProse := func(proseStart, proseEnd int) {
		if proseEnd <= proseStart {
			return
		}
		appendInlineCodeSpans(src, proseStart, proseEnd, appendSpan)
	}

	inFence := false
	var fenceChar byte
	fenceLen := 0
	proseStart := 0
	fenceStart := 0

	pos := 0
	for pos < len(src) {
		lineStart := pos
		nl := strings.IndexByte(src[pos:], '\n')
		end := len(src)
		if nl >= 0 {
			end = pos + nl + 1
		}
		line := src[lineStart:end]
		pos = end

		if !inFence {
			if ch, n, ok := parseFenceOpen(line); ok {
				flushProse(proseStart, lineStart)
				inFence, fenceChar, fenceLen = true, ch, n
				fenceStart = lineStart
				continue
			}
		} else if isFenceClose(line, fenceChar, fenceLen) {
			appendSpan(fenceStart, end, true)
			inFence, fenceChar, fenceLen = false, 0, 0
			proseStart = end
		}
	}
	if inFence {
		appendSpan(fenceStart, len(src), true)
	} else {
		flushProse(proseStart, len(src))
	}
	return out
}

func parseFenceOpen(line string) (byte, int, bool) {
	trimmed := strings.TrimRight(line, "\r\n")
	i := 0
	for i < len(trimmed) && i < 3 && trimmed[i] == ' ' {
		i++
	}
	if i >= len(trimmed) || (trimmed[i] != '`' && trimmed[i] != '~') {
		return 0, 0, false
	}
	ch := trimmed[i]
	j := i
	for j < len(trimmed) && trimmed[j] == ch {
		j++
	}
	n := j - i
	if n < 3 {
		return 0, 0, false
	}
	if ch == '`' && strings.ContainsRune(trimmed[j:], '`') {
		return 0, 0, false
	}
	return ch, n, true
}

func isFenceClose(line string, fenceChar byte, minLen int) bool {
	trimmed := strings.TrimRight(line, "\r\n")
	i := 0
	for i < len(trimmed) && i < 3 && trimmed[i] == ' ' {
		i++
	}
	j := i
	for j < len(trimmed) && trimmed[j] == fenceChar {
		j++
	}
	if j-i < minLen {
		return false
	}
	for k := j; k < len(trimmed); k++ {
		if trimmed[k] != ' ' && trimmed[k] != '\t' {
			return false
		}
	}
	return true
}

func appendInlineCodeSpans(src string, base, limit int, emit func(start, end int, isCode bool)) {
	pos := base
	last := base
	for pos < limit {
		rel := strings.IndexByte(src[pos:limit], '`')
		if rel < 0 {
			break
		}
		tickStart := pos + rel
		pos = tickStart
		for pos < limit && src[pos] == '`' {
			pos++
		}
		tickLen := pos - tickStart
		closeIdx := findMatchingBackticks(src, pos, limit, tickLen)
		if closeIdx < 0 {
			continue
		}
		if tickStart > last {
			emit(last, tickStart, false)
		}
		end := closeIdx + tickLen
		emit(tickStart, end, true)
		pos, last = end, end
	}
	if last < limit {
		emit(last, limit, false)
	}
}

func findMatchingBackticks(src string, start, limit, wantLen int) int {
	i := start
	for i < limit {
		rel := strings.IndexByte(src[i:limit], '`')
		if rel < 0 {
			return -1
		}
		i += rel
		j := i
		for j < limit && src[j] == '`' {
			j++
		}
		if j-i == wantLen {
			return i
		}
		i = j
	}
	return -1
}
