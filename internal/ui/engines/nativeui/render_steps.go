// render_steps.go 实现 Check（数组多选/布尔勾选）、Steps/Step（步骤条与竖向时间线）以及卡片内无边框表格。
package nativeui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/theme"
)

const checkToggleAnimDuration = 150 * time.Millisecond

func checkHasValue(props map[string]any) bool {
	_, ok := props["value"]
	return ok
}

func checkIsChecked(st *BlockState, name string, hasVal bool, valStr string) bool {
	if st == nil || name == "" {
		return false
	}
	if !hasVal {
		return toBool(st.Value(name))
	}
	for _, it := range toSlice(st.Value(name)) {
		if formatAny(it) == valStr {
			return true
		}
	}
	return false
}

func toggleArrayValue(st *BlockState, name, valStr string) bool {
	cur := toSlice(st.Value(name))
	found := false
	next := make([]any, 0, len(cur)+1)
	for _, it := range cur {
		if formatAny(it) == valStr {
			found = true
			continue
		}
		next = append(next, it)
	}
	if !found {
		next = append(next, valStr)
	}
	return st.SetValue(name, next)
}

func (r *renderCtx) renderCheck(n *ResolvedNode) {
	pal := r.reader()
	readNode := r.nodeReader(n)
	key := r.nodeKey(n, "check")
	lblFn := func() string {
		cur := readNode()
		if txt := propString(cur.Props, "label", "text"); txt != "" {
			return txt
		}
		return cur.Text
	}
	initCur := ui.Untrack(readNode)
	name := propString(initCur.Props, "name", "id")
	hasVal := checkHasValue(initCur.Props)
	valStr := formatAny(initCur.Props["value"])
	disabled := !r.isInteractive() || propBool(initCur.Props, "disabled")
	if hasVal {
		_ = r.state.EnsureDefault(name, []any{})
	} else {
		_ = r.state.EnsureDefault(name, propBool(initCur.Props, "default", "checked"))
	}

	isCheckedFn := func() bool {
		_ = r.state.Rev()
		return checkIsChecked(r.state, name, hasVal, valStr)
	}
	palReduced := theme.ReducedOf(pal)
	isReduced := func() bool { return r.opts.ReducedMotion || palReduced() }

	checkProg := float32(0)
	if ui.Untrack(isCheckedFn) {
		checkProg = 1
	}
	animGen := 0

	var boxEl ui.Element
	startCheckAnim := func(target bool) {
		want := float32(0)
		if target {
			want = 1
		}
		animGen++
		gen := animGen
		if ui.Untrack(isReduced) || checkProg == want {
			checkProg = want
			if boxEl.Valid() {
				boxEl.Repaint()
			}
			return
		}
		start := checkProg
		var elapsed time.Duration
		ui.OnFrame(func(f ui.Frame) bool {
			if gen != animGen || ui.Untrack(isReduced) {
				if gen == animGen {
					checkProg = want
					if boxEl.Valid() {
						boxEl.Repaint()
					}
				}
				return false
			}
			if f.Delta > 0 {
				elapsed += f.Delta
			}
			u := float32(elapsed.Seconds() / checkToggleAnimDuration.Seconds())
			if u >= 1 {
				checkProg = want
				if boxEl.Valid() {
					boxEl.Repaint()
				}
				return false
			}
			checkProg = start + (want-start)*chartEaseOut(u)
			if boxEl.Valid() {
				boxEl.Repaint()
			}
			return true
		})
	}

	firstWatch := true
	ui.Watch(isCheckedFn, func(next, _ bool) {
		if firstWatch {
			firstWatch = false
			return
		}
		startCheckAnim(next)
	})

	var disFn func() bool
	if disabled {
		disFn = func() bool { return true }
	}
	var onClick func()
	if !disabled {
		onClick = func() {
			changed := false
			if hasVal {
				changed = toggleArrayValue(r.state, name, valStr)
			} else {
				changed = r.state.SetValue(name, !checkIsChecked(r.state, name, false, ""))
			}
			if changed {
				r.persist()
			}
		}
	}

	var extra []s.Attr
	if disabled {
		extra = append(extra, s.Opacity(0.5))
	}
	row := primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:        key,
		Label:      lblFn,
		Tone:       primitive.ToneGhost,
		Radius:     primitive.RadiusBtn,
		MinHeight:  36,
		FillWidth:  true,
		Padding:    s.Padding(theme.Space6, theme.Space8),
		Gap:        theme.Space10,
		Align:      s.Center,
		Justify:    s.Start,
		Selected:   isCheckedFn,
		Disabled:   disFn,
		ExtraStyle: extra,
		OnClick:    onClick,
		Children: func(primitive.InteractiveState) {
			boxEl = ui.Box().Style(s.Width(18), s.Height(18), s.NoShrink(true))
			theme.RepaintOn(boxEl, pal)
			boxEl.Draw(func(painter *ui.Painter, rect ui.Rect) {
				curPal := pal.Peek()
				p := checkProg
				bg := curPal.SettingsCard.MixOklab(curPal.Accent, p)
				uncheckedBorder := curPal.Line.MixOklab(curPal.InkFaint, 0.45)
				border := uncheckedBorder.MixOklab(curPal.Accent, p)
				painter.Fill(rect, border, 5)
				painter.Fill(ui.Rect{X: rect.X + 1.25, Y: rect.Y + 1.25, W: rect.W - 2.5, H: rect.H - 2.5}, bg, 3.75)
				if p > 0.05 {
					ck := (&ui.Path{}).
						MoveTo(rect.X+rect.W*0.24, rect.Y+rect.H*0.52).
						LineTo(rect.X+rect.W*0.43, rect.Y+rect.H*0.71).
						LineTo(rect.X+rect.W*0.77, rect.Y+rect.H*0.31)
					ck.Cap(ui.RoundCap).Join(ui.RoundJoin)
					painter.StrokePath(ck, 2.0, s.RGB(255, 255, 255).Alpha(p))
				}
			})
			ui.Text(lblFn).Style(
				s.FontSize(theme.FontControl),
				s.LineHeight(1.4),
				s.Grow(1),
				s.MinWidth(0),
				s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color {
					if isCheckedFn() {
						return cur.InkMuted
					}
					return cur.Ink
				})),
			)
		},
	})
	r.applyEnter(row, n)
}

func (r *renderCtx) collectStepNodes(n *ResolvedNode) []*ResolvedNode {
	if r.live != nil && n.Path != "" {
		slots := r.live.kidsSig(n.Path).Peek()
		out := make([]*ResolvedNode, 0, len(slots))
		for _, sl := range slots {
			if sl.typ != CompStep {
				continue
			}
			if rn := ui.Untrack(r.live.nodeSig(sl.path).Get); rn != nil {
				out = append(out, rn)
			}
		}
		return out
	}
	out := make([]*ResolvedNode, 0, len(n.Children))
	for _, ch := range n.Children {
		if ch != nil && ch.Type == CompStep {
			out = append(out, ch)
		}
	}
	return out
}

func (r *renderCtx) renderSteps(n *ResolvedNode) {
	pal := r.reader()
	readNode := r.nodeReader(n)
	key := r.nodeKey(n, "steps")
	stepsSigKeyFn := func() string {
		var b strings.Builder
		if r.live != nil && n.Path != "" {
			slots := r.live.kidsSig(n.Path).Get()
			for _, sl := range slots {
				if sl.typ != CompStep {
					continue
				}
				b.WriteString(sl.path)
				if rn := ui.Untrack(r.live.nodeSig(sl.path).Get); rn != nil && propString(rn.Props, "time") != "" {
					b.WriteString(":t")
				}
				b.WriteByte(',')
			}
		} else {
			b.WriteString(strconv.Itoa(len(n.Children)))
		}
		if _, hasCur := readNode().Props["current"]; hasCur {
			b.WriteString("|c")
		}
		return b.String()
	}
	wrap := ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(0))
	r.applyEnter(wrap, n)
	wrap.Children(func() {
		ui.DynamicOn(stepsSigKeyFn, func(_ string) {
			steps := r.collectStepNodes(n)
			if len(steps) == 0 {
				return
			}
			_, hasCurrent := ui.Untrack(readNode).Props["current"]
			hasAnyTime := false
			for _, st := range steps {
				if propString(st.Props, "time") != "" {
					hasAnyTime = true
					break
				}
			}
			for i, step := range steps {
				idx := i
				isLast := i == len(steps)-1
				stepReader := r.nodeReader(step)
				titleFn := func() string { return propString(stepReader().Props, "title", "label") }
				timeFn := func() string { return propString(stepReader().Props, "time") }
				bodyFn := func() string {
					cur := stepReader()
					if txt := propString(cur.Props, "text"); txt != "" {
						return txt
					}
					return cur.Text
				}
				toneFn := func() string { return strings.ToLower(propString(stepReader().Props, "tone")) }
				stepState := func() int {
					// 0=待办, 1=当前, 2=已完成（1-based current）
					if !hasCurrent {
						return 0
					}
					curIdx := int(propFloat(readNode().Props, 1, "current"))
					if idx+1 < curIdx {
						return 2
					}
					if idx+1 == curIdx {
						return 1
					}
					return 0
				}
				bottomPad := theme.Space12
				if isLast {
					bottomPad = 0
				}
				ui.Row().Key(fmt.Sprintf("%s-s-%d", key, idx)).Style(s.Width(s.Fill), s.Gap(theme.Space10), s.Align(s.Stretch)).Children(func() {
					if !hasCurrent && hasAnyTime {
						ui.Text(timeFn).Style(
							s.Width(52), s.NoShrink(true),
							s.FontSize(theme.FontCaption), s.FontFeatures("tnum"),
							s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })),
							s.Padding(2, 0, 0, 0),
						)
					}
					railW := float32(14)
					if hasCurrent {
						railW = 22
					}
					ui.Column().Style(s.Width(railW), s.NoShrink(true), s.Align(s.Center)).Children(func() {
						dot := ui.Box().Style(s.Width(railW), s.Height(railW), s.NoShrink(true))
						theme.RepaintOn(dot, pal)
						if hasCurrent {
							firstStepSt := true
							ui.Watch(stepState, func(_, _ int) {
								if firstStepSt {
									firstStepSt = false
									return
								}
								dot.Repaint()
							})
						}
						dot.Draw(func(painter *ui.Painter, rect ui.Rect) {
							curPal := pal.Peek()
							if hasCurrent {
								stCode := ui.Untrack(stepState)
								if stCode == 2 {
									painter.Fill(rect, curPal.Accent, rect.W/2)
									ck := (&ui.Path{}).
										MoveTo(rect.X+rect.W*0.28, rect.Y+rect.H*0.52).
										LineTo(rect.X+rect.W*0.45, rect.Y+rect.H*0.69).
										LineTo(rect.X+rect.W*0.74, rect.Y+rect.H*0.33)
									ck.Cap(ui.RoundCap).Join(ui.RoundJoin)
									painter.StrokePath(ck, 2.0, s.RGB(255, 255, 255))
									return
								}
								if stCode == 1 {
									cx, cy := rect.X+rect.W/2, rect.Y+rect.H/2
									painter.Fill(rect, curPal.Accent.Alpha(0.14), rect.W/2)
									painter.StrokePath((&ui.Path{}).Circle(cx, cy, rect.W/2-0.75), 1.5, curPal.Accent)
									lay := painter.ShapeText(strconv.Itoa(idx+1), s.Of(s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightSemibold), s.FontFeatures("tnum")), 0)
									painter.Text(lay, rect.X+(rect.W-lay.Width)/2, rect.Y+(rect.H-lay.Height)/2, curPal.Accent)
									return
								}
								cx, cy := rect.X+rect.W/2, rect.Y+rect.H/2
								painter.Fill(rect, curPal.SettingsCard, rect.W/2)
								pendingBorder := curPal.Line.MixOklab(curPal.InkFaint, 0.45)
								painter.StrokePath((&ui.Path{}).Circle(cx, cy, rect.W/2-0.65), 1.25, pendingBorder)
								lay := painter.ShapeText(strconv.Itoa(idx+1), s.Of(s.FontSize(theme.FontMicro), s.FontFeatures("tnum")), 0)
								painter.Text(lay, rect.X+(rect.W-lay.Width)/2, rect.Y+(rect.H-lay.Height)/2, curPal.InkMuted)
								return
							}
							col := toneAccentColor(curPal, ui.Untrack(toneFn))
							cx, cy := rect.X+rect.W/2, rect.Y+7
							painter.Fill(ui.Rect{X: cx - 4.5, Y: cy - 4.5, W: 9, H: 9}, col, 4.5)
						})
						if !isLast {
							ui.Box().Style(
								s.Width(1.5), s.Grow(1), s.MinHeight(12), s.Margin(2, 0),
								s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color {
									if hasCurrent && stepState() == 2 {
										return cur.Accent.Alpha(0.55)
									}
									return cur.Line
								})),
							)
						}
					})
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2), s.Padding(0, 0, bottomPad, 0)).Children(func() {
						ui.Show(func() bool { return titleFn() != "" }, func() {
							ui.Text(titleFn).Style(
								s.FontSize(theme.FontControl),
								s.FontWeight(func() s.Weight {
									if hasCurrent && stepState() == 1 {
										return theme.WeightSemibold
									}
									return theme.WeightMedium
								}),
								s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color {
									if hasCurrent && stepState() == 0 {
										return cur.InkMuted
									}
									return cur.Ink
								})),
							)
						})
						ui.Show(func() bool { return bodyFn() != "" }, func() {
							ui.Text(bodyFn).Style(
								s.FontSize(theme.FontSmall), s.LineHeight(1.45),
								s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })),
							).Selectable()
						})
						r.renderChildren(step)
					})
				})
			}
		})
	})
}

func (r *renderCtx) renderBorderlessTable(n *ResolvedNode, key string, cols []tableColDef, specCols []table.TableColumn, rows []any) {
	pal := r.reader()
	inkCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })
	mutedCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })
	lineCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })
	headBg := theme.ColorOf(pal, func(cur theme.Palette) s.Color {
		return cur.Ink.Alpha(theme.Lerp(0.035, 0.06, cur.DarkMix))
	})
	padY := float32(8)
	padX := theme.Space8
	if propBool(n.Props, "compact") {
		padY = theme.Space6
		padX = theme.Space6
	}
	cellAttrs := func(sc table.TableColumn) []s.Attr {
		attrs := []s.Attr{s.Grow(1), s.MinWidth(0), s.Align(s.Center)}
		switch sc.Align {
		case table.AlignCenter:
			attrs = append(attrs, s.Justify(s.Center))
		case table.AlignRight:
			attrs = append(attrs, s.Justify(s.End))
		default:
			attrs = append(attrs, s.Justify(s.Start))
		}
		if sc.Numeric {
			attrs = append(attrs, s.FontFeatures("tnum"))
		}
		return attrs
	}
	ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(0)).Children(func() {
		ui.Row().Key(key+"-head").Style(
			s.Width(s.Fill), s.Padding(padY, padX), s.Gap(theme.Space6), s.Align(s.Center),
			s.Radius(6), s.Background(headBg),
		).Children(func() {
			for _, sc := range specCols {
				ui.Row().Style(cellAttrs(sc)...).Children(func() {
					ui.Text(sc.Title).Style(
						s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium),
						s.TextColor(mutedCol), s.MinWidth(0),
					)
				})
			}
		})
		for rIdx := range rows {
			rowStyle := []s.Attr{s.Width(s.Fill), s.Padding(padY, padX), s.Gap(theme.Space6), s.Align(s.Center)}
			if rIdx < len(rows)-1 {
				rowStyle = append(rowStyle, s.BorderWidth(0, 0, 1, 0), s.BorderColor(lineCol))
			}
			ui.Row().Key(fmt.Sprintf("%s-r-%d", key, rIdx)).Style(rowStyle...).Children(func() {
				for cIdx, sc := range specCols {
					txt := extractCellText(rows[rIdx], cols[cIdx].Key, cIdx)
					tAttrs := []s.Attr{s.FontSize(theme.FontSmall), s.TextColor(inkCol), s.MinWidth(0)}
					if sc.Numeric {
						tAttrs = append(tAttrs, s.FontFeatures("tnum"))
					}
					ui.Row().Style(cellAttrs(sc)...).Children(func() {
						ui.Text(txt).Style(tAttrs...).Selectable()
					})
				}
			})
		}
	})
}
