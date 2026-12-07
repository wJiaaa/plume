// table.go 提供遵循 Satin 表格铁律的通用数据表格原语：0 竖线、1px 行横线、数值 tnum 右对齐与表头区分。
package table

import (
	"fmt"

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
type TableSpec struct {
	Key        string
	Label      string
	Columns    []TableColumn
	RowCount   int
	RowKey     func(row int) string
	RenderCell func(row, col int)
	OnRowClick func(row int)
	EmptyText  string
	Compact    bool
	Reduced    bool
	Scroll     *ui.ScrollState // 非 nil 时启用内部水平滚动与自绘悬浮横滚条
}

// Table 渲染标准 0 竖线、1px 横向分隔线的数据表格，统一圆角卡片外框与悬停行反馈。
func Table(c *ui.Context, p theme.Palette, spec TableSpec) ui.Element {
	padY := float32(9)
	padX := theme.Space12
	fontSize := theme.FontControl
	if spec.Compact {
		padY = theme.Space6
		padX = theme.Space10
		fontSize = theme.FontSmall
	}

	wrap := ui.Column(c.Key(spec.Key)).FillWidth().Radius(p.RCard).Background(p.Card).
		Border(1, p.LineSoft).Clip().Role(ui.RoleList).Label(spec.Label)

	buildBody := func() {
		// 表头：柔和底色 + 1px 底分隔线，严禁列间竖线。
		ui.Row(c.Key(spec.Key+"-head")).FillWidth().Padding(padY, padX).Gap(theme.Space12).
			Background(p.Sidebar).BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).AlignItems(ui.Center).Children(func() {
			for i, col := range spec.Columns {
				cell := tableCellBox(c, fmt.Sprintf("%s-h-%d", spec.Key, i), col)
				cell.Children(func() {
					ui.Text(c, col.Title).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).
						TextColor(p.InkMuted).SingleLine()
				})
			}
		})

		if spec.RowCount <= 0 {
			empty := spec.EmptyText
			if empty == "" {
				empty = "No data"
			}
			ui.Box(c.Key(spec.Key+"-empty")).FillWidth().Padding(theme.Space24, theme.Space16).Center().Children(func() {
				ui.Text(c, empty).FontSize(fontSize).TextColor(p.InkFaint)
			})
			return
		}

		ui.Column(c.Key(spec.Key+"-rows")).FillWidth().Dividers(1, p.LineSoft).Children(func() {
			for r := 0; r < spec.RowCount; r++ {
				rowIdx := r
				rk := fmt.Sprintf("%s-r-%d", spec.Key, r)
				if spec.RowKey != nil {
					if custom := spec.RowKey(r); custom != "" {
						rk = spec.Key + "-r-" + custom
					}
				}
				var rowEl ui.Element
				if spec.OnRowClick != nil {
					btn := ui.ButtonBase(c.Key(rk)).FillWidth().Padding(padY, padX).Cursor(ui.CursorPointer)
					bg := ui.Transparent
					if btn.Hovered() {
						bg = p.CardHover
					}
					p.Hover(btn.Background(bg))
					btn.OnClick(func() { spec.OnRowClick(rowIdx) })
					rowEl = btn
				} else {
					rowEl = ui.Box(c.Key(rk)).FillWidth().Padding(padY, padX)
				}
				rowEl.Children(func() {
					ui.Row(c).FillWidth().Gap(theme.Space12).AlignItems(ui.Center).Children(func() {
						for colIdx, col := range spec.Columns {
							cell := tableCellBox(c, fmt.Sprintf("%s-c-%d", rk, colIdx), col)
							cell.Children(func() {
								if spec.RenderCell != nil {
									spec.RenderCell(rowIdx, colIdx)
								}
							})
						}
					})
				})
			}
		})
	}

	wrap.Children(func() {
		if spec.Scroll == nil {
			buildBody()
			return
		}
		var inner ui.Element
		sc := ui.ScrollHorizontal(c.Key(spec.Key + "-scroll")).FillWidth().Scrollbars(false).TrackScroll(spec.Scroll)
		overX := layout.AttachNativeHorizontalPhysics(c, sc, spec.Scroll, layout.NativeScrollHorizontalOptions{Reduced: spec.Reduced})
		sc.Children(func() {
			inner = ui.Column(c.Key(spec.Key + "-inner")).MinWidthPercent(100)
			if overX != 0 {
				inner.Translate(-overX, 0)
			}
			inner.Children(buildBody)
		})
		HorizontalScrollThumb(c, p, spec.Key+"-hthumb", spec.Scroll, sc.Bounds().W, inner.Bounds().W, wrap.Hovered(), spec.Reduced)
	})
	return wrap
}

func tableCellBox(c *ui.Context, key string, col TableColumn) ui.Element {
	row := ui.Row(c.Key(key)).AlignItems(ui.Center).MinWidth(0)
	if col.Width > 0 {
		row.Width(col.Width).Shrink(0)
	} else {
		grow := col.Grow
		if grow <= 0 {
			grow = 1
		}
		row.Grow(grow)
	}
	switch col.Align {
	case AlignCenter:
		row.Justify(ui.Center)
	case AlignRight:
		row.Justify(ui.End)
	default:
		row.Justify(ui.Start)
	}
	if col.Numeric {
		row.FontFeatures("tnum")
	}
	return row
}
