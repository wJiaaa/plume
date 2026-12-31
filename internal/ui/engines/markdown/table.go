// table.go 负责 Markdown 表格的 Retained 列宽同步、原生横向滚动及自定义表格的单元格测量与渲染辅助。
package markdown

import (
	"hash/maphash"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/ui/atoms/layout"
)

type tableState struct {
	widths *ui.Signal[[]float32]
	cells  map[*blockRow]cellWidth
	buf    []float32
}

// tableColumnRule 将表格单元格左侧分隔线收口为有界 PaintMaterial，
// 避免缩放或滚动后 Draw 未知绘制边界导致离屏单元格被迫重绘。
type tableColumnRule struct {
	st     *viewState
	column *ui.Signal[int]
}

func (r tableColumnRule) PaintMaterial(p *ui.Painter, b ui.Rect, _ [4]float32) {
	if r.column.Peek() == 0 {
		return
	}
	b.W = 1
	p.Fill(b, r.st.th.TableBorder, 0)
}

type cellWidth struct {
	rev   uint32
	end   int
	width float32
}

func mergeTableCellStyle(base, cell spanStyle) spanStyle {
	if base.Color.IsSet() && !cell.Color.IsSet() {
		cell.Color = base.Color
	}
	if base.Weight > 0 && cell.Weight == 0 {
		cell.Weight = base.Weight
	}
	return cell
}

func (st *viewState) syncTable(r *blockRow, j int, base spanStyle) {
	d := st.doc
	th := &st.th
	b := d.Block(j)
	ts := r.tab
	freshTab := ts == nil
	if freshTab {
		ts = &tableState{
			cells: map[*blockRow]cellWidth{},
		}
		r.tab = ts
	}
	cols := len(b.Align)
	padX := th.Em(th.TableCellPadding[0])
	maxW := th.Em(th.TableMaxColumn)
	widths := slices.Grow(ts.buf[:0], cols)[:cols]
	clear(widths)
	// 文档末尾表格落定后 b.Open 仍可能为真，仅在流式写入期间保持列宽单调扩张。
	writing := b.Open && d.Streaming()
	if writing && ts.widths != nil {
		copy(widths, ts.widths.Peek())
	}
	ts.buf = widths
	rows := st.kidsOf(r)
	contentOrLinkChanged := false
	for k := j + 1; k < b.Next; k = d.Block(k).Next {
		rb := d.Block(k)
		a := float32(1)
		if st.fade != nil && writing {
			a = st.fade(rb.Start)
		}
		row := st.setLook(r, st.rowOf(r, k, 0), blockLook{alpha: a})
		if row.number == nil {
			row.number = ui.NewSignal(rows.n)
		} else {
			row.number.Set(rows.n)
		}
		cells := st.kidsOf(row)
		for cell := k + 1; cell < rb.Next && cells.n < cols; cell = d.Block(cell).Next {
			cr := st.rowOf(row, cell, 0)
			if cr.number == nil {
				cr.number = ui.NewSignal(cells.n)
			} else {
				cr.number.Set(cells.n)
			}
			cellStyle := mergeTableCellStyle(base, cellSpanStyle(st, rb.Header))
			wasBuilt, prevThemeRev := cr.built, cr.themeRev
			built := st.syncPara(cr, cell, cellStyle)
			if cr.plain == nil {
				cr.plain = ui.NewSignal(paraPlainText(&cr.para))
			}
			if built && (!wasBuilt || prevThemeRev == st.themeRev()) {
				contentOrLinkChanged = true
			}
			cb := d.Block(cell)
			cw, ok := ts.cells[cr]
			if !ok || built && (cw.rev != cb.Revision() || cw.end != cb.End || cb.Healed() || !cr.para.Fading) {
				cw = cellWidth{cb.Revision(), cb.End, st.measurePara(&cr.para, cellStyle)}
				ts.cells[cr] = cw
			}
			widths[cells.n] = max(widths[cells.n], min(cw.width, maxW)+2*padX+1)
			cells.add(cr)
		}
		st.setKids(row, &cells)
		rows.add(row)
	}
	st.setKids(r, &rows)
	for cr := range ts.cells {
		if cr.pass != st.pass {
			delete(ts.cells, cr)
			contentOrLinkChanged = true
		}
	}
	if ts.widths == nil {
		ts.widths = ui.NewSignalFunc(slices.Clone(widths), slices.Equal)
	} else if !slices.Equal(widths, ts.widths.Peek()) {
		ts.widths.Set(slices.Clone(widths))
	}
	if contentOrLinkChanged {
		r.tableLinkVer++
	}
}

func (st *viewState) tableHookSignature(r *blockRow, j int, b *parser.Block) [6]uint64 {
	st.doc.Inlines(j)
	tableSrc := st.doc.Source()[b.Start:b.End]
	srcHash := maphash.String(seenSeed, tableSrc)
	head := (uint64(b.End) << 32) | uint64(b.Revision())
	var streamBit uint64
	if st.reveal.Active() {
		streamBit = 1 << 31
	}
	nextSlot := (uint64(b.Next) << 32) | streamBit | (r.tableLinkVer & 0x7fffffff)
	var imgRev uint64
	if r.tableHasImages || strings.Contains(tableSrc, "![") || strings.Contains(tableSrc, "<img") {
		imgRev = st.curImageRev
	}
	// 签名仅纳入结构、流式落定、作用域、解析器集、图库修订与表内真实链接变更计数（tableLinkVer）；
	// 原始 ResolveRevision/LinkIconRevision 交由 syncCustomTableCells 逐单元格核对，避免无关全局刷新整表卸载重建并清空选区。
	return [6]uint64{
		head,
		nextSlot,
		maphash.String(seenSeed, st.curResolveScope),
		uint64(st.curResolvers),
		imgRev,
		srcHash,
	}
}

func (st *viewState) syncHookedTable(r *blockRow, j int, b *parser.Block) {
	if r.ver == nil {
		if st.needTextResolverWatch() {
			st.preSyncCustomTableCells(r, j)
		}
		r.ver, r.hookSeen = ui.NewSignal(0), st.tableHookSignature(r, j, b)
		return
	}
	now := st.tableHookSignature(r, j, b)
	if now != r.hookSeen {
		// 表格因结构/流式落定触发重建时，仍需在当前 pass 登记单元格文本行，防止 followResolvers 丢失无修订号 LinkColor/CodeLink 订阅。
		if r.hookState != hookFallback && st.needTextResolverWatch() {
			st.preSyncCustomTableCells(r, j)
		}
		r.hookSeen = now
		r.ver.Update(func(n int) int { return n + 1 })
		return
	}
	if r.hookState != hookHandled {
		return
	}
	if st.syncCustomTableCells(r, b) {
		r.tableLinkVer++
		r.hookSeen = st.tableHookSignature(r, j, b)
		r.ver.Update(func(n int) int { return n + 1 })
	}
}

func (st *viewState) preSyncCustomTableCells(r *blockRow, j int) {
	d := st.doc
	b := d.Block(j)
	for rowIdx := j + 1; rowIdx < b.Next; rowIdx = d.Block(rowIdx).Next {
		rb := d.Block(rowIdx)
		s := cellSpanStyle(st, rb.Header)
		for cell := rowIdx + 1; cell < rb.Next; cell = d.Block(cell).Next {
			cr := st.rowOf(r, cell, 0)
			st.syncPara(cr, cell, s)
		}
	}
}

func (st *viewState) customTableNeedsSync(r *blockRow, b *parser.Block) (bool, uint64, uint64) {
	endOff := max(b.End-1, b.Start)
	beyondSettled := st.settledBefore == 0 || endOff >= st.settledBefore
	tableFading := r.tableCellsFading ||
		(st.fade != nil && beyondSettled && st.fade(endOff) < 1) ||
		(st.streamEffect != nil && beyondSettled && !st.streamEffect(endOff, st.th.Text, st.th.FontSize).Settled)
	curThemeRev := st.themeRev()
	curSearchRev := st.searchRev()
	return tableFading || r.themeRev != curThemeRev || r.searchRev != curSearchRev, curThemeRev, curSearchRev
}

func (st *viewState) customCellLinksChanged(cr *blockRow, watchText bool) bool {
	if !cr.built {
		return false
	}
	resRev, resScope, resTracked := st.curResolveRev, st.curResolveScope, st.curResolveTracked
	iconRev := st.curLinkIconRev
	needResolve := watchText || (resTracked && (cr.resolveRev != resRev || cr.resolveScope != resScope || st.curResolvers != cr.para.Resolvers))
	needVisual := (cr.para.QueriedLinkIcon || len(cr.linkSnaps) > 0) && (cr.linkIconRev != iconRev || (resTracked && cr.resolveRev != resRev))
	if !needResolve && !needVisual {
		return false
	}
	if (needResolve && !st.sameResolved(cr.i, cr)) || (needVisual && !st.sameLinkVisuals(cr.i, cr)) {
		return true
	}
	cr.resolveRev = resRev
	cr.resolveScope = resScope
	cr.linkIconRev = iconRev
	return false
}

func (st *viewState) syncCustomTableCells(r *blockRow, b *parser.Block) bool {
	if len(r.customCells) == 0 {
		return false
	}
	watchText := st.needTextResolverWatch()
	needSync, curThemeRev, curSearchRev := st.customTableNeedsSync(r, b)
	stillFading := false
	linkChanged := false
	for _, cr := range r.customCells {
		cr.pass = st.pass
		if cr.i < 0 || cr.i >= st.doc.Len() {
			continue
		}
		cellLinkChanged := st.customCellLinksChanged(cr, watchText)
		if cellLinkChanged {
			linkChanged = true
		}
		if watchText && !needSync && !cellLinkChanged {
			st.texts = append(st.texts, textRow{cr, cr.i})
		}
		// 链接解析或颜色变更时须立即同步 cr.para，既让同帧 followResolvers 看到最新 Resolved 避免循环唤醒，
		// 也让随后重建的 RenderCell 直接复用已同步单元格避免二次构段。
		if needSync || cellLinkChanged {
			st.syncPara(cr, cr.i, cellSpanStyle(st, cr.cellStyle.header))
			if cr.para.Fading || (cr.overlay != nil && cr.overlay.active) {
				stillFading = true
			}
			if cr.para.QueriedImage {
				r.tableHasImages = true
			}
		}
	}
	if needSync {
		r.tableCellsFading = stillFading
		r.themeRev = curThemeRev
		r.searchRev = curSearchRev
	}
	return linkChanged
}

func (st *viewState) measurePara(p *para, s spanStyle) float32 {
	th := &st.th
	fontSize := th.FontSize
	if s.Size != 0 {
		fontSize = s.Size
	}
	base := style.Of(
		style.Font(th.Font), style.FontSize(fontSize),
		optAttr(s.Weight != 0, style.FontWeight(style.Weight(s.Weight))),
		optAttr(s.Features != "", style.FontFeatures(s.Features)),
		optAttr(s.LetterSpacing != 0, style.LetterSpacing(s.LetterSpacing)),
	)
	var total float32
	for i := range p.Pieces {
		if len(p.Pieces[i].Spans) == 0 {
			continue
		}
		total += st.c.ShapeRichText(p.Pieces[i].Spans, base, 0).Width
	}
	return total
}

func (st *viewState) table(r *blockRow) {
	ts := r.tab
	sc := ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Align(style.Start), style.AlignSelf(style.Stretch))
	overX := layout.AttachNativeHorizontalPhysics(sc, nil, layout.NativeScrollHorizontalOptions{})
	sc.Children(func() {
		grid := ui.Column().Style(
			style.Dynamic(func() style.Attr {
				st.watchTheme()
				radius := st.th.TableRadius
				if radius <= 0 {
					radius = st.th.Em(0.3)
				}
				return style.Of(
					style.BorderWidth(1),
					style.BorderColor(st.th.TableBorder),
					style.Radius(radius),
				)
			}),
			style.Overflow(style.Clip), style.NoShrink(true),
			ui.LivePose(func() style.Transform {
				if ox := overX.Get(); ox != 0 {
					return style.Transform{X: -ox}
				}
				return style.Transform{}
			}),
		).Role(ui.RoleTable)
		grid.Children(func() {
			ui.For(kidsSignal(r), rowKey, func(row *blockRow) {
				header := row.key.header
				if row.lookSig == nil && !st.settled() {
					row.lookSig = ui.NewSignal(row.look)
				} else if row.lookSig == nil {
					row.fixed = true
				}
				el := ui.Row().Role(ui.RoleRow).Style(style.Dynamic(func() style.Attr {
					st.watchTheme()
					s := style.Align(style.Stretch)
					if header {
						s = style.Of(s, style.Background(st.th.TableHeader))
					} else if row.number.Get() > 0 && row.number.Get()%2 == 0 && st.th.TableStripe.IsSet() {
						s = style.Of(s, style.Background(st.th.TableStripe))
					}
					a := row.look.alpha
					if row.lookSig != nil {
						a = row.lookSig.Get().alpha
					}
					if a < 1 {
						s = style.Of(s, style.Opacity(a))
					}
					return s
				}))
				el.Draw(func(p *ui.Painter, b ui.Rect) {
					n := row.number.Peek()
					if n <= 0 {
						return
					}
					lineCol := st.th.TableBorder
					if n > 1 && st.th.TableRowDivider.IsSet() {
						lineCol = st.th.TableRowDivider
					}
					p.Fill(ui.Rect{X: b.X, Y: b.Y, W: b.W, H: 1}, lineCol, 0)
				})
				st.repaintOnTheme(el)
				el.Children(func() {
					ui.For(kidsSignal(row), rowKey, func(cell *blockRow) {
						role := ui.RoleCell
						if header {
							role = ui.RoleColumnHeader
						}
						box := ui.Column().Role(role).Style(style.Dynamic(func() style.Attr {
							st.watchTheme()
							k := cell.number.Get()
							padX := st.th.Em(st.th.TableCellPadding[0])
							padY := st.th.Em(st.th.TableCellPadding[1])
							s := style.Of(style.Padding(padY, padX), style.NoShrink(true))
							if w := ts.widths.Get(); k < len(w) {
								s = style.Of(s, style.Width(w[k]))
							}
							return s
						}))
						box.Label(cell.plain)
						if !st.th.TableRowDivider.IsSet() {
							box.Material(tableColumnRule{st: st, column: cell.number})
						}
						st.repaintOnTheme(box)
						box.Children(func() {
							align := style.Start
							switch cell.key.align {
							case parser.AlignCenter:
								align = style.Center
							case parser.AlignRight:
								align = style.End
							}
							s := style.Of(
								style.TextAlign(align),
								style.FontFeatures("tnum"),
								optAttr(header && st.th.StrongWeight > 0, style.FontWeight(style.Weight(st.th.StrongWeight))),
							)
							cell.cellStyle = tableCellOverlayStyle{isCell: true, header: header, align: align}
							st.text(cell, s)
						})
					})
				})
			})
		})
	})
}

func cellSpanStyle(st *viewState, header bool) spanStyle {
	s := spanStyle{Features: "tnum"}
	if header {
		s.Weight = 600
		s.Color = st.th.Strong
	}
	return s
}

func (st *viewState) customCellRow(cell int, header bool) (*blockRow, spanStyle) {
	parent := st.cur
	if parent == nil {
		parent = st.root
	}
	cr := st.rowOf(parent, cell, 0)
	s := cellSpanStyle(st, header)
	st.syncPara(cr, cell, s)
	return cr, s
}

// TableCellSpec 描述自定义表格单元格的测量与渲染选项。
type TableCellSpec struct {
	Cell   int
	Header bool
	Align  style.Alignment
	Wrap   bool
}

// MeasureCell 测量当前 Markdown 视图中指定表格单元格的单行自然宽度（供 Options.Block 自定义表格调用）。
func MeasureCell(spec TableCellSpec) float32 {
	st := building
	if st == nil || spec.Cell < 0 || spec.Cell >= st.doc.Len() {
		return 0
	}
	return ui.Untrack(func() float32 {
		cr, s := st.customCellRow(spec.Cell, spec.Header)
		if !cr.para.Measured {
			cr.para.Width = st.measurePara(&cr.para, s)
			cr.para.Measured = true
		}
		return cr.para.Width
	})
}

// RenderCell 在当前 Markdown 视图内渲染表格单元格，保留完整行内格式、链接、文件签、悬停提示与流式淡入。
func RenderCell(spec TableCellSpec) ui.Element {
	st := building
	if st == nil || spec.Cell < 0 || spec.Cell >= st.doc.Len() {
		return ui.Element{}
	}
	cr := ui.Untrack(func() *blockRow {
		row, _ := st.customCellRow(spec.Cell, spec.Header)
		return row
	})
	if st.cur != nil && st.cur.key.kind == parser.Table {
		st.cur.customCells = append(st.cur.customCells, cr)
		if cr.para.Fading || (cr.overlay != nil && cr.overlay.active) {
			st.cur.tableCellsFading = true
		}
		if cr.para.QueriedImage {
			st.cur.tableHasImages = true
		}
	}
	if st.themeTick != nil || st.searchTick != nil {
		first := true
		ui.Watch(func() [2]uint64 {
			var tv, sv uint64
			if st.themeTick != nil {
				tv = st.themeTick.Get()
			}
			if st.searchTick != nil {
				sv = st.searchTick.Get()
			}
			return [2]uint64{tv, sv}
		}, func(cur, prev [2]uint64) {
			if first {
				first = false
				return
			}
			if cur != prev && spec.Cell >= 0 && spec.Cell < st.doc.Len() {
				st.syncPara(cr, spec.Cell, cellSpanStyle(st, spec.Header))
			}
		})
	}
	cr.cellStyle = tableCellOverlayStyle{
		isCell: true,
		header: spec.Header,
		noWrap: !spec.Wrap,
		align:  spec.Align,
	}
	if cr.overlay != nil && cr.overlay.active {
		st.syncParagraphStreamOverlay(cr, true, st.streamOverlayCfg, st.streamOverlayDark)
	}
	s := style.Of(
		style.TextAlign(spec.Align),
		style.FontFeatures("tnum"),
		optAttr(!spec.Wrap, style.NoWrap(true)),
	)
	return st.text(cr, s)
}

// StreamingActive 报告当前正在构建的 Markdown 视图是否仍处于流式释出或淡入动画期。
func StreamingActive() bool {
	st := building
	if st == nil {
		return false
	}
	return st.reveal.Active()
}

// resolveViewTheme 统一解析默认主题与自定义主题回调：始终基于窗口当前 c.Theme() 派生底板，
// 再在 Options.Theme 非空时叠合自定义字段，确保默认主题视图（如插件市场 README）也能热响应窗口切肤。
func resolveViewTheme(c *ui.Context, o *Options) Theme {
	base := DefaultTheme(c.Theme())
	if o == nil || o.Theme == nil {
		return *base
	}
	return resolve(o.Theme(), base)
}

func themeEqual(a, b Theme) bool {
	ac, bc := a.CodeColors, b.CodeColors
	a.CodeColors, b.CodeColors = nil, nil
	if a != b {
		return false
	}
	if ac == bc {
		return true
	}
	if ac == nil || bc == nil {
		return false
	}
	return *ac == *bc
}

func (st *viewState) themeRev() uint64 {
	if st.themeTick == nil {
		return 0
	}
	return st.themeTick.Peek()
}

func (st *viewState) watchTheme() {
	if st.themeTick != nil {
		_ = st.themeTick.Get()
	}
}

func (st *viewState) repaintOnTheme(el ui.Element) {
	if st.themeTick == nil || !el.Valid() {
		return
	}
	first := true
	ui.Watch(st.themeTick.Get, func(_, _ uint64) {
		if first {
			first = false
			return
		}
		if el.Valid() {
			el.Repaint()
		}
	})
}

func (st *viewState) themeColor(pick func(*Theme) style.Color) func() style.Color {
	return func() style.Color {
		st.watchTheme()
		return pick(&st.th)
	}
}

func (st *viewState) bindThemeUpdates() {
	first := true
	ui.WatchFunc(func() Theme {
		return resolveViewTheme(st.c, st.o)
	}, func(resolved, _ Theme) {
		if first {
			first = false
			return
		}
		if themeEqual(resolved, st.th) {
			return
		}
		st.th = resolved
		st.themeTick.Set(st.themeTick.Peek() + 1)
		st.tick.Set(st.tick.Peek() + 1)
	}, themeEqual)
}
