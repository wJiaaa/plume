// reply_transform.go 实现零 IPC 的助手回复展示副本正则改写引擎（线性时间 Go RE2），
// 按 prose/code/all 作用域切分围栏代码块与行内代码跨度，严格限制规则数与文本字节上限。
package pluginsurface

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
	id      string
	scope   uischema.ReplyTransformScope
	re      *regexp.Regexp
	replace string
}

// SetReplyTransformRules 注册或替换指定插件的零 IPC 回复改写规则集合；传空等价于清除该插件规则。
func (st *State) SetReplyTransformRules(owner string, rules []uischema.ReplyTransformRule) {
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
			id:      r.ID,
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
func (st *State) RemoveReplyTransformRules(owner string) {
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

func (st *State) rebuildReplyRules() {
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
func (st *State) ReplyTransformVersion() uint64 {
	if st == nil {
		return 0
	}
	return st.replyRuleVersion
}

// HasReplyTransforms 报告当前是否存在至少一条已生效的零 IPC 回复改写规则。
func (st *State) HasReplyTransforms() bool {
	return st != nil && len(st.replyRules) > 0
}

// ApplyReplyTransforms 仅对助手回复展示副本顺序执行全部已启用改写规则；无规则或超过 256 KiB 时零分配原样返回。
func (st *State) ApplyReplyTransforms(text string) string {
	if st == nil || len(st.replyRules) == 0 || text == "" || len(text) > MaxReplyTransformInputBytes {
		return text
	}
	const maxOutBytes = MaxReplyTransformInputBytes * 2
	cur := text
	for _, rule := range st.replyRules {
		var next string
		switch rule.scope {
		case uischema.ReplyScopeAll:
			next = rule.re.ReplaceAllString(cur, rule.replace)
		case uischema.ReplyScopeCode:
			next = transformMarkdownSegments(cur, true, rule)
		default: // ReplyScopeProse
			next = transformMarkdownSegments(cur, false, rule)
		}
		if len(next) <= maxOutBytes {
			cur = next
		}
	}
	return cur
}

type mdSegment struct {
	text   string
	isCode bool
}

func transformMarkdownSegments(src string, targetCode bool, rule compiledReplyRule) string {
	segs := splitMarkdownCodeSegments(src)
	var b strings.Builder
	b.Grow(len(src))
	for _, seg := range segs {
		if seg.isCode == targetCode {
			b.WriteString(rule.re.ReplaceAllString(seg.text, rule.replace))
		} else {
			b.WriteString(seg.text)
		}
	}
	return b.String()
}

// splitMarkdownCodeSegments 将 Markdown 文本切分为散文段与代码段（围栏代码块 ```/~~~ 与行内反引号跨度），完整保留所有原始字符。
func splitMarkdownCodeSegments(src string) []mdSegment {
	var out []mdSegment
	appendSeg := func(s string, isCode bool) {
		if s == "" {
			return
		}
		if n := len(out); n > 0 && out[n-1].isCode == isCode {
			out[n-1].text += s
			return
		}
		out = append(out, mdSegment{text: s, isCode: isCode})
	}

	var proseBuf strings.Builder
	flushProse := func() {
		if proseBuf.Len() == 0 {
			return
		}
		for _, seg := range splitInlineCodeSpans(proseBuf.String()) {
			appendSeg(seg.text, seg.isCode)
		}
		proseBuf.Reset()
	}

	inFence := false
	var fenceChar byte
	fenceLen := 0

	pos := 0
	for pos < len(src) {
		nl := strings.IndexByte(src[pos:], '\n')
		end := len(src)
		if nl >= 0 {
			end = pos + nl + 1
		}
		line := src[pos:end]
		pos = end

		if !inFence {
			if ch, n, ok := parseFenceOpen(line); ok {
				flushProse()
				inFence, fenceChar, fenceLen = true, ch, n
				appendSeg(line, true)
				continue
			}
			proseBuf.WriteString(line)
		} else {
			appendSeg(line, true)
			if isFenceClose(line, fenceChar, fenceLen) {
				inFence, fenceChar, fenceLen = false, 0, 0
			}
		}
	}
	flushProse()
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

func splitInlineCodeSpans(src string) []mdSegment {
	var out []mdSegment
	pos := 0
	last := 0
	for pos < len(src) {
		if src[pos] != '`' {
			pos++
			continue
		}
		tickStart := pos
		for pos < len(src) && src[pos] == '`' {
			pos++
		}
		tickLen := pos - tickStart
		closeIdx := findMatchingBackticks(src, pos, tickLen)
		if closeIdx < 0 {
			continue
		}
		if tickStart > last {
			out = append(out, mdSegment{text: src[last:tickStart], isCode: false})
		}
		end := closeIdx + tickLen
		out = append(out, mdSegment{text: src[tickStart:end], isCode: true})
		pos, last = end, end
	}
	if last < len(src) {
		out = append(out, mdSegment{text: src[last:], isCode: false})
	}
	return out
}

func findMatchingBackticks(src string, start, wantLen int) int {
	i := start
	for i < len(src) {
		if src[i] != '`' {
			i++
			continue
		}
		j := i
		for j < len(src) && src[j] == '`' {
			j++
		}
		if j-i == wantLen {
			return i
		}
		i = j
	}
	return -1
}
