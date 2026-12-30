// mermaid_seq.go 实现 sequenceDiagram 时序图解析与矢量 SVG 渲染（参与者、消息箭头、Note 与 alt/loop 块）。
package diagram

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

type seqParticipant struct {
	id    string
	label string
	actor bool
	x     float64
	w     float64
}

type seqItemKind uint8

const (
	seqMsg seqItemKind = iota
	seqNote
	seqBlockStart
	seqBlockElse
	seqBlockEnd
)

type seqItem struct {
	kind    seqItemKind
	from    string
	to      string
	label   string
	dashed  bool
	notePos string // "left" | "right" | "over"
	blockOp string // "alt" | "opt" | "loop" | "par" | "critical"
}

type seqDiagram struct {
	participants []*seqParticipant
	partMap      map[string]*seqParticipant
	items        []seqItem
}

func (d *seqDiagram) ensureParticipant(id, label string, actor bool) *seqParticipant {
	if p, ok := d.partMap[id]; ok {
		if label != "" && p.label == p.id {
			p.label = label
		}
		return p
	}
	if label == "" {
		label = id
	}
	p := &seqParticipant{id: id, label: label, actor: actor}
	d.partMap[id] = p
	d.participants = append(d.participants, p)
	return p
}

var seqArrows = []struct {
	tok    string
	dashed bool
}{
	{"-->>", true},
	{"->>", false},
	{"--x", true},
	{"-x", false},
	{"--)", true},
	{"-)", false},
	{"-->", true},
	{"->", false},
}

func parseSequenceDiagram(lines []string) (*seqDiagram, error) {
	d := &seqDiagram{partMap: map[string]*seqParticipant{}}
	blockDepth := 0

	for _, t := range lines {
		if t == "autonumber" || strings.HasPrefix(t, "activate ") || strings.HasPrefix(t, "deactivate ") {
			continue
		}
		if strings.HasPrefix(t, "participant ") || strings.HasPrefix(t, "actor ") {
			actor := strings.HasPrefix(t, "actor ")
			rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(t, "participant "), "actor "))
			if parts := strings.Split(rest, " as "); len(parts) == 2 {
				d.ensureParticipant(strings.TrimSpace(parts[0]), sanitizeMermaidLabel(parts[1]), actor)
			} else if rest != "" {
				d.ensureParticipant(rest, sanitizeMermaidLabel(rest), actor)
			}
			continue
		}
		if strings.HasPrefix(strings.ToLower(t), "note ") {
			if it, ok := parseSeqNote(d, t); ok {
				d.items = append(d.items, it)
			}
			continue
		}
		fields := strings.Fields(t)
		if len(fields) > 0 {
			switch fields[0] {
			case "alt", "opt", "loop", "par", "critical":
				blockDepth++
				d.items = append(d.items, seqItem{
					kind:    seqBlockStart,
					blockOp: fields[0],
					label:   sanitizeMermaidLabel(strings.TrimSpace(strings.TrimPrefix(t, fields[0]))),
				})
				continue
			case "else", "and":
				d.items = append(d.items, seqItem{
					kind:    seqBlockElse,
					blockOp: fields[0],
					label:   sanitizeMermaidLabel(strings.TrimSpace(strings.TrimPrefix(t, fields[0]))),
				})
				continue
			case "end":
				if blockDepth <= 0 {
					return nil, errors.New("unexpected 'end' in sequenceDiagram")
				}
				blockDepth--
				d.items = append(d.items, seqItem{kind: seqBlockEnd})
				continue
			}
		}
		if it, ok := parseSeqMessage(d, t); ok {
			d.items = append(d.items, it)
		}
	}
	if blockDepth != 0 {
		return nil, errors.New("unclosed block in sequenceDiagram")
	}
	if len(d.participants) == 0 {
		return nil, errors.New("sequenceDiagram has no participants")
	}
	return d, nil
}

func parseSeqNote(d *seqDiagram, line string) (seqItem, bool) {
	colIdx := strings.IndexByte(line, ':')
	if colIdx < 0 {
		return seqItem{}, false
	}
	head := strings.TrimSpace(line[:colIdx])
	text := sanitizeMermaidLabel(line[colIdx+1:])
	low := strings.ToLower(head)
	pos := "over"
	target := ""
	switch {
	case strings.HasPrefix(low, "note right of "):
		pos = "right"
		target = strings.TrimSpace(head[len("note right of "):])
	case strings.HasPrefix(low, "note left of "):
		pos = "left"
		target = strings.TrimSpace(head[len("note left of "):])
	case strings.HasPrefix(low, "note over "):
		pos = "over"
		target = strings.TrimSpace(head[len("note over "):])
	default:
		return seqItem{}, false
	}
	parts := strings.Split(target, ",")
	from := strings.TrimSpace(parts[0])
	to := from
	if len(parts) > 1 {
		to = strings.TrimSpace(parts[len(parts)-1])
	}
	if from == "" {
		return seqItem{}, false
	}
	d.ensureParticipant(from, "", false)
	d.ensureParticipant(to, "", false)
	return seqItem{kind: seqNote, from: from, to: to, notePos: pos, label: text}, true
}

func parseSeqMessage(d *seqDiagram, line string) (seqItem, bool) {
	for _, a := range seqArrows {
		idx := strings.Index(line, a.tok)
		if idx <= 0 {
			continue
		}
		from := strings.TrimSpace(line[:idx])
		rest := strings.TrimSpace(line[idx+len(a.tok):])
		rest = strings.TrimPrefix(rest, "+")
		rest = strings.TrimPrefix(rest, "-")
		to, lbl := rest, ""
		if colIdx := strings.IndexByte(rest, ':'); colIdx >= 0 {
			to = strings.TrimSpace(rest[:colIdx])
			lbl = sanitizeMermaidLabel(rest[colIdx+1:])
		}
		if from == "" || to == "" {
			return seqItem{}, false
		}
		d.ensureParticipant(from, "", false)
		d.ensureParticipant(to, "", false)
		return seqItem{kind: seqMsg, from: from, to: to, label: lbl, dashed: a.dashed}, true
	}
	return seqItem{}, false
}

func renderSequenceSVG(d *seqDiagram, pal MermaidPalette) (string, float64, float64) {
	const pad, headerH, minColGap, rowH = 28.0, 36.0, 44.0, 44.0
	curX := pad
	for _, p := range d.participants {
		p.w = max(92.0, estimateTextWidth(p.label, 13, true)+28)
		p.x = curX + p.w/2
		curX += p.w + minColGap
	}
	totalW := max(260.0, curX-minColGap+pad)

	// 预先分配每条语句的纵坐标并收集组合框范围
	type blockBox struct {
		op    string
		label string
		topY  float64
		botY  float64
		elses []struct {
			y     float64
			label string
		}
	}
	var blocks []*blockBox
	var stack []*blockBox
	itemY := make([]float64, len(d.items))
	curY := pad + headerH + 26
	for i, it := range d.items {
		switch it.kind {
		case seqBlockStart:
			bb := &blockBox{op: it.blockOp, label: it.label, topY: curY - 12}
			blocks = append(blocks, bb)
			stack = append(stack, bb)
			curY += 26
		case seqBlockElse:
			if len(stack) > 0 {
				top := stack[len(stack)-1]
				top.elses = append(top.elses, struct {
					y     float64
					label string
				}{y: curY - 6, label: it.label})
			}
			curY += 22
		case seqBlockEnd:
			if len(stack) > 0 {
				top := stack[len(stack)-1]
				top.botY = curY + 4
				stack = stack[:len(stack)-1]
			}
			curY += 16
		case seqNote:
			itemY[i] = curY
			curY += 40
		case seqMsg:
			itemY[i] = curY
			if it.from == it.to {
				curY += 52
			} else {
				curY += rowH
			}
		}
	}
	footerY := curY + 14
	totalH := footerY + headerH + pad

	var sb strings.Builder
	sb.Grow(2048)
	fmt.Fprintf(&sb, `<svg xmlns="http://www.w3.org/2000/svg" width="%s" height="%s" viewBox="0 0 %s %s">`,
		fmtF(totalW), fmtF(totalH), fmtF(totalW), fmtF(totalH))
	fmt.Fprintf(&sb, `<rect x="0" y="0" width="%s" height="%s" rx="10" fill="%s"/>`,
		fmtF(totalW), fmtF(totalH), pal.Surface)

	// 生命线
	for _, p := range d.participants {
		fmt.Fprintf(&sb, `<line x1="%s" y1="%s" x2="%s" y2="%s" stroke="%s" stroke-width="1.2" stroke-dasharray="4 4"/>`,
			fmtF(p.x), fmtF(pad+headerH), fmtF(p.x), fmtF(footerY), pal.Border)
	}

	// alt/loop 组合框
	for idx, bb := range blocks {
		if bb.botY <= bb.topY {
			continue
		}
		col := pal.Series[idx%len(pal.Series)]
		bx, bw := pad-10, totalW-2*(pad-10)
		fmt.Fprintf(&sb, `<rect x="%s" y="%s" width="%s" height="%s" rx="6" fill="%s" stroke="%s" stroke-width="1.2"/>`,
			fmtF(bx), fmtF(bb.topY), fmtF(bw), fmtF(bb.botY-bb.topY), pal.Subtle, col)
		tagW := max(40.0, estimateTextWidth(bb.op, 11, true)+16)
		fmt.Fprintf(&sb, `<rect x="%s" y="%s" width="%s" height="19" rx="4" fill="%s"/>`,
			fmtF(bx), fmtF(bb.topY), fmtF(tagW), col)
		fmt.Fprintf(&sb, `<text x="%s" y="%s" text-anchor="middle" font-family="sans-serif" font-size="11" font-weight="600" fill="%s">%s</text>`,
			fmtF(bx+tagW/2), fmtF(bb.topY+13.5), pal.Surface, escapeXML(bb.op))
		if bb.label != "" {
			fmt.Fprintf(&sb, `<text x="%s" y="%s" font-family="sans-serif" font-size="11.5" fill="%s">[%s]</text>`,
				fmtF(bx+tagW+8), fmtF(bb.topY+13.5), pal.Muted, escapeXML(bb.label))
		}
		for _, el := range bb.elses {
			fmt.Fprintf(&sb, `<line x1="%s" y1="%s" x2="%s" y2="%s" stroke="%s" stroke-width="1" stroke-dasharray="4 3"/>`,
				fmtF(bx), fmtF(el.y), fmtF(bx+bw), fmtF(el.y), col)
			if el.label != "" {
				fmt.Fprintf(&sb, `<text x="%s" y="%s" font-family="sans-serif" font-size="11" fill="%s">[%s]</text>`,
					fmtF(bx+10), fmtF(el.y+14), pal.Muted, escapeXML(el.label))
			}
		}
	}

	// 消息箭头与 Note
	for i, it := range d.items {
		y := itemY[i]
		switch it.kind {
		case seqMsg:
			fp, tp := d.partMap[it.from], d.partMap[it.to]
			if fp == nil || tp == nil {
				continue
			}
			dash := ""
			if it.dashed {
				dash = ` stroke-dasharray="5 3"`
			}
			if fp.id == tp.id {
				// 自调用回环
				loopW, loopH := 36.0, 22.0
				fmt.Fprintf(&sb, `<path d="M %s %s L %s %s L %s %s L %s %s" fill="none" stroke="%s" stroke-width="1.4"%s/>`,
					fmtF(fp.x), fmtF(y), fmtF(fp.x+loopW), fmtF(y), fmtF(fp.x+loopW), fmtF(y+loopH), fmtF(fp.x), fmtF(y+loopH), pal.Edge, dash)
				drawArrowHeadSVG(&sb, fp.x+loopW, y+loopH, fp.x, y+loopH, true, pal.Edge)
				if it.label != "" {
					fmt.Fprintf(&sb, `<text x="%s" y="%s" font-family="sans-serif" font-size="12" fill="%s">%s</text>`,
						fmtF(fp.x+loopW+6), fmtF(y+loopH/2+4), pal.Text, escapeXML(it.label))
				}
			} else {
				fmt.Fprintf(&sb, `<line x1="%s" y1="%s" x2="%s" y2="%s" stroke="%s" stroke-width="1.4"%s/>`,
					fmtF(fp.x), fmtF(y), fmtF(tp.x), fmtF(y), pal.Edge, dash)
				drawArrowHeadSVG(&sb, fp.x, y, tp.x, y, true, pal.Edge)
				if it.label != "" {
					fmt.Fprintf(&sb, `<text x="%s" y="%s" text-anchor="middle" font-family="sans-serif" font-size="12" fill="%s">%s</text>`,
						fmtF((fp.x+tp.x)/2), fmtF(y-7), pal.Text, escapeXML(it.label))
				}
			}
		case seqNote:
			fp, tp := d.partMap[it.from], d.partMap[it.to]
			if fp == nil || tp == nil {
				continue
			}
			nw := max(88.0, estimateTextWidth(it.label, 11.5, false)+20)
			cx := (fp.x + tp.x) / 2
			if it.notePos == "right" {
				cx = fp.x + nw/2 + 12
			} else if it.notePos == "left" {
				cx = fp.x - nw/2 - 12
			}
			nx := max(10.0, min(totalW-nw-10, cx-nw/2))
			fmt.Fprintf(&sb, `<rect x="%s" y="%s" width="%s" height="26" rx="5" fill="%s" stroke="%s" stroke-width="1.1"/>`,
				fmtF(nx), fmtF(y-13), fmtF(nw), pal.Card, pal.Series[3])
			fmt.Fprintf(&sb, `<text x="%s" y="%s" text-anchor="middle" font-family="sans-serif" font-size="11.5" fill="%s">%s</text>`,
				fmtF(nx+nw/2), fmtF(y+4), pal.Text, escapeXML(it.label))
		}
	}

	// 顶部与底部参与者卡片
	for idx, p := range d.participants {
		accent := pal.Series[idx%len(pal.Series)]
		for _, boxY := range []float64{pad, footerY} {
			fmt.Fprintf(&sb, `<rect x="%s" y="%s" width="%s" height="%s" rx="7" fill="%s" stroke="%s" stroke-width="1.4"/>`,
				fmtF(p.x-p.w/2), fmtF(boxY), fmtF(p.w), fmtF(headerH), pal.Card, accent)
			fmt.Fprintf(&sb, `<text x="%s" y="%s" text-anchor="middle" font-family="sans-serif" font-size="13" font-weight="600" fill="%s">%s</text>`,
				fmtF(p.x), fmtF(boxY+headerH/2+4.5), pal.Text, escapeXML(p.label))
		}
	}

	sb.WriteString(`</svg>`)
	return sb.String(), totalW, totalH
}

func drawArrowHeadSVG(sb *strings.Builder, x1, y1, x2, y2 float64, horiz bool, col string) {
	dx, dy := x2-x1, y2-y1
	if !horiz {
		dx = 0
	} else {
		dy = 0
	}
	if dx == 0 && dy == 0 {
		dy = 1
	}
	ang := math.Atan2(dy, dx)
	const sz = 7.5
	a1, a2 := ang+math.Pi*0.82, ang-math.Pi*0.82
	fmt.Fprintf(sb, `<polygon points="%s,%s %s,%s %s,%s" fill="%s"/>`,
		fmtF(x2), fmtF(y2), fmtF(x2+sz*math.Cos(a1)), fmtF(y2+sz*math.Sin(a1)), fmtF(x2+sz*math.Cos(a2)), fmtF(y2+sz*math.Sin(a2)), col)
}
