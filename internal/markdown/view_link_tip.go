// view_link_tip.go 负责 Markdown 链接悬停提示的底部默认定位、跨行行带对齐与文件签出口条避让。
package markdown

import (
	"math"

	"github.com/egoist/mygo/ui"
)

type linkTipAnchorKey struct{}

type linkTipAnchorState struct {
	active  bool
	x, y    float32
	rowTop  float32
	rowBot  float32
	wrapped bool
}

type linkTipAnchor struct {
	wrapped   bool
	rowTop    float32
	rowBottom float32
	anchorX   float32
}

// LinkRowBounds 根据链接联合外接框、单行行高与局部纵坐标，返回当前命中的单行纵向区间
// [rowTop, rowBottom) 以及该链接是否跨行折断。
func LinkRowBounds(bounds ui.Rect, lineH, localY float32) (rowTop, rowBottom float32, wrapped bool) {
	if bounds.H <= 0 || lineH <= 0 || bounds.H <= lineH*1.45 {
		return 0, bounds.H, false
	}
	lines := max(2, int(math.Round(float64(bounds.H/lineH))))
	rowH := bounds.H / float32(lines)
	row := int(localY / rowH)
	if row < 0 {
		row = 0
	} else if row >= lines {
		row = lines - 1
	}
	return float32(row) * rowH, float32(row+1) * rowH, true
}

func (st *viewState) linkLineHeight(c *ui.Context, pc *piece) float32 {
	size := st.th.FontSize
	if pc != nil {
		for i := range pc.spans {
			if pc.spans[i].ObjectWidth == 0 && pc.spans[i].Size > 0 {
				size = pc.spans[i].Size
				break
			}
		}
	}
	if size <= 0 {
		size = c.Theme().FontSize
	}
	lh := st.th.LineHeight
	if lh <= 0 {
		lh = 1.5
	}
	return size * lh
}

// showLinkTooltip 在链接旁显示路径或地址提示（默认放底部以对齐 Electron 版），
// 对跨行链接按悬停所在行与片段对齐，并在文件签出口条已显示时优先放到相反一侧或避让出口条高度。
func showLinkTooltip(c *ui.Context, l ui.Element, text string, lineH float32, bar FileActionPlacement) {
	l.Description(text)
	anchor := resolveLinkTipAnchor(l, lineH, bar)
	t := c.Theme()
	gap := t.Space(1.5)
	fill, fg := tooltipInverseColors(t)
	ui.TooltipBase(c, l, func(tip ui.Element) {
		tip.MaxWidth(t.Space(80)).Padding(t.Space(1.25), t.Space(2)).Radius(t.Space(1.25)).
			Background(fill).TextColor(fg).FontSize(t.FontSize - 1)
		tip.Shadow(0, 2, 8, 0, ui.RGBA(0, 0, 0, 0.2))
		tip.Children(func() { ui.Text(c, text) })
		attachLinkTooltip(c, tip, l, gap, bar, anchor)
	})
}

func resolveLinkTipAnchor(l ui.Element, lineH float32, bar FileActionPlacement) linkTipAnchor {
	bounds := l.Bounds()
	if bar.Clearance > 0 {
		rowTop, rowBottom := bar.RowTop, bar.RowBottom
		if !bar.Wrapped {
			rowTop, rowBottom = 0, bounds.H
		}
		return linkTipAnchor{
			wrapped:   bar.Wrapped,
			rowTop:    rowTop,
			rowBottom: rowBottom,
			anchorX:   bar.AnchorX,
		}
	}
	if bounds.H <= 0 || lineH <= 0 || bounds.H <= lineH*1.45 {
		return linkTipAnchor{rowBottom: bounds.H}
	}
	// 仅对实际跨行的普通链接跟踪悬停坐标，避免 99% 单行链接额外开启指针追踪。
	st := ui.Local(l, linkTipAnchorKey{}, func() linkTipAnchorState { return linkTipAnchorState{} })
	if l.Hovered() {
		px, py, _ := l.PointerPosition()
		if !st.active || py < st.rowTop || py >= st.rowBot {
			rt, rb, wrapped := LinkRowBounds(bounds, lineH, py)
			st.active, st.x, st.y, st.rowTop, st.rowBot, st.wrapped = true, px, py, rt, rb, wrapped
		}
		return linkTipAnchor{wrapped: st.wrapped, rowTop: st.rowTop, rowBottom: st.rowBot, anchorX: st.x}
	}
	st.active = false
	rt, rb, wrapped := LinkRowBounds(bounds, lineH, 0)
	return linkTipAnchor{wrapped: wrapped, rowTop: rt, rowBottom: rb, anchorX: 0}
}

func attachLinkTooltip(c *ui.Context, tip, l ui.Element, gap float32, bar FileActionPlacement, anchor linkTipAnchor) {
	t := c.Theme()
	bounds := l.Bounds()
	_, winH := c.Size()
	minRoom := t.FontSize*1.5 + t.Space(4) + gap
	rowTop, rowBottom := float32(0), bounds.H
	if anchor.wrapped {
		rowTop, rowBottom = anchor.rowTop, anchor.rowBottom
	}
	spaceAbove := bounds.Y + rowTop
	spaceBelow := winH - (bounds.Y + rowBottom)

	placeAbove := false
	dist := gap
	if bar.Clearance > 0 {
		if bar.Below {
			if spaceAbove >= minRoom {
				placeAbove = true
			} else {
				dist = bar.Clearance + gap
			}
		} else if spaceBelow < minRoom && spaceBelow < spaceAbove-bar.Clearance {
			placeAbove = true
			dist = bar.Clearance + gap
		}
	}

	if !anchor.wrapped {
		if placeAbove {
			tip.AttachTo(l, ui.AnchorTop, ui.AnchorBottom).Margin(0, 0, dist, 0)
			return
		}
		tip.AttachTo(l, ui.AnchorBottom, ui.AnchorTop).Margin(dist, 0, 0, 0)
		return
	}

	attachWrappedLinkTooltip(tip, l, bounds, anchor, placeAbove, dist, minRoom)
}

func attachWrappedLinkTooltip(tip, l ui.Element, bounds ui.Rect, anchor linkTipAnchor, placeAbove bool, dist, minRoom float32) {
	rightSide := anchor.anchorX > bounds.W/2
	var leftM, rightM float32
	if rightSide {
		rightM = max(float32(0), bounds.W-anchor.anchorX-60)
	} else {
		leftM = max(float32(0), anchor.anchorX-60)
	}

	if placeAbove {
		at, self := ui.AnchorTopLeft, ui.AnchorBottomLeft
		if rightSide {
			at, self = ui.AnchorTopRight, ui.AnchorBottomRight
		}
		if anchor.rowTop > 0 && bounds.Y < minRoom+dist {
			offY := anchor.rowTop - dist
			tip.AttachTo(l, at, self).Margin(max(float32(0), offY), rightM, max(float32(0), -offY), leftM)
			return
		}
		tip.AttachTo(l, at, self).Margin(0, rightM, dist, leftM)
		if anchor.rowTop > 0 {
			tip.Top(anchor.rowTop)
		}
		return
	}

	// 放在命中的最后一行下方：直接锚在 AnchorBottom*，即使首行已滚出视口顶部也保持精准。
	if bounds.H-anchor.rowBottom <= 1 {
		at, self := ui.AnchorBottomLeft, ui.AnchorTopLeft
		if rightSide {
			at, self = ui.AnchorBottomRight, ui.AnchorTopRight
		}
		tip.AttachTo(l, at, self).Margin(dist, rightM, 0, leftM)
		return
	}

	// 放在跨行链接较早一行下方：用同向顶锚加 Top 偏移，避免 AttachTo 压缩 roomAlong 或错误翻转。
	at, self := ui.AnchorTopLeft, ui.AnchorTopLeft
	if rightSide {
		at, self = ui.AnchorTopRight, ui.AnchorTopRight
	}
	tip.AttachTo(l, at, self).Margin(0, rightM, 0, leftM).Top(anchor.rowBottom + dist)
}

func tooltipInverseColors(t *ui.Theme) (fill, text ui.Color) {
	fill, text = t.Inverse, t.InverseText
	if fill == ui.Transparent {
		fill = t.Text
	}
	if text == ui.Transparent {
		text = t.Background
	}
	return fill, text
}
