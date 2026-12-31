// mermaid_pie.go 实现 pie 饼图离线解析与矢量 SVG 渲染。
package diagram

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

type pieSlice struct {
	label string
	value float64
}

type pieChart struct {
	title    string
	showData bool
	slices   []pieSlice
}

func parsePieChart(header string, lines []string) (*pieChart, error) {
	pc := &pieChart{showData: strings.Contains(header, "showData")}
	if idx := strings.Index(header, "title "); idx >= 0 {
		pc.title = sanitizeMermaidLabel(header[idx+6:])
	}
	for _, t := range lines {
		if strings.HasPrefix(t, "title ") {
			pc.title = sanitizeMermaidLabel(strings.TrimPrefix(t, "title "))
			continue
		}
		col := strings.LastIndexByte(t, ':')
		if col <= 0 {
			continue
		}
		lbl := sanitizeMermaidLabel(t[:col])
		val, err := strconv.ParseFloat(strings.TrimSpace(t[col+1:]), 64)
		if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || val < 0 || val > 1e15 || lbl == "" {
			continue
		}
		pc.slices = append(pc.slices, pieSlice{label: lbl, value: val})
	}
	if len(pc.slices) == 0 {
		return nil, errors.New("pie chart has no valid slices")
	}
	return pc, nil
}

func renderPieSVG(pc *pieChart, pal MermaidPalette) (string, float64, float64) {
	const r, pad = 74.0, 24.0
	titleH := 0.0
	if pc.title != "" {
		titleH = 26.0
	}
	cx, cy := pad+r, pad+titleH+r
	legendX, maxLegendW, total := cx+r+32, 110.0, 0.0
	for _, s := range pc.slices {
		if !math.IsNaN(s.value) && !math.IsInf(s.value, 0) && s.value > 0 {
			total += s.value
		}
	}
	if total <= 0 || math.IsNaN(total) || math.IsInf(total, 0) {
		total = 1
	}
	for _, s := range pc.slices {
		pct := int(math.Round(s.value / total * 100))
		maxLegendW = max(maxLegendW, estimateTextWidth(fmt.Sprintf("%s (%d%%)", s.label, pct), 12, false)+24)
	}
	totalW := legendX + maxLegendW + pad
	totalH := max(cy+r+pad, pad+titleH+float64(len(pc.slices))*24+pad)

	var sb strings.Builder
	sb.Grow(1536)
	fmt.Fprintf(&sb, `<svg xmlns="http://www.w3.org/2000/svg" width="%s" height="%s" viewBox="0 0 %s %s">`,
		fmtF(totalW), fmtF(totalH), fmtF(totalW), fmtF(totalH))
	fmt.Fprintf(&sb, `<rect x="0" y="0" width="%s" height="%s" rx="10" fill="%s"/>`, fmtF(totalW), fmtF(totalH), pal.Surface)
	if pc.title != "" {
		fmt.Fprintf(&sb, `<text x="%s" y="%s" font-family="sans-serif" font-size="14" font-weight="600" fill="%s">%s</text>`,
			fmtF(pad), fmtF(pad+14), pal.Text, escapeXML(pc.title))
	}
	ang := -math.Pi / 2
	for i, s := range pc.slices {
		sweep := (s.value / total) * 2 * math.Pi
		col := pal.Series[i%len(pal.Series)]
		if len(pc.slices) == 1 || sweep >= 2*math.Pi-0.001 {
			fmt.Fprintf(&sb, `<circle cx="%s" cy="%s" r="%s" fill="%s"/>`, fmtF(cx), fmtF(cy), fmtF(r), col)
		} else if sweep > 0 {
			x1, y1 := cx+r*math.Cos(ang), cy+r*math.Sin(ang)
			x2, y2 := cx+r*math.Cos(ang+sweep), cy+r*math.Sin(ang+sweep)
			largeArc := 0
			if sweep > math.Pi {
				largeArc = 1
			}
			fmt.Fprintf(&sb, `<path d="M %s %s L %s %s A %s %s 0 %d 1 %s %s Z" fill="%s" stroke="%s" stroke-width="1.2"/>`,
				fmtF(cx), fmtF(cy), fmtF(x1), fmtF(y1), fmtF(r), fmtF(r), largeArc, fmtF(x2), fmtF(y2), col, pal.Surface)
		}
		ang += sweep

		ly := pad + titleH + 14 + float64(i)*24
		fmt.Fprintf(&sb, `<rect x="%s" y="%s" width="10" height="10" rx="3" fill="%s"/>`, fmtF(legendX), fmtF(ly-9), col)
		pct := int(math.Round(s.value / total * 100))
		lbl := fmt.Sprintf("%s · %d%%", s.label, pct)
		if pc.showData {
			lbl = fmt.Sprintf("%s (%s, %d%%)", s.label, fmtF(s.value), pct)
		}
		fmt.Fprintf(&sb, `<text x="%s" y="%s" font-family="sans-serif" font-size="12" fill="%s">%s</text>`,
			fmtF(legendX+16), fmtF(ly), pal.Text, escapeXML(lbl))
	}
	sb.WriteString(`</svg>`)
	return sb.String(), totalW, totalH
}
