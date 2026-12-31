// chart.go 解析 PPTX 嵌入图表（charts/chart*.xml）：系列、类别、横向与堆叠方式。
package ppt

import (
	"bytes"
	"encoding/xml"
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
	values []float64 // 按数据点序号对位；缺的点是 NaN
}

// value 返回第 i 个类别的值；没有这个点时第二个返回值为 false。
func (s pptChartSeries) value(i int) (float64, bool) {
	if i >= len(s.values) || math.IsNaN(s.values[i]) {
		return 0, false
	}
	return s.values[i], true
}

type pptChartModel struct {
	kind       string // "bar" | "line" | "pie" | "other"
	title      string
	horizontal bool   // 横向条形图
	grouping   string // "" 并排 | "stacked" 堆叠 | "percentStacked" 百分比堆叠
	topDown    bool   // 横向条形图的类别从上往下排；默认从下往上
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
	inTitle, inTitleT, inCatAxis := false, false, false
	var titleBuf strings.Builder
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "catAx", "dateAx":
				inCatAxis = true
			case "orientation":
				if inCatAxis && ooxml.AttrVal(t.Attr, "val") == "maxMin" {
					model.topDown = true
				}
			default:
				inTitle, inTitleT = stepPPTChartStart(dec, model, t, inTitle, inTitleT)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t":
				inTitleT = false
			case "catAx", "dateAx":
				inCatAxis = false
			case "title":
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

func stepPPTChartStart(dec *xml.Decoder, model *pptChartModel, t xml.StartElement, inTitle, inTitleT bool) (bool, bool) {
	switch t.Name.Local {
	case "title":
		return true, inTitleT
	case "t":
		if inTitle {
			return inTitle, true
		}
	case "barChart", "bar3DChart":
		model.kind, model.grouping, model.horizontal = "bar", "", false
	case "lineChart", "line3DChart", "areaChart", "area3DChart":
		model.kind, model.grouping, model.horizontal = "line", "", false
	case "barDir":
		model.horizontal = ooxml.AttrVal(t.Attr, "val") == "bar"
	case "grouping":
		if v := ooxml.AttrVal(t.Attr, "val"); v == "stacked" || v == "percentStacked" {
			model.grouping = v
		}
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
		curIdx  int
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
			case "pt":
				// 空着的数据点不会写出来，所以必须按序号对位，不能按出现次序。
				if idx, ok := ooxml.ParseIntAttr(t.Attr, "idx"); ok {
					curIdx = idx
				}
			case "v":
				inV = true
				curBuf.Reset()
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v":
				if inV {
					applyChartSeriesToken(&ser, &cats, section, curIdx, strings.TrimSpace(curBuf.String()))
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

func applyChartSeriesToken(ser *pptChartSeries, cats *[]string, section string, idx int, val string) {
	if val == "" {
		return
	}
	switch section {
	case "tx":
		if ser.name == "" {
			ser.name = val
		}
	case "cat":
		if idx < 0 || idx >= maxPPTChartCategories {
			return
		}
		for len(*cats) <= idx {
			*cats = append(*cats, "")
		}
		if (*cats)[idx] == "" { // 多级类别先写最里面一级，后面的上级不覆盖它
			(*cats)[idx] = val
		}
	case "val":
		n, err := strconv.ParseFloat(val, 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || idx < 0 || idx >= maxPPTChartCategories {
			return
		}
		for len(ser.values) <= idx {
			ser.values = append(ser.values, math.NaN())
		}
		ser.values[idx] = n
	}
}
