package ppt

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

type chartBox struct{ x, y, w, h float64 }

var chartRectRe = regexp.MustCompile(`<rect x="([-\d.]+)" y="([-\d.]+)" width="([-\d.]+)" height="([-\d.]+)"(?: rx="2")? fill="([^"]+)"/>`)

func chartXML(body string, series ...string) string {
	return `<c:chartSpace xmlns:c="c"><c:chart><c:plotArea>` + strings.Replace(body, "SER", strings.Join(series, ""), 1) + `</c:plotArea></c:chart></c:chartSpace>`
}

// chartSeriesXML 写一个系列；空字符串表示这个类别没有数据点，和 PowerPoint 一样不写出来。
func chartSeriesXML(name string, values ...string) string {
	var points, cats strings.Builder
	for i, v := range values {
		fmt.Fprintf(&cats, `<c:pt idx="%d"><c:v>类%d</c:v></c:pt>`, i, i+1)
		if v != "" {
			fmt.Fprintf(&points, `<c:pt idx="%d"><c:v>%s</c:v></c:pt>`, i, v)
		}
	}
	return `<c:ser><c:tx><c:strRef><c:strCache><c:pt idx="0"><c:v>` + name + `</c:v></c:pt></c:strCache></c:strRef></c:tx>` +
		`<c:cat><c:strRef><c:strCache>` + cats.String() + `</c:strCache></c:strRef></c:cat><c:val><c:numRef><c:numCache>` + points.String() + `</c:numCache></c:numRef></c:val></c:ser>`
}

func renderChart(t *testing.T, xml string) string {
	t.Helper()
	model := &pptChartModel{kind: "other", palette: []string{"#A", "#B", "#C"}}
	parsePPTChartXML([]byte(xml), model)
	return renderPPTChartHTML(&pptDeckContext{}, pptShape{chart: model})
}

// chartBars 按颜色（系列）收集柱子，保持类别次序。
func chartBars(t *testing.T, html string) map[string][]chartBox {
	t.Helper()
	out := map[string][]chartBox{}
	for _, m := range chartRectRe.FindAllStringSubmatch(html, -1) {
		var nums [4]float64
		for i := range nums {
			v, err := strconv.ParseFloat(m[i+1], 64)
			if err != nil {
				t.Fatal(err)
			}
			nums[i] = v
		}
		out[m[5]] = append(out[m[5]], chartBox{nums[0], nums[1], nums[2], nums[3]})
	}
	return out
}

func near(a, b float64) bool { return a-b < 0.25 && b-a < 0.25 }

func TestChartNegativeBarsHangBelowZeroLine(t *testing.T) {
	bars := chartBars(t, renderChart(t, chartXML(`<c:barChart><c:barDir val="col"/>SER</c:barChart>`, chartSeriesXML("利润", "30", "-20", "10"))))["#A"]
	if len(bars) != 3 {
		t.Fatalf("应有 3 根柱子：%v", bars)
	}
	zero := bars[0].y + bars[0].h
	if !near(bars[1].y, zero) || !near(bars[1].h/bars[0].h, 2.0/3) || !near(bars[2].y+bars[2].h, zero) {
		t.Errorf("负数应从零线 %v 往下画、高度按比例：%v", zero, bars)
	}
}

func TestChartMissingPointsStayInPlace(t *testing.T) {
	full := chartBars(t, renderChart(t, chartXML(`<c:barChart>SER</c:barChart>`, chartSeriesXML("甲", "1", "2", "3"))))["#A"]
	gap := chartBars(t, renderChart(t, chartXML(`<c:barChart>SER</c:barChart>`, chartSeriesXML("甲", "1", "", "3"))))["#A"]
	if len(gap) != 2 || !near(gap[1].x, full[2].x) {
		t.Errorf("第三类的柱子应留在第三类：%v，完整时 %v", gap, full)
	}
	// 折线缺了点就断开。
	line := renderChart(t, chartXML(`<c:lineChart>SER</c:lineChart>`, chartSeriesXML("甲", "1", "2", "", "4", "-5")))
	if strings.Count(line, "<polyline") != 2 || strings.Count(line, "<circle") != 4 {
		t.Errorf("折线应断成两段、4 个点：%s", line)
	}
	table := renderChart(t, chartXML(`<c:scatterChart>SER</c:scatterChart>`, chartSeriesXML("甲", "1", "", "3")))
	if !strings.Contains(table, "<tr><td>类2</td><td></td></tr><tr><td>类3</td><td>3</td></tr>") {
		t.Errorf("摘要表里缺的点应留空：%s", table)
	}
}

func TestChartHorizontalBars(t *testing.T) {
	series := chartSeriesXML("甲", "10", "20", "-5")
	bars := chartBars(t, renderChart(t, chartXML(`<c:barChart><c:barDir val="bar"/>SER</c:barChart>`, series)))["#A"]
	if len(bars) != 3 || !near(bars[1].w, bars[0].w*2) || !near(bars[0].h, bars[1].h) {
		t.Fatalf("条形应横着画、长度按数值：%v", bars)
	}
	if !near(bars[2].x+bars[2].w, bars[0].x) || !near(bars[2].w, bars[0].w/2) {
		t.Errorf("负数应从零线往左画：%v", bars)
	}
	if bars[0].y < bars[1].y || bars[1].y < bars[2].y {
		t.Errorf("默认第一类在最下面：%v", bars)
	}
	reversed := chartBars(t, renderChart(t, chartXML(`<c:barChart><c:barDir val="bar"/>SER</c:barChart><c:catAx><c:scaling><c:orientation val="maxMin"/></c:scaling></c:catAx>`, series)))["#A"]
	if reversed[0].y > reversed[1].y {
		t.Errorf("类别轴反向时第一类在最上面：%v", reversed)
	}
}

func TestChartStackedBars(t *testing.T) {
	one, two := chartSeriesXML("甲", "10", "30"), chartSeriesXML("乙", "20", "-10")
	bars := chartBars(t, renderChart(t, chartXML(`<c:barChart><c:barDir val="col"/><c:grouping val="stacked"/>SER</c:barChart>`, one, two)))
	a, b := bars["#A"], bars["#B"]
	if !near(a[0].x, b[0].x) || !near(b[0].y+b[0].h, a[0].y) || !near(b[0].h, a[0].h*2) {
		t.Errorf("第二个系列应叠在第一个上面：%v %v", a, b)
	}
	if !near(b[1].y, a[1].y+a[1].h) {
		t.Errorf("负数应叠在零线下面：%v %v", a, b)
	}
	bars = chartBars(t, renderChart(t, chartXML(`<c:barChart><c:barDir val="bar"/><c:grouping val="percentStacked"/>SER</c:barChart>`,
		chartSeriesXML("甲", "1", "30"), chartSeriesXML("乙", "3", "10"))))
	a, b = bars["#A"], bars["#B"]
	if !near(a[0].w+b[0].w, a[1].w+b[1].w) || !near(b[0].w, a[0].w*3) || !near(b[0].x, a[0].x+a[0].w) {
		t.Errorf("百分比堆叠时每一类应一样长：%v %v", a, b)
	}
}
