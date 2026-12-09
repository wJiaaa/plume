// table.go 负责 Markdown 表格的 Retained 列宽同步、原生横向滚动及自定义表格的单元格测量与渲染辅助。
package markdown

import (
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/ui/atoms/layout"
)

type tableState struct {
	widths *ui.Signal[[]float32]
	aligns []parser.Align
	cells  map[*blockRow]cellWidth
	buf    []float32
}

type cellWidth struct {
	rev   uint32
	end   int
	width float32
}

func (st *viewState) syncTable(r *blockRow, j int, base spanStyle) {
	d := st.doc
	th := &st.th
	b := d.Block(j)
	ts := r.tab
	if ts == nil {
		ts = &tableState{
			widths: ui.NewSignalFunc[[]float32](nil, slices.Equal),
			cells:  map[*blockRow]cellWidth{},
		}
		r.tab = ts
	}
	ts.aligns = b.Align
	cols := len(b.Align)
	padX := th.Em(th.TableCellPadding[0])
	maxW := th.Em(th.TableMaxColumn)
	widths := slices.Grow(ts.buf[:0], cols)[:cols]
	clear(widths)
	if b.Open {
		copy(widths, ts.widths.Peek())
	}
	ts.buf = widths
	rows := st.kidsOf(r)
	for k := j + 1; k < b.Next; k = d.Block(k).Next {
		row := st.rowOf(r, k, 0)
		if row.number == nil {
			row.number = ui.NewSignal(0)
		}
		row.number.Set(rows.n)
		rb := d.Block(k)
		a := float32(1)
		if st.fade != nil && b.Open {
			a = st.fade(rb.Start)
		}
		row.alpha.Set(a)
		s := base
		if rb.Header {
			s.Weight = th.StrongWeight
		}
		cells := st.kidsOf(row)
		for cell := k + 1; cell < rb.Next && cells.n < cols; cell = d.Block(cell).Next {
			cr := st.rowOf(row, cell, 0)
			if cr.number == nil {
				cr.number = ui.NewSignal(0)
				cr.plain = ui.NewSignal("")
			}
			cr.number.Set(cells.n)
			built := st.syncPara(cr, cell, s)
			cb := d.Block(cell)
			cw, ok := ts.cells[cr]
			if !ok || built && (cw.rev != cb.Revision() || cw.end != cb.End || cb.Healed() || !cr.para.Fading) {
				cw = cellWidth{cb.Revision(), cb.End, st.measurePara(&cr.para, s)}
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
		}
	}
	if !slices.Equal(widths, ts.widths.Peek()) {
		ts.widths.Set(slices.Clone(widths))
	}
}

func (st *viewState) measurePara(p *para, s spanStyle) float32 {
	th := &st.th
	base := style.Of(
		style.Font(th.Font), style.FontSize(th.FontSize),
		optAttr(s.Weight != 0, style.FontWeight(style.Weight(s.Weight))),
		optAttr(s.Features != "", style.FontFeatures(s.Features)),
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

func (st *viewState) table(c *ui.Context, r *blockRow) {
	th := &st.th
	ts := r.tab
	padX, padY := th.Em(th.TableCellPadding[0]), th.Em(th.TableCellPadding[1])
	border := th.TableBorder
	sc := ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Align(style.Start), style.AlignSelf(style.Stretch))
	overX := layout.AttachNativeHorizontalPhysics(sc, nil, layout.NativeScrollHorizontalOptions{})
	sc.Children(func() {
		grid := ui.Column().Style(
			style.BorderWidth(1), style.BorderColor(border),
			style.Radius(th.Em(0.3)), style.Overflow(style.Clip), style.NoShrink(true),
			ui.LivePose(func() style.Transform {
				if ox := overX.Get(); ox != 0 {
					return style.Transform{X: -ox}
				}
				return style.Transform{}
			}),
		).Role(ui.RoleTable)
		grid.Children(func() {
			ui.For(r.kids, rowKey, func(row *blockRow) {
				header := row.key.header
				el := ui.Row().Role(ui.RoleRow).Style(style.Dynamic(func() style.Attr {
					s := style.Align(style.Stretch)
					if header {
						s = style.Of(s, style.Background(th.TableHeader))
					} else if row.number.Get()%2 == 1 && th.TableStripe.IsSet() {
						s = style.Of(s, style.Background(th.TableStripe))
					}
					if a := row.alpha.Get(); a < 1 {
						s = style.Of(s, style.Opacity(a))
					}
					return s
				}))
				el.Draw(func(p *ui.Painter, b ui.Rect) {
					if row.number.Peek() > 0 {
						p.Fill(ui.Rect{X: b.X, Y: b.Y, W: b.W, H: 1}, border, 0)
					}
				})
				el.Children(func() {
					ui.For(row.kids, rowKey, func(cell *blockRow) {
						role := ui.RoleCell
						if header {
							role = ui.RoleColumnHeader
						}
						box := ui.Column().Role(role).Style(style.Dynamic(func() style.Attr {
							k := cell.number.Get()
							s := style.Of(style.Padding(padY, padX), style.NoShrink(true))
							if w := ts.widths.Get(); k < len(w) {
								s = style.Of(s, style.Width(w[k]))
							}
							return s
						}))
						box.Label(cell.plain)
						box.Draw(func(p *ui.Painter, b ui.Rect) {
							if cell.number.Peek() > 0 {
								p.Fill(ui.Rect{X: b.X, Y: b.Y, W: 1, H: b.H}, border, 0)
							}
						})
						box.Children(func() {
							align := style.Start
							if k := cell.number.Peek(); k < len(ts.aligns) {
								switch ts.aligns[k] {
								case parser.AlignCenter:
									align = style.Center
								case parser.AlignRight:
									align = style.End
								}
							}
							s := style.TextAlign(align)
							if header {
								s = style.Of(s, style.FontWeight(style.Weight(th.StrongWeight)))
							}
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

// MeasureCell 测量当前 Markdown 视图中指定表格单元格的单行自然宽度（供 Options.Block 自定义表格调用）。
func MeasureCell(cell int, header bool) float32 {
	st := building
	if st == nil || cell < 0 || cell >= st.doc.Len() {
		return 0
	}
	cr, s := st.customCellRow(cell, header)
	if !cr.para.Measured {
		cr.para.Width = st.measurePara(&cr.para, s)
		cr.para.Measured = true
	}
	return cr.para.Width
}

// RenderCell 在当前 Markdown 视图内渲染表格单元格，保留完整行内格式、链接、文件签、悬停提示与流式淡入。
func RenderCell(cell int, header bool, align style.Alignment, wrap bool) ui.Element {
	st := building
	if st == nil || cell < 0 || cell >= st.doc.Len() {
		return ui.Element{}
	}
	cr, _ := st.customCellRow(cell, header)
	if st.themeTick != nil {
		ui.Watch(st.themeTick.Get, func(rev, prev uint64) {
			if rev != prev && cell >= 0 && cell < st.doc.Len() {
				st.syncPara(cr, cell, cellSpanStyle(st, header))
			}
		})
	}
	s := style.Of(style.TextAlign(align), style.FontFeatures("tnum"), optAttr(!wrap, style.NoWrap(true)))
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

func (st *viewState) themeColor(pick func(*Theme) style.Color) func() style.Color {
	return func() style.Color {
		if st.themeTick != nil {
			_ = st.themeTick.Get()
		}
		return pick(&st.th)
	}
}

func (st *viewState) bindThemeUpdates() {
	if st.o.ThemeFunc == nil {
		return
	}
	first := true
	ui.WatchFunc(st.o.ThemeFunc, func(next, _ *Theme) {
		if first {
			first = false
			return
		}
		resolved := resolve(next, DefaultTheme(ui.Untrack(st.c.Theme)))
		if resolved == st.th {
			return
		}
		st.th = resolved
		st.themeRev++
		st.themeTick.Set(st.themeRev)
		st.tick.Set(st.tick.Peek() + 1)
	}, func(a, b *Theme) bool { return a == b })
}
