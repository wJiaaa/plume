// render_steps.go 实现 Check（数组多选/布尔勾选）、Steps/Step（步骤条与竖向时间线）以及卡片内无边框表格。
package nativeui

import (
	"fmt"
	"sort"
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

type checkStructKey struct {
	name     string
	hasVal   bool
	valStr   string
	disabled bool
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
	keyFn := func() checkStructKey {
		cur := readNode()
		return checkStructKey{
			name:     propString(cur.Props, "name", "id"),
			hasVal:   checkHasValue(cur.Props),
			valStr:   formatAny(cur.Props["value"]),
			disabled: !r.isInteractive() || propBool(cur.Props, "disabled"),
		}
	}
	palReduced := theme.ReducedOf(pal)
	isReduced := func() bool { return r.opts.ReducedMotion || palReduced() }

	wrap := ui.Box().Key(key + "-wrap").Style(s.Width(s.Fill))
	r.applyEnter(wrap, n)
	wrap.Children(func() {
		ui.DynamicOn(keyFn, func(ck checkStructKey) {
			initCur := ui.Untrack(readNode)
			recordNodeBuild("check", initCur.Path)
			if ck.hasVal {
				_ = r.state.EnsureDefault(ck.name, []any{})
			} else {
				_ = r.state.EnsureDefault(ck.name, propBool(initCur.Props, "default", "checked"))
			}

			isCheckedFn := func() bool {
				_ = r.state.Rev()
				return checkIsChecked(r.state, ck.name, ck.hasVal, ck.valStr)
			}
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
				start, elapsed := checkProg, time.Duration(0)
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
					if u := float32(elapsed.Seconds() / checkToggleAnimDuration.Seconds()); u >= 1 {
						checkProg = want
						if boxEl.Valid() {
							boxEl.Repaint()
						}
						return false
					} else {
						checkProg = start + (want-start)*chartEaseOut(u)
					}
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
			var onClick func()
			var extra []s.Attr
			if ck.disabled {
				disFn = func() bool { return true }
				extra = append(extra, s.Opacity(0.5))
			} else {
				onClick = func() {
					changed := false
					if ck.hasVal {
						changed = toggleArrayValue(r.state, ck.name, ck.valStr)
					} else {
						changed = r.state.SetValue(ck.name, !checkIsChecked(r.state, ck.name, false, ""))
					}
					if changed {
						r.persist()
					}
				}
			}

			primitive.ClickableBox(primitive.ClickableBoxSpec{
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
						uncheckedBorder := curPal.Line
						if curPal.DarkMix > 0 {
							uncheckedBorder = curPal.Ink.Alpha(0.24)
						}
						border := uncheckedBorder.MixOklab(curPal.Accent, p)
						painter.Fill(rect, border, 5)
						painter.Fill(ui.Rect{X: rect.X + 1.25, Y: rect.Y + 1.25, W: rect.W - 2.5, H: rect.H - 2.5}, bg, 3.75)
						if p > 0.05 {
							ckPath := (&ui.Path{}).
								MoveTo(rect.X+rect.W*0.24, rect.Y+rect.H*0.52).
								LineTo(rect.X+rect.W*0.43, rect.Y+rect.H*0.71).
								LineTo(rect.X+rect.W*0.77, rect.Y+rect.H*0.31)
							ckPath.Cap(ui.RoundCap).Join(ui.RoundJoin)
							painter.StrokePath(ckPath, 2.0, s.RGB(255, 255, 255).Alpha(p))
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
		})
	})
}

type stepSlot struct {
	path string
}

type stepDotSnap struct {
	hasCur bool
	state  int
	idx    int
	tone   string
}

func (r *renderCtx) renderSteps(n *ResolvedNode) {
	pal := r.reader()
	readNode := r.nodeReader(n)
	key := r.nodeKey(n, "steps")
	staticMap := map[string]*ResolvedNode{}
	var staticSlots []stepSlot
	if r.live == nil {
		for i, ch := range n.Children {
			if ch == nil || ch.Type != CompStep {
				continue
			}
			p := ch.Path
			if p == "" {
				p = strconv.Itoa(i)
			}
			staticMap[p] = ch
			staticSlots = append(staticSlots, stepSlot{path: p})
		}
	}
	stepSlotsFn := func() []stepSlot {
		if r.live != nil && n.Path != "" {
			slots := r.live.kidsSig(n.Path).Get()
			out := make([]stepSlot, 0, len(slots))
			for _, sl := range slots {
				if sl.typ == CompStep {
					out = append(out, stepSlot{path: sl.path})
				}
			}
			return out
		}
		return staticSlots
	}
	readStepByPath := func(p string) *ResolvedNode {
		if r.live != nil {
			return r.live.nodeSig(p).Get()
		}
		return staticMap[p]
	}
	hasCurrentFn := func() bool {
		cur := readNode()
		if cur == nil {
			return false
		}
		_, ok := cur.Props["current"]
		return ok
	}
	hasAnyTimeFn := func() bool {
		for _, sl := range stepSlotsFn() {
			if st := readStepByPath(sl.path); st != nil && propString(st.Props, "time") != "" {
				return true
			}
		}
		return false
	}

	wrap := ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(0))
	r.applyEnter(wrap, n)
	wrap.Children(func() {
		ui.For(stepSlotsFn, func(sl stepSlot) string { return sl.path }, func(sl stepSlot) {
			recordNodeBuild("step", sl.path)
			stepReader := func() *ResolvedNode { return readStepByPath(sl.path) }
			initStep := ui.Untrack(stepReader)
			stepStr := func(keys ...string) string {
				if cur := stepReader(); cur != nil {
					return propString(cur.Props, keys...)
				}
				return ""
			}
			titleFn := func() string { return stepStr("title", "label") }
			timeFn := func() string { return stepStr("time") }
			bodyFn := func() string {
				cur := stepReader()
				if cur == nil {
					return ""
				}
				if txt := propString(cur.Props, "text"); txt != "" {
					return txt
				}
				return cur.Text
			}
			toneFn := func() string { return strings.ToLower(stepStr("tone")) }
			indexFn := func() int {
				for i, item := range stepSlotsFn() {
					if item.path == sl.path {
						return i
					}
				}
				return 0
			}
			isLastFn := func() bool {
				slots := stepSlotsFn()
				return len(slots) > 0 && slots[len(slots)-1].path == sl.path
			}
			stepState := func() int {
				// 0=待办, 1=当前, 2=已完成（1-based current）
				if !hasCurrentFn() {
					return 0
				}
				curIdx := int(propFloat(readNode().Props, 1, "current"))
				idx := indexFn()
				if idx+1 < curIdx {
					return 2
				}
				if idx+1 == curIdx {
					return 1
				}
				return 0
			}
			dotSnapFn := func() stepDotSnap {
				return stepDotSnap{hasCur: hasCurrentFn(), state: stepState(), idx: indexFn(), tone: toneFn()}
			}
			curSnap := ui.Untrack(dotSnapFn)

			ui.Row().Key(key+"-s-"+sl.path).Style(s.Width(s.Fill), s.Gap(theme.Space10), s.Align(s.Stretch)).Children(func() {
				ui.Show(func() bool { return !hasCurrentFn() && hasAnyTimeFn() }, func() {
					ui.Text(timeFn).Style(
						s.Width(52), s.NoShrink(true),
						s.FontSize(theme.FontCaption), s.FontFeatures("tnum"),
						s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })),
						s.Padding(2, 0, 0, 0),
					)
				})
				railCol := ui.Column().Style(
					s.NoShrink(true), s.Align(s.Center),
					s.Dynamic(func() s.Attr {
						w := float32(14)
						if hasCurrentFn() {
							w = 22
						}
						return s.Width(w)
					}),
				)
				railCol.Children(func() {
					dot := ui.Box().Style(
						s.NoShrink(true),
						s.Dynamic(func() s.Attr {
							w := float32(14)
							if hasCurrentFn() {
								w = 22
							}
							return s.Of(s.Width(w), s.Height(w))
						}),
					)
					theme.RepaintOn(dot, pal)
					firstSnap := true
					ui.Watch(dotSnapFn, func(next, _ stepDotSnap) {
						if firstSnap {
							firstSnap = false
							return
						}
						curSnap = next
						dot.Repaint()
					})
					dot.Draw(func(painter *ui.Painter, rect ui.Rect) {
						curPal := pal.Peek()
						if curSnap.hasCur {
							if curSnap.state == 2 {
								painter.Fill(rect, curPal.Accent, rect.W/2)
								ck := (&ui.Path{}).
									MoveTo(rect.X+rect.W*0.28, rect.Y+rect.H*0.52).
									LineTo(rect.X+rect.W*0.45, rect.Y+rect.H*0.69).
									LineTo(rect.X+rect.W*0.74, rect.Y+rect.H*0.33)
								ck.Cap(ui.RoundCap).Join(ui.RoundJoin)
								painter.StrokePath(ck, 2.0, s.RGB(255, 255, 255))
								return
							}
							if curSnap.state == 1 {
								cx, cy := rect.X+rect.W/2, rect.Y+rect.H/2
								painter.Fill(rect, curPal.Accent.Alpha(0.14), rect.W/2)
								painter.StrokePath((&ui.Path{}).Circle(cx, cy, rect.W/2-0.75), 1.5, curPal.Accent)
								lay := painter.ShapeText(strconv.Itoa(curSnap.idx+1), s.Of(s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightSemibold), s.FontFeatures("tnum")), 0)
								painter.Text(lay, rect.X+(rect.W-lay.Width)/2, rect.Y+(rect.H-lay.Height)/2, curPal.Accent)
								return
							}
							cx, cy := rect.X+rect.W/2, rect.Y+rect.H/2
							painter.Fill(rect, curPal.SettingsCard, rect.W/2)
							pendingBorder := curPal.Line
							if curPal.DarkMix > 0 {
								pendingBorder = curPal.Ink.Alpha(0.24)
							}
							painter.StrokePath((&ui.Path{}).Circle(cx, cy, rect.W/2-0.65), 1.25, pendingBorder)
							lay := painter.ShapeText(strconv.Itoa(curSnap.idx+1), s.Of(s.FontSize(theme.FontMicro), s.FontFeatures("tnum")), 0)
							painter.Text(lay, rect.X+(rect.W-lay.Width)/2, rect.Y+(rect.H-lay.Height)/2, curPal.InkMuted)
							return
						}
						col := toneAccentColor(curPal, curSnap.tone)
						cx, cy := rect.X+rect.W/2, rect.Y+7
						painter.Fill(ui.Rect{X: cx - 4.5, Y: cy - 4.5, W: 9, H: 9}, col, 4.5)
					})
					ui.Show(func() bool { return !isLastFn() }, func() {
						ui.Box().Style(
							s.Width(1.5), s.Grow(1), s.MinHeight(12), s.Margin(2, 0),
							s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color {
								if hasCurrentFn() && stepState() == 2 {
									return cur.Accent.Alpha(0.55)
								}
								return cur.Line
							})),
						)
					})
				})
				ui.Column().Style(
					s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2),
					s.Dynamic(func() s.Attr {
						if isLastFn() {
							return s.Padding(0)
						}
						return s.Padding(0, 0, theme.Space12, 0)
					}),
				).Children(func() {
					ui.Show(func() bool { return titleFn() != "" }, func() {
						ui.Text(titleFn).Style(
							s.FontSize(theme.FontControl),
							s.FontWeight(func() s.Weight {
								if hasCurrentFn() && stepState() == 1 {
									return theme.WeightSemibold
								}
								return theme.WeightMedium
							}),
							s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color {
								if hasCurrentFn() && stepState() == 0 {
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
					if r.live != nil {
						mountLiveChildren(r, r.live, sl.path, nil)
					} else if initStep != nil {
						r.renderChildren(initStep)
					}
				})
			})
		})
	})
}

func extractTableColumns(raw any) []tableColDef {
	items := toSlice(raw)
	if len(items) == 0 {
		return nil
	}
	cols := make([]tableColDef, 0, len(items))
	for _, it := range items {
		switch v := it.(type) {
		case string:
			cols = append(cols, tableColDef{Key: v, Title: v})
		case map[string]any:
			key, title := propString(v, "key", "field", "name", "label", "title"), propString(v, "label", "title", "header", "key", "field")
			if key == "" && title == "" {
				continue
			}
			if key == "" {
				key = title
			} else if title == "" {
				title = key
			}
			align := table.AlignLeft
			switch strings.ToLower(propString(v, "align")) {
			case "center":
				align = table.AlignCenter
			case "right":
				align = table.AlignRight
			}
			num := propBool(v, "numeric", "number")
			if num && propString(v, "align") == "" {
				align = table.AlignRight
			}
			cols = append(cols, tableColDef{Key: key, Title: title, Align: align, Numeric: num})
		}
	}
	return cols
}

func inferColumnsFromRows(rows []any) []tableColDef {
	if len(rows) == 0 {
		return nil
	}
	if m, ok := rows[0].(map[string]any); ok {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make([]tableColDef, 0, len(keys))
		for _, k := range keys {
			out = append(out, tableColDef{Key: k, Title: k})
		}
		return out
	}
	if arr, ok := rows[0].([]any); ok {
		out := make([]tableColDef, 0, len(arr))
		for i := range arr {
			k := fmt.Sprintf("Col %d", i+1)
			out = append(out, tableColDef{Key: k, Title: k})
		}
		return out
	}
	return nil
}

func extractCellText(row any, key string, colIdx int) string {
	switch r := row.(type) {
	case map[string]any:
		return formatAny(r[key])
	case []any:
		if colIdx >= 0 && colIdx < len(r) {
			return formatAny(r[colIdx])
		}
	}
	return ""
}

func tableColGapAfter(specCols []table.TableColumn, cIdx int) float32 {
	if cIdx >= len(specCols)-1 {
		return 0
	}
	if specCols[cIdx].Align == table.AlignRight && specCols[cIdx+1].Align == table.AlignLeft {
		return 16
	}
	return theme.Space6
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
	cellAttrs := func(sc table.TableColumn, cIdx int) []s.Attr {
		attrs := []s.Attr{s.Grow(1), s.MinWidth(0), s.Align(s.Center)}
		if gapR := tableColGapAfter(specCols, cIdx); gapR > 0 {
			attrs = append(attrs, s.Margin(0, gapR, 0, 0))
		}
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
			s.Width(s.Fill), s.Padding(padY, padX), s.Align(s.Center),
			s.Radius(6), s.Background(headBg),
		).Children(func() {
			for cIdx, sc := range specCols {
				ui.Row().Style(cellAttrs(sc, cIdx)...).Children(func() {
					ui.Text(sc.Title).Style(
						s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium),
						s.TextColor(mutedCol), s.MinWidth(0),
					)
				})
			}
		})
		for rIdx := range rows {
			rowStyle := []s.Attr{s.Width(s.Fill), s.Padding(padY, padX), s.Align(s.Center)}
			if rIdx < len(rows)-1 {
				rowStyle = append(rowStyle, s.BorderWidth(0, 0, 1, 0), s.BorderColor(lineCol))
			}
			ui.Row().Key(fmt.Sprintf("%s-r-%d", key, rIdx)).Style(rowStyle...).Children(func() {
				for cIdx, sc := range specCols {
					txt := extractCellText(rows[rIdx], cols[cIdx].Key, cIdx)
					if sc.Numeric {
						txt = formatNumericText(txt)
					}
					tAttrs := []s.Attr{s.FontSize(theme.FontSmall), s.TextColor(inkCol), s.MinWidth(0)}
					if sc.Numeric {
						tAttrs = append(tAttrs, s.FontFeatures("tnum"))
					}
					ui.Row().Style(cellAttrs(sc, cIdx)...).Children(func() {
						ui.Text(txt).Style(tAttrs...).Selectable()
					})
				}
			})
		}
	})
}
