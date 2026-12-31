// mermaid_flow_links.go 从流程图语句里切出连线：任意长度的实线、粗线、虚线，两端的箭头、叉和圆点，以及线上的文字。
package diagram

import (
	"fmt"
	"regexp"
	"strings"
)

// flowTip 是连线一端的样子。
type flowTip uint8

const (
	tipNone flowTip = iota
	tipArrow
	tipCross
	tipCircle
)

// 四种线各自的完整写法，长短不限；开头的箭头、叉、圆点可有可无。
var (
	reSolidLink  = regexp.MustCompile(`^[xo<]?--+[-xo>]`)
	reThickLink  = regexp.MustCompile(`^[xo<]?==+[=xo>]`)
	reDottedLink = regexp.MustCompile(`^[xo<]?-\.+-[xo>]?`)
	reHiddenLink = regexp.MustCompile(`^~~~+`)
	// 线上写文字时分成两截：A -- 文字 --> B。前一截三种线一起认，后一截必须和前一截是同一种线。
	reLinkOpening = regexp.MustCompile(`^[xo<]?(?:--|==|-\.)`)
	reLinkClosing = map[byte]*regexp.Regexp{
		'-': regexp.MustCompile(`^--+[-xo>]`),
		'=': regexp.MustCompile(`^==+[=xo>]`),
		'.': regexp.MustCompile(`^-?\.+-[xo>]?`),
	}
)

// flowLinkAt 识别从 s[i] 开始的连线，返回它的样子和结束位置；不是连线时 end 为 0。
func flowLinkAt(s string, i int) (edge flowEdge, end int, err error) {
	rest := s[i:]
	if strings.IndexByte("-=~<xo", rest[0]) < 0 {
		return flowEdge{}, 0, nil
	}
	// 紧贴着名字的 x、o 是名字的一部分：foo--x bar 连的是 foo，不是 fo。
	if (rest[0] == 'x' || rest[0] == 'o') && i > 0 && s[i-1] != ' ' && s[i-1] != '\t' {
		return flowEdge{}, 0, nil
	}
	if op := flowLinkToken(rest); op != "" {
		edge = flowEdgeOf(op, op)
		edge.label, end, err = flowPipeLabel(s, i+len(op))
		return edge, end, err
	}
	opening := reLinkOpening.FindString(rest)
	if opening == "" {
		return flowEdge{}, 0, nil
	}
	body, closing := i+len(opening), reLinkClosing[flowLineKind(opening)]
	for j := body; j < len(s); j++ {
		if s[j] == '"' {
			if quote := strings.IndexByte(s[j+1:], '"'); quote >= 0 {
				j += quote + 1
			}
			continue
		}
		op := closing.FindString(s[j:])
		if op == "" {
			continue
		}
		edge = flowEdgeOf(opening, op)
		if edge.label = sanitizeMermaidLabel(s[body:j]); edge.label == "" {
			break
		}
		return edge, j + len(op), nil
	}
	return flowEdge{}, 0, fmt.Errorf("unfinished flowchart link %q", rest)
}

func flowLinkToken(s string) string {
	for _, re := range []*regexp.Regexp{reDottedLink, reSolidLink, reThickLink, reHiddenLink} {
		if op := re.FindString(s); op != "" {
			return op
		}
	}
	return ""
}

func flowLineKind(op string) byte {
	switch {
	case strings.Contains(op, "."):
		return '.'
	case strings.Contains(op, "="):
		return '='
	case strings.Contains(op, "~"):
		return '~'
	}
	return '-'
}

// flowEdgeOf 按前一截的开头和后一截的结尾决定连线的样子；没有文字时两截是同一个。
func flowEdgeOf(opening, closing string) flowEdge {
	kind := flowLineKind(closing)
	edge := flowEdge{dashed: kind == '.', thick: kind == '=', hidden: kind == '~'}
	edge.tail, edge.head = flowTipOf(opening[0]), flowTipOf(closing[len(closing)-1])
	return edge
}

func flowTipOf(ch byte) flowTip {
	switch ch {
	case '<', '>':
		return tipArrow
	case 'x':
		return tipCross
	case 'o':
		return tipCircle
	}
	return tipNone
}

// flowPipeLabel 读取箭头后面 |文字| 形式的说明，没有时原样返回位置。
func flowPipeLabel(s string, at int) (label string, end int, err error) {
	start := at + len(s[at:]) - len(strings.TrimLeft(s[at:], " \t"))
	if start >= len(s) || s[start] != '|' {
		return "", at, nil
	}
	quoted := false
	for i := start + 1; i < len(s); i++ {
		switch {
		case s[i] == '"':
			quoted = !quoted
		case s[i] == '|' && !quoted:
			return sanitizeMermaidLabel(s[start+1 : i]), i + 1, nil
		}
	}
	return "", 0, fmt.Errorf("unfinished flowchart link label %q", s[start:])
}

// splitFlowChain 把一条语句切成首尾相接的几段节点和它们之间的连线。
func splitFlowChain(stmt string) (parts []string, edges []flowEdge, err error) {
	start := 0
	for i, depth, quoted := 0, 0, false; i < len(stmt); i++ {
		switch ch := stmt[i]; {
		case ch == '"':
			quoted = !quoted
		case quoted:
		case strings.IndexByte("[({", ch) >= 0:
			depth++
		case strings.IndexByte("])}", ch) >= 0:
			depth = max(0, depth-1)
		case depth == 0:
			edge, end, err := flowLinkAt(stmt, i)
			if err != nil {
				return nil, nil, err
			}
			if end == 0 {
				continue
			}
			parts, edges = append(parts, strings.TrimSpace(stmt[start:i])), append(edges, edge)
			start, i = end, end-1
		}
	}
	return append(parts, strings.TrimSpace(stmt[start:])), edges, nil
}

// splitFlowGroup 把 A & B 这样并列的节点拆开；写在名字里的 & 两边没有空格，不拆。
func splitFlowGroup(part string) []string {
	var out []string
	start := 0
	for i, depth, quoted := 0, 0, false; i < len(part); i++ {
		switch ch := part[i]; {
		case ch == '"':
			quoted = !quoted
		case quoted:
		case strings.IndexByte("[({", ch) >= 0:
			depth++
		case strings.IndexByte("])}", ch) >= 0:
			depth = max(0, depth-1)
		case ch == '&' && depth == 0 && i > 0 && part[i-1] == ' ' && i+1 < len(part) && part[i+1] == ' ':
			out, start = append(out, strings.TrimSpace(part[start:i])), i+1
		}
	}
	return append(out, strings.TrimSpace(part[start:]))
}
