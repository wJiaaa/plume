// chart.go 解析 PPTX 嵌入图表（charts/chart*.xml）并渲染柱状/折线/饼图静态无脚本 SVG 或数据摘要保底卡片。
package ppt

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"html"
	"math"
	"strconv"
	"strings"

	"plume/internal/infra/doctext/documents/ooxml"
)

const (
	maxPPTChartSeries     = 8
	maxPPTChartCategories = 24
)

type pptChartSeries struct {
	name   string
	values []float64
}

type pptChartModel struct {
	kind       string // "bar" | "line" | "pie" | "other"
	title      string
	categories []string
	series     []pptChartSeries
	palette    []string
}

func buildPPTChartShape(rect pptRect, env pptParseEnv, relID string) pptShape {
	return pptShape{
		kind:  "chart",
		rect:  rect,
		chart: parsePPTChartByRel(env, relID),
	}
}

func parsePPTChartByRel(env pptParseEnv, relID string) *pptChartModel {
	palette := buildChartPalette(env.theme, env.clrMap)
	model := &pptChartModel{kind: "other", palette: palette}
	if env.za == nil {
		return model
	}
	rel, ok := env.rels[relID]
	if !ok || rel.External {
		return model
	}
	chartPath := ooxml.ResolveOOXMLTarget(env.baseDir, rel.Target)
	data, err := env.za.ReadEntry(chartPath, 4*1024*1024)
	if err != nil {
		return model
	}
	parsePPTChartXML(data, model)
	return model
}

func buildChartPalette(th ooxml.ThemeColors, clrMap map[string]string) []string {
	defaults := []string{"#3B82F6", "#10B981", "#F59E0B", "#EF4444", "#8B5CF6", "#06B6D4"}
	keys := []string{"accent1", "accent2", "accent3", "accent4", "accent5", "accent6"}
	out := make([]string, len(keys))
	for i, k := range keys {
		if hex := ooxml.NormalizeHexRGB(th.Resolve(k, clrMap)); hex != "" {
			out[i] = "#" + hex
		} else {
			out[i] = defaults[i]
		}
	}
	return out
}

func parsePPTChartXML(data []byte, model *pptChartModel) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	inTitle, inTitleT := false, false
	var titleBuf strings.Builder
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			inTitle, inTitleT = stepPPTChartStart(dec, model, t.Name.Local, inTitle, inTitleT)
		case xml.EndElement:
			if t.Name.Local == "t" {
				inTitleT = false
			} else if t.Name.Local == "title" {
				inTitle = false
				if model.title == "" {
					model.title = strings.TrimSpace(titleBuf.String())
				}
			}
		case xml.CharData:
			if inTitle && inTitleT {
				titleBuf.Write(t)
			}
		}
	}
}

func stepPPTChartStart(dec *xml.Decoder, model *pptChartModel, local string, inTitle, inTitleT bool) (bool, bool) {
	switch local {
	case "title":
		return true, inTitleT
	case "t":
		if inTitle {
			return inTitle, true
		}
	case "barChart", "bar3DChart":
		model.kind = "bar"
	case "lineChart", "line3DChart", "areaChart", "area3DChart":
		model.kind = "line"
	case "pieChart", "pie3DChart", "doughnutChart":
		model.kind = "pie"
	case "ser":
		if len(model.series) < maxPPTChartSeries {
			ser, cats := parsePPTChartSeries(dec)
			if len(model.categories) == 0 && len(cats) > 0 {
				model.categories = cats
			}
			if len(ser.values) > 0 {
				model.series = append(model.series, ser)
			}
		}
	}
	return inTitle, inTitleT
}

func parsePPTChartSeries(dec *xml.Decoder) (pptChartSeries, []string) {
	var (
		ser     pptChartSeries
		cats    []string
		section string // "" | "tx" | "cat" | "val"
		inV     bool
		curBuf  strings.Builder
	)
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "tx":
				section = "tx"
			case "cat", "xVal":
				section = "cat"
			case "val", "yVal":
				section = "val"
			case "v":
				inV = true
				curBuf.Reset()
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v":
				if inV {
					applyChartSeriesToken(&ser, &cats, section, strings.TrimSpace(curBuf.String()))
					inV = false
				}
			case "tx", "cat", "xVal", "val", "yVal":
				section = ""
			case "ser":
				return ser, cats
			}
		case xml.CharData:
			if inV {
				curBuf.Write(t)
			}
		}
	}
	return ser, cats
}

func applyChartSeriesToken(ser *pptChartSeries, cats *[]string, section, val string) {
	if val == "" {
		return
	}
	switch section {
	case "tx":
		if ser.name == "" {
			ser.name = val
		}
	case "cat":
		if len(*cats) < maxPPTChartCategories {
			*cats = append(*cats, val)
		}
	case "val":
		if len(ser.values) < maxPPTChartCategories {
			if n, err := strconv.ParseFloat(val, 64); err == nil && !math.IsNaN(n) && !math.IsInf(n, 0) {
				ser.values = append(ser.values, n)
			}
		}
	}
}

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

func chartMaxValue(m *pptChartModel) float64 {
	maxVal := 0.0
	for _, ser := range m.series {
		for _, v := range ser.values {
			if math.Abs(v) > maxVal {
				maxVal = math.Abs(v)
			}
		}
	}
	if maxVal <= 0 {
		return 1
	}
	return maxVal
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

func renderBarChartSVG(m *pptChartModel) string {
	nCat := chartCategoryCount(m)
	nSer := len(m.series)
	maxVal := chartMaxValue(m)
	const left, top, plotW, plotH = 26.0, 12.0, 356.0, 134.0
	groupW := plotW / float64(nCat)
	barGap := 3.0
	barW := ooxml.ClampFloat((groupW*0.72)/float64(max(1, nSer))-barGap, 4.0, 32.0)

	var sb strings.Builder
	sb.WriteString(`<svg class="slide-chart-svg" viewBox="0 0 400 180" aria-hidden="true">`)
	fmt.Fprintf(&sb, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="#CBD5E1" stroke-width="1"/>`, left, top+plotH, left+plotW, top+plotH)
	for c := 0; c < nCat; c++ {
		gx := left + float64(c)*groupW + (groupW-float64(nSer)*(barW+barGap))/2
		for sIdx, ser := range m.series {
			if c >= len(ser.values) {
				continue
			}
			v := max(0.0, ser.values[c])
			bh := (v / maxVal) * (plotH - 6)
			bx := gx + float64(sIdx)*(barW+barGap)
			by := top + plotH - bh
			col := m.palette[sIdx%len(m.palette)]
			fmt.Fprintf(&sb, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="2" fill="%s"/>`, bx, by, barW, bh, col)
		}
		if c < len(m.categories) {
			lx := left + (float64(c)+0.5)*groupW
			fmt.Fprintf(&sb, `<text x="%.1f" y="%.1f" text-anchor="middle" font-size="9" fill="#64748B">%s</text>`, lx, top+plotH+15, html.EscapeString(truncateChartLabel(m.categories[c], 10)))
		}
	}
	sb.WriteString(`</svg>`)
	return sb.String()
}

func renderLineChartSVG(m *pptChartModel) string {
	nCat := chartCategoryCount(m)
	maxVal := chartMaxValue(m)
	const left, top, plotW, plotH = 26.0, 14.0, 356.0, 132.0
	var sb strings.Builder
	sb.WriteString(`<svg class="slide-chart-svg" viewBox="0 0 400 180" aria-hidden="true">`)
	fmt.Fprintf(&sb, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="#CBD5E1" stroke-width="1"/>`, left, top+plotH, left+plotW, top+plotH)
	for sIdx, ser := range m.series {
		col := m.palette[sIdx%len(m.palette)]
		var pts []string
		for c, v := range ser.values {
			px := left + plotW*0.5
			if nCat > 1 {
				px = left + plotW*float64(c)/float64(nCat-1)
			}
			py := top + plotH - (max(0.0, v)/maxVal)*(plotH-8)
			pts = append(pts, fmt.Sprintf("%.1f,%.1f", px, py))
		}
		if len(pts) > 1 {
			fmt.Fprintf(&sb, `<polyline fill="none" stroke="%s" stroke-width="2" points="%s"/>`, col, strings.Join(pts, " "))
		}
		for _, pt := range pts {
			parts := strings.Split(pt, ",")
			if len(parts) == 2 {
				fmt.Fprintf(&sb, `<circle cx="%s" cy="%s" r="3" fill="%s"/>`, parts[0], parts[1], col)
			}
		}
	}
	for c := 0; c < len(m.categories); c++ {
		lx := left + plotW*0.5
		if nCat > 1 {
			lx = left + plotW*float64(c)/float64(nCat-1)
		}
		fmt.Fprintf(&sb, `<text x="%.1f" y="%.1f" text-anchor="middle" font-size="9" fill="#64748B">%s</text>`, lx, top+plotH+15, html.EscapeString(truncateChartLabel(m.categories[c], 10)))
	}
	sb.WriteString(`</svg>`)
	return sb.String()
}

func renderPieChartSVG(m *pptChartModel) string {
	vals := m.series[0].values
	total := 0.0
	for _, v := range vals {
		if v > 0 {
			total += v
		}
	}
	if total <= 0 {
		return renderChartSummaryTableHTML(m)
	}
	const cx, cy, rad = 200.0, 90.0, 74.0
	var sb strings.Builder
	sb.WriteString(`<svg class="slide-chart-svg" viewBox="0 0 400 180" aria-hidden="true">`)
	angle := -math.Pi / 2
	for i, v := range vals {
		if v <= 0 {
			continue
		}
		frac := v / total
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
			if r < len(ser.values) {
				sb.WriteString(`<td>` + html.EscapeString(ooxml.FormatFloatClean(ser.values[r])) + `</td>`)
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
