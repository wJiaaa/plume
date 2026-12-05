// cards.go 实现 ChatCardContributor：渲染 SpawnCard（建议卡含 Worktree 开关、模型/思考档位选择与开始/忽略按钮、
// 已开启紧凑跳转行、inherited「在原对话里提的」禁点态）以及 HandOffCard（移交卡展示新会话标题/状态并点击跳转）。
package spawnsession

import (
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/spawnsession"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// MatchToolCard 声明接管 spawn_session 与 hand_off_to_session 的对话流工具卡片渲染。
func (p *Plugin) MatchToolCard(req stateplugins.ToolCardReq) bool {
	if !p.enabled.Load() {
		return false
	}
	return req.ToolName == domain.ToolSpawnSession || req.ToolName == domain.ToolHandOffToSession
}

// MatchDeliveryRow 本插件不覆盖通用关联会话汇报折叠行，由宿主 cards.BuildDeliveryRow 统一渲染。
func (*Plugin) MatchDeliveryRow(_ stateplugins.DeliveryRowReq) bool { return false }

// BuildDeliveryRow 无操作（MatchDeliveryRow 恒为 false）。
func (*Plugin) BuildDeliveryRow(_ *ui.Context, _ theme.Palette, _ locales.Messages, _ stateplugins.DeliveryRowReq) {
}

// BuildToolCard 根据工具名分发渲染 SpawnCard 或 HandOffCard。
func (p *Plugin) BuildToolCard(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.ToolCardReq) {
	if c == nil || !p.enabled.Load() {
		return
	}
	txt := stringsFor(c, m)
	switch req.ToolName {
	case domain.ToolSpawnSession:
		p.buildSpawnCard(c, pal, txt, req)
	case domain.ToolHandOffToSession:
		p.buildHandOffCard(c, pal, txt, req)
	}
}

func (p *Plugin) buildSpawnCard(c *ui.Context, pal theme.Palette, txt uiStrings, req stateplugins.ToolCardReq) {
	var curSum session.Summary
	var allSums []session.Summary
	if p.app != nil {
		allSums = p.app.Sessions
		if found, ok := p.app.FindSession(req.SessionID); ok {
			curSum = found
		} else {
			curSum.ID = req.SessionID
		}
	} else {
		curSum.ID = req.SessionID
	}

	prop := domain.ResolveProposalState(curSum, req.CallID, req.Input, req.Details, allSums, p.svc.Dismissed(), p.svc.Now())
	if prop.Status == domain.ProposalPending {
		if sid := p.svc.StartedSessionForProposal(prop.ToolCallID); sid != "" {
			prop.StartedSessionID = sid
			prop.Status = domain.ProposalStarted
		} else if sid := p.svc.StartedSessionForProposal(prop.ID); sid != "" {
			prop.StartedSessionID = sid
			prop.Status = domain.ProposalStarted
		}
	}

	panePfx := ""
	if pid := strings.TrimSpace(req.PaneID); pid != "" {
		panePfx = pid + "-"
	}
	cardKey := "spawn-card-" + panePfx + req.SessionID + "-" + req.CallID
	title := strings.TrimSpace(prop.Title)
	if title == "" {
		title = txt.cardBadgeProposal
	}

	switch prop.Status {
	case domain.ProposalInherited:
		p.buildInheritedSpawnCard(c, pal, txt, cardKey, title)
	case domain.ProposalStarted:
		p.buildStartedSpawnRow(c, pal, txt, cardKey, title, prop)
	case domain.ProposalDismissed:
		p.buildMutedSpawnRow(c, pal, cardKey, title, txt.cardDismissedBadge, display.BadgeNeutral)
	case domain.ProposalExpired:
		p.buildMutedSpawnRow(c, pal, cardKey, title, txt.cardExpiredBadge, display.BadgeWarning)
	default:
		p.buildPendingSpawnCard(c, pal, txt, cardKey, req.SessionID, prop)
	}
}

func (p *Plugin) buildInheritedSpawnCard(c *ui.Context, pal theme.Palette, txt uiStrings, cardKey, title string) {
	ui.Row(c.Key(cardKey)).FillWidth().MinHeight(34).Padding(theme.Space6, theme.Space10).
		Radius(pal.RCard).Background(pal.Card).Border(1, pal.LineSoft).AlignItems(ui.Center).Gap(theme.Space8).
		Opacity(0.75).Children(func() {
		ui.Icon(c, icons.GitFork).Size(13.5, 13.5).TextColor(pal.InkFaint).Shrink(0)
		ui.Text(c, title).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).
			TextColor(pal.InkMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		display.Badge(c, pal, display.BadgeSpec{
			Key:  cardKey + "-inherited",
			Text: txt.cardInheritedNote,
			Tone: display.BadgeNeutral,
			Dot:  true,
		})
	})
}

func (p *Plugin) buildMutedSpawnRow(c *ui.Context, pal theme.Palette, cardKey, title, badge string, tone display.BadgeTone) {
	ui.Row(c.Key(cardKey)).FillWidth().MinHeight(32).Padding(theme.Space6, theme.Space10).
		Radius(pal.RCard).Background(pal.Card).Border(1, pal.LineSoft).AlignItems(ui.Center).Gap(theme.Space8).
		Opacity(0.70).Children(func() {
		ui.Icon(c, icons.GitFork).Size(13, 13).TextColor(pal.InkFaint).Shrink(0)
		ui.Text(c, title).FontSize(theme.FontSmall).TextColor(pal.InkMuted).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		display.Badge(c, pal, display.BadgeSpec{Key: cardKey + "-badge", Text: badge, Tone: tone})
	})
}

func (p *Plugin) buildStartedSpawnRow(c *ui.Context, pal theme.Palette, txt uiStrings, cardKey, title string, prop domain.Proposal) {
	targetID := strings.TrimSpace(prop.StartedSessionID)
	statusText, statusTone := p.statusLabelAndTone(targetID, txt)
	row := ui.ButtonBase(c.Key(cardKey)).FillWidth().MinHeight(34).Padding(theme.Space6, theme.Space10).
		Radius(pal.RCard).Border(1, pal.LineSoft).AlignItems(ui.Center).
		Label(title).Disabled(targetID == "").DimDisabled(false)
	if targetID != "" {
		row.Cursor(ui.CursorPointer)
	}
	bg := pal.Card
	if targetID != "" && row.Pressed() {
		bg = pal.Elevated
	} else if targetID != "" && (row.Hovered() || row.Focused()) {
		bg = pal.CardHover
	}
	p.hoverWrap(pal, row, bg)
	row.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Icon(c, icons.GitFork).Size(13.5, 13.5).TextColor(pal.Accent).Shrink(0)
			ui.Text(c, txt.cardStartedPrefix).FontSize(theme.FontCaption).TextColor(pal.InkMuted).SingleLine().Shrink(0)
			ui.Text(c, title).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).
				TextColor(pal.Ink).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			if statusText != "" {
				display.Badge(c, pal, display.BadgeSpec{Key: cardKey + "-st", Text: statusText, Tone: statusTone, Dot: true})
			}
			if targetID != "" {
				ui.Icon(c, icons.ArrowUpRight).Size(13, 13).TextColor(pal.InkMuted).Shrink(0)
			}
		})
	})
	if targetID != "" {
		row.OnClick(func() { p.openSession(targetID) })
	}
}

func (p *Plugin) buildPendingSpawnCard(c *ui.Context, pal theme.Palette, txt uiStrings, cardKey, sessionID string, prop domain.Proposal) {
	draft := p.ensureCardDraft(sessionID+":"+prop.ToolCallID, sessionID, prop.UseWorktree)
	reduced := pal.Reduced
	if p.app != nil {
		reduced = reduced || p.app.ReduceMotion(c)
	}

	ui.Column(c.Key(cardKey)).FillWidth().Padding(theme.Space10, theme.Space12).Gap(theme.Space8).
		Radius(pal.RCard).Background(pal.Card).Border(1, pal.LineSoft).Children(func() {
		// 1. 头部：图标 + 标题 + 上下文语义徽标。
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Icon(c, icons.GitFork).Size(14, 14).TextColor(pal.Accent).Shrink(0)
			ui.Text(c, prop.Title).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).
				TextColor(pal.Ink).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
			ctxLabel := txt.cardContextFresh
			if prop.Context == domain.ContextFork {
				ctxLabel = txt.cardContextFork
			}
			display.Badge(c, pal, display.BadgeSpec{Key: cardKey + "-ctx", Text: ctxLabel, Tone: display.BadgeNeutral})
		})

		// 2. 摘要或背景说明。
		desc := strings.TrimSpace(prop.Summary)
		if desc == "" {
			desc = strings.TrimSpace(prop.Background)
		}
		if desc != "" {
			ui.Text(c, desc).FontSize(theme.FontSmall).LineHeight(1.45).TextColor(pal.InkMuted)
		}

		// 3. 控制行：Git Worktree 开关 + 模型选择 + 思考档位选择。
		p.buildLaunchOptionsRow(c, pal, txt, cardKey, draft, reduced)

		// 4. 内联启动错误提示（绝不静默吞错）。
		p.uiMu.Lock()
		errText := draft.errText
		starting := draft.starting
		p.uiMu.Unlock()
		if errText != "" {
			ui.Text(c, errText).FontSize(theme.FontCaption).TextColor(pal.Danger)
		}

		// 5. 底部动作按钮：忽略 + 开始。
		ui.Row(c).FillWidth().Justify(ui.End).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
			action.Button(c, pal, action.ButtonSpec{
				Key:      cardKey + "-dismiss",
				Label:    txt.cardDismissBtn,
				Tone:     action.ToneGhost,
				Size:     action.SizeSM,
				Disabled: starting,
				OnClick: func() {
					p.svc.Dismissed().Add(prop.ID)
					if prop.ToolCallID != "" && prop.ToolCallID != prop.ID {
						p.svc.Dismissed().Add(prop.ToolCallID)
					}
					p.requestRepaint()
				},
			})
			startLabel := txt.cardStartBtn
			if starting {
				startLabel = txt.cardStartingBtn
			}
			action.Button(c, pal, action.ButtonSpec{
				Key:      cardKey + "-start",
				Label:    startLabel,
				Icon:     icons.Play,
				Tone:     action.TonePrimary,
				Size:     action.SizeSM,
				Disabled: starting || !prop.CanStart(),
				OnClick: func() {
					p.startProposalFromCard(sessionID, prop, draft)
				},
			})
		})
	})
}

func (p *Plugin) buildHandOffCard(c *ui.Context, pal theme.Palette, txt uiStrings, req stateplugins.ToolCardReq) {
	var det domain.HandOffToolDetails
	if len(req.Details) > 0 {
		_ = json.Unmarshal(req.Details, &det)
	}
	if det.Title == "" && len(req.Input) > 0 {
		var in struct {
			Title string `json:"title"`
		}
		_ = json.Unmarshal(req.Input, &in)
		det.Title = strings.TrimSpace(in.Title)
	}
	targetID := strings.TrimSpace(det.StartedSessionID)
	if targetID == "" && p.app != nil && req.CallID != "" {
		for _, s := range p.app.Sessions {
			if s.SpawnedFromMeta != nil && s.SpawnedFromMeta.ToolCallID == req.CallID {
				targetID = s.ID
				if det.Title == "" {
					det.Title = s.Title
				}
				break
			}
		}
	}
	if det.Title == "" {
		det.Title = txt.handOffTitle
	}

	statusText, statusTone := p.statusLabelAndTone(targetID, txt)
	panePfx := ""
	if pid := strings.TrimSpace(req.PaneID); pid != "" {
		panePfx = pid + "-"
	}
	cardKey := "handoff-card-" + panePfx + req.SessionID + "-" + req.CallID
	row := ui.ButtonBase(c.Key(cardKey)).FillWidth().MinHeight(38).Padding(theme.Space8, theme.Space12).
		Radius(pal.RCard).Border(1, pal.LineSoft).AlignItems(ui.Center).
		Label(det.Title).Disabled(targetID == "").DimDisabled(false)
	if targetID != "" {
		row.Cursor(ui.CursorPointer)
	}
	bg := pal.Card
	if targetID != "" && row.Pressed() {
		bg = pal.Elevated
	} else if targetID != "" && (row.Hovered() || row.Focused()) {
		bg = pal.CardHover
	}
	p.hoverWrap(pal, row, bg)
	row.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Icon(c, icons.CornerUpRight).Size(14, 14).TextColor(pal.Accent).Shrink(0)
			ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
				ui.Text(c, txt.handOffTitle).FontSize(theme.FontCaption).TextColor(pal.InkMuted).SingleLine()
				ui.Text(c, det.Title).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).
					TextColor(pal.Ink).SingleLine().Ellipsis("…")
			})
			if statusText != "" {
				display.Badge(c, pal, display.BadgeSpec{Key: cardKey + "-st", Text: statusText, Tone: statusTone, Dot: true})
			}
			if targetID != "" {
				ui.Icon(c, icons.ArrowUpRight).Size(13, 13).TextColor(pal.InkMuted).Shrink(0)
			}
		})
	})
	if targetID != "" {
		row.OnClick(func() { p.openSession(targetID) })
	}
}

func (p *Plugin) startProposalFromCard(originSessionID string, prop domain.Proposal, draft *cardDraftState) {
	if !prop.CanStart() {
		return
	}
	p.uiMu.Lock()
	if draft.starting {
		p.uiMu.Unlock()
		return
	}
	draft.starting = true
	draft.errText = ""
	modelID, effort, useWT := draft.modelID, draft.thinkingEffort, draft.useWorktree
	p.uiMu.Unlock()

	run := func() {
		res, err := p.svc.StartProposal(p.lifeContext(), originSessionID, prop, modelID, effort, useWT)
		p.uiMu.Lock()
		draft.starting = false
		if err != nil {
			draft.errText = err.Error()
		}
		p.uiMu.Unlock()
		if err != nil {
			p.notifyToast(err.Error(), true)
			p.requestRepaint()
			return
		}
		p.openSession(res.Session.ID)
	}

	// 有主线程调度器时在后台协程执行（避免 git worktree / StartSessionTurn 阻塞 UI 主线程导致死锁）。
	if p.app != nil && p.app.Update != nil {
		p.app.TurnWG.Add(1)
		go func() {
			defer p.app.TurnWG.Done()
			run()
		}()
		return
	}
	run()
}

func (p *Plugin) ensureCardDraft(key, sessionID string, defaultWT bool) *cardDraftState {
	p.uiMu.Lock()
	defer p.uiMu.Unlock()
	st := p.cardOpts[key]
	if st == nil {
		m, e := p.defaultModelAndEffort(sessionID)
		st = &cardDraftState{
			initialized:    true,
			useWorktree:    defaultWT,
			modelID:        m,
			thinkingEffort: e,
		}
		p.cardOpts[key] = st
	}
	return st
}

func (p *Plugin) statusLabelAndTone(sessionID string, txt uiStrings) (string, display.BadgeTone) {
	if p.app == nil || strings.TrimSpace(sessionID) == "" {
		return "", display.BadgeNeutral
	}
	sum, ok := p.app.FindSession(sessionID)
	if !ok {
		return "", display.BadgeNeutral
	}
	if sum.Archived {
		return txt.statusArchived, display.BadgeNeutral
	}
	st := p.inspectLinkedSession(sum, p.svc.Now())
	switch {
	case st.waiting:
		return txt.statusWaiting, display.BadgeWarning
	case st.running:
		return txt.statusRunning, display.BadgeInfo
	case st.failed:
		return txt.statusFailed, display.BadgeDanger
	default:
		return txt.statusDone, display.BadgeSuccess
	}
}

func (*Plugin) hoverWrap(pal theme.Palette, el ui.Element, bg ui.Color) {
	pal.Hover(el.Background(bg))
}
