// strips.go 实现 ComposerAboveContributor：在主输入框上方按需渲染 HandedOffStrip（复用 cards.BuildHandedOffStrip）
// 与 OfferBar（initiation="offer" 挂起时呈现「要另开一个会话吗？」、模型/思考档位/Worktree 选项及三操作按钮）。
package spawnsession

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/transcript/cards"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/spawnsession"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildComposerAbove 在主会话输入框上方渲染活跃关联会话条 HandedOffStrip 与挂起确认条 OfferBar。
func (p *Plugin) BuildComposerAbove(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.ComposerAboveReq) {
	if c == nil || !p.enabled.Load() || req.IsChild || strings.TrimSpace(req.SessionID) == "" {
		return
	}
	p.buildHandedOffStripFor(c, pal, m, req.PaneID, req.SessionID)
	if offer, ok := p.svc.PendingOfferFor(req.SessionID); ok {
		p.buildOfferBar(c, pal, m, req.PaneID, offer)
	}
}

func (p *Plugin) buildHandedOffStripFor(c *ui.Context, pal theme.Palette, m locales.Messages, paneID, sessionID string) {
	children := p.spawnedChildrenOf(sessionID)
	if len(children) == 0 {
		return
	}
	now := p.svc.Now()
	reduced := pal.Reduced
	if p.app != nil {
		reduced = reduced || p.app.ReduceMotion(c)
	}
	items := make([]cards.HandedOffItem, 0, len(children))
	for _, child := range children {
		if child.Archived {
			continue
		}
		st := p.inspectLinkedSession(child, now)
		if !st.running && !st.waiting {
			continue
		}
		role := ""
		if child.SpawnedFromMeta != nil {
			role = strings.TrimSpace(child.SpawnedFromMeta.Name)
		}
		items = append(items, cards.HandedOffItem{
			SessionID:   child.ID,
			Title:       child.Title,
			Status:      st.stripStatus,
			CurrentStep: st.currentStep,
			Role:        role,
			WaitingText: st.waitingTitle,
			Reduced:     reduced,
		})
	}
	if len(items) == 0 {
		return
	}
	cards.BuildHandedOffStripScoped(c, pal, m, paneID, items, p.openSession)
}

func (p *Plugin) buildOfferBar(c *ui.Context, pal theme.Palette, m locales.Messages, paneID string, offer domain.PendingOffer) {
	txt := stringsFor(c, m)
	draft := p.ensureOfferDraft(offer)
	reduced := pal.Reduced
	if p.app != nil {
		reduced = reduced || p.app.ReduceMotion(c)
	}
	panePfx := ""
	if pid := strings.TrimSpace(paneID); pid != "" {
		panePfx = pid + "-"
	}
	barKey := "spawn-offer-bar-" + panePfx + offer.ID

	ui.Column(c.Key(barKey)).FillWidth().Padding(theme.Space10, theme.Space12).Gap(theme.Space8).
		Radius(pal.RCard).Background(pal.Card).Border(1, pal.LineSoft).Children(func() {
		// 1. 头部标题：「要另开一个会话吗？」 + 任务标题。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Icon(c, icons.GitFork).Size(14, 14).TextColor(pal.Accent).Shrink(0)
			ui.Text(c, txt.offerHeadline).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).
				TextColor(pal.Ink).SingleLine().Shrink(0)
			if t := strings.TrimSpace(offer.Title); t != "" {
				ui.Text(c, t).FontSize(theme.FontSmall).TextColor(pal.InkMuted).
					SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			}
		})

		// 2. 可选摘要/背景说明。
		desc := strings.TrimSpace(offer.Summary)
		if desc == "" {
			desc = strings.TrimSpace(offer.Background)
		}
		if desc != "" {
			ui.Text(c, desc).FontSize(theme.FontSmall).LineHeight(1.4).TextColor(pal.InkMuted)
		}

		// 3. 模型 / 思考档位 / Git Worktree 配置行（仅 Git 项目展示 Worktree 开关）。
		showWT := p.canShowWorktreeOption(offer.SessionID)
		if !showWT {
			p.uiMu.Lock()
			draft.useWorktree = false
			p.uiMu.Unlock()
		}
		p.buildLaunchOptionsRow(c, pal, txt, barKey, draft, showWT, reduced)

		// 4. 三按钮操作行：「以后不再问 / 就在这里做 / 开新会话」。
		ui.Row(c).FillWidth().Justify(ui.End).AlignItems(ui.Center).Gap(theme.Space6).Wrap().Children(func() {
			action.Button(c, pal, action.ButtonSpec{
				Key:   barKey + "-never",
				Label: txt.offerNeverAskBtn,
				Tone:  action.ToneGhost,
				Size:  action.SizeSM,
				OnClick: func() {
					p.svc.ResolveOffer(offer.ID, domain.OfferDecision{Action: domain.OfferNeverAsk})
				},
			})
			action.Button(c, pal, action.ButtonSpec{
				Key:   barKey + "-stay",
				Label: txt.offerStayHereBtn,
				Tone:  action.ToneSecondary,
				Size:  action.SizeSM,
				OnClick: func() {
					p.svc.ResolveOffer(offer.ID, domain.OfferDecision{Action: domain.OfferDecline})
				},
			})
			action.Button(c, pal, action.ButtonSpec{
				Key:   barKey + "-open",
				Label: txt.offerOpenNewBtn,
				Icon:  icons.ArrowUpRight,
				Tone:  action.TonePrimary,
				Size:  action.SizeSM,
				OnClick: func() {
					p.uiMu.Lock()
					wtOn := draft.useWorktree && showWT
					mid := draft.modelID
					eff := draft.thinkingEffort
					p.uiMu.Unlock()
					p.svc.ResolveOffer(offer.ID, domain.OfferDecision{
						Action:         domain.OfferAccept,
						Model:          mid,
						ThinkingEffort: eff,
						UseWorktree:    &wtOn,
					})
				},
			})
		})
	})
}

func (p *Plugin) ensureOfferDraft(offer domain.PendingOffer) *cardDraftState {
	p.uiMu.Lock()
	defer p.uiMu.Unlock()
	st := p.offerOpts[offer.ID]
	if st == nil {
		m, e := p.defaultModelAndEffort(offer.SessionID)
		if offer.Model != "" {
			m = offer.Model
		}
		if offer.ThinkingEffort != "" {
			e = offer.ThinkingEffort
		}
		st = &cardDraftState{
			initialized:    true,
			useWorktree:    offer.UseWorktree,
			modelID:        m,
			thinkingEffort: e,
		}
		p.offerOpts[offer.ID] = st
	}
	return st
}

func (p *Plugin) buildLaunchOptionsRow(c *ui.Context, pal theme.Palette, txt uiStrings, keyPrefix string, draft *cardDraftState, showWorktree, reduced bool) {
	p.uiMu.Lock()
	useWT := draft.useWorktree
	modelID := draft.modelID
	effortVal := draft.thinkingEffort
	modelOpen := draft.modelPicker
	effortOpen := draft.effortPicker
	starting := draft.starting
	p.uiMu.Unlock()

	mp := ui.Local(c.Root(), "spawn-mp-"+keyPrefix, func() modelpicker.State { return modelpicker.State{} })

	ui.Column(c.Key(keyPrefix + "-opts")).FillWidth().Gap(theme.Space6).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Wrap().Children(func() {
			if showWorktree {
				ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Shrink(0).Children(func() {
					form.Switch(c, pal, keyPrefix+"-wt", txt.cardWorktreeLabel, useWT, reduced, func(on bool) {
						p.uiMu.Lock()
						draft.useWorktree = on
						p.uiMu.Unlock()
					})
					ui.Text(c, txt.cardWorktreeLabel).FontSize(theme.FontLabel).TextColor(pal.InkMuted).SingleLine()
				})
			}

			modelName := p.modelDisplayName(modelID, txt)
			form.Select(c, pal, form.SelectSpec{
				Key:      keyPrefix + "-model-sel",
				Label:    txt.cardModelLabel,
				Value:    modelName,
				Height:   theme.HeightSM,
				Open:     modelOpen,
				Anchor:   &mp.Anchor,
				Disabled: starting || (p.app != nil && len(p.app.Models) == 0),
				OnClick: func() {
					p.uiMu.Lock()
					draft.modelPicker = !draft.modelPicker
					draft.effortPicker = false
					p.uiMu.Unlock()
					if !modelOpen {
						mp.Close()
					}
				},
			})

			form.Select(c, pal, form.SelectSpec{
				Key:      keyPrefix + "-effort-sel",
				Label:    txt.cardEffortLabel,
				Value:    txt.cardEffortLabel + ": " + txt.effortLabel(effortVal),
				Height:   theme.HeightSM,
				Open:     effortOpen,
				Disabled: starting,
				OnClick: func() {
					p.uiMu.Lock()
					draft.effortPicker = !draft.effortPicker
					draft.modelPicker = false
					p.uiMu.Unlock()
					mp.Close()
				},
			})
		})

		if effortOpen {
			ui.Row(c.Key(keyPrefix + "-effort-opts")).FillWidth().Gap(theme.Space4).Wrap().Children(func() {
				for _, eff := range standardEfforts() {
					eVal := eff
					tone := action.ToneOutline
					if strings.EqualFold(effortVal, eVal) {
						tone = action.ToneSecondary
					}
					action.Button(c, pal, action.ButtonSpec{
						Key:   keyPrefix + "-e-" + eVal,
						Label: txt.effortLabel(eVal),
						Tone:  tone,
						Size:  action.SizeXS,
						OnClick: func() {
							p.uiMu.Lock()
							draft.thinkingEffort = eVal
							draft.effortPicker = false
							p.uiMu.Unlock()
						},
					})
				}
			})
		}
	})

	if modelOpen && p.app != nil && len(p.app.Models) > 0 {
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
			SelectedID:    modelID,
			Options:       opts,
			Placement:     kit.PopoverBottom,
			Align:         kit.PopoverAlignStart,
			Reduced:       reduced,
			OnSelect: func(chosenID string) {
				p.uiMu.Lock()
				draft.modelID = strings.TrimSpace(chosenID)
				draft.modelPicker = false
				p.uiMu.Unlock()
			},
			OnClose: func() {
				p.uiMu.Lock()
				draft.modelPicker = false
				p.uiMu.Unlock()
			},
		})
	}
}
