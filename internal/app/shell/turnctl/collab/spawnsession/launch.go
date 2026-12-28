// launch.go 实现 plume.spawn-session 的原子派生会话启动、防重入围栏与统一审批队列 Offer 阻塞/裁决流程。
package spawnsession

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"plume/internal/app/shell/turnctl/collab"
	"plume/internal/app/state/extensions/collabdata"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

type launchOverrides struct {
	model         string
	effort        string
	useWT         bool
	toolCallID    string
	separateStep2 bool
}

type launchSpec struct {
	originSessionID string
	originSum       session.Summary
	proposalID      string
	toolCallID      string
	initiation      Initiation
	title           string
	prompt          string
	background      string
	summary         string
	contextMode     ContextMode
	name            string
	useWorktree     bool
	model           string
	thinkingEffort  string
	reportBack      bool
	autoArchive     bool
	callIn          string
	separateStep2   bool
}

// PendingOfferForSession 返回指定会话当前挂起等待决策的另开会话询问快照。
func (m *Module) PendingOfferForSession(sessionID string) (collabdata.OfferView, bool) {
	sid := strings.TrimSpace(sessionID)
	if m == nil || sid == "" {
		return collabdata.OfferView{}, false
	}
	if _, w := m.loadState().offerForSession(sid); w != nil {
		return w.offer, true
	}
	return collabdata.OfferView{}, false
}

// ResolveOffer 结算挂起中的另开会话询问并唤醒阻塞中的 spawn_session 工具调用。
func (m *Module) ResolveOffer(offerID string, dec collabdata.SpawnOfferDecision) (collabdata.OfferView, bool) {
	oid := strings.TrimSpace(offerID)
	if m == nil || oid == "" {
		return collabdata.OfferView{}, false
	}
	var target *offerWaiter
	m.mutate(func(st *runtimeState) bool {
		w := st.pendingOffers[oid]
		if w == nil {
			return false
		}
		target = w
		delete(st.pendingOffers, oid)
		return true
	})
	if target == nil || !target.done.CompareAndSwap(false, true) {
		return collabdata.OfferView{}, false
	}
	select {
	case target.respCh <- dec:
	default:
	}
	m.notifySubscribers()
	return target.offer, true
}

// HotDisable 取消全部挂起中的 Offer 通道，与 *collab.Service.HotDisableModule 配合实现热停用即时收尾。
func (m *Module) HotDisable(_ context.Context) {
	if m == nil {
		return
	}
	var waiters []*offerWaiter
	m.mutate(func(st *runtimeState) bool {
		if len(st.pendingOffers) == 0 {
			return false
		}
		for _, w := range st.pendingOffers {
			waiters = append(waiters, w)
		}
		clear(st.pendingOffers)
		return true
	})
	for _, w := range waiters {
		if w != nil && w.done.CompareAndSwap(false, true) {
			select {
			case w.respCh <- collabdata.SpawnOfferDecision{Action: collabdata.SpawnOfferDismiss}:
			default:
			}
		}
	}
	m.notifySubscribers()
}

func (m *Module) launchSpawnedSession(ctx context.Context, spec launchSpec) (collab.LaunchResult, error) {
	if m == nil || m.svc == nil {
		return collab.LaunchResult{}, fmt.Errorf("%w: collab service unavailable", collab.ErrUnsupported)
	}
	originID := strings.TrimSpace(spec.originSessionID)
	title := strings.TrimSpace(spec.title)
	if originID == "" || title == "" {
		return collab.LaunchResult{}, fmt.Errorf("%w: originSessionId and title are required", collab.ErrInvalidArgument)
	}
	name := DeriveSpawnName(spec.name, title)
	if name != "" && !IsValidSpawnName(name) {
		return collab.LaunchResult{}, fmt.Errorf("%w: invalid spawn name %q", collab.ErrInvalidArgument, name)
	}
	guardKey := cmp.Or(strings.TrimSpace(spec.proposalID), strings.TrimSpace(spec.toolCallID))
	if guardKey != "" {
		if existingID, busy := m.acquireLaunchFence(spec.proposalID, spec.toolCallID, guardKey); existingID != "" {
			return collab.LaunchResult{SessionID: existingID}, errProposalAlreadyStarted
		} else if busy {
			return collab.LaunchResult{}, errProposalStarting
		}
		defer m.releaseLaunchFence(guardKey)
	}
	originSum := spec.originSum
	if originSum.ID == "" {
		if st := m.sessionStore(); st != nil {
			if fetched, err := st.Get(ctx, originID); err == nil {
				originSum = fetched
			}
		}
	}
	forkFrom := ""
	if spec.contextMode == ContextFork {
		forkFrom = originID
	}
	promptText := strings.TrimSpace(spec.prompt)
	model := strings.TrimSpace(spec.model)
	effort := strings.TrimSpace(spec.thinkingEffort)
	resp, err := m.svc.Launch(ctx, collab.LaunchRequest{
		CallerOwner:        ModuleID,
		ParentSessionID:    originID,
		ProjectID:          originSum.ProjectID,
		CWD:                originSum.CWD,
		Owner:              ModuleID,
		Role:               RoleSpawnedID,
		Kind:               "spawn",
		Title:              title,
		Name:               name,
		Prompt:             promptText,
		StartTurn:          promptText != "",
		Model:              model,
		ThinkingEffort:     effort,
		PinModel:           model != "",
		ForkFromSessionID:  forkFrom,
		UseWorktree:        spec.useWorktree,
		RunWorktreeInit:    spec.useWorktree,
		ReportBack:         spec.reportBack,
		OriginLabel:        cmp.Or(originSum.Title, originID),
		CallIn:             strings.TrimSpace(spec.callIn),
		ToolCallID:         cmp.Or(spec.toolCallID, spec.proposalID),
		Description:        strings.TrimSpace(spec.summary),
		SystemPromptAppend: spawnRoleDuty,
	})
	if err != nil {
		m.recordLaunchFailure(spec.proposalID, spec.toolCallID, err.Error())
		return collab.LaunchResult{}, err
	}
	m.recordLaunchSuccess(spec, resp, title, name, model, effort)
	return resp, nil
}

func (m *Module) awaitOffer(ctx context.Context, toolCallID string, offer collabdata.OfferView) (collabdata.SpawnOfferDecision, error) {
	if offer.OfferID == "" {
		offer.OfferID = newShortID("offer")
	}
	timeout := m.opts.OfferTimeout
	if timeout <= 0 {
		timeout = DefaultOfferTimeout
	}
	if offer.ExpiresAt <= 0 {
		offer.ExpiresAt = m.now().Add(timeout).UnixMilli()
	}
	pendingTrue := true
	offer.Pending = &pendingTrue
	offer.Status = collabdata.ProposalPending

	waiter := &offerWaiter{offer: offer, respCh: make(chan collabdata.SpawnOfferDecision, 1)}
	var superseded *offerWaiter
	m.mutate(func(st *runtimeState) bool {
		if prevID, prev := st.offerForSession(offer.SessionID); prevID != "" {
			superseded = prev
			delete(st.pendingOffers, prevID)
		}
		st.pendingOffers[offer.OfferID] = waiter
		return true
	})
	if superseded != nil && superseded.done.CompareAndSwap(false, true) {
		select {
		case superseded.respCh <- collabdata.SpawnOfferDecision{Action: collabdata.SpawnOfferDecline}:
		default:
		}
	}

	resolveReason := "settled"
	defer func() {
		m.mutate(func(st *runtimeState) bool {
			if st.pendingOffers[offer.OfferID] != waiter {
				return false
			}
			delete(st.pendingOffers, offer.OfferID)
			return true
		})
		_ = m.svc.OfferResolved(context.WithoutCancel(ctx), collab.OfferResolvedRequest{
			OfferID:   offer.OfferID,
			SessionID: offer.SessionID,
			Reason:    resolveReason,
		})
		m.notifySubscribers()
	}()

	// Offer 直入 *collab.Service 统一审批队列（内置 WaitForTrailingReplyReveal 播尾门控与热停用阻断）。
	offerErr := m.svc.OfferPending(ctx, collab.OfferPendingRequest{
		OfferID:         offer.OfferID,
		ToolCallID:      toolCallID,
		SessionID:       offer.SessionID,
		Owner:           ModuleID,
		ToolName:        ToolSpawnSession,
		Title:           offer.Title,
		WaitingText:     locales.In(m.currentLocale()).SpawnOfferWaitingText(),
		ExpiresAtUnixMs: offer.ExpiresAt,
		OnDismiss: func() {
			m.ResolveOffer(offer.OfferID, collabdata.SpawnOfferDecision{Action: collabdata.SpawnOfferDismiss})
		},
	})
	if offerErr != nil {
		resolveReason = "rejected"
		return collabdata.SpawnOfferDecision{Action: collabdata.SpawnOfferDecline}, offerErr
	}
	m.notifySubscribers()
	if m.opts.OnOfferPending != nil {
		m.opts.OnOfferPending(offer)
	}
	rem := time.UnixMilli(offer.ExpiresAt).Sub(m.now())
	if rem <= 0 {
		resolveReason = "expired"
		return collabdata.SpawnOfferDecision{Action: collabdata.SpawnOfferDecline}, errOfferExpired
	}
	tm := time.NewTimer(rem)
	defer tm.Stop()
	select {
	case dec := <-waiter.respCh:
		if dec.Action == collabdata.SpawnOfferDismiss {
			resolveReason = "dismissed"
			return collabdata.SpawnOfferDecision{Action: collabdata.SpawnOfferDecline}, errOfferDismissed
		}
		resolveReason = string(dec.Action)
		return dec, nil
	case <-tm.C:
		resolveReason = "expired"
		return collabdata.SpawnOfferDecision{Action: collabdata.SpawnOfferDecline}, errOfferExpired
	case <-ctx.Done():
		resolveReason = "cancelled"
		return collabdata.SpawnOfferDecision{Action: collabdata.SpawnOfferDecline}, ctx.Err()
	}
}

func (m *Module) cancelOffersForSession(sid string) {
	var target *offerWaiter
	m.mutate(func(st *runtimeState) bool {
		oid, w := st.offerForSession(sid)
		if oid == "" {
			return false
		}
		target = w
		delete(st.pendingOffers, oid)
		return true
	})
	if target != nil && target.done.CompareAndSwap(false, true) {
		select {
		case target.respCh <- collabdata.SpawnOfferDecision{Action: collabdata.SpawnOfferDismiss}:
		default:
		}
	}
}

func (m *Module) acquireLaunchFence(proposalID, toolCallID, guardKey string) (string, bool) {
	var existingID string
	var busy bool
	m.mutate(func(st *runtimeState) bool {
		if existing := cmp.Or(st.startedByProposal[proposalID], st.startedByProposal[toolCallID]); existing != "" {
			existingID = existing
			return false
		}
		if st.startingProposals[guardKey] {
			busy = true
			return false
		}
		st.startingProposals[guardKey] = true
		return true
	})
	return existingID, busy
}

func (m *Module) releaseLaunchFence(guardKey string) {
	m.mutate(func(st *runtimeState) bool {
		if !st.startingProposals[guardKey] {
			return false
		}
		delete(st.startingProposals, guardKey)
		return true
	})
}

func (m *Module) recordLaunchFailure(proposalID, toolCallID, errMsg string) {
	msg := strings.TrimSpace(errMsg)
	if msg == "" {
		return
	}
	changed := false
	m.mutate(func(st *runtimeState) bool {
		for _, k := range []string{strings.TrimSpace(proposalID), strings.TrimSpace(toolCallID)} {
			if k == "" {
				continue
			}
			prop, ok := st.proposals[k]
			if !ok || prop.Status != collabdata.ProposalPending {
				continue
			}
			prop.ErrorText = msg
			putProposalLocked(st, prop)
			changed = true
		}
		return changed
	})
	if changed {
		m.notifySubscribers()
	}
}

func (m *Module) recordLaunchSuccess(spec launchSpec, resp collab.LaunchResult, title, name, model, effort string) {
	childID := strings.TrimSpace(resp.SessionID)
	linkPropID := strings.TrimSpace(spec.proposalID)
	if spec.separateStep2 && strings.TrimSpace(spec.toolCallID) != "" {
		linkPropID = strings.TrimSpace(spec.toolCallID)
	}
	link := Link{
		ChildSessionID:  childID,
		OriginSessionID: strings.TrimSpace(spec.originSessionID),
		CallIn:          strings.TrimSpace(spec.callIn),
		ProposalID:      linkPropID,
		ToolCallID:      strings.TrimSpace(spec.toolCallID),
		Name:            cmp.Or(resp.Name, name),
		Title:           cmp.Or(resp.Title, title),
		ReportBack:      spec.reportBack,
		AutoArchive:     spec.autoArchive,
		UseWorktree:     spec.useWorktree || strings.TrimSpace(resp.WorktreePath) != "",
		WorktreePath:    strings.TrimSpace(resp.WorktreePath),
		WorktreeBranch:  strings.TrimSpace(resp.WorktreeBranch),
		Model:           cmp.Or(resp.Model, model),
		ThinkingEffort:  effort,
		CreatedAt:       m.now().UnixMilli(),
		Status:          "running",
	}
	m.mutate(func(st *runtimeState) bool {
		st.links[childID] = link
		if tid := strings.TrimSpace(resp.TurnID); tid != "" {
			tr := st.sessions[childID]
			tr.activeTurnID = tid
			st.sessions[childID] = tr
		}
		applyLaunchedProposalsLocked(st, spec, link, childID)
		return true
	})
	m.notifySubscribers()
}

func applyLaunchedProposalsLocked(st *runtimeState, spec launchSpec, link Link, childID string) {
	for _, k := range []string{strings.TrimSpace(spec.proposalID), strings.TrimSpace(spec.toolCallID)} {
		if k == "" {
			continue
		}
		st.startedByProposal[k] = childID
		prop, exists := st.proposals[k]
		if !exists {
			continue
		}
		if spec.separateStep2 && prop.Initiation == string(InitiationOffer) && spec.toolCallID != "" && prop.CallID != spec.toolCallID {
			prop.Status = collabdata.ProposalOfferAccepted
			prop.LaunchedByCallID = spec.toolCallID
			prop.ErrorText = ""
		} else {
			prop.Status = collabdata.ProposalStarted
			prop.StartedSessionID = childID
			prop.ErrorText = ""
			prop.LaunchedByCallID = cmp.Or(spec.toolCallID, prop.CallID)
			prop.WorktreePath = link.WorktreePath
			prop.WorktreeBranch = link.WorktreeBranch
			prop.Model = link.Model
			prop.ThinkingEffort = link.ThinkingEffort
			prop.UseWorktree = link.UseWorktree
		}
		putProposalLocked(st, prop)
	}
}
