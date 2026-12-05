// math_parse.go 实现离线 LaTeX 数学公式 AST 定义与主递归下降语法解析入口。
package diagram

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
)

type mathFontStyle uint8

const (
	fontNormal mathFontStyle = iota
	fontRoman
	fontBold
	fontItalic
	fontBlackboard
	fontSans
	fontMono
	fontCal
)

type mathNodeKind uint8

const (
	nodeRow mathNodeKind = iota
	nodeAtom
	nodeOp
	nodeFrac
	nodeSqrt
	nodeScripts
	nodeDelim
	nodeMatrix
	nodeAccent
	nodeSpace
)

type mathNode struct {
	kind        mathNodeKind
	text        string
	style       mathFontStyle
	isText      bool
	isBigOp     bool
	limits      bool
	children    []*mathNode
	num, den    *mathNode
	index       *mathNode // \sqrt[n]{x}
	base        *mathNode
	sub, sup    *mathNode
	left, right string
	rows        [][]*mathNode // 矩阵行×列
	env         string
	spaceEm     float64
	accent      string
}

const maxMathParseDepth = 48

type mathParser struct {
	src   string
	pos   int
	depth int
}

// parseMathAST 解析 LaTeX 数学表达式并返回 AST；不安全命令（trust:false）或严重语法破损返回错误。
func parseMathAST(tex string) (*mathNode, error) {
	trimmed := strings.TrimSpace(tex)
	if trimmed == "" {
		return nil, errors.New("empty math expression")
	}
	if len(trimmed) > 8192 {
		return nil, errors.New("math expression too large")
	}
	p := &mathParser{src: trimmed}
	root, err := p.parseSeq(nil)
	if err != nil {
		return nil, err
	}
	if p.pos < len(p.src) {
		return nil, fmt.Errorf("unexpected token at %d", p.pos)
	}
	return root, nil
}

func (p *mathParser) skipSpaces() {
	for p.pos < len(p.src) {
		ch := p.src[p.pos]
		if ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' {
			p.pos++
			continue
		}
		if ch == '%' {
			for p.pos < len(p.src) && p.src[p.pos] != '\n' {
				p.pos++
			}
			continue
		}
		break
	}
}

func (p *mathParser) parseSeq(stop func() bool) (*mathNode, error) {
	p.depth++
	if p.depth > maxMathParseDepth {
		return nil, errors.New("math nesting too deep")
	}
	defer func() { p.depth-- }()

	row := &mathNode{kind: nodeRow}
	for {
		p.skipSpaces()
		if p.pos >= len(p.src) {
			break
		}
		if stop != nil && stop() {
			break
		}
		if p.src[p.pos] == '}' {
			if stop == nil {
				return nil, fmt.Errorf("unmatched '}' at %d", p.pos)
			}
			break
		}
		atom, err := p.parseScripted()
		if err != nil {
			return nil, err
		}
		if atom != nil {
			row.children = append(row.children, atom)
		}
	}
	return row, nil
}

func (p *mathParser) parseScripted() (*mathNode, error) {
	base, err := p.parseAtom()
	if err != nil || base == nil {
		return base, err
	}
	var sub, sup *mathNode
	limits := base.limits
	for {
		p.skipSpaces()
		if p.pos >= len(p.src) {
			break
		}
		if strings.HasPrefix(p.src[p.pos:], `\limits`) {
			p.pos += len(`\limits`)
			limits = true
			continue
		}
		if strings.HasPrefix(p.src[p.pos:], `\nolimits`) {
			p.pos += len(`\nolimits`)
			limits = false
			continue
		}
		switch p.src[p.pos] {
		case '_':
			p.pos++
			arg, err := p.parseArg()
			if err != nil {
				return nil, err
			}
			sub = arg
			continue
		case '^':
			p.pos++
			arg, err := p.parseArg()
			if err != nil {
				return nil, err
			}
			sup = arg
			continue
		case '\'':
			cnt := 0
			for p.pos < len(p.src) && p.src[p.pos] == '\'' {
				p.pos++
				cnt++
			}
			primeText := strings.Repeat("′", cnt)
			if sup == nil {
				sup = &mathNode{kind: nodeAtom, text: primeText, style: fontRoman}
			} else {
				sup = &mathNode{kind: nodeRow, children: []*mathNode{sup, {kind: nodeAtom, text: primeText, style: fontRoman}}}
			}
			continue
		}
		break
	}
	if sub == nil && sup == nil {
		return base, nil
	}
	return &mathNode{kind: nodeScripts, base: base, sub: sub, sup: sup, limits: limits}, nil
}

func (p *mathParser) parseArg() (*mathNode, error) {
	p.skipSpaces()
	if p.pos >= len(p.src) {
		return nil, errors.New("unexpected end of math argument")
	}
	if p.src[p.pos] == '{' {
		p.pos++
		node, err := p.parseSeq(func() bool { return p.pos < len(p.src) && p.src[p.pos] == '}' })
		if err != nil {
			return nil, err
		}
		if p.pos >= len(p.src) || p.src[p.pos] != '}' {
			return nil, errors.New("unclosed '{' in math expression")
		}
		p.pos++
		return node, nil
	}
	return p.parseAtom()
}

func (p *mathParser) parseAtom() (*mathNode, error) {
	p.skipSpaces()
	if p.pos >= len(p.src) {
		return nil, nil
	}
	ch := p.src[p.pos]
	switch ch {
	case '{':
		return p.parseArg()
	case '\\':
		return p.parseCommand()
	case '^', '_':
		return &mathNode{kind: nodeAtom, text: ""}, nil
	case '-':
		p.pos++
		return &mathNode{kind: nodeAtom, text: "−", style: fontRoman}, nil
	case '~':
		p.pos++
		return &mathNode{kind: nodeSpace, spaceEm: 0.33}, nil
	default:
		if ch >= '0' && ch <= '9' {
			start := p.pos
			for p.pos < len(p.src) && ((p.src[p.pos] >= '0' && p.src[p.pos] <= '9') || p.src[p.pos] == '.') {
				p.pos++
			}
			return &mathNode{kind: nodeAtom, text: p.src[start:p.pos], style: fontRoman}, nil
		}
		r, size := decodeRuneAt(p.src, p.pos)
		p.pos += size
		style := fontRoman
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			style = fontItalic
		}
		return &mathNode{kind: nodeAtom, text: string(r), style: style}, nil
	}
}

func decodeRuneAt(s string, pos int) (rune, int) {
	for _, r := range s[pos:] {
		return r, len(string(r))
	}
	return 0, 0
}

func (p *mathParser) readCommandName() string {
	p.pos++ // skip '\'
	if p.pos >= len(p.src) {
		return ""
	}
	start := p.pos
	r, size := decodeRuneAt(p.src, p.pos)
	if !unicode.IsLetter(r) {
		p.pos += size
		return p.src[start:p.pos]
	}
	for p.pos < len(p.src) {
		nr, ns := decodeRuneAt(p.src, p.pos)
		if !unicode.IsLetter(nr) {
			break
		}
		p.pos += ns
	}
	return p.src[start:p.pos]
}
