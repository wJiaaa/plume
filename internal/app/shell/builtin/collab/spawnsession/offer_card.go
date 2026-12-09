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
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildOfferCard 渲染输入框上方毛玻璃阴影询问卡（可折叠顶栏、倒计时、+N 排队计数、左侧「以后不再问」、右侧同款模型/档位 + 32px「开新会话」）。
// 当 hostManagedMotion 为 true（由宿主 FloatCardPresence 统一托管入退场生命周期）时，避免内部抢先卸载触发 flagExiting 导致父槽坍塌下坠。
func (p *Plugin) buildOfferCard(pal theme.Palette, m locales.Messages, paneID string, offer domain.PendingOffer, readExtra func() int, hostManagedMotion bool) {
	txt := stringsFor(m)
	draft := p.ensureOfferDraft(offer)
	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion())
	revSig := p.mountUISignal()

	panePfx := ""
	if pid := strings.TrimSpace(paneID); pid != "" {
		panePfx = pid + "-"
	}
	barKey := "spawn-offer-bar-" + panePfx + offer.ID
	collapsedSig := ui.NewSignal(p.collapsedOfferID == offer.ID)
	expirySig := mountOfferExpirySignal(m, offer.ExpiresAt)

	renderCard := func() {
		d := pal.DarkMix
		card := ui.Column().Key(barKey).Style(
			s.Width(s.Fill), s.Radius(pal.RCard),
			s.BorderWidth(1), s.BorderColor(pal.Line), s.Overflow(s.Clip),
			s.Shadow(
				s.BoxShadow{Y: 8, Blur: 24, Spread: -6, Color: s.RGBA(0, 0, 0, kit.LerpFloat32(0.14, 0.50, d))},
				s.BoxShadow{Y: 1, Blur: 6, Spread: -2, Color: s.RGBA(0, 0, 0, kit.LerpFloat32(0.08, 0.38, d))},
			),
		).Role(ui.RoleDialog).Label(txt.offerHeadline)
		if !hostManagedMotion {
			pal.Motion(card, anim.FloatCardTransition(reduced))
		}
		glassTint := pal.Float.Alpha(0.92)
		card.Draw(func(painter *ui.Painter, r ui.Rect) {
			kit.DrawFrostedSurface(painter, r, 12, glassTint, pal.Float.Alpha(0.96), pal.RCard)
			if topGlow := 0.45 * (1 - d); topGlow > 0.005 {
				painter.Fill(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: max(0, r.W-2), H: 1}, s.RGBA(255, 255, 255, topGlow), 0)
			}
		})

		card.Children(func() {
			hdr := ui.ButtonBase().Key(barKey+"-head").Group().Style(
				s.Width(s.Fill), s.Padding(10, 16), s.Align(s.Center), s.Cursor(s.CursorPointer),
			).Label(func() string {
				if collapsedSig.Get() {
					return txt.offerExpandTip
				}
				return txt.offerCollapseTip
			}).Expanded(func() bool { return !collapsedSig.Get() })

			hdr.Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Icon(icons.SquarePen).Style(s.Width(15), s.Height(15), s.TextColor(pal.Accent), s.NoShrink(true))
					ui.Text(txt.offerHeadline).Style(
						s.FontSize(14), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink),
						s.MaxLines(2), s.Grow(1), s.MinWidth(0),
					)
					ui.Show(func() bool { return expirySig != nil && expirySig.Get() != "" }, func() {
						ui.Text(func() string { return expirySig.Get() }).Style(
							s.FontSize(12), s.TextColor(pal.InkFaint), s.FontFeatures("tnum"),
							s.SingleLine(true), s.NoShrink(true),
						)
					})
					ui.Show(func() bool { return readExtra != nil && readExtra() > 0 }, func() {
						ui.Text(func() string { return fmt.Sprintf("+%d", readExtra()) }).Style(
							s.FontSize(12), s.TextColor(pal.InkFaint), s.FontFeatures("tnum"),
							s.SingleLine(true), s.NoShrink(true),
						)
					})
					ui.Box().Style(
						s.Width(26), s.Height(26), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
					).Children(func() {
						anim.RotatingChevron(func() bool { return !collapsedSig.Get() }, 15, pal.InkFaint, 0, reduced).Style(
							s.GroupHover(s.TextColor(pal.Ink)),
							s.GroupFocusWithin(s.TextColor(pal.Ink)),
							theme.HoverAttr(pal.Animating),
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

			anim.PlumeCollapsibleBlockOnSurface(barKey+"-collapse", func() bool { return !collapsedSig.Get() }, reduced, pal.Float, func() {
				if t := strings.TrimSpace(offer.Title); t != "" {
					ui.Box().Style(s.Width(s.Fill), s.Padding(8, 16)).Children(func() {
						ui.Text(t).Style(s.FontSize(14), s.LineHeight(1.5), s.TextColor(pal.Ink))
					})
				}

				ui.Row().Style(
					s.Width(s.Fill), s.Padding(4, 16, 12, 16), s.Align(s.Center), s.Gap(6), s.Wrap(true),
				).Children(func() {
					buildSpawnActionBtn(pal, spawnBtnSpec{
						key:      barKey + "-never",
						label:    txt.offerNeverAskBtn,
						tooltip:  txt.offerNeverTip,
						icon:     icons.BellOff,
						iconSize: 14,
						height:   32,
						onClick: func() {
							p.svc.ResolveOffer(offer.ID, domain.OfferDecision{Action: domain.OfferNeverAsk})
						},
					})
					ui.Spacer()
					buildSpawnActionBtn(pal, spawnBtnSpec{
						key:      barKey + "-stay",
						label:    txt.offerStayHereBtn,
						icon:     icons.MessageCircle,
						iconSize: 14,
						height:   32,
						onClick: func() {
							p.svc.ResolveOffer(offer.ID, domain.OfferDecision{Action: domain.OfferDecline})
						},
					})
					ui.Row().Style(s.Margin(0, 0, 0, 6), s.MinWidth(0), s.Align(s.Center), s.Gap(4)).Children(func() {
						p.buildCompactModelControls(pal, m, txt, barKey, draft, reduced, true)
						buildSpawnActionBtn(pal, spawnBtnSpec{
							key:      barKey + "-open",
							label:    txt.offerOpenNewBtn,
							tooltip:  txt.offerNewTip,
							icon:     icons.SquarePen,
							iconSize: 14,
							height:   32,
							primary:  true,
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
	}
	if hostManagedMotion {
		renderCard()
		return
	}
	ui.Show(func() bool {
		_ = revSig.Get()
		if !p.enabled.Load() {
			return false
		}
		_, ok := p.svc.PendingOfferByID(offer.ID)
		return ok
	}, renderCard)
}

// buildCompactModelControls 渲染对齐 Electron ui.ModelControls（ModelTrigger + EffortTrigger）的模型与思考档位触发控件：
// 28px 高、厂商图标 + 正文字色模型名 + 14px 箭头，以及 Brain 15px 图标 + 思考档位名 + 14px 箭头。
func (p *Plugin) buildCompactModelControls(pal theme.Palette, m locales.Messages, txt uiStrings, keyPrefix string, draft *cardDraftState, reduced, preferTop bool) {
	draftRev := draft.ensureRev()
	resolveSelection := func() (shownModelID, modelName, shownEffort string, brand kit.ModelBrand, hasMdl bool, thinkOpts []kit.ThinkingOption) {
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
	mdlBtn := ui.ButtonBase().Key(keyPrefix+"-model-sel").Style(
		s.Height(28), s.Padding(0, 6, 0, 8), s.Radius(pal.RBtn),
		s.Align(s.Center), s.Shrink(1), s.MinWidth(0), s.Overflow(s.Clip),
		s.Background(s.Transparent),
		s.When(func() bool { return !modelDisabledFn() },
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(pal.CardHover)),
			s.Focused(s.Background(pal.CardHover)),
		),
		s.When(func() bool { return !modelDisabledFn() && mdlOpenSig.Get() }, s.Background(pal.CardHover)),
	).Label(txt.cardModelLabel).Tooltip(func() string {
		_ = draftRev.Get()
		_, name, _, _, _, _ := resolveSelection()
		return name
	}).Disabled(modelDisabledFn).Ref(&draft.mp.Anchor)

	pal.Hover(mdlBtn).Children(func() {
		ui.DynamicOn(draftRev.Get, func(uint64) {
			_, modelName, _, brand, hasMdl, _ := resolveSelection()
			ui.Row().Style(s.Align(s.Center), s.Gap(4), s.MinWidth(0), s.Shrink(1)).Children(func() {
				if hasMdl {
					kit.BuildModelBrandIcon(brand, 13, pal)
				}
				ui.Text(modelName).Style(
					s.FontSize(13.5), s.TextColor(pal.Ink),
					s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0),
				)
				ui.Icon(icons.ChevronDown).Style(s.Width(14), s.Height(14), s.TextColor(pal.InkMuted), s.NoShrink(true))
			})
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
		s.Height(28), s.Padding(0, 6), s.Radius(pal.RBtn),
		s.Align(s.Center), s.NoShrink(true), s.Background(s.Transparent),
		s.When(func() bool { return !effDisabledFn() },
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(pal.CardHover)),
			s.Focused(s.Background(pal.CardHover)),
		),
		s.When(func() bool {
			_ = draftRev.Get()
			return !draft.starting && draft.effortPicker
		}, s.Background(pal.CardHover)),
	).Label(txt.cardEffortLabel).Tooltip(func() string {
		_ = draftRev.Get()
		_, _, eff, _, _, _ := resolveSelection()
		return txt.cardEffortLabel + ": " + txt.effortLabel(eff)
	}).Disabled(effDisabledFn).Ref(&draft.effortAnchor)

	pal.Hover(effBtn).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
			ui.Icon(icons.Brain).Style(s.Width(15), s.Height(15), s.TextColor(pal.Ink), s.NoShrink(true))
			ui.Text(func() string {
				_ = draftRev.Get()
				_, _, eff, _, _, _ := resolveSelection()
				return txt.effortLabel(eff)
			}).Style(s.FontSize(13.5), s.TextColor(pal.Ink), s.SingleLine(true))
			ui.Icon(icons.ChevronDown).Style(s.Width(14), s.Height(14), s.TextColor(pal.InkMuted), s.NoShrink(true))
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

	modelpicker.BuildPopover(pal, &draft.mp, modelpicker.Spec{
		Key:           keyPrefix + "-model-pop",
		Label:         txt.cardModelLabel,
		PlainRowLabel: true,
		SelectedFunc: func() string {
			_ = draftRev.Get()
			id, _, _, _, _, _ := resolveSelection()
			return id
		},
		OptionsFunc: func() []modelpicker.Option {
			if p.app == nil || len(p.app.Models) == 0 {
				return nil
			}
			opts := make([]modelpicker.Option, 0, len(p.app.Models))
			for _, mdl := range p.app.Models {
				id := strings.TrimSpace(mdl.Id)
				if id == "" {
					continue
				}
				opts = append(opts, modelpicker.Option{
					ID:       id,
					ModelID:  strings.TrimSpace(mdl.ModelID),
					Name:     strings.TrimSpace(mdl.Name),
					Provider: strings.TrimSpace(mdl.Provider),
					Window:   strings.TrimSpace(mdl.Window),
				})
			}
			return opts
		},
		Placement: popPlace,
		Align:     kit.PopoverAlignStart,
		Reduced:   reduced,
		OnSelect: func(chosenID string) {
			draft.modelID = strings.TrimSpace(chosenID)
			draft.bump()
		},
	})

	overlay.PopoverHost(pal, func() bool {
		_ = draftRev.Get()
		return draft.effortPicker
	}, overlay.PopoverHostOptions{}, func() {
		_, _, shownEffort, _, _, thinkOpts := resolveSelection()
		overlay.Popover(pal, overlay.PopoverSpec{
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
					overlay.MenuItem(pal, overlay.MenuItemSpec{
						Key:              keyPrefix + "-e-" + eVal,
						Title:            txt.effortLabel(eVal),
						Selected:         strings.EqualFold(shownEffort, eVal),
						ReserveCheckSlot: true,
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
