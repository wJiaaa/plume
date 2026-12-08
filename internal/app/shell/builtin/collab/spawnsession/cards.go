// cards.go 实现 ChatCardContributor：按 Electron SpawnCard / HandOffCard 状态机渲染对话流内的过程行与轻建议卡。
package spawnsession

import (
	"encoding/json"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/spawnsession"
	"plume/internal/ui/atoms/action"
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
func (*Plugin) BuildDeliveryRow(_ theme.Palette, _ locales.Messages, _ stateplugins.DeliveryRowReq) {
}

// BuildToolCard 根据工具名分发渲染 SpawnCard 或 HandOffCard。
func (p *Plugin) BuildToolCard(pal theme.Palette, m locales.Messages, req stateplugins.ToolCardReq) {
	if !p.enabled.Load() {
		return
	}
	txt := stringsFor(m)
	switch req.ToolName {
	case domain.ToolSpawnSession:
		p.buildSpawnCard(pal, m, txt, req)
	case domain.ToolHandOffToSession:
		p.buildHandOffCard(pal, txt, req)
	}
}

func (p *Plugin) buildSpawnCard(pal theme.Palette, m locales.Messages, txt uiStrings, req stateplugins.ToolCardReq) {
	if req.Done && req.IsError {
		if req.BuildFallback != nil {
			req.BuildFallback()
		}
		return
	}
	panePfx := ""
	if pid := strings.TrimSpace(req.PaneID); pid != "" {
		panePfx = pid + "-"
	}
	cardKey := "spawn-card-" + panePfx + req.SessionID + "-" + req.CallID

	if !req.Done || req.Pending {
		title := domain.ExtractStreamedTitle(req.Input, req.Partial)
		p.buildWritingSpawnRow(pal, txt, cardKey, title)
		return
	}

	revSig := p.mountUISignal()
	ui.DynamicOn(revSig.Get, func(uint64) {
		if !p.enabled.Load() {
			return
		}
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

		var rawPropID string
		if len(req.Details) > 0 {
			var det struct {
				ProposalID string `json:"proposalId"`
			}
			if json.Unmarshal(req.Details, &det) == nil {
				rawPropID = strings.TrimSpace(det.ProposalID)
			}
		}
		withdrawn := p.collectWithdrawnIDs(req.SessionID, req.CallID, rawPropID)
		prop := domain.ResolveProposalStateWithWithdrawn(curSum, req.CallID, req.Input, req.Details, allSums, withdrawn, p.svc.Dismissed(), p.svc.Now())
		if prop.Status == domain.ProposalPending || prop.Status == domain.ProposalOfferAccepted {
			if sid := p.svc.StartedSessionForProposal(prop.ToolCallID); sid != "" {
				prop.StartedSessionID = sid
				prop.Status = domain.ProposalStarted
			} else if sid := p.svc.StartedSessionForProposal(prop.ID); sid != "" {
				prop.StartedSessionID = sid
				prop.Status = domain.ProposalStarted
			}
		}

		title := strings.TrimSpace(prop.Title)
		if title == "" {
			title = txt.cardWritingPrefix
		}

		switch prop.Status {
		case domain.ProposalStarted:
			p.buildStartedFlowRow(pal, txt, cardKey, txt.cardStartedPrefix, title, prop.StartedSessionID)
		case domain.ProposalOfferAccepted:
			p.buildNotedFlowRow(pal, cardKey, txt.offerOfferedPrefix, title, txt.offerChoiceNew)
		case domain.ProposalOfferDeclined:
			p.buildNotedFlowRow(pal, cardKey, txt.offerOfferedPrefix, title, txt.offerChoiceHere)
		case domain.ProposalInherited:
			p.buildNotedFlowRow(pal, cardKey, txt.cardNotedPrefix, title, txt.cardInheritedNote)
		case domain.ProposalWithdrawn:
			p.buildNotedFlowRow(pal, cardKey, txt.cardNotedPrefix, title, txt.cardWithdrawnBadge)
		case domain.ProposalDismissed:
			p.buildNotedFlowRow(pal, cardKey, txt.cardNotedPrefix, title, txt.cardDismissedBadge)
		case domain.ProposalExpired:
			p.buildNotedFlowRow(pal, cardKey, txt.cardNotedPrefix, title, txt.cardExpiredBadge)
		default:
			if len(req.Details) == 0 && prop.Initiation != domain.InitiationOwnInitiative {
				if req.BuildFallback != nil {
					req.BuildFallback()
				}
				return
			}
			p.buildPendingSpawnCard(pal, m, txt, cardKey, req.SessionID, prop)
		}
	})
}

// buildPendingSpawnCard 对齐 Electron proposal.frame + plume-spawn-card：最大 420px 宽、30% 卡底、右上角收起 X 与底部单排动作。
func (p *Plugin) buildPendingSpawnCard(pal theme.Palette, m locales.Messages, txt uiStrings, cardKey, sessionID string, prop domain.Proposal) {
	draft := p.ensureCardDraft(sessionID+":"+prop.ToolCallID, prop.UseWorktree)
	draftRev := draft.ensureRev()
	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion())
	showWT := p.canShowWorktreeOption(sessionID)
	if !showWT {
		draft.useWorktree = false
	}

	title := strings.TrimSpace(prop.Title)
	if title == "" {
		title = txt.cardWritingPrefix
	}
	desc := strings.TrimSpace(prop.Summary)

	ui.Box().Key(cardKey).Style(
		s.Width(s.Fill), s.MaxWidth(420), s.Radius(pal.RCard),
		s.Background(pal.Card.Alpha(0.30)), s.BorderWidth(1), s.BorderColor(pal.Line),
		s.Padding(10, 12),
	).Children(func() {
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			// 1. 头部：SquarePen 图标 + 标题（右侧让出 24px 给右上角收起图标按钮）。
			ui.Row().Style(s.Width(s.Fill), s.Padding(0, 24, 0, 0), s.Align(s.Start), s.Gap(6)).Children(func() {
				ui.Icon(icons.SquarePen).Style(s.Width(14), s.Height(14), s.Margin(3, 0, 0, 0), s.TextColor(pal.InkMuted), s.NoShrink(true))
				ui.Text(title).Style(
					s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium),
					s.TextColor(pal.Ink), s.Grow(1), s.MinWidth(0),
				)
			})

			// 2. 说明文字（至多三行）。
			if desc != "" {
				ui.Text(desc).Style(
					s.Margin(2, 0, 0, 0), s.FontSize(theme.FontCaption), s.LineHeight(1.45),
					s.TextColor(pal.InkMuted), s.MaxLines(3),
				)
			}

			// 3. 内联启动错误提示（绝不静默吞错）。
			ui.Show(func() bool {
				_ = draftRev.Get()
				return draft.errText != ""
			}, func() {
				ui.Text(func() string {
					_ = draftRev.Get()
					return draft.errText
				}).Style(s.Margin(4, 0, 0, 0), s.FontSize(theme.FontCaption), s.TextColor(pal.Danger))
			})

			// 4. 底部单排动作：左为图标态 Worktree 开关，右为紧凑 ModelControls + 无图标「开始」主按钮。
			ui.Row().Style(s.Width(s.Fill), s.Margin(8, 0, 0, 0), s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
				if showWT {
					ui.DynamicOn(draftRev.Get, func(uint64) {
						buildWorktreeIconToggle(pal, txt, cardKey+"-wt", draft.useWorktree, draft.starting, func(on bool) {
							draft.useWorktree = on
							draft.bump()
						})
					})
				}
				ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Justify(s.End), s.Align(s.Center), s.Gap(4)).Children(func() {
					p.buildCompactModelControls(pal, m, txt, cardKey, draft, reduced, false)
					ui.DynamicOn(draftRev.Get, func(uint64) {
						startLabel := txt.cardStartBtn
						if draft.starting {
							startLabel = txt.cardStartingBtn
						}
						buildSpawnActionBtn(pal, spawnBtnSpec{
							key:      cardKey + "-start",
							label:    startLabel,
							tooltip:  txt.cardStartTip,
							height:   26,
							fontSize: 13,
							primary:  true,
							disabled: draft.starting || !prop.CanStart(),
							onClick: func() {
								p.startProposalFromCard(sessionID, prop, draft)
							},
						})
					})
				})
			})
		})

		// 右上角绝对定位收起 X 按钮（对齐 Electron spawn-session.css top:10px right:8px）。
		ui.Box().Style(s.Position(s.Absolute), s.Top(10), s.Right(8)).Children(func() {
			ui.DynamicOn(draftRev.Get, func(uint64) {
				action.IconButton(pal, action.IconSpec{
					Key:        cardKey + "-dismiss",
					Icon:       icons.Close,
					Label:      txt.cardDismissTip,
					Tooltip:    txt.cardDismissTip,
					Size:       20,
					IconSize:   12,
					Radius:     pal.RSM,
					Disabled:   draft.starting,
					ShrinkZero: true,
					OnClick: func() {
						p.svc.Dismissed().Add(prop.ID)
						if prop.ToolCallID != "" && prop.ToolCallID != prop.ID {
							p.svc.Dismissed().Add(prop.ToolCallID)
						}
						p.requestRepaint()
					},
				})
			})
		})
	})
}

func buildWorktreeIconToggle(pal theme.Palette, txt uiStrings, key string, on, disabled bool, onChange func(bool)) {
	tip := txt.worktreeOffTip
	fg, hoverFg := pal.InkFaint, pal.Ink
	bg, hoverBg := s.Transparent, pal.CardHover
	if on {
		tip = txt.worktreeOnTip
		fg, hoverFg = pal.Accent, pal.Accent
		bg, hoverBg = pal.AccentDim, pal.Accent.Alpha(0.15)
	}
	attrs := []s.Attr{
		s.Width(26), s.Height(26), s.Radius(pal.RBtn),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Background(bg),
	}
	if !disabled {
		attrs = append(attrs,
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(hoverBg)),
			s.Focused(s.Background(hoverBg)),
			s.Pressed(s.Background(pal.Elevated)),
		)
	}
	btn := ui.ButtonBase().Key(key).Group().Style(attrs...).Label(txt.cardWorktreeLabel).Tooltip(tip).Disabled(disabled)
	icAttrs := []s.Attr{s.Width(16), s.Height(16), s.TextColor(fg)}
	if !disabled && !on {
		icAttrs = append(icAttrs, s.GroupHover(s.TextColor(hoverFg)), s.GroupFocusWithin(s.TextColor(hoverFg)))
	}
	pal.Hover(btn).Children(func() {
		ui.Icon(icons.GitFork).Style(icAttrs...)
	})
	if !disabled {
		btn.OnClick(func() { onChange(!on) })
	}
}

func (p *Plugin) buildHandOffCard(pal theme.Palette, txt uiStrings, req stateplugins.ToolCardReq) {
	if !req.Done || req.Pending || req.IsError {
		if req.BuildFallback != nil {
			req.BuildFallback()
		}
		return
	}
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
	if targetID == "" {
		if req.BuildFallback != nil {
			req.BuildFallback()
		}
		return
	}
	if det.Title == "" {
		det.Title = txt.handOffTitle
	}
	panePfx := ""
	if pid := strings.TrimSpace(req.PaneID); pid != "" {
		panePfx = pid + "-"
	}
	cardKey := "handoff-card-" + panePfx + req.SessionID + "-" + req.CallID
	p.buildStartedFlowRow(pal, txt, cardKey, txt.handOffTitle, det.Title, targetID)
}

func (p *Plugin) startProposalFromCard(originSessionID string, prop domain.Proposal, draft *cardDraftState) {
	if !prop.CanStart() || draft.starting {
		return
	}
	draft.starting = true
	draft.errText = ""
	draft.bump()
	modelID, effort, useWT := draft.modelID, draft.thinkingEffort, draft.useWorktree && p.canShowWorktreeOption(originSessionID)

	run := func(async bool) {
		_, err := p.svc.StartProposal(p.lifeContext(), originSessionID, prop, modelID, effort, useWT)
		apply := func() {
			draft.starting = false
			if err != nil {
				draft.errText = err.Error()
			}
			draft.bump()
		}
		if async {
			p.dispatchUI(apply)
		} else {
			apply()
		}
		if err != nil {
			p.notifyToast(err.Error(), true)
			p.requestRepaint()
			return
		}
		// 对齐 Electron：点「开始」留在原对话不动，卡片就地缩成 Started 过程行并由输入框上方监控条跟进进度。
		p.requestRepaint()
	}

	if p.app != nil && p.app.RT.HasDispatch() {
		p.app.RT.Spawn(func() { run(true) })
		return
	}
	run(false)
}

func (p *Plugin) ensureCardDraft(key string, defaultWT bool) *cardDraftState {
	st := p.cardOpts[key]
	if st == nil {
		st = &cardDraftState{
			initialized: true,
			useWorktree: defaultWT,
		}
		p.cardOpts[key] = st
	}
	return st
}
