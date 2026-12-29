// peer_inbox.go 实现零互斥锁的跨会话待审来信（awaiting）内建审批接入、驱逐重浮现保护与切档重判。
package collab

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/prompt"
	"plume/internal/infra/locales"
)

const peerLetterApprovalIDPrefix = "peer-letter:"

type peerInboxCard struct {
	letterID   string
	sessionID  string
	approvalID string
	respCh     chan agent.ApprovalDecision
	evicted    atomic.Bool
}

func peerLetterApprovalID(letterID string) string {
	return peerLetterApprovalIDPrefix + strings.TrimSpace(letterID)
}

func peerInboxReasonText(reason string) string {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "mode_upgraded":
		return locales.PeerInboxApprovalReasonUpgraded()
	case "policy_hold":
		return locales.PeerInboxApprovalReasonHold()
	default:
		return locales.PeerInboxApprovalReasonParity()
	}
}

// SyncAwaitingLetters 将 LetterLedger 中全部处于 awaiting 状态的待审来信同步浮现到内建审批队列。
func (s *Service) SyncAwaitingLetters() {
	ledger := s.letterLedger()
	if ledger == nil {
		return
	}
	for _, rec := range ledger.AwaitingAll() {
		s.surfaceAwaitingLetter(rec)
	}
}

// SyncAwaitingForSession 将指定收件会话当前处于 awaiting 状态的来信浮现或重挂至内建审批队列。
func (s *Service) SyncAwaitingForSession(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	ledger := s.letterLedger()
	if sid == "" || ledger == nil {
		return
	}
	for _, rec := range ledger.AwaitingForSession(sid) {
		s.surfaceAwaitingLetter(rec)
	}
}

func (s *Service) surfaceAwaitingLetter(rec delivery.LetterReceipt) {
	if s == nil || s.app == nil || s.rt == nil || s.rt.Collab == nil || rec.Fate != delivery.LetterAwaiting {
		return
	}
	letterID := strings.TrimSpace(rec.Letter.ID)
	toSID := strings.TrimSpace(rec.Letter.ToSessionID)
	if letterID == "" || toSID == "" {
		return
	}
	entry := &peerInboxCard{
		letterID:   letterID,
		sessionID:  toSID,
		approvalID: peerLetterApprovalID(letterID),
		respCh:     make(chan agent.ApprovalDecision, 1),
	}
	if _, loaded := s.peerCards.LoadOrStore(letterID, entry); loaded {
		return
	}

	rawFrom := cmp.Or(strings.TrimSpace(rec.Letter.FromLabel), strings.TrimSpace(rec.Letter.FromSessionID))
	fromLabel := prompt.SanitizePeerLabel(rawFrom)
	detail := prompt.SanitizePeerText(strings.TrimSpace(rec.Letter.Text))
	preview := detail
	if nl := strings.IndexByte(preview, '\n'); nl >= 0 {
		preview = strings.TrimSpace(preview[:nl])
	}
	if runes := []rune(preview); len(runes) > 140 {
		preview = string(runes[:140]) + "…"
	}
	reasonCode := rec.Reason

	rt := s.rt
	rt.PostUI(func() {
		if s.app == nil || entry.evicted.Load() {
			return
		}
		if sum, found := s.app.FindSession(toSID); found && sum.Archived {
			entry.evicted.Store(true)
			s.peerCards.CompareAndDelete(letterID, entry)
			select {
			case entry.respCh <- agent.ApprovalDecision{Verdict: agent.VerdictRejudge}:
			default:
			}
			return
		}
		displayFrom := fromLabel
		if displayFrom == "" {
			displayFrom = locales.PeerLetterLinkedSession()
		}
		title := locales.PeerInboxApprovalTitle(displayFrom)
		pa := &state.PendingApproval{
			Kind: statewf.RequestKindApproval,
			Req: agent.ApprovalRequest{
				ID:           entry.approvalID,
				SessionID:    toSID,
				ToolName:     delivery.PeerLetterApprovalTool,
				Title:        title,
				Summary:      preview,
				Reason:       peerInboxReasonText(reasonCode),
				Detail:       detail,
				MustAskHuman: true,
				AllowAlways:  false,
			},
			RespCh:        entry.respCh,
			AllowFeedback: false,
			OnDismiss: func() {
				// 视图释放或切会话触发的驱逐保留 awaiting 状态，先释放槽位以便会话重开时即时重挂。
				entry.evicted.Store(true)
				s.peerCards.CompareAndDelete(letterID, entry)
			},
		}
		s.app.AgentRuntime.Approvals = slices.DeleteFunc(s.app.AgentRuntime.Approvals, func(cur *state.PendingApproval) bool {
			return cur != nil && cur.Req.ID == entry.approvalID
		})
		s.app.AgentRuntime.Approvals = append(s.app.AgentRuntime.Approvals, pa)
		s.app.SyncHumanWaitMetrics(toSID, time.Now())
		s.app.NotifyApprovalDesktop(toSID, entry.approvalID, locales.NotifyDesktopApprovalTitle(), title)
		s.app.SidebarSignals().BumpSessions()
		s.app.BumpApprovals()
		if sig := s.app.SessionSignal(toSID); sig != nil {
			sig.BumpMeta()
		}
	})

	lifeCtx := cmp.Or(rt.LifeCtx, context.Background())
	coord := rt.Collab
	rt.Spawn(func() {
		defer s.peerCards.CompareAndDelete(letterID, entry)
		select {
		case dec := <-entry.respCh:
			if entry.evicted.Load() {
				return
			}
			switch dec.Verdict {
			case agent.VerdictAllowOnce, agent.VerdictAllowAlways:
				coord.ApproveLetter(letterID)
			case agent.VerdictDeny:
				coord.RefuseLetter(letterID, "refused_by_user")
			case agent.VerdictRejudge:
			}
		case <-lifeCtx.Done():
			return
		}
	})
}

func (s *Service) dismissResolvedPeerCard(letterID string) {
	lid := strings.TrimSpace(letterID)
	if lid == "" || s == nil {
		return
	}
	approvalID := peerLetterApprovalID(lid)
	if raw, ok := s.peerCards.LoadAndDelete(lid); ok {
		if entry, ok := raw.(*peerInboxCard); ok {
			entry.evicted.Store(true)
			select {
			case entry.respCh <- agent.ApprovalDecision{Verdict: agent.VerdictRejudge}:
			default:
			}
		}
	}
	if s.rt == nil {
		return
	}
	s.rt.PostUI(func() {
		if s.app == nil {
			return
		}
		removedSID := ""
		before := len(s.app.AgentRuntime.Approvals)
		s.app.AgentRuntime.Approvals = slices.DeleteFunc(s.app.AgentRuntime.Approvals, func(pa *state.PendingApproval) bool {
			if pa != nil && pa.Req.ID == approvalID {
				removedSID = pa.Req.SessionID
				s.app.ClearCollapsedApprovalID(approvalID)
				return true
			}
			return false
		})
		if len(s.app.AgentRuntime.Approvals) != before {
			if removedSID != "" {
				s.app.SyncHumanWaitMetrics(removedSID, time.Now())
				if sig := s.app.SessionSignal(removedSID); sig != nil {
					sig.BumpMeta()
				}
			}
			s.app.SidebarSignals().BumpSessions()
			s.app.BumpApprovals()
		}
	})
}

func (s *Service) closePeerInboxCards() {
	if s == nil {
		return
	}
	s.peerCards.Range(func(key, value any) bool {
		s.peerCards.Delete(key)
		if entry, ok := value.(*peerInboxCard); ok {
			entry.evicted.Store(true)
			select {
			case entry.respCh <- agent.ApprovalDecision{Verdict: agent.VerdictRejudge}:
			default:
			}
		}
		return true
	})
}

func (s *Service) resolveSessionPolicyAndModeOnUI(sessionID string) (delivery.InboundPolicy, string) {
	if s == nil || s.app == nil {
		return delivery.InboundPolicyModeParity, ""
	}
	sessPolicy := ""
	if sum, ok := s.app.FindSession(sessionID); ok {
		sessPolicy = sum.PeerInbound
	}
	effPolicy := delivery.NormalizeInboundPolicy(sessPolicy)
	var effMode agent.PermissionMode
	if s.turns != nil {
		effMode, _, _ = s.turns.EffectivePermissionForSession(sessionID)
	} else {
		effMode = s.app.Prefs.ResolvedPermissionMode()
	}
	return effPolicy, string(effMode)
}

// RejudgeSessionOnUI 须在 UI 主线程调用：按目标会话最新权限档位重判全部 awaiting 来信。
func (s *Service) RejudgeSessionOnUI(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || s == nil || s.rt == nil || s.rt.Collab == nil {
		return
	}
	effPolicy, effMode := s.resolveSessionPolicyAndModeOnUI(sid)
	s.rt.Collab.RejudgeAwaiting(sid, effPolicy, effMode)
	s.SyncAwaitingForSession(sid)
}

// RejudgeAllAwaitingOnUI 须在 UI 主线程调用：在权限档位变化后，对存在 awaiting 来信的全部会话逐一重判。
func (s *Service) RejudgeAllAwaitingOnUI() {
	ledger := s.letterLedger()
	if s == nil || s.rt == nil || s.rt.Collab == nil || ledger == nil {
		return
	}
	seen := map[string]bool{}
	for _, rec := range ledger.AwaitingAll() {
		sid := strings.TrimSpace(rec.Letter.ToSessionID)
		if sid == "" || seen[sid] {
			continue
		}
		seen[sid] = true
		effPolicy, effMode := s.resolveSessionPolicyAndModeOnUI(sid)
		s.rt.Collab.RejudgeAwaiting(sid, effPolicy, effMode)
	}
	s.SyncAwaitingLetters()
}

func (s *Service) buildLedgerOnChange(isActive func() bool) func(delivery.LetterReceipt) {
	return func(rec delivery.LetterReceipt) {
		if !isActive() {
			return
		}
		if rec.Fate == delivery.LetterAwaiting {
			s.surfaceAwaitingLetter(rec)
		} else {
			s.dismissResolvedPeerCard(rec.Letter.ID)
		}
		s.rt.Dispatch(func() {
			if !isActive() || s.app == nil {
				return
			}
			if sig := s.app.SessionSignal(rec.Letter.FromSessionID); sig != nil {
				sig.BumpMessages()
			}
			if sig := s.app.SessionSignal(rec.Letter.ToSessionID); sig != nil {
				sig.BumpMessages()
			}
			s.app.BumpApprovals()
		})
	}
}

func (s *Service) subscribeHubTruncated(isActive func() bool) func() {
	st := s.store()
	if st == nil {
		return func() {}
	}
	return st.OnTruncated(func(sessionID string, removedToolCallIDs []string) {
		if !isActive() || sessionID == "" {
			return
		}
		if s.rt.Agent != nil {
			s.rt.Agent.ResetRepetitionWatch(sessionID)
		}
		if curHub := s.collabHub(); curHub != nil {
			for _, callID := range removedToolCallIDs {
				if callID != "" {
					curHub.InvalidateItem(sessionID, callID)
				}
			}
		}
	})
}

func (s *Service) clearHubBindings(hub *delivery.CollabHub, ledger *delivery.LetterLedger, releaseControllers func()) {
	if ledger != nil {
		ledger.SetOnChange(nil)
	}
	if hub != nil {
		hub.SetCallbacks(delivery.CollabHubCallbacks{})
	}
	if releaseControllers != nil {
		releaseControllers()
	}
	if s.rt != nil && s.rt.Agent != nil && hub != nil && s.rt.Agent.CollabHub() == hub {
		s.rt.Agent.SetCollabHub(nil)
	}
}

func runAndClearPtr(ptr *atomic.Pointer[func()]) {
	if fn := ptr.Swap(nil); fn != nil && *fn != nil {
		(*fn)()
	}
}

func (s *Service) buildHubCallbacks(isActive func() bool) delivery.CollabHubCallbacks {
	rt := s.rt
	return delivery.CollabHubCallbacks{
		OnWake: func(sessionID string, _ delivery.ReadyKind) {
			if !isActive() || strings.TrimSpace(sessionID) == "" {
				return
			}
			rt.Dispatch(func() {
				if isActive() {
					s.WakeCollabSessionOnUI(sessionID)
				}
			})
		},
		OnAutoWakeLimitHit: func(sessionID string) {
			if !isActive() || strings.TrimSpace(sessionID) == "" {
				return
			}
			rt.Dispatch(func() {
				if !isActive() || s.app == nil {
					return
				}
				title := sessionID
				if s.sessions != nil {
					title = s.sessions.SessionTitleByID(sessionID)
				}
				s.app.PushToast(ui.Toast{
					ID:     "collab-autowake-limit-" + sessionID,
					Type:   "warning",
					Action: locales.AppToastJump(),
					Title:  locales.CollabChainQuotaHitToast(title, delivery.AutoWakeLimit),
					OnAction: func() {
						if isActive() && s.sessions != nil {
							s.sessions.OpenSession(sessionID)
						}
					},
				})
			})
		},
	}
}

// HasAnySectionKey 检查上下文段列表中是否已存在指定键（兼容原插件命名空间前缀），供原生协作子包去重注入。
func HasAnySectionKey(own []prompt.Section, ns string, keys ...string) bool {
	for _, sec := range own {
		for _, k := range keys {
			if sec.ID == k || sec.ID == "plugin/"+ns+"/"+k {
				return true
			}
		}
	}
	return false
}

// ClipContextUTF8 按 UTF-8 字符边界截断上下文片段并清理首尾空白，避免在多字节字符中间截断。
func ClipContextUTF8(s string, maxBytes int) string {
	trimmed := strings.TrimSpace(s)
	if maxBytes <= 0 || len(trimmed) <= maxBytes {
		return trimmed
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(trimmed[cut]) {
		cut--
	}
	return strings.TrimSpace(trimmed[:cut])
}
