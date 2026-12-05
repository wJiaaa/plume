// render_forms.go 实现 Input、Select、Choice 与 Toggle 四类交互表单组件渲染。
package nativeui

import (
	"fmt"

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
			if s := formatAny(it); s != "" {
				out = append(out, optionItem{Value: s, Label: s})
			}
		}
	}
	return out
}

func (r *renderCtx) renderInput(c *ui.Context, n *ResolvedNode) {
	p := r.p
	name := propString(n.Props, "name", "id")
	lbl := propString(n.Props, "label", "title")
	ph := propString(n.Props, "placeholder")
	cur := formatAny(r.state.EnsureDefault(name, propString(n.Props, "default", "value")))
	disabled := !r.opts.Interactive || propBool(n.Props, "disabled")
	key := r.nextKey("input")

	ui.Column(c.Key(key + "-wrap")).FillWidth().Gap(theme.Space4).Children(func() {
		if lbl != "" {
			ui.Text(c, lbl).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(p.InkMuted)
		}
		buf := cur
		_, inp := form.TextField(c, p, form.TextFieldSpec{
			BoxKey:      key + "-box",
			InputKey:    key + "-ed",
			Value:       &buf,
			Label:       lbl,
			Placeholder: ph,
			Disabled:    disabled,
		})
		if !disabled && inp.Changed() && r.state.SetValue(name, buf) {
			r.persist()
		}
	})
}

func (r *renderCtx) renderSelect(c *ui.Context, n *ResolvedNode) {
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
	cur := formatAny(r.state.EnsureDefault(name, def))
	disabled := !r.opts.Interactive || propBool(n.Props, "disabled")
	key := r.nextKey("select")
	tr := r.transient()
	open := !disabled && tr.OpenSelect == key

	displayText := cur
	for _, opt := range opts {
		if opt.Value == cur {
			displayText = opt.Label
			break
		}
	}
	ui.Column(c.Key(key + "-wrap")).FillWidth().Gap(theme.Space4).Children(func() {
		if lbl != "" {
			ui.Text(c, lbl).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(p.InkMuted)
		}
		form.Select(c, p, form.SelectSpec{
			Key:         key + "-btn",
			Label:       lbl,
			Value:       displayText,
			Placeholder: ph,
			FillWidth:   true,
			Open:        open,
			Disabled:    disabled,
			OnClick: func() {
				if open {
					tr.OpenSelect = ""
				} else {
					tr.OpenSelect = key
				}
			},
		})
		if open && len(opts) > 0 {
			ui.Column(c.Key(key+"-menu")).FillWidth().Padding(theme.Space4, theme.Space4).Gap(theme.Space2).
				Radius(p.RBtn).Background(p.Float).Border(1, p.Line).Children(func() {
				for i, opt := range opts {
					item := opt
					selected := item.Value == cur
					row := ui.ButtonBase(c.Key(fmt.Sprintf("%s-opt-%d", key, i))).FillWidth().Height(theme.HeightMD).
						Padding(0, theme.Space8).Radius(p.RSM).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(item.Label)
					bg := ui.Transparent
					if selected {
						bg = p.Accent.Alpha(theme.Lerp(0.12, 0.18, p.DarkMix))
					} else if row.Hovered() {
						bg = p.CardHover
					}
					p.Hover(row.Background(bg))
					row.Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
							ui.Text(c, item.Label).FontSize(theme.FontControl).TextColor(p.Ink).SingleLine()
							if selected {
								ui.Icon(c, icons.Check).Size(13, 13).TextColor(p.Accent).Shrink(0)
							}
						})
					})
					row.OnClick(func() {
						tr.OpenSelect = ""
						if r.state.SetValue(name, item.Value) {
							r.persist()
						}
					})
				}
			})
		}
	})
}

func (r *renderCtx) renderChoice(c *ui.Context, n *ResolvedNode) {
	p := r.p
	name := propString(n.Props, "name", "id")
	lbl := propString(n.Props, "label", "title")
	multi := propBool(n.Props, "multiple", "multi")
	opts := extractOptions(n.Props["options"])
	disabled := !r.opts.Interactive || propBool(n.Props, "disabled")
	key := r.nextKey("choice")

	var curSingle string
	curMulti := map[string]bool{}
	if multi {
		def := toSlice(n.Props["default"])
		if len(def) == 0 {
			def = toSlice(n.Props["value"])
		}
		for _, v := range toSlice(r.state.EnsureDefault(name, def)) {
			curMulti[formatAny(v)] = true
		}
	} else {
		curSingle = formatAny(r.state.EnsureDefault(name, propString(n.Props, "default", "value")))
	}

	ui.Column(c.Key(key + "-wrap")).FillWidth().Gap(theme.Space6).Children(func() {
		if lbl != "" {
			ui.Text(c, lbl).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(p.InkMuted)
		}
		ui.Row(c).FillWidth().Gap(theme.Space6).Wrap().Children(func() {
			for i, opt := range opts {
				item := opt
				selected := (!multi && curSingle == item.Value) || (multi && curMulti[item.Value])
				btn := ui.ButtonBase(c.Key(fmt.Sprintf("%s-ch-%d", key, i))).Height(theme.HeightMD).
					Padding(0, theme.Space10).Radius(p.RBtn).Center().Disabled(disabled).Label(item.Label)
				if !disabled {
					btn.Cursor(ui.CursorPointer)
				} else {
					btn.Opacity(0.45)
				}
				bg, fg, bd := p.Card, p.Ink, p.Line
				if selected {
					bg, fg, bd = p.Accent.Alpha(theme.Lerp(0.14, 0.22, p.DarkMix)), p.Accent, p.Accent.Alpha(0.55)
				} else if !disabled && btn.Hovered() {
					bg = p.CardHover
				}
				p.Hover(btn.Background(bg).Border(1, bd))
				btn.Children(func() {
					ui.Text(c, item.Label).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(fg).SingleLine()
				})
				if !disabled {
					btn.OnClick(func() {
						if !multi {
							if r.state.SetValue(name, item.Value) {
								r.persist()
							}
							return
						}
						if curMulti[item.Value] {
							delete(curMulti, item.Value)
						} else {
							curMulti[item.Value] = true
						}
						next := make([]any, 0, len(curMulti))
						for _, o := range opts {
							if curMulti[o.Value] {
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

func (r *renderCtx) renderToggle(c *ui.Context, n *ResolvedNode) {
	p := r.p
	name := propString(n.Props, "name", "id")
	lbl := propString(n.Props, "label", "title")
	cur := toBool(r.state.EnsureDefault(name, propBool(n.Props, "default", "value", "checked")))
	disabled := !r.opts.Interactive || propBool(n.Props, "disabled")
	key := r.nextKey("toggle")

	row := ui.Row(c.Key(key + "-row")).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(theme.Space10)
	if disabled {
		row.Opacity(0.50)
	}
	row.Children(func() {
		if lbl != "" {
			ui.Text(c, lbl).FontSize(theme.FontControl).TextColor(p.Ink).Grow(1).MinWidth(0)
		}
		sw := form.Switch(c, p, key+"-sw", lbl, cur, r.opts.ReducedMotion, func(next bool) {
			if !disabled && r.state.SetValue(name, next) {
				r.persist()
			}
		})
		if disabled {
			sw.Disabled(true)
		}
	})
}
