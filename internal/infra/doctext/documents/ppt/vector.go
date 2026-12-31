// vector.go 提供 PPTX 高频预设非矩形几何体与斜线/箭头连接线的静态无脚本 SVG 渲染实现。
package ppt

import (
	"fmt"
	"hash/fnv"
	"math"
	"strings"

	"plume/internal/infra/doctext/documents/ooxml"
)

// pptGeomSVGPaths 将高频 OOXML 非矩形预设几何体映射到 0..100 归一化静态 SVG 路径（零脚本）。
var pptGeomSVGPaths = map[string]string{
	"triangle":                 "M50,2 L98,98 L2,98 Z",
	"rttriangle":               "M2,2 L98,98 L2,98 Z",
	"diamond":                  "M50,2 L98,50 L50,98 L2,50 Z",
	"flowchartdecision":        "M50,2 L98,50 L50,98 L2,50 Z",
	"parallelogram":            "M20,2 L98,2 L80,98 L2,98 Z",
	"flowchartinputoutput":     "M20,2 L98,2 L80,98 L2,98 Z",
	"trapezoid":                "M18,2 L82,2 L98,98 L2,98 Z",
	"flowchartmanualoperation": "M2,2 L98,2 L82,98 L18,98 Z",
	"pentagon":                 "M50,2 L98,38 L80,98 L20,98 L2,38 Z",
	"hexagon":                  "M22,2 L78,2 L98,50 L78,98 L22,98 L2,50 Z",
	"flowchartpreparation":     "M22,2 L78,2 L98,50 L78,98 L22,98 L2,50 Z",
	"octagon":                  "M30,2 L70,2 L98,30 L98,70 L70,98 L30,98 L2,70 L2,30 Z",
	"rightarrow":               "M2,28 L64,28 L64,8 L98,50 L64,92 L64,72 L2,72 Z",
	"leftarrow":                "M98,28 L36,28 L36,8 L2,50 L36,92 L36,72 L98,72 Z",
	"uparrow":                  "M28,98 L28,36 L8,36 L50,2 L92,36 L72,36 L72,98 Z",
	"downarrow":                "M28,2 L28,64 L8,64 L50,98 L92,64 L72,64 L72,2 Z",
	"leftrightarrow":           "M2,50 L26,12 L26,32 L74,32 L74,12 L98,50 L74,88 L74,68 L26,68 L26,88 Z",
	"updownarrow":              "M50,2 L88,26 L68,26 L68,74 L88,74 L50,98 L12,74 L32,74 L32,26 L12,26 Z",
	"chevron":                  "M2,8 L74,8 L98,50 L74,92 L2,92 L24,50 Z",
	"homeplate":                "M2,8 L76,8 L98,50 L76,92 L2,92 Z",
	"notchedrightarrow":        "M2,26 L66,26 L66,8 L98,50 L66,92 L66,74 L2,74 L18,50 Z",
	"star4":                    "M50,2 L62,38 L98,50 L62,62 L50,98 L38,62 L2,50 L38,38 Z",
	"star5":                    "M50,2 L62,36 L98,36 L69,58 L80,94 L50,72 L20,94 L31,58 L2,36 L38,36 Z",
	"plus":                     "M34,2 L66,2 L66,34 L98,34 L98,66 L66,66 L66,98 L34,98 L34,66 L2,66 L2,34 L34,34 Z",
	"mathplus":                 "M36,6 L64,6 L64,36 L94,36 L94,64 L64,64 L64,94 L36,94 L36,64 L6,64 L6,36 L36,36 Z",
	"wedgerectcallout":         "M2,2 L98,2 L98,74 L46,74 L26,98 L30,74 L2,74 Z",
	"wedgeroundrectcallout":    "M2,2 L98,2 L98,74 L46,74 L26,98 L30,74 L2,74 Z",
	"flowchartdocument":        "M2,2 L98,2 L98,80 Q74,64 50,82 T2,82 Z",
	"flowchartmerge":           "M2,2 L98,2 L50,98 Z",
	"flowchartextract":         "M50,2 L98,98 L2,98 Z",
	"cloud":                    "M24,80 C10,80 4,68 8,56 C4,44 12,32 24,32 C30,16 48,12 62,20 C76,16 90,26 90,42 C98,48 98,66 88,74 C82,80 74,80 68,80 Z",
}

func pptGeomSVGPath(geom string) string {
	return pptGeomSVGPaths[strings.ToLower(strings.TrimSpace(geom))]
}

// renderPPTGeomSVG 画出图形轮廓。flip 是翻转用的 CSS 变换，不翻转时为空。
func renderPPTGeomSVG(paths []pptGeomPath, fill pptFill, stroke pptStroke, flip string) string {
	fillVal, defs := fill.color, ""
	if fill.kind == "grad" {
		fillVal, defs = svgLinearGradient(fill)
	}
	if fillVal == "" {
		fillVal = "none"
	}
	strokeVal := "none"
	strokeW := 0.0
	dashAttr := ""
	if !stroke.none && stroke.color != "" {
		strokeVal = stroke.color
		strokeW = ooxml.ClampFloat(stroke.widthPt*1.333, 1.0, 8.0)
		switch stroke.dash {
		case "dashed":
			dashAttr = ` stroke-dasharray="6,4"`
		case "dotted":
			dashAttr = ` stroke-dasharray="2,3"`
		}
	}
	var out strings.Builder
	style := ""
	if flip != "" {
		style = ` style="transform:` + flip + `"`
	}
	out.WriteString(`<svg class="slide-geom-svg"` + style + ` viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">` + defs)
	for _, path := range paths {
		pathFill, pathStroke := fillVal, strokeVal
		if path.noFill {
			pathFill = "none"
		}
		if path.noStroke {
			pathStroke = "none"
		}
		fmt.Fprintf(&out, `<path d="%s" fill="%s" fill-rule="evenodd" stroke="%s" stroke-width="%.1f" vector-effect="non-scaling-stroke"%s/>`,
			path.d, pathFill, pathStroke, strokeW, dashAttr)
	}
	out.WriteString(`</svg>`)
	return out.String()
}

// svgLinearGradient 返回填充引用和渐变定义。编号取自内容：一页里可以有很多个渐变，内容相同的共用编号也不会画错。
func svgLinearGradient(fill pptFill) (ref, defs string) {
	rad := fill.angle * math.Pi / 180
	dx, dy := math.Cos(rad), math.Sin(rad)
	half := (math.Abs(dx) + math.Abs(dy)) / 2 // 斜着渐变时也从一角铺到对角
	var body strings.Builder
	fmt.Fprintf(&body, ` x1="%.3f" y1="%.3f" x2="%.3f" y2="%.3f">`, 0.5-dx*half, 0.5-dy*half, 0.5+dx*half, 0.5+dy*half)
	for _, stop := range fill.stops {
		fmt.Fprintf(&body, `<stop offset="%.1f%%" stop-color="%s"/>`, ooxml.ClampFloat(stop.posPct, 0, 100), stop.color)
	}
	hash := fnv.New64a()
	hash.Write([]byte(body.String())) // fnv 的写入不会出错
	id := fmt.Sprintf("grad-%x", hash.Sum64())
	return "url(#" + id + ")", `<defs><linearGradient id="` + id + `"` + body.String() + `</linearGradient></defs>`
}

func renderPPTLineSVG(posStyle string, r pptRect, col string, wPx float64, dash, headEnd, tailEnd string) string {
	x1, y1, x2, y2 := 0.0, 0.0, 100.0, 100.0
	if r.cy <= r.cx*0.05 {
		x1, y1, x2, y2 = 0, 50, 100, 50
	} else if r.cx <= r.cy*0.05 {
		x1, y1, x2, y2 = 50, 0, 50, 100
	}
	// flipH / flipV 已由调用方 pptBoxPositionCSS 统一输出 scaleX/scaleY 变换，这里不再二次交换端点以免双重翻转相互抵消。
	dashAttr := ""
	if dash == "dashed" {
		dashAttr = ` stroke-dasharray="6,4"`
	} else if dash == "dotted" {
		dashAttr = ` stroke-dasharray="2,3"`
	}
	var heads strings.Builder
	if headEnd != "" {
		heads.WriteString(svgArrowHeadPolygon(x2, y2, x1, y1, col))
	}
	if tailEnd != "" {
		heads.WriteString(svgArrowHeadPolygon(x1, y1, x2, y2, col))
	}
	return fmt.Sprintf(
		`<svg class="slide-el slide-line-svg" style="%s" viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true"><line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="%.1f" vector-effect="non-scaling-stroke"%s/>%s</svg>`,
		posStyle, x1, y1, x2, y2, col, wPx, dashAttr, heads.String(),
	)
}

func svgArrowHeadPolygon(fromX, fromY, tipX, tipY float64, col string) string {
	dx, dy := tipX-fromX, tipY-fromY
	length := math.Hypot(dx, dy)
	if length < 1e-3 {
		return ""
	}
	ux, uy := dx/length, dy/length
	px, py := -uy, ux
	const headLen = 10.0
	const halfW = 5.0
	bx, by := tipX-ux*headLen, tipY-uy*headLen
	return fmt.Sprintf(
		`<polygon points="%.1f,%.1f %.1f,%.1f %.1f,%.1f" fill="%s"/>`,
		tipX, tipY, bx+px*halfW, by+py*halfW, bx-px*halfW, by-py*halfW, col,
	)
}
