// mermaid_class_er.go 实现 classDiagram 类图与 erDiagram 实体关系图离线解析与 SVG 绘制。
package diagram

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
)

type classNode struct {
	name       string
	members    []string
	x, y, w, h float64
}

type classRel struct {
	from, to string
	label    string
	dashed   bool
}

type classDiagram struct {
	classes  []*classNode
	classMap map[string]*classNode
	rels     []classRel
}

type erDiagram struct {
	cd *classDiagram
}

func (c *classDiagram) ensureClass(name string) *classNode {
	name = sanitizeMermaidLabel(name)
	if n, ok := c.classMap[name]; ok {
		return n
	}
	n := &classNode{name: name}
	c.classMap[name] = n
	c.classes = append(c.classes, n)
	return n
}

// reClassRel 认出类与类之间的关系符号：中间是实线或虚线，两端是继承、组合、聚合或箭头。
var reClassRel = regexp.MustCompile(`(?:<\||[*<o]|\(\))?(?:--|\.\.)(?:\|>|[*>o]|\(\))?`)

// 关系符号两边各是一个类名，类名和符号之间可以夹着带引号的数量。
var (
	reClassRelFrom = regexp.MustCompile(`^([^\s"<>|*]+)\s*(?:"_*")?\s*$`)
	reClassRelTo   = regexp.MustCompile(`^\s*(?:"_*")?\s*([^\s"<>|*]+)\s*$`)
)

// parseClassRel 读入一行关系；这一行没有关系符号时 ok 为 false。认不出两端的类名时返回错误，由界面显示源码。
func (c *classDiagram) parseClassRel(line string) (ok bool, err error) {
	// 数量写在引号里，如 "0..*"，里面的点不是虚线；冒号后面是说明，里面的横线也不算。
	plain := maskQuoted(line)
	label := ""
	if colon := strings.IndexByte(plain, ':'); colon >= 0 {
		plain, label = plain[:colon], line[colon+1:]
	}
	at := reClassRel.FindStringIndex(plain)
	if at == nil {
		return false, nil
	}
	start, end := at[0], at[1]
	// 紧贴着类名的 o 是名字的一部分：Foo-->Bar 连的是 Foo 和 Bar。
	if plain[start] == 'o' && start > 0 && plain[start-1] != ' ' {
		start++
	}
	if plain[end-1] == 'o' && end < len(plain) && plain[end] != ' ' {
		end--
	}
	left, right := reClassRelFrom.FindStringSubmatchIndex(plain[:start]), reClassRelTo.FindStringSubmatchIndex(plain[end:])
	if left == nil || right == nil {
		return true, fmt.Errorf("unrecognized classDiagram relation %q", line)
	}
	from, to := c.ensureClass(line[left[2]:left[3]]).name, c.ensureClass(line[end+right[2]:end+right[3]]).name
	dashed := strings.Contains(plain[start:end], "..")
	c.rels = append(c.rels, classRel{from: from, to: to, label: sanitizeMermaidLabel(label), dashed: dashed})
	return true, nil
}

// maskQuoted 把引号里的内容换成等长的下划线，查找符号时不会误中文字。
func maskQuoted(s string) string {
	out, quoted := []byte(s), false
	for i, ch := range out {
		if ch == '"' {
			quoted = !quoted
		} else if quoted {
			out[i] = '_'
		}
	}
	return string(out)
}

func parseClassDiagram(lines []string) (*classDiagram, error) {
	cd := &classDiagram{classMap: map[string]*classNode{}}
	var cur *classNode
	for _, t := range lines {
		if cur != nil {
			if t == "}" {
				cur = nil
				continue
			}
			cur.members = append(cur.members, sanitizeMermaidLabel(t))
			continue
		}
		if strings.HasPrefix(t, "class ") {
			rest := strings.TrimSpace(strings.TrimPrefix(t, "class "))
			open := strings.HasSuffix(rest, "{")
			name := strings.TrimSpace(strings.TrimSuffix(rest, "{"))
			if name != "" {
				n := cd.ensureClass(name)
				if open {
					cur = n
				}
			}
			continue
		}
		if isRel, err := cd.parseClassRel(t); err != nil {
			return nil, err
		} else if isRel {
			continue
		}
		if name, member, found := strings.Cut(t, ":"); found {
			name, member = strings.TrimSpace(name), sanitizeMermaidLabel(member)
			if name != "" && member != "" {
				n := cd.ensureClass(name)
				n.members = append(n.members, member)
			}
		}
	}
	if cur != nil {
		return nil, errors.New("unclosed class block in classDiagram")
	}
	if len(cd.classes) == 0 {
		return nil, errors.New("classDiagram has no classes")
	}
	return cd, nil
}

func parseERDiagram(lines []string) (*erDiagram, error) {
	cd := &classDiagram{classMap: map[string]*classNode{}}
	var cur *classNode
	for _, t := range lines {
		if cur != nil {
			if t == "}" {
				cur = nil
				continue
			}
			cur.members = append(cur.members, sanitizeMermaidLabel(t))
			continue
		}
		if strings.HasSuffix(t, "{") {
			if name := strings.TrimSpace(strings.TrimSuffix(t, "{")); name != "" {
				cur = cd.ensureClass(name)
			}
			continue
		}
		if col := strings.IndexByte(t, ':'); col > 0 {
			left, lbl := strings.TrimSpace(t[:col]), sanitizeMermaidLabel(t[col+1:])
			if fields := strings.Fields(left); len(fields) >= 3 {
				from, relTok, to := fields[0], fields[1], fields[len(fields)-1]
				cd.ensureClass(from)
				cd.ensureClass(to)
				cd.rels = append(cd.rels, classRel{from: from, to: to, label: strings.TrimSpace(erCardinality(relTok) + "  " + lbl), dashed: strings.Contains(relTok, "..")})
			}
		}
	}
	if cur != nil {
		return nil, errors.New("unclosed entity block in erDiagram")
	}
	if len(cd.classes) == 0 {
		return nil, errors.New("erDiagram has no entities")
	}
	return &erDiagram{cd: cd}, nil
}

// erCardinality 把 ||--o{ 这类数量关系符号换成 1 : N，读者不用认识画图语法。
func erCardinality(op string) string {
	dash := strings.IndexAny(op, "-.")
	if dash < 0 {
		return ""
	}
	side := func(mark string) string {
		switch {
		case strings.ContainsAny(mark, "{}"):
			return "N"
		case strings.Contains(mark, "o"):
			return "0..1"
		default:
			return "1"
		}
	}
	return side(op[:dash]) + " : " + side(strings.TrimLeft(op[dash:], "-."))
}

// monoTextWidth 估算等宽字体的文字宽度：西文每字占 0.61 个字号，汉字占整格。
func monoTextWidth(s string, size float64) float64 {
	var w float64
	for _, r := range s {
		if r < 0x2e80 {
			w += 0.61
		} else {
			w++
		}
	}
	return w * size
}

// labelSpot 返回连线文字的中心：左右错开的两个框取它们之间的空档正中，文字才不会被框挡住。
func labelSpot(u, v *classNode) (x, y float64) {
	x1, y1, x2, y2 := u.x+u.w/2, u.y+u.h/2, v.x+v.w/2, v.y+v.h/2
	if x1 > x2 {
		u, v = v, u
		x1, y1, x2, y2 = x2, y2, x1, y1
	}
	if right := u.x + u.w; right < v.x {
		x = (right + v.x) / 2
		return x, y1 + (y2-y1)*(x-x1)/(x2-x1)
	}
	if y1 > y2 {
		u, v = v, u
	}
	return (x1 + x2) / 2, (u.y + u.h + v.y) / 2
}

func renderClassSVG(cd *classDiagram, pal MermaidPalette) (string, float64, float64) {
	const pad, gapY, labelSize = 28.0, 44.0, 11.0
	gapX := 36.0
	for _, rel := range cd.rels {
		gapX = max(gapX, estimateTextWidth(rel.label, labelSize, false)+24)
	}
	cols := max(1, min(3, int(math.Ceil(math.Sqrt(float64(len(cd.classes)))))))
	for _, n := range cd.classes {
		w := max(124.0, estimateTextWidth(n.name, 13.5, true)+28)
		for _, m := range n.members {
			w = max(w, monoTextWidth(m, 11.5)+20)
		}
		n.w, n.h = w, 34+float64(len(n.members))*20+8
	}
	rows := (len(cd.classes) + cols - 1) / cols
	colW, rowH := make([]float64, cols), make([]float64, rows)
	for i, n := range cd.classes {
		r, c := i/cols, i%cols
		colW[c] = max(colW[c], n.w)
		rowH[r] = max(rowH[r], n.h)
	}
	curY := pad
	for r := 0; r < rows; r++ {
		curX := pad
		for c := 0; c < cols; c++ {
			idx := r*cols + c
			if idx >= len(cd.classes) {
				break
			}
			n := cd.classes[idx]
			n.x, n.y = curX+(colW[c]-n.w)/2, curY
			curX += colW[c] + gapX
		}
		curY += rowH[r] + gapY
	}
	totalW := pad*2 + float64(cols-1)*gapX
	for _, w := range colW {
		totalW += w
	}
	totalH := curY - gapY + pad

	var sb strings.Builder
	sb.Grow(2048)
	fmt.Fprintf(&sb, `<svg xmlns="http://www.w3.org/2000/svg" width="%s" height="%s" viewBox="0 0 %s %s">`,
		fmtF(totalW), fmtF(totalH), fmtF(totalW), fmtF(totalH))
	fmt.Fprintf(&sb, `<rect x="0" y="0" width="%s" height="%s" rx="10" fill="%s"/>`, fmtF(totalW), fmtF(totalH), pal.Surface)

	for _, rel := range cd.rels {
		u, v := cd.classMap[rel.from], cd.classMap[rel.to]
		if u == nil || v == nil {
			continue
		}
		dash := ""
		if rel.dashed {
			dash = ` stroke-dasharray="5 3"`
		}
		x1, y1, x2, y2 := u.x+u.w/2, u.y+u.h/2, v.x+v.w/2, v.y+v.h/2
		fmt.Fprintf(&sb, `<line x1="%s" y1="%s" x2="%s" y2="%s" stroke="%s" stroke-width="1.3"%s/>`,
			fmtF(x1), fmtF(y1), fmtF(x2), fmtF(y2), pal.Edge, dash)
		if rel.label != "" {
			lx, ly := labelSpot(u, v)
			w := estimateTextWidth(rel.label, labelSize, false) + 8
			fmt.Fprintf(&sb, `<rect x="%s" y="%s" width="%s" height="16" fill="%s"/>`, fmtF(lx-w/2), fmtF(ly-8), fmtF(w), pal.Surface)
			fmt.Fprintf(&sb, `<text x="%s" y="%s" text-anchor="middle" font-family="sans-serif" font-size="11" fill="%s">%s</text>`,
				fmtF(lx), fmtF(ly+4), pal.Muted, escapeXML(rel.label))
		}
	}
	for i, n := range cd.classes {
		accent := pal.Series[i%len(pal.Series)]
		fmt.Fprintf(&sb, `<rect x="%s" y="%s" width="%s" height="%s" rx="7" fill="%s" stroke="%s" stroke-width="1.4"/>`,
			fmtF(n.x), fmtF(n.y), fmtF(n.w), fmtF(n.h), pal.Card, accent)
		fmt.Fprintf(&sb, `<text x="%s" y="%s" text-anchor="middle" font-family="sans-serif" font-size="13" font-weight="600" fill="%s">%s</text>`,
			fmtF(n.x+n.w/2), fmtF(n.y+21), pal.Text, escapeXML(n.name))
		fmt.Fprintf(&sb, `<line x1="%s" y1="%s" x2="%s" y2="%s" stroke="%s" stroke-width="1"/>`,
			fmtF(n.x), fmtF(n.y+30), fmtF(n.x+n.w), fmtF(n.y+30), pal.Border)
		for mi, m := range n.members {
			fmt.Fprintf(&sb, `<text x="%s" y="%s" font-family="monospace" font-size="11.5" fill="%s">%s</text>`,
				fmtF(n.x+10), fmtF(n.y+47+float64(mi)*20), pal.Muted, escapeXML(m))
		}
	}
	sb.WriteString(`</svg>`)
	return sb.String(), totalW, totalH
}
