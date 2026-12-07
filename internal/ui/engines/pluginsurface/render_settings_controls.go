// render_settings_controls.go 实现 native_settings 专用的 Satin 表单行控件、诊断键值对、模型目录行与脏态保存栏。
package pluginsurface

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

func (st *State) renderSettingsNodeRow(
	c *ui.Context, p Palette, key, stableKey string, s Surface, n uischema.Node, draft *draftState,
) {
	switch n.Kind {
	case uischema.NodeToggle:
		st.renderSettingsToggleRow(c, p, key, s, n, draft)
	case uischema.NodeSelect:
		st.renderSettingsSelectRow(c, p, key, stableKey, s, n, draft)
	case uischema.NodeInput:
		renderSettingsInputRow(c, p, key, s, n, draft)
	case uischema.NodeShortcut:
		st.renderSettingsShortcutRow(c, p, key, stableKey, s, n, draft)
	case uischema.NodeRow:
		if n.Align == "between" {
			st.renderSettingsActionRow(c, p, key, s, n)
			return
		}
		ui.Column(c.Key(key+"-wrap")).FillWidth().Padding(theme.Space10, theme.Space16).Gap(theme.Space6).Children(func() {
			st.buildNodes(c, p, key, s, []uischema.Node{n}, false)
		})
	case uischema.NodeKV:
		if id, tags, ok := splitModelKV(n); ok {
			renderSettingsModelRow(c, p, key, n, id, tags)
		} else {
			renderSettingsKVRow(c, p, key, n)
		}
	case uischema.NodeCallout:
		ui.Box(c).FillWidth().Padding(theme.Space10, theme.Space16).Children(func() {
			st.renderSettingsCallout(c, p, key, s, n, false)
		})
	default:
		ui.Column(c.Key(key+"-wrap")).FillWidth().Padding(theme.Space10, theme.Space16).Gap(theme.Space6).Children(func() {
			st.buildNodes(c, p, key, s, []uischema.Node{n}, false)
		})
	}
}

func (st *State) renderSettingsToggleRow(c *ui.Context, p Palette, key string, s Surface, n uischema.Node, draft *draftState) {
	disabled := s.Document.Disabled || n.Disabled
	val := false
	if draft != nil {
		val = draft.boolValues[n.ID]
	} else if bv, ok := n.BoolValue(); ok {
		val = bv
	}

	row := ui.Row(c.Key(key+"-tgl-row-"+n.ID)).FillWidth().Padding(13, theme.Space16).
		AlignItems(ui.Center).Gap(theme.Space12)
	if disabled {
		row.Opacity(0.50)
	}
	row.Children(func() {
		lblBtn := ui.ButtonBase(c.Key(key + "-tgl-lbl-" + n.ID)).Grow(1).MinWidth(0).
			Label(n.Label).Disabled(disabled)
		if !disabled {
			lblBtn.Cursor(ui.CursorPointer)
		}
		lblBtn.Children(func() {
			ui.Column(c).FillWidth().Gap(theme.Space2).Children(func() {
				ui.Text(c, n.Label).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
				if tip := strings.TrimSpace(n.Tooltip); tip != "" {
					ui.Text(c, tip).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(p.InkMuted)
				}
			})
		})
		var onChange func(bool)
		if !disabled && draft != nil {
			owner, gen, docID, rev, fldID, submit := s.Owner, s.Generation, s.Document.ID, s.Revision, n.ID, n.SubmitOnChange
			commit := func(on bool) {
				draft.boolValues[fldID] = on
				draft.clearFieldError(fldID)
				if submit {
					_ = st.submitUIAction(owner, gen, docID, rev, fldID, false)
				}
			}
			lblBtn.OnClick(func() { commit(!draft.boolValues[fldID]) })
			onChange = commit
		}
		sw := form.Switch(c, p, key+"-tgl-sw-"+n.ID, n.Label, val, p.Reduced, onChange)
		if disabled {
			sw.Disabled(true).Cursor(ui.CursorDefault)
		}
	})
}

func (st *State) renderSettingsSelectRow(
	c *ui.Context, p Palette, key, stableKey string, s Surface, n uischema.Node, draft *draftState,
) {
	disabled := s.Document.Disabled || n.Disabled
	cur, fieldErr := "", ""
	if draft != nil {
		cur = draft.selectValues[n.ID]
		fieldErr = draft.fieldErrors[n.ID]
	} else if sv, ok := n.StringValue(); ok {
		cur = sv
	}

	if shouldUseSegmentedSelect(n) {
		st.renderSettingsSegmentedSelect(c, p, key, stableKey, s, n, cur, fieldErr, disabled, draft)
		return
	}

	col := ui.Column(c.Key(key+"-sel-col-"+n.ID)).FillWidth().Padding(13, theme.Space16).Gap(theme.Space8)
	if disabled {
		col.Opacity(0.50)
	}
	col.Children(func() {
		renderSettingsFieldHeader(c, p, n.Label, n.Tooltip, n.Required)
		ui.Row(c.Key(key + "-sel-chips-" + n.ID)).FillWidth().Wrap().Gap(theme.Space6).Children(func() {
			owner, gen, docID, rev, fldID, submit := s.Owner, s.Generation, s.Document.ID, s.Revision, n.ID, n.SubmitOnChange
			for _, opt := range n.Options {
				optID := opt.ID
				var onClick func()
				if !disabled && draft != nil {
					onClick = func() {
						draft.selectValues[fldID] = optID
						draft.clearFieldError(fldID)
						if submit {
							_ = st.submitUIAction(owner, gen, docID, rev, fldID, false)
						}
					}
				}
				action.Chip(c, p, action.ChipSpec{
					Key: fmt.Sprintf("%s-opt-%s-%s", key, n.ID, opt.ID), Label: opt.Label,
					Selected: cur == opt.ID, Accent: true, Disabled: disabled, OnClick: onClick,
				})
			}
		})
		if fieldErr != "" {
			ui.Text(c, fieldErr).FontSize(theme.FontCaption).TextColor(p.Danger)
		}
	})
}

func (st *State) renderSettingsSegmentedSelect(
	c *ui.Context, p Palette, key, stableKey string, s Surface, n uischema.Node,
	cur, fieldErr string, disabled bool, draft *draftState,
) {
	labels := make([]string, len(n.Options))
	idx := -1
	activeLabel := ""
	for i, opt := range n.Options {
		labels[i] = opt.Label
		if opt.ID == cur {
			idx = i
			activeLabel = opt.Label
		}
	}
	row := ui.Row(c.Key(key+"-sel-row-"+n.ID)).FillWidth().Padding(13, theme.Space16).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).GapX(theme.Space12).GapY(theme.Space8).Wrap()
	if disabled {
		row.Opacity(0.50)
	}
	row.Children(func() {
		ui.Column(c).Grow(1).Basis(180).MinWidth(0).Gap(theme.Space2).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space2).Children(func() {
				ui.Text(c, n.Label).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
				if n.Required {
					ui.Text(c, "*").FontSize(theme.FontControl).TextColor(p.Danger)
				}
			})
			hint := strings.TrimSpace(n.Tooltip)
			if hint == "" {
				hint = activeLabel
			}
			if hint != "" {
				ui.Text(c, hint).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(p.InkMuted)
			}
			if fieldErr != "" {
				ui.Text(c, fieldErr).FontSize(theme.FontCaption).TextColor(p.Danger)
			}
		})

		segIdx := idx
		if form.Segmented(c, p, stableKey+"-seg-"+n.ID, &segIdx, labels, false, p.Reduced) &&
			!disabled && draft != nil && segIdx >= 0 && segIdx < len(n.Options) {
			draft.selectValues[n.ID] = n.Options[segIdx].ID
			draft.clearFieldError(n.ID)
			if n.SubmitOnChange {
				_ = st.submitUIAction(s.Owner, s.Generation, s.Document.ID, s.Revision, n.ID, false)
			}
		}
	})
}

func renderSettingsInputRow(c *ui.Context, p Palette, key string, s Surface, n uischema.Node, draft *draftState) {
	disabled := s.Document.Disabled || n.Disabled
	ptr := draft.textPtr(n)
	fieldErr := ""
	if draft != nil {
		fieldErr = draft.fieldErrors[n.ID]
	}
	inPrefix := key + "-in-" + n.ID

	ui.Column(c.Key(key+"-in-col-"+n.ID)).FillWidth().Padding(13, theme.Space16).Gap(theme.Space6).Children(func() {
		renderSettingsFieldHeader(c, p, n.Label, n.Tooltip, n.Required)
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
					draft.clearFieldError(n.ID)
				}
			})
		} else {
			_, in := form.TextField(c, p, form.TextFieldSpec{
				BoxKey: inPrefix + "-box", InputKey: inPrefix + "-ed", Value: ptr,
				Label: n.Label, Placeholder: n.Placeholder,
				Height: theme.HeightDefault, Invalid: fieldErr != "", Disabled: disabled,
			})
			if n.Secret {
				in.Password()
			}
			if !disabled && draft != nil && in.Changed() {
				draft.clearFieldError(n.ID)
			}
		}
		if fieldErr != "" {
			ui.Text(c, fieldErr).FontSize(theme.FontCaption).TextColor(p.Danger)
		}
	})
}

func renderSettingsFieldHeader(c *ui.Context, p Palette, label, tooltip string, required bool) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(theme.Space8).Wrap().Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(theme.Space2).Children(func() {
			ui.Text(c, label).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			if required {
				ui.Text(c, "*").FontSize(theme.FontControl).TextColor(p.Danger)
			}
		})
		if tip := strings.TrimSpace(tooltip); tip != "" {
			ui.Text(c, tip).FontSize(theme.FontCaption).TextColor(p.InkFaint)
		}
	})
}

func renderSettingsModelRow(c *ui.Context, p Palette, key string, n uischema.Node, modelID string, tags []string) {
	row := ui.Row(c.Key(key)).FillWidth().Padding(theme.Space10, theme.Space16).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(theme.Space12).Wrap()
	if tip := strings.TrimSpace(n.Tooltip); tip != "" {
		row.Tooltip(tip)
	}
	row.Children(func() {
		ui.Column(c).Grow(1).Basis(180).MinWidth(0).Gap(theme.Space2).Children(func() {
			ui.Text(c, n.Key).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).
				TextColor(p.Ink).SingleLine().Ellipsis("…")
			ui.Text(c, modelID).Font("monospace").FontSize(theme.FontLabel).
				TextColor(p.InkFaint).SingleLine().Ellipsis("…")
		})
		ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Wrap().Shrink(0).Children(func() {
			for i, tag := range tags {
				display.Badge(c, p, display.BadgeSpec{
					Key: fmt.Sprintf("%s-t%d", key, i), Text: tag,
					Tone: display.BadgeNeutral, Outlined: true, FontSize: theme.FontMicro,
				})
			}
		})
	})
}

func renderSettingsKVRow(c *ui.Context, p Palette, key string, n uischema.Node) {
	val, _ := n.StringValue()
	tip := strings.TrimSpace(n.Tooltip)
	if tip == "" {
		tip = val
	}
	row := ui.Row(c.Key(key)).FillWidth().Padding(theme.Space10, theme.Space16).
		AlignItems(ui.Center).Gap(theme.Space12)
	if tip != "" {
		row.Tooltip(tip)
	}
	row.Children(func() {
		ui.Text(c, n.Key).Width(132).Shrink(0).FontSize(theme.FontCaption).
			TextColor(p.InkFaint).SingleLine().Ellipsis("…")
		ui.Row(c).Grow(1).MinWidth(0).Justify(ui.End).AlignItems(ui.Center).Children(func() {
			valEl := ui.Text(c, val).FontSize(theme.FontCaption).
				TextColor(nodeTextColor(p, n.Tone, false)).SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			if n.Mono {
				valEl.Font("monospace")
			}
		})
	})
}

func (st *State) renderSettingsToolbarButton(c *ui.Context, p Palette, key string, s Surface, n uischema.Node) {
	disabled := s.Document.Disabled || n.Disabled
	tip := n.Tooltip
	if tip == "" && n.Href != "" {
		tip = n.Href
	}
	tone := action.ToneOutline
	switch n.EffectiveStyle() {
	case uischema.StyleGhost:
		tone = action.ToneGhost
	case uischema.StyleDanger:
		tone = action.ToneDangerOutline
	case uischema.StylePrimary:
		tone = action.ToneAccent
	}
	owner, gen, docID, rev, actID, reqGesture := s.Owner, s.Generation, s.Document.ID, s.Revision, n.ID, n.RequiresGesture
	action.Button(c, p, action.ButtonSpec{
		Key: key + "-tbtn-" + n.ID, Label: n.Label, Tooltip: tip,
		Tone: tone, Size: action.SizeSM, Disabled: disabled,
		OnClick: func() { _ = st.submitUIAction(owner, gen, docID, rev, actID, reqGesture) },
	})
}

func (st *State) buildSettingsSaveBar(
	c *ui.Context, p Palette, key string, s Surface, btn uischema.Node, draft *draftState,
) {
	owner, gen, docID, rev, actID, reqGesture := s.Owner, s.Generation, s.Document.ID, s.Revision, btn.ID, btn.RequiresGesture
	tip := btn.Tooltip
	if tip == "" && btn.Href != "" {
		tip = btn.Href
	}
	submitSpec := action.ButtonSpec{
		Key: key + "-submit-" + btn.ID, Label: btn.Label, Tooltip: tip,
		Tone: action.ToneAccent, Size: action.SizeMD, Disabled: s.Document.Disabled || btn.Disabled,
		OnClick: func() { _ = st.submitUIAction(owner, gen, docID, rev, actID, reqGesture) },
	}

	if draftIsDirty(s.Document.Nodes, draft) {
		ui.Row(c.Key(key+"-save-dirty")).FillWidth().
			Padding(theme.Space10, theme.Space16).Radius(p.RCard).
			Background(p.Float).Border(1, p.Accent.Alpha(0.35)).
			AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(theme.Space12).Wrap().Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
				ui.Box(c).Size(6, 6).Radius(3).Background(p.Accent).Shrink(0)
				ui.Text(c, "有未保存的更改").FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			})
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space8).Shrink(0).Children(func() {
				action.Button(c, p, action.ButtonSpec{
					Key: key + "-revert", Label: "还原", Tone: action.ToneGhost, Size: action.SizeMD,
					Disabled: s.Document.Disabled,
					OnClick:  func() { resetDraftToDoc(s.Document.Nodes, draft) },
				})
				action.Button(c, p, submitSpec)
			})
		})
		return
	}

	ui.Row(c.Key(key+"-save-clean")).FillWidth().
		Padding(theme.Space4, theme.Space2).AlignItems(ui.Center).Justify(ui.End).Gap(theme.Space8).Children(func() {
		action.Button(c, p, submitSpec)
	})
}

func shouldUseSegmentedSelect(n uischema.Node) bool {
	if len(n.Options) < 2 || len(n.Options) > 5 {
		return false
	}
	for _, opt := range n.Options {
		if utf8.RuneCountInString(strings.TrimSpace(opt.Label)) > 8 {
			return false
		}
	}
	return true
}
