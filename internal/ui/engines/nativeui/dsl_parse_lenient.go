// dsl_parse_lenient.go 实现显式栈宽容模式 DSL 解析器：流式自动补全、错配标签回溯、
// Chart.data/Table.rows 部分元素先画、未知组件画子内容与容器裸文字合成 Text。
package nativeui

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

const maxJSONPrecheckDepth = 128

// errStreamingJSON 标识 JSON 写法在流式未闭合时等待完整输出后再解析。
var errStreamingJSON = errors.New("streaming_json_pending")

var textConsumingComponents = map[string]bool{
	CompText: true, CompHeading: true, CompBadge: true, CompCallout: true, CompButton: true, CompCheck: true, CompStep: true,
	CompQuestion: true, CompFormula: true, CompLabel: true, CompCardFace: true, CompNode: true,
}

var knownComponentProps = map[string]bool{
	"id": true, "name": true, "label": true, "title": true, "subtitle": true, "description": true, "text": true, "value": true, "default": true, "level": true,
	"unit": true, "line": true, "lineUnit": true, "stacked": true, "horizontal": true, "highlight": true, "series": true,
	"delta": true, "change": true, "tone": true, "variant": true, "color": true, "muted": true, "bold": true, "medium": true, "mono": true,
	"size": true, "dot": true, "gap": true, "nowrap": true, "justify": true, "cols": true, "columns": true, "rows": true, "compact": true, "items": true,
	"of": true, "as": true, "index": true, "kind": true, "type": true, "x": true, "y": true, "data": true, "height": true, "placeholder": true,
	"disabled": true, "options": true, "multiple": true, "multi": true, "min": true, "max": true, "step": true, "send": true, "do": true, "primary": true,
	"when": true, "checked": true, "from": true, "current": true, "time": true,
	"mode": true, "prompt": true, "answer": true, "explain": true, "points": true, "tex": true,
	"at": true, "to": true, "x1": true, "y1": true, "x2": true, "y2": true, "cx": true, "cy": true, "r": true, "w": true, "h": true,
	"fn": true, "dash": true, "fill": true, "width": true, "rotate": true, "power": true, "flip": true,
	"axes": true, "grid": true, "equal": true, "play": true, "loop": true, "xlabel": true, "ylabel": true,
	"dragX": true, "dragY": true, "dragAngle": true, "center": true,
	"front": true, "sub": true, "back": true, "example": true, "pos": true, "translation": true,
	"note": true, "group": true, "direction": true, "steps": true,
	"place": true, "temp": true, "feels": true, "humidity": true, "wind": true, "tip": true, "high": true, "low": true, "hours": true,
}

type lenientFrame struct {
	node      *Node
	rawTag    string
	unknown   bool
	textBuf   strings.Builder
	lastSynth *Node
	pending   strings.Builder
}

type lenientParser struct {
	src    string
	pos    int
	open   bool
	diags  []Diagnostic
	blk    *Block
	frames []*lenientFrame
}

// ParseLenient 以宽容模式解析 ```ui 源码；安全禁令、超长字节与超限嵌套仍返回致命错误。
func ParseLenient(src string, open bool) (*Block, []Diagnostic, error) {
	src = strings.ReplaceAll(src, "∥", "‖") // 界面字体里的平行符号只有一小截，换成等长的双竖线
	if len(src) > MaxSourceBytes {
		return nil, nil, fmt.Errorf("source_too_large: ui block exceeds %d bytes", MaxSourceBytes)
	}
	trimmed := strings.TrimSpace(src)
	if trimmed == "" {
		if open {
			return &Block{Data: map[string]any{}}, nil, nil
		}
		return nil, nil, errors.New("empty_block: empty ui block")
	}
	if executable(trimmed) {
		return nil, nil, errors.New("unsafe_payload: script or executable scheme is forbidden")
	}
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		if err := precheckJSONDepth(trimmed); err != nil {
			return nil, nil, err
		}
		blk, err := parseJSONBlock(trimmed)
		if err != nil {
			if open {
				return nil, nil, errStreamingJSON
			}
			return nil, nil, err
		}
		blk.choices = collectChoiceOptions(blk.Roots)
		return blk, nil, nil
	}
	p := &lenientParser{
		src:  trimmed,
		open: open,
		blk:  &Block{Data: map[string]any{}},
	}
	if err := p.run(); err != nil {
		return nil, p.diags, err
	}
	if len(p.blk.Roots) == 0 && !open {
		return nil, p.diags, errors.New("empty_block: no root components")
	}
	p.blk.Roots = gatherStrays(p.blk.Roots, nil)
	p.blk.choices = collectChoiceOptions(p.blk.Roots)
	liftFlatSliders(p.blk.Roots)
	checks := tidyChecklist(p.blk.Roots)
	if !open {
		p.diags = append(p.diags, checks...)
		p.diags = append(p.diags, idleControlDiagnostics(p.blk.Roots)...)
	}
	return p.blk, p.diags, nil
}

func precheckJSONDepth(src string) error {
	depth, inQuote := 0, byte(0)
	for i := 0; i < len(src); i++ {
		ch := src[i]
		if inQuote != 0 {
			if ch == '\\' && i+1 < len(src) {
				i++
				continue
			}
			if ch == inQuote {
				inQuote = 0
			}
			continue
		}
		switch ch {
		case '"':
			inQuote = ch
		case '{', '[':
			depth++
			if depth > maxJSONPrecheckDepth {
				return fmt.Errorf("max_depth: json nesting exceeds %d", maxJSONPrecheckDepth)
			}
		case '}', ']':
			if depth > 0 {
				depth--
			}
		}
	}
	return nil
}

func (p *lenientParser) diag(code, msg string) {
	if len(p.diags) >= maxDiagnostics {
		return
	}
	p.diags = append(p.diags, Diagnostic{Code: code, Message: msg})
}

func (p *lenientParser) run() error {
	for p.pos < len(p.src) {
		prevPos := p.pos
		if len(p.frames) == 0 {
			p.skipWSAndComments()
			if p.pos >= len(p.src) {
				break
			}
		}
		if strings.HasPrefix(p.src[p.pos:], "<!--") {
			p.flushTopText()
			end := strings.Index(p.src[p.pos+4:], "-->")
			if end < 0 {
				p.pos = len(p.src)
				break
			}
			p.pos += 4 + end + 3
			continue
		}
		if p.src[p.pos] == '<' {
			// 流式末尾仅收到 <、</ 或 <!-- 前缀时暂停等待后续字符，避免误当正文闪出。
			if p.open && isOpenTagPrefix(p.src[p.pos:]) {
				p.pos = len(p.src)
				break
			}
			if strings.HasPrefix(p.src[p.pos:], "</") && p.pos+2 < len(p.src) && isASCIIAlpha(p.src[p.pos+2]) {
				p.flushTopText()
				p.handleCloseTag()
				continue
			}
			if p.pos+1 < len(p.src) && isASCIIAlpha(p.src[p.pos+1]) {
				p.flushTopText()
				stop, err := p.handleOpenTag()
				if err != nil {
					return err
				}
				if stop {
					break
				}
				continue
			}
			// 文本中的 "a < b" / "a < 3" 直接当作普通文字追加。
			p.appendTextByte('<')
			p.pos++
			continue
		}
		handled, stop, err := p.openBareTag()
		if err != nil {
			return err
		}
		if stop {
			break
		}
		if handled {
			continue
		}
		start := p.pos
		for p.pos < len(p.src) && p.src[p.pos] != '<' {
			p.pos++
		}
		p.appendText(p.src[start:p.pos])
		if p.pos == prevPos {
			p.pos++
		}
	}
	p.flushTopText()
	for len(p.frames) > 0 {
		top := p.frames[len(p.frames)-1]
		p.frames = p.frames[:len(p.frames)-1]
		if !p.open && !top.unknown {
			p.diag("unclosed_tag", fmt.Sprintf("auto-closed <%s>", top.rawTag))
		}
		p.flushFrameText(top)
	}
	return nil
}

func (p *lenientParser) skipWSAndComments() {
	for p.pos < len(p.src) {
		for p.pos < len(p.src) && unicode.IsSpace(rune(p.src[p.pos])) {
			p.pos++
		}
		if strings.HasPrefix(p.src[p.pos:], "<!--") {
			end := strings.Index(p.src[p.pos+4:], "-->")
			if end < 0 {
				p.pos = len(p.src)
				return
			}
			p.pos += 4 + end + 3
			continue
		}
		if strings.HasPrefix(p.src[p.pos:], "//") {
			nl := strings.IndexByte(p.src[p.pos:], '\n')
			if nl < 0 {
				p.pos = len(p.src)
				return
			}
			p.pos += nl + 1
			continue
		}
		break
	}
}

func (p *lenientParser) appendTextByte(b byte) {
	if len(p.frames) == 0 {
		return
	}
	p.frames[len(p.frames)-1].pending.WriteByte(b)
}

func (p *lenientParser) appendText(s string) {
	if len(p.frames) == 0 {
		return
	}
	p.frames[len(p.frames)-1].pending.WriteString(s)
}

func (p *lenientParser) flushTopText() {
	if len(p.frames) == 0 {
		return
	}
	p.flushFrameText(p.frames[len(p.frames)-1])
}

func (p *lenientParser) flushFrameText(f *lenientFrame) {
	if f.pending.Len() == 0 {
		return
	}
	seg := html.UnescapeString(strings.TrimSpace(f.pending.String()))
	f.pending.Reset()
	if seg == "" {
		return
	}
	if !f.unknown && textConsumingComponents[f.node.Type] {
		if f.textBuf.Len() > 0 {
			f.textBuf.WriteByte(' ')
		}
		f.textBuf.WriteString(seg)
		f.node.Text = f.textBuf.String()
		return
	}
	parent := p.effectiveParent()
	if f.lastSynth != nil {
		if f.textBuf.Len() > 0 {
			f.textBuf.WriteByte(' ')
		}
		f.textBuf.WriteString(seg)
		f.lastSynth.Text = f.textBuf.String()
		return
	}
	f.textBuf.Reset()
	f.textBuf.WriteString(seg)
	synth := &Node{Type: CompText, Props: map[string]PropValue{}, Text: f.textBuf.String(), Complete: true, OpenComplete: true, Synthetic: true}
	f.lastSynth = synth
	if parent == nil {
		p.blk.Roots = append(p.blk.Roots, synth)
		return
	}
	parent.Children = append(parent.Children, synth)
}

func (p *lenientParser) effectiveParent() *Node {
	for i := len(p.frames) - 1; i >= 0; i-- {
		if !p.frames[i].unknown {
			return p.frames[i].node
		}
	}
	return nil
}

func (p *lenientParser) attachNode(n *Node) {
	for i := len(p.frames) - 1; i >= 0; i-- {
		p.frames[i].lastSynth = nil
		if !p.frames[i].unknown {
			p.frames[i].node.Children = append(p.frames[i].node.Children, n)
			return
		}
	}
	p.blk.Roots = append(p.blk.Roots, n)
}

func (p *lenientParser) handleCloseTag() {
	start := p.pos
	p.pos += 2 // skip '</'
	closeTag := p.readIdent()
	p.skipWSAndComments()
	if p.pos >= len(p.src) || p.src[p.pos] != '>' {
		if p.open && p.pos >= len(p.src) {
			return
		}
		p.diag("malformed_close_tag", fmt.Sprintf("ignored malformed closing tag at %d", start))
		for p.pos < len(p.src) && p.src[p.pos] != '>' && p.src[p.pos] != '<' {
			p.pos++
		}
		if p.pos >= len(p.src) || p.src[p.pos] != '>' {
			return
		}
	}
	p.pos++
	matchIdx := -1
	for i := len(p.frames) - 1; i >= 0; i-- {
		if p.frames[i].rawTag == closeTag {
			matchIdx = i
			break
		}
	}
	if matchIdx < 0 {
		p.diag("stray_close_tag", fmt.Sprintf("ignored unmatched </%s>", truncateErrSnippet(closeTag)))
		return
	}
	for i := len(p.frames) - 1; i > matchIdx; i-- {
		p.flushFrameText(p.frames[i])
		if !p.frames[i].unknown {
			p.diag("mismatched_tag", fmt.Sprintf("auto-closed <%s> before </%s>", p.frames[i].rawTag, closeTag))
		}
	}
	top := p.frames[matchIdx]
	p.flushFrameText(top)
	if !top.unknown {
		top.node.Complete = true
	}
	p.frames = p.frames[:matchIdx]
}

func (p *lenientParser) handleOpenTag() (stop bool, err error) {
	tagStart := p.pos
	p.pos++ // skip '<'
	tag := p.readIdentMax(maxIdentBytes + 1)
	if tag == "" || !isASCIIAlpha(tag[0]) || len(tag) > maxIdentBytes {
		p.pos = tagStart + 1
		p.appendTextByte('<')
		return false, nil
	}
	if p.pos < len(p.src) && !unicode.IsSpace(rune(p.src[p.pos])) && p.src[p.pos] != '>' && p.src[p.pos] != '/' {
		p.pos = tagStart + 1
		p.appendTextByte('<')
		return false, nil
	}
	if len(p.frames)+1 > MaxNestDepth {
		return false, fmt.Errorf("max_depth: nesting exceeds %d", MaxNestDepth)
	}
	isKnown := AllowedComponents[tag]
	node := &Node{Type: tag, Props: map[string]PropValue{}}
	selfClose, openDone, skipped := false, false, 0

	for {
		p.skipWSAndComments()
		if p.pos >= len(p.src) {
			break
		}
		if strings.HasPrefix(p.src[p.pos:], "/>") {
			p.pos += 2
			selfClose = true
			openDone = true
			break
		}
		if p.src[p.pos] == '>' {
			p.pos++
			openDone = true
			break
		}
		key := p.readIdentMax(maxAttrIdentBytes + 1)
		if len(key) > maxAttrIdentBytes {
			p.skipIdentRest()
			if p.open && p.pos >= len(p.src) {
				break
			}
			p.diag("invalid_attr", fmt.Sprintf("ignored attribute name exceeding %d chars on <%s>", maxAttrIdentBytes, tag))
			p.skipWSAndComments()
			if p.pos < len(p.src) && p.src[p.pos] == '=' {
				p.pos++
				p.skipWSAndComments()
				_, _, closed, perr := p.parseLenientPropValue(tag, "")
				if perr != nil {
					return false, perr
				}
				if !closed {
					break
				}
			}
			continue
		}
		if key == "" {
			if p.open && p.pos >= len(p.src) {
				break
			}
			p.diag("invalid_attr", fmt.Sprintf("skipped char %q in <%s>", p.src[p.pos], tag))
			if skipped++; skipped == maxSkippedChars {
				p.diag("garbled_tag", fmt.Sprintf("quotes in <%s> are unbalanced, part of its text is lost", tag))
			}
			p.pos++
			continue
		}
		// 流式未写完的属性名停在 EOF 时先不误判为 on* 禁用属性，待出现分隔符或闭合后再校验。
		if p.open && p.pos >= len(p.src) {
			break
		}
		if isForbiddenPropName(key) {
			return false, fmt.Errorf("unsafe_prop: attribute %q is forbidden", key)
		}
		p.skipWSAndComments()
		if p.pos < len(p.src) && p.src[p.pos] == '=' {
			p.pos++
			p.skipWSAndComments()
			pv, partial, closed, perr := p.parseLenientPropValue(tag, key)
			if perr != nil {
				return false, perr
			}
			if !closed {
				if partial {
					recordProp(node, key, pv)
					node.PartialData = true
					node.OpenComplete = false
					node.Complete = false
					if isKnown {
						p.attachNode(node)
					}
					return true, nil
				}
				// 开始标签未写完且无可用部分数组，退出循环统一交由 !openDone 保留已有部分数据节点。
				break
			}
			if isKnown && isAllowedAttr(tag, key) {
				recordProp(node, key, pv)
			} else if isKnown {
				p.diag("unknown_attr", fmt.Sprintf("ignored unknown attribute %q on <%s>", truncateErrSnippet(key), tag))
			}
			continue
		}
		if p.pos >= len(p.src) {
			break
		}
		if isKnown && isAllowedAttr(tag, key) {
			recordProp(node, key, PropValue{Raw: true})
		} else if isKnown {
			p.diag("unknown_attr", fmt.Sprintf("ignored unknown attribute %q on <%s>", truncateErrSnippet(key), tag))
		}
	}

	if !openDone {
		if isKnown && hasPartialStreamData(node) {
			node.PartialData = true
			node.OpenComplete = false
			node.Complete = false
			p.attachNode(node)
		}
		return true, nil
	}
	node.OpenComplete = true
	node.Complete = selfClose
	if !isKnown {
		code := p.unknownTagCode(selfClose)
		p.diag(code, fmt.Sprintf("unwrapped unknown component <%s>", tag))
		if code == "unknown_component" {
			// 用不显示的空节点占住位置：重写好的内容换进来时，后面没改动的部分路径不变，不用重建。
			p.attachNode(&Node{Type: CompCalc, Complete: true})
		}
		if !selfClose {
			p.frames = append(p.frames, &lenientFrame{rawTag: tag, unknown: true})
		}
		return false, nil
	}
	p.attachNode(node)
	if !selfClose {
		p.frames = append(p.frames, &lenientFrame{node: node, rawTag: tag})
	}
	return false, nil
}

// unknownTagCode 区分两种不认识的标签：只是多包了一层时拆开就行；空标签丢了内容，才要模型重写。
func (p *lenientParser) unknownTagCode(selfClose bool) string {
	if selfClose || strings.HasPrefix(strings.TrimSpace(p.src[p.pos:]), "</") {
		return "unknown_component"
	}
	return "unwrapped_tag"
}

func isAllowedAttr(tag, key string) bool {
	if tag == CompState || tag == CompCalc {
		return true
	}
	return knownComponentProps[key]
}

func (p *lenientParser) parseLenientPropValue(tag, key string) (pv PropValue, partial bool, closed bool, fatal error) {
	if p.pos >= len(p.src) {
		return PropValue{}, false, false, nil
	}
	allowPartial := (tag == CompChart && key == "data") || (tag == CompTable && key == "rows")
	maxElems := MaxChartPoints
	limitCode := "limit_chart_points"
	if tag == CompTable {
		maxElems = MaxTableRows
		limitCode = "limit_table_rows"
	}
	ch := p.src[p.pos]
	if ch == '"' || ch == '\'' {
		s, next, err := scanQuoted(p.src, p.pos, ch)
		if err != nil {
			pv, ok, limErr := tryPartialArray(p.src[p.pos+1:], allowPartial, maxElems, limitCode)
			return pv, ok, false, limErr
		}
		s, p.pos = innerQuotes(p.src, s, next, ch)
		return quotedValue(key, html.UnescapeString(s)), false, true, nil
	}
	if ch == '{' {
		if text, next, ok := unclosedText(p.src, p.pos+1); ok {
			p.pos = next
			return PropValue{Raw: text}, false, true, nil
		}
		inner, next, err := scanValue(key, p.src, p.pos)
		if err != nil {
			pv, ok, limErr := tryPartialArray(p.src[p.pos+1:], allowPartial, maxElems, limitCode)
			return pv, ok, false, limErr
		}
		p.pos = next
		expr := repairExpr(key, strings.TrimSpace(inner))
		if strings.HasPrefix(expr, "[") || strings.HasPrefix(expr, "{") {
			var decoded any
			if json.Unmarshal([]byte(expr), &decoded) == nil {
				return PropValue{Raw: decoded}, false, true, nil
			}
		}
		return PropValue{Expr: expr, IsEx: true}, false, true, nil
	}
	if ch == '[' {
		inner, next, err := scanBalanced(p.src, p.pos, '[', ']')
		if err != nil {
			pv, ok, limErr := tryPartialArray(p.src[p.pos:], allowPartial, maxElems, limitCode)
			return pv, ok, false, limErr
		}
		p.pos = next
		full := "[" + inner + "]"
		var decoded any
		if json.Unmarshal([]byte(full), &decoded) == nil {
			return PropValue{Raw: decoded}, false, true, nil
		}
		return PropValue{Expr: full, IsEx: true}, false, true, nil
	}
	start := p.pos
	for p.pos < len(p.src) && !unicode.IsSpace(rune(p.src[p.pos])) && p.src[p.pos] != '>' && p.src[p.pos] != '/' {
		p.pos++
	}
	tok := p.src[start:p.pos]
	if tok == "true" || tok == "false" {
		return PropValue{Raw: tok == "true"}, false, true, nil
	}
	if f, err := strconv.ParseFloat(tok, 64); err == nil {
		return PropValue{Raw: f}, false, true, nil
	}
	return PropValue{Raw: tok}, false, true, nil
}

func (p *lenientParser) readIdent() string {
	return p.readIdentMax(len(p.src) - p.pos)
}

func (p *lenientParser) readIdentMax(maxBytes int) string {
	start := p.pos
	p.pos = wordEnd(p.src, start, min(len(p.src), start+maxBytes), true)
	return p.src[start:p.pos]
}

func (p *lenientParser) skipIdentRest() {
	p.pos = wordEnd(p.src, p.pos, len(p.src), true)
}

// bareTagRe 匹配漏写了「<」的开标签，如 `If when={a > 0}>`；bareTagHeadRe 匹配它还没写完的前半截。
var (
	bareTagRe     = regexp.MustCompile(`^\s*([A-Z][A-Za-z]*)(?:\s+[A-Za-z]\w*=(?:\{[^{}]*\}|"[^"]*"|'[^']*'))+\s*/?>`)
	bareTagHeadRe = regexp.MustCompile(`^\s*([A-Z][A-Za-z]*)(?:\s+[A-Za-z]\w*=(?:\{[^{}]*\}|"[^"]*"|'[^']*'))*(?:\s+(?:[A-Za-z]\w*(?:=(?:\{[^{}]*|"[^"]*|'[^']*)?)?)?)?$`)
)

// openBareTag 在正文开头认出漏写「<」的标签并照常打开，免得标签名和条件原样露给用户；还没写完时先不显示。
func (p *lenientParser) openBareTag() (handled, stop bool, err error) {
	rest := p.src[p.pos:]
	if m := bareTagRe.FindStringSubmatchIndex(rest); m != nil && AllowedComponents[rest[m[2]:m[3]]] {
		p.flushTopText()
		depth := len(p.frames)
		p.pos += m[2] - 1
		stop, err = p.handleOpenTag()
		// 写成 <Text>If when={…}>内容</Text> 时，文字标签只剩一层空壳，由里面的标签顶替它，内容才显示得出来。
		if depth > 0 && !p.frames[depth-1].unknown {
			if shell := p.frames[depth-1].node; shell.Type == CompText && shell.Text == "" && len(shell.Children) == 1 {
				*shell = *shell.Children[0]
				p.frames = p.frames[:depth]
			}
		}
		return true, stop, err
	}
	if p.open {
		if m := bareTagHeadRe.FindStringSubmatch(rest); m != nil && AllowedComponents[m[1]] {
			p.pos = len(p.src)
			return true, true, nil
		}
	}
	return false, false, nil
}
