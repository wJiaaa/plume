// offer.go 承载「要不要另开会话」的询问：问出去立即返回，用户选了、关掉或过期后，把答复投递给会话接着做。
// 核心入口：execOffer（发起）、ResolveOffer（用户答复）、RestoreOffers（重启或解除归档后核对没答复的询问）。
package spawnsession

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"plume/internal/app/shell/turnctl/collab"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// pendingOffer 是一条已经问出去、还没答复的询问。turnID 是提问的那一轮，用户停掉那一轮时询问一并收回。
type pendingOffer struct {
	view   collabdata.OfferView
	callID string
	turnID string
	args   spawnToolArgs
	expiry atomic.Pointer[time.Timer]
}

func (m *Module) execOffer(ctx context.Context, sid, callID string, in spawnToolArgs) agent.ToolOutput {
	if !m.canAutoSpawn(sid) {
		return toolErr("This turn was started by another session's message, not by the person, so you cannot start or offer a session here. Use initiation own_initiative to suggest it instead.")
	}
	if in.Prompt != "" {
		if bad := validateSpawnBriefing(in, false); bad != nil {
			return *bad
		}
	}
	offerID := cmp.Or(callID, newShortID("offer"))
	now := m.now()
	msg := locales.In(collab.ResolveLocale(m.opts.Locale))
	if !m.OffersEnabled() {
		return m.buildOfferDeclinedOutput(ctx, offerID, sid, in.Title, now.UnixMilli(),
			fmt.Sprintf(`The person was not asked: they turned these offers off. Do %q here.`, in.Title),
			msg.SpawnSummaryOffersDisabled())
	}
	timeout := m.opts.OfferTimeout
	if timeout <= 0 {
		timeout = DefaultOfferTimeout
	}
	prop := proposalRecord{SpawnProposalView: collabdata.SpawnProposalView{
		ProposalID:      offerID,
		CallID:          callID,
		OriginSessionID: sid,
		Initiation:      string(InitiationOffer),
		Title:           in.Title,
		Prompt:          in.Prompt,
		Background:      in.Background,
		Summary:         in.Summary,
		Context:         string(in.Context),
		Name:            DeriveSpawnName(in.Name, in.Title),
		UseWorktree:     in.UseWorktree,
		Model:           in.Model,
		ThinkingEffort:  in.ThinkingEffort,
		CreatedAt:       now.UnixMilli(),
		ExpiresAt:       now.Add(timeout).UnixMilli(),
		Status:          collabdata.ProposalOfferWaiting,
	}}
	replaced, err := m.presentOffer(ctx, prop)
	if err != nil {
		return agent.ToolOutput{Content: offerUnansweredText(in.Title), Summary: msg.SpawnSummaryOfferCancelled(), IsError: true}
	}
	content := fmt.Sprintf(`Asked the person whether to do %q in a new session. Nothing has started; their answer arrives here as a new message. Until then, don't start that task or ask about it again. If nothing else is left to do, tell them in one line that you are waiting for their choice and end your turn. If they answer by typing instead, follow that and withdraw the card with dismiss_task (proposal_id %q).`, in.Title, offerID)
	if replaced != "" {
		content += fmt.Sprintf(` Your earlier question about %q was replaced by this one and closed without an answer.`, replaced)
	}
	return agent.ToolOutput{Content: content, Summary: msg.SpawnOfferWaitingText(), Details: m.marshalProposalDetails(ctx, prop, sid)}
}

// presentOffer 登记询问并把卡片推给用户；每个会话同一时刻只留最新一条，旧的收回并返回它的标题。
func (m *Module) presentOffer(ctx context.Context, prop proposalRecord) (string, error) {
	pending := true
	p := &pendingOffer{
		callID: prop.CallID,
		view: collabdata.OfferView{
			OfferID: prop.ProposalID, ProposalID: prop.ProposalID, SessionID: prop.OriginSessionID, Title: prop.Title,
			UseWorktree: prop.UseWorktree, WorktreeSupported: m.WorktreeSupported(ctx, prop.OriginSessionID),
			Model: prop.Model, ThinkingEffort: prop.ThinkingEffort,
			ExpiresAt: prop.ExpiresAt, Pending: &pending, Status: collabdata.ProposalPending,
		},
		args: spawnToolArgs{
			Initiation: InitiationOffer, Title: prop.Title, Prompt: prop.Prompt, Background: prop.Background,
			Summary: prop.Summary, Context: ContextMode(prop.Context), Name: prop.Name,
			UseWorktree: prop.UseWorktree, Model: prop.Model, ThinkingEffort: prop.ThinkingEffort,
		},
	}
	id, sid := p.view.OfferID, p.view.SessionID
	var replaced *pendingOffer
	m.mutate(func(st *runtimeState) bool {
		replaced = nil
		if prev := st.offerForSession(sid); prev != nil && prev.view.OfferID != id {
			replaced = prev
			delete(st.pendingOffers, prev.view.OfferID)
			setProposalStatusLocked(st, prev.view.OfferID, collabdata.ProposalWithdrawn)
		}
		p.turnID = st.sessions[sid].activeTurnID
		st.pendingOffers[id] = p
		putProposalLocked(st, prop)
		return true
	})
	replacedTitle := ""
	if replaced != nil {
		replacedTitle = replaced.view.Title
		m.closeOfferCard(ctx, replaced)
	}
	// 卡片直入 *collab.Service 统一审批队列（内置播尾门控与热停用阻断），登记完就返回，不等用户。
	if err := m.svc.OfferPending(ctx, collab.OfferPendingRequest{
		OfferID:         id,
		ToolCallID:      p.callID,
		SessionID:       sid,
		Owner:           ModuleID,
		ToolName:        ToolSpawnSession,
		Title:           p.view.Title,
		WaitingText:     locales.In(collab.ResolveLocale(m.opts.Locale)).SpawnOfferWaitingText(),
		ExpiresAtUnixMs: p.view.ExpiresAt,
		OnDismiss: func() {
			m.ResolveOffer(id, collabdata.SpawnOfferDecision{Action: collabdata.SpawnOfferDismiss})
		},
	}); err != nil {
		if m.takeOffer(id, withStatus(collabdata.ProposalWithdrawn)) != nil {
			m.closeOfferCard(ctx, p)
		}
		return replacedTitle, err
	}
	p.expiry.Store(time.AfterFunc(max(time.UnixMilli(p.view.ExpiresAt).Sub(m.now()), 0), func() { m.expireOffer(id) }))
	m.notifySubscribers()
	if m.opts.OnOfferPending != nil {
		m.opts.OnOfferPending(p.view)
	}
	return replacedTitle, nil
}

// PendingOfferForSession 返回指定会话当前等待用户选择的另开会话询问快照。
func (m *Module) PendingOfferForSession(sessionID string) (collabdata.OfferView, bool) {
	sid := strings.TrimSpace(sessionID)
	if m == nil || sid == "" {
		return collabdata.OfferView{}, false
	}
	if p := m.loadState().offerForSession(sid); p != nil {
		return p.view, true
	}
	return collabdata.OfferView{}, false
}

// ResolveOffer 记下用户在询问卡上的选择并在后台把答复投递给会话；可在主线程调用，不阻塞。
// 返回 false 表示询问已经答复、过期或收回。
func (m *Module) ResolveOffer(offerID string, dec collabdata.SpawnOfferDecision) (collabdata.OfferView, bool) {
	oid := strings.TrimSpace(offerID)
	if m == nil || oid == "" {
		return collabdata.OfferView{}, false
	}
	p := m.takeOffer(oid, func(prop *proposalRecord) { applyOfferChoice(prop, dec) })
	if p == nil {
		return collabdata.OfferView{}, false
	}
	m.notifySubscribers()
	m.runAsync(func() {
		ctx := m.hydrationCtx(context.Background())
		m.closeOfferCard(ctx, p)
		status, text := m.settleOfferChoice(ctx, p, dec)
		m.deliverOfferAnswer(p, status, text, true, false)
		m.mutate(func(st *runtimeState) bool {
			prop, ok := st.proposals[oid]
			if !ok {
				return false
			}
			prop.AnswerSettling = false
			putProposalLocked(st, prop)
			return true
		})
	})
	return p.view, true
}

func applyOfferChoice(prop *proposalRecord, dec collabdata.SpawnOfferDecision) {
	prop.AnswerSettling = true
	switch dec.Action {
	case collabdata.SpawnOfferAccept:
		prop.Status = collabdata.ProposalOfferAccepted
		if dec.UseWorktree != nil {
			prop.UseWorktree, prop.WorktreeExplicit = *dec.UseWorktree, true
		}
		if dec.HasModelSet {
			prop.Model, prop.ModelExplicit = strings.TrimSpace(dec.Model), true
		}
		if dec.HasEffortSet {
			prop.ThinkingEffort, prop.EffortExplicit = normalizeEffort(dec.ThinkingEffort), true
		}
	case collabdata.SpawnOfferDismiss:
		prop.Status = collabdata.ProposalDismissed
	default:
		prop.Status = collabdata.ProposalOfferDeclined
	}
}

// settleOfferChoice 执行用户的选择，返回询问的最终状态与写给模型的话。
func (m *Module) settleOfferChoice(ctx context.Context, p *pendingOffer, dec collabdata.SpawnOfferDecision) (collabdata.ProposalStatus, string) {
	title := p.view.Title
	switch dec.Action {
	case collabdata.SpawnOfferNeverAsk:
		m.SetOffersEnabled(false)
		return collabdata.ProposalOfferDeclined, fmt.Sprintf(`The person does not want to be asked about separate sessions. Do %q here.`, title)
	case collabdata.SpawnOfferDismiss:
		return collabdata.ProposalDismissed, offerUnansweredText(title)
	case collabdata.SpawnOfferAccept:
		if p.args.Prompt != "" {
			return m.launchAcceptedOffer(ctx, p)
		}
		return collabdata.ProposalOfferAccepted, fmt.Sprintf(`The person wants %q in a new session. Call spawn_session now with proposal_id %q, prompt and background (or context "fork"), then tell them in one line and end your turn.`, title, p.view.OfferID)
	default:
		return collabdata.ProposalOfferDeclined, fmt.Sprintf(`The person wants %q done here. Do it in this conversation.`, title)
	}
}

// launchAcceptedOffer 提问时已经带了完整任务说明的，用户一同意就直接开会话，不用模型再调一次工具。
func (m *Module) launchAcceptedOffer(ctx context.Context, p *pendingOffer) (collabdata.ProposalStatus, string) {
	sid, title := p.view.SessionID, p.view.Title
	prop, _ := m.lookupProposalAny(p.view.OfferID)
	var sum session.Summary
	if store := m.sessionStore(); store != nil {
		// 读不到来源会话时由启动流程自己再查一次并给出错误。
		sum, _ = store.Get(ctx, sid)
	}
	out := m.launchFromTool(ctx, sid, p.callID, sum, p.args, launchOverrides{
		model: prop.Model, effort: prop.ThinkingEffort, useWT: prop.UseWorktree, toolCallID: p.view.OfferID,
	})
	if !out.IsError {
		return collabdata.ProposalStarted, fmt.Sprintf(`The person wants %q in a new session. %s`, title, out.Content)
	}
	m.mutate(func(st *runtimeState) bool {
		cur, ok := st.proposals[p.view.OfferID]
		if !ok {
			return false
		}
		cur.Status, cur.ErrorText = collabdata.ProposalPending, out.Content
		putProposalLocked(st, cur)
		return true
	})
	m.notifySubscribers()
	return collabdata.ProposalPending, fmt.Sprintf(`The person wants %q in a new session, but it did not start: %s. Tell them; they can retry from the card.`, title, out.Content)
}

func (m *Module) expireOffer(offerID string) {
	p := m.takeOffer(offerID, withStatus(collabdata.ProposalExpired))
	if p == nil {
		return
	}
	m.notifySubscribers()
	m.closeOfferCard(m.hydrationCtx(context.Background()), p)
	m.deliverOfferAnswer(p, collabdata.ProposalExpired, offerUnansweredText(p.view.Title), false, false)
}

// closeOffers 收回会话里符合条件的询问，不当作用户的答复。quiet 为真时，等会话下次开轮再告诉模型询问没有结果。
func (m *Module) closeOffers(sid string, status collabdata.ProposalStatus, quiet bool, match func(*pendingOffer) bool) {
	p := m.loadState().offerForSession(sid)
	if p == nil || (match != nil && !match(p)) || m.takeOffer(p.view.OfferID, withStatus(status)) == nil {
		return
	}
	m.notifySubscribers()
	// 停止、归档和删除都由主线程触发，撤卡要等主线程，所以放到后台。
	m.runAsync(func() {
		m.closeOfferCard(m.hydrationCtx(context.Background()), p)
		if quiet {
			m.deliverOfferAnswer(p, status, offerClosedText(p.view.Title), false, true)
		}
	})
}

// OnSessionStopped 在用户停掉一轮时收回那一轮提出的询问；更早的轮次问的不受影响。
func (m *Module) OnSessionStopped(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if m == nil || sid == "" {
		return
	}
	active := m.loadState().sessions[sid].activeTurnID
	m.closeOffers(sid, collabdata.ProposalDismissed, true, func(p *pendingOffer) bool {
		return p.turnID == "" || p.turnID == active
	})
}

// OnSessionTruncated 在提问的那条消息被撤回或改写时收回询问。
func (m *Module) OnSessionTruncated(sessionID string, removedToolCallIDs []string) {
	sid := strings.TrimSpace(sessionID)
	if m == nil || sid == "" || len(removedToolCallIDs) == 0 {
		return
	}
	m.closeOffers(sid, collabdata.ProposalWithdrawn, false, func(p *pendingOffer) bool {
		return p.callID != "" && slices.Contains(removedToolCallIDs, p.callID)
	})
}

// Close 停掉全部询问的到期定时器，避免关停后还触发回调。
func (m *Module) Close() {
	if m == nil {
		return
	}
	for _, p := range m.loadState().pendingOffers {
		if t := p.expiry.Load(); t != nil {
			t.Stop()
		}
	}
}

// takeOffer 原子摘下一条等待中的询问并改写提案状态；已被别处摘走时返回 nil，保证每条询问只结案一次。
func (m *Module) takeOffer(offerID string, settle func(*proposalRecord)) *pendingOffer {
	var taken *pendingOffer
	m.mutate(func(st *runtimeState) bool {
		if taken = st.pendingOffers[offerID]; taken == nil {
			return false
		}
		delete(st.pendingOffers, offerID)
		if prop, ok := st.proposals[offerID]; ok {
			settle(&prop)
			putProposalLocked(st, prop)
		}
		return true
	})
	if taken != nil {
		if t := taken.expiry.Load(); t != nil {
			t.Stop()
		}
	}
	return taken
}

func withStatus(status collabdata.ProposalStatus) func(*proposalRecord) {
	return func(prop *proposalRecord) { prop.Status = status }
}

func setProposalStatusLocked(st *runtimeState, id string, status collabdata.ProposalStatus) {
	if prop, ok := st.proposals[id]; ok {
		prop.Status = status
		putProposalLocked(st, prop)
	}
}

func (m *Module) closeOfferCard(ctx context.Context, p *pendingOffer) {
	// 界面已经关停时撤卡会失败，此时卡片本身也不存在了，忽略即可。
	_ = m.svc.OfferResolved(context.WithoutCancel(ctx), collab.OfferResolvedRequest{OfferID: p.view.OfferID, SessionID: p.view.SessionID})
	m.notifySubscribers()
}

func (m *Module) deliverOfferAnswer(p *pendingOffer, status collabdata.ProposalStatus, text string, byPerson, quiet bool) {
	m.svc.DeliverOfferAnswer(collab.OfferAnswer{
		SessionID: p.view.SessionID, OfferID: p.view.OfferID, ToolCallID: p.callID, Title: p.view.Title,
		Status: status, Text: text, ByPerson: byPerson, Quiet: quiet,
	})
}

func offerUnansweredText(title string) string {
	return fmt.Sprintf(`The person did not choose: the card was dismissed or expired with nobody at the keyboard. Nothing was started. Do %q here, and say in your reply that you asked and got no answer.`, title)
}

func offerClosedText(title string) string {
	return fmt.Sprintf(`Your question about %q closed without an answer and nothing was started. Follow the person's latest message instead of waiting for it.`, title)
}

// RestoreOffers 核对历史里最后一次询问：问过却没有答复记录时，没过期的重新挂出卡片，
// 已经结束的安静补一条结果，让模型不再等下去。应用重启后重新打开会话、解除归档时调用。
func (m *Module) RestoreOffers(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if m == nil || sid == "" || m.sessionStore() == nil {
		return
	}
	m.runAsync(func() {
		ctx := m.hydrationCtx(context.Background())
		store := m.sessionStore()
		sum, err := store.Get(ctx, sid)
		if err != nil || sum.Archived || !isTopLevelSummary(sum) {
			return
		}
		recs, err := store.Records(ctx, sid)
		if err != nil {
			return
		}
		m.ensureSessionHydrated(ctx, sid)
		if id := lastUnansweredOffer(recs, sid); id != "" {
			m.restoreOffer(ctx, sid, id)
		}
	})
}

func (m *Module) restoreOffer(ctx context.Context, sid, offerID string) {
	prop, ok := m.lookupOwnedProposal(sid, offerID)
	if !ok || prop.AnswerSettling || m.loadState().pendingOffers[offerID] != nil || m.svc.OfferAnswerUndelivered(sid, offerID) {
		return
	}
	answer := collab.OfferAnswer{SessionID: sid, OfferID: offerID, ToolCallID: prop.CallID, Title: prop.Title, Quiet: true}
	switch answer.Status = m.effectiveProposalStatus(prop, sid); answer.Status {
	case collabdata.ProposalOfferWaiting:
		// 卡片没能重新挂出时保持原样，下次打开会话再试。
		_, _ = m.presentOffer(ctx, prop)
		return
	case collabdata.ProposalStarted:
		started := m.startedSessionForProposal(offerID)
		answer.Text = fmt.Sprintf(`The person wanted %q in a new session; it was started as %s.`, prop.Title, formatHandle(prop.Name, started))
	default:
		answer.Text = offerClosedText(prop.Title)
	}
	m.svc.DeliverOfferAnswer(answer)
}

// lastUnansweredOffer 返回会话自己最后一次询问的 ID；已经有答复记录或模型自己撤回时返回空串。
// 只看最后一次，因为新询问会顶掉旧的，并在当时就告诉了模型。
func lastUnansweredOffer(recs []session.Record, sid string) string {
	last := ""
	for _, rec := range recs {
		if _, ok := delivery.RecordOfferAnswers(rec)[last]; ok {
			last = ""
		}
		for _, c := range rec.Message.Content {
			if c.Type == "tool_use" && canonicalToolShortName(c.Name) == ToolDismissTask && last != "" && strings.Contains(string(c.Input), last) {
				last = ""
			}
			if c.Type != "tool_result" || len(c.Details) == 0 {
				continue
			}
			var det collabdata.SpawnProposalView
			if json.Unmarshal(c.Details, &det) == nil && det.Status == collabdata.ProposalOfferWaiting && det.OriginSessionID == sid {
				last = cmp.Or(det.ProposalID, c.ToolUseID)
			}
		}
	}
	return last
}
