// websearch_rows.go 渲染网页搜索源单选行、右侧状态与展开控制，以及内联渐进展开的 Vault 密钥编辑抽屉。
package searchindex

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/core/agent/runtime/websearch"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/theme"
)

const keySavedFeedbackDuration = 2 * time.Second

type providerRowState struct {
	selected   bool
	autoActive bool
	hasKey     bool
	expanded   bool
	showSaved  bool
}

func buildProviderRow(
	p theme.Palette,
	st *WebSearchState,
	host WebSearchHost,
	spec providerMeta,
	en, reduced bool,
	lbl Labels,
	ic Icons,
) {
	name := spec.displayName(en)
	rowHovered := ui.NewSignal(false)

	rowState := ui.NewMemo(func() providerRowState {
		_ = st.rev.Get()
		routing := resolveWebSearchRouting(st.View, en)
		hasKey := spec.NeedsKey && st.View.Keys[spec.KeyID]
		expanded := spec.NeedsKey && st.expandedSig.Get() == spec.KeyID
		showSaved := spec.NeedsKey && hasKey && st.savedKeySig.Get() == spec.KeyID
		return providerRowState{
			selected:   st.View.Provider == spec.ID,
			autoActive: routing.isAuto && !routing.isAmbiguous && routing.effectiveID == spec.ID,
			hasKey:     hasKey,
			expanded:   expanded,
			showSaved:  showSaved,
		}
	})

	selectedHoverBg := p.AccentDim.Alpha(theme.Lerp(0.24, 0.30, p.DarkMix))
	selectedBg := p.AccentDim.Alpha(theme.Lerp(0.14, 0.20, p.DarkMix))
	hoverBg := p.CardHover.Alpha(theme.Lerp(0.60, 0.48, p.DarkMix))

	ui.Column().Key("websearch-item-" + spec.ID).Style(s.Width(s.Fill)).Children(func() {
		row := ui.Row().Key("websearch-row-"+spec.ID).Style(
			s.Width(s.Fill), s.Wrap(true), s.Padding(theme.Space12, theme.Space16),
			s.GapX(theme.Space12), s.GapY(theme.Space8), s.Align(s.Center),
			s.Background(func() s.Color {
				sel, hov := rowState.Get().selected, rowHovered.Get()
				switch {
				case sel && hov:
					return selectedHoverBg
				case sel:
					return selectedBg
				case hov:
					return hoverBg
				default:
					return s.Transparent
				}
			}),
			theme.HoverAttr(p.Animating),
		).OnHover(func(in bool) {
			rowHovered.Set(in)
		})

		row.Children(func() {
			pick := ui.ButtonBase().Key("websearch-select-"+spec.ID).Style(
				s.Grow(1), s.Basis(220), s.MinWidth(0), s.MaxWidth(s.Percent(100)),
				s.Align(s.Center), s.Cursor(s.CursorPointer),
			).Label(name).OnClick(func() {
				prev := st.View.Provider
				if err := ToggleSearchProvider(st, host, spec.ID); err != nil {
					return
				}
				if st.View.Provider == spec.ID && spec.NeedsKey && !st.View.Keys[spec.KeyID] {
					st.setExpanded(spec.KeyID)
					st.setFocus("key-" + string(spec.KeyID))
				} else if prev == spec.ID && st.View.Provider == "" && spec.NeedsKey && st.ExpandedKey == spec.KeyID && strings.TrimSpace(st.DraftKeys[spec.KeyID]) == "" {
					st.setExpanded("")
					st.setFocus("")
				}
			})
			pick.Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
					type radioKey struct{ selected, autoActive bool }
					ui.DynamicOn(func() radioKey {
						rs := rowState.Get()
						return radioKey{selected: rs.selected, autoActive: rs.autoActive}
					}, func(rk radioKey) {
						buildRadioCircle(p, rk.selected, rk.autoActive, rowHovered, ic)
					})
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.GapX(theme.Space8), s.GapY(2), s.Wrap(true)).Children(func() {
							ui.Text(name).Style(s.FontSize(theme.FontBody), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(p.Ink))
							ui.Text(spec.costText(en)).Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint))
						})
						ui.Text(spec.descText(en)).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(p.InkMuted))
					})
				})
			})

			if spec.NeedsKey {
				ui.DynamicOn(rowState.Get, func(rs providerRowState) {
					buildKeyRowActions(p, st, spec, name, rs, lbl, ic)
				})
			} else if spec.KeylessMode == websearch.KeylessDefault {
				ui.Show(func() bool { return rowState.Get().autoActive }, func() {
					ui.Text(lbl.KeylessAutoHint).Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint), s.SingleLine(true), s.NoShrink(true))
				})
			}
		})

		if spec.NeedsKey {
			expandedMemo := ui.NewMemo(func() bool {
				return st.expandedSig.Get() == spec.KeyID
			})
			display.Collapse("websearch-key-collapse-"+spec.ID, expandedMemo, reduced, func() {
				buildKeyDrawer(p, st, host, spec, name, lbl, ic)
			})
		}
	})
}

func buildRadioCircle(p theme.Palette, selected, autoActive bool, hovered *ui.Signal[bool], ic Icons) {
	switch {
	case selected:
		ui.Box().Style(s.Width(18), s.Height(18), s.Radius(9), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Background(p.Accent)).Children(func() {
			ui.Icon(ic.CheckBold).Style(s.Width(10), s.Height(10), s.TextColor(p.OnAccent))
		})
	case autoActive:
		ui.Box().Style(s.Width(18), s.Height(18), s.Radius(9), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.BorderWidth(1.5), s.BorderColor(p.Accent.Alpha(0.65))).Children(func() {
			ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(p.Accent))
		})
	default:
		ui.Box().Style(
			s.Width(18), s.Height(18), s.Radius(9), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			s.BorderWidth(1.5),
			s.BorderColor(func() s.Color {
				if hovered.Get() {
					return p.InkFaint
				}
				return p.Line
			}),
		)
	}
}

func buildKeyRowActions(
	p theme.Palette,
	st *WebSearchState,
	spec providerMeta,
	name string,
	rs providerRowState,
	lbl Labels,
	ic Icons,
) {
	ui.Row().Key("websearch-acts-"+spec.ID).Style(s.Align(s.Center), s.Gap(theme.Space8), s.NoShrink(true)).Children(func() {
		switch {
		case rs.showSaved:
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4), s.NoShrink(true)).Children(func() {
				feedback.StatusDot(6, p.Ok, false)
				ui.Text(lbl.KeySavedStatus).Style(s.FontSize(theme.FontLabel), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(p.Ok), s.SingleLine(true))
			})
		case rs.hasKey:
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4), s.NoShrink(true)).Children(func() {
				feedback.StatusDot(6, p.Ok, false)
				ui.Text(lbl.KeyConfiguredStatus).Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkMuted), s.SingleLine(true))
			})
		case rs.selected:
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4), s.NoShrink(true)).Children(func() {
				feedback.StatusDot(6, p.Warning, false)
				ui.Text(lbl.KeyMissingStatus).Style(s.FontSize(theme.FontLabel), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(p.Warning), s.SingleLine(true))
			})
		}

		btnLabel := lbl.ConfigureKeyAction
		accessLabel := lbl.ConfigureKeyNamed(name)
		tone := action.ToneOutline
		icon := ic.ChevronDown
		if rs.hasKey {
			btnLabel = lbl.ManageKeyAction
			accessLabel = lbl.ManageKeyNamed(name)
			tone = action.ToneGhost
		}
		if rs.expanded {
			btnLabel = lbl.CollapseKeyAction
			tone = action.ToneSecondary
			icon = ic.ChevronUp
		}
		keyID := spec.KeyID
		action.Button(p, action.ButtonSpec{
			Key:      "websearch-key-toggle-" + spec.ID,
			Label:    btnLabel,
			Icon:     icon,
			IconSize: 11,
			Tone:     tone,
			Size:     action.SizeSM,
			OnClick: func() {
				if st.ExpandedKey == keyID {
					st.setExpanded("")
					if st.FocusField == "key-"+string(keyID) {
						st.setFocus("")
					}
				} else {
					st.setExpanded(keyID)
					st.setFocus("key-" + string(keyID))
				}
			},
		}).Label(accessLabel).Expanded(rs.expanded)
	})
}

func buildKeyDrawer(
	p theme.Palette,
	st *WebSearchState,
	host WebSearchHost,
	spec providerMeta,
	name string,
	lbl Labels,
	ic Icons,
) {
	c := ui.Current()
	keyID := spec.KeyID
	focusVal := "key-" + string(keyID)
	handle := st.KeyHandles[keyID]
	draftSig := st.draftSigs[keyID]
	showPlainSig := st.showPlainSigs[keyID]
	hasKeyMemo := ui.NewMemo(func() bool {
		_ = st.rev.Get()
		return st.View.Keys[keyID]
	})

	winSize := c.Size()
	narrow := func() bool {
		w := winSize.Get().Width
		return w > 0 && w < 560
	}
	drawerBg := p.Elevated.Alpha(theme.Lerp(0.36, 0.32, p.DarkMix))

	saveKey := func() {
		st.DraftKeys[keyID] = draftSig.Peek()
		if err := SaveProviderKey(st, host, keyID); err == nil {
			st.markKeySaved(c, keyID)
		}
	}

	inputFocused := ui.NewSignal(false)
	boxHovered := ui.NewSignal(false)

	ui.Column().Key("websearch-keybar-"+spec.ID).Style(
		s.Width(s.Fill),
		s.Padding(theme.Space12, theme.Space16, theme.Space12, 46),
		s.When(narrow, s.Padding(theme.Space12, theme.Space16, theme.Space12, theme.Space16)),
		s.Gap(theme.Space8), s.Background(drawerBg),
		s.BorderColor(p.LineSoft), s.BorderWidth(1, 0, 0, 0),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
			box := ui.Row().Key("websearch-keybox-"+spec.ID).Style(
				s.Grow(1), s.Basis(200), s.MinWidth(0), s.MaxWidth(s.Percent(100)),
				s.Height(theme.HeightDefault), s.Padding(0, theme.Space10), s.Gap(theme.Space6),
				s.Radius(p.RBtn), s.Background(p.Input), s.Align(s.Center),
				s.BorderWidth(1),
				s.BorderColor(func() s.Color {
					return fieldBorder(p, inputFocused.Get(), boxHovered.Get())
				}),
				theme.HoverWithAttr(motion.FieldFocusSpec(), p.Animating),
			).OnHover(func(in bool) {
				boxHovered.Set(in)
			})
			box.Children(func() {
				in := ui.TextInputBase(draftSig).
					Placeholder(func() string {
						if hasKeyMemo.Get() {
							return lbl.MaskedKeyPlaceholder
						}
						return lbl.EmptyKeyPlaceholder
					}).
					Password(func() bool { return !showPlainSig.Get() }).
					OnChange(func() {
						st.DraftKeys[keyID] = draftSig.Peek()
						if st.ActionError != "" {
							st.ActionError = ""
							st.bumpRev()
						}
					}).
					OnTextKey(func(k ui.TextKey) bool {
						if k.Mods == 0 && k.Key == ui.KeyEscape {
							st.setFocus("")
							return true
						}
						if k.Mods == 0 && k.Key == ui.KeyEnter {
							saveKey()
							return true
						}
						return false
					})
				in.Key("websearch-keyin-"+spec.ID).
					Ref(handle).
					FocusBind(st.focusSig, focusVal).
					OnFocus(func(on bool) { inputFocused.Set(on) }).
					Label(name+" API Key").
					Style(s.PlaceholderColor(p.InkFaint), s.Font("monospace"), s.FontSize(theme.FontSmall), s.TextColor(p.Ink), s.Grow(1), s.MinWidth(0)).
					ContextMenu(func(menu *ui.Menu) { menu.EditItems() })

				ui.Show(func() bool { return draftSig.Get() != "" }, func() {
					ui.DynamicOn(showPlainSig.Get, func(plain bool) {
						eyeIcon := ic.Eye
						eyeLabel := lbl.ShowKeyLabel(name)
						if plain {
							eyeIcon = ic.EyeOff
							eyeLabel = lbl.HideKeyLabel(name)
						}
						action.IconButton(p, action.IconSpec{
							Key:      "websearch-eye-" + spec.ID,
							Icon:     eyeIcon,
							Label:    eyeLabel,
							Size:     22,
							IconSize: 13,
							Tone:     action.IconToneActiveAccent,
							Active:   plain,
							OnClick: func() {
								st.setShowPlain(keyID, !plain)
							},
						})
					})
				})
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.NoShrink(true)).Children(func() {
				ui.DynamicOn(func() bool {
					return strings.TrimSpace(draftSig.Get()) == ""
				}, func(disabled bool) {
					action.Button(p, action.ButtonSpec{
						Key:      "websearch-save-" + spec.ID,
						Label:    lbl.SaveKeyAction,
						Tone:     action.TonePrimary,
						Size:     action.SizeLG,
						Disabled: disabled,
						OnClick:  saveKey,
					}).Label(lbl.SaveKeyNamed(name))
				})

				ui.Show(hasKeyMemo, func() {
					action.Button(p, action.ButtonSpec{
						Key:   "websearch-clear-" + spec.ID,
						Label: lbl.ClearKeyAction,
						Tone:  action.ToneDangerOutline,
						Size:  action.SizeLG,
						OnClick: func() {
							st.setConfirmClear(keyID)
						},
					}).Label(lbl.ClearKeyNamed(name))
				})
			})
		})

		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.GapX(theme.Space8), s.GapY(theme.Space4)).Children(func() {
			ui.Row().Style(s.Grow(1), s.Basis(180), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
				ui.Icon(ic.Lock).Style(s.Width(12), s.Height(12), s.TextColor(p.InkFaint), s.NoShrink(true))
				ui.Text(func() string {
					if hasKeyMemo.Get() {
						return lbl.VaultSavedHint
					}
					return lbl.VaultHint
				}).Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint), s.Grow(1), s.MinWidth(0))
			})
			if signup := websearch.SignupURLs[keyID]; signup != "" && host.OnOpenURL != nil {
				action.Button(p, action.ButtonSpec{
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
