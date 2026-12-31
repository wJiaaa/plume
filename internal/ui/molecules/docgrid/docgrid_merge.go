// docgrid_merge.go 绘制跨行合并的单元格：列表按行虚拟化，合并块拆成每行一段来画，各段拼起来看着是一整块。
package docgrid

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// rowSpanPart 说明某一行里的格子是哪个跨行合并块的第几段。
type rowSpanPart struct {
	anchor CellPos // 合并块左上角，文字、选中和搜索命中都认它
	index  int
	count  int
}

func (p rowSpanPart) last() bool { return p.index == p.count-1 }

// textShift 返回这一段里文字的纵向偏移；第二个返回值说明这一段画不画文字。
// 文字在整块里居中：行数为单时落在正中那一段；为双时落在中间两段的交界，两段各画一半。
func (p rowSpanPart) textShift() (float32, bool) {
	mid := p.count / 2
	switch {
	case p.count%2 == 1:
		return 0, p.index == mid
	case p.index == mid-1:
		return RowHeight / 2, true
	case p.index == mid:
		return -RowHeight / 2, true
	}
	return 0, false
}

// borderWidth 返回选中时这一段该描的边（上、右、下、左），各段拼起来是整块的外框。
func (p rowSpanPart) borderWidth() s.Attr {
	var top, bottom float32
	if p.index == 0 {
		top = 1
	}
	if p.last() {
		bottom = 1
	}
	return s.BorderWidth(top, 1, bottom, 1)
}

// collectRowSpans 找出所有跨行合并块，按「行、起始列」登记每一段。
func collectRowSpans(rows [][]Cell) map[CellPos]rowSpanPart {
	var parts map[CellPos]rowSpanPart
	for r, row := range rows {
		for c, cell := range row {
			count := min(cell.MergeRows, len(rows)-r)
			if count <= 1 || cell.MergeCovered {
				continue
			}
			if parts == nil {
				parts = map[CellPos]rowSpanPart{}
			}
			anchor := CellPos{Row: r, Col: c}
			for i := range count {
				parts[CellPos{Row: r + i, Col: c}] = rowSpanPart{anchor: anchor, index: i, count: count}
			}
		}
	}
	return parts
}

// lineSegment 是行底横线要画的一截。
type lineSegment struct{ x, width float32 }

// rowLineSegments 返回一行底部要画的横线：合并块还没结束的列留空，否则横线会穿过合并块。
// 第二个返回值为 false 说明整行照常画一条线。
func rowLineSegments(parts map[CellPos]rowSpanPart, tbl TableData, rIdx int, colWidths []float32) ([]lineSegment, bool) {
	if len(parts) == 0 {
		return nil, false
	}
	var x float32
	if tbl.ShowRowNumbers {
		x = RowNumColWidth
	}
	start, broken := float32(0), false
	var segments []lineSegment
	for c := 0; c < len(colWidths); c++ {
		part, ok := parts[CellPos{Row: rIdx, Col: c}]
		if !ok || part.last() {
			x += colWidths[c]
			continue
		}
		span := max(1, tbl.Rows[part.anchor.Row][part.anchor.Col].MergeCols)
		broken = true
		if x > start {
			segments = append(segments, lineSegment{x: start, width: x - start})
		}
		x += spanCellWidth(colWidths, c, span)
		start = x
		c += span - 1
	}
	if broken && x > start {
		segments = append(segments, lineSegment{x: start, width: x - start})
	}
	return segments, broken
}

func buildRowLineSegments(r ui.Reader[theme.Palette], key string, segments []lineSegment) {
	lineColor := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })
	for i, seg := range segments {
		ui.Box().Key(fmt.Sprintf("%s-line-%d", key, i)).Style(
			s.Position(s.Absolute), s.Left(seg.x), s.Bottom(0), s.Width(seg.width), s.Height(1),
			s.Y(1), // 定位以边框内侧为准，下移一格才和别的行的底边对齐
			s.Background(lineColor),
		)
	}
}
