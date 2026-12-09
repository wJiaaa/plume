// table.go 提供遵循 Satin 表格铁律的通用数据表格原语：0 竖线、1px 行横线、数值 tnum 右对齐与表头区分。
package table

import (
	"fmt"
	"maps"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/theme"
)

// ColumnAlign 定义表格列的水平对齐方式。
type ColumnAlign uint8

const (
	AlignLeft ColumnAlign = iota
	AlignCenter
	AlignRight
)

// TableColumn 定义通用数据表格的一列。
type TableColumn struct {
	Title   string
	Width   float32 // >0 固定宽；<=0 使用 Flex 权重自动分配
	Grow    float32 // Width<=0 时默认 1
	Align   ColumnAlign
	Numeric bool // true 时默认等宽数字（tnum）
}

// TableSpec 描述声明式数据表格的结构、空态与单元格渲染回调。
// 当 RowCountFunc 非空时响应式追踪行数变化；否则使用静态 RowCount。
type TableSpec struct {
	Key          string
	Label        string
	Columns      []TableColumn
	RowCount     int
	RowCountFunc func() int
	RowKey       func(row int) string
	RenderCell   func(row, col int)
	OnRowClick   func(row int)
	EmptyText    string
	Compact      bool
	Reduced      bool
	Scroll       *ui.ScrollState // 非 nil 时启用内部水平滚动与自绘悬浮横滚条
}

var (
	tableWrapBaseStyle  = s.Of(s.Width(s.Fill), s.BorderWidth(1), s.Overflow(s.Clip))
	tableHeadBaseStyle  = s.Of(s.Width(s.Fill), s.Gap(theme.Space12), s.BorderWidth(0, 0, 1, 0), s.Align(s.Center))
	tableHeadTextStyle  = s.Of(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.SingleLine(true))
	tableEmptyBoxStyle  = s.Of(s.Width(s.Fill), s.Padding(theme.Space24, theme.Space16), s.Align(s.Center), s.Justify(s.Center))
	tableRowInnerStyle  = s.Of(s.Width(s.Fill), s.Gap(theme.Space12), s.Align(s.Center))
	tableCellBaseStyle  = s.Of(s.Align(s.Center), s.MinWidth(0))
	tableHScrollStyle   = s.Of(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Width(s.Fill))
	tableScrollMinStyle = s.MinWidth(s.Percent(100))
)

type tableRowItem struct {
	index int
	key   string
}

func makeTableRowItems(prefix string, count int, rowKey func(int) string) []tableRowItem {
	if count <= 0 {
		return nil
	}
	items := make([]tableRowItem, count)
	for r := 0; r < count; r++ {
		rk := fmt.Sprintf("%s-r-%d", prefix, r)
		if rowKey != nil {
			if custom := rowKey(r); custom != "" {
				rk = prefix + "-r-" + custom
			}
		}
		items[r] = tableRowItem{index: r, key: rk}
	}
	return items
}

// Table 渲染标准 0 竖线、1px 横向分隔线的数据表格，统一圆角卡片外框与悬停行反馈。
func Table(spec TableSpec) ui.Element {
	r := theme.Reader()
	themeReduced := theme.ReducedOf(r)
	reducedFn := func() bool { return spec.Reduced || themeReduced() }

	padY := float32(9)
	padX := theme.Space12
	fontSize := theme.FontControl
	if spec.Compact {
		padY = theme.Space6
		padX = theme.Space10
		fontSize = theme.FontSmall
	}

	colStyles := make([]s.Attr, len(spec.Columns))
	for i, col := range spec.Columns {
		colStyles[i] = tableCellStyle(col)
	}
	rowBaseAttr := s.Of(s.Width(s.Fill), s.Padding(padY, padX))
	rowClickAttr := s.Of(
		rowBaseAttr,
		s.Cursor(s.CursorPointer),
		s.Background(s.Transparent),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Hover(s.Background(cur.CardHover)),
				s.Pressed(s.Background(cur.Elevated)),
				theme.HoverAttr(cur.Animating),
			)
		}),
	)

	wrap := applyKey(ui.Column(), spec.Key).Style(
		tableWrapBaseStyle,
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RCard),
				s.Background(cur.Card),
				s.BorderColor(cur.LineSoft),
			)
		}),
	).Role(ui.RoleList).Label(spec.Label)

	renderRow := func(item tableRowItem, indexOf func() int) {
		var rowEl ui.Element
		if spec.OnRowClick != nil {
			rowEl = applyKey(ui.ButtonBase(), item.key).Style(rowClickAttr).OnClick(func() {
				idx := item.index
				if indexOf != nil {
					idx = ui.Untrack(indexOf)
				}
				if idx >= 0 {
					spec.OnRowClick(idx)
				}
			})
		} else {
			rowEl = applyKey(ui.Box(), item.key).Style(rowBaseAttr)
		}
		rowEl.Children(func() {
			ui.Row().Style(tableRowInnerStyle).Children(func() {
				for colIdx := range spec.Columns {
					cell := ui.Row().Key(fmt.Sprintf("%s-c-%d", item.key, colIdx)).Style(colStyles[colIdx])
					cell.Children(func() {
						if spec.RenderCell == nil {
							return
						}
						if indexOf != nil {
							ui.DynamicOn(indexOf, func(idx int) {
								if idx >= 0 {
									spec.RenderCell(idx, colIdx)
								}
							})
							return
						}
						spec.RenderCell(item.index, colIdx)
					})
				}
			})
		})
	}

	renderEmpty := func() {
		empty := spec.EmptyText
		if empty == "" {
			empty = "No data"
		}
		ui.Box().Key(spec.Key + "-empty").Style(tableEmptyBoxStyle).Children(func() {
			ui.Text(empty).Style(s.FontSize(fontSize), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })))
		})
	}

	buildBody := func() {
		// 表头：柔和底色 + 1px 底分隔线，严禁列间竖线。
		ui.Row().Key(spec.Key+"-head").Style(
			tableHeadBaseStyle,
			s.Padding(padY, padX),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Background(cur.Sidebar), s.BorderColor(cur.LineSoft))
			}),
		).Children(func() {
			for i, col := range spec.Columns {
				ui.Row().Key(fmt.Sprintf("%s-h-%d", spec.Key, i)).Style(colStyles[i]).Children(func() {
					ui.Text(col.Title).Style(tableHeadTextStyle, s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })))
				})
			}
		})

		if spec.RowCountFunc != nil {
			rowItems := ui.NewMemoFunc(func() []tableRowItem {
				return makeTableRowItems(spec.Key, spec.RowCountFunc(), spec.RowKey)
			}, slices.Equal)
			rowIndexMap := ui.NewMemoFunc(func() map[string]int {
				items := rowItems.Get()
				m := make(map[string]int, len(items))
				for _, it := range items {
					m[it.key] = it.index
				}
				return m
			}, maps.Equal)
			ui.Show(func() bool { return len(rowItems.Get()) == 0 }, renderEmpty, func() {
				ui.Column().Key(spec.Key + "-rows").Style(s.Width(s.Fill)).Dividers(s.Rule{Width: 1, Color: s.Palette.Border}).Children(func() {
					ui.For(rowItems, func(it tableRowItem) string { return it.key }, func(it tableRowItem) {
						rowKey := it.key
						renderRow(it, func() int {
							if idx, ok := rowIndexMap.Get()[rowKey]; ok {
								return idx
							}
							return -1
						})
					})
				})
			})
			return
		}

		if spec.RowCount <= 0 {
			renderEmpty()
			return
		}
		ui.Column().Key(spec.Key + "-rows").Style(s.Width(s.Fill)).Dividers(s.Rule{Width: 1, Color: s.Palette.Border}).Children(func() {
			for _, it := range makeTableRowItems(spec.Key, spec.RowCount, spec.RowKey) {
				renderRow(it, nil)
			}
		})
	}

	wrap.Children(func() {
		if spec.Scroll == nil {
			buildBody()
			return
		}
		hostHoveredSig := ui.NewSignal(false)
		wrap.OnHover(hostHoveredSig.Set)

		sc := ui.ScrollView().Key(spec.Key + "-scroll").Scrollbars(false).TrackScroll(spec.Scroll).Style(tableHScrollStyle)
		overX := layout.AttachNativeHorizontalPhysics(sc, spec.Scroll, layout.NativeScrollHorizontalOptions{
			Reduced:   spec.Reduced,
			ReducedFn: reducedFn,
		})
		var inner ui.Element
		sc.Children(func() {
			inner = ui.Column().Key(spec.Key+"-inner").Style(
				tableScrollMinStyle,
				ui.LivePose(func() s.Transform {
					ox := overX.Get()
					if ox == 0 {
						return s.Transform{}
					}
					return s.Transform{X: -ox}
				}),
			)
			inner.Children(buildBody)
		})
		scSize := sc.Size()
		innerSize := inner.Size()
		HorizontalScrollThumb(
			spec.Key+"-hthumb", spec.Scroll,
			func() float32 { return scSize.Get().Width },
			func() float32 { return innerSize.Get().Width },
			hostHoveredSig,
			ui.Untrack(reducedFn),
		)
	})
	return wrap
}

func tableCellStyle(col TableColumn) s.Attr {
	attrs := make([]s.Attr, 0, 5)
	attrs = append(attrs, tableCellBaseStyle)
	if col.Width > 0 {
		attrs = append(attrs, s.Width(col.Width), s.NoShrink(true))
	} else {
		grow := col.Grow
		if grow <= 0 {
			grow = 1
		}
		attrs = append(attrs, s.Grow(grow))
	}
	switch col.Align {
	case AlignCenter:
		attrs = append(attrs, s.Justify(s.Center))
	case AlignRight:
		attrs = append(attrs, s.Justify(s.End))
	default:
		attrs = append(attrs, s.Justify(s.Start))
	}
	if col.Numeric {
		attrs = append(attrs, s.FontFeatures("tnum"))
	}
	return s.Of(attrs...)
}

func applyKey(el ui.Element, key string) ui.Element {
	if key != "" {
		el.Key(key)
	}
	return el
}
