// render_chart_canvas.go 负责柱状、散点与雷达画布图表的数据规整、双轴拆分、挂载与语义诊断。
package nativeui

import (
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/nativeui/dsl"
	"plume/internal/ui/engines/nativeui/figure"
)

// renderCanvasChart 挂载由画布绘制的图表；只有明确点选过的项才保持高亮。
func (r *renderCtx) renderCanvasChart(
	key string, init *chartRenderModel, read func() *chartRenderModel, reduced func() bool,
	hover *ui.Signal[int], commit func(int), label func() string, flow *figure.Flow,
) {
	resolveCanvas := func() *figure.Chart {
		if m := read(); m != nil && m.canvas != nil {
			return m.canvas
		}
		if init != nil {
			return init.canvas
		}
		return nil
	}
	figure.ChartView(figure.ChartSpec{
		Key: key + "-plot", Height: init.height, Label: label, Hover: hover, Commit: commit, Flow: flow,
		Data: resolveCanvas,
		Format: func(v float64, unit string) string {
			return dsl.FormatUnitValue(dsl.FormatGroupedNumber(v, 0, false), unit)
		},
		Selected: func() int {
			_ = r.state.Rev()
			if idx, ok := r.state.SelectedPoint(init.stateKey); ok && idx >= 0 && idx < resolveCanvas().Count() {
				return idx
			}
			return -1
		},
		Enter: func(el ui.Element) func() float32 { return newChartEntranceLoop(el, chartBarEnterDuration, reduced) },
	})
}

// leadName 匹配堆叠图里只用来垫出起点的那一组，例如排期图的「开始」、瀑布图的「底垫」；它不画出来，也不进图例。
var leadName = regexp.MustCompile(`(?i)^(开始|起始|起点|占位|空白|偏移|前置|空闲|底垫|垫|底座|基底|支撑|透明|隐藏|start|begin|offset|spacer|blank|idle|gap|hidden|invisible|transparent|padding)`)

// canvasChart 把柱状、散点与雷达图的数据交给画布；其余种类返回空。
func canvasChart(props map[string]any, cd chartSeriesData) *figure.Chart {
	kind := chartKindOf(props)
	c := &figure.Chart{
		Kind: figure.ChartKind(kind.name), Labels: cd.xLabels, Stacked: kind.stacked, Flat: kind.flat,
		Unit: dsl.PropString(props, "unit"), LineUnit: dsl.PropString(props, "lineUnit"), Max: dsl.PropFloat(props, 0, "max"),
	}
	switch c.Kind {
	case figure.ChartScatter:
		scatterDots(c, props)
		return c
	case figure.ChartBars, figure.ChartRadar:
	default:
		return nil
	}
	marks := dsl.ToSlice(props["highlight"])
	if v, ok := props["highlight"].(float64); ok {
		marks = []any{v}
	}
	for _, v := range marks {
		if at := chartNumber(v); !math.IsNaN(at) {
			c.Marked = append(c.Marked, int(at))
		}
	}
	lines := extractSeriesKeys(props["line"])
	for i, name := range cd.yKeys {
		c.Series = append(c.Series, figure.Series{Name: name, Values: cd.seriesVals[i], Line: c.Kind == figure.ChartBars && slices.Contains(lines, name)})
	}
	if c.Stacked && len(c.Series) > 1 && leadName.MatchString(c.Series[0].Name) {
		c.Lead, c.Series = c.Series[0].Values, c.Series[1:]
	}
	if len(lines) == 0 && c.Kind == figure.ChartBars && !c.Stacked && !c.Flat {
		splitScales(c)
	}
	// 全部写成折线时没有柱子可对照，第一组仍画成柱。
	if len(c.Series) > 0 && !slices.ContainsFunc(c.Series, func(se figure.Series) bool { return !se.Line }) {
		c.Series[0].Line = false
	}
	c.Flat = c.UseFlat()
	return c
}

// splitScales 在两组柱子相差二十倍以上时，把小的一组改成右侧刻度的折线，否则它会贴在底边看不见。
func splitScales(c *figure.Chart) {
	if len(c.Series) != 2 {
		return
	}
	var peak [2]float64
	for i, se := range c.Series {
		for _, v := range se.Values {
			peak[i] = max(peak[i], math.Abs(zeroIfMissing(v)))
		}
	}
	if small := min(peak[0], peak[1]); small > 0 && max(peak[0], peak[1]) > small*20 {
		c.Series[0].Line, c.Series[1].Line = peak[0] < peak[1], peak[1] < peak[0]
	}
}

// scatterDots 读取散点：横纵坐标取 x、y 两列，group 列分组着色，其余文字列作为点的名称。
func scatterDots(c *figure.Chart, props map[string]any) {
	data := dsl.ToSlice(props["data"])
	xKey, yKeys := dsl.PropString(props, "x"), extractSeriesKeys(props["y"])
	if xKey == "" {
		xKey = "x"
	}
	if len(yKeys) == 0 {
		yKeys = []string{"y"}
	}
	groupKey := dsl.PropString(props, "group", "series")
	c.XName, c.YName = xKey, yKeys[0]
	groups := []string{}
	for _, item := range data {
		row, _ := item.(map[string]any)
		name, group := "", ""
		for _, k := range slices.Sorted(maps.Keys(row)) {
			if text, ok := row[k].(string); ok && k == groupKey {
				group = text
			} else if ok && k != xKey && k != yKeys[0] && name == "" {
				name = text
			}
		}
		for si, yk := range yKeys {
			x, y := chartNumber(extractCellRaw(item, xKey, 0)), chartNumber(extractCellRaw(item, yk, si+1))
			if math.IsNaN(x) || math.IsNaN(y) {
				continue
			}
			if len(yKeys) > 1 {
				group = yk
			}
			at := slices.Index(groups, group)
			if at < 0 {
				at, groups = len(groups), append(groups, group)
			}
			c.Dots = append(c.Dots, figure.Dot{X: x, Y: y, Group: at, Name: name})
		}
	}
	for _, g := range groups {
		c.Series = append(c.Series, figure.Series{Name: g})
	}
}

func legendNames(c *figure.Chart) []string {
	if c == nil {
		return nil
	}
	names := make([]string, len(c.Series))
	for i, se := range c.Series {
		names[i] = se.Name
	}
	return names
}

// chartDiagnostics 检查图表是否画得出来：种类不支持，或数据里没有数值。
func chartDiagnostics(n *ResolvedNode) []Diagnostic {
	kind := chartKindOf(n.Props).name
	if !slices.Contains([]string{"line", "area", "bar", "pie", "scatter", "radar"}, kind) {
		return []Diagnostic{{Code: "chart_kind", Message: fmt.Sprintf("chart_kind: %q is not supported; use line, area, bar (stacked, horizontal, or with line=), pie, scatter or radar", dsl.TruncateErrSnippet(kind))}}
	}
	cd := normalizeChartData(n.Props)
	if c := canvasChart(n.Props, cd); c != nil && c.Kind == figure.ChartScatter {
		if len(c.Dots) > 0 {
			return nil
		}
	} else {
		for _, vals := range cd.seriesVals {
			if slices.ContainsFunc(vals, func(v float64) bool { return !math.IsNaN(v) }) {
				return nil
			}
		}
	}
	return []Diagnostic{{Code: "chart_data", Message: "chart_data: <Chart> has no numbers to draw; x and y must name keys that exist in every data item"}}
}

// chartColumns 汇总数据里出现过的列，并标明是不是数值列。
func chartColumns(data []any) map[string]bool {
	columns := map[string]bool{}
	for _, item := range data {
		if row, ok := item.(map[string]any); ok {
			for k, v := range row {
				columns[k] = columns[k] || !math.IsNaN(chartNumber(v))
			}
		}
	}
	return columns
}
