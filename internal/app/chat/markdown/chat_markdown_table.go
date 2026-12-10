// chat_markdown_table.go 实现支持流式列宽生长、右对齐数值与自定义横向滚动条的 Markdown 表格渲染。
package markdown

import (
	"fmt"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type tableGrowState struct {
	wasStreaming  bool
	peakCols      []float32
	displayCols   []float32
	lastWrapped   bool
	lastAvailable float32
}

// buildMarkdownTable 对齐旧 Plume MarkdownTable.tsx + growing-width.ts + markdown.css：
// - 外框 1px solid line + 6px 圆角画在撑满栏宽的外层容器上，仅表头底边保留横线，表体不画行间线；
// - 默认不换行，未溢出时按比例铺满外框，溢出时在框内横向滚动并绘制底边悬停细横滚滑块；
// - 单元格交由 markdown.MeasureCell / RenderCell 渲染，保留完整行内格式、可点击链接、文件芯片、悬停预览、右键菜单与流式逐字淡入，数值用 tabular-nums；
// - 流式阶段列宽只增不缩并按 200ms easePlumeOut 平滑过渡，外栏 resize 直接落位，静态历史表格直接按计算宽排版不播动画。
func (a *view) buildMarkdownTable(d *parser.Document, tableIdx int, opts *markdown.Options, msgID int, cwd, sessionID, paneID string, imageRev uint64) {
	b := d.Block(tableIdx)
	cols := len(b.Align)
	if cols == 0 {
		return
	}
	c := ui.Current()
	pal := theme.Reader()
	curP := pal.Peek()
	th := a.replyMarkdownTheme(curP)
	tableKey := formatTableKey(paneID, sessionID, msgID, b.Start)
	initWrapped := a.Composer.MdTableWrap[tableKey]
	readRed := func() bool { return a.ReduceMotion() || theme.ReducedOf(pal)() }
	reduced := ui.Untrack(readRed)
	streaming := markdown.StreamingActive()

	padX := th.FontSize * th.TableCellPadding[0]
	padY := th.FontSize * th.TableCellPadding[1]
	minCellW := 2*padX + 2

	rt := lookupTableRuntime(tableKey, msgID, opts)
	mc := a.measureMarkdownTableFor(&rt.measure, d, tableIdx, th, padX, minCellW, cwd, sessionID, imageRev)
	colWidths := mc.ColWidths
	rows := mc.rows
	if len(rows) == 0 {
		return
	}

	wrappedSig := ui.NewSignal(initWrapped)
	hoveredSig := ui.NewSignal(false)
	actionsHoveredSig := ui.NewSignal(false)

	wrapBox := ui.Box().Key("mdtbl-wrap-"+tableKey).Style(
		s.Width(s.Fill), s.Margin(2, 0), s.BorderWidth(1), s.Overflow(s.Clip),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RSM), s.BorderColor(cur.Line))
		}),
	).OnHover(hoveredSig.Set)

	wrapSize := wrapBox.Size()
	availWMemo := ui.NewMemo(func() float32 {
		if w := wrapSize.Get().Width - 2; w > 0 {
			rt.grow.lastAvailable = w
			return w
		}
		return rt.grow.lastAvailable
	})

	// 同步计算流式目标列宽，并为发生增长的列构造 200ms easePlumeOut 动画数值。
	gs := &rt.grow
	prevAvail := gs.lastAvailable
	curAvail := ui.Untrack(func() float32 { return max(float32(0), wrapSize.Peek().Width-2) })
	resized := curAvail > 0 && prevAvail > 0 && math.Abs(float64(curAvail-prevAvail)) > 1
	if resized {
		gs.peakCols = nil
		gs.wasStreaming = false
	}
	if curAvail > 0 {
		gs.lastAvailable = curAvail
	}

	targetWidths := colWidths
	animating := false
	if initWrapped || reduced {
		gs.wasStreaming = false
		gs.peakCols = nil
	} else if streaming || gs.wasStreaming {
		if gs.lastWrapped != initWrapped {
			gs.peakCols = nil
		}
		if streaming {
			gs.wasStreaming = true
			if len(gs.peakCols) != cols {
				gs.peakCols = append(gs.peakCols[:0], colWidths...)
			} else {
				for k := range colWidths {
					gs.peakCols[k] = max(gs.peakCols[k], colWidths[k])
				}
			}
			targetWidths = gs.peakCols
		}
		animating = !resized
	}
	gs.lastWrapped = initWrapped

	colAnims := make([]*ui.Animated, cols)
	animSpec := ui.Animation{Duration: anim.PlumeDurationBase, Ease: anim.EasePlumeOut}
	anyMoving := false
	if cap(gs.displayCols) < cols {
		gs.displayCols = make([]float32, cols)
	} else {
		gs.displayCols = gs.displayCols[:cols]
	}
	for k := range cols {
		target := targetWidths[k]
		startW := target
		if animating && k < len(gs.displayCols) && gs.displayCols[k] > 0 && math.Abs(float64(gs.displayCols[k]-target)) > 0.5 {
			startW = gs.displayCols[k]
			anyMoving = true
		}
		ca := ui.NewAnimated(startW, animSpec)
		if startW != target {
			ca.Animate(target, animSpec)
		}
		colAnims[k] = ca
		gs.displayCols[k] = target
	}
	if !streaming && !anyMoving {
		gs.wasStreaming = false
		gs.peakCols = nil
	}

	naturalWMemo := ui.NewMemo(func() float32 {
		var sum float32
		for _, ca := range colAnims {
			sum += ca.Get()
		}
		return sum
	})
	overflowMemo := ui.NewMemo(func() bool {
		if wrappedSig.Get() {
			return false
		}
		aw := availWMemo.Get()
		return aw > 0 && naturalWMemo.Get() > aw+1
	})
	showActionsMemo := ui.NewMemo(func() bool {
		return overflowMemo.Get() || wrappedSig.Get()
	})

	hscroll := kit.EnsureScroll(&rt.scroll)
	var headRowSize ui.Reader[ui.Size]

	wrapBox.Children(func() {
		sc := ui.ScrollView().Key("mdtbl-sc-"+tableKey).Style(
			s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Width(s.Fill),
		).TrackScroll(hscroll).Scrollbars(false)
		overX := anim.AttachNativeHorizontalPhysics(sc, hscroll, anim.NativeScrollHorizontalOptions{})

		sc.Children(func() {
			grid := ui.Column().Key("mdtbl-grid-"+tableKey).Role(ui.RoleTable).Style(
				s.Dynamic(func() s.Attr {
					if wrappedSig.Get() || !overflowMemo.Get() {
						if aw := availWMemo.Get(); aw > 0 {
							return s.Of(s.Width(s.Px(aw)), s.NoShrink(true))
						}
						return s.Width(s.Fill)
					}
					if nw := naturalWMemo.Get(); nw > 0 {
						return s.Of(s.Width(s.Px(nw)), s.NoShrink(true))
					}
					return s.NoShrink(true)
				}),
				ui.LivePose(func() s.Transform {
					if !overflowMemo.Get() {
						return s.Transform{}
					}
					if ox := overX.Get(); ox != 0 {
						return s.Transform{X: -ox}
					}
					return s.Transform{}
				}),
			)
			grid.Children(func() {
				for rowIdx, rd := range rows {
					rowAttrs := []s.Attr{
						s.Align(s.Stretch),
						s.Dynamic(func() s.Attr {
							if wrappedSig.Get() || !overflowMemo.Get() {
								return s.Width(s.Fill)
							}
							return s.Attr{}
						}),
					}
					if rd.header {
						rowAttrs = append(rowAttrs, s.BorderWidth(0, 0, 1, 0), theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
							return s.Of(s.Background(cur.Card), s.BorderColor(cur.Line))
						}))
					}
					rowEl := ui.Row().Role(ui.RoleRow).Style(rowAttrs...)
					if rd.header && rowIdx == 0 {
						headRowSize = rowEl.Size()
					}
					rowEl.Children(func() {
						for k := 0; k < cols; k++ {
							colIdx := k
							role := ui.RoleCell
							if rd.header {
								role = ui.RoleColumnHeader
							}
							cellEl := ui.Column().Role(role).Style(s.Dynamic(func() s.Attr {
								wrapCells := wrappedSig.Get()
								fillParent := wrapCells || !overflowMemo.Get()
								colW := colAnims[colIdx].Get()
								rightPad := padX
								if rd.header && wrapCells && colIdx == cols-1 {
									// 换行态按钮常驻表头右上角，为末列表头文字留出避让空间。
									rightPad = 44
								}
								base := s.Padding(padY, rightPad, padY, padX)
								if !colAnims[colIdx].Settled() {
									base = s.Of(base, s.Overflow(s.Clip))
								}
								switch {
								case wrapCells:
									minW := min(float32(84), colW)
									if colIdx == cols-1 {
										minW = max(minW, padX+44+12)
									}
									return s.Of(base, s.Basis(minW), s.Grow(max(float32(1), colW)), s.MinWidth(minW))
								case fillParent:
									return s.Of(base, s.Basis(colW), s.MinWidth(colW), s.Grow(max(float32(1), colW)))
								default:
									return s.Of(base, s.Width(colW), s.NoShrink(true))
								}
							}))
							align := s.Start
							switch b.Align[colIdx] {
							case parser.AlignCenter:
								align = s.Center
							case parser.AlignRight:
								align = s.End
							}
							cellIdx := mc.cellsFlat[rd.cellsStart+colIdx]
							cellEl.Children(func() {
								if cellIdx >= 0 {
									if txtEl := ui.Untrack(func() ui.Element { return markdown.RenderCell(cellIdx, rd.header, align, true) }); txtEl != (ui.Element{}) {
										txtEl.Style(s.Dynamic(func() s.Attr {
											return s.NoWrap(!wrappedSig.Get())
										}))
									}
								}
							})
						}
					})
				}
			})
		})

		// 右缘渐隐提示仍有横向溢出内容。
		ui.Show(func() bool {
			return overflowMemo.Get() && hscroll.X() < naturalWMemo.Get()-availWMemo.Get()-2
		}, func() {
			rfade := ui.Box().Key("mdtbl-rfade-"+tableKey).Style(
				s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Width(20),
			).IgnoreInput(true)
			theme.RepaintOn(rfade, pal)
			rfade.Draw(func(painter *ui.Painter, r ui.Rect) {
				sh := pal.Peek().Shell
				painter.FillGradient(r, ui.LinearGradient{
					From: sh.Alpha(0), To: sh.Alpha(0.92), Angle: 90,
				}, 0)
			})
		})

		table.HorizontalScrollThumb("mdtbl-hthumb-"+tableKey, hscroll, availWMemo, naturalWMemo, hoveredSig, reduced)

		// 溢出时在表格外框右上角保留渐变遮罩，按钮随 hover 淡入；换行态常驻。
		ui.Show(showActionsMemo, func() {
			defaultH := th.FontSize*th.LineHeight + 2*padY
			actions := ui.Row().Key("mdtbl-act-"+tableKey).Style(
				s.Position(s.Absolute), s.Top(0), s.Right(0), s.Width(44),
				s.Height(func() s.Length {
					if headRowSize != nil {
						if h := headRowSize.Get().Height; h > 1 {
							return s.Px(h - 1)
						}
					}
					return s.Px(defaultH)
				}),
				s.Justify(s.End), s.Align(s.Center), s.Padding(0, 6, 0, 0),
			).OnHover(actionsHoveredSig.Set)
			theme.RepaintOn(actions, pal)
			actions.Draw(func(painter *ui.Painter, r ui.Rect) {
				bg := pal.Peek().Card
				painter.FillGradient(r, ui.LinearGradient{
					From: bg.Alpha(0), To: bg, Angle: 90, End: 16.0 / 44.0,
				}, 0)
			})
			actionOpacity := theme.AnimateToOrJump(func() float32 {
				if wrappedSig.Get() || hoveredSig.Get() || actionsHoveredSig.Get() || actions.FocusWithin() {
					return 1
				}
				return 0
			}, ui.Animation{Duration: anim.PlumeDurationBase, Ease: anim.EasePlumeOut, NonMotion: true}, readRed)
			actions.Style(ui.LiveOpacity(actionOpacity))
			actions.Children(func() {
				ui.DynamicOn(wrappedSig.Get, func(wrapped bool) {
					ic := icons.WrapText
					tipFn := func() string {
						loc := ""
						if cur := activeUICtx(c); cur != nil {
							loc = cur.Locale()
						}
						m := locales.In(loc)
						if wrapped {
							return m.MdTableScrollX()
						}
						return m.PreviewWrapTooltip()
					}
					if wrapped {
						ic = icons.MoveHorizontal
					}
					kit.IconButton(kit.IconButtonSpec{
						Key:      "mdtbl-wrapbtn-" + tableKey,
						Icon:     ic,
						Label:    tipFn,
						Size:     24,
						IconSize: 13,
						Tone:     kit.IconToneMuted,
						Active:   func() bool { return wrapped },
						OnClick: func() {
							next := !wrappedSig.Peek()
							if a.Composer.MdTableWrap == nil {
								a.Composer.MdTableWrap = map[string]bool{}
							}
							a.Composer.MdTableWrap[tableKey] = next
							hscroll.ScrollTo(0, 0)
							wrappedSig.Set(next)
						},
					})
				})
			})
		})
	})
}

func formatTableKey(paneID, sessionID string, msgID, start int) string {
	if paneID != "" {
		return fmt.Sprintf("%s:%d:%d", paneID, msgID, start)
	}
	if sessionID != "" {
		return fmt.Sprintf("%s:%d:%d", sessionID, msgID, start)
	}
	return fmt.Sprintf("%d:%d", msgID, start)
}
