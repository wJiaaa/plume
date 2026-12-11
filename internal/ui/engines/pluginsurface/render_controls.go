// render_controls.go 实现 4 类交互表单控件节点（button/toggle/input/select）的 Retained 原生渲染与信号化草稿绑定。
package pluginsurface

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

func (st *State) renderButtonNode(key string, surf Surface, n uischema.Node, compact bool) {
	disabled := surf.Document.Disabled || n.Disabled
	size := action.SizeMD
	if compact {
		size = action.SizeSM
	}
	tip := n.Tooltip
	if tip == "" && n.Href != "" {
		tip = n.Href
	}
	action.Button(action.ButtonSpec{
		Key:      key + "-btn-" + n.ID,
		Label:    func() string { return n.Label },
		Tooltip:  func() string { return tip },
		Tone:     mapActionTone(n.EffectiveStyle()),
		Size:     size,
		Disabled: func() bool { return disabled },
		OnClick:  st.actionSubmitter(surf, n),
	})
}

func (st *State) actionSubmitter(surf Surface, n uischema.Node) func() {
	owner := surf.Owner
	gen := surf.Generation
	docID := surf.Document.ID
	rev := surf.Revision
	actID := n.ID
	reqGesture := n.RequiresGesture
	return func() {
		_ = st.submitUIAction(owner, gen, docID, rev, actID, reqGesture)
	}
}

func (st *State) fieldChangeCommitter(surf Surface, n uischema.Node, draft *draftState) func() {
	owner := surf.Owner
	gen := surf.Generation
	docID := surf.Document.ID
	rev := surf.Revision
	fldID := n.ID
	submit := n.SubmitOnChange
	return func() {
		draft.clearFieldError(fldID)
		if submit {
			_ = st.submitUIAction(owner, gen, docID, rev, fldID, false)
		}
	}
}

func (st *State) renderToggleNode(key string, surf Surface, n uischema.Node, draft *draftState, compact bool) {
	r := theme.Reader()
	disabled := surf.Document.Disabled || n.Disabled
	valSig := draft.boolSignal(n)
	btnKey := key + "-tgl-" + n.ID

	height := theme.HeightDefault
	if compact {
		height = theme.HeightSM
	}
	var disFn func() bool
	var extra []s.Attr
	if disabled {
		disFn = func() bool { return true }
		extra = append(extra, s.Opacity(0.45))
	}
	var tipFn func() string
	if n.Tooltip != "" {
		tip := n.Tooltip
		tipFn = func() string { return tip }
	}
	var onClick func()
	if !disabled && draft != nil {
		commitField := st.fieldChangeCommitter(surf, n, draft)
		onClick = func() {
			valSig.Set(!valSig.Peek())
			commitField()
		}
	}

	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:        btnKey,
		Label:      func() string { return n.Label },
		Tooltip:    tipFn,
		Tone:       primitive.ToneGhost,
		Radius:     primitive.RadiusBtn,
		Height:     height,
		FillWidth:  !compact,
		Padding:    s.Padding(0, theme.Space8),
		Disabled:   disFn,
		ExtraStyle: extra,
		OnClick:    onClick,
		Children: func(primitive.InteractiveState) {
			innerAttrs := []s.Attr{s.Align(s.Center), s.Gap(theme.Space8)}
			if !compact {
				innerAttrs = append(innerAttrs, s.Width(s.Fill))
			}
			ui.Row().Style(innerAttrs...).Children(func() {
				lblColFn := colorInk
				if disabled {
					lblColFn = colorInkFaint
				}
				lblAttrs := []s.Attr{s.FontSize(theme.FontControl), s.TextColor(theme.ColorOf(r, lblColFn))}
				if !compact {
					lblAttrs = append(lblAttrs, s.Grow(1), s.MinWidth(0))
				}
				ui.Text(n.Label).Style(lblAttrs...)
				ui.Show(valSig, func() {
					display.Badge(display.BadgeSpec{Text: func() string { return "开" }, Tone: display.BadgeInfo})
				}, func() {
					display.Badge(display.BadgeSpec{Text: func() string { return "关" }, Tone: display.BadgeNeutral})
				})
			})
		},
	})
}

func renderInputNode(key string, surf Surface, n uischema.Node, draft *draftState) {
	r := theme.Reader()
	disabled := surf.Document.Disabled || n.Disabled
	valSig := draft.textSignal(n)
	errSig := draft.errorSignal(n.ID)
	var errFn func() string
	var hasErr func() bool
	if errSig != nil {
		errFn = errSig.Get
		hasErr = func() bool { return errSig.Get() != "" }
	}
	fldID := n.ID
	clearErr := func() {
		if !disabled {
			draft.clearFieldError(fldID)
		}
	}

	inPrefix := key + "-in-" + n.ID
	form.Field(form.FieldSpec{
		Key:      key + "-fld-" + n.ID,
		Label:    n.Label,
		Required: n.Required,
		Hint:     n.Tooltip,
		Error:    errFn,
	}, func() {
		if n.Multiline && !n.Secret {
			renderMultilineInput(inPrefix, n, valSig, hasErr, disabled, clearErr)
			return
		}
		if n.Secret {
			renderSecretInput(inPrefix, n, valSig, hasErr, disabled, clearErr)
			return
		}
		box, _ := form.TextField(form.TextFieldSpec{
			BoxKey:      inPrefix + "-box",
			InputKey:    inPrefix + "-ed",
			Value:       valSig,
			Label:       func() string { return n.Label },
			Placeholder: func() string { return n.Placeholder },
			Height:      theme.HeightDefault,
			Disabled:    disabled,
			OnChange:    func(string) { clearErr() },
		})
		if hasErr != nil {
			box.Style(theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.When(hasErr, s.BorderColor(cur.Danger))
			}))
		}
	})
}

func renderMultilineInput(inPrefix string, n uischema.Node, valSig *ui.Signal[string], hasErr func() bool, disabled bool, onChange func()) {
	r := theme.Reader()
	boxAttrs := []s.Attr{
		s.Width(s.Fill),
		s.Padding(theme.Space6, theme.Space8),
		s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			base := []s.Attr{s.Radius(cur.RBtn), s.Background(cur.Input), s.BorderColor(cur.Line)}
			if hasErr != nil {
				base = append(base, s.When(hasErr, s.BorderColor(cur.Danger)))
			}
			return s.Of(base...)
		}),
	}
	if disabled {
		boxAttrs = append(boxAttrs, s.Opacity(0.50))
	}
	ui.Box().Key(inPrefix + "-box").Style(boxAttrs...).Children(func() {
		ta := ui.TextAreaBase(valSig).Placeholder(n.Placeholder).
			Key(inPrefix+"-ta").
			Label(n.Label).
			Disabled(disabled).
			Style(
				s.Width(s.Fill), s.MinHeight(64), s.MaxHeight(140),
				s.FontSize(theme.FontControl), s.LineHeight(1.45),
				s.TextColor(theme.ColorOf(r, colorInk)), s.PlaceholderColor(theme.ColorOf(r, colorInkFaint)),
			).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		ta.OnChange(onChange)
	})
}

func renderSecretInput(inPrefix string, n uischema.Node, valSig *ui.Signal[string], hasErr func() bool, disabled bool, onChange func()) {
	r := theme.Reader()
	boxAttrs := []s.Attr{
		s.Width(s.Fill),
		s.Height(theme.HeightDefault),
		s.Padding(0, theme.Space8),
		s.BorderWidth(1),
		s.Align(s.Center),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			base := []s.Attr{
				s.Radius(cur.RBtn),
				s.Background(cur.Input),
				s.BorderColor(cur.Line),
				theme.HoverWithAttr(motion.FieldFocusSpec(), cur.Animating),
			}
			if !disabled {
				base = append(base,
					s.Hover(s.BorderColor(cur.InkFaint.Alpha(0.55))),
					s.FocusWithin(s.BorderColor(cur.InkFaint.Alpha(0.55))),
				)
			}
			if hasErr != nil {
				base = append(base, s.When(hasErr, s.BorderColor(cur.Danger)))
			}
			return s.Of(base...)
		}),
	}
	if disabled {
		boxAttrs = append(boxAttrs, s.Opacity(0.50))
	}
	ui.Row().Key(inPrefix + "-box").Style(boxAttrs...).Children(func() {
		ti := ui.TextInputBase(valSig).Placeholder(n.Placeholder).Password(true)
		ti.OnChange(onChange)
		ti.Key(inPrefix+"-ed").
			Label(n.Label).
			Disabled(disabled).
			Style(
				s.PlaceholderColor(theme.ColorOf(r, colorInkFaint)),
				s.FontSize(theme.FontControl),
				s.TextColor(theme.ColorOf(r, colorInk)),
				s.Grow(1), s.MinWidth(0),
			).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
	})
}

func (st *State) renderSelectNode(key string, surf Surface, n uischema.Node, draft *draftState) {
	disabled := surf.Document.Disabled || n.Disabled
	valSig := draft.selectSignal(n)
	errSig := draft.errorSignal(n.ID)
	var errFn func() string
	if errSig != nil {
		errFn = errSig.Get
	}

	form.Field(form.FieldSpec{
		Key:      key + "-fld-" + n.ID,
		Label:    n.Label,
		Required: n.Required,
		Hint:     n.Tooltip,
		Error:    errFn,
	}, func() {
		ui.Row().Key(key+"-opts-"+n.ID).Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space6)).Children(func() {
			commitField := st.fieldChangeCommitter(surf, n, draft)
			for _, opt := range n.Options {
				optID := opt.ID
				var onClick func()
				if !disabled && draft != nil {
					onClick = func() {
						valSig.Set(optID)
						commitField()
					}
				}
				action.Chip(action.ChipSpec{
					Key:      key + "-opt-" + n.ID + "-" + opt.ID,
					Label:    opt.Label,
					Selected: func() bool { return valSig.Get() == optID },
					Accent:   true,
					Disabled: disabled,
					OnClick:  onClick,
				})
			}
		})
	})
}

func mapActionTone(st uischema.ActionStyle) action.ButtonTone {
	switch st {
	case uischema.StylePrimary:
		return action.ToneAccent
	case uischema.StyleGhost:
		return action.ToneGhost
	case uischema.StyleDanger:
		return action.ToneDanger
	default:
		return action.ToneSecondary
	}
}

func colorInk(cur theme.Palette) s.Color      { return cur.Ink }
func colorInkMuted(cur theme.Palette) s.Color { return cur.InkMuted }
func colorInkFaint(cur theme.Palette) s.Color { return cur.InkFaint }
func colorDanger(cur theme.Palette) s.Color   { return cur.Danger }
func colorAccent(cur theme.Palette) s.Color   { return cur.Accent }
func colorCard(cur theme.Palette) s.Color     { return cur.Card }
func colorLine(cur theme.Palette) s.Color     { return cur.Line }
func colorLineSoft(cur theme.Palette) s.Color { return cur.LineSoft }

func settingsCardStyle(r ui.Reader[theme.Palette]) s.Attr {
	return theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		return s.Of(s.Radius(cur.RCard), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
	})
}

func settingsDivider(r ui.Reader[theme.Palette]) {
	ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(theme.ColorOf(r, colorLineSoft)))
}

func calloutBoxStyle(r ui.Reader[theme.Palette], tone uischema.Tone, cardRadius bool) s.Attr {
	return theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		_, bg, border := calloutColors(cur, tone)
		rad := cur.RBtn
		if cardRadius {
			rad = cur.RCard
		}
		return s.Of(s.Radius(rad), s.Background(bg), s.BorderColor(border))
	})
}

func calloutAccentOf(r ui.Reader[theme.Palette], tone uischema.Tone) func() s.Color {
	return theme.ColorOf(r, func(cur theme.Palette) s.Color {
		accent, _, _ := calloutColors(cur, tone)
		return accent
	})
}

func progressBarColorOf(r ui.Reader[theme.Palette], tone uischema.Tone, indet bool) func() s.Color {
	return theme.ColorOf(r, func(cur theme.Palette) s.Color {
		fc := progressToneColor(cur, tone)
		if indet {
			return fc.Alpha(theme.Lerp(0.55, 0.70, cur.DarkMix))
		}
		return fc
	})
}
