// parse_repair.go 实现宽容解析器的已知属性表、JSON 预检深度、裸标签识别及括号/引号语法修补辅助。
package dsl

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

const maxJSONPrecheckDepth = 128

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
	"fn": true, "dash": true, "fill": true, "width": true, "rotate": true, "power": true, "flip": true, "order": true, "view": true,
	"axes": true, "grid": true, "equal": true, "play": true, "loop": true, "xlabel": true, "ylabel": true,
	"dragX": true, "dragY": true, "dragAngle": true, "center": true,
	"front": true, "sub": true, "back": true, "example": true, "pos": true, "translation": true,
	"note": true, "group": true, "direction": true, "steps": true,
	"place": true, "temp": true, "feels": true, "humidity": true, "wind": true, "tip": true, "high": true, "low": true, "hours": true,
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

// listProps 是取值为坐标或列表的属性；模型有时会给整个列表再套一层引号。
var listProps = map[string]bool{
	"at": true, "from": true, "to": true, "points": true, "x": true, "y": true, "data": true, "rows": true, "hours": true,
}

func quotedList(key, s string) bool {
	s = strings.TrimSpace(s)
	return listProps[key] && strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]")
}

func quotedValue(key, s string) PropValue {
	if quotedList(key, s) {
		return PropValue{Expr: repairExpr(key, s), IsEx: true}
	}
	return PropValue{Raw: s}
}

// bareWord 匹配逐时列表里漏了引号的中文，如 [[8,5,阴]]。
var bareWord = regexp.MustCompile(`([\[,]\s*)(\p{Han}+)`)

// repairExpr 补上花括号算式里常见的漏写：整个列表多套的引号、坐标的方括号与逗号、逐时天气的引号。
func repairExpr(key, expr string) string {
	if n := len(expr) - 1; n > 0 && (expr[0] == '"' || expr[0] == '\'') && expr[n] == expr[0] && quotedList(key, expr[1:n]) {
		expr = expr[1:n]
	}
	switch key {
	case "at", "from", "to":
		expr = spacedPair(expr)
	case "hours":
		expr = bareWord.ReplaceAllString(expr, `$1"$2"`)
	}
	comma, missing := bracketState(expr)
	if comma {
		return "[" + expr + "]" // 坐标漏写方括号：at={v*t, 0}
	}
	return expr + missing
}

// bracedPair 匹配第二个坐标多套了花括号的写法，如 {0,{4-L}}；末尾少写一个括号时也认。
var bracedPair = regexp.MustCompile(`^\{([^{}"\n]+),\s*\{([^{}"\n]+)\}\s*\}?`)

// scanValue 读取花括号里的算式；坐标括号没配齐时只取这两个数，不把后面的标签一起吞掉。
func scanValue(key, src string, pos int) (string, int, error) {
	if key == "at" || key == "from" || key == "to" {
		if m := bracedPair.FindStringSubmatch(src[pos:]); m != nil {
			return m[1] + ", " + m[2], pos + len(m[0]), nil
		}
	}
	return ScanBalanced(src, pos, '{', '}')
}

// unclosedText 读取漏写右花括号的文字：explain={"因为……"/>。
func unclosedText(src string, pos int) (string, int, bool) {
	if pos >= len(src) || src[pos] != '"' && src[pos] != '\'' {
		return "", 0, false
	}
	text, next, err := ScanQuoted(src, pos, src[pos])
	if err != nil || !strings.HasPrefix(strings.TrimLeft(src[next:], " \t\r\n"), "/>") {
		return "", 0, false
	}
	return text, next, true
}

// spacedPair 把用空格隔开的两个坐标（at={2 55}、to={x {3-y}}）写成列表；其余算式原样返回。
func spacedPair(expr string) string {
	const joins = "+*/%?:<>=&|!,"
	depth := 0
	for i := range len(expr) {
		switch c := expr[i]; {
		case strings.IndexByte("([{", c) >= 0:
			depth++
		case strings.IndexByte(")]}", c) >= 0:
			depth--
		case c == ' ' && depth == 0:
			left := strings.TrimSpace(expr[:i])
			right := strings.TrimSpace(expr[i:])
			minus := strings.HasPrefix(right, "- ") || strings.HasSuffix(left, "-")
			if left == "" || right == "" || minus || strings.ContainsAny(left[len(left)-1:]+right[:1], joins) {
				continue
			}
			if strings.HasPrefix(right, "{") && strings.HasSuffix(right, "}") {
				right = right[1 : len(right)-1]
			}
			return "[" + left + ", " + right + "]"
		}
	}
	return expr
}

// bracketState 报告算式里有没有不在括号和引号内的逗号，以及列表末尾漏写的方括号（points={[[0,0],[1,2]}）。
func bracketState(expr string) (comma bool, missing string) {
	var stack []byte
	quote := byte(0)
	for i := 0; i < len(expr); i++ {
		switch c := expr[i]; {
		case quote != 0:
			if c == '\\' && i+1 < len(expr) {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case strings.IndexByte("([{", c) >= 0:
			stack = append(stack, c)
		case strings.IndexByte(")]}", c) >= 0:
			stack = stack[:max(0, len(stack)-1)]
		case c == ',' && len(stack) == 0:
			return true, ""
		}
	}
	if quote != 0 || strings.Trim(string(stack), "[") != "" {
		return false, ""
	}
	return false, strings.Repeat("]", len(stack))
}

// innerQuotes 接着读引号里又用了同种引号的文字，如 label="把旋转"摊平"：高度"；s 与 next 是读到第一个闭引号时的内容和位置。
func innerQuotes(src, s string, next int, quote byte) (string, int) {
	mark := string(quote)
	for next < len(src) && src[next] >= utf8.RuneSelf {
		more, end, err := ScanQuoted(src, next-1, quote)
		if err != nil || strings.ContainsAny(more, "<>\n") {
			break
		}
		s = s + mark + more
		next = end
	}
	if next < len(src) && src[next] == quote && strings.Count(s, mark)%2 == 1 {
		return s + mark, next + 1
	}
	return s, next
}
