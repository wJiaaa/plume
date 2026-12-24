// render_table_chart.go 实现 Table（复用 molecules/table）与 Chart 入口编排（数据归一化、卡片壳与图例）。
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
	readNode := r.nodeReader(n)
	key := r.nodeKey(n, "table")
	wrap := ui.Box().Key(key + "-wrap").Style(s.Width(s.Fill))
	r.applyEnter(wrap, n)
	wrap.Children(func() {
		ui.DynamicOn(readNode, func(cur *ResolvedNode) {
			r.renderTableInner(cur, key)
		})
	})
}

func (r *renderCtx) renderTableInner(n *ResolvedNode, key string) {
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
	if r.inCard {
		r.renderBorderlessTable(n, key, cols, specCols, rows)
		return
	}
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

func chartSeriesColors(p theme.Palette) [8]s.Color {
	return theme.ChartColors(p)
}

func chartSeriesColorOf(pal ui.Reader[theme.Palette], idx int) func() s.Color {
	return theme.ColorOf(pal, func(cur theme.Palette) s.Color {
		cols := chartSeriesColors(cur)
		return cols[idx%len(cols)]
	})
}

type chartSeriesData struct {
	xLabels    []string
	yKeys      []string
	seriesVals [][]float64
	minVal     float64
	maxVal     float64
}

func normalizeChartData(props map[string]any) chartSeriesData {
	data := toSlice(props["data"])
	xKey := propString(props, "x")
	if xKey == "" {
		xKey = "x"
	}
	yKeys := extractSeriesKeys(props["y"])
	if len(yKeys) == 0 {
		yKeys = []string{"y"}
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
	if len(data) == 0 || maxVal == minVal || math.IsNaN(minVal) || math.IsInf(minVal, 0) || math.IsNaN(maxVal) || math.IsInf(maxVal, 0) {
		minVal, maxVal = 0, 1
	}
	return chartSeriesData{
		xLabels:    xLabels,
		yKeys:      yKeys,
		seriesVals: seriesVals,
		minVal:     minVal,
		maxVal:     maxVal,
	}
}

func chartStateKey(props map[string]any, fallbackPath string) string {
	if name := propString(props, "name", "id"); name != "" {
		return name
	}
	return fallbackPath
}

func resolveChartSelectedIndex(n int, stateKey string, selected map[string]int) int {
	if n <= 0 {
		return -1
	}
	if selected != nil {
		if idx, ok := selected[stateKey]; ok {
			return max(0, min(n-1, idx))
		}
	}
	return n - 1
}

// buildChartRef 为命名图表构造只读表达式对象（index/label/value/values），默认指向最后一点。
func buildChartRef(props map[string]any, path string, selected map[string]int) map[string]any {
	cd := normalizeChartData(props)
	n := len(cd.xLabels)
	values := make([]any, n)
	if len(cd.seriesVals) > 0 {
		for i, v := range cd.seriesVals[0] {
			values[i] = v
		}
	}
	if n == 0 {
		return map[string]any{"index": float64(0), "label": "", "value": float64(0), "values": values}
	}
	idx := resolveChartSelectedIndex(n, chartStateKey(props, path), selected)
	val := 0.0
	if len(cd.seriesVals) > 0 && idx < len(cd.seriesVals[0]) {
		val = cd.seriesVals[0][idx]
	}
	return map[string]any{
		"index":  float64(idx),
		"label":  cd.xLabels[idx],
		"value":  val,
		"values": values,
	}
}

type chartRenderModel struct {
	kind     string
	title    string
	unit     string
	height   float32
	stateKey string
	data     chartSeriesData
	xScale   chart.Band
	yScale   chart.Linear
	xTicks   []chart.Tick
	yTicks   []chart.Tick
	scaleKey string
	legKey   string
}

func buildChartRenderModel(n *ResolvedNode) *chartRenderModel {
	kind := strings.ToLower(propString(n.Props, "kind", "type"))
	if kind == "" {
		kind = "bar"
	}
	cd := normalizeChartData(n.Props)
	unit := propString(n.Props, "unit")
	title := propString(n.Props, "title")
	height := float32(propFloat(n.Props, 196, "height"))
	if !(height >= 120 && height <= 420) {
		height = 196
	}
	m := &chartRenderModel{
		kind:     kind,
		title:    title,
		unit:     unit,
		height:   height,
		stateKey: chartStateKey(n.Props, n.Path),
		data:     cd,
	}
	if len(cd.xLabels) == 0 {
		return m
	}
	if kind == "pie" {
		m.scaleKey = fmt.Sprintf("pie\x00%.0f\x00%s\x00%s", height, unit, strings.Join(cd.xLabels, "\x1f"))
		return m
	}
	xScale := chart.NewBand(cd.xLabels...).Padding(0.25, 0.1)
	yScale := chart.NewLinear(min(cd.minVal, 0), cd.maxVal).Nice(4)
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
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s\x00%.0f\x00%s\x00%.4f\x00%.4f\x00", kind, height, unit, yScale.Lo, yScale.Hi)
	sb.WriteString(strings.Join(cd.xLabels, "\x1f"))
	sb.WriteByte('\x00')
	sb.WriteString(strings.Join(cd.yKeys, "\x1f"))
	sb.WriteByte('\x00')
	for _, tk := range xTicks {
		fmt.Fprintf(&sb, "x:%.4f=%s,", tk.At, tk.Label)
	}
	for _, tk := range yTicks {
		fmt.Fprintf(&sb, "y:%.4f=%s,", tk.At, tk.Label)
	}
	m.xScale = xScale
	m.yScale = yScale
	m.xTicks = xTicks
	m.yTicks = yTicks
	m.scaleKey = sb.String()
	if len(cd.yKeys) > 1 {
		m.legKey = strings.Join(cd.yKeys, "\x1f")
	}
	return m
}

func (r *renderCtx) renderChart(n *ResolvedNode) {
	recordNodeBuild("chart", n.Path)
	pal := r.reader()
	readNode := r.nodeReader(n)
	key := r.nodeKey(n, "chart")
	modelMemo := ui.NewMemo(func() *chartRenderModel {
		return buildChartRenderModel(readNode())
	})
	initModel := ui.Untrack(modelMemo.Get)
	if len(initModel.data.xLabels) == 0 && r.live == nil {
		return
	}

	palReduced := theme.ReducedOf(pal)
	isUserReduced := func() bool {
		return r.opts.ReducedMotion || palReduced()
	}

	hoverReadout := ui.NewSignal("")
	hoverSelIdx := ui.NewSignal(-1)
	selDisplayIdx := func() int {
		_ = r.state.Rev()
		m := modelMemo.Get()
		if len(m.data.xLabels) == 0 {
			return -1
		}
		if h := hoverSelIdx.Get(); h >= 0 && h < len(m.data.xLabels) {
			return h
		}
		return resolveChartSelectedIndex(len(m.data.xLabels), m.stateKey, r.state.SelectedPoints)
	}
	readoutFn := func() string {
		m := modelMemo.Get()
		if m.kind == "line" || m.kind == "area" {
			idx := selDisplayIdx()
			if idx < 0 || idx >= len(m.data.xLabels) {
				return ""
			}
			return formatChartSelectedReadout(m.data.xLabels[idx], m.data.yKeys, m.data.seriesVals, idx, m.unit)
		}
		return hoverReadout.Get()
	}

	cardAttrs := []s.Attr{s.Width(s.Fill), s.Gap(theme.Space12)}
	if !r.inCard {
		cardAttrs = append(cardAttrs,
			s.Padding(theme.Space12, theme.Space16),
			s.BorderWidth(1),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RCard), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
			}),
		)
	}
	card := ui.Column().Key(key).Style(cardAttrs...)
	r.applyEnter(card, n)
	card.Children(func() {
		mutedCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
		inkCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })
		titleFn := func() string { return modelMemo.Get().title }
		legKeyFn := func() string { return modelMemo.Get().legKey }
		scaleKeyFn := func() string { return modelMemo.Get().scaleKey }

		ui.Row().Style(s.Width(s.Fill), s.Padding(0, 0, theme.Space4, 0), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Wrap(true), s.Gap(theme.Space8)).Children(func() {
			ui.Show(func() bool { return titleFn() != "" }, func() {
				ui.Text(titleFn).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(inkCol), s.MinWidth(0))
			})
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space10), s.Wrap(true), s.MinWidth(0)).Children(func() {
				ui.DynamicOn(legKeyFn, func(lk string) {
					if lk == "" {
						return
					}
					for si, yk := range strings.Split(lk, "\x1f") {
						ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4)).Children(func() {
							ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(chartSeriesColorOf(pal, si)))
							ui.Text(yk).Style(s.FontSize(theme.FontCaption), s.TextColor(mutedCol), s.SingleLine(true))
						})
					}
				})
				ui.Text(readoutFn).Style(
					s.FontSize(theme.FontCaption), s.FontFeatures("tnum"),
					s.TextColor(mutedCol), s.MinWidth(0),
				)
			})
		})

		// 仅当坐标刻度键变化时重建绘图区；数据数值变化由内部 Watch 触发重画，入场不重播。
		ui.DynamicOn(scaleKeyFn, func(sk string) {
			curModel := ui.Untrack(modelMemo.Get)
			if sk == "" || len(curModel.data.xLabels) == 0 {
				return
			}
			skipEntrance := false
			if r.live != nil && n.Path != "" {
				seenKey := n.Path + "\x00chart"
				if r.opts.Key != "" {
					seenKey = r.opts.Key + "\x00" + seenKey
				}
				skipEntrance = r.transient().MarkSeen(seenKey)
			}
			isEnterReduced := func() bool {
				return skipEntrance || r.opts.ReducedMotion || palReduced()
			}
			recordNodeBuild("chart-plot", n.Path)
			commitSel := func(idx int) {
				inter := ui.Untrack(r.isInteractive)
				if r.state.SetSelectedPoint(curModel.stateKey, idx, inter) && inter {
					r.persist()
				}
			}
			if curModel.kind == "pie" {
				renderPieChartNative(pal, key, modelMemo.Get, isEnterReduced, hoverReadout)
				return
			}
			renderCartesianChartNative(pal, key, curModel, modelMemo.Get, isEnterReduced, isUserReduced, hoverReadout, hoverSelIdx, selDisplayIdx, commitSel)
		})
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

func formatBarTip(m *chartRenderModel, bIdx, sIdx int) string {
	if bIdx < 0 || bIdx >= len(m.data.xLabels) || sIdx < 0 || sIdx >= len(m.data.yKeys) {
		return ""
	}
	return fmt.Sprintf("%s · %s: %s%s",
		m.data.xLabels[bIdx],
		m.data.yKeys[sIdx],
		formatAny(m.data.seriesVals[sIdx][bIdx]),
		m.unit,
	)
}

func renderBarPlot(
	area ui.Element,
	pal ui.Reader[theme.Palette],
	initModel *chartRenderModel,
	readModel func() *chartRenderModel,
	isEnterReduced func() bool,
	hoverReadout *ui.Signal[string],
) {
	curModel := initModel
	firstModel := true
	ui.Watch(readModel, func(next, _ *chartRenderModel) {
		if firstModel {
			firstModel = false
			return
		}
		if next == nil || next.scaleKey != initModel.scaleKey {
			return
		}
		curModel = next
		area.Repaint()
	})

	hoveredSig := ui.NewSignal(barHoverSlot{bucket: -1, series: -1})
	firstHover := true
	ui.Watch(hoveredSig.Get, func(curSlot, _ barHoverSlot) {
		if firstHover {
			firstHover = false
			return
		}
		if tip := formatBarTip(curModel, curSlot.bucket, curSlot.series); tip != "" {
			hoverReadout.Set(tip)
		} else {
			hoverReadout.Set("")
		}
		area.Repaint()
	})

	readProg := newChartEntranceLoop(area, chartBarEnterDuration, isEnterReduced)
	nSeries := float32(max(1, len(initModel.data.seriesVals)))
	nBuckets := len(initModel.data.xLabels)

	area.Draw(func(painter *ui.Painter, rect ui.Rect) {
		cur := pal.Peek()
		colors := chartSeriesColors(cur)
		for _, tk := range curModel.yTicks {
			yy := chart.Y(rect, tk.At)
			painter.Line(rect.X, yy, rect.X+rect.W, yy, 1, cur.LineSoft)
		}
		prog := readProg()
		hov := hoveredSig.Peek()
		hasHover := hov.bucket >= 0
		baseY := chart.Y(rect, curModel.yScale.At(0))

		if hasHover && hov.bucket < nBuckets {
			band := curModel.xScale.Band(hov.bucket)
			rx0 := chart.X(rect, band.Lo) - 4
			rx1 := chart.X(rect, band.Hi) + 4
			railCol := colors[0].Alpha(theme.Lerp(0.07, 0.13, cur.DarkMix))
			painter.Fill(ui.Rect{X: rx0, Y: rect.Y, W: max(4, rx1-rx0), H: rect.H}, railCol, 6)
		}

		for i := range nBuckets {
			band := curModel.xScale.Band(i)
			subW := (band.Hi - band.Lo) / nSeries
			colProg := prog
			if prog < 1 && nBuckets > 1 {
				delay := float32(i) / float32(nBuckets-1) * 0.32
				colProg = min(float32(1), max(float32(0), (prog-delay)/(1-delay)))
			}
			for si, vals := range curModel.data.seriesVals {
				sp := chart.Span{Lo: band.Lo + float32(si)*subW, Hi: band.Lo + float32(si+1)*subW - 0.004}
				if sp.Hi <= sp.Lo {
					sp.Hi = sp.Lo + subW
				}
				x0 := chart.X(rect, sp.Lo)
				x1 := chart.X(rect, sp.Hi)
				w := max(float32(2), x1-x0)
				targetY := chart.Y(rect, curModel.yScale.At(vals[i]))
				curY := baseY + (targetY-baseY)*colProg
				top := min(baseY, curY)
				h := float32(math.Abs(float64(curY - baseY)))
				if h < 0.5 {
					continue
				}
				col := colors[si%len(colors)]
				isSelf := hasHover && hov.bucket == i && hov.series == si
				if isSelf {
					col = chartHighlightColor(col, cur.DarkMix)
					x0 -= 1
					w += 2
				} else if hasHover {
					col = col.Alpha(0.32)
				}
				rad := min(float32(3.5), min(w*0.45, h*0.5))
				radii := [4]float32{rad, rad, 0, 0}
				if vals[i] < 0 {
					radii = [4]float32{0, 0, rad, rad}
				}
				painter.FillRadii(ui.Rect{X: x0, Y: top, W: w, H: h}, radii, col)
			}
		}
	})

	fullY := chart.Span{Lo: 0, Hi: 1}
	for i := range nBuckets {
		band := initModel.xScale.Band(i)
		subW := (band.Hi - band.Lo) / nSeries
		for si := range initModel.data.seriesVals {
			bIdx, sIdx := i, si
			sp := chart.Span{Lo: band.Lo + float32(si)*subW, Hi: band.Lo + float32(si+1)*subW - 0.004}
			if sp.Hi <= sp.Lo {
				sp.Hi = sp.Lo + subW
			}
			tipFn := func() string { return formatBarTip(curModel, bIdx, sIdx) }
			chart.Rect(sp, fullY).Tooltip(tipFn).OnHover(func(in bool) {
				if in {
					hoveredSig.Set(barHoverSlot{bucket: bIdx, series: sIdx})
				} else if cur := hoveredSig.Peek(); cur.bucket == bIdx && cur.series == sIdx {
					hoveredSig.Set(barHoverSlot{bucket: -1, series: -1})
				}
			})
		}
	}
}
