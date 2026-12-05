// math_parse_cmd.go 实现 LaTeX 命令、字体样式、定界符与矩阵/分段环境解析及 trust:false 拦截。
package diagram

import (
	"errors"
	"fmt"
	"strings"
)

func (p *mathParser) parseCommand() (*mathNode, error) {
	if err := p.enterDepth(); err != nil {
		return nil, err
	}
	defer func() { p.depth-- }()
	name := p.readCommandName()
	if name == "" {
		return nil, errors.New("dangling backslash")
	}
	if forbiddenMathCommands[name] {
		return nil, fmt.Errorf("unsafe LaTeX command \\%s rejected under trust:false", name)
	}
	switch name {
	case "frac", "dfrac", "tfrac", "cfrac":
		num, err := p.parseArg()
		if err != nil {
			return nil, err
		}
		den, err := p.parseArg()
		if err != nil {
			return nil, err
		}
		return p.allocNode(&mathNode{kind: nodeFrac, num: num, den: den})
	case "binom", "dbinom", "tbinom":
		num, err := p.parseArg()
		if err != nil {
			return nil, err
		}
		den, err := p.parseArg()
		if err != nil {
			return nil, err
		}
		inner, err := p.allocNode(&mathNode{kind: nodeFrac, num: num, den: den, text: "binom"})
		if err != nil {
			return nil, err
		}
		return p.allocNode(&mathNode{kind: nodeDelim, left: "(", right: ")", base: inner})
	case "sqrt":
		return p.parseSqrt()
	case "left":
		return p.parseLeftRight()
	case "right":
		return nil, errors.New("unexpected \\right without \\left")
	case "begin":
		return p.parseEnvironment()
	case "text", "textrm", "mbox":
		return p.parseRawTextNode(fontRoman)
	case "textbf":
		return p.parseRawTextNode(fontBold)
	case "textit":
		return p.parseRawTextNode(fontItalic)
	case "operatorname":
		raw, err := p.readRawBraceText()
		if err != nil {
			return nil, err
		}
		return p.allocNode(&mathNode{kind: nodeOp, text: raw})
	case "mathbf", "boldsymbol", "bm", "bf":
		return p.parseStyledArg(fontBold)
	case "mathbb":
		return p.parseStyledArg(fontBlackboard)
	case "mathrm", "rm":
		return p.parseStyledArg(fontRoman)
	case "mathit", "it":
		return p.parseStyledArg(fontItalic)
	case "mathsf":
		return p.parseStyledArg(fontSans)
	case "mathtt", "texttt":
		return p.parseStyledArg(fontMono)
	case "mathcal", "mathscr", "mathfrak":
		return p.parseStyledArg(fontCal)
	case "hat", "widehat", "bar", "overline", "underline", "vec", "tilde", "widetilde", "dot", "ddot", "overbrace", "underbrace":
		arg, err := p.parseArg()
		if err != nil {
			return nil, err
		}
		return p.allocNode(&mathNode{kind: nodeAccent, accent: name, base: arg})
	case "big", "Big", "bigg", "Bigg", "bigl", "bigr", "Bigl", "Bigr", "biggl", "biggr":
		d, err := p.readDelimiter()
		if err != nil {
			return nil, err
		}
		return p.allocNode(&mathNode{kind: nodeAtom, text: d, style: fontRoman})
	case "displaystyle", "textstyle", "scriptstyle", "scriptscriptstyle", "notag", "nonumber":
		return nil, nil
	}
	if sp, ok := mathSpacing[name]; ok {
		return p.allocNode(&mathNode{kind: nodeSpace, spaceEm: sp})
	}
	if op, ok := mathBigOps[name]; ok {
		return p.allocNode(&mathNode{kind: nodeOp, text: op, isBigOp: true, limits: mathLimitsOps[name]})
	}
	if mathNamedOps[name] {
		return p.allocNode(&mathNode{kind: nodeOp, text: name, limits: mathLimitsOps[name]})
	}
	if sym, ok := mathSymbols[name]; ok {
		return p.allocNode(&mathNode{kind: nodeAtom, text: sym, style: fontRoman})
	}
	return nil, fmt.Errorf("unsupported LaTeX command \\%s", name)
}

func (p *mathParser) parseSqrt() (*mathNode, error) {
	p.skipSpaces()
	var idx *mathNode
	if p.pos < len(p.src) && p.src[p.pos] == '[' {
		p.pos++
		var err error
		idx, err = p.parseSeq(func() bool { return p.pos < len(p.src) && p.src[p.pos] == ']' })
		if err != nil {
			return nil, err
		}
		if p.pos >= len(p.src) || p.src[p.pos] != ']' {
			return nil, errors.New("unclosed '[' in \\sqrt")
		}
		p.pos++
	}
	body, err := p.parseArg()
	if err != nil {
		return nil, err
	}
	return p.allocNode(&mathNode{kind: nodeSqrt, index: idx, base: body})
}

func (p *mathParser) parseLeftRight() (*mathNode, error) {
	leftDelim, err := p.readDelimiter()
	if err != nil {
		return nil, err
	}
	body, err := p.parseSeq(func() bool { return p.pos < len(p.src) && strings.HasPrefix(p.src[p.pos:], `\right`) })
	if err != nil {
		return nil, err
	}
	if p.pos >= len(p.src) || !strings.HasPrefix(p.src[p.pos:], `\right`) {
		return nil, errors.New("missing matching \\right")
	}
	p.pos += len(`\right`)
	rightDelim, err := p.readDelimiter()
	if err != nil {
		return nil, err
	}
	return p.allocNode(&mathNode{kind: nodeDelim, left: leftDelim, right: rightDelim, base: body})
}

func (p *mathParser) parseRawTextNode(st mathFontStyle) (*mathNode, error) {
	raw, err := p.readRawBraceText()
	if err != nil {
		return nil, err
	}
	return p.allocNode(&mathNode{kind: nodeAtom, text: raw, style: st, isText: true})
}

func (p *mathParser) parseStyledArg(st mathFontStyle) (*mathNode, error) {
	arg, err := p.parseArg()
	if err != nil {
		return nil, err
	}
	applyStyleRecursive(arg, st)
	return arg, nil
}

func applyStyleRecursive(n *mathNode, st mathFontStyle) {
	if n == nil {
		return
	}
	if n.kind == nodeAtom {
		n.style = st
		n.text = applyMathFontTransform(n.text, st)
	}
	for _, ch := range n.children {
		applyStyleRecursive(ch, st)
	}
	applyStyleRecursive(n.base, st)
	applyStyleRecursive(n.num, st)
	applyStyleRecursive(n.den, st)
	applyStyleRecursive(n.sub, st)
	applyStyleRecursive(n.sup, st)
}

func (p *mathParser) readRawBraceText() (string, error) {
	p.skipSpaces()
	if p.pos >= len(p.src) || p.src[p.pos] != '{' {
		return "", errors.New("expected '{' for text argument")
	}
	p.pos++
	start := p.pos
	depth := 1
	for p.pos < len(p.src) && depth > 0 {
		switch p.src[p.pos] {
		case '\\':
			if p.pos+1 < len(p.src) {
				p.pos += 2
			} else {
				p.pos = len(p.src)
			}
			continue
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				res := p.src[start:p.pos]
				p.pos++
				return res, nil
			}
		}
		p.pos++
	}
	if p.pos > len(p.src) {
		p.pos = len(p.src)
	}
	return "", errors.New("unclosed '{' in text command")
}

func (p *mathParser) readDelimiter() (string, error) {
	p.skipSpaces()
	if p.pos >= len(p.src) {
		return "", errors.New("expected delimiter")
	}
	if p.src[p.pos] == '.' {
		p.pos++
		return "", nil
	}
	if p.src[p.pos] == '\\' {
		name := p.readCommandName()
		if sym, ok := mathSymbols[name]; ok {
			return sym, nil
		}
		if name == "{" || name == "}" || name == "|" {
			return name, nil
		}
		return "", fmt.Errorf("unknown delimiter \\%s", name)
	}
	ch := p.src[p.pos]
	p.pos++
	return string(ch), nil
}

func (p *mathParser) parseEnvironment() (*mathNode, error) {
	env, err := p.readRawBraceText()
	if err != nil {
		return nil, err
	}
	env = strings.TrimSpace(env)
	switch env {
	case "matrix", "pmatrix", "bmatrix", "Bmatrix", "vmatrix", "Vmatrix", "smallmatrix", "cases", "dcases", "aligned", "align", "align*", "gather", "gather*", "array":
	default:
		return nil, fmt.Errorf("unsupported LaTeX environment %q", env)
	}
	if env == "array" {
		p.skipSpaces()
		if p.pos < len(p.src) && p.src[p.pos] == '{' {
			if _, err := p.readRawBraceText(); err != nil {
				return nil, err
			}
		}
	}
	endTag := `\end{` + env + `}`
	var rows [][]*mathNode
	var curRow []*mathNode
	for {
		cell, err := p.parseSeq(func() bool {
			return p.pos < len(p.src) && (strings.HasPrefix(p.src[p.pos:], endTag) || p.src[p.pos] == '&' || strings.HasPrefix(p.src[p.pos:], `\\`))
		})
		if err != nil {
			return nil, err
		}
		curRow = append(curRow, cell)
		p.skipSpaces()
		if p.pos < len(p.src) && strings.HasPrefix(p.src[p.pos:], endTag) {
			p.pos += len(endTag)
			rows = append(rows, curRow)
			break
		}
		if p.pos < len(p.src) && p.src[p.pos] == '&' {
			p.pos++
			continue
		}
		if p.pos < len(p.src) && strings.HasPrefix(p.src[p.pos:], `\\`) {
			p.pos += 2
			p.skipSpaces()
			if p.pos < len(p.src) && p.src[p.pos] == '[' {
				for p.pos < len(p.src) && p.src[p.pos] != ']' {
					p.pos++
				}
				if p.pos < len(p.src) {
					p.pos++
				}
			}
			rows = append(rows, curRow)
			curRow = nil
			continue
		}
		return nil, fmt.Errorf("missing %s", endTag)
	}
	mat, err := p.allocNode(&mathNode{kind: nodeMatrix, env: env, rows: rows})
	if err != nil {
		return nil, err
	}
	left, right := mathDelimiterPair(env)
	if left != "" || right != "" {
		return p.allocNode(&mathNode{kind: nodeDelim, left: left, right: right, base: mat})
	}
	return mat, nil
}
