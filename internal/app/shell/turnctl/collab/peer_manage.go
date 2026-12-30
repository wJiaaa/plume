// peer_manage.go 实现跨会话互通的三项轻治理操作（PeerSearch / PeerStop / PeerDetach）及纯快照转换辅助。
package collab

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/delivery/peer"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

const (
	peerSearchMaxSessions = 30
	peerSearchTailRecords = 400
	peerSearchMaxHits     = 20
)

// PeerSearchRequest 描述跨可见同伴会话关键词搜索参数。
type PeerSearchRequest struct {
	Query  string
	Linked bool
	Limit  int
}

// PeerSearchHit 描述跨会话搜索的单条命中摘录。
type PeerSearchHit struct {
	SessionID     string
	Address       string
	Title         string
	Seq           int
	Role          string
	Snippet       string
	CreatedAtUnix int64
	Linked        bool
}

// PeerSearchResult 描述跨会话搜索汇总结果。
type PeerSearchResult struct {
	Query           string
	ScannedSessions int
	Hits            []PeerSearchHit
	Truncated       bool
}

// PeerStopRequest 描述直属来源会话停止运行中派生会话的请求。
type PeerStopRequest struct {
	To     string
	TurnID string
	Reason string
}

// PeerStopResult 描述停止派生会话的执行结果。
type PeerStopResult struct {
	SessionID   string
	Address     string
	Stopped     bool
	AlreadyIdle bool
	TurnID      string
	Reason      string
}

// PeerDetachRequest 描述解绑独立工作树派生会话的请求。
type PeerDetachRequest struct {
	To string
}

// PeerDetachResult 描述解绑派生会话的结果。
type PeerDetachResult struct {
	SessionID           string
	Address             string
	DetachedFrom        string
	ForkedFromPreserved bool
}

// PeerSearch 在可见同伴会话最新 30 个会话尾部 400 条记录中执行脱敏关键词检索。
func (s *Service) PeerSearch(ctx context.Context, callerSessionID string, req PeerSearchRequest) (PeerSearchResult, error) {
	store := s.store()
	if store == nil {
		return PeerSearchResult{}, fmt.Errorf("%w: session store is not configured", ErrUnsupported)
	}
	query := strings.TrimSpace(req.Query)
	terms := peer.SplitQueryTerms(query)
	if len(terms) == 0 {
		return PeerSearchResult{}, fmt.Errorf("%w: peer search requires non-empty query", ErrInvalidArgument)
	}
	if req.Limit < 0 {
		return PeerSearchResult{}, fmt.Errorf("%w: limit must be non-negative", ErrInvalidArgument)
	}
	limit := req.Limit
	if limit == 0 || limit > peerSearchMaxHits {
		limit = peerSearchMaxHits
	}
	self, all, err := s.resolvePeerCaller(ctx, store, callerSessionID)
	if err != nil {
		return PeerSearchResult{}, err
	}
	selfSnap := SummaryToPeerSnapshot(self)
	allSnaps, _ := summariesToPeerSnapshots(all)
	linkedGroup := peer.LinkedGroup(selfSnap, allSnaps)
	linkedSet := peer.LinkedSet(selfSnap, allSnaps)

	var candidates []peer.SessionSnapshot
	if req.Linked {
		for _, item := range linkedGroup {
			if item.ID != self.ID {
				candidates = append(candidates, item)
			}
		}
	} else {
		candidates = peer.VisiblePeers(ctx, selfSnap, allSnaps, linkedSet, s.commonDirFn())
	}
	slices.SortStableFunc(candidates, func(a, b peer.SessionSnapshot) int {
		return cmp.Or(cmp.Compare(b.UpdatedAt, a.UpdatedAt), cmp.Compare(b.CreatedAt, a.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	truncated := false
	if len(candidates) > peerSearchMaxSessions {
		candidates = candidates[:peerSearchMaxSessions]
		truncated = true
	}

	homeDir, _ := os.UserHomeDir()
	san := peerTextSanitizer()
	hits := make([]PeerSearchHit, 0, min(limit, len(candidates)*2))
	scanned := 0
	for _, cand := range candidates {
		if err := ctx.Err(); err != nil {
			return PeerSearchResult{}, err
		}
		scanned++
		recs, rErr := store.RecordsTail(ctx, cand.ID, peerSearchTailRecords)
		if rErr != nil {
			if ctx.Err() != nil {
				return PeerSearchResult{}, ctx.Err()
			}
			continue
		}
		sameWS := peer.SameWorkspace(ctx, selfSnap, cand, s.commonDirFn())
		cleanTitle := peer.SanitizeTitle(cand.Title, sameWS, homeDir, san)
		sanitizeBody := peer.BuildRecordSanitizer(sameWS, homeDir, san)
		for i := len(recs) - 1; i >= 0; i-- {
			if err := ctx.Err(); err != nil {
				return PeerSearchResult{}, err
			}
			ent, ok := peer.FormatRecord(RecordToPeerSnapshot(recs[i]))
			if !ok {
				continue
			}
			cleanText := strings.TrimSpace(sanitizeBody(ent.Text))
			if cleanText == "" || !peer.TextMatchesAllTerms(cleanText, terms) {
				continue
			}
			snippet := peer.BuildSearchSnippet(cleanText, terms, peer.SearchSnippetMaxRunes)
			snippet = peer.TruncateRunes(sanitizeBody(snippet), peer.SearchSnippetMaxRunes)
			hits = append(hits, PeerSearchHit{
				SessionID: cand.ID, Address: cand.Address(), Title: cleanTitle,
				Seq: ent.Seq, Role: ent.Role, Snippet: snippet,
				CreatedAtUnix: ent.CreatedAtUnix, Linked: linkedSet[cand.ID],
			})
			if len(hits) >= limit {
				return PeerSearchResult{Query: query, ScannedSessions: scanned, Hits: hits, Truncated: true}, nil
			}
		}
	}
	return PeerSearchResult{Query: query, ScannedSessions: scanned, Hits: hits, Truncated: truncated}, nil
}

// PeerStop 校验直属来源治理权、未卡审批与活跃 TurnID 绑定后停止派生会话。
func (s *Service) PeerStop(ctx context.Context, callerSessionID string, req PeerStopRequest) (PeerStopResult, error) {
	store := s.store()
	if store == nil {
		return PeerStopResult{}, fmt.Errorf("%w: session store is not configured", ErrUnsupported)
	}
	to := strings.TrimSpace(req.To)
	if to == "" {
		return PeerStopResult{}, fmt.Errorf("%w: peer stop requires non-empty to", ErrInvalidArgument)
	}
	self, all, err := s.resolvePeerCaller(ctx, store, callerSessionID)
	if err != nil {
		return PeerStopResult{}, err
	}
	peerTriggered := s.isCallerPeerTriggered(self.ID)
	if peerTriggered {
		return PeerStopResult{}, fmt.Errorf("%w: %v", ErrPermissionDenied, peer.ErrGovernancePeerTriggered)
	}
	target, err := s.resolveVisiblePeerTarget(ctx, self, all, to)
	if err != nil {
		return PeerStopResult{}, err
	}
	targetSnap := SummaryToPeerSnapshot(target)
	if err := peer.CanStop(SummaryToPeerSnapshot(self), targetSnap, peerTriggered); err != nil {
		return PeerStopResult{}, mapPeerGovernanceErr(err)
	}
	liveMap := s.peerLiveStatuses(ctx, []string{target.ID})
	live, hasProbe := liveMap[target.ID]
	if !hasProbe && s.peerLiveCallback() == nil && s.app == nil {
		return PeerStopResult{}, fmt.Errorf("%w: peer live status probe is unavailable", ErrUnsupported)
	}
	if live.WaitingApproval {
		return PeerStopResult{}, fmt.Errorf("%w: cannot stop spawned session while waiting for human approval", ErrPermissionDenied)
	}
	reqTurnID, activeTurnID := strings.TrimSpace(req.TurnID), strings.TrimSpace(live.ActiveTurnID)
	if reqTurnID != "" && activeTurnID != "" && reqTurnID != activeTurnID {
		return PeerStopResult{}, fmt.Errorf("%w: target session active turnId changed", ErrInvalidArgument)
	}
	if !live.Running {
		if reqTurnID != "" {
			return PeerStopResult{}, fmt.Errorf("%w: target session is no longer running specified turnId", ErrInvalidArgument)
		}
		return PeerStopResult{
			SessionID: target.ID, Address: targetSnap.Address(), Stopped: false, AlreadyIdle: true, Reason: "already_idle",
		}, nil
	}
	boundTurnID := cmp.Or(reqTurnID, activeTurnID)
	stopped, err := s.StopSessionExpectedTurnSync(ctx, target.ID, boundTurnID)
	if err != nil {
		return PeerStopResult{}, err
	}
	return PeerStopResult{
		SessionID: target.ID, Address: targetSnap.Address(),
		Stopped: stopped, AlreadyIdle: !stopped, TurnID: boundTurnID, Reason: strings.TrimSpace(req.Reason),
	}, nil
}

// PeerDetach 校验直属血缘与独立工作树隔离条件后清除目标派生会话的 SpawnedFrom 绑定（保留 forkedFrom）。
func (s *Service) PeerDetach(ctx context.Context, callerSessionID string, req PeerDetachRequest) (PeerDetachResult, error) {
	store := s.store()
	if store == nil {
		return PeerDetachResult{}, fmt.Errorf("%w: session store is not configured", ErrUnsupported)
	}
	to := strings.TrimSpace(req.To)
	if to == "" {
		return PeerDetachResult{}, fmt.Errorf("%w: peer detach requires non-empty to", ErrInvalidArgument)
	}
	self, all, err := s.resolvePeerCaller(ctx, store, callerSessionID)
	if err != nil {
		return PeerDetachResult{}, err
	}
	peerTriggered := s.isCallerPeerTriggered(self.ID)
	if peerTriggered {
		return PeerDetachResult{}, fmt.Errorf("%w: %v", ErrPermissionDenied, peer.ErrGovernancePeerTriggered)
	}
	var target session.Summary
	if strings.EqualFold(to, "self") || to == self.ID {
		target = self
	} else {
		target, err = s.resolveVisiblePeerTarget(ctx, self, all, to)
		if err != nil {
			return PeerDetachResult{}, err
		}
	}
	targetSnap := SummaryToPeerSnapshot(target)
	originID := targetSnap.SpawnOriginID()
	var originSum session.Summary
	if originID != "" {
		for _, item := range all {
			if item.ID == originID {
				originSum = item
				break
			}
		}
		if originSum.ID == "" {
			if fetched, gErr := store.Get(ctx, originID); gErr == nil {
				originSum = fetched
			}
		}
	}
	checkout := s.buildPeerCheckoutInfo(originSum, target)
	if err := peer.CanDetach(SummaryToPeerSnapshot(self), targetSnap, peerTriggered, checkout); err != nil {
		return PeerDetachResult{}, mapPeerGovernanceErr(err)
	}
	updated, err := store.ClearSpawnedFrom(ctx, target.ID)
	if err != nil {
		return PeerDetachResult{}, err
	}
	if rep := s.spawnedReports(); rep != nil {
		rep.ForgetSession(target.ID)
	}
	s.syncPeerDetachedUI(updated, originID)
	return PeerDetachResult{
		SessionID:           updated.ID,
		Address:             SummaryToPeerSnapshot(updated).Address(),
		DetachedFrom:        originID,
		ForkedFromPreserved: strings.TrimSpace(updated.ForkedFrom) != "",
	}, nil
}

func (s *Service) syncPeerDetachedUI(updated session.Summary, originID string) {
	if s == nil || s.app == nil || s.rt == nil || strings.TrimSpace(updated.ID) == "" {
		return
	}
	sid, updatedAt := updated.ID, updated.UpdatedAt
	origin := strings.TrimSpace(originID)
	// PeerDetach 运行在后台工具/网关协程，必须经 RT.Dispatch 回主线程更新内存摘要与响应式信号。
	s.rt.Dispatch(func() {
		s.app.PatchSessionSummary(sid, func(sum *session.Summary) {
			sum.SpawnedFromMeta = nil
			if updatedAt > 0 {
				sum.UpdatedAt = updatedAt
			}
		})
		s.app.SidebarSignals().BumpSessions()
		if sig := s.app.SessionSignal(sid); sig != nil {
			sig.BumpMeta()
		}
		if origin != "" {
			if sig := s.app.SessionSignal(origin); sig != nil {
				sig.BumpMeta()
			}
		}
		s.app.NotifyPopoutWindows()
	})
}

func (s *Service) isCallerPeerTriggered(sessionID string) bool {
	causes := s.causeTracker()
	if causes == nil || strings.TrimSpace(sessionID) == "" {
		return false
	}
	cause, ok := causes.Current(sessionID)
	return ok && cause.By == delivery.CausePeer
}

func (s *Service) buildPeerCheckoutInfo(origin, target session.Summary) peer.CheckoutInfo {
	oRoot, oCWD := s.lookupManagedWorktree(origin.ID)
	tRoot, tCWD := s.lookupManagedWorktree(target.ID)
	return peer.CheckoutInfo{
		OriginCWD: origin.CWD, TargetCWD: target.CWD,
		OriginWorktreeRoot: oRoot, OriginWorktreeCWD: oCWD,
		TargetWorktreeRoot: tRoot, TargetWorktreeCWD: tCWD,
	}
}

func (s *Service) lookupManagedWorktree(sessionID string) (string, string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" || s.deps.WorktreeCoord == nil {
		return "", ""
	}
	if snap, ok := s.deps.WorktreeCoord.SnapshotOf(sid); ok {
		if r := strings.TrimSpace(snap.Record.Root); r != "" && !snap.Record.Detached && strings.TrimSpace(snap.Record.Error) == "" {
			return r, strings.TrimSpace(snap.Record.CWD)
		}
	}
	if eng := s.deps.WorktreeCoord.Engine(); eng != nil && eng.Store() != nil {
		if rec, ok, err := eng.Store().GetSession(sid); err == nil && ok {
			if r := strings.TrimSpace(rec.Root); r != "" && !rec.Detached && strings.TrimSpace(rec.Error) == "" {
				return r, strings.TrimSpace(rec.CWD)
			}
		}
	}
	return "", ""
}

// SummaryToPeerSnapshot 将会话摘要投影为 L1 peer.SessionSnapshot（供共享核心与原生协作子包复用）。
func SummaryToPeerSnapshot(s session.Summary) peer.SessionSnapshot {
	snap := peer.SessionSnapshot{
		ID: s.ID, Title: s.Title, ProjectID: s.ProjectID, CWD: s.CWD,
		ParentSessionID: s.ParentSessionID, Owner: s.Owner, ForkedFrom: s.ForkedFrom,
		Archived: s.Archived, PeerInbound: s.PeerInbound, PeerGrants: s.PeerGrants,
		CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
	}
	if s.SpawnedFromMeta != nil {
		snap.SpawnedFrom = &peer.SpawnInfo{
			SessionID: s.SpawnedFromMeta.SessionID, ToolCallID: s.SpawnedFromMeta.ToolCallID,
			CallIn: s.SpawnedFromMeta.CallIn, Name: s.SpawnedFromMeta.Name,
			ReportBack: s.SpawnedFromMeta.ReportBack,
		}
	}
	return snap
}

func summariesToPeerSnapshots(all []session.Summary) ([]peer.SessionSnapshot, map[string]session.Summary) {
	snaps := make([]peer.SessionSnapshot, 0, len(all))
	byID := make(map[string]session.Summary, len(all))
	for _, s := range all {
		snaps = append(snaps, SummaryToPeerSnapshot(s))
		byID[s.ID] = s
	}
	return snaps, byID
}

// RecordToPeerSnapshot 将会话记录投影为 L1 peer.RecordSnapshot（供共享核心与原生协作子包复用）。
func RecordToPeerSnapshot(rec session.Record) peer.RecordSnapshot {
	snap := peer.RecordSnapshot{
		Seq: rec.Seq, Role: rec.Message.Role, Synthetic: rec.Message.Synthetic,
		DisplayText: rec.Message.DisplayText, Timestamp: rec.Message.Timestamp,
	}
	if rec.Peer != nil {
		snap.HasPeerMeta = true
		for _, lt := range rec.Peer.Letters {
			if from := cmp.Or(strings.TrimSpace(lt.FromLabel), strings.TrimSpace(lt.FromSessionID)); from != "" {
				snap.PeerSenders = append(snap.PeerSenders, from)
			}
		}
	}
	if rec.Delivery != nil {
		snap.HasDeliveryMeta = true
		snap.DeliverySummary = rec.Delivery.Summary
	}
	if len(rec.Message.Content) > 0 {
		snap.Parts = make([]peer.RecordPart, 0, len(rec.Message.Content))
		for _, c := range rec.Message.Content {
			snap.Parts = append(snap.Parts, peer.RecordPart{
				Type: c.Type, Text: c.Text, Label: c.Label, Name: c.Name,
				Input: string(c.Input), Result: c.Result, Summary: c.Summary,
			})
		}
	}
	return snap
}

func turnSnapshotToPeerContext(snap delivery.TurnSnapshot) peer.TurnContext {
	senders := make([]string, 0, len(snap.ReadLetters))
	for _, lt := range snap.ReadLetters {
		if from := strings.TrimSpace(lt.FromSessionID); from != "" {
			senders = append(senders, from)
		}
	}
	return peer.TurnContext{
		CauseBy: string(snap.Cause.By), CauseSourceID: snap.Cause.SourceID, ReadFromSenders: senders,
	}
}

func peerStatusLabel(info PeerLiveInfo) (string, string) {
	if info.WaitingApproval {
		return "waiting", "等人"
	}
	if info.Running {
		return "working", "干活"
	}
	return "idle", "闲着"
}

func currentTodoFromRecords(records []session.Record) string {
	msgs := make([]llm.Message, 0, len(records))
	for _, r := range records {
		msgs = append(msgs, r.Message)
	}
	items := workflow.LatestTodoList(msgs)
	if len(items) == 0 {
		return ""
	}
	done := 0
	var active string
	for _, it := range items {
		if it.Status == workflow.TodoCompleted {
			done++
		}
		if active == "" && it.Status == workflow.TodoInProgress {
			active = strings.TrimSpace(it.Content)
		}
	}
	if active != "" {
		return fmt.Sprintf("%s (%d/%d)", active, done, len(items))
	}
	if done == len(items) {
		return fmt.Sprintf("all done (%d/%d)", done, len(items))
	}
	for _, it := range items {
		if it.Status == workflow.TodoPending {
			return fmt.Sprintf("%s (%d/%d)", strings.TrimSpace(it.Content), done, len(items))
		}
	}
	return ""
}

func mapPeerGovernanceErr(err error) error {
	if errors.Is(err, peer.ErrNotSpawned) {
		return fmt.Errorf("%w: %v", ErrInvalidArgument, err)
	}
	return fmt.Errorf("%w: %v", ErrPermissionDenied, err)
}

func (s *Service) loadPeerListLiveStatuses(ctx context.Context, selfID string, page []peer.SessionSnapshot, skip bool) map[string]PeerLiveInfo {
	if skip || (len(page) == 0 && s.peerLiveCallback() == nil) {
		return nil
	}
	ids := make([]string, 0, len(page)+1)
	ids = append(ids, selfID)
	for _, p := range page {
		ids = append(ids, p.ID)
	}
	return s.peerLiveStatuses(ctx, ids)
}

func (s *Service) resolveSelfWorktreeBranch(selfID string, liveMap map[string]PeerLiveInfo) string {
	if branch := strings.TrimSpace(liveMap[selfID].WorktreeBranch); branch != "" {
		return branch
	}
	if s.deps.WorktreeCoord != nil {
		if snap, ok := s.deps.WorktreeCoord.SnapshotOf(selfID); ok {
			return strings.TrimSpace(snap.Record.Branch)
		}
	}
	return ""
}
