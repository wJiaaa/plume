// chart_render.go 把图表画成静态无脚本 SVG：柱状、条形、折线、饼图；认不出的类型给数据摘要或占位提示。
package ppt

import (
	"fmt"
	"html"
	"math"
	"strings"

	"plume/internal/infra/doctext/documents/ooxml"
)

func renderPPTChartHTML(deck *pptDeckContext, sh pptShape) string {
	m := sh.chart
	if m == nil || len(m.series) == 0 {
		msg := "图表暂不支持完整预览，请用默认应用查看"
		if m != nil && m.title != "" {
			msg = "图表「" + m.title + "」暂不支持预览，请用默认应用查看"
		}
		if !sh.rect.valid {
			return `<div class="slide-placeholder">` + html.EscapeString(msg) + `</div>`
		}
		return `<div class="slide-el slide-placeholder" style="` + pptBoxPositionCSS(deck, sh.rect) + `">` + html.EscapeString(msg) + `</div>`
	}

	var inner strings.Builder
	if m.title != "" {
		inner.WriteString(`<div class="slide-chart-title">` + html.EscapeString(m.title) + `</div>`)
	}
	switch m.kind {
	case "bar":
		inner.WriteString(renderBarChartSVG(m))
	case "line":
		inner.WriteString(renderLineChartSVG(m))
	case "pie":
		inner.WriteString(renderPieChartSVG(m))
	default:
		inner.WriteString(renderChartSummaryTableHTML(m))
	}
	if m.kind == "bar" || m.kind == "line" || m.kind == "pie" {
		inner.WriteString(renderChartLegendHTML(m))
	}
	if !sh.rect.valid {
		return `<div class="slide-flow-block slide-chart">` + inner.String() + `</div>`
	}
	return `<div class="slide-el slide-chart" style="` + pptBoxPositionCSS(deck, sh.rect) + `">` + inner.String() + `</div>`
}

func chartCategoryCount(m *pptChartModel) int {
	n := len(m.categories)
	for _, ser := range m.series {
		if len(ser.values) > n {
			n = len(ser.values)
		}
	}
	return max(1, n)
}

// chartSpan 是一个数据点占的数值区间：并排时从 0 到值，堆叠时接在前面的系列后面。
type chartSpan struct {
	from, to float64
	ok       bool
}

// chartSpans 按「系列、类别」返回各点的数值区间。柱子的正负两边各自往外堆，折线直接累加。
func chartSpans(m *pptChartModel, nCat int) [][]chartSpan {
	spans := make([][]chartSpan, len(m.series))
	for i := range spans {
		spans[i] = make([]chartSpan, nCat)
	}
	for c := range nCat {
		total := 0.0
		for _, ser := range m.series {
			v, _ := ser.value(c)
			total += math.Abs(v)
		}
		up, down := 0.0, 0.0
		for i, ser := range m.series {
			v, ok := ser.value(c)
			if !ok {
				continue
			}
			if m.grouping == "percentStacked" && total > 0 {
				v = v / total * 100
			}
			base := &up
			if v < 0 && m.kind == "bar" {
				base = &down
			}
			if m.grouping == "" {
				spans[i][c] = chartSpan{to: v, ok: true}
				continue
			}
			spans[i][c] = chartSpan{from: *base, to: *base + v, ok: true}
			*base += v
		}
	}
	return spans
}

// chartScale 把数值换算到坐标轴上的比例：0 是最小值一端，1 是最大值一端；零线一定在轴上。
type chartScale struct{ low, high float64 }

func newChartScale(spans [][]chartSpan) chartScale {
	var s chartScale
	for _, row := range spans {
		for _, span := range row {
			if span.ok {
				s.low, s.high = min(s.low, span.from, span.to), max(s.high, span.from, span.to)
			}
		}
	}
	if s.high <= s.low {
		s.high = s.low + 1
	}
	return s
}

func (s chartScale) at(v float64) float64 { return (v - s.low) / (s.high - s.low) }

// barLane 返回第 idx 个系列的柱子在类别槽位里的起点和厚度；堆叠时各系列共用一条。
func barLane(m *pptChartModel, idx int, slot, minSize, maxSize float64) (offset, size float64) {
	if m.grouping != "" {
		size = ooxml.ClampFloat(slot*0.6, minSize, maxSize)
		return (slot - size) / 2, size
	}
	const gap = 3.0
	n := float64(len(m.series))
	size = ooxml.ClampFloat(slot*0.72/n-gap, minSize, maxSize)
	return (slot-n*(size+gap))/2 + float64(idx)*(size+gap), size
}

const chartSVGOpen = `<svg class="slide-chart-svg" viewBox="0 0 400 180" aria-hidden="true">`

func writeChartAxis(sb *strings.Builder, x1, y1, x2, y2 float64) {
	fmt.Fprintf(sb, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="#CBD5E1" stroke-width="1"/>`, x1, y1, x2, y2)
}

func writeChartBar(sb *strings.Builder, m *pptChartModel, series int, x, y, w, h float64) {
	corner := ""
	if m.grouping == "" {
		corner = ` rx="2"` // 堆叠的各段要贴紧，不能带圆角
	}
	fmt.Fprintf(sb, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f"%s fill="%s"/>`, x, y, w, h, corner, m.palette[series%len(m.palette)])
}

func writeChartLabel(sb *strings.Builder, x, y float64, anchor, text string, maxRunes int) {
	if text == "" {
		return
	}
	fmt.Fprintf(sb, `<text x="%.1f" y="%.1f" text-anchor="%s" font-size="9" fill="#64748B">%s</text>`,
		x, y, anchor, html.EscapeString(truncateChartLabel(text, maxRunes)))
}

func renderBarChartSVG(m *pptChartModel) string {
	nCat := chartCategoryCount(m)
	spans := chartSpans(m, nCat)
	scale := newChartScale(spans)
	if m.horizontal {
		return renderHorizontalBarSVG(m, nCat, spans, scale)
	}
	const left, top, plotW, plotH = 26.0, 18.0, 356.0, 128.0
	slot := plotW / float64(nCat)
	y := func(v float64) float64 { return top + plotH*(1-scale.at(v)) }

	var sb strings.Builder
	sb.WriteString(chartSVGOpen)
	for c := range nCat {
		x := left + float64(c)*slot
		for i := range m.series {
			span := spans[i][c]
			if !span.ok {
				continue
			}
			offset, size := barLane(m, i, slot, 4, 32)
			y1, y2 := y(max(span.from, span.to)), y(min(span.from, span.to))
			writeChartBar(&sb, m, i, x+offset, y1, size, y2-y1)
		}
		if c < len(m.categories) {
			writeChartLabel(&sb, x+slot/2, top+plotH+15, "middle", m.categories[c], 10)
		}
	}
	writeChartAxis(&sb, left, y(0), left+plotW, y(0))
	sb.WriteString(`</svg>`)
	return sb.String()
}

func renderHorizontalBarSVG(m *pptChartModel, nCat int, spans [][]chartSpan, scale chartScale) string {
	const left, top, plotW, plotH = 72.0, 8.0, 314.0, 164.0
	slot := plotH / float64(nCat)
	x := func(v float64) float64 { return left + plotW*scale.at(v) }

	var sb strings.Builder
	sb.WriteString(chartSVGOpen)
	for c := range nCat {
		start := top + float64(c)*slot
		if !m.topDown {
			start = top + plotH - float64(c+1)*slot
		}
		for i := range m.series {
			span := spans[i][c]
			if !span.ok {
				continue
			}
			offset, size := barLane(m, i, slot, 2, 26)
			if !m.topDown {
				offset = slot - offset - size
			}
			x1, x2 := x(min(span.from, span.to)), x(max(span.from, span.to))
			writeChartBar(&sb, m, i, x1, start+offset, x2-x1, size)
		}
		if c < len(m.categories) {
			writeChartLabel(&sb, left-6, start+slot/2+3, "end", m.categories[c], 7)
		}
	}
	writeChartAxis(&sb, x(0), top, x(0), top+plotH)
	sb.WriteString(`</svg>`)
	return sb.String()
}

func renderLineChartSVG(m *pptChartModel) string {
	nCat := chartCategoryCount(m)
	spans := chartSpans(m, nCat)
	scale := newChartScale(spans)
	const left, top, plotW, plotH = 26.0, 18.0, 356.0, 128.0
	x := func(c int) float64 {
		if nCat <= 1 {
			return left + plotW/2
		}
		return left + plotW*float64(c)/float64(nCat-1)
	}
	y := func(v float64) float64 { return top + plotH*(1-scale.at(v)) }

	var sb strings.Builder
	sb.WriteString(chartSVGOpen)
	writeChartAxis(&sb, left, y(0), left+plotW, y(0))
	for i := range m.series {
		color := m.palette[i%len(m.palette)]
		var run []string
		// 缺了点就断开，不把前后两点连起来冒充有数据。
		flush := func() {
			if len(run) > 1 {
				fmt.Fprintf(&sb, `<polyline fill="none" stroke="%s" stroke-width="2" points="%s"/>`, color, strings.Join(run, " "))
			}
			run = nil
		}
		for c, span := range spans[i] {
			if !span.ok {
				flush()
				continue
			}
			px, py := x(c), y(span.to)
			run = append(run, fmt.Sprintf("%.1f,%.1f", px, py))
			fmt.Fprintf(&sb, `<circle cx="%.1f" cy="%.1f" r="3" fill="%s"/>`, px, py, color)
		}
		flush()
	}
	for c, label := range m.categories {
		writeChartLabel(&sb, x(c), top+plotH+15, "middle", label, 10)
	}
	sb.WriteString(`</svg>`)
	return sb.String()
}

func renderPieChartSVG(m *pptChartModel) string {
	nCat := chartCategoryCount(m)
	total := 0.0
	for i := range nCat {
		v, _ := m.series[0].value(i)
		total += math.Abs(v) // 和 PowerPoint 一样，负数按绝对值占一块
	}
	if total <= 0 {
		return renderChartSummaryTableHTML(m)
	}
	const cx, cy, rad = 200.0, 90.0, 74.0
	var sb strings.Builder
	sb.WriteString(`<svg class="slide-chart-svg" viewBox="0 0 400 180" aria-hidden="true">`)
	angle := -math.Pi / 2
	for i := range nCat {
		v, _ := m.series[0].value(i)
		if v == 0 {
			continue
		}
		frac := math.Abs(v) / total
		col := m.palette[i%len(m.palette)]
		if frac >= 0.999 {
			fmt.Fprintf(&sb, `<circle cx="%.1f" cy="%.1f" r="%.1f" fill="%s"/>`, cx, cy, rad, col)
			break
		}
		next := angle + frac*2*math.Pi
		x1, y1 := cx+rad*math.Cos(angle), cy+rad*math.Sin(angle)
		x2, y2 := cx+rad*math.Cos(next), cy+rad*math.Sin(next)
		largeArc := 0
		if frac > 0.5 {
			largeArc = 1
		}
		fmt.Fprintf(&sb, `<path d="M%.1f,%.1f L%.1f,%.1f A%.1f,%.1f 0 %d,1 %.1f,%.1f Z" fill="%s"/>`, cx, cy, x1, y1, rad, rad, largeArc, x2, y2, col)
		angle = next
	}
	sb.WriteString(`</svg>`)
	return sb.String()
}

func renderChartLegendHTML(m *pptChartModel) string {
	var sb strings.Builder
	sb.WriteString(`<div class="slide-chart-legend">`)
	if m.kind == "pie" {
		for i := range m.series[0].values {
			if _, ok := m.series[0].value(i); !ok {
				continue
			}
			label := fmt.Sprintf("项 %d", i+1)
			if i < len(m.categories) && m.categories[i] != "" {
				label = m.categories[i]
			}
			col := m.palette[i%len(m.palette)]
			sb.WriteString(`<span class="slide-chart-lg-item"><span class="slide-chart-dot" style="background:` + col + `"></span>` + html.EscapeString(truncateChartLabel(label, 14)) + `</span>`)
		}
	} else {
		for i, ser := range m.series {
			label := ser.name
			if label == "" {
				label = fmt.Sprintf("系列 %d", i+1)
			}
			col := m.palette[i%len(m.palette)]
			sb.WriteString(`<span class="slide-chart-lg-item"><span class="slide-chart-dot" style="background:` + col + `"></span>` + html.EscapeString(truncateChartLabel(label, 14)) + `</span>`)
		}
	}
	sb.WriteString(`</div>`)
	return sb.String()
}

func renderChartSummaryTableHTML(m *pptChartModel) string {
	var sb strings.Builder
	sb.WriteString(`<table class="slide-tbl"><thead><tr><th>类别</th>`)
	for i, ser := range m.series {
		name := ser.name
		if name == "" {
			name = fmt.Sprintf("系列 %d", i+1)
		}
		sb.WriteString(`<th>` + html.EscapeString(name) + `</th>`)
	}
	sb.WriteString(`</tr></thead><tbody>`)
	limit := min(6, chartCategoryCount(m))
	for r := 0; r < limit; r++ {
		cat := fmt.Sprintf("#%d", r+1)
		if r < len(m.categories) && m.categories[r] != "" {
			cat = m.categories[r]
		}
		sb.WriteString(`<tr><td>` + html.EscapeString(cat) + `</td>`)
		for _, ser := range m.series {
			if v, ok := ser.value(r); ok {
				sb.WriteString(`<td>` + html.EscapeString(ooxml.FormatFloatClean(v)) + `</td>`)
			} else {
				sb.WriteString(`<td></td>`)
			}
		}
		sb.WriteString(`</tr>`)
	}
	sb.WriteString(`</tbody></table>`)
	return sb.String()
}

func truncateChartLabel(s string, maxRunes int) string {
	runes := []rune(strings.TrimSpace(s))
	if len(runes) <= maxRunes {
		return string(runes)
	}
	return string(runes[:maxRunes-1]) + "…"
}
