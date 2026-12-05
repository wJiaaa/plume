// offers.go 管理 initiation="offer" 的挂起/响应/取消通道、两步法已批准 proposal_id 暂存以及每轮 own_initiative ≤ 3 槽位预留。
package spawnsession

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"plume/internal/core/llm"
	"plume/internal/core/session"
)

// OfferAction 标识用户在主输入框上方 OfferBar 上做出的选择。
type OfferAction string

const (
	OfferAccept   OfferAction = "accept"
	OfferDecline  OfferAction = "decline"
	OfferNeverAsk OfferAction = "never_ask"
)

// PendingOffer 描述挂起在主输入框上方等待用户响应的 initiation="offer" 请求。
type PendingOffer struct {
	ID             string
	ToolCallID     string
	SessionID      string
	Title          string
	Prompt         string
	Background     string
	Summary        string
	Context        ContextMode
	Name           string
	UseWorktree    bool
	Model          string
	ThinkingEffort string
	CreatedAt      int64
}

// OfferDecision 携带用户在 OfferBar 上的选择与可选模型/思考档位/worktree 覆写参数。
type OfferDecision struct {
	Action         OfferAction
	Model          string
	ThinkingEffort string
	UseWorktree    *bool
}

// AwaitOffer 挂起一条 initiation="offer" 请求等待用户在 OfferBar 上作答，或随 ctx 取消自动收尾。
func (s *Service) AwaitOffer(ctx context.Context, offer PendingOffer) (OfferDecision, error) {
	if s == nil {
		return OfferDecision{Action: OfferDecline}, ErrHostUnavailable
	}
	if offer.ID == "" {
		offer.ID = newShortID("offer")
	}
	if offer.CreatedAt == 0 {
		offer.CreatedAt = s.Now().UnixMilli()
	}
	waiter := &offerWaiter{offer: offer, respCh: make(chan OfferDecision, 1)}
	s.mu.Lock()
	if prevID := s.sessionOfferID[offer.SessionID]; prevID != "" {
		if prev := s.pendingOffers[prevID]; prev != nil && !prev.done {
			prev.done = true
			select {
			case prev.respCh <- OfferDecision{Action: OfferDecline}:
			default:
			}
		}
		delete(s.pendingOffers, prevID)
	}
	if prev := s.pendingOffers[offer.ID]; prev != nil && prev.offer.SessionID != offer.SessionID {
		offer.ID = newShortID("offer")
		waiter.offer.ID = offer.ID
	}
	s.pendingOffers[offer.ID] = waiter
	s.sessionOfferID[offer.SessionID] = offer.ID
	s.mu.Unlock()
	if s.host != nil {
		s.host.OnStateChanged()
	}

	defer func() {
		s.mu.Lock()
		if cur := s.pendingOffers[offer.ID]; cur == waiter {
			delete(s.pendingOffers, offer.ID)
		}
		if s.sessionOfferID[offer.SessionID] == offer.ID {
			delete(s.sessionOfferID, offer.SessionID)
		}
		s.mu.Unlock()
		if s.host != nil {
			s.host.OnStateChanged()
		}
	}()

	select {
	case dec := <-waiter.respCh:
		return dec, nil
	case <-ctx.Done():
		return OfferDecision{Action: OfferDecline}, ctx.Err()
	}
}

// PendingOfferFor 返回指定会话当前挂起在输入框上方的 Offer 请求快照。
func (s *Service) PendingOfferFor(sessionID string) (PendingOffer, bool) {
	if s == nil || strings.TrimSpace(sessionID) == "" {
		return PendingOffer{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	oid := s.sessionOfferID[strings.TrimSpace(sessionID)]
	if oid == "" {
		return PendingOffer{}, false
	}
	w := s.pendingOffers[oid]
	if w == nil || w.done {
		return PendingOffer{}, false
	}
	return w.offer, true
}

// ResolveOffer 将用户在 OfferBar 上的选择送回等待中的 spawn_session 工具调用。
func (s *Service) ResolveOffer(offerID string, dec OfferDecision) bool {
	if s == nil || strings.TrimSpace(offerID) == "" {
		return false
	}
	s.mu.Lock()
	w := s.pendingOffers[strings.TrimSpace(offerID)]
	if w == nil || w.done {
		s.mu.Unlock()
		return false
	}
	w.done = true
	delete(s.pendingOffers, w.offer.ID)
	if s.sessionOfferID[w.offer.SessionID] == w.offer.ID {
		delete(s.sessionOfferID, w.offer.SessionID)
	}
	s.mu.Unlock()

	select {
	case w.respCh <- dec:
	default:
	}
	if s.host != nil {
		s.host.OnStateChanged()
	}
	return true
}

// CancelOffersForSession 取消并清理指定会话上所有挂起的 Offer。
func (s *Service) CancelOffersForSession(sessionID string) {
	if s == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	sid := strings.TrimSpace(sessionID)
	s.mu.Lock()
	oid := s.sessionOfferID[sid]
	var w *offerWaiter
	if oid != "" {
		w = s.pendingOffers[oid]
		delete(s.pendingOffers, oid)
		delete(s.sessionOfferID, sid)
		if w != nil {
			w.done = true
		}
	}
	s.mu.Unlock()
	if w != nil {
		select {
		case w.respCh <- OfferDecision{Action: OfferDecline}:
		default:
		}
		if s.host != nil {
			s.host.OnStateChanged()
		}
	}
}

func (s *Service) saveAcceptedOffer(proposalID string, acc acceptedOffer) {
	s.mu.Lock()
	if prev, exists := s.acceptedOffers[proposalID]; !exists || prev.SessionID == acc.SessionID {
		s.acceptedOffers[proposalID] = acc
	}
	s.mu.Unlock()
}

func (s *Service) consumeAcceptedOffer(sessionID, proposalID string) (acceptedOffer, bool) {
	pid := strings.TrimSpace(proposalID)
	sid := strings.TrimSpace(sessionID)
	if pid == "" {
		return acceptedOffer{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	acc, ok := s.acceptedOffers[pid]
	if !ok {
		return acceptedOffer{}, false
	}
	if sid != "" && strings.TrimSpace(acc.SessionID) != "" && strings.TrimSpace(acc.SessionID) != sid {
		return acceptedOffer{}, false
	}
	delete(s.acceptedOffers, pid)
	return acc, true
}

// verifyDismissOwnership 校验 proposal_id 归属当前顶层会话且处于可撤回状态，防止跨会话撤回与伪造 ID 灌满 FIFO。
func (s *Service) verifyDismissOwnership(ctx context.Context, sessionID, pid string) error {
	if s.StartedSessionForProposal(pid) != "" {
		return ErrProposalStarted
	}
	if s.host == nil || s.host.Store() == nil {
		return nil
	}
	store := s.host.Store()
	curSum, err := store.Get(ctx, sessionID)
	if err != nil {
		return err
	}
	recs, err := store.Records(ctx, sessionID)
	if err != nil {
		return err
	}
	all, _ := store.List(ctx)
	states := DeriveProposalStates(curSum, recs, all, s.Dismissed(), s.Now())
	prop, ok := states[pid]
	if !ok || (prop.OriginSessionID != "" && prop.OriginSessionID != sessionID) {
		return errors.New("spawnsession: proposal not found in current session")
	}
	if prop.Status == ProposalStarted {
		return ErrProposalStarted
	}
	if prop.Status == ProposalInherited {
		return ErrProposalNotStartable
	}
	return nil
}

func (s *Service) reserveOwnInitiativeSlot(ctx context.Context, sessionID, turnID string) error {
	if strings.TrimSpace(turnID) == "" {
		turnID = "_default"
	}
	recordCount := 0
	if s.host != nil && s.host.Store() != nil {
		if recs, err := s.host.Store().Records(ctx, sessionID); err == nil {
			recordCount = CountOwnInitiativeInCurrentTurn(recs)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	byTurn := s.turnProposals[sessionID]
	if byTurn == nil {
		byTurn = map[string]int{}
		s.turnProposals[sessionID] = byTurn
	}
	cur := max(byTurn[turnID], recordCount)
	if cur >= MaxProposalsPerTurn {
		return ErrProposalLimitReached
	}
	byTurn[turnID] = cur + 1
	return nil
}

// CountOwnInitiativeInCurrentTurn 统计最近一轮用户输入后已发出的 own_initiative 建议卡数量。
func CountOwnInitiativeInCurrentTurn(records []session.Record) int {
	startIdx := 0
	for i := len(records) - 1; i >= 0; i-- {
		m := records[i].Message
		if m.Role == llm.RoleUser && !m.Synthetic && !m.IsToolResultOnly() {
			startIdx = i + 1
			break
		}
	}
	resErr := map[string]bool{}
	for i := startIdx; i < len(records); i++ {
		for _, p := range records[i].Message.Content {
			if p.Type == "tool_result" && p.ToolUseID != "" && p.IsError {
				resErr[p.ToolUseID] = true
			}
		}
	}
	count := 0
	for i := startIdx; i < len(records); i++ {
		for _, p := range records[i].Message.Content {
			if p.Type != "tool_use" || p.Name != ToolSpawnSession || resErr[p.ID] {
				continue
			}
			var in struct {
				Initiation InitiationKind `json:"initiation"`
			}
			if json.Unmarshal(p.Input, &in) == nil && in.Initiation == InitiationOwnInitiative {
				count++
			}
		}
	}
	return count
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
