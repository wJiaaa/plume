// render.go 将解析后的 PPT 形状、图片、连接线、文本段落与表格渲染为响应式百分比定位与 cqw 缩放的安全 HTML。
package ppt

import (
	"fmt"
	"html"
	"strings"

	"plume/internal/infra/doctext/documents/ooxml"
)

func renderPPTShapeHTML(st *ooxml.HTMLRenderState, deck *pptDeckContext, layout *pptLayoutInfo, sh pptShape, lazyImg, darkBG bool) string {
	sh = inheritPlaceholderProps(layout, sh)
	switch sh.kind {
	case "pic":
		return renderPPTPicHTML(st, deck, sh, lazyImg)
	case "table":
		return renderPPTTableHTML(deck, sh, darkBG)
	case "line":
		return renderPPTLineHTML(deck, sh)
	case "chart":
		return renderPPTChartHTML(deck, sh)
	case "smartart":
		return renderPPTSmartArtCardHTML(deck, sh)
	default:
		return renderPPTTextShapeHTML(st, deck, layout, sh, lazyImg, darkBG)
	}
}

func inheritPlaceholderProps(layout *pptLayoutInfo, sh pptShape) pptShape {
	if sh.rect.valid || (sh.phType == "" && sh.phIdx == "") {
		return sh
	}
	ph, ok := layout.lookupPlaceholder(sh.phType, sh.phIdx)
	if !ok {
		return sh
	}
	if ph.rect.valid {
		sh.rect = ph.rect
	}
	if sh.fill.kind == "" && ph.fill.kind != "" {
		sh.fill = ph.fill
	}
	if sh.stroke.color == "" && !sh.stroke.none && ph.stroke.color != "" {
		sh.stroke = ph.stroke
	}
	if sh.vAlign == "" && ph.vAlign != "" {
		sh.vAlign = ph.vAlign
	}
	return sh
}

func renderPPTPicHTML(st *ooxml.HTMLRenderState, deck *pptDeckContext, sh pptShape, lazyImg bool) string {
	res := ooxml.ResolveEmbeddedImageDetailed(st, sh.imgBaseDir, sh.imgRels, sh.imgEmbed)
	if res.URI == "" {
		if res.OmittedReason == "" {
			return ""
		}
		if !sh.rect.valid {
			return `<div class="slide-placeholder">` + html.EscapeString(res.OmittedReason) + `</div>`
		}
		return `<div class="slide-el slide-placeholder" style="` + pptBoxPositionCSS(deck, sh.rect) + `">` + html.EscapeString(res.OmittedReason) + `</div>`
	}
	imgAttrs := `decoding="async"`
	if lazyImg {
		imgAttrs = `loading="lazy" decoding="async"`
	}
	if !sh.rect.valid {
		return `<img class="slide-img" ` + imgAttrs + ` src="` + res.URI + `" alt="">`
	}
	boxStyle := pptBoxPositionCSS(deck, sh.rect)
	if b := sh.stroke.cssBorder(); b != "" && b != "none" {
		boxStyle += ";border:" + b
	}
	if radius := pptGeomRadiusCSS(sh.geom); radius != "" {
		boxStyle += ";border-radius:" + radius
	}
	return `<div class="slide-el slide-pic" style="` + boxStyle + `"><img ` + imgAttrs + ` src="` + res.URI + `" alt=""></div>`
}

func renderPPTLineHTML(deck *pptDeckContext, sh pptShape) string {
	if !sh.rect.valid || sh.stroke.none {
		return ""
	}
	col := sh.stroke.color
	if col == "" {
		col = sh.styleLine
	}
	if col == "" {
		col = "#94A3B8"
	}
	wPx := ooxml.ClampFloat(sh.stroke.widthPt*1.333, 1.0, 8.0)
	dash := sh.stroke.dash
	if dash == "" {
		dash = "solid"
	}
	pos := pptBoxPositionCSS(deck, sh.rect)
	isDiagonal := sh.rect.cx > 4 && sh.rect.cy > 4 && sh.rect.cx/sh.rect.cy < 20 && sh.rect.cy/sh.rect.cx < 20
	if isDiagonal || sh.stroke.headEnd != "" || sh.stroke.tailEnd != "" {
		return renderPPTLineSVG(pos, sh.rect, col, wPx, dash, sh.stroke.headEnd, sh.stroke.tailEnd)
	}
	if sh.rect.cy <= sh.rect.cx {
		return fmt.Sprintf(`<div class="slide-el slide-line" style="%s;height:0;border-top:%.1fpx %s %s"></div>`, pos, wPx, dash, col)
	}
	return fmt.Sprintf(`<div class="slide-el slide-line" style="%s;width:0;border-left:%.1fpx %s %s"></div>`, pos, wPx, dash, col)
}

func resolveShapeDefaultTextStyle(layout *pptLayoutInfo, sh pptShape) pptTextLevelStyle {
	defStyle := layout.defaultTextStyleFor(sh.phType)
	if ph, ok := layout.lookupPlaceholder(sh.phType, sh.phIdx); ok {
		if ph.fontSizePt > 0 {
			defStyle.fontSizePt = ph.fontSizePt
		}
		if ph.color != "" {
			defStyle.color = ph.color
		}
		if ph.boldSet {
			defStyle.bold = ph.bold
		}
		if ph.align != "" {
			defStyle.align = ph.align
		}
	}
	if sh.styleFont != "" && defStyle.color == "" {
		defStyle.color = sh.styleFont
	}
	return defStyle
}

func renderPPTTextShapeHTML(st *ooxml.HTMLRenderState, deck *pptDeckContext, layout *pptLayoutInfo, sh pptShape, lazyImg, darkBG bool) string {
	defStyle := resolveShapeDefaultTextStyle(layout, sh)
	fallbackFill := sh.styleFill
	if sh.isTextBox {
		// PowerPoint 文本框（txBox="1"）默认透明，不回落主题 fillRef。
		fallbackFill = ""
	}
	fillCSS, fillImgURI, shapeDark := resolvePPTFillStyle(st, sh.fill, fallbackFill)
	stroke := effectivePPTShapeStroke(sh)
	if sh.unknownGeom {
		// 画不出真实轮廓就只描外框；填成实心矩形会盖住旁边的内容。
		stroke = outlineOnlyStroke(stroke, sh.fill, fillCSS)
		fillCSS, fillImgURI = "", ""
	}
	effectiveDark := darkBG
	if fillCSS != "" {
		effectiveDark = shapeDark
	}
	textHTML := renderPPTParagraphsHTML(deck, sh.paras, defStyle, effectiveDark)
	hasVisualBox := fillCSS != "" || fillImgURI != "" || (!stroke.none && stroke.color != "")
	if textHTML == "" && !hasVisualBox {
		return ""
	}
	if !sh.rect.valid {
		return `<div class="slide-flow-block">` + textHTML + `</div>`
	}

	paths := sh.paths
	if d := pptGeomSVGPath(sh.geom); d != "" {
		paths = []pptGeomPath{{d: d}}
	}
	useGeomSVG := len(paths) > 0 && fillImgURI == ""
	flip := pptFlipCSS(sh.rect)
	sh.rect.flipH, sh.rect.flipV = false, false // 只翻转轮廓和底图，字不跟着镜像
	styles := buildPPTTextShapeStyles(deck, sh, fillCSS, stroke, useGeomSVG, effectiveDark)

	var inner strings.Builder
	if useGeomSVG {
		fill := pptFill{kind: "solid", color: fillCSS}
		if sh.fill.kind == "grad" {
			fill = sh.fill
		}
		inner.WriteString(renderPPTGeomSVG(paths, fill, stroke, flip))
	}
	if fillImgURI != "" {
		attrs := `decoding="async"`
		if lazyImg {
			attrs = `loading="lazy" decoding="async"`
		}
		if flip != "" {
			attrs += ` style="transform:` + flip + `"`
		}
		inner.WriteString(`<img class="slide-shape-bg" ` + attrs + ` src="` + fillImgURI + `" alt="">`)
	}
	if textHTML != "" {
		inner.WriteString(`<div class="slide-tx">` + textHTML + `</div>`)
	}
	return `<div class="slide-el slide-shape" style="` + strings.Join(styles, ";") + `">` + inner.String() + `</div>`
}

func buildPPTTextShapeStyles(deck *pptDeckContext, sh pptShape, fillCSS string, stroke pptStroke, useGeomSVG, effectiveDark bool) []string {
	styles := []string{pptBoxPositionCSS(deck, sh.rect)}
	if !useGeomSVG {
		styles = appendPPTBoxVisualStyles(styles, sh.geom, fillCSS, stroke)
	}
	if sh.vAlign != "" {
		styles = append(styles, "justify-content:"+sh.vAlign)
	}
	if sh.padSet {
		sw := max(deck.slideWidthPt(), 320.0)
		styles = append(styles, fmt.Sprintf(
			"padding:%.2fcqw %.2fcqw %.2fcqw %.2fcqw",
			sh.padT/sw*100.0, sh.padR/sw*100.0, sh.padB/sw*100.0, sh.padL/sw*100.0,
		))
	}
	if effectiveDark {
		styles = append(styles, "color:#F8FAFC")
	}
	return styles
}

// outlineOnlyStroke 返回只描外框时用的线：图形自己有描边就用它，没有就用填充色画一条细线。
func outlineOnlyStroke(stroke pptStroke, fill pptFill, fillCSS string) pptStroke {
	if !stroke.none && stroke.color != "" {
		return stroke
	}
	if fill.kind == "grad" {
		fillCSS = fill.stops[0].color
	}
	return pptStroke{color: fillCSS, widthPt: 1}
}

func effectivePPTShapeStroke(sh pptShape) pptStroke {
	stroke := sh.stroke
	if !stroke.none && stroke.color == "" && !sh.isTextBox && sh.styleLine != "" {
		stroke.color = sh.styleLine
	}
	return stroke
}

func appendPPTBoxVisualStyles(styles []string, geom, fillCSS string, stroke pptStroke) []string {
	if fillCSS != "" {
		styles = append(styles, "background:"+fillCSS)
	}
	if b := stroke.cssBorder(); b != "" && b != "none" {
		styles = append(styles, "border:"+b)
	}
	if radius := pptGeomRadiusCSS(geom); radius != "" {
		styles = append(styles, "border-radius:"+radius)
	}
	return styles
}

func renderPPTParagraphsHTML(deck *pptDeckContext, paras []pptTextPara, def pptTextLevelStyle, darkSurface bool) string {
	var out strings.Builder
	sw := max(deck.slideWidthPt(), 320.0)
	autoSeq := map[int]int{}
	for _, p := range paras {
		line, hasText := renderPPTRunsHTML(p.runs, sw, def, darkSurface)
		if !hasText {
			continue
		}
		pStyles := buildPPTParaStyles(p, def, sw)
		prefix := resolvePPTParaBulletPrefix(p, autoSeq)
		if len(pStyles) > 0 {
			out.WriteString(`<p class="slide-p" style="` + strings.Join(pStyles, ";") + `">` + prefix + line + `</p>`)
		} else {
			out.WriteString(`<p class="slide-p">` + prefix + line + `</p>`)
		}
	}
	return out.String()
}

func buildPPTParaStyles(p pptTextPara, def pptTextLevelStyle, sw float64) []string {
	var pStyles []string
	align := p.align
	if align == "" {
		align = def.align
	}
	if align != "" && align != "left" {
		pStyles = append(pStyles, "text-align:"+align)
	}
	if p.level > 0 {
		pStyles = append(pStyles, fmt.Sprintf("padding-left:%.2fcqw", float64(min(p.level, 5))*1.8))
	}
	if p.spaceBeforePt > 0 {
		pStyles = append(pStyles, fmt.Sprintf("margin-top:%.2fcqw", ooxml.ClampFloat(p.spaceBeforePt/sw*100.0, 0, 5)))
	}
	if p.spaceAfterPt > 0 {
		pStyles = append(pStyles, fmt.Sprintf("margin-bottom:%.2fcqw", ooxml.ClampFloat(p.spaceAfterPt/sw*100.0, 0, 5)))
	}
	return pStyles
}

func resolvePPTParaBulletPrefix(p pptTextPara, autoSeq map[int]int) string {
	if p.noBullet {
		return ""
	}
	if p.autoNumType != "" {
		n := autoSeq[p.level]
		if n == 0 {
			n = max(1, p.autoNumStart)
		} else {
			n++
		}
		autoSeq[p.level] = n
		return `<span class="slide-bullet">` + html.EscapeString(ooxml.FormatListOrdinal(p.autoNumType, n)+".") + `</span>`
	}
	if p.bullet != "" {
		return `<span class="slide-bullet">` + html.EscapeString(p.bullet) + `</span>`
	}
	return ""
}

func renderPPTRunsHTML(runs []pptTextRun, sw float64, def pptTextLevelStyle, darkSurface bool) (string, bool) {
	var line strings.Builder
	hasText := false
	for _, r := range runs {
		if r.isBreak {
			line.WriteString("<br>")
			continue
		}
		if r.text == "" {
			continue
		}
		hasText = true
		line.WriteString(formatSinglePPTRun(r, sw, def, darkSurface))
	}
	return line.String(), hasText
}

func formatSinglePPTRun(r pptTextRun, sw float64, def pptTextLevelStyle, darkSurface bool) string {
	chunk := html.EscapeString(r.text)
	if r.bold || (def.bold && !r.boldSet) {
		chunk = "<strong>" + chunk + "</strong>"
	}
	if r.italic {
		chunk = "<em>" + chunk + "</em>"
	}
	if r.underline {
		chunk = "<u>" + chunk + "</u>"
	}
	if r.strike {
		chunk = "<s>" + chunk + "</s>"
	}
	var rStyles []string
	szPt := r.fontSizePt
	if szPt <= 0 {
		szPt = def.fontSizePt
	}
	if szPt > 0 {
		cqw := ooxml.ClampFloat(szPt/sw*100.0, 0.85, 14.0)
		fbPx := ooxml.ClampFloat(szPt*0.85, 10, 44)
		rStyles = append(rStyles, fmt.Sprintf("font-size:%.0fpx;font-size:clamp(8px,%.2fcqw,64px)", fbPx, cqw))
	}
	col := r.color
	if col == "" {
		col = def.color
	}
	if col != "" && !(darkSurface && ooxml.IsColorDark(col) && r.color == "") {
		rStyles = append(rStyles, "color:"+col)
	}
	if r.fontFamily != "" {
		rStyles = append(rStyles, "font-family:'"+r.fontFamily+"',-apple-system,BlinkMacSystemFont,\"PingFang SC\",\"Microsoft YaHei\",sans-serif")
	}
	if len(rStyles) > 0 {
		chunk = `<span style="` + strings.Join(rStyles, ";") + `">` + chunk + `</span>`
	}
	if r.href != "" {
		chunk = `<a href="` + html.EscapeString(r.href) + `">` + chunk + `</a>`
	}
	return chunk
}

func renderPPTTableHTML(deck *pptDeckContext, sh pptShape, darkBG bool) string {
	if sh.table == nil || len(sh.table.rows) == 0 {
		return ""
	}
	var out strings.Builder
	out.WriteString(`<table class="slide-tbl">`)
	writePPTTableColGroup(&out, sh.table.colWidths)
	out.WriteString("<tbody>")
	defText := pptTextLevelStyle{fontSizePt: 13}
	for _, row := range sh.table.rows {
		out.WriteString("<tr>")
		for _, cell := range row {
			if cell.hMerge || cell.vMerge {
				continue
			}
			writePPTTableCellHTML(&out, deck, cell, defText, darkBG)
		}
		out.WriteString("</tr>")
	}
	out.WriteString("</tbody></table>")
	if !sh.rect.valid {
		return `<div class="slide-flow-block">` + out.String() + `</div>`
	}
	return `<div class="slide-el slide-tbl-wrap" style="` + pptBoxPositionCSS(deck, sh.rect) + `">` + out.String() + `</div>`
}

func writePPTTableColGroup(out *strings.Builder, colWidths []float64) {
	if len(colWidths) == 0 {
		return
	}
	total := 0.0
	for _, w := range colWidths {
		total += w
	}
	if total <= 0 {
		return
	}
	out.WriteString("<colgroup>")
	for _, w := range colWidths {
		fmt.Fprintf(out, `<col style="width:%.2f%%">`, w*100.0/total)
	}
	out.WriteString("</colgroup>")
}

func writePPTTableCellHTML(out *strings.Builder, deck *pptDeckContext, cell pptTableCell, defText pptTextLevelStyle, darkBG bool) {
	var cs []string
	cellDark := darkBG
	if cell.fill != "" {
		cs = append(cs, "background-color:"+cell.fill)
		cellDark = ooxml.IsColorDark(cell.fill)
		if cellDark {
			cs = append(cs, "color:#F8FAFC")
		}
	}
	if cell.vAlign != "" {
		cs = append(cs, "vertical-align:"+cell.vAlign)
	}
	if cell.bTop != "" {
		cs = append(cs, "border-top:"+cell.bTop)
	}
	if cell.bBottom != "" {
		cs = append(cs, "border-bottom:"+cell.bBottom)
	}
	if cell.bLeft != "" {
		cs = append(cs, "border-left:"+cell.bLeft)
	}
	if cell.bRgt != "" {
		cs = append(cs, "border-right:"+cell.bRgt)
	}
	out.WriteString("<td")
	if cell.gridSpan > 1 {
		fmt.Fprintf(out, ` colspan="%d"`, cell.gridSpan)
	}
	if cell.rowSpan > 1 {
		fmt.Fprintf(out, ` rowspan="%d"`, cell.rowSpan)
	}
	if len(cs) > 0 {
		out.WriteString(` style="` + strings.Join(cs, ";") + `"`)
	}
	out.WriteByte('>')
	out.WriteString(renderPPTParagraphsHTML(deck, cell.paras, defText, cellDark))
	out.WriteString("</td>")
}

func resolvePPTFillStyle(st *ooxml.HTMLRenderState, fill pptFill, fallbackSolid string) (css, imgURI string, isDark bool) {
	switch fill.kind {
	case "none":
		return "", "", false
	case "solid":
		return fill.color, "", ooxml.IsColorDark(fill.color)
	case "grad":
		return fill.gradient, "", false
	case "image":
		uri := ooxml.ResolveEmbeddedImageFrom(st, fill.imgBaseDir, fill.imgRels, fill.imgEmbed)
		return "", uri, false
	default:
		if fallbackSolid != "" {
			return fallbackSolid, "", ooxml.IsColorDark(fallbackSolid)
		}
		return "", "", false
	}
}

func pptBoxPositionCSS(deck *pptDeckContext, r pptRect) string {
	left := ooxml.ClampFloat(r.x/deck.slideW*100.0, -25, 125)
	top := ooxml.ClampFloat(r.y/deck.slideH*100.0, -25, 125)
	width := ooxml.ClampFloat(r.cx/deck.slideW*100.0, 0.2, 140)
	height := ooxml.ClampFloat(r.cy/deck.slideH*100.0, 0.2, 140)
	base := fmt.Sprintf("left:%.3f%%;top:%.3f%%;width:%.3f%%;height:%.3f%%", left, top, width, height)
	var xforms []string
	if r.rotDeg != 0 {
		xforms = append(xforms, fmt.Sprintf("rotate(%.1fdeg)", r.rotDeg))
	}
	if flip := pptFlipCSS(r); flip != "" {
		xforms = append(xforms, flip)
	}
	if len(xforms) > 0 {
		base += ";transform:" + strings.Join(xforms, " ")
	}
	return base
}

func pptFlipCSS(r pptRect) string {
	switch {
	case r.flipH && r.flipV:
		return "scaleX(-1) scaleY(-1)"
	case r.flipH:
		return "scaleX(-1)"
	case r.flipV:
		return "scaleY(-1)"
	}
	return ""
}

func pptGeomRadiusCSS(geom string) string {
	switch strings.ToLower(strings.TrimSpace(geom)) {
	case "ellipse", "oval":
		return "50%"
	case "roundrect", "round1rect", "round2samerec", "round2diagrect", "sniproundrect":
		return "1.2cqw"
	case "flowchartterminator":
		return "999px"
	default:
		return ""
	}
}
