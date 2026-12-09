// offer_card.go 实现对齐 Electron ApprovalFrame + OfferCard 的磨砂浮层询问卡与同款 ModelControls 控件。
package spawnsession

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/spawnsession"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildOfferCard 渲染输入框上方毛玻璃阴影询问卡（可折叠顶栏、倒计时、+N 排队计数、左侧「以后不再问」、右侧同款模型/档位 + 32px「开新会话」）。
func (p *Plugin) buildOfferCard(m locales.Messages, paneID string, offer domain.PendingOffer, readExtra func() int) {
	r := theme.Reader()
	c := currentUIContext()
	readM := readLocalesForUI(c, m)
	readTxt := readStringsForUI(c, m)
	palRed := theme.ReducedOf(r)
	readReduced := func() bool {
		if theme.IsBound() {
			return palRed()
		}
		return palRed() || (p.app != nil && p.app.ReduceMotion())
	}
	appReduced := !theme.IsBound() && p.app != nil && p.app.ReduceMotion()
	draft := p.ensureOfferDraft(offer)
	revSig := p.mountUISignal()

	panePfx := ""
	if pid := strings.TrimSpace(paneID); pid != "" {
		panePfx = pid + "-"
	}
	barKey := "spawn-offer-bar-" + panePfx + offer.ID
	collapsedSig := ui.NewSignal(p.collapsedOfferID == offer.ID)
	expirySig := mountOfferExpirySignal(readM, offer.ExpiresAt)
	inkCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	faintCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })

	ui.Show(func() bool {
		_ = revSig.Get()
		if !p.enabled.Load() {
			return false
		}
		_, ok := p.svc.PendingOfferByID(offer.ID)
		return ok
	}, func() {
		card := ui.Column().Key(barKey).Style(
			s.Width(s.Fill), s.BorderWidth(1), s.Overflow(s.Clip),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				d := cur.DarkMix
				return s.Of(
					s.Radius(cur.RCard), s.BorderColor(cur.Line),
					s.Shadow(
						s.BoxShadow{Y: 8, Blur: 24, Spread: -6, Color: s.RGBA(0, 0, 0, kit.LerpFloat32(0.14, 0.50, d))},
						s.BoxShadow{Y: 1, Blur: 6, Spread: -2, Color: s.RGBA(0, 0, 0, kit.LerpFloat32(0.08, 0.38, d))},
					),
				)
			}),
		).Role(ui.RoleDialog).Label(func() string { return readTxt().offerHeadline })
		theme.ApplyMotion(card, anim.FloatCardTransition(ui.Untrack(readReduced)))
		theme.RepaintOn(card, r)
		card.Draw(func(painter *ui.Painter, rect ui.Rect) {
			cur := r.Peek()
			d := cur.DarkMix
			kit.DrawFrostedSurface(painter, rect, 12, cur.Float.Alpha(0.92), cur.Float.Alpha(0.96), cur.RCard)
			if topGlow := 0.45 * (1 - d); topGlow > 0.005 {
				painter.Fill(ui.Rect{X: rect.X + 1, Y: rect.Y + 1, W: max(0, rect.W-2), H: 1}, s.RGBA(255, 255, 255, topGlow), 0)
			}
		})

		card.Children(func() {
			hdr := ui.ButtonBase().Key(barKey+"-head").Group().Style(
				s.Width(s.Fill), s.Padding(10, 16), s.Align(s.Center), s.Cursor(s.CursorPointer),
			).Label(func() string {
				txt := readTxt()
				if collapsedSig.Get() {
					return txt.offerExpandTip
				}
				return txt.offerCollapseTip
			}).Expanded(func() bool { return !collapsedSig.Get() })

			hdr.Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Icon(icons.SquarePen).Style(s.Width(15), s.Height(15), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })), s.NoShrink(true))
					ui.Text(func() string { return readTxt().offerHeadline }).Style(
						s.FontSize(14), s.FontWeight(theme.WeightMedium), s.TextColor(inkCol),
						s.MaxLines(2), s.Grow(1), s.MinWidth(0),
					)
					ui.Show(func() bool { return expirySig != nil && expirySig.Get() != "" }, func() {
						ui.Text(func() string { return expirySig.Get() }).Style(
							s.FontSize(12), s.TextColor(faintCol), s.FontFeatures("tnum"),
							s.SingleLine(true), s.NoShrink(true),
						)
					})
					ui.Show(func() bool { return readExtra != nil && readExtra() > 0 }, func() {
						ui.Text(func() string { return fmt.Sprintf("+%d", readExtra()) }).Style(
							s.FontSize(12), s.TextColor(faintCol), s.FontFeatures("tnum"),
							s.SingleLine(true), s.NoShrink(true),
						)
					})
					ui.Box().Style(
						s.Width(26), s.Height(26), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
					).Children(func() {
						anim.RotatingChevron(func() bool { return !collapsedSig.Get() }, 15, faintCol, 0, appReduced).Style(
							theme.StyleOf(r, func(cur theme.Palette) s.Attr {
								return s.Of(s.GroupHover(s.TextColor(cur.Ink)), s.GroupFocusWithin(s.TextColor(cur.Ink)))
							}),
							theme.HoverOf(r),
						)
					})
				})
			})
			hdr.OnClick(func() {
				if p.collapsedOfferID == offer.ID {
					p.collapsedOfferID = ""
					collapsedSig.Set(false)
				} else {
					p.collapsedOfferID = offer.ID
					collapsedSig.Set(true)
				}
			})

			display.CollapseDynamic(barKey+"-collapse", func() bool { return !collapsedSig.Get() }, readReduced, func() {
				if t := strings.TrimSpace(offer.Title); t != "" {
					ui.Box().Style(s.Width(s.Fill), s.Padding(8, 16)).Children(func() {
						ui.Text(t).Style(s.FontSize(14), s.LineHeight(1.5), s.TextColor(inkCol))
					})
				}

				ui.Row().Style(
					s.Width(s.Fill), s.Padding(4, 16, 12, 16), s.Align(s.Center), s.Gap(6), s.Wrap(true),
				).Children(func() {
					buildSpawnActionBtn(r, spawnBtnSpec{
						key:       barKey + "-never",
						labelFn:   func() string { return readTxt().offerNeverAskBtn },
						tooltipFn: func() string { return readTxt().offerNeverTip },
						icon:      icons.BellOff,
						iconSize:  14,
						height:    32,
						onClick: func() {
							p.svc.ResolveOffer(offer.ID, domain.OfferDecision{Action: domain.OfferNeverAsk})
						},
					})
					ui.Spacer()
					buildSpawnActionBtn(r, spawnBtnSpec{
						key:      barKey + "-stay",
						labelFn:  func() string { return readTxt().offerStayHereBtn },
						icon:     icons.MessageCircle,
						iconSize: 14,
						height:   32,
						onClick: func() {
							p.svc.ResolveOffer(offer.ID, domain.OfferDecision{Action: domain.OfferDecline})
						},
					})
					ui.Row().Style(s.Margin(0, 0, 0, 6), s.MinWidth(0), s.Align(s.Center), s.Gap(4)).Children(func() {
						p.buildCompactModelControls(r, m, readTxt, barKey, draft, appReduced, true)
						buildSpawnActionBtn(r, spawnBtnSpec{
							key:       barKey + "-open",
							labelFn:   func() string { return readTxt().offerOpenNewBtn },
							tooltipFn: func() string { return readTxt().offerNewTip },
							icon:      icons.SquarePen,
							iconSize:  14,
							height:    32,
							primary:   true,
							onClick: func() {
								p.svc.ResolveOffer(offer.ID, domain.OfferDecision{
									Action:         domain.OfferAccept,
									Model:          draft.modelID,
									ThinkingEffort: draft.thinkingEffort,
								})
							},
						})
					})
				})
			})
		})
	})
}

// buildCompactModelControls 渲染对齐 Electron ui.ModelControls（ModelTrigger + EffortTrigger）的模型与思考档位触发控件：
// 28px 高、厂商图标 + 正文字色模型名 + 14px 箭头，以及 Brain 15px 图标 + 思考档位名 + 14px 箭头。
func (p *Plugin) buildCompactModelControls(r ui.Reader[theme.Palette], _ locales.Messages, readTxt func() uiStrings, keyPrefix string, draft *cardDraftState, appReduced, preferTop bool) {
	draftRev := draft.ensureRev()
	resolveSelection := func(txt uiStrings) (shownModelID, modelName, shownEffort string, brand kit.ModelBrand, hasMdl bool, thinkOpts []kit.ThinkingOption) {
		defaultModel, defaultEffort := p.defaultModelAndEffort()
		shownModelID = draft.modelID
		if shownModelID == "" {
			shownModelID = defaultModel
		}
		var mdlInfo state.ComposerModel
		mdlInfo, hasMdl = p.resolveComposerModelInfo(shownModelID)
		thinkOpts = kit.ThinkingOptions
		if hasMdl {
			thinkOpts = kit.ThinkingOptionsForModel(mdlInfo.SupportsThinking, mdlInfo.ThinkingOptions)
		}
		shownEffort = draft.thinkingEffort
		if shownEffort == "" {
			shownEffort = defaultEffort
		}
		if effIdx := kit.ThinkingOptionIndex(llm.ThinkingEffort(shownEffort), thinkOpts); effIdx >= 0 && effIdx < len(thinkOpts) {
			shownEffort = string(thinkOpts[effIdx].Value)
		}
		modelName = p.modelDisplayName(shownModelID, txt)
		brand = kit.BrandOfModel(mdlInfo.ModelID, mdlInfo.Name)
		return
	}

	modelDisabledFn := func() bool {
		_ = draftRev.Get()
		return draft.starting || (p.app != nil && len(p.app.Models) == 0)
	}
	mdlOpenSig := draft.mp.OpenSignal()
	inkCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	mutedCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })

	mdlBtn := ui.ButtonBase().Key(keyPrefix+"-model-sel").Style(
		s.Height(28), s.Padding(0, 6, 0, 8),
		s.Align(s.Center), s.Shrink(1), s.MinWidth(0), s.Overflow(s.Clip),
		s.Background(s.Transparent),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RBtn),
				s.When(func() bool { return !modelDisabledFn() },
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(cur.CardHover)),
					s.Focused(s.Background(cur.CardHover)),
				),
				s.When(func() bool { return !modelDisabledFn() && mdlOpenSig.Get() }, s.Background(cur.CardHover)),
			)
		}),
		theme.HoverOf(r),
	).Label(func() string { return readTxt().cardModelLabel }).Tooltip(func() string {
		_ = draftRev.Get()
		_, name, _, _, _, _ := resolveSelection(readTxt())
		return name
	}).Disabled(modelDisabledFn).Ref(&draft.mp.Anchor)

	mdlBtn.Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(4), s.MinWidth(0), s.Shrink(1)).Children(func() {
			ui.DynamicOn(func() kit.ModelBrand {
				_ = draftRev.Get()
				_, _, _, brand, hasMdl, _ := resolveSelection(ui.Untrack(readTxt))
				if !hasMdl {
					return ""
				}
				return brand
			}, func(brand kit.ModelBrand) {
				if brand != "" {
					kit.BuildModelBrandIcon(brand, 13)
				}
			})
			ui.Text(func() string {
				_ = draftRev.Get()
				_, modelName, _, _, _, _ := resolveSelection(readTxt())
				return modelName
			}).Style(
				s.FontSize(13.5), s.TextColor(inkCol),
				s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
			)
			ui.Icon(icons.ChevronDown).Style(s.Width(14), s.Height(14), s.TextColor(mutedCol), s.NoShrink(true))
		})
	})
	mdlBtn.OnClick(func() {
		if draft.starting || (p.app != nil && len(p.app.Models) == 0) {
			return
		}
		draft.effortPicker = false
		draft.mp.Toggle()
		draft.bump()
	})

	effDisabledFn := func() bool {
		_ = draftRev.Get()
		return draft.starting
	}
	effBtn := ui.ButtonBase().Key(keyPrefix+"-effort-sel").Style(
		s.Height(28), s.Padding(0, 6),
		s.Align(s.Center), s.NoShrink(true), s.Background(s.Transparent),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RBtn),
				s.When(func() bool { return !effDisabledFn() },
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(cur.CardHover)),
					s.Focused(s.Background(cur.CardHover)),
				),
				s.When(func() bool {
					_ = draftRev.Get()
					return !draft.starting && draft.effortPicker
				}, s.Background(cur.CardHover)),
			)
		}),
		theme.HoverOf(r),
	).Label(func() string { return readTxt().cardEffortLabel }).Tooltip(func() string {
		_ = draftRev.Get()
		txt := readTxt()
		_, _, eff, _, _, _ := resolveSelection(txt)
		return txt.cardEffortLabel + ": " + txt.effortLabel(eff)
	}).Disabled(effDisabledFn).Ref(&draft.effortAnchor)

	effBtn.Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
			ui.Icon(icons.Brain).Style(s.Width(15), s.Height(15), s.TextColor(inkCol), s.NoShrink(true))
			ui.Text(func() string {
				_ = draftRev.Get()
				txt := readTxt()
				_, _, eff, _, _, _ := resolveSelection(txt)
				return txt.effortLabel(eff)
			}).Style(s.FontSize(13.5), s.TextColor(inkCol), s.SingleLine(true))
			ui.Icon(icons.ChevronDown).Style(s.Width(14), s.Height(14), s.TextColor(mutedCol), s.NoShrink(true))
		})
	})
	effBtn.OnClick(func() {
		if draft.starting {
			return
		}
		draft.effortPicker = !draft.effortPicker
		draft.mp.Close()
		draft.bump()
	})

	popPlace, ovPlace := kit.PopoverBottom, overlay.PlacementBottom
	if preferTop {
		popPlace, ovPlace = kit.PopoverTop, overlay.PlacementTop
	}

	modelpicker.BuildPopover(&draft.mp, modelpicker.Spec{
		Key:           keyPrefix + "-model-pop",
		LabelFunc:     func() string { return readTxt().cardModelLabel },
		PlainRowLabel: true,
		SelectedFunc: func() string {
			_ = draftRev.Get()
			id, _, _, _, _, _ := resolveSelection(ui.Untrack(readTxt))
			return id
		},
		OptionsFunc: p.spawnModelPickerOptions,
		Placement:   popPlace,
		Align:       kit.PopoverAlignStart,
		Reduced:     appReduced,
		OnSelect: func(chosenID string) {
			draft.modelID = strings.TrimSpace(chosenID)
			draft.bump()
		},
	})

	ui.Show(func() bool {
		_ = draftRev.Get()
		return draft.effortPicker
	}, func() {
		txt := ui.Untrack(readTxt)
		_, _, shownEffort, _, _, thinkOpts := resolveSelection(txt)
		overlay.Popover(overlay.PopoverSpec{
			Key:       keyPrefix + "-effort-pop",
			Anchor:    draft.effortAnchor,
			Placement: ovPlace,
			Width:     136,
			MaxHeight: 200,
			OnClose: func() {
				draft.effortPicker = false
				draft.bump()
			},
			Body: func(_ ui.Element) {
				for _, opt := range thinkOpts {
					eVal := string(opt.Value)
					overlay.MenuItem(overlay.MenuItemSpec{
						Key:      keyPrefix + "-e-" + eVal,
						Title:    txt.effortLabel(eVal),
						Selected: strings.EqualFold(shownEffort, eVal),
						OnClick: func() {
							draft.thinkingEffort = eVal
							draft.effortPicker = false
							draft.bump()
						},
					})
				}
			},
		})
	})
}
