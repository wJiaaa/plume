// render_forms.go 实现 Input、Select、Choice 与 Toggle 四类交互表单组件的 MyGo 1.0 信号驱动渲染。
package nativeui

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type optionItem struct {
	Value string
	Label string
}

func extractOptions(raw any) []optionItem {
	items := toSlice(raw)
	out := make([]optionItem, 0, len(items))
	for _, it := range items {
		switch v := it.(type) {
		case string:
			out = append(out, optionItem{Value: v, Label: v})
		case map[string]any:
			val := propString(v, "value", "id", "label")
			lbl := propString(v, "label", "title", "value", "id")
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
			if txt := formatAny(it); txt != "" {
				out = append(out, optionItem{Value: txt, Label: txt})
			}
		}
	}
	return out
}

func (r *renderCtx) renderInput(n *ResolvedNode) {
	pal := r.reader()
	name := propString(n.Props, "name", "id")
	lbl := propString(n.Props, "label", "title")
	ph := propString(n.Props, "placeholder")
	cur := formatAny(r.state.EnsureDefault(name, propString(n.Props, "default", "value")))
	disabled := !r.interactive || propBool(n.Props, "disabled")
	key := r.nextKey("input")

	valSig := ui.NewSignal(cur)
	if name != "" {
		ui.Watch(func() string {
			_ = r.state.Rev()
			return formatAny(r.state.Value(name))
		}, func(next, _ string) {
			if valSig.Peek() != next {
				valSig.Set(next)
			}
		})
	}

	ui.Column().Key(key+"-wrap").Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
		if lbl != "" {
			ui.Text(lbl).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })))
		}
		form.TextField(form.TextFieldSpec{
			BoxKey:      key + "-box",
			InputKey:    key + "-ed",
			Value:       valSig,
			Label:       func() string { return lbl },
			Placeholder: func() string { return ph },
			Disabled:    disabled,
			OnChange: func(v string) {
				if !disabled && r.state.SetValue(name, v) {
					r.persist()
				}
			},
		})
	})
}

func (r *renderCtx) renderSelect(n *ResolvedNode) {
	pal := r.reader()
	name := propString(n.Props, "name", "id")
	lbl := propString(n.Props, "label", "title")
	ph := propString(n.Props, "placeholder")
	if ph == "" {
		ph = r.labels.SelectEmpty
	}
	opts := extractOptions(n.Props["options"])
	def := propString(n.Props, "default", "value")
	if def == "" && len(opts) > 0 {
		def = opts[0].Value
	}
	_ = r.state.EnsureDefault(name, def)
	disabled := !r.interactive || propBool(n.Props, "disabled")
	key := r.nextKey("select")
	tr := r.transient()

	openSig := ui.NewSignal(!disabled && tr.PeekOpenSelect() == key)
	if !disabled {
		ui.Watch(func() bool {
			return tr.OpenSelectKey() == key
		}, func(v, _ bool) {
			openSig.Set(v)
		})
	}

	curVal := func() string {
		_ = r.state.Rev()
		if v, ok := r.state.Values[name]; ok {
			return formatAny(v)
		}
		if v := r.state.Value(name); v != nil {
			return formatAny(v)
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

	ui.Column().Key(key+"-wrap").Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
		if lbl != "" {
			ui.Text(lbl).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })))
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
			inkCol := theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })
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
									ui.Text(item.Label).Style(s.FontSize(theme.FontControl), s.TextColor(inkCol), s.SingleLine(true))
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
		return formatAny(raw) == val
	}
	for _, it := range toSlice(raw) {
		if formatAny(it) == val {
			return true
		}
	}
	return false
}

func (r *renderCtx) renderChoice(n *ResolvedNode) {
	pal := r.reader()
	name := propString(n.Props, "name", "id")
	lbl := propString(n.Props, "label", "title")
	multi := propBool(n.Props, "multiple", "multi")
	opts := extractOptions(n.Props["options"])
	disabled := !r.interactive || propBool(n.Props, "disabled")
	key := r.nextKey("choice")

	if multi {
		def := toSlice(n.Props["default"])
		if len(def) == 0 {
			def = toSlice(n.Props["value"])
		}
		_ = r.state.EnsureDefault(name, def)
	} else {
		_ = r.state.EnsureDefault(name, propString(n.Props, "default", "value"))
	}

	ui.Column().Key(key+"-wrap").Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
		if lbl != "" {
			ui.Text(lbl).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.InkMuted })))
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
						return s.When(isSel,
							s.Background(selBg),
							s.BorderColor(cur.Accent.Alpha(0.55)),
							s.TextColor(cur.Accent),
							s.Hover(s.Background(selBg)),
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
						for _, v := range toSlice(r.state.Value(name)) {
							curSet[formatAny(v)] = true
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
}

func (r *renderCtx) renderToggle(n *ResolvedNode) {
	pal := r.reader()
	name := propString(n.Props, "name", "id")
	lbl := propString(n.Props, "label", "title")
	cur := toBool(r.state.EnsureDefault(name, propBool(n.Props, "default", "value", "checked")))
	disabled := !r.interactive || propBool(n.Props, "disabled")
	key := r.nextKey("toggle")

	valSig := ui.NewSignal(cur)
	if name != "" {
		ui.Watch(func() bool {
			_ = r.state.Rev()
			return toBool(r.state.Value(name))
		}, func(next, _ bool) {
			if valSig.Peek() != next {
				valSig.Set(next)
			}
		})
	}

	rowAttrs := []s.Attr{s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space10)}
	if disabled {
		rowAttrs = append(rowAttrs, s.Opacity(0.50))
	}
	ui.Row().Key(key + "-row").Style(rowAttrs...).Children(func() {
		if lbl != "" {
			ui.Text(lbl).Style(s.FontSize(theme.FontControl), s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Ink })), s.Grow(1), s.MinWidth(0))
		}
		sw := form.Switch(key+"-sw", lbl, valSig, func(next bool) {
			if !disabled && r.state.SetValue(name, next) {
				r.persist()
			}
		})
		if disabled {
			sw.Disabled(true)
		}
	})
}
