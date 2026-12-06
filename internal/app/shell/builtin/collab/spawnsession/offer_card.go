// offer_card.go 实现对齐 Electron ApprovalFrame + OfferCard 的磨砂浮层询问卡与同款 ModelControls 控件。
package spawnsession

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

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

type spawnBtnSpec struct {
	key      string
	label    string
	tooltip  string
	icon     *ui.SVG
	iconSize float32
	height   float32
	fontSize float32
	primary  bool
	disabled bool
	onClick  func()
}

// buildSpawnActionBtn 按 Electron button.size.md(32px) / sm(26px) 与 primary / subtle 语义渲染按钮。
func buildSpawnActionBtn(c *ui.Context, pal theme.Palette, spec spawnBtnSpec) {
	h := spec.height
	if h <= 0 {
		h = 32
	}
	fs := spec.fontSize
	if fs <= 0 {
		fs = 13.5
	}
	btn := ui.ButtonBase(c.Key(spec.key)).Height(h).Padding(0, 12).Radius(pal.RBtn).
		Center().Shrink(0).Label(spec.label).Disabled(spec.disabled)
	if spec.tooltip != "" {
		btn.Tooltip(spec.tooltip)
	}
	if !spec.disabled {
		btn.Cursor(ui.CursorPointer)
	}
	hovered := !spec.disabled && (btn.Hovered() || btn.Focused())
	pressed := !spec.disabled && btn.Pressed()

	var bg, fg ui.Color
	weight := theme.WeightRegular
	if spec.primary {
		weight = theme.WeightMedium
		bg, fg = pal.Ink, pal.Shell
		if pressed {
			bg = pal.Ink.Mix(pal.Shell, 0.24)
		} else if hovered {
			bg = pal.Ink.Mix(pal.Shell, 0.14)
		}
	} else {
		bg, fg = ui.Transparent, pal.InkMuted
		if pressed {
			bg, fg = pal.Elevated, pal.Ink
		} else if hovered {
			bg, fg = pal.CardHover, pal.Ink
		}
	}
	pal.Hover(btn.Background(bg)).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
			if spec.icon != nil {
				sz := spec.iconSize
				if sz <= 0 {
					sz = 14
				}
				ui.Icon(c, spec.icon).Size(sz, sz).TextColor(fg).Shrink(0)
			}
			ui.Text(c, spec.label).FontSize(fs).FontWeight(weight).TextColor(fg).SingleLine()
		})
	})
	if !spec.disabled && spec.onClick != nil {
		btn.OnClick(spec.onClick)
	}
}

// buildOfferCard 渲染输入框上方毛玻璃阴影询问卡（可折叠顶栏、倒计时、+N 排队计数、左侧「以后不再问」、右侧同款模型/档位 + 32px「开新会话」）。
func (p *Plugin) buildOfferCard(c *ui.Context, pal theme.Palette, m locales.Messages, paneID string, offer domain.PendingOffer, extraCount int) {
	txt := stringsFor(c, m)
	draft := p.ensureOfferDraft(offer)
	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion(c))

	panePfx := ""
	if pid := strings.TrimSpace(paneID); pid != "" {
		panePfx = pid + "-"
	}
	barKey := "spawn-offer-bar-" + panePfx + offer.ID
	collapsed := p.collapsedOfferID == offer.ID

	card := ui.Column(c.Key(barKey)).FillWidth().Radius(pal.RCard).
		Border(1, pal.Line).Clip().Role(ui.RoleDialog).Label(txt.offerHeadline)
	pal.Motion(card, anim.PlumeCollapseTransition())
	d := pal.DarkMix
	card.Shadow(0, 8, 24, -6, ui.RGBA(0, 0, 0, kit.LerpFloat32(0.14, 0.50, d))).
		Shadow(0, 1, 6, -2, ui.RGBA(0, 0, 0, kit.LerpFloat32(0.08, 0.38, d)))
	glassTint := pal.Float.Alpha(0.92)
	card.Draw(func(painter *ui.Painter, r ui.Rect) {
		kit.DrawFrostedSurface(painter, r, 12, glassTint, pal.Float.Alpha(0.96), pal.RCard)
		if topGlow := 0.45 * (1 - d); topGlow > 0.005 {
			painter.Fill(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: max(0, r.W-2), H: 1}, ui.RGBA(255, 255, 255, topGlow), 0)
		}
	})

	expiryText := offerExpiryText(c, m, offer.ExpiresAt)
	card.Children(func() {
		toggleTip := txt.offerCollapseTip
		if collapsed {
			toggleTip = txt.offerExpandTip
		}
		hdr := ui.ButtonBase(c.Key(barKey+"-head")).FillWidth().Padding(10, 16).
			AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(toggleTip).Expanded(!collapsed)
		caretCol := anim.ChevronHoverColor(pal, hdr, "offer-chev-col", hdr.Hovered() || hdr.Focused(), pal.InkFaint, pal.Ink)
		hdr.Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icons.SquarePen).Size(15, 15).TextColor(pal.Accent).Shrink(0)
				ui.Text(c, txt.offerHeadline).FontSize(14).FontWeight(theme.WeightMedium).
					TextColor(pal.Ink).MaxLines(2).Grow(1).MinWidth(0)
				if expiryText != "" {
					ui.Text(c, expiryText).FontSize(12).TextColor(pal.InkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
				}
				if extraCount > 0 {
					ui.Text(c, fmt.Sprintf("+%d", extraCount)).FontSize(12).TextColor(pal.InkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
				}
				ui.Box(c).Size(26, 26).Center().Shrink(0).Children(func() {
					anim.RotatingChevron(c, !collapsed, 15, caretCol, 0, reduced)
				})
			})
		})
		hdr.OnClick(func() {
			if p.collapsedOfferID == offer.ID {
				p.collapsedOfferID = ""
			} else {
				p.collapsedOfferID = offer.ID
			}
			c.Invalidate()
		})

		anim.PlumeCollapsibleBlock(c, barKey+"-collapse", !collapsed, reduced, func() {
			if t := strings.TrimSpace(offer.Title); t != "" {
				ui.Box(c).FillWidth().Padding(8, 16).Children(func() {
					ui.Text(c, t).FontSize(14).LineHeight(1.5).TextColor(pal.Ink)
				})
			}

			ui.Row(c).FillWidth().Padding(4, 16, 12, 16).AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
				buildSpawnActionBtn(c, pal, spawnBtnSpec{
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
				ui.Spacer(c)
				buildSpawnActionBtn(c, pal, spawnBtnSpec{
					key:      barKey + "-stay",
					label:    txt.offerStayHereBtn,
					icon:     icons.MessageCircle,
					iconSize: 14,
					height:   32,
					onClick: func() {
						p.svc.ResolveOffer(offer.ID, domain.OfferDecision{Action: domain.OfferDecline})
					},
				})
				ui.Row(c).Margin(0, 0, 0, 6).MinWidth(0).AlignItems(ui.Center).Gap(4).Children(func() {
					p.buildCompactModelControls(c, pal, m, txt, barKey, draft, reduced, true)
					buildSpawnActionBtn(c, pal, spawnBtnSpec{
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

func offerExpiryText(c *ui.Context, m locales.Messages, expiresAtMs int64) string {
	if expiresAtMs <= 0 {
		return ""
	}
	rem := time.UnixMilli(expiresAtMs).Sub(c.Now())
	if rem <= 0 {
		return ""
	}
	secs := int(rem.Seconds())
	wait := rem % time.Second
	if wait <= 0 {
		wait = time.Second
	}
	c.After(wait)
	return m.ApprovalExpiresIn(fmt.Sprintf("%d:%02d", secs/60, secs%60))
}

// buildCompactModelControls 渲染对齐 Electron ui.ModelControls（ModelTrigger + EffortTrigger）的模型与思考档位触发控件：
// 28px 高、厂商图标 + 正文字色模型名 + 14px 箭头，以及 Brain 15px 图标 + 思考档位名 + 14px 箭头。
func (p *Plugin) buildCompactModelControls(c *ui.Context, pal theme.Palette, m locales.Messages, txt uiStrings, keyPrefix string, draft *cardDraftState, reduced, preferTop bool) {
	defaultModel, defaultEffort := p.defaultModelAndEffort()
	shownModelID := draft.modelID
	if shownModelID == "" {
		shownModelID = defaultModel
	}
	mdlInfo, hasMdl := p.resolveComposerModelInfo(shownModelID)
	thinkOpts := kit.ThinkingOptions
	if hasMdl {
		thinkOpts = kit.ThinkingOptionsForModel(mdlInfo.SupportsThinking, mdlInfo.ThinkingOptions)
	}
	shownEffort := draft.thinkingEffort
	if shownEffort == "" {
		shownEffort = defaultEffort
	}
	effIdx := kit.ThinkingOptionIndex(llm.ThinkingEffort(shownEffort), thinkOpts)
	if effIdx >= 0 && effIdx < len(thinkOpts) {
		shownEffort = string(thinkOpts[effIdx].Value)
	}

	mp := ui.Local(c.Root(), "spawn-mp-"+keyPrefix, func() modelpicker.State { return modelpicker.State{} })
	modelDisabled := draft.starting || (p.app != nil && len(p.app.Models) == 0)

	modelName := p.modelDisplayName(shownModelID, txt)
	brand := kit.BrandOfModel(mdlInfo.ModelID, mdlInfo.Name)
	mdlBtn := ui.ButtonBase(c.Key(keyPrefix+"-model-sel")).Height(28).Padding(0, 6, 0, 8).Radius(pal.RBtn).
		AlignItems(ui.Center).Shrink(1).MinWidth(0).Clip().
		Label(txt.cardModelLabel).Tooltip(modelName).Disabled(modelDisabled).Bind(&mp.Anchor)
	mdlBg := ui.Transparent
	if !modelDisabled {
		mdlBtn.Cursor(ui.CursorPointer)
		if draft.modelPicker || mdlBtn.Hovered() || mdlBtn.Focused() {
			mdlBg = pal.CardHover
		}
	}
	pal.Hover(mdlBtn.Background(mdlBg)).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(4).MinWidth(0).Shrink(1).Children(func() {
			if hasMdl {
				kit.BuildModelBrandIcon(c, brand, 13, pal)
			}
			ui.Text(c, modelName).FontSize(13.5).TextColor(pal.Ink).
				SingleLine().Ellipsis("…").Shrink(1).MinWidth(0)
			ui.Icon(c, icons.ChevronDown).Size(14, 14).TextColor(pal.InkMuted).Shrink(0)
		})
	})
	if !modelDisabled {
		mdlBtn.OnClick(func() {
			draft.modelPicker = !draft.modelPicker
			draft.effortPicker = false
			if !draft.modelPicker {
				mp.Close()
			}
			c.Invalidate()
		})
	}

	effLabel := txt.effortLabel(shownEffort)
	effBtn := ui.ButtonBase(c.Key(keyPrefix+"-effort-sel")).Height(28).Padding(0, 6).Radius(pal.RBtn).
		AlignItems(ui.Center).Shrink(0).
		Label(txt.cardEffortLabel).Tooltip(txt.cardEffortLabel + ": " + effLabel).Disabled(draft.starting).Bind(&draft.effortAnchor)
	effBg := ui.Transparent
	if !draft.starting {
		effBtn.Cursor(ui.CursorPointer)
		if draft.effortPicker || effBtn.Hovered() || effBtn.Focused() {
			effBg = pal.CardHover
		}
	}
	pal.Hover(effBtn.Background(effBg)).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
			ui.Icon(c, icons.Brain).Size(15, 15).TextColor(pal.Ink).Shrink(0)
			ui.Text(c, effLabel).FontSize(13.5).TextColor(pal.Ink).SingleLine()
			ui.Icon(c, icons.ChevronDown).Size(14, 14).TextColor(pal.InkMuted).Shrink(0)
		})
	})
	if !draft.starting {
		effBtn.OnClick(func() {
			draft.effortPicker = !draft.effortPicker
			draft.modelPicker = false
			mp.Close()
			c.Invalidate()
		})
	}

	popPlace, ovPlace := kit.PopoverBottom, overlay.PlacementBottom
	if preferTop {
		popPlace, ovPlace = kit.PopoverTop, overlay.PlacementTop
	}

	if draft.modelPicker && p.app != nil && len(p.app.Models) > 0 {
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
		if !mp.Open {
			mp.Toggle()
		}
		modelpicker.BuildPopover(c, pal, mp, modelpicker.Spec{
			Key:           keyPrefix + "-model-pop",
			Label:         txt.cardModelLabel,
			PlainRowLabel: true,
			SelectedID:    shownModelID,
			Options:       opts,
			Placement:     popPlace,
			Align:         kit.PopoverAlignStart,
			Reduced:       reduced,
			OnSelect: func(chosenID string) {
				draft.modelID = strings.TrimSpace(chosenID)
				draft.modelPicker = false
			},
			OnClose: func() {
				draft.modelPicker = false
			},
		})
	}

	if draft.effortPicker {
		overlay.Popover(c, pal, overlay.PopoverSpec{
			Key:          keyPrefix + "-effort-pop",
			AnchorHandle: draft.effortAnchor,
			Placement:    ovPlace,
			Width:        136,
			MaxHeight:    200,
			OnClose: func() {
				draft.effortPicker = false
			},
			Body: func(_ ui.Element) {
				for _, opt := range thinkOpts {
					eVal := string(opt.Value)
					overlay.MenuItem(c, pal, overlay.MenuItemSpec{
						Key:      keyPrefix + "-e-" + eVal,
						Title:    txt.effortLabel(eVal),
						Selected: strings.EqualFold(shownEffort, eVal),
						OnClick: func() {
							draft.thinkingEffort = eVal
							draft.effortPicker = false
							c.Invalidate()
						},
					})
				}
			},
		})
	}
}
