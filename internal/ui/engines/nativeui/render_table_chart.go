// render_table_chart.go 实现 Table（复用 molecules/table）与 Chart 入口编排（数据归一化、卡片壳与图例）。
package nativeui

import (
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"

	"plume/internal/ui/engines/nativeui/dsl"
	"plume/internal/ui/engines/nativeui/figure"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/theme"
)

type tableColDef struct {
	Key     string
	Title   string
	Align   table.ColumnAlign
	Numeric bool
}

func (r *renderCtx) renderTable(n *ResolvedNode) {
	readNode := r.nodeReader(n)
	key := r.nodeKey(n, "table")
	wrap := ui.Column().Key(key + "-wrap").Style(s.Width(s.Fill))
	r.applyEnter(wrap, n)
	wrap.Children(func() {
		ui.DynamicOn(readNode, func(cur *ResolvedNode) {
			r.renderTableInner(cur, key)
		})
	})
}

// quantityCell 匹配「+20.8%」「¥1,200」「45 分钟」这类带符号或单位的数。
var quantityCell = regexp.MustCompile(`^[-+−±≈~约]?\s*[¥$€£]?\s*\d[\d,]*(\.\d+)?\s*[^\d\s]{0,4}$`)

// quantityColumn 报告一列是否全是数，空格子和短横线不算；这样的列靠右，位数才对得齐。
func quantityColumn(rows []any, key string, idx int) bool {
	found := false
	for _, row := range rows {
		cell := strings.TrimSpace(extractCellText(row, key, idx))
		if strings.Trim(cell, "-—–") == "" {
			continue
		}
		if !quantityCell.MatchString(cell) {
			return false
		}
		found = true
	}
	return found
}

func (r *renderCtx) renderTableInner(n *ResolvedNode, key string) {
	rows := tableRows(n.Props)
	cols := extractTableColumns(n.Props["columns"])
	if len(cols) == 0 {
		cols = inferColumnsFromRows(rows)
	}
	if len(cols) == 0 {
		return
	}
	specCols := make([]table.TableColumn, len(cols))
	nextRight := true
	for i := len(cols) - 1; i >= 0; i-- {
		col := cols[i]
		isNum := col.Numeric
		if !isNum && len(rows) > 0 {
			if _, err := strconv.ParseFloat(strings.TrimSpace(extractCellText(rows[0], col.Key, i)), 64); err == nil {
				isNum = true
			}
		}
		align := col.Align
		// 后面紧跟文字列时数字仍靠左，否则两列会贴在一起。
		if align == table.AlignLeft && nextRight && i > 0 && (isNum || quantityColumn(rows, col.Key, i)) {
			align = table.AlignRight
		}
		nextRight = align == table.AlignRight
		specCols[i] = table.TableColumn{Title: col.Title, Align: align, Numeric: isNum, Grow: columnShare(rows, col.Key, i)}
	}
	r.renderBorderlessTable(n, key, cols, specCols, rows)
	if len(rows) == 0 {
		ui.Row().Key(key+"-empty").Style(s.Width(s.Fill), s.Padding(theme.Space8, theme.Space8)).Children(func() {
			ui.Text(r.labels.EmptyTable).Style(s.FontSize(theme.FontSmall), s.TextColor(s.Palette.TextMuted))
		})
	}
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
			if txt := strings.TrimSpace(dsl.FormatAny(it)); txt != "" {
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
	seriesVals [][]float64 // 缺失或无法识别的数据点为 NaN
	minVal     float64
	maxVal     float64
}

func normalizeChartData(props map[string]any) chartSeriesData {
	data := dsl.ToSlice(props["data"])
	xKey, yKeys := chartKeys(props, data)
	xLabels := make([]string, len(data))
	seriesVals := make([][]float64, len(yKeys))
	for si := range yKeys {
		seriesVals[si] = make([]float64, len(data))
	}
	minVal, maxVal := 0.0, 0.0
	for i, item := range data {
		xLabels[i] = extractCellText(item, xKey, 0)
		if f, ok := extractCellRaw(item, xKey, 0).(float64); ok {
			xLabels[i] = dsl.FormatAny(dsl.RoundTo(f, 2)) // 由算式得到的横轴，如第 241 个月除以 12
		}
		for si, yk := range yKeys {
			v := chartNumber(extractCellRaw(item, yk, si+1))
			seriesVals[si][i] = v
			if !math.IsNaN(v) {
				minVal, maxVal = min(minVal, v), max(maxVal, v)
			}
		}
	}
	if len(data) == 0 || maxVal == minVal {
		minVal, maxVal = 0, 1
	}
	return chartSeriesData{xLabels: xLabels, yKeys: yKeys, seriesVals: seriesVals, minVal: minVal, maxVal: maxVal}
}

func chartStateKey(props map[string]any, fallbackPath string) string {
	if name := dsl.PropString(props, "name", "id"); name != "" {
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

func pieTotals(values []float64) (safe []float64, total, displayTotal float64) {
	safe = make([]float64, len(values))
	for i, v := range values {
		if !math.IsNaN(v) && !math.IsInf(v, 0) && v > 0 {
			safe[i] = v
			total += v
		}
	}
	displayTotal = total
	if total <= 0 || math.IsNaN(total) || math.IsInf(total, 0) {
		total = 1
		displayTotal = 0
	}
	return safe, total, displayTotal
}

// formatPieShare 返回一个扇区的数值与占比，下标无效时为空。
func formatPieShare(m *chartRenderModel, idx int) string {
	if m == nil || len(m.data.seriesVals) == 0 || idx < 0 || idx >= len(m.data.xLabels) {
		return ""
	}
	safe, total, _ := pieTotals(m.data.seriesVals[0])
	return fmt.Sprintf("%s (%.0f%%)", dsl.FormatUnitValue(dsl.FormatGroupedNumber(safe[idx], 0, false), m.unit), math.Round(safe[idx]/total*100))
}

func formatPieReadout(m *chartRenderModel, idx int) string {
	if share := formatPieShare(m, idx); share != "" {
		return m.data.xLabels[idx] + " · " + share
	}
	return ""
}

func resolvePieSelectedIndex(n int, stateKey string, selected map[string]int) int {
	if n <= 0 || selected == nil {
		return -1
	}
	idx, ok := selected[stateKey]
	if !ok || idx < 0 || idx >= n {
		return -1
	}
	return idx
}

// buildChartRef 为命名图表构造只读表达式对象（index/label/value/values）。
// 笛卡尔图默认指向最后一点；饼图未选中时与界面读数一致返回空。
func buildChartRef(props map[string]any, path string, selected map[string]int) map[string]any {
	cd := normalizeChartData(props)
	n := len(cd.xLabels)
	values := make([]any, n)
	if len(cd.seriesVals) > 0 {
		for i, v := range cd.seriesVals[0] {
			values[i] = zeroIfMissing(v)
		}
	}
	if n == 0 {
		return map[string]any{"index": float64(0), "label": "", "value": float64(0), "values": values}
	}
	kind := chartKindOf(props).name
	stateKey := chartStateKey(props, path)
	var idx int
	if kind == "pie" {
		idx = resolvePieSelectedIndex(n, stateKey, selected)
		if idx < 0 {
			return map[string]any{"index": float64(-1), "label": "", "value": "", "values": values}
		}
	} else {
		idx = resolveChartSelectedIndex(n, stateKey, selected)
	}
	val := 0.0
	if len(cd.seriesVals) > 0 && idx < len(cd.seriesVals[0]) {
		val = zeroIfMissing(cd.seriesVals[0][idx])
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
	canvas   *figure.Chart // 柱状、散点与雷达由画布绘制；折线、面积与饼图为空
}

// chartTitle 返回图表标题；没写 title 而 name 写成了一句话（不是变量名）时，它就是标题。
func chartTitle(props map[string]any) string {
	if title := dsl.PropString(props, "title", "label"); title != "" {
		return title
	}
	name := dsl.PropString(props, "name")
	if strings.ContainsFunc(name, func(r rune) bool { return r >= utf8.RuneSelf || r == ' ' }) {
		return name
	}
	return ""
}

func buildChartRenderModel(n *ResolvedNode) *chartRenderModel {
	kind := chartKindOf(n.Props).name
	cd := normalizeChartData(n.Props)
	unit := dsl.PropString(n.Props, "unit")
	title := chartTitle(n.Props)
	height := float32(dsl.PropFloat(n.Props, 196, "height"))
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
	if m.canvas = canvasChart(n.Props, cd); m.canvas != nil {
		m.scaleKey = fmt.Sprintf("%s\x00%t\x00%.0f", kind, m.canvas.Flat, m.canvas.CanvasHeight(height))
		if names := legendNames(m.canvas); len(names) > 1 {
			m.legKey = strings.Join(names, "\x1f")
		}
		return m
	}
	xScale := chart.NewBand(cd.xLabels...).Padding(0.25, 0.1)
	yScale := chart.NewLinear(lineBase(cd, kind), cd.maxVal).Nice(4)
	xTicks := xScale.Ticks()
	if len(xTicks) > 8 {
		step := (len(xTicks) + 6) / 7
		filtered := make([]chart.Tick, 0, 8)
		for i := 0; i < len(xTicks); i += step {
			filtered = append(filtered, xTicks[i])
		}
		xTicks = filtered
	}
	yTicks := figure.AxisTicks(yScale, unit, func(v float64, mark string) string {
		return dsl.FormatUnitValue(dsl.FormatGroupedNumber(v, 0, false), mark)
	})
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

// headed 报告图表上方是否有标题、图例或读数；都没有时不留空行。
func (m *chartRenderModel) headed() bool { return m.canvas == nil || m.title != "" || m.legKey != "" }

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

	flow := figure.NewFlow(r.arriving)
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
		if m.kind == "pie" {
			return resolvePieSelectedIndex(len(m.data.xLabels), m.stateKey, r.state.SelectedPoints)
		}
		return resolveChartSelectedIndex(len(m.data.xLabels), m.stateKey, r.state.SelectedPoints)
	}
	readoutFn := func() string {
		m := modelMemo.Get()
		if m.canvas.Scattered() {
			return ""
		}
		idx := selDisplayIdx()
		if idx < 0 || idx >= len(m.data.xLabels) {
			return ""
		}
		if m.kind == "pie" {
			return formatPieReadout(m, idx)
		}
		return formatChartSelectedReadout(m.data.xLabels[idx], m.data.yKeys, m.data.seriesVals, idx, m.unit)
	}
	readoutSpansFn := func() []ui.Span {
		curPal := pal.Get()
		m := modelMemo.Get()
		if m.canvas != nil {
			return nil // 数值直接写在图上，悬停另有数值卡
		}
		idx := selDisplayIdx()
		if idx < 0 || idx >= len(m.data.xLabels) {
			return nil
		}
		if m.kind == "pie" {
			return formatPieReadoutSpans(curPal, m, idx)
		}
		return formatChartReadoutSpans(curPal, m, idx)
	}
	ariaLabelFn := func() string {
		return chartAriaLabel(modelMemo.Get().title, readoutFn(), r.labels.ChartFallback)
	}

	card := ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(theme.Space12))
	r.applyEnter(card, n)
	card.Children(func() {
		titleFn := func() string { return modelMemo.Get().title }
		legKeyFn := func() string { return modelMemo.Get().legKey }
		scaleKeyFn := func() string { return modelMemo.Get().scaleKey }

		ui.Show(func() bool { return modelMemo.Get().headed() }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Padding(0, 0, theme.Space4, 0), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Wrap(true), s.Gap(theme.Space8)).Children(func() {
				ui.Show(func() bool { return titleFn() != "" }, func() {
					ui.Text(titleFn).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text), s.MinWidth(0))
				})
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space10), s.Wrap(true), s.MinWidth(0)).Children(func() {
					ui.DynamicOn(legKeyFn, func(lk string) {
						if lk == "" {
							return
						}
						for si, yk := range strings.Split(lk, "\x1f") {
							ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4)).Children(func() {
								color, high := ui.Untrack(modelMemo.Get).canvas.LegendMark(si)
								ui.Box().Style(s.Width(8), s.Height(high), s.Radius(high/2), s.Background(chartSeriesColorOf(pal, color)))
								ui.Text(yk).Style(s.FontSize(theme.FontCaption), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
							})
						}
					})
					ui.Spans(readoutSpansFn).Style(
						s.FontSize(theme.FontCaption), s.FontFeatures("tnum"),
						s.TextColor(s.Palette.TextMuted), s.MinWidth(0),
					)
				})
			})
		})

		// 仅当坐标刻度键变化时重建绘图区；数据变化由内部 Watch 重画，入场不重播。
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
				skipEntrance = r.transient().MarkSeen(seenKey) || r.live.still
			}
			isEnterReduced := func() bool { return skipEntrance || r.opts.ReducedMotion || palReduced() }
			recordNodeBuild("chart-plot", n.Path)
			commitSel := func(idx int) {
				inter := ui.Untrack(r.isInteractive)
				if r.state.SetSelectedPoint(ui.Untrack(modelMemo.Get).stateKey, idx, inter) && inter {
					r.persist()
				}
			}
			if curModel.canvas != nil {
				r.renderCanvasChart(key, curModel, modelMemo.Get, isEnterReduced, hoverSelIdx, commitSel, ariaLabelFn, flow)
				return
			}
			if curModel.kind == "pie" {
				renderPieChartNative(pal, key, modelMemo.Get, isEnterReduced, hoverSelIdx, selDisplayIdx, commitSel, ariaLabelFn, flow)
				return
			}
			renderCartesianChartNative(pal, key, curModel, modelMemo.Get, isEnterReduced, isUserReduced, hoverSelIdx, selDisplayIdx, commitSel, ariaLabelFn, flow)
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

// chartKind 是归一后的图表种类；模型常用的别名都对应到这里。
type chartKind struct {
	name          string
	stacked, flat bool
}

func chartKindOf(props map[string]any) chartKind {
	raw := strings.ToLower(dsl.PropString(props, "kind", "type"))
	k := chartKind{name: strings.NewReplacer("-", "", "_", "", " ", "").Replace(raw)}
	k.stacked = dsl.PropBool(props, "stacked", "stack") || strings.Contains(k.name, "stack")
	if title := chartTitle(props); strings.Contains(title, "堆叠") || strings.Contains(strings.ToLower(title), "stacked") {
		k.stacked = true // 标题说了是堆叠图，却漏写属性
	}
	k.flat = dsl.PropBool(props, "horizontal") || strings.HasPrefix(k.name, "horizontal") || k.name == "hbar" || k.name == "funnel"
	switch {
	case k.name == "", k.stacked, k.flat, slices.Contains([]string{"column", "combo", "mixed", "dual", "histogram", "waterfall"}, k.name):
		k.name = "bar"
	case k.name == "donut", k.name == "doughnut", k.name == "ring":
		k.name = "pie"
	case k.name == "spline", k.name == "multiline":
		k.name = "line"
	case k.name == "bubble":
		k.name = "scatter"
	}
	return k
}

// chartKeys 确定横轴与数据列：指定的列在数据里找不到时，改用实际存在的数值列，避免画成一条零线。
func chartKeys(props map[string]any, data []any) (string, []string) {
	xKey := dsl.PropString(props, "x")
	if xKey == "" {
		xKey = "x"
	}
	yKeys := extractSeriesKeys(props["y"])
	for _, extra := range extractSeriesKeys(props["line"]) {
		if !slices.Contains(yKeys, extra) {
			yKeys = append(yKeys, extra)
		}
	}
	columns := chartColumns(data)
	if len(columns) == 0 {
		if len(yKeys) == 0 {
			yKeys = []string{"y"}
		}
		return xKey, yKeys
	}
	names := slices.Sorted(maps.Keys(columns))
	if _, ok := columns[xKey]; !ok {
		if i := slices.IndexFunc(names, func(k string) bool { return !columns[k] && !slices.Contains(yKeys, k) }); i >= 0 {
			xKey = names[i]
		}
	}
	// 只写了数值列、没写名称列时，补上唯一的文字列。
	if columns[xKey] && len(yKeys) == 0 {
		words := slices.DeleteFunc(slices.Clone(names), func(k string) bool { return columns[k] })
		if len(words) == 1 {
			xKey, yKeys = words[0], []string{xKey}
		}
	}
	// 横向图常把两个轴写反：x 是数值而 y 全是文字时对调。
	if columns[xKey] && len(yKeys) == 1 && !columns[yKeys[0]] {
		if _, ok := columns[yKeys[0]]; ok {
			xKey, yKeys = yKeys[0], []string{xKey}
		}
	}
	known := slices.DeleteFunc(slices.Clone(yKeys), func(k string) bool { return !columns[k] })
	// 只写了折线列、没写柱子列时，其余数值列就是柱子，不能丢。
	if len(known) == 0 || (props["y"] == nil && props["line"] != nil) {
		rest := slices.DeleteFunc(names, func(k string) bool { return k == xKey || !columns[k] || slices.Contains(known, k) })
		known = append(rest, known...)
	}
	if len(known) == 0 {
		known = []string{"y"}
	}
	return xKey, known[:min(len(known), MaxChartSeries)]
}

// chartNumber 读取一个数据点；「1,200」「5.4%」「约 70 万」取其中的数，空值与文字返回 NaN。
func chartNumber(raw any) float64 {
	text, ok := raw.(string)
	if !ok {
		if cell, ok := raw.(map[string]any); ok && len(cell) == 1 {
			for _, v := range cell {
				return chartNumber(v) // 数值外面多包了一层：{num: 9}
			}
		}
		switch raw.(type) {
		case nil, map[string]any, []any:
			return math.NaN()
		}
		if v := dsl.ToFloat(raw); !math.IsInf(v, 0) {
			return v
		}
		return math.NaN()
	}
	text = strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(text), ",", ""), "−", "-")
	start := strings.IndexAny(text, "0123456789")
	if start < 0 {
		return math.NaN()
	}
	end := start
	for end < len(text) && (text[end] == '.' || text[end] >= '0' && text[end] <= '9') {
		end++
	}
	v, err := strconv.ParseFloat(strings.TrimSuffix(text[start:end], "."), 64)
	if err != nil {
		return math.NaN()
	}
	if start > 0 && text[start-1] == '-' {
		return -v
	}
	return v
}

func zeroIfMissing(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	return v
}

// lineBase 返回纵轴起点：折线在数值都离 0 很远时从数据附近起，走势才看得出来；面积图始终从 0 起。
func lineBase(cd chartSeriesData, kind string) float64 {
	lowest := math.Inf(1)
	for _, vals := range cd.seriesVals {
		for _, v := range vals {
			if !math.IsNaN(v) {
				lowest = min(lowest, v)
			}
		}
	}
	span := cd.maxVal - lowest
	if kind != "line" || lowest <= 0 || span <= 0 || span > cd.maxVal*0.5 {
		return min(cd.minVal, 0)
	}
	return max(0, lowest-span*0.15)
}
