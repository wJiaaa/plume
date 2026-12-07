// offers.go 管理 initiation="offer" 的挂起/响应/取消通道、两步法已批准 proposal_id 暂存以及每轮 own_initiative ≤ 3 槽位预留。
package spawnsession

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"plume/internal/core/llm"
	"plume/internal/core/session"
)

// OfferAction 标识用户在主输入框上方 OfferBar 上做出的选择。
type OfferAction string

const (
	OfferAccept   OfferAction = "accept"
	OfferDecline  OfferAction = "decline"
	OfferNeverAsk OfferAction = "never_ask"
	OfferDismiss  OfferAction = "dismiss"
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
	ExpiresAt      int64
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
	s.mu.Lock()
	timeout := s.offerTimeout
	if offer.ExpiresAt == 0 && timeout > 0 {
		offer.ExpiresAt = offer.CreatedAt + timeout.Milliseconds()
	}
	waiter := &offerWaiter{offer: offer, respCh: make(chan OfferDecision, 1)}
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
	if oh, ok := s.host.(OfferApprovalHost); ok {
		oh.OnOfferPending(offer)
	}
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
		notifySettle := !waiter.settledHost
		waiter.settledHost = true
		s.mu.Unlock()
		if notifySettle {
			if oh, ok := s.host.(OfferApprovalHost); ok {
				oh.OnOfferSettled(offer.ID)
			}
			if s.host != nil {
				s.host.OnStateChanged()
			}
		}
	}()

	var timerCh <-chan time.Time
	if offer.ExpiresAt > 0 {
		rem := time.Duration(offer.ExpiresAt-s.Now().UnixMilli()) * time.Millisecond
		if rem <= 0 {
			return OfferDecision{Action: OfferDecline}, ErrOfferExpired
		}
		tm := time.NewTimer(rem)
		defer tm.Stop()
		timerCh = tm.C
	}

	select {
	case dec := <-waiter.respCh:
		if dec.Action == OfferDismiss {
			return OfferDecision{Action: OfferDecline}, ErrOfferDismissed
		}
		return dec, nil
	case <-timerCh:
		return OfferDecision{Action: OfferDecline}, ErrOfferExpired
	case <-ctx.Done():
		return OfferDecision{Action: OfferDecline}, ctx.Err()
	}
}

// PendingOfferByID 按 offerID 返回当前挂起中的 Offer 请求快照。
func (s *Service) PendingOfferByID(offerID string) (PendingOffer, bool) {
	id := strings.TrimSpace(offerID)
	if s == nil || id == "" {
		return PendingOffer{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if w := s.pendingOffers[id]; w != nil && !w.done {
		return w.offer, true
	}
	return PendingOffer{}, false
}

// CancelOfferByID 按 offerID 取消挂起中的 Offer（由宿主审批队列取消或会话关闭触发），使等待方以未作答收尾。
func (s *Service) CancelOfferByID(offerID string) bool {
	return s.ResolveOffer(offerID, OfferDecision{Action: OfferDismiss})
}

// PendingOfferFor 返回指定会话当前挂起在输入框上方的 Offer 请求快照。
func (s *Service) PendingOfferFor(sessionID string) (PendingOffer, bool) {
	sid := strings.TrimSpace(sessionID)
	if s == nil || sid == "" {
		return PendingOffer{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if oid := s.sessionOfferID[sid]; oid != "" {
		if w := s.pendingOffers[oid]; w != nil && !w.done {
			return w.offer, true
		}
	}
	return PendingOffer{}, false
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
	notifySettle := !w.settledHost
	w.settledHost = true
	delete(s.pendingOffers, w.offer.ID)
	if s.sessionOfferID[w.offer.SessionID] == w.offer.ID {
		delete(s.sessionOfferID, w.offer.SessionID)
	}
	s.mu.Unlock()

	select {
	case w.respCh <- dec:
	default:
	}
	if notifySettle {
		if oh, ok := s.host.(OfferApprovalHost); ok {
			oh.OnOfferSettled(w.offer.ID)
		}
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

func (s *Service) lookupAcceptedOfferLocked(sessionID, proposalID string) (acceptedOffer, bool) {
	acc, ok := s.acceptedOffers[proposalID]
	if !ok {
		return acceptedOffer{}, false
	}
	if sessionID != "" && strings.TrimSpace(acc.SessionID) != "" && strings.TrimSpace(acc.SessionID) != sessionID {
		return acceptedOffer{}, false
	}
	return acc, true
}

func (s *Service) peekAcceptedOffer(sessionID, proposalID string) (acceptedOffer, bool) {
	pid, sid := strings.TrimSpace(proposalID), strings.TrimSpace(sessionID)
	if pid == "" {
		return acceptedOffer{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lookupAcceptedOfferLocked(sid, pid)
}

func (s *Service) consumeAcceptedOffer(sessionID, proposalID string) (acceptedOffer, bool) {
	pid, sid := strings.TrimSpace(proposalID), strings.TrimSpace(sessionID)
	if pid == "" {
		return acceptedOffer{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	acc, ok := s.lookupAcceptedOfferLocked(sid, pid)
	if !ok {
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

// CountOwnInitiativeInCurrentTurn 统计最近一轮人类或同级会话发言后已发出的 own_initiative 建议卡数量。
// 跳过后台送达（Delivery）与插件/父会话注入记录，且不把带 proposal_id 启动旧提议的调用计入建议配额。
func CountOwnInitiativeInCurrentTurn(records []session.Record) int {
	startIdx := 0
	for i := len(records) - 1; i >= 0; i-- {
		rec := records[i]
		m := rec.Message
		if m.Role == llm.RoleUser && !m.Synthetic && !m.IsToolResultOnly() &&
			rec.Delivery == nil && rec.Origin != "plugin" && rec.Origin != "parent" {
			startIdx = i + 1
			break
		}
	}
	resErr := map[string]bool{}
	resDetails := map[string]SpawnToolDetails{}
	for i := startIdx; i < len(records); i++ {
		for _, p := range records[i].Message.Content {
			if p.Type != "tool_result" || p.ToolUseID == "" {
				continue
			}
			if p.IsError {
				resErr[p.ToolUseID] = true
				continue
			}
			if len(p.Details) > 0 {
				var det SpawnToolDetails
				if json.Unmarshal(p.Details, &det) == nil {
					resDetails[p.ToolUseID] = det
				}
			}
		}
	}
	count := 0
	for i := startIdx; i < len(records); i++ {
		for _, p := range records[i].Message.Content {
			if p.Type != "tool_use" || p.Name != ToolSpawnSession || resErr[p.ID] {
				continue
			}
			if det, hasDet := resDetails[p.ID]; hasDet {
				if det.Initiation == InitiationOwnInitiative && det.StartedSessionID == "" && det.Status == string(ProposalPending) {
					count++
				}
				continue
			}
			var in struct {
				Initiation InitiationKind `json:"initiation"`
				ProposalID string         `json:"proposal_id"`
			}
			if json.Unmarshal(p.Input, &in) == nil && in.Initiation == InitiationOwnInitiative && strings.TrimSpace(in.ProposalID) == "" {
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
