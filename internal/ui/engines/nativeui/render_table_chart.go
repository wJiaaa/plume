// render_table_chart.go 实现 Table（复用 molecules/table）与 Chart（复用 mygo/ui/chart，覆盖 bar/line/area/pie）。
package nativeui

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"

	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/theme"
)

type tableColDef struct {
	Key     string
	Title   string
	Align   table.ColumnAlign
	Numeric bool
}

func extractTableColumns(raw any) []tableColDef {
	items := toSlice(raw)
	if len(items) == 0 {
		return nil
	}
	cols := make([]tableColDef, 0, len(items))
	for _, it := range items {
		switch v := it.(type) {
		case string:
			cols = append(cols, tableColDef{Key: v, Title: v})
		case map[string]any:
			key := propString(v, "key", "field", "name", "label", "title")
			title := propString(v, "label", "title", "header", "key", "field")
			if key == "" && title == "" {
				continue
			}
			if key == "" {
				key = title
			}
			if title == "" {
				title = key
			}
			align := table.AlignLeft
			switch strings.ToLower(propString(v, "align")) {
			case "center":
				align = table.AlignCenter
			case "right":
				align = table.AlignRight
			}
			num := propBool(v, "numeric", "number")
			if num && propString(v, "align") == "" {
				align = table.AlignRight
			}
			cols = append(cols, tableColDef{Key: key, Title: title, Align: align, Numeric: num})
		}
	}
	return cols
}

func inferColumnsFromRows(rows []any) []tableColDef {
	if len(rows) == 0 {
		return nil
	}
	if m, ok := rows[0].(map[string]any); ok {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make([]tableColDef, 0, len(keys))
		for _, k := range keys {
			out = append(out, tableColDef{Key: k, Title: k})
		}
		return out
	}
	if arr, ok := rows[0].([]any); ok {
		out := make([]tableColDef, 0, len(arr))
		for i := range arr {
			k := fmt.Sprintf("Col %d", i+1)
			out = append(out, tableColDef{Key: k, Title: k})
		}
		return out
	}
	return nil
}

func extractCellText(row any, key string, colIdx int) string {
	switch r := row.(type) {
	case map[string]any:
		return formatAny(r[key])
	case []any:
		if colIdx >= 0 && colIdx < len(r) {
			return formatAny(r[colIdx])
		}
	}
	return ""
}

func (r *renderCtx) renderTable(n *ResolvedNode) {
	pal := r.reader()
	inkCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })
	rows := toSlice(n.Props["rows"])
	cols := extractTableColumns(n.Props["columns"])
	if len(cols) == 0 {
		cols = inferColumnsFromRows(rows)
	}
	if len(cols) == 0 {
		return
	}
	specCols := make([]table.TableColumn, len(cols))
	for i, col := range cols {
		isNum := col.Numeric
		if !isNum && len(rows) > 0 {
			if _, err := strconv.ParseFloat(strings.TrimSpace(extractCellText(rows[0], col.Key, i)), 64); err == nil {
				isNum = true
			}
		}
		align := col.Align
		if isNum && align == table.AlignLeft {
			align = table.AlignRight
		}
		specCols[i] = table.TableColumn{Title: col.Title, Align: align, Numeric: isNum, Grow: 1}
	}
	key := r.nextKey("table")
	table.Table(table.TableSpec{
		Key:       key,
		Label:     propString(n.Props, "title", "label"),
		Columns:   specCols,
		RowCount:  func() int { return len(rows) },
		EmptyText: r.labels.EmptyTable,
		Compact:   propBool(n.Props, "compact"),
		Reduced:   r.opts.ReducedMotion,
		RenderCell: func(rowIdx, colIdx int) {
			txt := extractCellText(rows[rowIdx], cols[colIdx].Key, colIdx)
			ui.Text(txt).Style(s.FontSize(theme.FontSmall), s.TextColor(inkCol), s.SingleLine(true)).Selectable()
		},
	})
}

func extractSeriesKeys(raw any) []string {
	if raw == nil {
		return nil
	}
	switch v := raw.(type) {
	case string:
		var out []string
		for _, part := range strings.Split(v, ",") {
			if t := strings.TrimSpace(part); t != "" {
				out = append(out, t)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(v))
		for _, it := range v {
			if txt := strings.TrimSpace(formatAny(it)); txt != "" {
				out = append(out, txt)
			}
		}
		return out
	}
	return nil
}

func chartSeriesColors(p theme.Palette) [6]s.Color {
	mix := theme.Lerp(0.08, 0.14, p.DarkMix)
	return [6]s.Color{
		p.Accent,
		p.Ok,
		p.Violet,
		p.Warning,
		p.Danger,
		p.Accent.MixOklab(p.Ok, 0.5+mix*0.2),
	}
}

func chartSeriesColorOf(pal ui.Reader[theme.Palette], idx int) func() s.Color {
	return theme.ColorOf(pal, func(cur theme.Palette) s.Color {
		cols := chartSeriesColors(cur)
		return cols[idx%len(cols)]
	})
}

func (r *renderCtx) renderChart(n *ResolvedNode) {
	pal := r.reader()
	kind := strings.ToLower(propString(n.Props, "kind", "type"))
	if kind == "" {
		kind = "bar"
	}
	data := toSlice(n.Props["data"])
	if len(data) == 0 {
		return
	}
	xKey := propString(n.Props, "x")
	if xKey == "" {
		xKey = "x"
	}
	yKeys := extractSeriesKeys(n.Props["y"])
	if len(yKeys) == 0 {
		yKeys = []string{"y"}
	}
	unit := propString(n.Props, "unit")
	title := propString(n.Props, "title")
	height := float32(propFloat(n.Props, 196, "height"))
	if !(height >= 120 && height <= 420) {
		height = 196
	}

	xLabels := make([]string, len(data))
	seriesVals := make([][]float64, len(yKeys))
	for si := range yKeys {
		seriesVals[si] = make([]float64, len(data))
	}
	minVal, maxVal := 0.0, 0.0
	for i, item := range data {
		xLabels[i] = extractCellText(item, xKey, 0)
		for si, yk := range yKeys {
			v := toFloat(extractCellRaw(item, yk, si+1))
			if math.IsNaN(v) || math.IsInf(v, 0) {
				v = 0
			}
			seriesVals[si][i] = v
			minVal = min(minVal, v)
			maxVal = max(maxVal, v)
		}
	}
	if maxVal == minVal || math.IsNaN(minVal) || math.IsInf(minVal, 0) || math.IsNaN(maxVal) || math.IsInf(maxVal, 0) {
		minVal, maxVal = 0, 1
	}

	key := r.nextKey("chart")
	card := ui.Column().Key(key).Style(
		s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16), s.Gap(theme.Space8),
		s.BorderWidth(1),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RCard), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
		}),
	)
	card.Children(func() {
		if title != "" || len(yKeys) > 1 {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Wrap(true), s.Gap(theme.Space8)).Children(func() {
				if title != "" {
					ui.Text(title).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })))
				}
				if len(yKeys) > 1 {
					mutedCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
					ui.Row().Style(s.Gap(theme.Space10), s.Wrap(true)).Children(func() {
						for si, yk := range yKeys {
							ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4)).Children(func() {
								ui.Box().Style(s.Width(8), s.Height(8), s.Radius(2), s.Background(chartSeriesColorOf(pal, si)))
								ui.Text(yk).Style(s.FontSize(theme.FontCaption), s.TextColor(mutedCol), s.SingleLine(true))
							})
						}
					})
				}
			})
		}
		if kind == "pie" {
			renderPieChartNative(pal, key, xLabels, seriesVals[0], unit, height)
			return
		}
		renderCartesianChartNative(pal, key, kind, xLabels, yKeys, seriesVals, minVal, maxVal, unit, height)
	})
}

func extractCellRaw(row any, key string, colIdx int) any {
	switch r := row.(type) {
	case map[string]any:
		return r[key]
	case []any:
		if colIdx >= 0 && colIdx < len(r) {
			return r[colIdx]
		}
	}
	return nil
}

func renderCartesianChartNative(
	pal ui.Reader[theme.Palette],
	key, kind string,
	xLabels, yKeys []string,
	seriesVals [][]float64,
	minVal, maxVal float64,
	unit string,
	height float32,
) {
	xScale := chart.NewBand(xLabels...).Padding(0.25, 0.1)
	yScale := chart.NewLinear(min(minVal, 0), maxVal).Nice(4)
	if unit != "" {
		yScale.Format = func(v float64) string { return formatAny(math.Round(v*100)/100) + unit }
	}
	xTicks := xScale.Ticks()
	if len(xTicks) > 8 {
		step := (len(xTicks) + 6) / 7
		filtered := make([]chart.Tick, 0, 8)
		for i := 0; i < len(xTicks); i += step {
			filtered = append(filtered, xTicks[i])
		}
		xTicks = filtered
	}
	yTicks := yScale.Ticks(4)
	faintCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkFaint })
	axes := chart.Axes{
		Left:   yTicks,
		Bottom: xTicks,
		Gap:    theme.Space8,
		Label: func(_ chart.Side, t chart.Tick) {
			ui.Text(t.Label).Style(s.FontSize(theme.FontMicro), s.FontFeatures("tnum"), s.TextColor(faintCol), s.NoWrap(true))
		},
	}
	chart.Plot(axes, func(area ui.Element) {
		theme.RepaintOn(area, pal)
		area.Draw(func(painter *ui.Painter, rect ui.Rect) {
			cur := pal.Peek()
			colors := chartSeriesColors(cur)
			for _, tk := range yTicks {
				yy := chart.Y(rect, tk.At)
				painter.Line(rect.X, yy, rect.X+rect.W, yy, 1, cur.LineSoft)
			}
			if kind == "line" || kind == "area" {
				xs := make([]float32, len(xLabels))
				for i := range xLabels {
					xs[i] = xScale.At(i)
				}
				for si, vals := range seriesVals {
					ys := make([]float32, len(vals))
					for i, v := range vals {
						ys[i] = yScale.At(v)
					}
					col := colors[si%len(colors)]
					if kind == "area" {
						painter.FillPath(chart.Area(rect, xs, nil, ys, chart.CurveMonotone), col.Alpha(theme.Lerp(0.18, 0.24, cur.DarkMix)))
					}
					painter.StrokePath(chart.Line(rect, xs, ys, chart.CurveMonotone), 2, col)
				}
			}
		})
		if kind == "bar" {
			nSeries := float32(len(seriesVals))
			for i := range xLabels {
				band := xScale.Band(i)
				subW := (band.Hi - band.Lo) / max(1, nSeries)
				for si, vals := range seriesVals {
					sp := chart.Span{Lo: band.Lo + float32(si)*subW, Hi: band.Lo + float32(si+1)*subW - 0.004}
					if sp.Hi <= sp.Lo {
						sp.Hi = sp.Lo + subW
					}
					tip := fmt.Sprintf("%s · %s: %s%s", xLabels[i], yKeys[si], formatAny(vals[i]), unit)
					chart.Rect(sp, yScale.Span(0, vals[i])).Style(s.Background(chartSeriesColorOf(pal, si)), s.Radius(3)).Tooltip(tip)
				}
			}
		}
	}).Key(key+"-plot").Style(s.Width(s.Fill), s.Height(height))
}

func renderPieChartNative(pal ui.Reader[theme.Palette], key string, labels []string, values []float64, unit string, height float32) {
	safeVals := make([]float64, len(values))
	total := 0.0
	for i, v := range values {
		if !math.IsNaN(v) && !math.IsInf(v, 0) && v > 0 {
			safeVals[i] = v
			total += v
		}
	}
	slices := chart.Pie(safeVals, 0.025)
	if total <= 0 || math.IsNaN(total) || math.IsInf(total, 0) {
		total = 1
	}
	ringDim := min(height, 180)
	inkCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })
	mutedCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	ui.Row().Key(key+"-pie").Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space20), s.Wrap(true)).Children(func() {
		pie := ui.Box().Style(s.Width(ringDim), s.Height(ringDim), s.NoShrink(true))
		theme.RepaintOn(pie, pal)
		pie.Draw(func(painter *ui.Painter, rect ui.Rect) {
			colors := chartSeriesColors(pal.Peek())
			cx, cy := rect.X+rect.W/2, rect.Y+rect.H/2
			outer := min(rect.W, rect.H) * 0.46
			inner := outer * 0.45
			for i, sl := range slices {
				painter.FillPath(chart.Sector(cx, cy, inner, outer, sl), colors[i%len(colors)])
			}
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(120), s.Gap(theme.Space6)).Children(func() {
			for i, lbl := range labels {
				pct := int(math.Round(max(0.0, safeVals[i]) / total * 100))
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
					ui.Box().Style(s.Width(9), s.Height(9), s.Radius(2), s.Background(chartSeriesColorOf(pal, i)), s.NoShrink(true))
					ui.Text(lbl).Style(s.FontSize(theme.FontSmall), s.TextColor(inkCol), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
					ui.Text(fmt.Sprintf("%s%s (%d%%)", formatAny(safeVals[i]), unit, pct)).Style(
						s.FontSize(theme.FontCaption), s.FontFeatures("tnum"), s.TextColor(mutedCol), s.SingleLine(true),
					)
				})
			}
		})
	})
}
