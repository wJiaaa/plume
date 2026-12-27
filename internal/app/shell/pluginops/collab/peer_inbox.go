// peer_inbox.go 实现零互斥锁的跨会话待审来信（awaiting）内建审批接入、驱逐重浮现保护与切档重判。
// 核心入口：SyncAwaitingLetters、SyncAwaitingForSession、RejudgeSessionOnUI、RejudgeAllAwaitingOnUI。
package collab

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync/atomic"
	"time"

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

// SyncAwaitingLetters 将 LetterLedger 中全部处于 awaiting 状态的待审来信同步浮现到内建审批队列（用于启动恢复与接线初始化）。
func (h *Host) SyncAwaitingLetters() {
	if h == nil || h.rt == nil || h.rt.Collab == nil || h.rt.Collab.Ledger() == nil {
		return
	}
	for _, rec := range h.rt.Collab.Ledger().AwaitingAll() {
		h.surfaceAwaitingLetter(rec)
	}
}

// SyncAwaitingForSession 将指定收件会话当前处于 awaiting 状态的来信浮现或重挂至内建审批队列（视图驱逐后重开无缝恢复）。
func (h *Host) SyncAwaitingForSession(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || h == nil || h.rt == nil || h.rt.Collab == nil || h.rt.Collab.Ledger() == nil {
		return
	}
	for _, rec := range h.rt.Collab.Ledger().AwaitingForSession(sid) {
		h.surfaceAwaitingLetter(rec)
	}
}

func (h *Host) surfaceAwaitingLetter(rec delivery.LetterReceipt) {
	if h == nil || h.app == nil || h.rt == nil || h.rt.Collab == nil || rec.Fate != delivery.LetterAwaiting {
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
	if _, loaded := h.peerCards.LoadOrStore(letterID, entry); loaded {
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

	rt := h.rt
	rt.PostUI(func() {
		if h.app == nil || entry.evicted.Load() {
			return
		}
		if sum, found := h.app.FindSession(toSID); found && sum.Archived {
			entry.evicted.Store(true)
			h.peerCards.CompareAndDelete(letterID, entry)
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
				// 因为视图释放或切会话触发 DismissApprovalsForSession 属于界面驱逐而非用户拒收，
				// 所以先置位 evicted 并立即释放 peerCards 槽位，保留 awaiting 状态，待会话重开时可即时重挂。
				entry.evicted.Store(true)
				h.peerCards.CompareAndDelete(letterID, entry)
			},
		}
		h.app.AgentRuntime.Approvals = slices.DeleteFunc(h.app.AgentRuntime.Approvals, func(cur *state.PendingApproval) bool {
			return cur != nil && cur.Req.ID == entry.approvalID
		})
		h.app.AgentRuntime.Approvals = append(h.app.AgentRuntime.Approvals, pa)
		h.app.SyncHumanWaitMetrics(toSID, time.Now())
		h.app.NotifyApprovalDesktop(toSID, entry.approvalID, locales.NotifyDesktopApprovalTitle(), title)
		h.app.SidebarSignals().BumpSessions()
		h.app.BumpApprovals()
		if sig := h.app.SessionSignal(toSID); sig != nil {
			sig.BumpMeta()
		}
	})

	lifeCtx := cmp.Or(rt.LifeCtx, context.Background())
	coord := rt.Collab
	rt.Spawn(func() {
		defer h.peerCards.CompareAndDelete(letterID, entry)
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

func (h *Host) dismissResolvedPeerCard(letterID string) {
	lid := strings.TrimSpace(letterID)
	if lid == "" || h == nil {
		return
	}
	approvalID := peerLetterApprovalID(lid)
	if raw, ok := h.peerCards.LoadAndDelete(lid); ok {
		if entry, ok := raw.(*peerInboxCard); ok {
			entry.evicted.Store(true)
			select {
			case entry.respCh <- agent.ApprovalDecision{Verdict: agent.VerdictRejudge}:
			default:
			}
		}
	}
	if h.rt == nil {
		return
	}
	h.rt.PostUI(func() {
		if h.app == nil {
			return
		}
		removedSID := ""
		before := len(h.app.AgentRuntime.Approvals)
		h.app.AgentRuntime.Approvals = slices.DeleteFunc(h.app.AgentRuntime.Approvals, func(pa *state.PendingApproval) bool {
			if pa != nil && pa.Req.ID == approvalID {
				removedSID = pa.Req.SessionID
				h.app.ClearCollapsedApprovalID(approvalID)
				return true
			}
			return false
		})
		if len(h.app.AgentRuntime.Approvals) != before {
			if removedSID != "" {
				h.app.SyncHumanWaitMetrics(removedSID, time.Now())
				if sig := h.app.SessionSignal(removedSID); sig != nil {
					sig.BumpMeta()
				}
			}
			h.app.SidebarSignals().BumpSessions()
			h.app.BumpApprovals()
		}
	})
}

func (h *Host) closePeerInboxCards() {
	if h == nil {
		return
	}
	h.peerCards.Range(func(key, value any) bool {
		h.peerCards.Delete(key)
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

func (h *Host) resolveSessionPolicyAndModeOnUI(sessionID string) (delivery.InboundPolicy, string) {
	if h == nil || h.app == nil {
		return delivery.InboundPolicyModeParity, ""
	}
	sessPolicy := ""
	if sum, ok := h.app.FindSession(sessionID); ok {
		sessPolicy = sum.PeerInbound
	}
	effPolicy := delivery.NormalizeInboundPolicy(sessPolicy)
	var effMode agent.PermissionMode
	if h.turns != nil {
		effMode, _, _ = h.turns.EffectivePermissionForSession(sessionID)
	} else {
		effMode = h.app.Prefs.ResolvedPermissionMode()
	}
	return effPolicy, string(effMode)
}

// RejudgeSessionOnUI 须在 UI 主线程调用：按目标会话最新权限档位重判全部 awaiting 来信。
func (h *Host) RejudgeSessionOnUI(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || h == nil || h.rt == nil || h.rt.Collab == nil {
		return
	}
	effPolicy, effMode := h.resolveSessionPolicyAndModeOnUI(sid)
	h.rt.Collab.RejudgeAwaiting(sid, effPolicy, effMode)
	h.SyncAwaitingForSession(sid)
}

// RejudgeAllAwaitingOnUI 须在 UI 主线程调用：在权限档位变化后，对存在 awaiting 来信的全部会话逐一重判。
func (h *Host) RejudgeAllAwaitingOnUI() {
	if h == nil || h.rt == nil || h.rt.Collab == nil || h.rt.Collab.Ledger() == nil {
		return
	}
	seen := map[string]bool{}
	for _, rec := range h.rt.Collab.Ledger().AwaitingAll() {
		sid := strings.TrimSpace(rec.Letter.ToSessionID)
		if sid == "" || seen[sid] {
			continue
		}
		seen[sid] = true
		effPolicy, effMode := h.resolveSessionPolicyAndModeOnUI(sid)
		h.rt.Collab.RejudgeAwaiting(sid, effPolicy, effMode)
	}
	h.SyncAwaitingLetters()
}
