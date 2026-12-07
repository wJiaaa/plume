// render_controls.go 实现 4 类交互表单控件节点（button/toggle/input/select）的原生渲染与草稿绑定。
package pluginsurface

import (
	"github.com/egoist/mygo/ui"

	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

func (st *State) renderButtonNode(c *ui.Context, p Palette, key string, s Surface, n uischema.Node, compact bool) {
	disabled := s.Document.Disabled || n.Disabled
	size := action.SizeMD
	if compact {
		size = action.SizeSM
	}
	tip := n.Tooltip
	if tip == "" && n.Href != "" {
		tip = n.Href
	}
	owner, gen, docID, rev, actID := s.Owner, s.Generation, s.Document.ID, s.Revision, n.ID
	reqGesture := n.RequiresGesture
	action.Button(c, p, action.ButtonSpec{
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

func (st *State) renderToggleNode(c *ui.Context, p Palette, key string, s Surface, n uischema.Node, draft *draftState, compact bool) {
	disabled := s.Document.Disabled || n.Disabled
	val := false
	if draft != nil {
		val = draft.boolValues[n.ID]
	} else if bv, ok := n.BoolValue(); ok {
		val = bv
	}
	btnKey := key + "-tgl-" + n.ID
	row := ui.ButtonBase(c.Key(btnKey)).Padding(0, theme.Space8).Radius(p.RBtn).Label(n.Label).Disabled(disabled)
	if compact {
		row.Height(theme.HeightSM)
	} else {
		row.FillWidth().Height(theme.HeightDefault)
	}
	if !disabled {
		row.Cursor(ui.CursorPointer)
	} else {
		row.Opacity(0.45)
	}
	if n.Tooltip != "" {
		row.Tooltip(n.Tooltip)
	}
	bg := ui.Transparent
	if !disabled && row.Hovered() {
		bg = p.CardHover
	}
	p.Hover(row.Background(bg)).Children(func() {
		inner := ui.Row(c).AlignItems(ui.Center).Gap(theme.Space8)
		if !compact {
			inner.FillWidth()
		}
		inner.Children(func() {
			lblCol := p.Ink
			if disabled {
				lblCol = p.InkFaint
			}
			lbl := ui.Text(c, n.Label).FontSize(theme.FontControl).TextColor(lblCol)
			if !compact {
				lbl.Grow(1).MinWidth(0)
			}
			stateText, tone := "关", display.BadgeNeutral
			if val {
				stateText, tone = "开", display.BadgeInfo
			}
			display.Badge(c, p, display.BadgeSpec{Text: stateText, Tone: tone})
		})
	})
	if !disabled && draft != nil {
		owner, gen, docID, rev, fldID, submit := s.Owner, s.Generation, s.Document.ID, s.Revision, n.ID, n.SubmitOnChange
		row.OnClick(func() {
			draft.boolValues[fldID] = !draft.boolValues[fldID]
			delete(draft.fieldErrors, fldID)
			draft.validationError = ""
			if submit {
				_ = st.submitUIAction(owner, gen, docID, rev, fldID, false)
			}
		})
	}
}

func renderInputNode(c *ui.Context, p Palette, key string, s Surface, n uischema.Node, draft *draftState) {
	disabled := s.Document.Disabled || n.Disabled
	var ptr *string
	var fieldErr string
	if draft != nil {
		ptr = draft.textValues[n.ID]
		if ptr == nil {
			v, _ := n.StringValue()
			ptr = &v
			draft.textValues[n.ID] = ptr
		}
		fieldErr = draft.fieldErrors[n.ID]
	} else {
		v, _ := n.StringValue()
		ptr = &v
	}
	inPrefix := key + "-in-" + n.ID
	form.Field(c, p, form.FieldSpec{
		Key:      key + "-fld-" + n.ID,
		Label:    n.Label,
		Required: n.Required,
		Hint:     n.Tooltip,
		Error:    fieldErr,
	}, func() {
		if n.Multiline && !n.Secret {
			border := p.Line
			if fieldErr != "" {
				border = p.Danger
			}
			box := ui.Box(c.Key(inPrefix+"-box")).FillWidth().Padding(theme.Space6, theme.Space8).
				Radius(p.RBtn).Background(p.Input).Border(1, border)
			if disabled {
				box.Opacity(0.50)
			}
			box.Children(func() {
				ta := ui.TextAreaBase(c.Key(inPrefix+"-ta"), ptr).
					FillWidth().MinHeight(64).MaxHeight(140).
					FontSize(theme.FontControl).LineHeight(1.45).
					TextColor(p.Ink).Placeholder(n.Placeholder).PlaceholderColor(p.InkFaint).
					Label(n.Label).Disabled(disabled).
					ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
				layout.ProtectInnerScroll(c, ta)
				if !disabled && draft != nil && ta.Changed() {
					delete(draft.fieldErrors, n.ID)
					draft.validationError = ""
				}
			})
			return
		}
		_, in := form.TextField(c, p, form.TextFieldSpec{
			BoxKey:      inPrefix + "-box",
			InputKey:    inPrefix + "-ed",
			Value:       ptr,
			Label:       n.Label,
			Placeholder: n.Placeholder,
			Height:      theme.HeightDefault,
			Invalid:     fieldErr != "",
			Disabled:    disabled,
		})
		if n.Secret {
			in.Password()
		}
		if !disabled && draft != nil && in.Changed() {
			delete(draft.fieldErrors, n.ID)
			draft.validationError = ""
		}
	})
}

func (st *State) renderSelectNode(c *ui.Context, p Palette, key string, s Surface, n uischema.Node, draft *draftState) {
	disabled := s.Document.Disabled || n.Disabled
	cur := ""
	var fieldErr string
	if draft != nil {
		cur = draft.selectValues[n.ID]
		fieldErr = draft.fieldErrors[n.ID]
	} else if sv, ok := n.StringValue(); ok {
		cur = sv
	}
	form.Field(c, p, form.FieldSpec{
		Key:      key + "-fld-" + n.ID,
		Label:    n.Label,
		Required: n.Required,
		Hint:     n.Tooltip,
		Error:    fieldErr,
	}, func() {
		ui.Row(c.Key(key + "-opts-" + n.ID)).FillWidth().Wrap().Gap(theme.Space6).Children(func() {
			owner, gen, docID, rev, fldID, submit := s.Owner, s.Generation, s.Document.ID, s.Revision, n.ID, n.SubmitOnChange
			for _, opt := range n.Options {
				optID := opt.ID
				var onClick func()
				if !disabled && draft != nil {
					onClick = func() {
						draft.selectValues[fldID] = optID
						delete(draft.fieldErrors, fldID)
						draft.validationError = ""
						if submit {
							_ = st.submitUIAction(owner, gen, docID, rev, fldID, false)
						}
					}
				}
				action.Chip(c, p, action.ChipSpec{
					Key:      key + "-opt-" + n.ID + "-" + opt.ID,
					Label:    opt.Label,
					Selected: cur == opt.ID,
					Accent:   true,
					Disabled: disabled,
					OnClick:  onClick,
				})
			}
		})
	})
}

func mapActionTone(style uischema.ActionStyle) action.ButtonTone {
	switch style {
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
