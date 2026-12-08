// render_settings_controls.go 实现 native_settings 专用的 Satin 表单行控件、诊断键值对、模型目录行与脏态保存栏。
package pluginsurface

import (
	"fmt"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

func (st *State) renderSettingsNodeRow(
	p Palette, key, stableKey string, surf Surface, n uischema.Node, draft *draftState,
) {
	switch n.Kind {
	case uischema.NodeToggle:
		st.renderSettingsToggleRow(p, key, surf, n, draft)
	case uischema.NodeSelect:
		st.renderSettingsSelectRow(p, key, stableKey, surf, n, draft)
	case uischema.NodeInput:
		renderSettingsInputRow(p, key, surf, n, draft)
	case uischema.NodeShortcut:
		st.renderSettingsShortcutRow(p, key, stableKey, surf, n, draft)
	case uischema.NodeRow:
		if n.Align == "between" {
			st.renderSettingsActionRow(p, key, surf, n)
			return
		}
		ui.Column().Key(key+"-wrap").Style(s.Width(s.Fill), s.Padding(theme.Space10, theme.Space16), s.Gap(theme.Space6)).Children(func() {
			st.buildNodes(p, key, surf, []uischema.Node{n}, false)
		})
	case uischema.NodeKV:
		if id, tags, ok := splitModelKV(n); ok {
			renderSettingsModelRow(p, key, n, id, tags)
		} else {
			renderSettingsKVRow(p, key, n)
		}
	case uischema.NodeCallout:
		ui.Box().Style(s.Width(s.Fill), s.Padding(theme.Space10, theme.Space16)).Children(func() {
			st.renderSettingsCallout(p, key, surf, n, false)
		})
	default:
		ui.Column().Key(key+"-wrap").Style(s.Width(s.Fill), s.Padding(theme.Space10, theme.Space16), s.Gap(theme.Space6)).Children(func() {
			st.buildNodes(p, key, surf, []uischema.Node{n}, false)
		})
	}
}

func (st *State) renderSettingsToggleRow(p Palette, key string, surf Surface, n uischema.Node, draft *draftState) {
	disabled := surf.Document.Disabled || n.Disabled
	valSig := draft.boolSignal(n)

	rowAttrs := []s.Attr{s.Width(s.Fill), s.Padding(13, theme.Space16), s.Align(s.Center), s.Gap(theme.Space12)}
	if disabled {
		rowAttrs = append(rowAttrs, s.Opacity(0.50))
	}
	ui.Row().Key(key + "-tgl-row-" + n.ID).Style(rowAttrs...).Children(func() {
		lblAttrs := []s.Attr{s.Grow(1), s.MinWidth(0)}
		if !disabled {
			lblAttrs = append(lblAttrs, s.Cursor(s.CursorPointer))
		}
		lblBtn := ui.ButtonBase().Key(key + "-tgl-lbl-" + n.ID).Style(lblAttrs...).Label(n.Label).Disabled(disabled)
		lblBtn.Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space2)).Children(func() {
				ui.Text(n.Label).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
				if tip := strings.TrimSpace(n.Tooltip); tip != "" {
					ui.Text(tip).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(p.InkMuted))
				}
			})
		})
		var onChange func(bool)
		if !disabled && draft != nil {
			owner, gen, docID, rev, fldID, submit := surf.Owner, surf.Generation, surf.Document.ID, surf.Revision, n.ID, n.SubmitOnChange
			commit := func(on bool) {
				valSig.Set(on)
				draft.clearFieldError(fldID)
				if submit {
					_ = st.submitUIAction(owner, gen, docID, rev, fldID, false)
				}
			}
			lblBtn.OnClick(func() { commit(!valSig.Peek()) })
			onChange = commit
		}
		sw := form.Switch(p, key+"-tgl-sw-"+n.ID, n.Label, valSig, p.Reduced, onChange)
		if disabled {
			sw.Disabled(true).Style(s.Cursor(s.CursorDefault))
		}
	})
}

func (st *State) renderSettingsSelectRow(
	p Palette, key, stableKey string, surf Surface, n uischema.Node, draft *draftState,
) {
	disabled := surf.Document.Disabled || n.Disabled
	valSig := draft.selectSignal(n)
	errSig := draft.errorSignal(n.ID)

	if shouldUseSegmentedSelect(n) {
		st.renderSettingsSegmentedSelect(p, key, stableKey, surf, n, valSig, errSig, disabled, draft)
		return
	}

	colAttrs := []s.Attr{s.Width(s.Fill), s.Padding(13, theme.Space16), s.Gap(theme.Space8)}
	if disabled {
		colAttrs = append(colAttrs, s.Opacity(0.50))
	}
	ui.Column().Key(key + "-sel-col-" + n.ID).Style(colAttrs...).Children(func() {
		renderSettingsFieldHeader(p, n.Label, n.Tooltip, n.Required)
		ui.Row().Key(key+"-sel-chips-"+n.ID).Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space6)).Children(func() {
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
					Key:          fmt.Sprintf("%s-opt-%s-%s", key, n.ID, opt.ID),
					Label:        opt.Label,
					SelectedFunc: func() bool { return valSig.Get() == optID },
					Accent:       true,
					Disabled:     disabled,
					OnClick:      onClick,
				})
			}
		})
		renderInlineFieldError(p, errSig)
	})
}

func (st *State) renderSettingsSegmentedSelect(
	p Palette, key, stableKey string, surf Surface, n uischema.Node,
	valSig, errSig *ui.Signal[string], disabled bool, draft *draftState,
) {
	labels := make([]string, len(n.Options))
	findIdx := func(id string) int {
		for i, opt := range n.Options {
			if opt.ID == id {
				return i
			}
		}
		return -1
	}
	for i, opt := range n.Options {
		labels[i] = opt.Label
	}
	segSig := ui.NewSignal(findIdx(valSig.Peek()))
	ui.Watch(valSig.Get, func(next, _ string) {
		if want := findIdx(next); segSig.Peek() != want {
			segSig.Set(want)
		}
	})

	rowAttrs := []s.Attr{s.Width(s.Fill), s.Padding(13, theme.Space16), s.Align(s.Center), s.Justify(s.SpaceBetween), s.GapX(theme.Space12), s.GapY(theme.Space8), s.Wrap(true)}
	if disabled {
		rowAttrs = append(rowAttrs, s.Opacity(0.50))
	}
	ui.Row().Key(key + "-sel-row-" + n.ID).Style(rowAttrs...).Children(func() {
		ui.Column().Style(s.Grow(1), s.Basis(180), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space2)).Children(func() {
				ui.Text(n.Label).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
				if n.Required {
					ui.Text("*").Style(s.FontSize(theme.FontControl), s.TextColor(p.Danger))
				}
			})
			tip := strings.TrimSpace(n.Tooltip)
			if tip != "" {
				ui.Text(tip).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(p.InkMuted))
			} else {
				ui.Text(func() string {
					if i := findIdx(valSig.Get()); i >= 0 {
						return n.Options[i].Label
					}
					return ""
				}).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(p.InkMuted))
			}
			renderInlineFieldError(p, errSig)
		})

		owner, gen, docID, rev, fldID, submit := surf.Owner, surf.Generation, surf.Document.ID, surf.Revision, n.ID, n.SubmitOnChange
		form.Segmented(p, stableKey+"-seg-"+n.ID, segSig, labels, false, p.Reduced, func(next int) {
			if disabled || draft == nil || next < 0 || next >= len(n.Options) {
				if prev := findIdx(valSig.Peek()); segSig.Peek() != prev {
					segSig.Set(prev)
				}
				return
			}
			valSig.Set(n.Options[next].ID)
			draft.clearFieldError(fldID)
			if submit {
				_ = st.submitUIAction(owner, gen, docID, rev, fldID, false)
			}
		})
	})
}

func renderSettingsInputRow(p Palette, key string, surf Surface, n uischema.Node, draft *draftState) {
	disabled := surf.Document.Disabled || n.Disabled
	valSig := draft.textSignal(n)
	errSig := draft.errorSignal(n.ID)
	var hasErr func() bool
	if errSig != nil {
		hasErr = func() bool { return errSig.Get() != "" }
	}
	fldID := n.ID
	clearErr := func() {
		if !disabled {
			draft.clearFieldError(fldID)
		}
	}
	inPrefix := key + "-in-" + n.ID

	ui.Column().Key(key+"-in-col-"+n.ID).Style(s.Width(s.Fill), s.Padding(13, theme.Space16), s.Gap(theme.Space6)).Children(func() {
		renderSettingsFieldHeader(p, n.Label, n.Tooltip, n.Required)
		switch {
		case n.Multiline && !n.Secret:
			boxAttrs := []s.Attr{s.Width(s.Fill), s.Padding(theme.Space6, theme.Space8), s.Radius(p.RBtn), s.Background(p.Input), s.BorderWidth(1), s.BorderColor(p.Line)}
			if disabled {
				boxAttrs = append(boxAttrs, s.Opacity(0.50))
			}
			if hasErr != nil {
				boxAttrs = append(boxAttrs, s.When(hasErr, s.BorderColor(p.Danger)))
			}
			ui.Box().Key(inPrefix + "-box").Style(boxAttrs...).Children(func() {
				ta := ui.TextAreaBase(valSig).Placeholder(n.Placeholder).Key(inPrefix+"-ta").Label(n.Label).Disabled(disabled).
					Style(s.Width(s.Fill), s.MinHeight(64), s.MaxHeight(140), s.FontSize(theme.FontControl), s.LineHeight(1.45), s.TextColor(p.Ink), s.PlaceholderColor(p.InkFaint)).
					ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
				ta.OnChange(clearErr)
				layout.ProtectInnerScroll(ta)
			})
		case n.Secret:
			renderSecretInput(p, inPrefix, n, valSig, hasErr, disabled, clearErr)
		default:
			box, _ := form.TextField(p, form.TextFieldSpec{
				BoxKey: inPrefix + "-box", InputKey: inPrefix + "-ed", Value: valSig,
				Label: n.Label, Placeholder: n.Placeholder,
				Height: theme.HeightDefault, Disabled: disabled,
				OnChange: func(string) { clearErr() },
			})
			if hasErr != nil {
				box.Style(s.When(hasErr, s.BorderColor(p.Danger)))
			}
		}
		renderInlineFieldError(p, errSig)
	})
}

func renderInlineFieldError(p Palette, errSig *ui.Signal[string]) {
	if errSig == nil {
		return
	}
	ui.Show(func() bool { return errSig.Get() != "" }, func() {
		ui.Text(errSig).Style(s.FontSize(theme.FontCaption), s.TextColor(p.Danger))
	})
}

func renderSettingsFieldHeader(p Palette, label, tooltip string, required bool) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space8), s.Wrap(true)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space2)).Children(func() {
			ui.Text(label).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
			if required {
				ui.Text("*").Style(s.FontSize(theme.FontControl), s.TextColor(p.Danger))
			}
		})
		if tip := strings.TrimSpace(tooltip); tip != "" {
			ui.Text(tip).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint))
		}
	})
}

func renderSettingsModelRow(p Palette, key string, n uischema.Node, modelID string, tags []string) {
	row := ui.Row().Key(key).Style(s.Width(s.Fill), s.Padding(theme.Space10, theme.Space16), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space12), s.Wrap(true))
	if tip := strings.TrimSpace(n.Tooltip); tip != "" {
		row.Tooltip(tip)
	}
	row.Children(func() {
		ui.Column().Style(s.Grow(1), s.Basis(180), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
			ui.Text(n.Key).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink), s.SingleLine(true), s.Ellipsis("…"))
			ui.Text(modelID).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint), s.SingleLine(true), s.Ellipsis("…"))
		})
		ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.Wrap(true), s.NoShrink(true)).Children(func() {
			for i, tag := range tags {
				display.Badge(p, display.BadgeSpec{Key: fmt.Sprintf("%s-t%d", key, i), Text: tag, Tone: display.BadgeNeutral, Outlined: true, FontSize: theme.FontMicro})
			}
		})
	})
}

func renderSettingsKVRow(p Palette, key string, n uischema.Node) {
	val, _ := n.StringValue()
	tip := strings.TrimSpace(n.Tooltip)
	if tip == "" {
		tip = val
	}
	row := ui.Row().Key(key).Style(s.Width(s.Fill), s.Padding(theme.Space10, theme.Space16), s.Align(s.Center), s.Gap(theme.Space12))
	if tip != "" {
		row.Tooltip(tip)
	}
	row.Children(func() {
		ui.Text(n.Key).Style(s.Width(132), s.NoShrink(true), s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint), s.SingleLine(true), s.Ellipsis("…"))
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Justify(s.End), s.Align(s.Center)).Children(func() {
			valAttrs := []s.Attr{s.FontSize(theme.FontCaption), s.TextColor(nodeTextColor(p, n.Tone, false)), s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0)}
			if n.Mono {
				valAttrs = append(valAttrs, s.Font("monospace"))
			}
			ui.Text(val).Style(valAttrs...)
		})
	})
}

func (st *State) renderSettingsToolbarButton(p Palette, key string, surf Surface, n uischema.Node) {
	disabled := surf.Document.Disabled || n.Disabled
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
	owner, gen, docID, rev, actID, reqGesture := surf.Owner, surf.Generation, surf.Document.ID, surf.Revision, n.ID, n.RequiresGesture
	action.Button(p, action.ButtonSpec{
		Key: key + "-tbtn-" + n.ID, Label: n.Label, Tooltip: tip,
		Tone: tone, Size: action.SizeSM, Disabled: disabled,
		OnClick: func() { _ = st.submitUIAction(owner, gen, docID, rev, actID, reqGesture) },
	})
}

func (st *State) buildSettingsSaveBar(p Palette, key string, surf Surface, btn uischema.Node, draft *draftState) {
	owner, gen, docID, rev, actID, reqGesture := surf.Owner, surf.Generation, surf.Document.ID, surf.Revision, btn.ID, btn.RequiresGesture
	tip := btn.Tooltip
	if tip == "" && btn.Href != "" {
		tip = btn.Href
	}
	submitSpec := action.ButtonSpec{
		Key: key + "-submit-" + btn.ID, Label: btn.Label, Tooltip: tip,
		Tone: action.ToneAccent, Size: action.SizeMD, Disabled: surf.Document.Disabled || btn.Disabled,
		OnClick: func() { _ = st.submitUIAction(owner, gen, docID, rev, actID, reqGesture) },
	}
	docNodes := surf.Document.Nodes
	docDisabled := surf.Document.Disabled

	ui.Show(func() bool { return draftIsDirty(docNodes, draft) }, func() {
		ui.Row().Key(key+"-save-dirty").Style(s.Width(s.Fill), s.Padding(theme.Space10, theme.Space16), s.Radius(p.RCard), s.Background(p.Float), s.BorderWidth(1), s.BorderColor(p.Accent.Alpha(0.35)), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space12), s.Wrap(true)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(p.Accent), s.NoShrink(true))
				ui.Text("有未保存的更改").Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
			})
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space8), s.NoShrink(true)).Children(func() {
				action.Button(p, action.ButtonSpec{Key: key + "-revert", Label: "还原", Tone: action.ToneGhost, Size: action.SizeMD, Disabled: docDisabled, OnClick: func() { resetDraftToDoc(docNodes, draft) }})
				action.Button(p, submitSpec)
			})
		})
	}, func() {
		ui.Row().Key(key+"-save-clean").Style(s.Width(s.Fill), s.Padding(theme.Space4, theme.Space2), s.Align(s.Center), s.Justify(s.End), s.Gap(theme.Space8)).Children(func() {
			action.Button(p, submitSpec)
		})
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
