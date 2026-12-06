// websearch_rows.go 渲染网页搜索源单选行、右侧状态与展开控制，以及内联渐进展开的 Vault 密钥编辑抽屉。
package searchindex

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/core/agent/runtime/websearch"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/theme"
)

const keySavedFeedbackDuration = 2 * time.Second

func buildProviderRow(
	c *ui.Context,
	p theme.Palette,
	st *WebSearchState,
	host WebSearchHost,
	spec providerMeta,
	routing webSearchRouting,
	en, reduced bool,
	lbl Labels,
	ic Icons,
) {
	selected := st.View.Provider == spec.ID
	autoActive := routing.isAuto && !routing.isAmbiguous && routing.effectiveID == spec.ID
	hasKey := spec.NeedsKey && st.View.Keys[spec.KeyID]
	expanded := spec.NeedsKey && st.ExpandedKey == spec.KeyID
	name := spec.displayName(en)

	showSaved := false
	if spec.NeedsKey && hasKey && st.LastSavedKey == spec.KeyID && !st.LastSavedAt.IsZero() {
		remaining := keySavedFeedbackDuration - c.Now().Sub(st.LastSavedAt)
		if remaining > 0 {
			showSaved = true
			c.After(remaining)
		}
	}

	ui.Column(c.Key("websearch-item-" + spec.ID)).FillWidth().Children(func() {
		row := ui.Row(c.Key("websearch-row-"+spec.ID)).FillWidth().Wrap().
			Padding(theme.Space12, theme.Space16).GapX(theme.Space12).GapY(theme.Space8).AlignItems(ui.Center)
		hovered := row.Hovered()
		bg := ui.Transparent
		switch {
		case selected && hovered:
			bg = p.AccentDim.Alpha(theme.Lerp(0.24, 0.30, p.DarkMix))
		case selected:
			bg = p.AccentDim.Alpha(theme.Lerp(0.14, 0.20, p.DarkMix))
		case hovered:
			bg = p.CardHover.Alpha(theme.Lerp(0.60, 0.48, p.DarkMix))
		}
		p.Hover(row.Background(bg))

		row.Children(func() {
			pick := ui.ButtonBase(c.Key("websearch-select-" + spec.ID)).Grow(1).Basis(220).MinWidth(0).MaxWidthPercent(100).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(name)
			pick.OnClick(func() {
				prev := st.View.Provider
				if err := ToggleSearchProvider(st, host, spec.ID); err != nil {
					return
				}
				if st.View.Provider == spec.ID && spec.NeedsKey && !st.View.Keys[spec.KeyID] {
					st.ExpandedKey = spec.KeyID
					st.FocusField = "key-" + string(spec.KeyID)
				} else if prev == spec.ID && st.View.Provider == "" && spec.NeedsKey && st.ExpandedKey == spec.KeyID && strings.TrimSpace(st.DraftKeys[spec.KeyID]) == "" {
					st.ExpandedKey = ""
					st.FocusField = ""
				}
			})
			pick.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space12).Children(func() {
					buildRadioCircle(c, p, selected, autoActive, hovered, ic)
					ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).GapX(theme.Space8).GapY(2).Wrap().Children(func() {
							ui.Text(c, name).FontSize(theme.FontBody).FontWeight(theme.WeightMedium).TextColor(p.Ink)
							ui.Text(c, spec.costText(en)).FontSize(theme.FontLabel).TextColor(p.InkFaint)
						})
						ui.Text(c, spec.descText(en)).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
					})
				})
			})

			if spec.NeedsKey {
				buildKeyRowActions(c, p, st, spec, name, hasKey, selected, expanded, showSaved, lbl, ic)
			} else if autoActive && spec.KeylessMode == websearch.KeylessDefault {
				ui.Text(c, lbl.KeylessAutoHint).FontSize(theme.FontLabel).TextColor(p.InkFaint).SingleLine().Shrink(0)
			}
		})

		if spec.NeedsKey {
			display.Collapse(c, "websearch-key-collapse-"+spec.ID, expanded, reduced, func() {
				buildKeyDrawer(c, p, st, host, spec, name, hasKey, lbl, ic)
			})
		}
	})
}

func buildRadioCircle(c *ui.Context, p theme.Palette, selected, autoActive, hovered bool, ic Icons) {
	circle := ui.Box(c).Size(18, 18).Radius(9).Center().Shrink(0)
	switch {
	case selected:
		circle.Background(p.Accent).Children(func() {
			ui.Icon(c, ic.CheckBold).Size(10, 10).TextColor(p.OnAccent)
		})
	case autoActive:
		circle.Border(1.5, p.Accent.Alpha(0.65)).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(p.Accent)
		})
	default:
		borderCol := p.Line
		if hovered {
			borderCol = p.InkFaint
		}
		circle.Border(1.5, borderCol)
	}
}

func buildKeyRowActions(
	c *ui.Context,
	p theme.Palette,
	st *WebSearchState,
	spec providerMeta,
	name string,
	hasKey, selected, expanded, showSaved bool,
	lbl Labels,
	ic Icons,
) {
	ui.Row(c.Key("websearch-acts-" + spec.ID)).AlignItems(ui.Center).Gap(theme.Space8).Shrink(0).Children(func() {
		switch {
		case showSaved:
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space4).Shrink(0).Children(func() {
				feedback.StatusDot(c, 6, p.Ok, false)
				ui.Text(c, lbl.KeySavedStatus).FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).TextColor(p.Ok).SingleLine()
			})
		case hasKey:
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space4).Shrink(0).Children(func() {
				feedback.StatusDot(c, 6, p.Ok, false)
				ui.Text(c, lbl.KeyConfiguredStatus).FontSize(theme.FontLabel).TextColor(p.InkMuted).SingleLine()
			})
		case selected:
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space4).Shrink(0).Children(func() {
				feedback.StatusDot(c, 6, p.Warning, false)
				ui.Text(c, lbl.KeyMissingStatus).FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).TextColor(p.Warning).SingleLine()
			})
		}

		btnLabel := lbl.ConfigureKeyAction
		accessLabel := lbl.ConfigureKeyNamed(name)
		tone := action.ToneOutline
		icon := ic.ChevronDown
		if hasKey {
			btnLabel = lbl.ManageKeyAction
			accessLabel = lbl.ManageKeyNamed(name)
			tone = action.ToneGhost
		}
		if expanded {
			btnLabel = lbl.CollapseKeyAction
			tone = action.ToneSecondary
			icon = ic.ChevronUp
		}
		keyID := spec.KeyID
		action.Button(c, p, action.ButtonSpec{
			Key:      "websearch-key-toggle-" + spec.ID,
			Label:    btnLabel,
			Icon:     icon,
			IconSize: 11,
			Tone:     tone,
			Size:     action.SizeSM,
			OnClick: func() {
				if st.ExpandedKey == keyID {
					st.ExpandedKey = ""
					if st.FocusField == "key-"+string(keyID) {
						st.FocusField = ""
					}
				} else {
					st.ExpandedKey = keyID
					st.FocusField = "key-" + string(keyID)
				}
			},
		}).Label(accessLabel).Expanded(expanded)
	})
}

func buildKeyDrawer(
	c *ui.Context,
	p theme.Palette,
	st *WebSearchState,
	host WebSearchHost,
	spec providerMeta,
	name string,
	hasKey bool,
	lbl Labels,
	ic Icons,
) {
	keyID := spec.KeyID
	focusVal := "key-" + string(keyID)
	handle := st.KeyHandles[keyID]
	draft := st.DraftKeys[keyID]

	winW, _ := c.Size()
	padLeft := float32(46)
	if winW > 0 && winW < 560 {
		padLeft = theme.Space16
	}
	drawerBg := p.Elevated.Alpha(theme.Lerp(0.36, 0.32, p.DarkMix))

	saveKey := func() {
		if err := SaveProviderKey(st, host, keyID); err == nil {
			st.LastSavedKey = keyID
			st.LastSavedAt = c.Now()
		}
	}

	ui.Column(c.Key("websearch-keybar-"+spec.ID)).FillWidth().
		Padding(theme.Space12, theme.Space16, theme.Space12, padLeft).Gap(theme.Space8).
		Background(drawerBg).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			box := ui.Row(c.Key("websearch-keybox-"+spec.ID)).Grow(1).Basis(200).MinWidth(0).MaxWidthPercent(100).
				Height(theme.HeightDefault).Padding(0, theme.Space10).Gap(theme.Space6).
				Radius(p.RBtn).Background(p.Input).AlignItems(ui.Center)
			focused := handle.Focused(c)
			p.HoverWith(box.Border(1, fieldBorder(p, focused, box.Hovered())), motion.FieldFocus())
			box.Children(func() {
				ph := lbl.EmptyKeyPlaceholder
				if hasKey {
					ph = lbl.MaskedKeyPlaceholder
				}
				in := ui.TextInputBase(c.Key("websearch-keyin-"+spec.ID), &draft).
					Bind(handle).
					FocusBind(&st.FocusField, focusVal).
					Label(name + " API Key").
					Placeholder(ph).PlaceholderColor(p.InkFaint).
					Font("monospace").FontSize(theme.FontSmall).TextColor(p.Ink).Grow(1).MinWidth(0).
					ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
				if !st.ShowPlain[keyID] {
					in.Password()
				}
				in.OnTextKey(func(k ui.TextKey) bool {
					if k.Mods == 0 && k.Key == ui.KeyEscape {
						st.FocusField = ""
						return true
					}
					if k.Mods == 0 && k.Key == ui.KeyEnter {
						st.DraftKeys[keyID] = draft
						saveKey()
						return true
					}
					return false
				})
				if in.Changed() {
					st.DraftKeys[keyID] = draft
					st.ActionError = ""
				}
				if draft != "" {
					eyeIcon := ic.Eye
					eyeLabel := lbl.ShowKeyLabel(name)
					if st.ShowPlain[keyID] {
						eyeIcon = ic.EyeOff
						eyeLabel = lbl.HideKeyLabel(name)
					}
					action.IconButton(c, p, action.IconSpec{
						Key:      "websearch-eye-" + spec.ID,
						Icon:     eyeIcon,
						Label:    eyeLabel,
						Size:     22,
						IconSize: 13,
						Tone:     action.IconToneActiveAccent,
						Active:   st.ShowPlain[keyID],
						OnClick: func() {
							st.ShowPlain[keyID] = !st.ShowPlain[keyID]
						},
					})
				}
			})

			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Shrink(0).Children(func() {
				action.Button(c, p, action.ButtonSpec{
					Key:      "websearch-save-" + spec.ID,
					Label:    lbl.SaveKeyAction,
					Tone:     action.TonePrimary,
					Size:     action.SizeLG,
					Disabled: strings.TrimSpace(st.DraftKeys[keyID]) == "",
					OnClick:  saveKey,
				}).Label(lbl.SaveKeyNamed(name))

				if hasKey {
					action.Button(c, p, action.ButtonSpec{
						Key:   "websearch-clear-" + spec.ID,
						Label: lbl.ClearKeyAction,
						Tone:  action.ToneDangerOutline,
						Size:  action.SizeLG,
						OnClick: func() {
							st.ConfirmClearKey = keyID
						},
					}).Label(lbl.ClearKeyNamed(name))
				}
			})
		})

		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).GapX(theme.Space8).GapY(theme.Space4).Children(func() {
			hint := lbl.VaultHint
			if hasKey {
				hint = lbl.VaultSavedHint
			}
			ui.Row(c).Grow(1).Basis(180).MinWidth(0).MaxWidthPercent(100).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				ui.Icon(c, ic.Lock).Size(12, 12).TextColor(p.InkFaint).Shrink(0)
				ui.Text(c, hint).FontSize(theme.FontLabel).TextColor(p.InkFaint).Grow(1).MinWidth(0)
			})
			if signup := websearch.SignupURLs[keyID]; signup != "" && host.OnOpenURL != nil {
				action.Button(c, p, action.ButtonSpec{
					Key:   "websearch-signup-" + spec.ID,
					Label: lbl.GetKeyAction,
					Icon:  ic.ExternalLink,
					Tone:  action.ToneGhost,
					Size:  action.SizeXS,
					OnClick: func() {
						host.OnOpenURL(signup)
					},
				})
			}
		})
	})
}
