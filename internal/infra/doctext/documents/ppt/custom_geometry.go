// custom_geometry.go 把 DrawingML 自定义形状（custGeom）的路径转成 SVG 路径；认不出的写法只描外框，不填成实心矩形。
package ppt

import (
	"encoding/xml"
	"fmt"
	"math"
	"strconv"
	"strings"

	"plume/internal/infra/doctext/documents/ooxml"
)

// maxPPTPathCommands 限制单个形状的路径命令数，超出的按认不出处理。
const maxPPTPathCommands = 8000

// pptGeomPath 是归一化到 0..100 画布上的一条路径。
type pptGeomPath struct {
	d                string
	noFill, noStroke bool
}

type pptPoint struct{ x, y float64 }

type customGeometryParser struct {
	rect     pptRect
	paths    []pptGeomPath
	d        strings.Builder
	cur      pptGeomPath
	sx, sy   float64 // 路径坐标到 0..100 的比例
	at       pptPoint
	points   []pptPoint
	commands int
	bad      bool
}

// parseCustomGeometry 从 <a:custGeom> 后读到对应结束标签。返回空表示认不出，例如坐标写成了公式名。
func parseCustomGeometry(dec *xml.Decoder, rect pptRect) []pptGeomPath {
	p := &customGeometryParser{rect: rect}
	inPaths := false
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "pathLst" {
				inPaths = true
			} else if inPaths {
				p.onStart(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "pathLst":
				inPaths = false
			case "custGeom":
				if p.bad {
					return nil
				}
				return p.paths
			default:
				if inPaths {
					p.onEnd(t.Name.Local)
				}
			}
		}
	}
}

func (p *customGeometryParser) onStart(t xml.StartElement) {
	switch t.Name.Local {
	case "path":
		p.startPath(t.Attr)
	case "moveTo", "lnTo", "cubicBezTo", "quadBezTo":
		p.points = p.points[:0]
	case "pt":
		x, okX := p.number(t.Attr, "x")
		y, okY := p.number(t.Attr, "y")
		if okX && okY {
			p.points = append(p.points, pptPoint{x, y})
		}
	case "arcTo":
		p.arcTo(t.Attr)
	case "close":
		p.d.WriteString("Z ")
	}
}

func (p *customGeometryParser) startPath(attrs []xml.Attr) {
	p.d.Reset()
	p.cur = pptGeomPath{noFill: ooxml.AttrVal(attrs, "fill") == "none"}
	if v := ooxml.AttrVal(attrs, "stroke"); v == "0" || v == "false" {
		p.cur.noStroke = true
	}
	w, _ := ooxml.ParseInt64Attr(attrs, "w")
	h, _ := ooxml.ParseInt64Attr(attrs, "h")
	width, height := float64(w), float64(h)
	if width <= 0 { // 没写画布大小时，坐标就是形状自身的尺寸
		width = p.rect.cx
	}
	if height <= 0 {
		height = p.rect.cy
	}
	if width <= 0 && height <= 0 {
		p.bad = true
		return
	}
	// 横线或竖线这类形状有一边是 0，另一边的比例照用。
	p.sx, p.sy = 100/max(width, 1), 100/max(height, 1)
}

func (p *customGeometryParser) number(attrs []xml.Attr, name string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(ooxml.AttrVal(attrs, name)), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		p.bad = true
		return 0, false
	}
	return v, true
}

func (p *customGeometryParser) onEnd(local string) {
	switch local {
	case "moveTo":
		p.emit("M", 1)
	case "lnTo":
		p.emit("L", 1)
	case "quadBezTo":
		p.emit("Q", 2)
	case "cubicBezTo":
		p.emit("C", 3)
	case "path":
		if d := strings.TrimSpace(p.d.String()); d != "" && len(p.paths) < 64 {
			p.cur.d = d
			p.paths = append(p.paths, p.cur)
		}
	}
}

func (p *customGeometryParser) emit(command string, want int) {
	if p.commands++; len(p.points) != want || p.commands > maxPPTPathCommands {
		p.bad = true
		return
	}
	p.d.WriteString(command)
	for _, pt := range p.points {
		fmt.Fprintf(&p.d, "%.2f,%.2f ", pt.x*p.sx, pt.y*p.sy)
	}
	p.at = p.points[want-1]
}

// arcTo 从当前点起沿椭圆画弧。文件里的角度以 1/60000 度计、顺时针为正，指的是看上去的方向，要先换成椭圆参数角。
func (p *customGeometryParser) arcTo(attrs []xml.Attr) {
	rx, ok1 := p.number(attrs, "wR")
	ry, ok2 := p.number(attrs, "hR")
	start, ok3 := p.number(attrs, "stAng")
	sweep, ok4 := p.number(attrs, "swAng")
	if p.commands++; !ok1 || !ok2 || !ok3 || !ok4 || p.commands > maxPPTPathCommands {
		p.bad = true
		return
	}
	if rx <= 0 || ry <= 0 || sweep == 0 {
		return
	}
	const unit = math.Pi / 180 / 60000
	sweep = ooxml.ClampFloat(sweep, -21600000, 21600000)
	param := func(angle float64) float64 {
		// 只在一整圈内换算，圈数原样加回，弧才不会反向或缩短。
		base := math.Remainder(angle, 2*math.Pi)
		return angle - base + math.Atan2(rx*math.Sin(base), ry*math.Cos(base))
	}
	from, to := param(start*unit), param((start+sweep)*unit)
	center := pptPoint{p.at.x - rx*math.Cos(from), p.at.y - ry*math.Sin(from)}

	// SVG 的一段弧起止点重合时不画，所以拆成不超过半圈的几段。
	steps := int(math.Ceil(math.Abs(to-from) / (math.Pi * 0.9)))
	direction := 1
	if sweep < 0 {
		direction = 0
	}
	for i := 1; i <= steps; i++ {
		angle := from + (to-from)*float64(i)/float64(steps)
		p.at = pptPoint{center.x + rx*math.Cos(angle), center.y + ry*math.Sin(angle)}
		fmt.Fprintf(&p.d, "A%.2f,%.2f 0 0,%d %.2f,%.2f ", rx*p.sx, ry*p.sy, direction, p.at.x*p.sx, p.at.y*p.sy)
	}
}
