// docgrid_viewport.go 提供虚拟化数据网格的主滚动视口、固定表头与 0 竖线/1px 行横线数据行渲染。
package docgrid

import (
	"fmt"
	"math"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/theme"
)

var (
	dgEmptyBodyStyle    = s.Of(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center))
	dgHostStyle         = s.Of(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Overflow(s.Clip))
	dgHScrollStyle      = s.Of(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Width(s.Fill), s.Height(s.Fill))
	dgVWrapStyle        = s.Of(s.Grow(1), s.Shrink(1), s.MinHeight(0), s.Width(s.Fill), s.Overflow(s.Clip))
	dgVListStyle        = s.Of(s.Width(s.Fill), s.Height(s.Fill))
	dgVListRowStyle     = s.Of(s.Radius(0), s.Padding(0))
	dgHeaderBaseStyle   = s.Of(s.NoShrink(true), s.Height(HeaderHeight), s.BorderWidth(0, 0, 1, 0), s.Align(s.Center))
	dgRowNumCellStyle   = s.Of(s.Width(RowNumColWidth), s.NoShrink(true), s.Padding(0, 10, 0, 8), s.Justify(s.End))
	dgRowNumHeadText    = s.Of(s.FontSize(11.5), s.FontWeight(theme.WeightMedium), s.FontFeatures("tnum"), s.SingleLine(true))
	dgRowNumBodyText    = s.Of(s.FontSize(11.5), s.FontFeatures("tnum"), s.SingleLine(true))
	dgHeaderCellBase    = s.Of(s.NoShrink(true), s.Padding(0, 10), s.Align(s.Center))
	dgHeaderTextBase    = s.Of(s.FontSize(12), s.FontWeight(theme.WeightMedium), s.SingleLine(true))
	dgDataRowBaseStyle  = s.Of(s.Height(RowHeight), s.NoShrink(true), s.Align(s.Center), s.BorderWidth(0, 0, 1, 0))
	dgDataCellStartBase = s.Of(s.NoShrink(true), s.Padding(0, 10), s.Align(s.Center), s.Justify(s.Start))
	dgDataCellEndBase   = s.Of(s.NoShrink(true), s.Padding(0, 10), s.Align(s.Center), s.Justify(s.End))
	dgCellTextBase      = s.Of(s.FontSize(12.5), s.SingleLine(true))
	dgCellNumTextBase   = s.Of(dgCellTextBase, s.FontFeatures("tnum"))
)

func buildGridViewport(
	r ui.Reader[theme.Palette],
	st *State,
	spec Spec,
	tabIdx int,
	tbl TableData,
	colWidths []float32,
	searchMemo *ui.Memo[searchSnapshot],
) {
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	if len(tbl.Headers) == 0 || len(tbl.Rows) == 0 {
		emptyTextFn := func() string {
			if spec.Labels.EmptyTable != nil {
				if txt := spec.Labels.EmptyTable(); txt != "" {
					return txt
				}
			}
			return "Empty"
		}
		ui.Column().Key(spec.Key + "-empty-body").Style(dgEmptyBodyStyle).Children(func() {
			ui.Text(emptyTextFn).Style(s.FontSize(13), s.TextColor(inkFaint))
		})
		return
	}

	var totalW float32
	if tbl.ShowRowNumbers {
		totalW += RowNumColWidth
	}
	for _, w := range colWidths {
		totalW += w
	}

	host := ui.Box().Key(spec.Key + "-grid-host").Style(dgHostStyle)
	hostHoveredSig := ui.NewSignal(false)
	host.OnHover(hostHoveredSig.Set)

	rowStyle := s.Of(
		dgDataRowBaseStyle,
		s.Width(totalW),
		s.Background(s.Transparent),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.BorderColor(cur.LineSoft),
				s.Hover(s.Background(cur.CardHover)),
				theme.HoverAttr(cur.Animating),
			)
		}),
	)

	spans := collectRowSpans(tbl.Rows)

	rowIndices := make([]int, len(tbl.Rows))
	for i := range rowIndices {
		rowIndices[i] = i
	}

	host.Children(func() {
		hsc := ui.ScrollView().Key(spec.Key + "-hscroll").Scrollbars(false).TrackScroll(st.HScroll).Style(dgHScrollStyle)
		overX := layout.AttachNativeHorizontalPhysics(hsc, st.HScroll, layout.NativeScrollHorizontalOptions{})
		hsc.Children(func() {
			ui.Column().Key(spec.Key+"-hinner").Style(
				s.MinWidth(s.Percent(100)),
				s.Width(totalW),
				s.Height(s.Fill),
				ui.LivePose(func() s.Transform {
					rx := float32(math.Round(float64(-overX.Get())))
					if rx == 0 {
						return s.Transform{}
					}
					return s.Transform{X: rx}
				}),
			).Children(func() {
				// 固定列头（0 竖线，仅 1px 底横线）
				buildHeaderRow(r, spec.Key, tbl, colWidths, totalW)

				// 竖向滚动正文：原生 ui.List 固定行高虚拟化 + AttachNativeListPhysics 统一物理与滚动条。
				vwrap := ui.Box().Key(fmt.Sprintf("%s-vwrap-%d", spec.Key, tabIdx)).Style(dgVWrapStyle)
				vwrap.Children(func() {
					listEl := ui.List(rowIndices, func(rIdx int) int { return rIdx }, func(rIdx int, _ ui.ListRow) {
						buildDataRow(r, st, spec.Key, tabIdx, rIdx, tbl, colWidths, spans, rowStyle, inkFaint, searchMemo)
					}).
						RowHeight(RowHeight).
						Overscan(VirtualOverscan).
						RowStyle(dgVListRowStyle)
					listEl.Key(fmt.Sprintf("%s-vlist-%d", spec.Key, tabIdx)).
						Style(dgVListStyle).
						TrackScroll(st.VScroll).
						Scrollbars(false)
					layout.AttachNativeListPhysics(
						fmt.Sprintf("%s-vscroll-%d", spec.Key, tabIdx),
						vwrap,
						listEl.Element,
						st.VScroll,
						layout.NativeScrollOptions{
							TopInset:    4,
							BottomInset: func() float32 { return 10 },
						},
					)
				})
			})
		})
		hscSize := hsc.Size()
		table.HorizontalScrollThumb(
			spec.Key+"-hthumb", st.HScroll,
			func() float32 { return hscSize.Get().Width },
			totalW,
			hostHoveredSig,
			spec.Reduced,
		)
	})
}

func buildHeaderRow(r ui.Reader[theme.Palette], key string, tbl TableData, colWidths []float32, totalW float32) {
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	ui.Row().Key(key+"-hdr").Style(
		dgHeaderBaseStyle,
		s.Width(totalW),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Background(cur.Sidebar), s.BorderColor(cur.LineSoft))
		}),
	).Children(func() {
		if tbl.ShowRowNumbers {
			ui.Row().Style(dgRowNumCellStyle).Children(func() {
				ui.Text("#").Style(dgRowNumHeadText, s.TextColor(inkFaint))
			})
		}
		for i, h := range tbl.Headers {
			ui.Row().Key(fmt.Sprintf("%s-hc-%d", key, i)).Style(dgHeaderCellBase, s.Width(colWidths[i])).Children(func() {
				ui.Text(h).Style(dgHeaderTextBase, s.TextColor(s.Palette.TextMuted)).Tooltip(h)
			})
		}
	})
}

func buildDataRow(
	r ui.Reader[theme.Palette],
	st *State,
	key string,
	tabIdx, rIdx int,
	tbl TableData,
	colWidths []float32,
	spans map[CellPos]rowSpanPart,
	rowStyle s.Attr,
	inkFaint func() s.Color,
	searchMemo *ui.Memo[searchSnapshot],
) {
	rowNum := rIdx + 1
	if rIdx < len(tbl.RowNumbers) && tbl.RowNumbers[rIdx] > 0 {
		rowNum = tbl.RowNumbers[rIdx]
	}
	cells := tbl.Rows[rIdx]
	rowKey := fmt.Sprintf("%s-r-%d-%d", key, tabIdx, rIdx)
	rowEl := ui.Row().Key(rowKey).Style(rowStyle)
	segments, broken := rowLineSegments(spans, tbl, rIdx, colWidths)
	if broken {
		rowEl.Style(s.BorderColor(s.Transparent)) // 留着边框的位置，格子才和别的行对齐
	}
	rowEl.Children(func() {
		if tbl.ShowRowNumbers {
			ui.Row().Style(dgRowNumCellStyle).Children(func() {
				ui.Text(strconv.Itoa(rowNum)).Style(dgRowNumBodyText, s.TextColor(inkFaint))
			})
		}
		for cIdx := 0; cIdx < len(colWidths); cIdx++ {
			pos := CellPos{Row: rIdx, Col: cIdx}
			part, inSpan := spans[pos]
			var cell Cell
			switch {
			case inSpan:
				cell = tbl.Rows[part.anchor.Row][part.anchor.Col]
			case cIdx < len(cells):
				cell = cells[cIdx]
			}
			if cell.MergeCovered {
				continue
			}
			if !inSpan {
				part = rowSpanPart{anchor: pos, count: 1}
			}
			cellW := spanCellWidth(colWidths, cIdx, cell.MergeCols)
			buildDataCell(r, st, fmt.Sprintf("%s-c-%d-%d-%d", key, tabIdx, rIdx, cIdx), part, cell, cellW, inkFaint, searchMemo)
		}
		buildRowLineSegments(r, rowKey, segments)
	})
}

func spanCellWidth(colWidths []float32, startCol, mergeCols int) float32 {
	w := colWidths[startCol]
	if mergeCols <= 1 {
		return w
	}
	limit := min(len(colWidths), startCol+mergeCols)
	for c := startCol + 1; c < limit; c++ {
		w += colWidths[c]
	}
	return w
}

func buildDataCell(
	r ui.Reader[theme.Palette],
	st *State,
	key string,
	part rowSpanPart,
	cell Cell,
	cellW float32,
	inkFaint func() s.Color,
	searchMemo *ui.Memo[searchSnapshot],
) {
	pos := part.anchor
	cellBase := dgDataCellStartBase
	if cell.Numeric {
		cellBase = dgDataCellEndBase
	}
	cellEl := ui.Row().Key(key).Style(
		cellBase,
		s.Width(cellW),
		s.Height(RowHeight),
		s.Overflow(s.Clip),
		s.Cursor(s.CursorPointer),
		s.Dynamic(func() s.Attr {
			cur := r.Get()
			isSelected := st.SelectedCell.Get() == pos
			snap := searchMemo.Get()
			isHit := snap.hitSet[pos]
			isActiveHit := false
			if isHit {
				activePos, _ := resolveSearchTarget(snap, st.SearchMatchIdx.Get())
				isActiveHit = activePos == pos
			}
			switch {
			case isSelected || isActiveHit:
				return s.Of(s.Background(cur.Accent.Alpha(0.18)), part.borderWidth(), s.BorderColor(cur.Accent.Alpha(0.55)))
			case isHit:
				return s.Of(s.Background(cur.Accent.Alpha(0.10)), s.BorderWidth(0))
			default:
				return s.Of(s.Background(s.Transparent), s.BorderWidth(0))
			}
		}),
	).Focusable().OnClick(func() {
		st.SelectedCell.Set(pos)
	})
	cellEl.OnPress(func(down bool) {
		if down {
			cellEl.Focus()
		}
	})
	if cell.Text != "" {
		cellEl.Tooltip(cell.Text)
	}
	textShift, showText := part.textShift()
	cellEl.Children(func() {
		if cell.Text == "" || !showText {
			return
		}
		txtBase := dgCellTextBase
		if cell.Numeric {
			txtBase = dgCellNumTextBase
		}
		if textShift != 0 {
			txtBase = s.Of(txtBase, s.Y(textShift))
		}
		if cell.Null {
			ui.Text(cell.Text).Style(txtBase, s.TextColor(inkFaint))
			return
		}
		ui.Text(cell.Text).Style(txtBase, s.TextColor(s.Palette.Text))
	})
}
