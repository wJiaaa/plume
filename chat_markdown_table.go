// chat_markdown_table.go 实现支持流式列宽生长、右对齐数值与自定义横向滚动条的 Markdown 表格渲染。
package main

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/locales"
	"plume/internal/markdown"
)

type tableColWidthKey struct {
	gen int
	col int
}

type tableGrowState struct {
	wasStreaming bool
	peakCols     []float32
	lastWrapped  bool
	wrapGen      int
}

// buildMarkdownTable 对齐旧 Plume MarkdownTable.tsx + growing-width.ts + markdown.css：
// - 外框 1px solid line + 6px 圆角画在撑满栏宽的外层容器上，仅表头底边有横线与行间轻分隔线；
// - 默认不换行，未溢出时按比例铺满外框，溢出时在框内横向滚动并绘制底边悬停细横滚滑块；
// - 单元格交由 markdown.MeasureCell / RenderCell 渲染，保留完整行内格式、可点击链接、文件芯片、悬停预览、右键菜单与流式逐字淡入，数值用 tabular-nums；
// - 流式阶段列宽只增不缩并按 200ms easePlumeOut 平滑过渡，静态历史表格直接按计算宽排版不播动画。
func (a *app) buildMarkdownTable(c *ui.Context, d *parser.Document, tableIdx int, p palette, msgID int) {
	b := d.Block(tableIdx)
	cols := len(b.Align)
	if cols == 0 {
		return
	}
	th := a.replyMarkdownTheme(p)
	tableKey := fmt.Sprintf("%d:%d", msgID, b.Start)
	wrapped := a.mdTableWrap[tableKey]
	reduced := a.reduceMotion(c)
	streaming := markdown.StreamingActive(c)

	type rowData struct {
		header bool
		cells  []int
	}

	colWidths := make([]float32, cols)
	var rows []rowData
	const padX, padY float32 = 11, 6
	const minCellW = 2*padX + 2
	for r := tableIdx + 1; r < b.Next; r = d.Block(r).Next {
		rb := d.Block(r)
		cells := make([]int, cols)
		for k := range cells {
			cells[k] = -1
		}
		k := 0
		for cell := r + 1; cell < rb.Next && k < cols; cell = d.Block(cell).Next {
			w := markdown.MeasureCell(c, cell, rb.Header)
			cells[k] = cell
			colWidths[k] = max(colWidths[k], w+2*padX+2)
			k++
		}
		rows = append(rows, rowData{header: rb.Header, cells: cells})
	}
	if len(rows) == 0 {
		return
	}
	for k := range colWidths {
		if colWidths[k] < minCellW {
			colWidths[k] = minCellW
		}
	}

	wrapBox := ui.Box(c.Key("mdtbl-wrap-"+tableKey)).FillWidth().Margin(2, 0).
		Radius(p.rSM).Border(1, p.line).Clip()
	hovered := wrapBox.Hovered()
	// 扣除左右各 1px 边框，得到表格内容区的实际可用宽度。
	availW := max(float32(0), wrapBox.LayoutBounds().W-2)
	if availW <= 0 {
		// 首次挂载尚未提交几何宽，只补请求一次帧以读取真实可用宽度，避免隐藏节点空转。
		if probed := ui.Local(wrapBox, "mdtbl-probed", func() bool { return false }); probed != nil && !*probed {
			*probed = true
			c.AnimationFrame()
		}
	}

	// 对齐 Electron growing-width.ts：流式未换行时记忆每列历史最大宽并用 AnimateTo 平滑增长；
	// 静态历史表格不触发动画，减少动态效果或切换换行时立即落位。
	displayWidths := colWidths
	growing := false
	gs := ui.Local(wrapBox, "mdtbl-grow", func() tableGrowState { return tableGrowState{} })
	if wrapped || reduced {
		if gs.wasStreaming || gs.lastWrapped != wrapped {
			gs.wrapGen++
		}
		gs.wasStreaming = false
		gs.peakCols = nil
		gs.lastWrapped = wrapped
	} else if streaming || gs.wasStreaming {
		if gs.lastWrapped != wrapped {
			gs.wrapGen++
			gs.peakCols = nil
		}
		targetWidths := colWidths
		if streaming {
			gs.wasStreaming = true
			if len(gs.peakCols) != cols {
				gs.wrapGen++
				gs.peakCols = append(gs.peakCols[:0], colWidths...)
			} else {
				for k := range colWidths {
					gs.peakCols[k] = max(gs.peakCols[k], colWidths[k])
				}
			}
			targetWidths = gs.peakCols
		}
		displayWidths = make([]float32, cols)
		anim := ui.Animation{Duration: plumeDurationBase, Ease: easePlumeOut}
		anyMoving := false
		for k := range cols {
			w := wrapBox.AnimateTo(tableColWidthKey{gen: gs.wrapGen, col: k}, targetWidths[k], anim)
			displayWidths[k] = w
			if math.Abs(float64(w-targetWidths[k])) > 0.5 {
				anyMoving = true
			}
		}
		growing = anyMoving
		if !streaming && !anyMoving {
			gs.wasStreaming = false
			gs.peakCols = nil
			gs.wrapGen++
		}
		gs.lastWrapped = wrapped
	} else {
		gs.lastWrapped = wrapped
	}

	var displayNaturalW float32
	for _, w := range displayWidths {
		displayNaturalW += w
	}
	overflow := availW > 0 && displayNaturalW > availW+1
	// 仅在真的横向溢出时悬停显示切换按钮；已进入换行态则常驻，方便随时切回横滚。
	showActions := (overflow && hovered) || wrapped
	hscroll := ui.Local(wrapBox, "mdtbl-hscroll", func() ui.ScrollState { return ui.ScrollState{} })

	wrapBox.Children(func() {
		var headRowH float32
		renderGrid := func(fillParent, wrapCells bool) {
			grid := ui.Column(c.Key("mdtbl-grid-" + tableKey)).Role(ui.RoleTable)
			if fillParent {
				grid.FillWidth()
			} else {
				grid.Shrink(0)
			}
			grid.Children(func() {
				for ri, rd := range rows {
					var rowEl ui.Element
					if rd.header {
						rowEl = ui.Row(c.Key("mdtbl-head-" + tableKey)).AlignItems(ui.Stretch).Role(ui.RoleRow)
						if h := rowEl.LayoutBounds().H; h > 1 {
							// 扣除表头底部的 1px 分隔线，避免右上角遮罩压住分隔线。
							headRowH = h - 1
						}
					} else {
						rowEl = ui.Row(c).AlignItems(ui.Stretch).Role(ui.RoleRow)
					}
					if fillParent {
						rowEl.FillWidth()
					}
					if rd.header {
						rowEl.Background(p.card).BorderWidth(0, 0, 1, 0).BorderColor(p.line)
					} else if ri > 1 {
						rowEl.BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft.Alpha(0.55))
					}
					rowEl.Children(func() {
						for k := 0; k < cols; k++ {
							role := ui.RoleCell
							if rd.header {
								role = ui.RoleColumnHeader
							}
							rightPad := padX
							if rd.header && wrapCells && k == cols-1 {
								// 换行态按钮常驻表头右上角，为末列表头文字留出避让空间。
								rightPad = 44
							}
							cellEl := ui.Column(c).Padding(padY, rightPad, padY, padX).Role(role)
							if growing {
								// 列宽过渡期间裁剪溢出字形，让新字从右沿顺滑露出来而不压到下一列。
								cellEl.Clip()
							}
							colW := displayWidths[k]
							switch {
							case wrapCells:
								minW := min(float32(84), colW)
								if k == cols-1 {
									// 各行对末列用相同的最小宽且大于表头右侧避让内边距，避免 Basis 被 pad 抬高导致表头与正文错列。
									minW = max(minW, padX+44+12)
								}
								cellEl.Basis(minW).Grow(max(float32(1), colW)).MinWidth(minW)
							case fillParent:
								// 未溢出时按自然列宽起步并按比例分配剩余空间，既不折行又铺满整栏外框。
								cellEl.Basis(colW).MinWidth(colW).Grow(max(float32(1), colW))
							default:
								cellEl.Width(colW).Shrink(0)
							}
							align := ui.Start
							switch b.Align[k] {
							case parser.AlignCenter:
								align = ui.Center
							case parser.AlignRight:
								align = ui.End
							}
							cellIdx := rd.cells[k]
							cellEl.Children(func() {
								if cellIdx >= 0 {
									markdown.RenderCell(c, cellIdx, rd.header, align, wrapCells)
								}
							})
						}
					})
				}
			})
		}

		if wrapped {
			hscroll.X = 0
			renderGrid(true, true)
		} else if !overflow {
			hscroll.X = 0
			renderGrid(true, false)
		} else {
			ui.ScrollHorizontal(c.Key("mdtbl-scroll-" + tableKey)).FillWidth().
				TrackScroll(hscroll).Scrollbars(false).Children(func() {
				renderGrid(false, false)
			})
			markdownTableHScrollThumb(c, "mdtbl-hthumb-"+tableKey, hscroll, availW, displayNaturalW, hovered, reduced, p)
		}

		// 溢出悬停或已开启换行时，在表格外框右上角表头内浮现渐变遮罩 + 切换按钮（对齐 MarkdownTable.tsx）。
		if showActions {
			m := locales.In(c.Locale())
			actionsH := headRowH
			if actionsH <= 0 {
				actionsH = th.FontSize*th.LineHeight + 2*padY
			}
			ui.Row(c.Key("mdtbl-actions-"+tableKey)).Absolute().Top(0).Right(0).Height(actionsH).Width(44).
				Justify(ui.End).AlignItems(ui.Center).Padding(0, 6, 0, 0).PassThrough().
				Draw(func(painter *ui.Painter, r ui.Rect) {
					bg := p.card
					painter.FillGradient(r, ui.LinearGradient{
						From:  bg.Alpha(0),
						To:    bg,
						Angle: 90,
						End:   16.0 / 44.0,
					}, 0)
				}).Children(func() {
				ic := iconWrapText
				tip := m.PreviewWrapTooltip()
				if wrapped {
					ic = iconMoveHorizontal
					tip = m.MdTableScrollX()
				}
				iconButton(c, p, iconButtonSpec{
					key:      "mdtbl-wrapbtn-" + tableKey,
					icon:     ic,
					label:    tip,
					size:     24,
					iconSize: 13,
					radius:   p.rSM,
					tone:     iconToneMuted,
					active:   wrapped,
					onClick: func() {
						if a.mdTableWrap == nil {
							a.mdTableWrap = map[string]bool{}
						}
						a.mdTableWrap[tableKey] = !wrapped
					},
				})
			})
		}
	})
}

// markdownTableHScrollThumb 在横向溢出的表格外框底边自绘 4px 细横滚滑块，对齐旧 Plume
// OverlayScrollbar + scroll.css .plume-hthumb 与 plumeScrollThumb：
// 悬停表格淡入，悬停滑块或拖动时加深并加宽至 6px，支持直接拖拽水平滚动。
func markdownTableHScrollThumb(c *ui.Context, key string, st *ui.ScrollState, viewW, contentW float32, hostHovered, reduced bool, p palette) {
	maxX := st.MaxX
	if maxX <= 1 && contentW > viewW+1 {
		maxX = contentW - viewW
	}
	if viewW <= 16 || maxX <= 1 {
		return
	}
	const inset float32 = 4
	trackW := max(float32(0), viewW-2*inset)
	if trackW <= 0 {
		return
	}
	thumbW := min(trackW, max(float32(28), viewW/(maxX+viewW)*trackW))
	travel := max(float32(0), trackW-thumbW)
	left := inset + travel*min(1, max(0, st.X/maxX))

	grab := ui.Box(c.Key(key)).Absolute().Left(left - 4).Bottom(0).Width(thumbW + 8).Height(14).ZIndex(20)
	dx, _, dragging := grab.Dragged()
	if dragging && dx != 0 && travel > 0 {
		st.X = min(maxX, max(0, st.X+dx*maxX/travel))
		left = inset + travel*min(1, max(0, st.X/maxX))
		grab.Left(left - 4)
	}
	hot := grab.Hovered() || grab.Pressed() || dragging
	targetOpacity := float32(0)
	if hostHovered {
		targetOpacity = 0.55
	}
	targetHeight := float32(4)
	if hot {
		targetOpacity = 0.85
		targetHeight = 6
	}
	opacity := targetOpacity
	height := targetHeight
	if !reduced {
		opacity = grab.AnimateTo("hthumb-opacity", targetOpacity, ui.Animation{Duration: plumeDurationBase, Ease: easePlumeOut})
		height = grab.AnimateTo("hthumb-height", targetHeight, ui.Animation{Duration: motion.DurationInstant, Ease: easePlumeOut})
	}
	grab.Children(func() {
		ui.Box(c).Absolute().Left(4).Bottom(2 - (height-4)/2).Width(thumbW).Height(height).
			Radius(height / 2).Background(p.inkFaint).Opacity(opacity).IgnoreInput(true)
	})
}
