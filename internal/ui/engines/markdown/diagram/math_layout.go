// math_layout.go 实现基于 TeX 盒子模型的基础排版（行、原子、大算子、分数、根号、上下标）及 SVG 输出入口。
package diagram

import (
	"fmt"
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
)

type svgDrawKind uint8

const (
	drawText svgDrawKind = iota
	drawLine
	drawPath
)

type mathDrawItem struct {
	kind       svgDrawKind
	x, y       float64
	x2, y2     float64
	strokeW    float64
	text       string
	fontSize   float64
	fontFamily string
	italic     bool
	bold       bool
	pathD      string
}

type mathBox struct {
	w, asc, desc float64
	items        []mathDrawItem
}

func (b *mathBox) addShifted(child *mathBox, dx, dy float64) {
	if child == nil {
		return
	}
	for _, it := range child.items {
		it.x += dx
		it.y += dy
		if it.kind == drawLine {
			it.x2 += dx
			it.y2 += dy
		}
		if it.kind == drawPath && (dx != 0 || dy != 0) {
			it.pathD = translateSVGPath(it.pathD, dx, dy)
		}
		b.items = append(b.items, it)
	}
}

// RenderMath 离线将 LaTeX 数学表达式排版为纯净 SVG 与基线信息；
// 启用 400 条 LRU 缓存（含解析失败负缓存），不安全命令或无效语法返回错误供调用方安静退回原文。
func RenderMath(tex string, display bool, fontSize float32) (MathResult, error) {
	bucket := mathRoundBucket(fontSize)
	mode := "I"
	if display {
		mode = "D"
	}
	cacheKey := fmt.Sprintf("%s:%.1f:%s", mode, bucket, tex)
	if val, err, hit := defaultMathCache.Get(cacheKey); hit {
		return val, err
	}
	if ext := currentExternalRenderer(); ext != nil {
		if res, handled, err := ext.RenderMath(tex, display, bucket); handled {
			defaultMathCache.Put(cacheKey, res, err)
			return res, err
		}
	}
	res, err := renderMathBuiltin(tex, display, bucket)
	defaultMathCache.Put(cacheKey, res, err)
	return res, err
}

func renderMathBuiltin(tex string, display bool, fontSize float32) (MathResult, error) {
	ast, err := parseMathAST(tex)
	if err != nil {
		return MathResult{}, err
	}
	box := layoutMathNode(ast, float64(fontSize), display)
	padX, padY := float64(fontSize)*0.14, float64(fontSize)*0.12
	if display {
		padX, padY = float64(fontSize)*0.45, float64(fontSize)*0.35
	}
	w := max(float64(fontSize)*0.5, box.w+padX*2)
	asc, desc := box.asc+padY, box.desc+padY
	h := max(float64(fontSize)*0.9, asc+desc)

	var sb strings.Builder
	sb.Grow(512 + len(box.items)*96)
	fmt.Fprintf(&sb, `<svg xmlns="http://www.w3.org/2000/svg" width="%s" height="%s" viewBox="0 0 %s %s">`,
		fmtF(w), fmtF(h), fmtF(w), fmtF(h))
	for _, it := range box.items {
		switch it.kind {
		case drawText:
			fmt.Fprintf(&sb, `<text x="%s" y="%s" font-family="%s" font-size="%s"`,
				fmtF(padX+it.x), fmtF(asc+it.y), escapeXML(it.fontFamily), fmtF(it.fontSize))
			if it.italic {
				sb.WriteString(` font-style="italic"`)
			}
			if it.bold {
				sb.WriteString(` font-weight="700"`)
			}
			fmt.Fprintf(&sb, ` fill="currentColor">%s</text>`, escapeXML(it.text))
		case drawLine:
			fmt.Fprintf(&sb, `<line x1="%s" y1="%s" x2="%s" y2="%s" stroke="currentColor" stroke-width="%s" stroke-linecap="round"/>`,
				fmtF(padX+it.x), fmtF(asc+it.y), fmtF(padX+it.x2), fmtF(asc+it.y2), fmtF(it.strokeW))
		case drawPath:
			d := translateSVGPath(it.pathD, padX, asc)
			fmt.Fprintf(&sb, `<path d="%s" fill="none" stroke="currentColor" stroke-width="%s" stroke-linecap="round" stroke-linejoin="round"/>`,
				d, fmtF(it.strokeW))
		}
	}
	sb.WriteString(`</svg>`)

	raw := sb.String()
	parsed, err := ui.ParseSVG([]byte(raw))
	if err != nil {
		return MathResult{}, fmt.Errorf("parse math svg: %w", err)
	}
	return MathResult{
		SVG: parsed, RawSVG: raw, Width: float32(w), Height: float32(h),
		Ascent: float32(asc), Descent: float32(desc), Display: display, FontSize: fontSize,
	}, nil
}

func layoutMathNode(n *mathNode, size float64, display bool) *mathBox {
	if n == nil {
		return &mathBox{asc: size * 0.72, desc: size * 0.22}
	}
	switch n.kind {
	case nodeRow:
		return layoutMathRow(n, size, display)
	case nodeAtom:
		return layoutMathAtom(n, size)
	case nodeOp:
		return layoutMathOp(n, size, display)
	case nodeSpace:
		return &mathBox{w: max(0.0, n.spaceEm*size), asc: size * 0.5}
	case nodeFrac:
		return layoutMathFrac(n, size, display)
	case nodeSqrt:
		return layoutMathSqrt(n, size, display)
	case nodeScripts:
		return layoutMathScripts(n, size, display)
	case nodeDelim:
		return layoutMathDelim(n, size, display)
	case nodeMatrix:
		return layoutMathMatrix(n, size, display)
	case nodeAccent:
		return layoutMathAccent(n, size, display)
	default:
		return &mathBox{}
	}
}

func layoutMathRow(n *mathNode, size float64, display bool) *mathBox {
	out := &mathBox{asc: size * 0.72, desc: size * 0.22}
	x := 0.0
	for i, ch := range n.children {
		cb := layoutMathNode(ch, size, display)
		var lead, trail float64
		if ch.kind == nodeAtom {
			if mathRelationSet[ch.text] {
				lead, trail = size*0.24, size*0.24
			} else if mathBinarySet[ch.text] && i > 0 {
				lead, trail = size*0.18, size*0.18
			} else if ch.text == "," || ch.text == ";" {
				trail = size * 0.14
			}
		} else if ch.kind == nodeOp {
			if i > 0 {
				lead = size * 0.12
			}
			trail = size * 0.16
		}
		x += lead
		out.addShifted(cb, x, 0)
		x += cb.w + trail
		out.asc = max(out.asc, cb.asc)
		out.desc = max(out.desc, cb.desc)
	}
	out.w = x
	return out
}

func mathFontForStyle(st mathFontStyle, isText bool) (family string, italic, bold bool) {
	if isText {
		return "sans-serif", st == fontItalic, st == fontBold
	}
	switch st {
	case fontBold:
		return "serif", false, true
	case fontItalic, fontCal:
		return "serif", true, false
	case fontSans:
		return "sans-serif", false, false
	case fontMono:
		return "monospace", false, false
	default:
		return "serif", false, false
	}
}

func layoutMathAtom(n *mathNode, size float64) *mathBox {
	if n.text == "" {
		return &mathBox{asc: size * 0.7, desc: size * 0.2}
	}
	fam, italic, bold := mathFontForStyle(n.style, n.isText)
	w := estimateTextWidth(n.text, size, bold)
	if italic {
		w += size * 0.05
	}
	return &mathBox{
		w: w, asc: size * 0.78, desc: size * 0.24,
		items: []mathDrawItem{{kind: drawText, text: n.text, fontSize: size, fontFamily: fam, italic: italic, bold: bold}},
	}
}

func layoutMathOp(n *mathNode, size float64, display bool) *mathBox {
	opSize := size
	if n.isBigOp {
		if display {
			opSize = size * 1.65
		} else {
			opSize = size * 1.25
		}
	}
	w := estimateTextWidth(n.text, opSize, false)
	asc, desc, dy := opSize*0.72, opSize*0.28, 0.0
	if n.isBigOp {
		axis := size * 0.28
		halfH := opSize * 0.50
		asc, desc, dy = halfH+axis, max(0.0, halfH-axis), (opSize*0.26)-axis
	}
	return &mathBox{
		w: w, asc: asc, desc: desc,
		items: []mathDrawItem{{kind: drawText, y: dy, text: n.text, fontSize: opSize, fontFamily: "serif"}},
	}
}

func layoutMathFrac(n *mathNode, size float64, display bool) *mathBox {
	childSize := size * 0.80
	if display {
		childSize = size * 0.90
	}
	numBox := layoutMathNode(n.num, childSize, false)
	denBox := layoutMathNode(n.den, childSize, false)
	w := max(numBox.w, denBox.w) + size*0.28
	axis, gap, ruleW := size*0.28, max(2.0, size*0.16), max(0.9, size*0.065)
	out := &mathBox{
		w:    w + size*0.12,
		asc:  axis + gap + numBox.desc + numBox.asc,
		desc: max(size*0.24, gap+denBox.asc+denBox.desc-axis),
	}
	offX := size * 0.06
	out.addShifted(numBox, offX+(w-numBox.w)/2, -(axis + gap + numBox.desc))
	out.addShifted(denBox, offX+(w-denBox.w)/2, -axis+gap+denBox.asc)
	if n.text != "binom" {
		out.items = append(out.items, mathDrawItem{kind: drawLine, x: offX, y: -axis, x2: offX + w, y2: -axis, strokeW: ruleW})
	}
	return out
}

func layoutMathSqrt(n *mathNode, size float64, display bool) *mathBox {
	body := layoutMathNode(n.base, size, display)
	stroke, padTop, hookW := max(1.0, size*0.07), max(2.2, size*0.16), max(7.0, size*0.58)
	var idxBox *mathBox
	idxOffset := 0.0
	if n.index != nil {
		idxBox = layoutMathNode(n.index, size*0.58, false)
		idxOffset = max(0.0, idxBox.w-hookW*0.35)
	}
	topY, botY := -(body.asc + padTop), body.desc*0.85
	midY := (topY + botY) * 0.45
	x0, x1, x2, x3, xEnd := idxOffset, idxOffset+hookW*0.22, idxOffset+hookW*0.52, idxOffset+hookW, idxOffset+hookW+body.w+size*0.12
	pathD := fmt.Sprintf("M %s %s L %s %s L %s %s L %s %s L %s %s",
		fmtF(x0), fmtF(midY), fmtF(x1), fmtF(midY-size*0.04), fmtF(x2), fmtF(botY), fmtF(x3), fmtF(topY), fmtF(xEnd), fmtF(topY))
	out := &mathBox{
		w: xEnd + size*0.08, asc: body.asc + padTop + stroke, desc: max(body.desc, botY+stroke),
		items: []mathDrawItem{{kind: drawPath, pathD: pathD, strokeW: stroke}},
	}
	if idxBox != nil {
		idxY := midY - size*0.16 - idxBox.desc
		out.addShifted(idxBox, 0, idxY)
		out.asc = max(out.asc, -idxY+idxBox.asc)
	}
	out.addShifted(body, x3+size*0.06, 0)
	return out
}

func layoutMathScripts(n *mathNode, size float64, display bool) *mathBox {
	base := layoutMathNode(n.base, size, display)
	scriptSize := max(7.5, size*0.66)
	var subBox, supBox *mathBox
	if n.sub != nil {
		subBox = layoutMathNode(n.sub, scriptSize, false)
	}
	if n.sup != nil {
		supBox = layoutMathNode(n.sup, scriptSize, false)
	}
	if n.limits && (display || (n.base != nil && n.base.kind == nodeOp && !n.base.isBigOp)) {
		w := base.w
		if subBox != nil {
			w = max(w, subBox.w)
		}
		if supBox != nil {
			w = max(w, supBox.w)
		}
		gap := max(1.8, size*0.14)
		out := &mathBox{w: w, asc: base.asc, desc: base.desc}
		out.addShifted(base, (w-base.w)/2, 0)
		if supBox != nil {
			out.addShifted(supBox, (w-supBox.w)/2, -(base.asc + gap + supBox.desc))
			out.asc = base.asc + gap + supBox.desc + supBox.asc
		}
		if subBox != nil {
			out.addShifted(subBox, (w-subBox.w)/2, base.desc+gap+subBox.asc)
			out.desc = base.desc + gap + subBox.asc + subBox.desc
		}
		return out
	}
	out := &mathBox{asc: base.asc, desc: base.desc}
	out.addShifted(base, 0, 0)
	sx, maxW := base.w+size*0.04, 0.0
	if supBox != nil {
		supDy := -max(size*0.38, base.asc-supBox.asc*0.45)
		out.addShifted(supBox, sx, supDy)
		out.asc = max(out.asc, -supDy+supBox.asc)
		maxW = max(maxW, supBox.w)
	}
	if subBox != nil {
		subDy := max(size*0.26, base.desc+subBox.asc*0.30)
		out.addShifted(subBox, sx, subDy)
		out.desc = max(out.desc, subDy+subBox.desc)
		maxW = max(maxW, subBox.w)
	}
	out.w = sx + maxW
	return out
}

func mathRoundBucket(size float32) float32 {
	if size <= 0 {
		return 14
	}
	return float32(math.Round(float64(size)*2) / 2)
}
