// shape.go 解析 PPTX 幻灯片/版式 XML 结构树（背景、形状、图片、连接线、表格、图表、SmartArt 与嵌套组合坐标投影）。
package ppt

import (
	"bytes"
	"encoding/xml"
	"math"
	"strings"

	"plume/internal/infra/doctext/documents/ooxml"
)

const (
	maxPPTGroupDepth = 8
	maxPPTPageShapes = 256
)

type pptShape struct {
	kind          string // "shape" | "pic" | "table" | "line" | "chart" | "smartart"
	isTextBox     bool
	phType        string
	phIdx         string
	rect          pptRect
	geom          string
	paths         []pptGeomPath // 自定义形状的轮廓
	unknownGeom   bool          // 自定义形状的轮廓认不出
	fill          pptFill
	stroke        pptStroke
	styleFill     string
	styleLine     string
	styleFont     string
	imgBaseDir    string
	imgRels       map[string]ooxml.Rel
	imgEmbed      string
	vAlign        string
	padSet        bool
	padL, padT    float64
	padR, padB    float64
	paras         []pptTextPara
	table         *pptTable
	chart         *pptChartModel
	smartArtItems []string
}

type pptParsedSlide struct {
	clrMap map[string]string
	bg     pptBackground
	shapes []pptShape
}

func parsePPTSlideXML(data []byte, env pptParseEnv) pptParsedSlide {
	var out pptParsedSlide
	// OOXML 中 clrMapOvr 位于 cSld 之后，需预提取覆盖色表再解析整页形状颜色。
	if ovr := extractPPTClrMap(data); len(ovr) > 0 {
		out.clrMap = ovr
		env.clrMap = ovr
	}
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "bg":
			out.bg = parsePPTBackground(dec, env)
		case "spTree":
			out.shapes = parsePPTShapeContainer(dec, "spTree", env, 0)
		}
	}
	return out
}

func parsePPTBackground(dec *xml.Decoder, env pptParseEnv) pptBackground {
	var bg pptBackground
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			applyPPTBackgroundToken(dec, &bg, t.Name.Local, env)
		case xml.EndElement:
			if t.Name.Local == "bg" {
				return bg
			}
		}
	}
	return bg
}

func applyPPTBackgroundToken(dec *xml.Decoder, bg *pptBackground, local string, env pptParseEnv) {
	switch local {
	case "extLst", "Fallback":
		_ = ooxml.SkipXMLElement(dec, local) // 跳过非标准扩展与回退子树，防背景被误覆盖
	case "solidFill":
		if f := parseDrawingSolidFill(dec, env); f.kind == "solid" {
			bg.fill = f
			bg.darkHint = ooxml.IsColorDark(f.color)
		}
	case "gradFill":
		if f, firstHex := parseDrawingGradFill(dec, env); f.kind == "grad" {
			bg.fill = f
			bg.darkHint = ooxml.IsColorDark(firstHex)
		}
	case "blipFill":
		if embed := parseDrawingBlipFill(dec); embed != "" {
			bg.fill = pptFill{
				kind:       "image",
				imgBaseDir: env.baseDir,
				imgRels:    env.rels,
				imgEmbed:   embed,
			}
		}
	case "bgRef":
		if col := parseDrawingFirstColorIn(dec, "bgRef", env); col != "" && !bg.hasFill() {
			bg.fill = pptFill{kind: "solid", color: col}
			bg.darkHint = ooxml.IsColorDark(col)
		}
	}
}

func parsePPTShapeContainer(dec *xml.Decoder, endTag string, env pptParseEnv, depth int) []pptShape {
	if depth > maxPPTGroupDepth {
		_ = ooxml.SkipXMLElement(dec, endTag) // 超出安全嵌套深度后跳过整棵子树防栈溢出
		return nil
	}
	var shapes []pptShape
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			shapes = appendPPTShapeElement(dec, shapes, t.Name.Local, env, depth)
		case xml.EndElement:
			if t.Name.Local == endTag {
				return shapes
			}
		}
	}
	return shapes
}

func appendPPTShapeElement(dec *xml.Decoder, shapes []pptShape, local string, env pptParseEnv, depth int) []pptShape {
	if local == "Fallback" || local == "extLst" {
		_ = ooxml.SkipXMLElement(dec, local) // 跳过 AlternateContent 兼容回退分支与扩展块
		return shapes
	}
	if len(shapes) >= maxPPTPageShapes {
		_ = ooxml.SkipXMLElement(dec, local) // 超出单页形状上限，截断后续图形保障性能
		return shapes
	}
	switch local {
	case "sp":
		return append(shapes, parsePPTShapeElement(dec, "sp", env, false))
	case "cxnSp":
		return append(shapes, parsePPTShapeElement(dec, "cxnSp", env, true))
	case "pic":
		return append(shapes, parsePPTPicElement(dec, env))
	case "graphicFrame":
		for _, gf := range parsePPTGraphicFrameShapes(dec, env) {
			if len(shapes) >= maxPPTPageShapes {
				break
			}
			shapes = append(shapes, gf)
		}
	case "grpSp":
		for _, ch := range parsePPTGroupShape(dec, env, depth+1) {
			if len(shapes) >= maxPPTPageShapes {
				break
			}
			shapes = append(shapes, ch)
		}
	}
	return shapes
}

func parsePPTGroupShape(dec *xml.Decoder, env pptParseEnv, depth int) []pptShape {
	if depth > maxPPTGroupDepth {
		_ = ooxml.SkipXMLElement(dec, "grpSp") // 超过组合嵌套上限，直接跳过子树
		return nil
	}
	var (
		grpRect, chRect pptRect
		children        []pptShape
	)
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "Fallback", "extLst":
				_ = ooxml.SkipXMLElement(dec, t.Name.Local) // 跳过组内回退与扩展节点
			case "grpSpPr":
				grpRect, chRect = parsePPTGroupXfrm(dec)
			case "sp":
				children = append(children, parsePPTShapeElement(dec, "sp", env, false))
			case "cxnSp":
				children = append(children, parsePPTShapeElement(dec, "cxnSp", env, true))
			case "pic":
				children = append(children, parsePPTPicElement(dec, env))
			case "graphicFrame":
				children = append(children, parsePPTGraphicFrameShapes(dec, env)...)
			case "grpSp":
				children = append(children, parsePPTGroupShape(dec, env, depth+1)...)
			}
		case xml.EndElement:
			if t.Name.Local == "grpSp" {
				projectGroupChildren(children, grpRect, chRect)
				return children
			}
		}
	}
	return children
}

func projectGroupChildren(children []pptShape, grpRect, chRect pptRect) {
	if !grpRect.valid || !chRect.valid || chRect.cx <= 0 || chRect.cy <= 0 {
		return
	}
	sx := grpRect.cx / chRect.cx
	sy := grpRect.cy / chRect.cy
	for i := range children {
		rect := &children[i].rect
		if !rect.valid {
			continue
		}
		rect.x = grpRect.x + (rect.x-chRect.x)*sx
		rect.y = grpRect.y + (rect.y-chRect.y)*sy
		rect.cx *= sx
		rect.cy *= sy
		rect.turnAround(grpRect)
	}
}

// turnAround 让组里的图形跟着整组翻转、旋转：先绕组中心换算位置，再叠加自身的方向。
func (r *pptRect) turnAround(group pptRect) {
	gx, gy := group.x+group.cx/2, group.y+group.cy/2
	dx, dy := r.x+r.cx/2-gx, r.y+r.cy/2-gy
	if group.flipH {
		dx, r.flipH, r.rotDeg = -dx, !r.flipH, -r.rotDeg
	}
	if group.flipV {
		dy, r.flipV, r.rotDeg = -dy, !r.flipV, -r.rotDeg
	}
	if group.rotDeg != 0 {
		sin, cos := math.Sincos(group.rotDeg * math.Pi / 180)
		dx, dy = dx*cos-dy*sin, dx*sin+dy*cos
		r.rotDeg += group.rotDeg
	}
	r.x, r.y = gx+dx-r.cx/2, gy+dy-r.cy/2
}

func parsePPTGroupXfrm(dec *xml.Decoder) (grpRect, chRect pptRect) {
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			applyGroupXfrmAttr(&grpRect, &chRect, t)
		case xml.EndElement:
			if t.Name.Local == "grpSpPr" {
				return grpRect, chRect
			}
		}
	}
	return grpRect, chRect
}

func applyGroupXfrmAttr(grpRect, chRect *pptRect, t xml.StartElement) {
	switch t.Name.Local {
	case "xfrm":
		grpRect.rotDeg, grpRect.flipH, grpRect.flipV = parseXfrmTransformAttrs(t.Attr)
	case "off":
		if x, ok := ooxml.ParseInt64Attr(t.Attr, "x"); ok {
			grpRect.x = float64(x)
		}
		if y, ok := ooxml.ParseInt64Attr(t.Attr, "y"); ok {
			grpRect.y = float64(y)
		}
	case "ext":
		if cx, ok := ooxml.ParseInt64Attr(t.Attr, "cx"); ok && cx > 0 {
			grpRect.cx = float64(cx)
		}
		if cy, ok := ooxml.ParseInt64Attr(t.Attr, "cy"); ok && cy > 0 {
			grpRect.cy = float64(cy)
		}
		grpRect.valid = grpRect.cx > 0 && grpRect.cy > 0
	case "chOff":
		if x, ok := ooxml.ParseInt64Attr(t.Attr, "x"); ok {
			chRect.x = float64(x)
		}
		if y, ok := ooxml.ParseInt64Attr(t.Attr, "y"); ok {
			chRect.y = float64(y)
		}
	case "chExt":
		if cx, ok := ooxml.ParseInt64Attr(t.Attr, "cx"); ok && cx > 0 {
			chRect.cx = float64(cx)
		}
		if cy, ok := ooxml.ParseInt64Attr(t.Attr, "cy"); ok && cy > 0 {
			chRect.cy = float64(cy)
		}
		chRect.valid = chRect.cx > 0 && chRect.cy > 0
	}
}

func parsePPTShapeElement(dec *xml.Decoder, endTag string, env pptParseEnv, isLine bool) pptShape {
	sh := pptShape{kind: "shape"}
	if isLine {
		sh.kind, sh.geom = "line", "line"
	}
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "extLst", "Fallback":
				_ = ooxml.SkipXMLElement(dec, t.Name.Local) // 跳过形状扩展与兼容回退块
			case "cNvSpPr":
				if v := ooxml.AttrVal(t.Attr, "txBox"); v == "1" || strings.EqualFold(v, "true") {
					sh.isTextBox = true
				}
			case "ph":
				sh.phType = ooxml.AttrVal(t.Attr, "type")
				sh.phIdx = ooxml.AttrVal(t.Attr, "idx")
			case "spPr":
				parsePPTShapeProps(dec, &sh, env)
			case "style":
				parsePPTShapeStyleRefs(dec, &sh, env)
			case "txBody":
				parsePPTTxBody(dec, &sh, env)
			}
		case xml.EndElement:
			if t.Name.Local == endTag {
				return sh
			}
		}
	}
	return sh
}

func parsePPTPicElement(dec *xml.Decoder, env pptParseEnv) pptShape {
	sh := pptShape{
		kind:       "pic",
		imgBaseDir: env.baseDir,
		imgRels:    env.rels,
	}
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "extLst", "Fallback":
				_ = ooxml.SkipXMLElement(dec, t.Name.Local) // 跳过图片扩展元数据
			case "ph":
				sh.phType = ooxml.AttrVal(t.Attr, "type")
				sh.phIdx = ooxml.AttrVal(t.Attr, "idx")
			case "blipFill":
				if embed := parseDrawingBlipFill(dec); embed != "" {
					sh.imgEmbed = embed
				}
			case "spPr":
				parsePPTShapeProps(dec, &sh, env)
			}
		case xml.EndElement:
			if t.Name.Local == "pic" {
				return sh
			}
		}
	}
	return sh
}

func parsePPTGraphicFrameShapes(dec *xml.Decoder, env pptParseEnv) []pptShape {
	sh := pptShape{kind: "table"}
	hasTable := false
	chartRelID := ""
	smartArtDataRelID := ""
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "ph":
				sh.phType = ooxml.AttrVal(t.Attr, "type")
				sh.phIdx = ooxml.AttrVal(t.Attr, "idx")
			case "xfrm":
				sh.rect = parseDrawingXfrm(dec, t.Attr)
			case "tbl":
				sh.table = parsePPTTable(dec, env)
				hasTable = true
			case "chart":
				if id := ooxml.AttrVal(t.Attr, "id"); id != "" {
					chartRelID = id
				}
			case "relIds":
				if dm := ooxml.AttrVal(t.Attr, "dm"); dm != "" {
					smartArtDataRelID = dm
				}
			}
		case xml.EndElement:
			if t.Name.Local == "graphicFrame" {
				return finalizeGraphicFrameShapes(sh, hasTable, chartRelID, smartArtDataRelID, env)
			}
		}
	}
	if hasTable {
		return []pptShape{sh}
	}
	return nil
}

func finalizeGraphicFrameShapes(sh pptShape, hasTable bool, chartRelID, smartArtDataRelID string, env pptParseEnv) []pptShape {
	if hasTable {
		return []pptShape{sh}
	}
	if chartRelID != "" {
		return []pptShape{buildPPTChartShape(sh.rect, env, chartRelID)}
	}
	if smartArtDataRelID != "" {
		return buildPPTSmartArtShapes(sh.rect, env, smartArtDataRelID)
	}
	return nil
}

func parsePPTShapeProps(dec *xml.Decoder, sh *pptShape, env pptParseEnv) {
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			applyPPTShapePropToken(dec, sh, t, env)
		case xml.EndElement:
			if t.Name.Local == "spPr" {
				return
			}
		}
	}
}

func applyPPTShapePropToken(dec *xml.Decoder, sh *pptShape, t xml.StartElement, env pptParseEnv) {
	switch t.Name.Local {
	case "extLst", "effectLst":
		_ = ooxml.SkipXMLElement(dec, t.Name.Local) // 忽略特效和扩展节点，避免内部颜色干扰形状填充
	case "xfrm":
		sh.rect = parseDrawingXfrm(dec, t.Attr)
	case "prstGeom":
		sh.geom = ooxml.AttrVal(t.Attr, "prst")
	case "custGeom":
		sh.paths = parseCustomGeometry(dec, sh.rect)
		sh.unknownGeom = len(sh.paths) == 0
	case "noFill":
		sh.fill = pptFill{kind: "none"}
	case "solidFill":
		sh.fill = parseDrawingSolidFill(dec, env)
	case "gradFill":
		f, _ := parseDrawingGradFill(dec, env)
		sh.fill = f
	case "blipFill":
		if embed := parseDrawingBlipFill(dec); embed != "" {
			sh.fill = pptFill{
				kind:       "image",
				imgBaseDir: env.baseDir,
				imgRels:    env.rels,
				imgEmbed:   embed,
			}
		}
	case "ln":
		sh.stroke = parseDrawingLine(dec, t.Attr, env)
	}
}

func parsePPTShapeStyleRefs(dec *xml.Decoder, sh *pptShape, env pptParseEnv) {
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "fillRef":
				idx, _ := ooxml.ParseIntAttr(t.Attr, "idx")
				if col := parseDrawingFirstColorIn(dec, "fillRef", env); idx > 0 && col != "" {
					sh.styleFill = col
				}
			case "lnRef":
				idx, _ := ooxml.ParseIntAttr(t.Attr, "idx")
				if col := parseDrawingFirstColorIn(dec, "lnRef", env); idx > 0 && col != "" {
					sh.styleLine = col
				}
			case "fontRef":
				if col := parseDrawingFirstColorIn(dec, "fontRef", env); col != "" {
					sh.styleFont = col
				}
			}
		case xml.EndElement:
			if t.Name.Local == "style" {
				return
			}
		}
	}
}

func parsePPTTxBody(dec *xml.Decoder, sh *pptShape, env pptParseEnv) {
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "bodyPr":
				applyPPTBodyProps(sh, t.Attr)
			case "p":
				sh.paras = append(sh.paras, parseDrawingParagraph(dec, env))
			}
		case xml.EndElement:
			if t.Name.Local == "txBody" {
				return
			}
		}
	}
}

func applyPPTBodyProps(sh *pptShape, attrs []xml.Attr) {
	switch strings.ToLower(ooxml.AttrVal(attrs, "anchor")) {
	case "ctr":
		sh.vAlign = "center"
	case "b":
		sh.vAlign = "flex-end"
	case "t":
		sh.vAlign = "flex-start"
	}
	if v, ok := ooxml.ParseInt64Attr(attrs, "lIns"); ok && v >= 0 {
		sh.padSet, sh.padL = true, ooxml.ClampFloat(float64(v)/12700.0, 0, 48)
	}
	if v, ok := ooxml.ParseInt64Attr(attrs, "tIns"); ok && v >= 0 {
		sh.padSet, sh.padT = true, ooxml.ClampFloat(float64(v)/12700.0, 0, 48)
	}
	if v, ok := ooxml.ParseInt64Attr(attrs, "rIns"); ok && v >= 0 {
		sh.padSet, sh.padR = true, ooxml.ClampFloat(float64(v)/12700.0, 0, 48)
	}
	if v, ok := ooxml.ParseInt64Attr(attrs, "bIns"); ok && v >= 0 {
		sh.padSet, sh.padB = true, ooxml.ClampFloat(float64(v)/12700.0, 0, 48)
	}
}
