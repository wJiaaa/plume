// math_layout_shapes.go 实现伸缩定界符（\left...\right）、矩阵/分段函数与上下修饰符矢量排版。
package diagram

import (
	"fmt"
	"strings"
)

func layoutMathDelim(n *mathNode, size float64, display bool) *mathBox {
	body := layoutMathNode(n.base, size, display)
	topY := -body.asc - size*0.06
	botY := body.desc + size*0.06
	h := botY - topY
	stroke := max(1.0, size*0.075)
	out := &mathBox{asc: -topY, desc: botY}
	x := 0.0
	if n.left != "" {
		dw, dPath := buildDelimiterPath(n.left, topY, botY, size, h)
		out.items = append(out.items, mathDrawItem{kind: drawPath, pathD: dPath, strokeW: stroke})
		x += dw + size*0.10
	}
	out.addShifted(body, x, 0)
	x += body.w
	if n.right != "" {
		x += size * 0.10
		dw, dPath := buildDelimiterPath(n.right, topY, botY, size, h)
		out.items = append(out.items, mathDrawItem{kind: drawPath, pathD: translateSVGPath(dPath, x, 0), strokeW: stroke})
		x += dw
	}
	out.w = x
	return out
}

func buildDelimiterPath(delim string, topY, botY, size, h float64) (float64, string) {
	w := min(max(size*0.36, h*0.14), size*0.68)
	midY := (topY + botY) / 2
	switch delim {
	case "(":
		return w, fmt.Sprintf("M %s %s Q %s %s %s %s", fmtF(w), fmtF(topY), fmtF(0), fmtF(midY), fmtF(w), fmtF(botY))
	case ")":
		return w, fmt.Sprintf("M %s %s Q %s %s %s %s", fmtF(0), fmtF(topY), fmtF(w), fmtF(midY), fmtF(0), fmtF(botY))
	case "[":
		return w, fmt.Sprintf("M %s %s L %s %s L %s %s L %s %s", fmtF(w), fmtF(topY), fmtF(0), fmtF(topY), fmtF(0), fmtF(botY), fmtF(w), fmtF(botY))
	case "]":
		return w, fmt.Sprintf("M %s %s L %s %s L %s %s L %s %s", fmtF(0), fmtF(topY), fmtF(w), fmtF(topY), fmtF(w), fmtF(botY), fmtF(0), fmtF(botY))
	case "{":
		cw, xm := w*1.15, w*1.15*0.52
		return cw, fmt.Sprintf("M %s %s Q %s %s %s %s L %s %s Q %s %s %s %s Q %s %s %s %s L %s %s Q %s %s %s %s",
			fmtF(cw), fmtF(topY), fmtF(xm), fmtF(topY), fmtF(xm), fmtF(topY+h*0.16),
			fmtF(xm), fmtF(midY-h*0.08), fmtF(xm), fmtF(midY), fmtF(0), fmtF(midY),
			fmtF(xm), fmtF(midY), fmtF(xm), fmtF(midY+h*0.08),
			fmtF(xm), fmtF(botY-h*0.16), fmtF(xm), fmtF(botY), fmtF(cw), fmtF(botY))
	case "}":
		cw, xm := w*1.15, w*1.15*0.48
		return cw, fmt.Sprintf("M %s %s Q %s %s %s %s L %s %s Q %s %s %s %s Q %s %s %s %s L %s %s Q %s %s %s %s",
			fmtF(0), fmtF(topY), fmtF(xm), fmtF(topY), fmtF(xm), fmtF(topY+h*0.16),
			fmtF(xm), fmtF(midY-h*0.08), fmtF(xm), fmtF(midY), fmtF(cw), fmtF(midY),
			fmtF(xm), fmtF(midY), fmtF(xm), fmtF(midY+h*0.08),
			fmtF(xm), fmtF(botY-h*0.16), fmtF(xm), fmtF(botY), fmtF(0), fmtF(botY))
	case "|", "vert":
		bw := max(3.0, size*0.22)
		return bw, fmt.Sprintf("M %s %s L %s %s", fmtF(bw/2), fmtF(topY), fmtF(bw/2), fmtF(botY))
	case "‖", "Vert":
		bw := max(6.0, size*0.36)
		return bw, fmt.Sprintf("M %s %s L %s %s M %s %s L %s %s", fmtF(bw*0.28), fmtF(topY), fmtF(bw*0.28), fmtF(botY), fmtF(bw*0.72), fmtF(topY), fmtF(bw*0.72), fmtF(botY))
	case "⟨":
		return w, fmt.Sprintf("M %s %s L %s %s L %s %s", fmtF(w), fmtF(topY), fmtF(0), fmtF(midY), fmtF(w), fmtF(botY))
	case "⟩":
		return w, fmt.Sprintf("M %s %s L %s %s L %s %s", fmtF(0), fmtF(topY), fmtF(w), fmtF(midY), fmtF(0), fmtF(botY))
	default:
		bw := max(3.0, size*0.24)
		return bw, fmt.Sprintf("M %s %s L %s %s", fmtF(bw/2), fmtF(topY), fmtF(bw/2), fmtF(botY))
	}
}

func layoutMathMatrix(n *mathNode, size float64, display bool) *mathBox {
	if len(n.rows) == 0 {
		return &mathBox{asc: size * 0.7, desc: size * 0.2}
	}
	cellSize := size * 0.92
	if !display {
		cellSize = size * 0.80
	}
	numCols := 0
	for _, r := range n.rows {
		numCols = max(numCols, len(r))
	}
	grid := make([][]*mathBox, len(n.rows))
	colW := make([]float64, numCols)
	rowAsc := make([]float64, len(n.rows))
	rowDesc := make([]float64, len(n.rows))
	for ri, r := range n.rows {
		grid[ri] = make([]*mathBox, numCols)
		rowAsc[ri], rowDesc[ri] = cellSize*0.78, cellSize*0.28
		for ci := 0; ci < numCols; ci++ {
			cb := &mathBox{}
			if ci < len(r) {
				cb = layoutMathNode(r[ci], cellSize, false)
			}
			grid[ri][ci] = cb
			colW[ci] = max(colW[ci], cb.w)
			rowAsc[ri] = max(rowAsc[ri], cb.asc)
			rowDesc[ri] = max(rowDesc[ri], cb.desc)
		}
	}
	colGap, rowGap := size*0.75, size*0.34
	totalW := max(0.0, float64(numCols-1)*colGap)
	for _, w := range colW {
		totalW += w
	}
	totalH := max(0.0, float64(len(n.rows)-1)*rowGap)
	for ri := range n.rows {
		totalH += rowAsc[ri] + rowDesc[ri]
	}
	axis := size * 0.28
	out := &mathBox{w: totalW, asc: totalH/2 + axis, desc: max(size*0.24, totalH/2-axis)}
	curY := -totalH/2 - axis
	leftAlign := n.env == "cases" || n.env == "dcases" || n.env == "aligned" || n.env == "align" || n.env == "align*"
	for ri := range n.rows {
		baseY, curX := curY+rowAsc[ri], 0.0
		for ci := 0; ci < numCols; ci++ {
			cb := grid[ri][ci]
			cellX := curX + (colW[ci]-cb.w)/2
			if leftAlign {
				cellX = curX
			}
			out.addShifted(cb, cellX, baseY)
			curX += colW[ci] + colGap
		}
		curY += rowAsc[ri] + rowDesc[ri] + rowGap
	}
	return out
}

func layoutMathAccent(n *mathNode, size float64, display bool) *mathBox {
	body := layoutMathNode(n.base, size, display)
	stroke, gap := max(0.9, size*0.065), max(1.6, size*0.14)
	out := &mathBox{w: body.w, asc: body.asc, desc: body.desc}
	out.addShifted(body, 0, 0)
	switch n.accent {
	case "bar", "overline":
		y := -(body.asc + gap)
		out.items = append(out.items, mathDrawItem{kind: drawLine, y: y, x2: body.w, y2: y, strokeW: stroke})
		out.asc = body.asc + gap + stroke
	case "underline":
		y := body.desc + gap
		out.items = append(out.items, mathDrawItem{kind: drawLine, y: y, x2: body.w, y2: y, strokeW: stroke})
		out.desc = body.desc + gap + stroke
	case "hat", "widehat":
		y, h := -(body.asc + gap), max(2.5, size*0.20)
		d := fmt.Sprintf("M %s %s L %s %s L %s %s", fmtF(body.w*0.12), fmtF(y), fmtF(body.w*0.5), fmtF(y-h), fmtF(body.w*0.88), fmtF(y))
		out.items = append(out.items, mathDrawItem{kind: drawPath, pathD: d, strokeW: stroke})
		out.asc = body.asc + gap + h + stroke
	case "vec":
		y, aw := -(body.asc + gap + size*0.08), max(2.2, size*0.16)
		d := fmt.Sprintf("M 0 %s L %s %s M %s %s L %s %s L %s %s",
			fmtF(y), fmtF(body.w), fmtF(y), fmtF(body.w-aw), fmtF(y-aw*0.65), fmtF(body.w), fmtF(y), fmtF(body.w-aw), fmtF(y+aw*0.65))
		out.items = append(out.items, mathDrawItem{kind: drawPath, pathD: d, strokeW: stroke})
		out.asc = body.asc + gap + size*0.22
	case "tilde", "widetilde":
		y, amp := -(body.asc + gap + size*0.06), max(1.6, size*0.12)
		d := fmt.Sprintf("M 0 %s Q %s %s %s %s Q %s %s %s %s",
			fmtF(y), fmtF(body.w*0.25), fmtF(y-amp), fmtF(body.w*0.5), fmtF(y), fmtF(body.w*0.75), fmtF(y+amp), fmtF(body.w), fmtF(y))
		out.items = append(out.items, mathDrawItem{kind: drawPath, pathD: d, strokeW: stroke})
		out.asc = body.asc + gap + amp + stroke
	case "dot", "ddot":
		y, txt := -(body.asc + gap + size*0.05), "˙"
		if n.accent == "ddot" {
			txt = "¨"
		}
		out.items = append(out.items, mathDrawItem{kind: drawText, x: body.w * 0.25, y: y + size*0.35, text: txt, fontSize: size * 0.85, fontFamily: "serif"})
		out.asc = body.asc + gap + size*0.20
	case "overbrace":
		y, h := -(body.asc + gap), max(3.5, size*0.24)
		d := fmt.Sprintf("M 0 %s Q %s %s %s %s Q %s %s %s %s", fmtF(y), fmtF(body.w*0.25), fmtF(y-h), fmtF(body.w*0.5), fmtF(y-h), fmtF(body.w*0.75), fmtF(y-h), fmtF(body.w), fmtF(y))
		out.items = append(out.items, mathDrawItem{kind: drawPath, pathD: d, strokeW: stroke})
		out.asc = body.asc + gap + h + stroke
	case "underbrace":
		y, h := body.desc+gap, max(3.5, size*0.24)
		d := fmt.Sprintf("M 0 %s Q %s %s %s %s Q %s %s %s %s", fmtF(y), fmtF(body.w*0.25), fmtF(y+h), fmtF(body.w*0.5), fmtF(y+h), fmtF(body.w*0.75), fmtF(y+h), fmtF(body.w), fmtF(y))
		out.items = append(out.items, mathDrawItem{kind: drawPath, pathD: d, strokeW: stroke})
		out.desc = body.desc + gap + h + stroke
	}
	return out
}

// translateSVGPath 将只含绝对 M/L/Q 命令的简单 SVG 路径平移 (dx, dy)。
func translateSVGPath(d string, dx, dy float64) string {
	fields := strings.Fields(d)
	var b strings.Builder
	b.Grow(len(d) + 16)
	coordIdx := 0
	for i, f := range fields {
		if i > 0 {
			b.WriteByte(' ')
		}
		if len(f) == 1 && (f[0] == 'M' || f[0] == 'L' || f[0] == 'Q') {
			b.WriteString(f)
			coordIdx = 0
			continue
		}
		var v float64
		if _, err := fmt.Sscanf(f, "%f", &v); err == nil {
			if coordIdx%2 == 0 {
				v += dx
			} else {
				v += dy
			}
			coordIdx++
			b.WriteString(fmtF(v))
		} else {
			b.WriteString(f)
		}
	}
	return b.String()
}
