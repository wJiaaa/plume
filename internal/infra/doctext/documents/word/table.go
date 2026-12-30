// table.go 实现 Word OOXML 表格的两遍解析与渲染，还原 gridSpan/vMerge 合并单元格、列宽、边框与底纹。
package word

import (
	"encoding/xml"
	"fmt"
	"strings"

	"plume/internal/infra/doctext/documents/ooxml"
)

const (
	maxWordTableDepth = 6
	maxWordTableCols  = 128
)

type wordCellMargin struct {
	topSet, bottomSet, leftSet, rightSet bool
	topPt, bottomPt, leftPt, rightPt     float64
}

func mergeOptFloat(dstSet *bool, dstVal *float64, srcSet bool, srcVal float64) {
	if srcSet {
		*dstSet, *dstVal = true, srcVal
	}
}

func (m wordCellMargin) mergeOver(base wordCellMargin) wordCellMargin {
	out := base
	mergeOptFloat(&out.topSet, &out.topPt, m.topSet, m.topPt)
	mergeOptFloat(&out.bottomSet, &out.bottomPt, m.bottomSet, m.bottomPt)
	mergeOptFloat(&out.leftSet, &out.leftPt, m.leftSet, m.leftPt)
	mergeOptFloat(&out.rightSet, &out.rightPt, m.rightSet, m.rightPt)
	return out
}

func applyWordCellMarginSide(m *wordCellMargin, local string, attrs []xml.Attr) {
	w, ok := ooxml.ParseIntAttr(attrs, "w")
	if !ok || w < 0 {
		return
	}
	pt := ooxml.ClampFloat(float64(w)/20.0, 0, 36)
	switch local {
	case "top":
		m.topSet, m.topPt = true, pt
	case "bottom":
		m.bottomSet, m.bottomPt = true, pt
	case "left", "start":
		m.leftSet, m.leftPt = true, pt
	case "right", "end":
		m.rightSet, m.rightPt = true, pt
	}
}

type wordTableCell struct {
	gridSpan int
	vMerge   string // "" | "restart" | "continue"
	rowSpan  int
	skip     bool
	widthDxa int
	fill     string
	vAlign   string
	borders  wordBorders
	margin   wordCellMargin
	bodyHTML string
}

type wordTableRow struct {
	isHeader bool
	heightPt float64
	cells    []*wordTableCell
}

type wordTableModel struct {
	styleID  string
	align    string
	borders  wordBorders
	cellMar  wordCellMargin
	gridCols []int
	rows     []*wordTableRow
}

func parseAndRenderWordTable(dec *xml.Decoder, st *ooxml.HTMLRenderState, sheet *wordStyleSheet, depth int) (string, error) {
	if depth > maxWordTableDepth {
		if err := ooxml.SkipXMLElement(dec, "tbl"); err != nil {
			return "", err
		}
		return "", nil
	}
	tbl, err := collectWordTable(dec, st, sheet, depth)
	if err != nil {
		return "", err
	}
	return renderWordTableHTML(tbl, sheet), nil
}

func collectWordTable(dec *xml.Decoder, st *ooxml.HTMLRenderState, sheet *wordStyleSheet, depth int) (*wordTableModel, error) {
	tbl := &wordTableModel{}
	inTblPr, inTblBdr, inTblMar := false, false, false
	for tokCnt := 1; ; tokCnt++ {
		if tokCnt&1023 == 0 {
			if err := ooxml.CheckCtx(st.Ctx); err != nil {
				return nil, err
			}
		}
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			var stepErr error
			inTblPr, inTblBdr, inTblMar, stepErr = stepWordTableStart(dec, st, sheet, tbl, t, depth, inTblPr, inTblBdr, inTblMar)
			if stepErr != nil {
				return nil, stepErr
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "tblBorders":
				inTblBdr = false
			case "tblCellMar":
				inTblMar = false
			case "tblPr":
				inTblPr = false
			case "tbl":
				return tbl, nil
			}
		}
	}
	return tbl, nil
}

func stepWordTableStart(
	dec *xml.Decoder,
	st *ooxml.HTMLRenderState,
	sheet *wordStyleSheet,
	tbl *wordTableModel,
	t xml.StartElement,
	depth int,
	inTblPr, inTblBdr, inTblMar bool,
) (bool, bool, bool, error) {
	switch t.Name.Local {
	case "tblPr":
		return true, inTblBdr, inTblMar, nil
	case "tblStyle":
		if inTblPr {
			tbl.styleID = ooxml.AttrVal(t.Attr, "val")
		}
	case "jc":
		if inTblPr {
			tbl.align = ooxml.MapWordAlignCSS(ooxml.AttrVal(t.Attr, "val"))
		}
	case "tblBorders":
		if inTblPr {
			return inTblPr, true, inTblMar, nil
		}
	case "tblCellMar":
		if inTblPr {
			return inTblPr, inTblBdr, true, nil
		}
	case "gridCol":
		if w, ok := ooxml.ParseIntAttr(t.Attr, "w"); ok && w > 0 && len(tbl.gridCols) < maxWordTableCols {
			tbl.gridCols = append(tbl.gridCols, w)
		}
	case "tr":
		row, err := collectWordTableRow(dec, st, sheet, depth)
		if err != nil {
			return inTblPr, inTblBdr, inTblMar, err
		}
		if len(tbl.rows) < ooxml.MaxRows {
			tbl.rows = append(tbl.rows, row)
		}
	default:
		if inTblBdr {
			applyWordBorderSide(&tbl.borders, t.Name.Local, t.Attr, wordThemeOf(sheet))
		} else if inTblMar {
			applyWordCellMarginSide(&tbl.cellMar, t.Name.Local, t.Attr)
		}
	}
	return inTblPr, inTblBdr, inTblMar, nil
}

func collectWordTableRow(dec *xml.Decoder, st *ooxml.HTMLRenderState, sheet *wordStyleSheet, depth int) (*wordTableRow, error) {
	row := &wordTableRow{}
	inTrPr := false
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "trPr":
				inTrPr = true
			case "tblHeader":
				if inTrPr && !ooxml.IsOff(t.Attr) {
					row.isHeader = true
				}
			case "trHeight":
				if inTrPr {
					if v, ok := ooxml.ParseIntAttr(t.Attr, "val"); ok && v > 0 {
						row.heightPt = ooxml.ClampFloat(float64(v)/20.0, 8, 400)
					}
				}
			case "tc":
				cell, err := collectWordTableCell(dec, st, sheet, depth)
				if err != nil {
					return nil, err
				}
				if len(row.cells) < maxWordTableCols {
					row.cells = append(row.cells, cell)
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "trPr":
				inTrPr = false
			case "tr":
				return row, nil
			}
		}
	}
	return row, nil
}

type wordCellCollector struct {
	st      *ooxml.HTMLRenderState
	sheet   *wordStyleSheet
	depth   int
	cell    *wordTableCell
	body    strings.Builder
	inTcPr  bool
	inTcBdr bool
	inTcMar bool
}

func (c *wordCellCollector) onStart(dec *xml.Decoder, t xml.StartElement) error {
	switch t.Name.Local {
	case "tcPr":
		c.inTcPr = true
	case "tcBorders":
		if c.inTcPr {
			c.inTcBdr = true
		}
	case "tcMar":
		if c.inTcPr {
			c.inTcMar = true
		}
	case "gridSpan", "vMerge", "tcW", "shd", "vAlign":
		if c.inTcPr {
			applyWordCellPropAttr(c.cell, t, wordThemeOf(c.sheet))
		}
	case "p":
		pHTML, _, _, err := parseWordParagraph(dec, c.st, c.sheet, true)
		if err != nil {
			return err
		}
		if c.st.OutputLen()+c.body.Len()+len(pHTML) > c.st.OutputLimit {
			return ooxml.ErrOutputTooLarge
		}
		c.body.WriteString(pHTML)
	case "tbl":
		nested, err := parseAndRenderWordTable(dec, c.st, c.sheet, c.depth+1)
		if err != nil {
			return err
		}
		if c.st.OutputLen()+c.body.Len()+len(nested) > c.st.OutputLimit {
			return ooxml.ErrOutputTooLarge
		}
		c.body.WriteString(nested)
	default:
		if c.inTcBdr {
			applyWordBorderSide(&c.cell.borders, t.Name.Local, t.Attr, wordThemeOf(c.sheet))
		} else if c.inTcMar {
			applyWordCellMarginSide(&c.cell.margin, t.Name.Local, t.Attr)
		}
	}
	return nil
}

func applyWordCellPropAttr(cell *wordTableCell, t xml.StartElement, th ooxml.ThemeColors) {
	switch t.Name.Local {
	case "gridSpan":
		if n, ok := ooxml.ParseIntAttr(t.Attr, "val"); ok && n >= 1 {
			cell.gridSpan = min(n, maxWordTableCols)
		}
	case "vMerge":
		if strings.EqualFold(strings.TrimSpace(ooxml.AttrVal(t.Attr, "val")), "restart") {
			cell.vMerge = "restart"
		} else {
			cell.vMerge = "continue"
		}
	case "tcW":
		if strings.EqualFold(ooxml.AttrVal(t.Attr, "type"), "dxa") {
			if w, ok := ooxml.ParseIntAttr(t.Attr, "w"); ok && w > 0 {
				cell.widthDxa = w
			}
		}
	case "shd":
		if fill := parseWordShading(t.Attr, th); fill != "" {
			cell.fill = fill
		}
	case "vAlign":
		switch strings.ToLower(strings.TrimSpace(ooxml.AttrVal(t.Attr, "val"))) {
		case "center":
			cell.vAlign = "middle"
		case "bottom":
			cell.vAlign = "bottom"
		case "top":
			cell.vAlign = "top"
		}
	}
}

func collectWordTableCell(dec *xml.Decoder, st *ooxml.HTMLRenderState, sheet *wordStyleSheet, depth int) (*wordTableCell, error) {
	col := &wordCellCollector{
		st:    st,
		sheet: sheet,
		depth: depth,
		cell:  &wordTableCell{gridSpan: 1, rowSpan: 1},
	}
	for tokCnt := 1; ; tokCnt++ {
		if tokCnt&1023 == 0 {
			if err := ooxml.CheckCtx(st.Ctx); err != nil {
				return nil, err
			}
		}
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if err := col.onStart(dec, t); err != nil {
				return nil, err
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "tcBorders":
				col.inTcBdr = false
			case "tcMar":
				col.inTcMar = false
			case "tcPr":
				col.inTcPr = false
			case "tc":
				col.cell.bodyHTML = col.body.String()
				return col.cell, nil
			}
		}
	}
	col.cell.bodyHTML = col.body.String()
	return col.cell, nil
}

func computeWordTableMergeGeometry(tbl *wordTableModel) ([][]int, int) {
	totalCols := len(tbl.gridCols)
	rowColStarts := make([][]int, len(tbl.rows))
	activeVMerge := map[int]*wordTableCell{}
	for rIdx, row := range tbl.rows {
		col := 0
		rowColStarts[rIdx] = make([]int, len(row.cells))
		bumped := map[*wordTableCell]bool{}
		for cIdx, cell := range row.cells {
			rowColStarts[rIdx][cIdx] = col
			span := max(1, cell.gridSpan)
			applyCellVMergeState(activeVMerge, bumped, cell, col, span)
			col += span
		}
		totalCols = max(totalCols, col)
	}
	return rowColStarts, totalCols
}

func applyCellVMergeState(activeVMerge map[int]*wordTableCell, bumped map[*wordTableCell]bool, cell *wordTableCell, col, span int) {
	switch cell.vMerge {
	case "restart":
		cell.rowSpan = 1
		for k := col; k < col+span; k++ {
			activeVMerge[k] = cell
		}
	case "continue":
		if anchor := activeVMerge[col]; anchor != nil {
			if !bumped[anchor] {
				anchor.rowSpan++
				bumped[anchor] = true
			}
			cell.skip = true
		}
	default:
		for k := col; k < col+span; k++ {
			delete(activeVMerge, k)
		}
	}
}

func tableHasExplicitBorders(tbl *wordTableModel, effBorders wordBorders) bool {
	if effBorders.hasAny() {
		return true
	}
	for _, r := range tbl.rows {
		for _, c := range r.cells {
			if c.borders.hasAny() {
				return true
			}
		}
	}
	return false
}

func renderWordTableHTML(tbl *wordTableModel, sheet *wordStyleSheet) string {
	if tbl == nil || len(tbl.rows) == 0 {
		return "<table><tbody></tbody></table>"
	}
	baseStyle := sheet.resolveTableStyle(tbl.styleID)
	effBorders := tbl.borders.mergeOver(baseStyle.borders)
	effCellMar := tbl.cellMar.mergeOver(baseStyle.cellMar)
	hasExplicitBorders := tableHasExplicitBorders(tbl, effBorders)
	rowColStarts, totalCols := computeWordTableMergeGeometry(tbl)

	var out strings.Builder
	tblCls := ""
	if hasExplicitBorders {
		tblCls = ` class="doc-tbl-styled"`
	}
	tblStyle := ""
	if tbl.align == "center" {
		tblStyle = ` style="margin-left:auto;margin-right:auto"`
	} else if tbl.align == "right" {
		tblStyle = ` style="margin-left:auto;margin-right:0"`
	}
	out.WriteString("<table" + tblCls + tblStyle + ">")
	writeWordTableColGroup(&out, tbl.gridCols)
	out.WriteString("<tbody>")

	rowCount := len(tbl.rows)
	for rIdx, row := range tbl.rows {
		writeWordTableRowHTML(&out, row, rIdx, rowCount, rowColStarts[rIdx], totalCols, effBorders, effCellMar, baseStyle.cellFill, hasExplicitBorders)
	}
	out.WriteString("</tbody></table>")
	return out.String()
}

func writeWordTableRowHTML(
	out *strings.Builder,
	row *wordTableRow,
	rIdx, rowCount int,
	colStarts []int,
	totalCols int,
	effBorders wordBorders,
	effCellMar wordCellMargin,
	defaultFill string,
	hasExplicitBorders bool,
) {
	if row.heightPt > 0 {
		fmt.Fprintf(out, `<tr style="height:%.1fpt">`, row.heightPt)
	} else {
		out.WriteString("<tr>")
	}
	for cIdx, cell := range row.cells {
		if cell.skip {
			continue
		}
		tag := "td"
		if row.isHeader {
			tag = "th"
		}
		startCol := colStarts[cIdx]
		endCol := startCol + max(1, cell.gridSpan)
		endRow := rIdx + max(1, cell.rowSpan)
		styleStr := buildWordCellStyle(cell, effBorders, effCellMar, defaultFill, hasExplicitBorders, rIdx == 0, endRow >= rowCount, startCol == 0, endCol >= totalCols)
		out.WriteByte('<')
		out.WriteString(tag)
		if cell.gridSpan > 1 {
			fmt.Fprintf(out, ` colspan="%d"`, cell.gridSpan)
		}
		if cell.rowSpan > 1 {
			fmt.Fprintf(out, ` rowspan="%d"`, cell.rowSpan)
		}
		if styleStr != "" {
			out.WriteString(` style="` + styleStr + `"`)
		}
		out.WriteByte('>')
		out.WriteString(cell.bodyHTML)
		out.WriteString("</" + tag + ">")
	}
	out.WriteString("</tr>")
}

func writeWordTableColGroup(out *strings.Builder, gridCols []int) {
	if len(gridCols) == 0 {
		return
	}
	total := 0
	for _, w := range gridCols {
		total += w
	}
	if total <= 0 {
		return
	}
	out.WriteString("<colgroup>")
	for _, w := range gridCols {
		pct := float64(w) * 100.0 / float64(total)
		fmt.Fprintf(out, `<col style="width:%.2f%%">`, pct)
	}
	out.WriteString("</colgroup>")
}

func buildWordCellStyle(
	cell *wordTableCell,
	tblBorders wordBorders,
	tblMar wordCellMargin,
	defaultFill string,
	hasExplicitBorders bool,
	isTopRow, isBottomRow, isLeftCol, isRightCol bool,
) string {
	var parts []string
	fill := cell.fill
	if fill == "" {
		fill = defaultFill
	}
	if fill != "" {
		parts = append(parts, "background-color:"+fill)
	}
	if cell.vAlign != "" && cell.vAlign != "top" {
		parts = append(parts, "vertical-align:"+cell.vAlign)
	}
	mar := cell.margin.mergeOver(tblMar)
	if mar.topSet || mar.bottomSet || mar.leftSet || mar.rightSet {
		tPt, rPt, bPt, lPt := 4.5, 7.5, 4.5, 7.5
		if mar.topSet {
			tPt = mar.topPt
		}
		if mar.rightSet {
			rPt = mar.rightPt
		}
		if mar.bottomSet {
			bPt = mar.bottomPt
		}
		if mar.leftSet {
			lPt = mar.leftPt
		}
		parts = append(parts, fmt.Sprintf("padding:%.1fpt %.1fpt %.1fpt %.1fpt", tPt, rPt, bPt, lPt))
	}
	if hasExplicitBorders {
		parts = appendWordCellBorderCSS(parts, cell.borders, tblBorders, isTopRow, isBottomRow, isLeftCol, isRightCol)
	}
	return strings.Join(parts, ";")
}

func appendWordCellBorderCSS(parts []string, cb, tb wordBorders, isTop, isBot, isLeft, isRight bool) []string {
	if v := resolveCellEdgeBorder(cb.top, tb.top, tb.insideH, isTop).cssValue(); v != "" {
		parts = append(parts, "border-top:"+v)
	}
	if v := resolveCellEdgeBorder(cb.bottom, tb.bottom, tb.insideH, isBot).cssValue(); v != "" {
		parts = append(parts, "border-bottom:"+v)
	}
	if v := resolveCellEdgeBorder(cb.left, tb.left, tb.insideV, isLeft).cssValue(); v != "" {
		parts = append(parts, "border-left:"+v)
	}
	if v := resolveCellEdgeBorder(cb.right, tb.right, tb.insideV, isRight).cssValue(); v != "" {
		parts = append(parts, "border-right:"+v)
	}
	return parts
}

func resolveCellEdgeBorder(cellEdge, outerEdge, innerEdge wordBorder, isOuter bool) wordBorder {
	if cellEdge.set {
		return cellEdge
	}
	if isOuter && outerEdge.set {
		return outerEdge
	}
	if !isOuter && innerEdge.set {
		return innerEdge
	}
	return wordBorder{}
}

func wordThemeOf(sheet *wordStyleSheet) ooxml.ThemeColors {
	if sheet == nil {
		return ooxml.NewDefaultThemeColors()
	}
	return sheet.theme
}
