// drawing.go 解析 DrawingML 坐标变换、填充、描边、箭头端帽、颜色修饰、富文本段落与表格数据结构。
package ppt

import (
	"encoding/xml"
	"fmt"
	"strings"

	"plume/internal/infra/doctext/documents/ooxml"
)

const (
	maxPPTTableRows = 128
	maxPPTTableCols = 32
)

type pptParseEnv struct {
	za      *ooxml.ZipArchive
	theme   ooxml.ThemeColors
	clrMap  map[string]string
	baseDir string
	rels    map[string]ooxml.Rel
}

type pptRect struct {
	valid        bool
	x, y, cx, cy float64
	rotDeg       float64
	flipH, flipV bool
}

type pptGradStop struct {
	posPct float64
	color  string
}

type pptFill struct {
	kind       string // "" | "unset" | "none" | "solid" | "grad" | "image"
	color      string
	gradient   string        // 矩形背景用的 CSS 渐变
	stops      []pptGradStop // 非矩形图形用 SVG 渐变，和 gradient 是同一份
	angle      float64       // 渐变方向（度），0 从左到右，90 从上到下
	imgBaseDir string
	imgRels    map[string]ooxml.Rel
	imgEmbed   string
}

type pptStroke struct {
	none    bool
	widthPt float64
	color   string
	dash    string
	headEnd string
	tailEnd string
}

type pptTextRun struct {
	text                            string
	bold, italic, underline, strike bool
	boldSet                         bool // 写明了加粗或不加粗，不再沿用母版
	fontSizePt                      float64
	color, fontFamily, href         string
	isBreak                         bool
}

type pptTextPara struct {
	align                       string
	level                       int
	bullet                      string
	autoNumType                 string
	autoNumStart                int
	noBullet                    bool
	spaceBeforePt, spaceAfterPt float64
	runs                        []pptTextRun
}

type pptTableCell struct {
	gridSpan, rowSpan          int
	hMerge, vMerge             bool
	fill, vAlign               string
	bTop, bBottom, bLeft, bRgt string
	paras                      []pptTextPara
}

type pptTable struct {
	colWidths []float64
	rows      [][]pptTableCell
}

func (st pptStroke) cssBorder() string {
	if st.none {
		return "none"
	}
	if st.color == "" {
		return ""
	}
	w := max(st.widthPt, 1.0)
	dash := st.dash
	if dash == "" {
		dash = "solid"
	}
	return fmt.Sprintf("%.1fpx %s %s", ooxml.ClampFloat(w*1.333, 1.0, 8.0), dash, st.color)
}

func parseDrawingParagraph(dec *xml.Decoder, env pptParseEnv) pptTextPara {
	var p pptTextPara
	inPPr, inSpcBef, inSpcAft := false, false, false
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			inPPr, inSpcBef, inSpcAft = stepDrawingParaStart(dec, &p, t, env, inPPr, inSpcBef, inSpcAft)
		case xml.EndElement:
			switch t.Name.Local {
			case "spcBef":
				inSpcBef = false
			case "spcAft":
				inSpcAft = false
			case "pPr":
				inPPr = false
			case "p":
				return p
			}
		}
	}
	return p
}

func stepDrawingParaStart(
	dec *xml.Decoder,
	p *pptTextPara,
	t xml.StartElement,
	env pptParseEnv,
	inPPr, inSpcBef, inSpcAft bool,
) (bool, bool, bool) {
	switch t.Name.Local {
	case "pPr":
		inPPr = true
		if al := ooxml.MapDrawingAlignCSS(ooxml.AttrVal(t.Attr, "algn")); al != "" {
			p.align = al
		}
		if lv, ok := ooxml.ParseIntAttr(t.Attr, "lvl"); ok && lv >= 0 && lv <= 8 {
			p.level = lv
		}
	case "buNone":
		if inPPr {
			p.noBullet = true
		}
	case "buChar":
		if inPPr {
			p.bullet = ooxml.AttrVal(t.Attr, "char")
		}
	case "buAutoNum":
		if inPPr {
			p.autoNumType = ooxml.AttrVal(t.Attr, "type")
			if p.autoNumType == "" {
				p.autoNumType = "arabicPeriod"
			}
			if st, ok := ooxml.ParseIntAttr(t.Attr, "startAt"); ok && st > 0 {
				p.autoNumStart = st
			}
		}
	case "spcBef":
		inSpcBef = inPPr
	case "spcAft":
		inSpcAft = inPPr
	case "spcPts":
		if v, ok := ooxml.ParseIntAttr(t.Attr, "val"); ok && v >= 0 {
			if inSpcBef {
				p.spaceBeforePt = float64(v) / 100.0
			} else if inSpcAft {
				p.spaceAfterPt = float64(v) / 100.0
			}
		}
	case "r", "fld":
		p.runs = append(p.runs, parseDrawingRun(dec, t.Name.Local, env))
	case "br":
		p.runs = append(p.runs, pptTextRun{isBreak: true})
	case "oMath", "oMathPara":
		p.runs = append(p.runs, parseDrawingMath(dec, t.Name.Local)...)
	}
	return inPPr, inSpcBef, inSpcAft
}

// parseDrawingMath 把公式读成普通文字，几个公式各占一行。
func parseDrawingMath(dec *xml.Decoder, local string) []pptTextRun {
	var runs []pptTextRun
	for i, line := range strings.Split(ooxml.ReadMathText(dec, local), "\n") {
		if i > 0 {
			runs = append(runs, pptTextRun{isBreak: true})
		}
		runs = append(runs, pptTextRun{text: line})
	}
	return runs
}

func parseDrawingRun(dec *xml.Decoder, endTag string, env pptParseEnv) pptTextRun {
	var r pptTextRun
	inRPr, inT := false, false
	var buf strings.Builder
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			inRPr, inT = stepDrawingRunStart(dec, &r, t, env, inRPr, inT)
		case xml.EndElement:
			switch t.Name.Local {
			case "rPr":
				inRPr = false
			case "t":
				inT = false
			case endTag:
				r.text = buf.String()
				return r
			}
		case xml.CharData:
			if inT {
				buf.Write(t)
			}
		}
	}
	r.text = buf.String()
	return r
}

func stepDrawingRunStart(dec *xml.Decoder, r *pptTextRun, t xml.StartElement, env pptParseEnv, inRPr, inT bool) (bool, bool) {
	switch t.Name.Local {
	case "rPr":
		inRPr = true
		applyDrawingRunProps(r, t.Attr)
	case "solidFill":
		if inRPr {
			if f := parseDrawingSolidFill(dec, env); f.kind == "solid" {
				r.color = f.color
			}
		}
	case "latin", "ea":
		if inRPr && r.fontFamily == "" {
			if name := ooxml.SanitizeCSSFontName(ooxml.AttrVal(t.Attr, "typeface")); name != "" {
				r.fontFamily = name
			}
		}
	case "hlinkClick":
		if inRPr {
			if rel, ok := env.rels[ooxml.AttrVal(t.Attr, "id")]; ok {
				r.href = ooxml.SafeHyperlink(rel.Target)
			}
		}
	case "t":
		inT = true
	}
	return inRPr, inT
}

func applyDrawingRunProps(r *pptTextRun, attrs []xml.Attr) {
	if b := ooxml.AttrVal(attrs, "b"); b != "" {
		r.boldSet, r.bold = true, b == "1" || strings.EqualFold(b, "true")
	}
	if it := ooxml.AttrVal(attrs, "i"); it == "1" || strings.EqualFold(it, "true") {
		r.italic = true
	}
	if u := strings.ToLower(ooxml.AttrVal(attrs, "u")); u != "" && u != "none" {
		r.underline = true
	}
	if st := strings.ToLower(ooxml.AttrVal(attrs, "strike")); st != "" && st != "nostrike" {
		r.strike = true
	}
	if sz, ok := ooxml.ParseIntAttr(attrs, "sz"); ok && sz > 0 {
		r.fontSizePt = float64(sz) / 100.0
	}
}

func parsePPTTable(dec *xml.Decoder, env pptParseEnv) *pptTable {
	tbl := &pptTable{}
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "gridCol":
				if w, ok := ooxml.ParseInt64Attr(t.Attr, "w"); ok && w > 0 && len(tbl.colWidths) < maxPPTTableCols {
					tbl.colWidths = append(tbl.colWidths, float64(w))
				}
			case "tr":
				if len(tbl.rows) < maxPPTTableRows {
					tbl.rows = append(tbl.rows, parsePPTTableRow(dec, env))
				} else {
					_ = ooxml.SkipXMLElement(dec, "tr") // 超过幻灯片表格行数上限，跳过尾部行防膨胀
				}
			}
		case xml.EndElement:
			if t.Name.Local == "tbl" {
				return tbl
			}
		}
	}
	return tbl
}

func parsePPTTableRow(dec *xml.Decoder, env pptParseEnv) []pptTableCell {
	var cells []pptTableCell
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "tc" && len(cells) < maxPPTTableCols {
				cells = append(cells, parsePPTTableCell(dec, t.Attr, env))
			}
		case xml.EndElement:
			if t.Name.Local == "tr" {
				return cells
			}
		}
	}
	return cells
}

func parsePPTTableCell(dec *xml.Decoder, attrs []xml.Attr, env pptParseEnv) pptTableCell {
	cell := initPPTTableCell(attrs)
	inTcPr := false
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			inTcPr = stepPPTTableCellStart(dec, &cell, t, env, inTcPr)
		case xml.EndElement:
			switch t.Name.Local {
			case "tcPr":
				inTcPr = false
			case "tc":
				return cell
			}
		}
	}
	return cell
}

func initPPTTableCell(attrs []xml.Attr) pptTableCell {
	cell := pptTableCell{gridSpan: 1, rowSpan: 1}
	if gs, ok := ooxml.ParseIntAttr(attrs, "gridSpan"); ok && gs > 1 {
		cell.gridSpan = min(gs, maxPPTTableCols)
	}
	if rs, ok := ooxml.ParseIntAttr(attrs, "rowSpan"); ok && rs > 1 {
		cell.rowSpan = min(rs, maxPPTTableRows)
	}
	if hm := ooxml.AttrVal(attrs, "hMerge"); hm == "1" || strings.EqualFold(hm, "true") {
		cell.hMerge = true
	}
	if vm := ooxml.AttrVal(attrs, "vMerge"); vm == "1" || strings.EqualFold(vm, "true") {
		cell.vMerge = true
	}
	return cell
}

func stepPPTTableCellStart(dec *xml.Decoder, cell *pptTableCell, t xml.StartElement, env pptParseEnv, inTcPr bool) bool {
	switch t.Name.Local {
	case "tcPr":
		inTcPr = true
		switch strings.ToLower(ooxml.AttrVal(t.Attr, "anchor")) {
		case "ctr":
			cell.vAlign = "middle"
		case "b":
			cell.vAlign = "bottom"
		}
	case "solidFill":
		if inTcPr {
			if f := parseDrawingSolidFill(dec, env); f.kind == "solid" {
				cell.fill = f.color
			}
		}
	case "lnT", "lnB", "lnL", "lnR":
		if inTcPr {
			css := parseDrawingLineNamed(dec, t.Name.Local, t.Attr, env).cssBorder()
			switch t.Name.Local {
			case "lnT":
				cell.bTop = css
			case "lnB":
				cell.bBottom = css
			case "lnL":
				cell.bLeft = css
			case "lnR":
				cell.bRgt = css
			}
		}
	case "p":
		cell.paras = append(cell.paras, parseDrawingParagraph(dec, env))
	}
	return inTcPr
}

func parseDrawingXfrm(dec *xml.Decoder, attrs []xml.Attr) pptRect {
	var r pptRect
	r.rotDeg, r.flipH, r.flipV = parseXfrmTransformAttrs(attrs)
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "off":
				if x, ok := ooxml.ParseInt64Attr(t.Attr, "x"); ok {
					r.x = float64(x)
				}
				if y, ok := ooxml.ParseInt64Attr(t.Attr, "y"); ok {
					r.y = float64(y)
				}
			case "ext":
				if cx, ok := ooxml.ParseInt64Attr(t.Attr, "cx"); ok && cx >= 0 {
					r.cx = float64(cx)
				}
				if cy, ok := ooxml.ParseInt64Attr(t.Attr, "cy"); ok && cy >= 0 {
					r.cy = float64(cy)
				}
				r.valid = r.cx > 0 || r.cy > 0
			}
		case xml.EndElement:
			if t.Name.Local == "xfrm" {
				return r
			}
		}
	}
	return r
}

func parseXfrmTransformAttrs(attrs []xml.Attr) (rotDeg float64, flipH, flipV bool) {
	if rot, ok := ooxml.ParseInt64Attr(attrs, "rot"); ok && rot != 0 {
		rotDeg = float64(rot) / 60000.0
	}
	if v := ooxml.AttrVal(attrs, "flipH"); v == "1" || strings.EqualFold(v, "true") {
		flipH = true
	}
	if v := ooxml.AttrVal(attrs, "flipV"); v == "1" || strings.EqualFold(v, "true") {
		flipV = true
	}
	return rotDeg, flipH, flipV
}
