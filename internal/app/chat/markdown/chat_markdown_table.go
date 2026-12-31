// chat_markdown_table.go 实现卡片风格的 Markdown 表格渲染：支持短列克制列宽、默认自动折行、流式列宽缓动与横向滚动条。
package markdown

import (
	"fmt"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/markdownstyle"
	"plume/internal/ui/tokens/theme"
)

type tableGrowState struct {
	wasStreaming  bool
	peakCols      []float32
	displayCols   []float32
	lastWrapped   bool
	lastAvailable float32
}

type tableColAnimOpts struct {
	cols      int
	colWidths []float32
	curAvail  float32
	wrapped   bool
	reduced   bool
	streaming bool
}

func resolveTableColAnims(gs *tableGrowState, opts tableColAnimOpts) []*ui.Animated {
	prevAvail := gs.lastAvailable
	resized := opts.curAvail > 0 && prevAvail > 0 && math.Abs(float64(opts.curAvail-prevAvail)) > 1
	wrapChanged := gs.lastAvailable > 0 && gs.lastWrapped != opts.wrapped
	if resized || wrapChanged {
		gs.peakCols = nil
		gs.wasStreaming = false
	}
	if opts.curAvail > 0 {
		gs.lastAvailable = opts.curAvail
	}

	targetWidths := opts.colWidths
	animating := false
	if opts.reduced {
		gs.wasStreaming = false
		gs.peakCols = nil
	} else if opts.streaming || gs.wasStreaming {
		if opts.streaming {
			gs.wasStreaming = true
			if len(gs.peakCols) != opts.cols {
				gs.peakCols = append(gs.peakCols[:0], opts.colWidths...)
			} else {
				for k := range opts.colWidths {
					gs.peakCols[k] = max(gs.peakCols[k], opts.colWidths[k])
				}
			}
			targetWidths = gs.peakCols
		}
		animating = !resized && !wrapChanged
	}
	gs.lastWrapped = opts.wrapped

	colAnims := make([]*ui.Animated, opts.cols)
	animSpec := ui.Animation{Duration: anim.PlumeDurationBase, Ease: anim.EasePlumeOut}
	anyMoving := false
	if cap(gs.displayCols) < opts.cols {
		gs.displayCols = make([]float32, opts.cols)
	} else {
		gs.displayCols = gs.displayCols[:opts.cols]
	}
	for k := range opts.cols {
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
	if !opts.streaming && !anyMoving {
		gs.wasStreaming = false
		gs.peakCols = nil
	}
	return colAnims
}

// tableFillGrowWeight 对未溢出铺满态按平滑基线的 1.8 次方分配余宽，
// 既限制短维度列过度膨胀吃死白，又保证流式吐字阶段列宽过渡温和无首帧突跳。
func tableFillGrowWeight(colW, padX float32) float32 {
	contentW := max(float32(16), colW-2*padX)
	return float32(math.Pow(float64(contentW+12), 1.8))
}

type mdTableGridCtx struct {
	tableKey            string
	pal                 ui.Reader[theme.Palette]
	aligns              []parser.Align
	mc                  *TableMeasureCache
	colAnims            []*ui.Animated
	fontSize            float32
	padX, padY          float32
	readProf            func() markdownstyle.Profile
	wrappedSig          *ui.Signal[bool]
	availWMemo          *ui.Memo[float32]
	naturalWMemo        *ui.Memo[float32]
	naturalOverflowMemo *ui.Memo[bool]
	wrappedMinTotalMemo *ui.Memo[float32]
	scrollOverflowMemo  *ui.Memo[bool]
}

// wrappedMinWidth 同时约束折行态单元格与滚动内容的最小宽度（104px 保障常规字段不碎折，8+ 列自然横滚）。
func (ctx mdTableGridCtx) wrappedMinWidth(index int, natural float32) float32 {
	width := min(float32(104), natural)
	if index == len(ctx.aligns)-1 {
		width = max(width, ctx.padX+56)
	}
	return width
}

func (ctx mdTableGridCtx) currentProfile() markdownstyle.Profile {
	if ctx.readProf != nil {
		return ctx.readProf()
	}
	return markdownstyle.DefaultProfile()
}

func buildMarkdownTableGrid(ctx mdTableGridCtx, hscroll *ui.ScrollState, headRowSize *ui.Reader[ui.Size]) {
	cols := len(ctx.aligns)
	sc := ui.ScrollView().Key("mdtbl-sc-"+ctx.tableKey).Style(
		s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Width(s.Fill),
	).TrackScroll(hscroll).Scrollbars(false)
	overX := layout.AttachNativeHorizontalPhysics(sc, hscroll, layout.NativeScrollHorizontalOptions{})

	sc.Children(func() {
		grid := ui.Column().Key("mdtbl-grid-"+ctx.tableKey).Role(ui.RoleTable).Style(
			s.Dynamic(func() s.Attr {
				if ctx.wrappedSig.Get() || !ctx.naturalOverflowMemo.Get() {
					if aw := ctx.availWMemo.Get(); aw > 0 {
						width := aw
						if ctx.wrappedSig.Get() {
							// ScrollView 以直接子元素布局宽计算滚动上限，必须把折行列最小总宽计入 grid。
							width = max(width, ctx.wrappedMinTotalMemo.Get())
						}
						return s.Of(s.Width(s.Px(width)), s.NoShrink(true))
					}
					return s.Width(s.Fill)
				}
				if nw := ctx.naturalWMemo.Get(); nw > 0 {
					return s.Of(s.Width(s.Px(nw)), s.NoShrink(true))
				}
				return s.NoShrink(true)
			}),
			ui.LivePose(func() s.Transform {
				if !ctx.scrollOverflowMemo.Get() {
					return s.Transform{}
				}
				if ox := overX.Get(); ox != 0 {
					return s.Transform{X: -ox}
				}
				return s.Transform{}
			}),
		)
		grid.Children(func() {
			for rowIdx, rd := range ctx.mc.rows {
				rowAttrs := []s.Attr{
					s.Align(s.Stretch),
					s.Dynamic(func() s.Attr {
						if ctx.wrappedSig.Get() || !ctx.naturalOverflowMemo.Get() {
							return s.Width(s.Fill)
						}
						return s.Attr{}
					}),
				}
				if rd.header {
					rowAttrs = append(rowAttrs, s.BorderWidth(0, 0, 1, 0), theme.StyleOf(ctx.pal, func(cur theme.Palette) s.Attr {
						surf := markdownstyle.ResolveTableSurface(cur, ctx.currentProfile())
						return s.Of(s.Background(surf.HeaderBg), s.BorderColor(surf.HeaderDivider))
					}))
				} else {
					idx := rowIdx
					isNotLast := idx < len(ctx.mc.rows)-1
					rowAttrs = append(rowAttrs, theme.StyleOf(ctx.pal, func(cur theme.Palette) s.Attr {
						surf := markdownstyle.ResolveTableSurface(cur, ctx.currentProfile())
						var attr s.Attr
						if isNotLast {
							attr = s.Of(s.BorderWidth(0, 0, 1, 0), s.BorderColor(surf.RowDivider))
						}
						if idx%2 == 0 && surf.Zebra.IsSet() {
							attr = s.Of(attr, s.Background(surf.Zebra))
						}
						return attr
					}))
				}
				rowEl := ui.Row().Role(ui.RoleRow).Style(rowAttrs...)
				if rd.header && rowIdx == 0 {
					*headRowSize = rowEl.Size()
				}
				rowEl.Children(func() {
					for k := range cols {
						buildMarkdownTableCell(ctx, rd, k)
					}
				})
			}
		})
	})
}

func buildMarkdownTableCell(ctx mdTableGridCtx, rd tableRowData, colIdx int) {
	role := ui.RoleCell
	if rd.header {
		role = ui.RoleColumnHeader
	}
	cellEl := ui.Column().Role(role).Style(s.Dynamic(func() s.Attr {
		wrapCells := ctx.wrappedSig.Get()
		naturalOverflow := ctx.naturalOverflowMemo.Get()
		colW := ctx.colAnims[colIdx].Get()
		padX, padY := ctx.padX, ctx.padY
		if ctx.readProf != nil && ctx.fontSize > 0 {
			em := markdownstyle.TableCellPaddingEm(ctx.readProf().Params.TableDensity)
			padX = ctx.fontSize * em[0]
			padY = ctx.fontSize * em[1]
		}
		base := s.Padding(padY, padX)
		if !ctx.colAnims[colIdx].Settled() {
			base = s.Of(base, s.Overflow(s.Clip))
		}
		switch {
		case !naturalOverflow:
			return s.Of(base, s.Basis(colW), s.MinWidth(colW), s.Grow(tableFillGrowWeight(colW, padX)))
		case wrapCells:
			minW := ctx.wrappedMinWidth(colIdx, colW)
			// 按超出最小宽度的真实缺口分配剩余空间，保证短列绝不超出自然宽且长说明列获得最大折行宽。
			return s.Of(base, s.Basis(minW), s.MinWidth(minW), s.Grow(max(float32(1), colW-minW)))
		default:
			return s.Of(base, s.Width(colW), s.NoShrink(true))
		}
	}))
	align := s.Start
	switch ctx.aligns[colIdx] {
	case parser.AlignCenter:
		align = s.Center
	case parser.AlignRight:
		align = s.End
	}
	cellIdx := ctx.mc.cellsFlat[rd.cellsStart+colIdx]
	cellEl.Children(func() {
		if cellIdx < 0 {
			return
		}
		spec := markdown.TableCellSpec{
			Cell:   cellIdx,
			Header: rd.header,
			Align:  align,
			Wrap:   true,
		}
		if txtEl := ui.Untrack(func() ui.Element { return markdown.RenderCell(spec) }); txtEl != (ui.Element{}) {
			txtEl.Style(s.Dynamic(func() s.Attr {
				// 单行未溢出时保持 NoWrap 防止亚像素舍入误折行；溢出且处于折行态时允许自然折行。
				return s.NoWrap(!ctx.wrappedSig.Get() || !ctx.naturalOverflowMemo.Get())
			}))
		}
	})
}

// buildMarkdownTable 以与同页代码块同源的卡片外框渲染 Markdown 表格：
// - 外框圆角与柔和描边消费 markdownstyle.ResolveTableSurface，表头样式与行高延续既有正文节奏；
// - 默认自动折行：短表按短列克制权重铺满不吃死白，宽表按缺口分配折行，列数过多触及最小列宽时自动横向滚动；
// - 右上角悬停/聚焦显露无色差操作条（复制 Markdown、复制 TSV、按需切换横向滚动/自动换行）；
// - 单元格交由 markdown.MeasureCell / RenderCell 渲染，保留行内格式、文件芯片、悬停预览、流式淡入与 tabular-nums。
func (a *view) buildMarkdownTable(
	d *parser.Document, tableIdx int, opts *markdown.Options, msgID int, cwd, sessionID, paneID string,
	pal ui.Reader[theme.Palette], isReplyBody bool,
) {
	b := d.Block(tableIdx)
	cols := len(b.Align)
	if cols == 0 {
		return
	}
	// 自定义块延迟构建时可能已退出 theme.With，沿用装配正文时捕获的色板读取器；初始化快照显式 Untrack 防裸读取。
	th := ui.Untrack(func() *markdown.Theme {
		if isReplyBody {
			return a.replyMarkdownTheme(pal.Peek())
		}
		return a.baseMarkdownTheme(pal.Peek())
	})
	tableKey := formatTableKey(paneID, sessionID, msgID, b.Start)
	initWrapped := true
	if saved, ok := a.host.cache.mdTableWrap[tableKey]; ok {
		initWrapped = saved
	}
	readRed := func() bool { return a.app.ReduceMotion() || theme.ReducedOf(pal)() }
	reduced := ui.Untrack(readRed)

	padX := th.FontSize * th.TableCellPadding[0]
	padY := th.FontSize * th.TableCellPadding[1]
	rt := lookupTableRuntime(tableKey, msgID, opts)
	mc := a.measureMarkdownTableFor(&rt.measure, d, tableIdx, th, padX, 2*padX+2, cwd, sessionID, opts.ImageRevision(), opts)
	if len(mc.rows) == 0 {
		return
	}

	wrappedSig := ui.NewSignal(initWrapped)
	hoveredSig := ui.NewSignal(false)
	actionsHoveredSig := ui.NewSignal(false)

	wrapBox := ui.Box().Key("mdtbl-wrap-"+tableKey).Style(
		s.Width(s.Fill), s.BorderWidth(1), s.Overflow(s.Clip),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			surf := markdownstyle.ResolveTableSurface(cur, a.watchMarkdownProfile())
			return s.Of(s.Radius(surf.Radius), s.BorderColor(surf.Border))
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
	curAvail := ui.Untrack(func() float32 { return max(float32(0), wrapSize.Peek().Width-2) })
	colAnims := resolveTableColAnims(&rt.grow, tableColAnimOpts{
		cols:      cols,
		colWidths: mc.ColWidths,
		curAvail:  curAvail,
		wrapped:   initWrapped,
		reduced:   reduced,
		streaming: markdown.StreamingActive(),
	})

	naturalWMemo := ui.NewMemo(func() float32 {
		var sum float32
		for _, ca := range colAnims {
			sum += ca.Get()
		}
		return sum
	})
	naturalOverflowMemo := ui.NewMemo(func() bool {
		aw := availWMemo.Get()
		return aw > 0 && naturalWMemo.Get() > aw+1
	})

	hscroll := kit.EnsureScroll(&rt.scroll)
	var headRowSize ui.Reader[ui.Size]
	gridCtx := mdTableGridCtx{
		tableKey: tableKey, pal: pal, aligns: b.Align, mc: mc, colAnims: colAnims,
		fontSize: th.FontSize, padX: padX, padY: padY, readProf: a.watchMarkdownProfile,
		wrappedSig: wrappedSig, availWMemo: availWMemo, naturalWMemo: naturalWMemo,
		naturalOverflowMemo: naturalOverflowMemo,
	}
	wrappedMinTotalMemo := ui.NewMemo(func() float32 {
		var sum float32
		for i, col := range colAnims {
			sum += gridCtx.wrappedMinWidth(i, col.Get())
		}
		return sum
	})
	scrollOverflowMemo := ui.NewMemo(func() bool {
		aw := availWMemo.Get()
		if aw <= 0 {
			return false
		}
		if wrappedSig.Get() {
			return wrappedMinTotalMemo.Get() > aw+1
		}
		return naturalWMemo.Get() > aw+1
	})
	showWrapToggleMemo := ui.NewMemo(func() bool {
		return naturalOverflowMemo.Get() || !wrappedSig.Get()
	})
	gridCtx.wrappedMinTotalMemo = wrappedMinTotalMemo
	gridCtx.scrollOverflowMemo = scrollOverflowMemo

	markdownCopy := formatTableMarkdown(d, b.Align, mc)
	tsvCopy := formatTableTSV(d, mc)

	wrapBox.Children(func() {
		buildMarkdownTableGrid(gridCtx, hscroll, &headRowSize)
		thumbContentW := func() float32 {
			if wrappedSig.Get() {
				aw := availWMemo.Get()
				minW := wrappedMinTotalMemo.Get()
				if aw > 0 && minW > aw+1 {
					return minW
				}
				return 0
			}
			return naturalWMemo.Get()
		}
		table.HorizontalScrollThumb("mdtbl-hthumb-"+tableKey, hscroll, availWMemo, thumbContentW, hoveredSig, reduced)
		a.buildMarkdownTableActions(mdTableActionsSpec{
			pal:                pal,
			readProf:           a.watchMarkdownProfile,
			tableKey:           tableKey,
			defaultH:           th.FontSize*th.LineHeight + 2*padY,
			headRowSize:        &headRowSize,
			hscroll:            hscroll,
			wrappedSig:         wrappedSig,
			hoveredSig:         hoveredSig,
			actionsHoveredSig:  actionsHoveredSig,
			showWrapToggleMemo: showWrapToggleMemo,
			readRed:            readRed,
			markdownText:       markdownCopy,
			tsvText:            tsvCopy,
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
