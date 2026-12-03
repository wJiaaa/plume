// chat_markdown_table.go 实现支持流式列宽生长、右对齐数值与自定义横向滚动条的 Markdown 表格渲染。
package main

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/locales"
	"plume/internal/markdown"
	"plume/internal/ui/data"
)

type tableColWidthKey struct {
	gen int
	col int
}

type mdTableElemKey struct {
	kind  uint8
	msgID int
	start int
}

type tableRowData struct {
	header     bool
	cellsStart int
}

type tableMeasureCache struct {
	valid       bool
	tableIdx    int
	nextIdx     int
	cols        int
	fontSize    float32
	padX        float32
	font        string
	codeFont    string
	resolveRev  uint64
	linkIconRev uint64
	src         string
	colWidths   []float32
	rows        []tableRowData
	cellsFlat   []int
}

type tableGrowState struct {
	wasStreaming  bool
	peakCols      []float32
	displayCols   []float32
	lastWrapped   bool
	lastAvailable float32
	wrapGen       int
}

// buildMarkdownTable 对齐旧 Plume MarkdownTable.tsx + growing-width.ts + markdown.css：
// - 外框 1px solid line + 6px 圆角画在撑满栏宽的外层容器上，仅表头底边保留横线，表体不画行间线；
// - 默认不换行，未溢出时按比例铺满外框，溢出时在框内横向滚动并绘制底边悬停细横滚滑块；
// - 单元格交由 markdown.MeasureCell / RenderCell 渲染，保留完整行内格式、可点击链接、文件芯片、悬停预览、右键菜单与流式逐字淡入，数值用 tabular-nums；
// - 流式阶段列宽只增不缩并按 200ms easePlumeOut 平滑过渡，外栏 resize 直接落位，静态历史表格直接按计算宽排版不播动画。
func (a *app) buildMarkdownTable(c *ui.Context, d *parser.Document, tableIdx int, p palette, msgID int) {
	b := d.Block(tableIdx)
	cols := len(b.Align)
	if cols == 0 {
		return
	}
	th := a.replyMarkdownTheme(p)
	var tableKey string
	wrapped := false
	if len(a.mdTableWrap) > 0 {
		tableKey = fmt.Sprintf("%d:%d", msgID, b.Start)
		wrapped = a.mdTableWrap[tableKey]
	}
	reduced := a.reduceMotion(c)
	streaming := markdown.StreamingActive(c)

	padX := th.FontSize * th.TableCellPadding[0]
	padY := th.FontSize * th.TableCellPadding[1]
	minCellW := 2*padX + 2

	wrapBox := ui.Box(c.Key(mdTableElemKey{kind: 1, msgID: msgID, start: b.Start})).FillWidth().Margin(2, 0).
		Radius(p.rSM).Border(1, p.line).Clip()
	mc := ui.Local(wrapBox, "mdtbl-measure", func() tableMeasureCache { return tableMeasureCache{} })
	src := d.Source()[b.Start:b.End]
	resolveRev := a.workspaceResolveRevision()
	linkIconRev := markdownWorkspaceIndexes.revision.Load()
	if !mc.valid ||
		mc.tableIdx != tableIdx ||
		mc.nextIdx != b.Next ||
		mc.cols != cols ||
		mc.fontSize != th.FontSize ||
		mc.padX != padX ||
		mc.font != th.Font ||
		mc.codeFont != th.CodeFont ||
		mc.resolveRev != resolveRev ||
		mc.linkIconRev != linkIconRev ||
		mc.src != src {
		if cap(mc.colWidths) < cols {
			mc.colWidths = make([]float32, cols)
		} else {
			mc.colWidths = mc.colWidths[:cols]
			clear(mc.colWidths)
		}
		mc.rows = mc.rows[:0]
		mc.cellsFlat = mc.cellsFlat[:0]
		for r := tableIdx + 1; r < b.Next; r = d.Block(r).Next {
			rb := d.Block(r)
			base := len(mc.cellsFlat)
			for range cols {
				mc.cellsFlat = append(mc.cellsFlat, -1)
			}
			k := 0
			for cell := r + 1; cell < rb.Next && k < cols; cell = d.Block(cell).Next {
				w := markdown.MeasureCell(c, cell, rb.Header)
				mc.cellsFlat[base+k] = cell
				mc.colWidths[k] = max(mc.colWidths[k], w+2*padX+2)
				k++
			}
			mc.rows = append(mc.rows, tableRowData{header: rb.Header, cellsStart: base})
		}
		for k := range mc.colWidths {
			if mc.colWidths[k] < minCellW {
				mc.colWidths[k] = minCellW
			}
		}
		mc.valid = true
		mc.tableIdx = tableIdx
		mc.nextIdx = b.Next
		mc.cols = cols
		mc.fontSize = th.FontSize
		mc.padX = padX
		mc.font = th.Font
		mc.codeFont = th.CodeFont
		mc.resolveRev = resolveRev
		mc.linkIconRev = linkIconRev
		mc.src = src
	}
	colWidths := mc.colWidths
	rows := mc.rows
	if len(rows) == 0 {
		return
	}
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
	// 外栏 resize、静态历史表格和切换换行时立即落位，避免把布局变化误作内容增长。
	displayWidths := colWidths
	growing := false
	gs := ui.Local(wrapBox, "mdtbl-grow", func() tableGrowState { return tableGrowState{} })
	resized := availW > 0 && gs.lastAvailable > 0 && math.Abs(float64(availW-gs.lastAvailable)) > 1
	if resized {
		// 外栏尺寸变化时重新以自然宽测量，避免沿用窄窗口的流式峰值把列锁死。
		gs.wrapGen++
		gs.peakCols = nil
		gs.wasStreaming = false
	}
	if availW > 0 {
		gs.lastAvailable = availW
	}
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
		if cap(gs.displayCols) < cols {
			gs.displayCols = make([]float32, cols)
		} else {
			gs.displayCols = gs.displayCols[:cols]
		}
		displayWidths = gs.displayCols
		anim := ui.Animation{Duration: plumeDurationBase, Ease: easePlumeOut}
		anyMoving := false
		for k := range cols {
			w := targetWidths[k]
			if !resized {
				w = wrapBox.AnimateTo(tableColWidthKey{gen: gs.wrapGen, col: k}, targetWidths[k], anim)
			}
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
	// 溢出表格保留按钮节点，让 hover 的显示/隐藏可以淡入淡出；换行态常驻，方便随时切回横滚。
	showActions := overflow || wrapped
	hscroll := ui.Local(wrapBox, "mdtbl-hscroll", func() ui.ScrollState { return ui.ScrollState{} })

	wrapBox.Children(func() {
		var headRowH float32
		renderGrid := func(fillParent, wrapCells bool) {
			grid := ui.Column(c.Key(mdTableElemKey{kind: 2, msgID: msgID, start: b.Start})).Role(ui.RoleTable)
			if fillParent {
				grid.FillWidth()
			} else {
				grid.Shrink(0)
			}
			grid.Children(func() {
				for _, rd := range rows {
					var rowEl ui.Element
					if rd.header {
						rowEl = ui.Row(c.Key(mdTableElemKey{kind: 3, msgID: msgID, start: b.Start})).AlignItems(ui.Stretch).Role(ui.RoleRow)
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
							cellIdx := mc.cellsFlat[rd.cellsStart+k]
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
			if tableKey == "" {
				tableKey = fmt.Sprintf("%d:%d", msgID, b.Start)
			}
			ui.ScrollHorizontal(c.Key(mdTableElemKey{kind: 4, msgID: msgID, start: b.Start})).FillWidth().
				TrackScroll(hscroll).Scrollbars(false).Children(func() {
				renderGrid(false, false)
			})
			if hscroll.X < displayNaturalW-availW-2 {
				ui.Box(c.Key(mdTableElemKey{kind: 5, msgID: msgID, start: b.Start})).Absolute().Top(0).Right(0).Bottom(0).Width(20).PassThrough().
					Draw(func(painter *ui.Painter, r ui.Rect) {
						painter.FillGradient(r, ui.LinearGradient{
							From:  p.shell.Alpha(0),
							To:    p.shell.Alpha(0.92),
							Angle: 90,
						}, 0)
					})
			}
			markdownTableHScrollThumb(c, "mdtbl-hthumb-"+tableKey, hscroll, availW, displayNaturalW, hovered, reduced, p)
		}

		// 溢出时在表格外框右上角保留渐变遮罩，按钮随 hover 淡入；换行态常驻。
		if showActions {
			if tableKey == "" {
				tableKey = fmt.Sprintf("%d:%d", msgID, b.Start)
			}
			m := locales.In(c.Locale())
			actionsH := headRowH
			if actionsH <= 0 {
				actionsH = th.FontSize*th.LineHeight + 2*padY
			}
			actions := ui.Row(c.Key(mdTableElemKey{kind: 6, msgID: msgID, start: b.Start})).Absolute().Top(0).Right(0).Height(actionsH).Width(44).
				Justify(ui.End).AlignItems(ui.Center).Padding(0, 6, 0, 0).PassThrough()
			visible := wrapped || hovered || actions.Hovered() || actions.FocusWithin()
			actionOpacity := float32(0)
			if visible {
				actionOpacity = 1
			}
			if !reduced {
				actionOpacity = actions.AnimateTo("mdtbl-action-opacity", actionOpacity, ui.Animation{Duration: plumeDurationBase, Ease: easePlumeOut, NonMotion: true})
			}
			actions.Opacity(actionOpacity).Draw(func(painter *ui.Painter, r ui.Rect) {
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

// markdownTableHScrollThumb 委托给 internal/ui/data.HorizontalScrollThumb 绘制 4px→6px 悬停加宽横滚滑块。
func markdownTableHScrollThumb(c *ui.Context, key string, st *ui.ScrollState, viewW, contentW float32, hostHovered, reduced bool, p palette) {
	data.HorizontalScrollThumb(c, p.core, key, st, viewW, contentW, hostHovered, reduced)
}
