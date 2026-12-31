// render_forms.go 渲染 Input、Select、Choice、Toggle 与 Slider 五类表单组件，写回同名变量。
package nativeui

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/engines/nativeui/dsl"
	"plume/internal/ui/engines/nativeui/figure"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type optionItem struct {
	Value string
	Label string
}

func extractOptions(raw any) []optionItem {
	items := dsl.ToSlice(raw)
	out := make([]optionItem, 0, len(items))
	for _, it := range items {
		switch v := it.(type) {
		case string:
			out = append(out, optionItem{Value: v, Label: v})
		case map[string]any:
			val := dsl.PropString(v, "value", "id", "label")
			lbl := dsl.PropString(v, "label", "title", "value", "id")
			if val == "" && lbl == "" {
				continue
			}
			if val == "" {
				val = lbl
			}
			if lbl == "" {
				lbl = val
			}
			out = append(out, optionItem{Value: val, Label: lbl})
		default:
			if txt := dsl.FormatAny(it); txt != "" {
				out = append(out, optionItem{Value: txt, Label: txt})
			}
		}
	}
	return out
}

type inputStructKey struct {
	name     string
	disabled bool
}

type optionsStructKey struct {
	name       string
	optionsKey string
	multi      bool
	disabled   bool
}

func optionsFingerprint(opts []optionItem) string {
	var b string
	for _, o := range opts {
		b += o.Value + "\x00" + o.Label + "\x01"
	}
	return b
}

func (r *renderCtx) renderInput(n *ResolvedNode) {
	readNode := r.nodeReader(n)
	key := r.nodeKey(n, "input")
	lblFn := func() string { return dsl.PropString(readNode().Props, "label", "title") }
	phFn := func() string { return dsl.PropString(readNode().Props, "placeholder") }
	keyFn := func() inputStructKey {
		cur := readNode()
		return inputStructKey{
			name:     dsl.PropString(cur.Props, "name", "id"),
			disabled: !r.isInteractive() || dsl.PropBool(cur.Props, "disabled"),
		}
	}

	wrap := ui.Column().Key(key+"-wrap").Style(s.Width(s.Fill), s.Gap(theme.Space4))
	r.applyEnter(wrap, n)
	wrap.Children(func() {
		ui.Show(func() bool { return lblFn() != "" }, func() {
			ui.Text(lblFn).Style(
				s.FontSize(theme.FontSmall),
				s.FontWeight(theme.WeightMedium),
				s.TextColor(s.Palette.TextMuted),
			)
		})
		ui.DynamicOn(keyFn, func(sk inputStructKey) {
			initCur := ui.Untrack(readNode)
			recordNodeBuild("input", initCur.Path)
			cur := dsl.FormatAny(r.state.EnsureDefault(sk.name, dsl.PropString(initCur.Props, "default", "value")))
			valSig := ui.NewSignal(cur)
			if sk.name != "" {
				first := true
				ui.Watch(func() string {
					_ = r.state.Rev()
					return dsl.FormatAny(r.state.Value(sk.name))
				}, func(next, _ string) {
					if first {
						first = false
						return
					}
					if valSig.Peek() != next {
						valSig.Set(next)
					}
				})
			}
			form.TextField(form.TextFieldSpec{
				BoxKey:      key + "-box",
				InputKey:    key + "-ed",
				Value:       valSig,
				Label:       lblFn,
				Placeholder: phFn,
				Disabled:    sk.disabled,
				OnChange: func(v string) {
					if !sk.disabled && r.state.SetValue(sk.name, v) {
						r.persist()
					}
				},
			})
		})
	})
}

func (r *renderCtx) renderSelect(n *ResolvedNode) {
	pal := r.reader()
	readNode := r.nodeReader(n)
	key := r.nodeKey(n, "select")
	tr := r.transient()
	lblFn := func() string { return dsl.PropString(readNode().Props, "label", "title") }
	keyFn := func() optionsStructKey {
		cur := readNode()
		opts := extractOptions(cur.Props["options"])
		return optionsStructKey{
			name:       dsl.PropString(cur.Props, "name", "id"),
			optionsKey: optionsFingerprint(opts),
			disabled:   !r.isInteractive() || dsl.PropBool(cur.Props, "disabled"),
		}
	}

	wrap := ui.Column().Key(key+"-wrap").Style(s.Width(s.Fill), s.Gap(theme.Space4))
	r.applyEnter(wrap, n)
	wrap.Children(func() {
		ui.Show(func() bool { return lblFn() != "" }, func() {
			ui.Text(lblFn).Style(
				s.FontSize(theme.FontSmall),
				s.FontWeight(theme.WeightMedium),
				s.TextColor(s.Palette.TextMuted),
			)
		})
		ui.DynamicOn(keyFn, func(sk optionsStructKey) {
			initCur := ui.Untrack(readNode)
			name := sk.name
			lbl := dsl.PropString(initCur.Props, "label", "title")
			ph := dsl.PropString(initCur.Props, "placeholder")
			if ph == "" {
				ph = r.labels.SelectEmpty
			}
			opts := extractOptions(initCur.Props["options"])
			def := dsl.PropString(initCur.Props, "default", "value")
			if def == "" && len(opts) > 0 {
				def = opts[0].Value
			}
			_ = r.state.EnsureDefault(name, def)
			disabled := sk.disabled

			openSig := ui.NewSignal(!disabled && tr.PeekOpenSelect() == key)
			if !disabled {
				first := true
				ui.Watch(func() bool {
					return tr.OpenSelectKey() == key
				}, func(v, _ bool) {
					if first {
						first = false
						return
					}
					openSig.Set(v)
				})
			}

			curVal := func() string {
				_ = r.state.Rev()
				if v, ok := r.state.Values[name]; ok {
					return dsl.FormatAny(v)
				}
				if v := r.state.Value(name); v != nil {
					return dsl.FormatAny(v)
				}
				return def
			}
			displayText := func() string {
				cur := curVal()
				for _, opt := range opts {
					if opt.Value == cur {
						return opt.Label
					}
				}
				return cur
			}

			form.Select(form.SelectSpec{
				Key:         key + "-btn",
				Label:       lbl,
				Value:       displayText,
				Placeholder: ph,
				FillWidth:   true,
				Open:        openSig.Get,
				Disabled:    disabled,
				OnClick: func() {
					if disabled {
						return
					}
					if tr.PeekOpenSelect() == key {
						tr.SetOpenSelect("")
					} else {
						tr.SetOpenSelect(key)
					}
				},
			})
			if !disabled && len(opts) > 0 {
				accentCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Accent })
				ui.Show(openSig, func() {
					ui.Column().Key(key+"-menu").Style(
						s.Width(s.Fill), s.Padding(theme.Space4, theme.Space4), s.Gap(theme.Space2),
						s.BorderWidth(1),
						theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
							return s.Of(s.Radius(cur.RBtn), s.Background(cur.Float), s.BorderColor(cur.Line))
						}),
					).Children(func() {
						for i, opt := range opts {
							item := opt
							isSelected := func() bool { return curVal() == item.Value }
							primitive.ClickableBox(primitive.ClickableBoxSpec{
								Key:       fmt.Sprintf("%s-opt-%d", key, i),
								Label:     func() string { return item.Label },
								Tone:      primitive.ToneActiveAccent,
								Radius:    primitive.RadiusSM,
								Height:    theme.HeightMD,
								FillWidth: true,
								Padding:   s.Padding(0, theme.Space8),
								Selected:  isSelected,
								ExtraStyle: []s.Attr{
									theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
										selBg := cur.Accent.Alpha(theme.Lerp(0.12, 0.18, cur.DarkMix))
										return s.When(isSelected, s.Background(selBg), s.Hover(s.Background(selBg)))
									}),
								},
								OnClick: func() {
									tr.SetOpenSelect("")
									if r.state.SetValue(name, item.Value) {
										r.persist()
									}
								},
								Children: func(primitive.InteractiveState) {
									ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
										ui.Text(item.Label).Style(s.FontSize(theme.FontControl), s.TextColor(s.Palette.Text), s.SingleLine(true))
										ui.Show(isSelected, func() {
											ui.Icon(icons.Check).Style(s.Width(13), s.Height(13), s.TextColor(accentCol), s.NoShrink(true))
										})
									})
								},
							})
						}
					})
				})
			}
		})
	})
}

func choiceIsSelected(state *BlockState, name string, multi bool, val string) bool {
	if state == nil || name == "" {
		return false
	}
	raw, ok := state.Values[name]
	if !ok {
		raw = state.Value(name)
		if raw == nil {
			return false
		}
	}
	if !multi {
		return dsl.FormatAny(raw) == val
	}
	for _, it := range dsl.ToSlice(raw) {
		if dsl.FormatAny(it) == val {
			return true
		}
	}
	return false
}

func (r *renderCtx) renderChoice(n *ResolvedNode) {
	pal := r.reader()
	readNode := r.nodeReader(n)
	key := r.nodeKey(n, "choice")
	lblFn := func() string { return dsl.PropString(readNode().Props, "label", "title") }
	keyFn := func() optionsStructKey {
		cur := readNode()
		opts := extractOptions(cur.Props["options"])
		return optionsStructKey{
			name:       dsl.PropString(cur.Props, "name", "id"),
			optionsKey: optionsFingerprint(opts),
			multi:      dsl.PropBool(cur.Props, "multiple", "multi"),
			disabled:   !r.isInteractive() || dsl.PropBool(cur.Props, "disabled"),
		}
	}

	wrap := ui.Column().Key(key+"-wrap").Style(s.Width(s.Fill), s.Gap(theme.Space6))
	r.applyEnter(wrap, n)
	wrap.Children(func() {
		ui.Show(func() bool { return lblFn() != "" }, func() {
			ui.Text(lblFn).Style(
				s.FontSize(theme.FontSmall),
				s.FontWeight(theme.WeightMedium),
				s.TextColor(s.Palette.TextMuted),
			)
		})
		ui.DynamicOn(keyFn, func(sk optionsStructKey) {
			initCur := ui.Untrack(readNode)
			name := sk.name
			multi := sk.multi
			opts := extractOptions(initCur.Props["options"])
			disabled := sk.disabled
			if multi {
				def := dsl.ToSlice(initCur.Props["default"])
				if len(def) == 0 {
					def = dsl.ToSlice(initCur.Props["value"])
				}
				_ = r.state.EnsureDefault(name, def)
			} else {
				_ = r.state.EnsureDefault(name, dsl.PropString(initCur.Props, "default", "value"))
			}

			ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space6), s.Wrap(true)).Children(func() {
				for i, opt := range opts {
					item := opt
					isSel := func() bool {
						_ = r.state.Rev()
						return choiceIsSelected(r.state, name, multi, item.Value)
					}
					var disFn func() bool
					if disabled {
						disFn = func() bool { return true }
					}
					extra := []s.Attr{
						theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
							selBg := cur.Accent.Alpha(theme.Lerp(0.14, 0.22, cur.DarkMix))
							selAttr := s.When(isSel,
								s.Background(selBg),
								s.BorderColor(cur.Accent.Alpha(0.55)),
								s.TextColor(cur.Accent),
								s.Hover(s.Background(selBg)),
							)
							if disabled || cur.DarkMix <= 0 {
								return selAttr
							}
							return s.Of(
								selAttr,
								s.When(func() bool { return !isSel() },
									s.BorderColor(cur.Ink.Alpha(0.22)),
									s.Hover(s.BorderColor(cur.Ink.Alpha(0.32))),
								),
							)
						}),
					}
					if disabled {
						extra = append(extra, s.Opacity(0.45))
					}
					var onClick func()
					if !disabled {
						onClick = func() {
							if !multi {
								if r.state.SetValue(name, item.Value) {
									r.persist()
								}
								return
							}
							curSet := map[string]bool{}
							for _, v := range dsl.ToSlice(r.state.Value(name)) {
								curSet[dsl.FormatAny(v)] = true
							}
							if curSet[item.Value] {
								delete(curSet, item.Value)
							} else {
								curSet[item.Value] = true
							}
							next := make([]any, 0, len(curSet))
							for _, o := range opts {
								if curSet[o.Value] {
									next = append(next, o.Value)
								}
							}
							if r.state.SetValue(name, next) {
								r.persist()
							}
						}
					}
					primitive.ClickableBox(primitive.ClickableBoxSpec{
						Key:        fmt.Sprintf("%s-ch-%d", key, i),
						Label:      func() string { return item.Label },
						Tone:       primitive.ToneCard,
						Radius:     primitive.RadiusBtn,
						Height:     theme.HeightMD,
						Padding:    s.Padding(0, theme.Space10),
						Align:      s.Center,
						Justify:    s.Center,
						Selected:   isSel,
						Disabled:   disFn,
						ExtraStyle: extra,
						OnClick:    onClick,
						Children: func(primitive.InteractiveState) {
							ui.Text(item.Label).Style(
								s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.SingleLine(true),
							)
						},
					})
				}
			})
		})
	})
}

func (r *renderCtx) renderToggle(n *ResolvedNode) {
	readNode := r.nodeReader(n)
	key := r.nodeKey(n, "toggle")
	lblFn := func() string { return dsl.PropString(readNode().Props, "label", "title") }
	keyFn := func() inputStructKey {
		cur := readNode()
		return inputStructKey{
			name:     dsl.PropString(cur.Props, "name", "id"),
			disabled: !r.isInteractive() || dsl.PropBool(cur.Props, "disabled"),
		}
	}

	wrap := ui.Box().Key(key + "-wrap").Style(s.Width(s.Fill))
	r.applyEnter(wrap, n)
	wrap.Children(func() {
		ui.DynamicOn(keyFn, func(sk inputStructKey) {
			initCur := ui.Untrack(readNode)
			recordNodeBuild("toggle", initCur.Path)
			cur := dsl.IsTruthy(r.state.EnsureDefault(sk.name, dsl.PropBool(initCur.Props, "default", "value", "checked")))
			valSig := ui.NewSignal(cur)
			if sk.name != "" {
				first := true
				ui.Watch(func() bool {
					_ = r.state.Rev()
					return dsl.IsTruthy(r.state.Value(sk.name))
				}, func(next, _ bool) {
					if first {
						first = false
						return
					}
					if valSig.Peek() != next {
						valSig.Set(next)
					}
				})
			}

			rowAttrs := []s.Attr{s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space10)}
			if sk.disabled {
				rowAttrs = append(rowAttrs, s.Opacity(0.50))
			}
			ui.Row().Key(key + "-row").Style(rowAttrs...).Children(func() {
				ui.Show(func() bool { return lblFn() != "" }, func() {
					ui.Text(lblFn).Style(
						s.FontSize(theme.FontControl),
						s.TextColor(s.Palette.Text),
						s.Grow(1),
						s.MinWidth(0),
					)
				})
				sw := form.Switch(key+"-sw", lblFn, valSig, func(next bool) {
					if !sk.disabled && r.state.SetValue(sk.name, next) {
						r.persist()
					}
				})
				if sk.disabled {
					sw.Disabled(true)
				}
			})
		})
	})
}

type sliderStructKey struct {
	name     string
	minV     float64
	maxV     float64
	step     float64
	disabled bool
}

// renderSlider 基于 MyGo 1.0 原生 ui.SliderBase 实现步进连续滑杆；
// 仅在 name/范围/步进/禁用变化时重建，标签与单位通过 nodeSig 绑定，拖拽 60 帧零重建。
func (r *renderCtx) renderSlider(n *ResolvedNode) {
	controlCursor := theme.ControlCursor()
	pal := r.reader()
	readNode := r.nodeReader(n)
	key := r.nodeKey(n, "slider")
	lblFn := func() string { return dsl.PropString(readNode().Props, "label", "title") }
	unitFn := func() string { return dsl.PropString(readNode().Props, "unit") }
	keyFn := func() sliderStructKey {
		cur := readNode()
		minV := dsl.PropFloat(cur.Props, 0, "min")
		maxV := dsl.PropFloat(cur.Props, 100, "max")
		if maxV <= minV {
			maxV = minV + 100
		}
		step := dsl.PropFloat(cur.Props, 1, "step")
		if step <= 0 {
			step = 1
		}
		return sliderStructKey{
			name:     dsl.PropString(cur.Props, "name", "id"),
			minV:     minV,
			maxV:     maxV,
			step:     step,
			disabled: !r.isInteractive() || dsl.PropBool(cur.Props, "disabled"),
		}
	}

	wrap := ui.Column().Key(key+"-wrap").Style(s.Width(s.Fill), s.Gap(theme.Space6))
	r.applyEnter(wrap, n)
	wrap.Children(func() {
		ui.DynamicOn(keyFn, func(sk sliderStructKey) {
			initNode := ui.Untrack(readNode)
			recordNodeBuild("slider", initNode.Path)
			def := sliderStart(initNode.Props, sk.minV, sk.maxV, sk.step)
			cur := clampStep(dsl.ToFloat(r.state.EnsureDefault(sk.name, def)), sk.minV, sk.maxV, 0)
			valSig := ui.NewSignal(cur)
			if sk.name != "" {
				first := true
				ui.Watch(func() float64 {
					_ = r.state.Rev()
					return clampStep(dsl.ToFloat(r.state.Value(sk.name)), sk.minV, sk.maxV, 0)
				}, func(next, _ float64) {
					if first {
						first = false
						return
					}
					if valSig.Peek() != next {
						valSig.Set(next)
					}
				})
			}

			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
				ui.Show(func() bool { return lblFn() != "" }, func() {
					ui.Text(lblFn).Style(
						s.FontSize(theme.FontSmall),
						s.FontWeight(theme.WeightMedium),
						s.TextColor(s.Palette.TextMuted),
					)
				})
				figure.Morph(figure.MorphSpec{
					Key: key + "-value", Text: func() string { return dsl.FormatUnitValue(minusSign(sliderText(valSig.Get(), sk.step)), unitFn()) },
					Size: theme.FontSmall, Ink: func(cur theme.Palette) s.Color { return cur.Ink },
					Font: []s.Attr{s.FontFeatures("tnum")}, Still: r.still, End: true,
				}).Style(s.NoShrink(true))
			})

			trackAttrs := []s.Attr{s.Width(s.Fill), s.Height(24), s.Padding(0, theme.Space8)}
			if sk.disabled {
				trackAttrs = append(trackAttrs, s.Opacity(0.45))
			} else {
				trackAttrs = append(trackAttrs, s.Cursor(controlCursor))
			}

			track := ui.SliderBase(valSig, sk.minV, sk.maxV, ui.SliderOptions{Step: sk.step}).
				Key(key + "-track").Style(trackAttrs...).Label(lblFn).Disabled(sk.disabled)
			ctrl := form.AttachSliderInteraction(track, form.SliderInteractionConfig{
				Value:       valSig,
				Min:         sk.minV,
				Max:         sk.maxV,
				Step:        sk.step,
				InsetLeft:   theme.Space8,
				InsetRight:  theme.Space8,
				Disabled:    sk.disabled,
				OnDragState: r.state.SetHeld,
				OnPreview: func(v float64) {
					next := clampStep(v, sk.minV, sk.maxV, sk.step)
					r.state.SetValue(sk.name, next)
				},
				OnCommit: func(v float64) {
					next := clampStep(v, sk.minV, sk.maxV, sk.step)
					r.state.SetValue(sk.name, next)
					r.persist()
				},
			})
			theme.RepaintOn(track, pal)
			track.Draw(func(painter *ui.Painter, rect ui.Rect) {
				curPal := pal.Peek()
				ratio := ctrl.VisualRatio()
				rtl := ctrl.IsRTL()
				tx, tw, cy := rect.X+theme.Space8, max(float32(1), rect.W-theme.Space16), rect.Y+rect.H/2
				// 滑轨两端与上方的名称、读数对齐；圆钮只在内缩后的范围里走，不会探出去。
				painter.Fill(ui.Rect{X: rect.X, Y: cy - 2, W: rect.W, H: 4}, curPal.Line, 2)
				if rtl {
					cx := tx + tw*(1-ratio)
					painter.Fill(ui.Rect{X: cx, Y: cy - 2, W: rect.X + rect.W - cx, H: 4}, curPal.Accent, 2)
					primitive.DrawWhiteKnob(painter, ui.Rect{X: cx - 7, Y: cy - 7, W: 14, H: 14}, 7, curPal.DarkMix)
					return
				}
				cx := tx + tw*ratio
				painter.Fill(ui.Rect{X: rect.X, Y: cy - 2, W: cx - rect.X, H: 4}, curPal.Accent, 2)
				primitive.DrawWhiteKnob(painter, ui.Rect{X: cx - 7, Y: cy - 7, W: 14, H: 14}, 7, curPal.DarkMix)
			})
		})
	})
}

// sliderText 按步长的小数位数补齐读数，拖过整数时位数不会忽长忽短；值不在步长上时原样显示。
func sliderText(v, step float64) string {
	_, frac, _ := strings.Cut(strconv.FormatFloat(step, 'f', -1, 64), ".")
	if unit := math.Pow10(len(frac)); math.Abs(math.Round(v*unit)/unit-v) > 1e-9 {
		return dsl.FormatGroupedNumber(v, 0, false)
	}
	return dsl.FormatGroupedNumber(v, len(frac), true)
}

// minusSign 把数字前的连字符换成真正的负号，与坐标轴刻度一致，也和其他数字等宽。
func minusSign(text string) string {
	if len(text) > 1 && text[0] == '-' && text[1] >= '0' && text[1] <= '9' {
		return "−" + text[1:]
	}
	return text
}

func clampStep(val, minV, maxV, step float64) float64 {
	if math.IsNaN(val) || math.IsInf(val, 0) {
		val = minV
	}
	val = max(minV, min(maxV, val))
	if step > 0 && !math.IsNaN(step) && !math.IsInf(step, 0) {
		val = math.Round((minV+math.Round((val-minV)/step)*step)*1e6) / 1e6
		val = max(minV, min(maxV, val))
	}
	return val
}
