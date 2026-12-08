// render_forms.go 实现 Input、Select、Choice 与 Toggle 四类交互表单组件的 MyGo 1.0 信号驱动渲染。
package nativeui

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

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
	p := r.p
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
			return formatAny(r.state.Values[name])
		}, func(next, _ string) {
			valSig.Set(next)
		})
	}

	ui.Column().Key(key+"-wrap").Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
		if lbl != "" {
			ui.Text(lbl).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(p.InkMuted))
		}
		form.TextField(p, form.TextFieldSpec{
			BoxKey:      key + "-box",
			InputKey:    key + "-ed",
			Value:       valSig,
			Label:       lbl,
			Placeholder: ph,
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
	p := r.p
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

	selBg := p.Accent.Alpha(theme.Lerp(0.12, 0.18, p.DarkMix))
	selOptAttr := s.Of(s.Background(selBg), s.Hover(s.Background(selBg)))

	ui.Column().Key(key+"-wrap").Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
		if lbl != "" {
			ui.Text(lbl).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(p.InkMuted))
		}
		form.Select(p, form.SelectSpec{
			Key:         key + "-btn",
			Label:       lbl,
			ValueFunc:   displayText,
			Placeholder: ph,
			FillWidth:   true,
			Open:        openSig,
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
			ui.Show(openSig, func() {
				ui.Column().Key(key+"-menu").Style(
					s.Width(s.Fill), s.Padding(theme.Space4, theme.Space4), s.Gap(theme.Space2),
					s.Radius(p.RBtn), s.Background(p.Float), s.BorderWidth(1), s.BorderColor(p.Line),
				).Children(func() {
					for i, opt := range opts {
						item := opt
						isSelected := func() bool { return curVal() == item.Value }
						row := ui.ButtonBase().Key(fmt.Sprintf("%s-opt-%d", key, i)).Style(
							s.Width(s.Fill), s.Height(theme.HeightMD), s.Padding(0, theme.Space8), s.Radius(p.RSM),
							s.Align(s.Center), s.Cursor(s.CursorPointer), s.Background(s.Transparent),
							s.Hover(s.Background(p.CardHover)),
							s.When(isSelected, selOptAttr),
							theme.HoverAttr(p.Animating),
						).Label(item.Label)
						row.Children(func() {
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
								ui.Text(item.Label).Style(s.FontSize(theme.FontControl), s.TextColor(p.Ink), s.SingleLine(true))
								ui.Show(isSelected, func() {
									ui.Icon(icons.Check).Style(s.Width(13), s.Height(13), s.TextColor(p.Accent), s.NoShrink(true))
								})
							})
						})
						row.OnClick(func() {
							tr.SetOpenSelect("")
							if r.state.SetValue(name, item.Value) {
								r.persist()
							}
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
		return false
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
	p := r.p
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

	selBg := p.Accent.Alpha(theme.Lerp(0.14, 0.22, p.DarkMix))
	selAttr := s.Of(
		s.Background(selBg),
		s.BorderColor(p.Accent.Alpha(0.55)),
		s.TextColor(p.Accent),
		s.Hover(s.Background(selBg)),
	)

	ui.Column().Key(key+"-wrap").Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
		if lbl != "" {
			ui.Text(lbl).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(p.InkMuted))
		}
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space6), s.Wrap(true)).Children(func() {
			for i, opt := range opts {
				item := opt
				isSel := func() bool {
					_ = r.state.Rev()
					return choiceIsSelected(r.state, name, multi, item.Value)
				}
				attrs := []s.Attr{
					s.Height(theme.HeightMD), s.Padding(0, theme.Space10), s.Radius(p.RBtn),
					s.Align(s.Center), s.Justify(s.Center),
					s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.Line), s.TextColor(p.Ink),
					theme.HoverAttr(p.Animating),
				}
				if disabled {
					attrs = append(attrs, s.Opacity(0.45))
				} else {
					attrs = append(attrs, s.Cursor(s.CursorPointer), s.Hover(s.Background(p.CardHover)))
				}
				attrs = append(attrs, s.When(isSel, selAttr))

				btn := ui.ButtonBase().Key(fmt.Sprintf("%s-ch-%d", key, i)).Style(attrs...).Disabled(disabled).Label(item.Label).Checked(isSel)
				btn.Children(func() {
					ui.Text(item.Label).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.SingleLine(true))
				})
				if !disabled {
					btn.OnClick(func() {
						if !multi {
							if r.state.SetValue(name, item.Value) {
								r.persist()
							}
							return
						}
						curSet := map[string]bool{}
						for _, v := range toSlice(r.state.Values[name]) {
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
					})
				}
			}
		})
	})
}

func (r *renderCtx) renderToggle(n *ResolvedNode) {
	p := r.p
	name := propString(n.Props, "name", "id")
	lbl := propString(n.Props, "label", "title")
	cur := toBool(r.state.EnsureDefault(name, propBool(n.Props, "default", "value", "checked")))
	disabled := !r.interactive || propBool(n.Props, "disabled")
	key := r.nextKey("toggle")

	valSig := ui.NewSignal(cur)
	if name != "" {
		ui.Watch(func() bool {
			_ = r.state.Rev()
			return toBool(r.state.Values[name])
		}, func(next, _ bool) {
			valSig.Set(next)
		})
	}

	rowAttrs := []s.Attr{s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space10)}
	if disabled {
		rowAttrs = append(rowAttrs, s.Opacity(0.50))
	}
	ui.Row().Key(key + "-row").Style(rowAttrs...).Children(func() {
		if lbl != "" {
			ui.Text(lbl).Style(s.FontSize(theme.FontControl), s.TextColor(p.Ink), s.Grow(1), s.MinWidth(0))
		}
		sw := form.Switch(p, key+"-sw", lbl, valSig, r.opts.ReducedMotion, func(next bool) {
			if !disabled && r.state.SetValue(name, next) {
				r.persist()
			}
		})
		if disabled {
			sw.Disabled(true)
		}
	})
}
