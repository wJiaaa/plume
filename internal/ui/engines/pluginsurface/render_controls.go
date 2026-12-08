// render_controls.go 实现 4 类交互表单控件节点（button/toggle/input/select）的 Retained 原生渲染与信号化草稿绑定。
package pluginsurface

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

func (st *State) renderButtonNode(p Palette, key string, surf Surface, n uischema.Node, compact bool) {
	disabled := surf.Document.Disabled || n.Disabled
	size := action.SizeMD
	if compact {
		size = action.SizeSM
	}
	tip := n.Tooltip
	if tip == "" && n.Href != "" {
		tip = n.Href
	}
	owner, gen, docID, rev, actID := surf.Owner, surf.Generation, surf.Document.ID, surf.Revision, n.ID
	reqGesture := n.RequiresGesture
	action.Button(p, action.ButtonSpec{
		Key:      key + "-btn-" + n.ID,
		Label:    n.Label,
		Tooltip:  tip,
		Tone:     mapActionTone(n.EffectiveStyle()),
		Size:     size,
		Disabled: disabled,
		OnClick: func() {
			_ = st.submitUIAction(owner, gen, docID, rev, actID, reqGesture)
		},
	})
}

func (st *State) renderToggleNode(p Palette, key string, surf Surface, n uischema.Node, draft *draftState, compact bool) {
	disabled := surf.Document.Disabled || n.Disabled
	valSig := draft.boolSignal(n)
	btnKey := key + "-tgl-" + n.ID

	attrs := []s.Attr{
		s.Padding(0, theme.Space8),
		s.Radius(p.RBtn),
		s.Background(s.Transparent),
		theme.HoverAttr(p.Animating),
	}
	if compact {
		attrs = append(attrs, s.Height(theme.HeightSM))
	} else {
		attrs = append(attrs, s.Width(s.Fill), s.Height(theme.HeightDefault))
	}
	if disabled {
		attrs = append(attrs, s.Opacity(0.45))
	} else {
		attrs = append(attrs, s.Cursor(s.CursorPointer), s.Hover(s.Background(p.CardHover)))
	}

	row := ui.ButtonBase().Key(btnKey).Style(attrs...).Label(n.Label).Disabled(disabled)
	if n.Tooltip != "" {
		row.Tooltip(n.Tooltip)
	}
	row.Children(func() {
		innerAttrs := []s.Attr{s.Align(s.Center), s.Gap(theme.Space8)}
		if !compact {
			innerAttrs = append(innerAttrs, s.Width(s.Fill))
		}
		ui.Row().Style(innerAttrs...).Children(func() {
			lblCol := p.Ink
			if disabled {
				lblCol = p.InkFaint
			}
			lblAttrs := []s.Attr{s.FontSize(theme.FontControl), s.TextColor(lblCol)}
			if !compact {
				lblAttrs = append(lblAttrs, s.Grow(1), s.MinWidth(0))
			}
			ui.Text(n.Label).Style(lblAttrs...)
			ui.Show(valSig, func() {
				display.Badge(p, display.BadgeSpec{Text: "开", Tone: display.BadgeInfo})
			}, func() {
				display.Badge(p, display.BadgeSpec{Text: "关", Tone: display.BadgeNeutral})
			})
		})
	})
	if !disabled && draft != nil {
		owner, gen, docID, rev, fldID, submit := surf.Owner, surf.Generation, surf.Document.ID, surf.Revision, n.ID, n.SubmitOnChange
		row.OnClick(func() {
			valSig.Set(!valSig.Peek())
			draft.clearFieldError(fldID)
			if submit {
				_ = st.submitUIAction(owner, gen, docID, rev, fldID, false)
			}
		})
	}
}

func renderInputNode(p Palette, key string, surf Surface, n uischema.Node, draft *draftState) {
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
	form.Field(p, form.FieldSpec{
		Key:       key + "-fld-" + n.ID,
		Label:     n.Label,
		Required:  n.Required,
		Hint:      n.Tooltip,
		ErrorFunc: errFn,
	}, func() {
		if n.Multiline && !n.Secret {
			boxAttrs := []s.Attr{
				s.Width(s.Fill),
				s.Padding(theme.Space6, theme.Space8),
				s.Radius(p.RBtn),
				s.Background(p.Input),
				s.BorderWidth(1),
				s.BorderColor(p.Line),
			}
			if disabled {
				boxAttrs = append(boxAttrs, s.Opacity(0.50))
			}
			if hasErr != nil {
				boxAttrs = append(boxAttrs, s.When(hasErr, s.BorderColor(p.Danger)))
			}
			ui.Box().Key(inPrefix + "-box").Style(boxAttrs...).Children(func() {
				ta := ui.TextAreaBase(valSig).Placeholder(n.Placeholder).
					Key(inPrefix+"-ta").
					Label(n.Label).
					Disabled(disabled).
					Style(
						s.Width(s.Fill), s.MinHeight(64), s.MaxHeight(140),
						s.FontSize(theme.FontControl), s.LineHeight(1.45),
						s.TextColor(p.Ink), s.PlaceholderColor(p.InkFaint),
					).
					ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
				ta.OnChange(clearErr)
				layout.ProtectInnerScroll(ta)
			})
			return
		}
		if n.Secret {
			renderSecretInput(p, inPrefix, n, valSig, hasErr, disabled, clearErr)
			return
		}
		box, _ := form.TextField(p, form.TextFieldSpec{
			BoxKey:      inPrefix + "-box",
			InputKey:    inPrefix + "-ed",
			Value:       valSig,
			Label:       n.Label,
			Placeholder: n.Placeholder,
			Height:      theme.HeightDefault,
			Disabled:    disabled,
			OnChange:    func(string) { clearErr() },
		})
		if hasErr != nil {
			box.Style(s.When(hasErr, s.BorderColor(p.Danger)))
		}
	})
}

func renderSecretInput(p Palette, inPrefix string, n uischema.Node, valSig *ui.Signal[string], hasErr func() bool, disabled bool, onChange func()) {
	boxAttrs := []s.Attr{
		s.Width(s.Fill),
		s.Height(theme.HeightDefault),
		s.Padding(0, theme.Space8),
		s.Radius(p.RBtn),
		s.Background(p.Input),
		s.BorderWidth(1),
		s.BorderColor(p.Line),
		s.Align(s.Center),
		theme.HoverWithAttr(motion.FieldFocusSpec(), p.Animating),
	}
	if disabled {
		boxAttrs = append(boxAttrs, s.Opacity(0.50))
	} else {
		boxAttrs = append(boxAttrs,
			s.Hover(s.BorderColor(p.InkFaint.Alpha(0.55))),
			s.FocusWithin(s.BorderColor(p.InkFaint.Alpha(0.55))),
		)
	}
	if hasErr != nil {
		boxAttrs = append(boxAttrs, s.When(hasErr, s.BorderColor(p.Danger)))
	}
	ui.Row().Key(inPrefix + "-box").Style(boxAttrs...).Children(func() {
		ti := ui.TextInputBase(valSig).Placeholder(n.Placeholder).Password(true)
		ti.OnChange(onChange)
		ti.Key(inPrefix+"-ed").
			Label(n.Label).
			Disabled(disabled).
			Style(s.PlaceholderColor(p.InkFaint), s.FontSize(theme.FontControl), s.TextColor(p.Ink), s.Grow(1), s.MinWidth(0)).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
	})
}

func (st *State) renderSelectNode(p Palette, key string, surf Surface, n uischema.Node, draft *draftState) {
	disabled := surf.Document.Disabled || n.Disabled
	valSig := draft.selectSignal(n)
	errSig := draft.errorSignal(n.ID)
	var errFn func() string
	if errSig != nil {
		errFn = errSig.Get
	}

	form.Field(p, form.FieldSpec{
		Key:       key + "-fld-" + n.ID,
		Label:     n.Label,
		Required:  n.Required,
		Hint:      n.Tooltip,
		ErrorFunc: errFn,
	}, func() {
		ui.Row().Key(key+"-opts-"+n.ID).Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space6)).Children(func() {
			owner, gen, docID, rev, fldID, submit := surf.Owner, surf.Generation, surf.Document.ID, surf.Revision, n.ID, n.SubmitOnChange
			for _, opt := range n.Options {
				optID := opt.ID
				var onClick func()
				if !disabled && draft != nil {
					onClick = func() {
						valSig.Set(optID)
						draft.clearFieldError(fldID)
						if submit {
							_ = st.submitUIAction(owner, gen, docID, rev, fldID, false)
						}
					}
				}
				action.Chip(p, action.ChipSpec{
					Key:          key + "-opt-" + n.ID + "-" + opt.ID,
					Label:        opt.Label,
					SelectedFunc: func() bool { return valSig.Get() == optID },
					Accent:       true,
					Disabled:     disabled,
					OnClick:      onClick,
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
