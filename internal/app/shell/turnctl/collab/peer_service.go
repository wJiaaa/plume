// peer_service.go 实现基于 L1 delivery/peer 的原生跨会话列表、只读分页、发信、回执与脱敏统计入口。
package collab

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"plume/internal/app/state"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/delivery/peer"
	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/session"
)

const (
	peerDefaultListLimit = 50
	peerMaxListLimit     = 200
)

// PeerListRequest 描述同伴会话发现列表查询条件。
type PeerListRequest struct {
	Query  string
	Linked bool
	Offset int
	Limit  int
	// SkipLiveStatus 跳过 UI 线程同步探活与 Todo 扫描，供静态上下文钩子保住 KV 前缀缓存且避免阻塞在 UI 泵上。
	SkipLiveStatus bool
}

// PeerSessionItem 描述单个可见同伴会话的脱敏展示快照。
type PeerSessionItem struct {
	ID            string `json:"id"`
	Address       string `json:"address,omitempty"`
	Name          string `json:"name,omitempty"`
	Title         string `json:"title,omitempty"`
	Linked        bool   `json:"linked,omitempty"`
	Status        string `json:"status,omitempty"`
	StatusLabel   string `json:"statusLabel,omitempty"`
	WaitingReason string `json:"waitingReason,omitempty"`
	CurrentTodo   string `json:"currentTodo,omitempty"`
	ProjectID     string `json:"projectId,omitempty"`
	CWD           string `json:"cwd,omitempty"`
	UpdatedAtUnix int64  `json:"updatedAtUnix,omitempty"`

	// SpawnedByCaller 表示它是由发起查询的会话派生的，只供宿主组提示词时去重，不对外输出。
	SpawnedByCaller bool `json:"-"`
}

// PeerListResult 描述同伴会话分页发现结果。
type PeerListResult struct {
	Self    peer.SelfContext  `json:"self"`
	Items   []PeerSessionItem `json:"items"`
	Total   int               `json:"total"`
	Offset  int               `json:"offset"`
	Limit   int               `json:"limit"`
	HasMore bool              `json:"hasMore"`
}

// PeerReadRequest 描述读取目标同伴会话消息的分页条件。
type PeerReadRequest struct {
	To       string
	Start    string
	Offset   int
	Limit    int
	MaxChars int
	Query    string
}

// PeerSendRequest 描述向目标同伴会话发信的参数。
type PeerSendRequest struct {
	To              string
	Message         string
	FromLabelSuffix string
}

// PeerSendResult 描述跨会话来信投递后的回执摘要。
type PeerSendResult struct {
	LetterID    string              `json:"letterId,omitempty"`
	FromSession string              `json:"fromSession,omitempty"`
	ToSession   string              `json:"toSession,omitempty"`
	ToAddress   string              `json:"toAddress,omitempty"`
	ToLabel     string              `json:"toLabel,omitempty"`
	ToName      string              `json:"toName,omitempty"`
	Preview     string              `json:"preview,omitempty"`
	Fate        delivery.LetterFate `json:"fate,omitempty"`
	Reason      string              `json:"reason,omitempty"`
	SentAtUnix  int64               `json:"sentAtUnix,omitempty"`
}

// PeerReceiptsRequest 描述查询当前调用会话关联回执的条件。
type PeerReceiptsRequest struct {
	SessionID string
	LetterIDs []string
	Limit     int
}

// PeerReceiptItem 描述单条跨会话来信回执摘要。
type PeerReceiptItem struct {
	LetterID      string              `json:"letterId,omitempty"`
	FromSession   string              `json:"fromSession,omitempty"`
	ToSession     string              `json:"toSession,omitempty"`
	ToLabel       string              `json:"toLabel,omitempty"`
	ToName        string              `json:"toName,omitempty"`
	Preview       string              `json:"preview,omitempty"`
	Fate          delivery.LetterFate `json:"fate,omitempty"`
	Reason        string              `json:"reason,omitempty"`
	UpdatedAtUnix int64               `json:"updatedAtUnix,omitempty"`
}

// PeerStatsResult 复用 collabdata.PeerStatsSnapshot 作为跨会话脱敏统计单一真源。
type PeerStatsResult = collabdata.PeerStatsSnapshot

// PeerList 列出调用会话在同项目、同 Git 仓库、同派生谱系或单跳 PeerGrants 内可见的同伴会话。
func (s *Service) PeerList(ctx context.Context, callerSessionID string, req PeerListRequest) (PeerListResult, error) {
	store := s.store()
	if store == nil {
		return PeerListResult{}, fmt.Errorf("%w: session store is not configured", ErrUnsupported)
	}
	limit, offset, err := clampPeerPage(req.Limit, req.Offset, peerDefaultListLimit, peerMaxListLimit)
	if err != nil {
		return PeerListResult{}, err
	}
	self, all, err := s.resolvePeerCaller(ctx, store, callerSessionID)
	if err != nil {
		return PeerListResult{}, err
	}
	selfSnap := SummaryToPeerSnapshot(self)
	allSnaps, byID := summariesToPeerSnapshots(all)
	linkedGroup := peer.LinkedGroup(selfSnap, allSnaps)
	linkedSet := peer.LinkedSet(selfSnap, allSnaps)

	var peers []peer.SessionSnapshot
	if req.Linked {
		peers = make([]peer.SessionSnapshot, 0, max(0, len(linkedGroup)-1))
		for _, item := range linkedGroup {
			if item.ID != self.ID {
				peers = append(peers, item)
			}
		}
	} else {
		peers = peer.VisiblePeers(ctx, selfSnap, allSnaps, linkedSet, s.commonDirFn())
	}
	if terms := peer.SplitQueryTerms(req.Query); len(terms) > 0 {
		filtered := make([]peer.SessionSnapshot, 0, len(peers))
		for _, p := range peers {
			if peer.MatchesFilter(p, terms) {
				filtered = append(filtered, p)
			}
		}
		peers = filtered
	}

	total := len(peers)
	page := slicePeerPage(peers, offset, limit)
	liveMap := s.loadPeerListLiveStatuses(ctx, self.ID, page, req.SkipLiveStatus)
	selfBranch := s.resolveSelfWorktreeBranch(self.ID, liveMap)

	homeDir, _ := os.UserHomeDir()
	san := peerTextSanitizer()
	items := make([]PeerSessionItem, 0, len(page))
	for _, p := range page {
		live := liveMap[p.ID]
		todo := strings.TrimSpace(live.CurrentTodo)
		if !req.SkipLiveStatus && todo == "" && byID[p.ID].MessageCount > 0 {
			if recs, rErr := store.Records(ctx, p.ID); rErr == nil && len(recs) > 0 {
				todo = currentTodoFromRecords(recs)
			}
		}
		sameWS := peer.SameWorkspace(ctx, selfSnap, p, s.commonDirFn())
		cleanTitle, cleanCWD, cleanTodo := peer.SanitizeListEntry(p, sameWS, todo, homeDir, san)
		status, label := peerStatusLabel(live)
		items = append(items, PeerSessionItem{
			ID:            p.ID,
			Address:       p.Address(),
			Name:          p.SpawnName(),
			Title:         cleanTitle,
			Linked:        linkedSet[p.ID],
			Status:        status,
			StatusLabel:   label,
			WaitingReason: strings.TrimSpace(live.WaitingReason),
			CurrentTodo:   cleanTodo,
			ProjectID:     strings.TrimSpace(p.ProjectID),
			CWD:           cleanCWD,
			UpdatedAtUnix: p.UpdatedAt / 1000,

			SpawnedByCaller: p.SpawnedFrom != nil && strings.TrimSpace(p.SpawnedFrom.SessionID) == self.ID,
		})
	}
	return PeerListResult{
		Self:    peer.BuildSelfContext(selfSnap, allSnaps, selfBranch),
		Items:   items,
		Total:   total,
		Offset:  offset,
		Limit:   limit,
		HasMore: offset+len(items) < total,
	}, nil
}

// PeerRead 分页只读检索目标可见同伴会话的历史消息并按跨工作区规则执行脱敏。
func (s *Service) PeerRead(ctx context.Context, callerSessionID string, req PeerReadRequest) (peer.ReadPage, error) {
	store := s.store()
	if store == nil {
		return peer.ReadPage{}, fmt.Errorf("%w: session store is not configured", ErrUnsupported)
	}
	if strings.TrimSpace(req.To) == "" {
		return peer.ReadPage{}, fmt.Errorf("%w: peer read requires non-empty to", ErrInvalidArgument)
	}
	if req.Offset < 0 || req.Limit < 0 || req.MaxChars < 0 {
		return peer.ReadPage{}, fmt.Errorf("%w: offset, limit and maxChars must be non-negative", ErrInvalidArgument)
	}
	self, all, err := s.resolvePeerCaller(ctx, store, callerSessionID)
	if err != nil {
		return peer.ReadPage{}, err
	}
	target, err := s.resolveVisiblePeerTarget(ctx, self, all, req.To)
	if err != nil {
		return peer.ReadPage{}, err
	}
	recs, err := store.Records(ctx, target.ID)
	if err != nil {
		return peer.ReadPage{}, err
	}
	selfSnap := SummaryToPeerSnapshot(self)
	targetSnap := SummaryToPeerSnapshot(target)
	sameWS := peer.SameWorkspace(ctx, selfSnap, targetSnap, s.commonDirFn())
	homeDir, _ := os.UserHomeDir()
	san := peerTextSanitizer()
	targetSnap.Title = peer.SanitizeTitle(targetSnap.Title, sameWS, homeDir, san)
	recSnaps := make([]peer.RecordSnapshot, 0, len(recs))
	for _, rec := range recs {
		recSnaps = append(recSnaps, RecordToPeerSnapshot(rec))
	}
	return peer.PaginateRecords(targetSnap, recSnaps, peer.ReadOptions{
		Start:        req.Start,
		Offset:       req.Offset,
		Limit:        req.Limit,
		MaxChars:     req.MaxChars,
		Query:        req.Query,
		SanitizeText: peer.BuildRecordSanitizer(sameWS, homeDir, san),
	}), nil
}

// PeerSend 向目标可见同伴会话发送跨会话来信，执行 ReportBack 防双份守卫、限流预留、跨区脱敏与 Mode Parity 判定。
func (s *Service) PeerSend(ctx context.Context, callerSessionID, callerOwner string, req PeerSendRequest) (PeerSendResult, error) {
	store := s.store()
	if store == nil {
		return PeerSendResult{}, fmt.Errorf("%w: session store is not configured", ErrUnsupported)
	}
	to, msg := strings.TrimSpace(req.To), strings.TrimSpace(req.Message)
	if to == "" || msg == "" {
		return PeerSendResult{}, fmt.Errorf("%w: peer send requires non-empty to and message", ErrInvalidArgument)
	}
	self, all, err := s.resolvePeerCaller(ctx, store, callerSessionID)
	if err != nil {
		return PeerSendResult{}, err
	}
	target, err := s.resolveVisiblePeerTarget(ctx, self, all, to)
	if err != nil {
		return PeerSendResult{}, err
	}
	selfSnap, targetSnap := SummaryToPeerSnapshot(self), SummaryToPeerSnapshot(target)

	var (
		chain          string
		readFromTarget []string
	)
	if causes := s.causeTracker(); causes != nil {
		if snap, ok := causes.CurrentSnapshot(self.ID); ok {
			if peer.ShouldBlockReportBackReply(selfSnap, target.ID, turnSnapshotToPeerContext(snap)) {
				return PeerSendResult{}, fmt.Errorf("%w: blocked duplicate reply to origin session %s: reportBack is enabled", ErrPermissionDenied, targetSnap.Address())
			}
			chain = strings.TrimSpace(snap.Cause.Chain)
			readFromTarget = snap.ReadLetterIDsFrom(target.ID)
		}
	}

	var (
		pacer    *guard.PeerPacer
		pacerRes *guard.PeerReservation
		accepted bool
	)
	if s.rt != nil && s.rt.Collab != nil {
		pacer = s.rt.Collab.PeerPacer
	}
	if pacer != nil {
		var rErr error
		pacerRes, rErr = pacer.Reserve(self.ID, target.ID, req.Message)
		if rErr != nil {
			return PeerSendResult{}, mapPeerPacerErr(rErr)
		}
		defer func() { pacer.Finish(pacerRes, accepted) }()
	}

	fromLabel := selfSnap.Label()
	if suffix := strings.TrimSpace(req.FromLabelSuffix); suffix != "" {
		fromLabel += " (" + suffix + ")"
	}
	sameWS := peer.SameWorkspace(ctx, selfSnap, targetSnap, s.commonDirFn())
	homeDir, _ := os.UserHomeDir()
	cleanLabel, cleanText, cleanCWD := peer.SanitizeLetterPayload(selfSnap, sameWS, fromLabel, req.Message, homeDir, peerTextSanitizer())
	if strings.TrimSpace(cleanText) == "" {
		return PeerSendResult{}, fmt.Errorf("%w: peer send message is empty after sanitization", ErrInvalidArgument)
	}

	fromMode, toMode, effPolicy := s.resolvePeerSendPolicy(ctx, self, target)
	verdict := delivery.DecideInbound(effPolicy, fromMode, toMode)
	reason := peerVerdictReason(effPolicy, verdict)

	hub := s.collabHub()
	if hub == nil {
		return PeerSendResult{}, fmt.Errorf("%w: collaboration delivery hub unavailable", ErrUnsupported)
	}
	letter := delivery.PeerLetter{
		ID:            newPeerLetterID(),
		FromSessionID: self.ID,
		FromLabel:     cleanLabel,
		FromMode:      fromMode,
		ToSessionID:   target.ID,
		Text:          cleanText,
		CWD:           cleanCWD,
		Chain:         chain,
		SentAt:        s.now(),
	}
	receipt, err := hub.Submit(letter, verdict, reason)
	if err != nil && !(errors.Is(err, delivery.ErrRecipientInboxFull) && receipt.Letter.ID != "") {
		return PeerSendResult{}, err
	}
	accepted = true

	if ledger := s.letterLedger(); ledger != nil && receipt.Fate == delivery.LetterQueued {
		ledger.MarkRepliedForReadLetters(self.ID, target.ID, readFromTarget, letter.ID)
	}
	if onSent := s.peerOnLetterSentCallback(); onSent != nil {
		onSent(letter, receipt)
	}
	sentAt := receipt.Letter.SentAt
	if sentAt.IsZero() {
		sentAt = letter.SentAt
	}
	return PeerSendResult{
		LetterID:    letter.ID,
		FromSession: self.ID,
		ToSession:   target.ID,
		ToAddress:   targetSnap.Address(),
		ToLabel:     targetSnap.Label(),
		ToName:      targetSnap.SpawnName(),
		Preview:     peer.TruncateRunes(peer.FirstLine(cleanText), peer.PreviewMaxRunes),
		Fate:        receipt.Fate,
		Reason:      strings.TrimSpace(receipt.Reason),
		SentAtUnix:  sentAt.Unix(),
	}, nil
}

// PeerReceipts 按调用会话隐私边界返回其发件或收件的跨会话回执记录。
func (s *Service) PeerReceipts(ctx context.Context, callerSessionID string, req PeerReceiptsRequest) ([]PeerReceiptItem, error) {
	if req.Limit < 0 {
		return nil, fmt.Errorf("%w: limit must be non-negative", ErrInvalidArgument)
	}
	limit := req.Limit
	if limit == 0 || limit > delivery.FatesKept {
		limit = delivery.FatesKept
	}
	reqSID, inSID := strings.TrimSpace(callerSessionID), strings.TrimSpace(req.SessionID)
	if inSID != "" && !isSafeCollabID(inSID) {
		return nil, fmt.Errorf("%w: invalid sessionId", ErrInvalidArgument)
	}
	if reqSID == "" {
		return nil, fmt.Errorf("%w: peer receipts requires an active top-level caller session", ErrPermissionDenied)
	}
	store := s.store()
	if store == nil {
		return nil, fmt.Errorf("%w: session store is not configured", ErrUnsupported)
	}
	self, all, err := s.resolvePeerCaller(ctx, store, reqSID)
	if err != nil {
		return nil, err
	}
	if inSID != "" && inSID != self.ID {
		return nil, fmt.Errorf("%w: cannot query receipts belonging to another session", ErrPermissionDenied)
	}
	labelCache := make(map[string]session.Summary, len(all))
	for _, item := range all {
		labelCache[item.ID] = item
	}

	rawRecs, err := s.collectPeerReceipts(self.ID, req.LetterIDs, limit)
	if err != nil {
		return nil, err
	}
	out := make([]PeerReceiptItem, 0, len(rawRecs))
	for _, rec := range rawRecs {
		tid := strings.TrimSpace(rec.Letter.ToSessionID)
		toLabel, toName := tid, ""
		if sum, ok := labelCache[tid]; ok && sum.ID != "" {
			snap := SummaryToPeerSnapshot(sum)
			toLabel, toName = snap.Label(), snap.SpawnName()
		}
		out = append(out, PeerReceiptItem{
			LetterID:      rec.Letter.ID,
			FromSession:   rec.Letter.FromSessionID,
			ToSession:     rec.Letter.ToSessionID,
			ToLabel:       toLabel,
			ToName:        toName,
			Preview:       peer.TruncateRunes(peer.FirstLine(rec.Letter.Text), peer.PreviewMaxRunes),
			Fate:          rec.Fate,
			Reason:        strings.TrimSpace(rec.Reason),
			UpdatedAtUnix: rec.UpdatedAt.Unix(),
		})
	}
	return out, nil
}

func (s *Service) collectPeerReceipts(callerID string, letterIDs []string, limit int) ([]delivery.LetterReceipt, error) {
	ledger := s.letterLedger()
	if ledger == nil {
		return nil, nil
	}
	if len(letterIDs) == 0 {
		list := ledger.ListForSession(callerID)
		if len(list) > limit {
			return list[len(list)-limit:], nil
		}
		return list, nil
	}
	seen := make(map[string]struct{}, len(letterIDs))
	var out []delivery.LetterReceipt
	for _, rawID := range letterIDs {
		id := strings.TrimSpace(rawID)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		rec, ok := ledger.Get(id)
		if !ok {
			continue
		}
		if strings.TrimSpace(rec.Letter.FromSessionID) != callerID && strings.TrimSpace(rec.Letter.ToSessionID) != callerID {
			return nil, fmt.Errorf("%w: letter receipt does not belong to caller session", ErrPermissionDenied)
		}
		out = append(out, rec)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

// PeerStats 返回全局脱敏跨会话通信计数，不泄露任何正文或会话标识。
func (s *Service) PeerStats() PeerStatsResult {
	resp := PeerStatsResult{MaxPairs: guard.PeerPairLRULimit}
	if s.rt != nil && s.rt.Collab != nil && s.rt.Collab.PeerPacer != nil {
		resp.ActivePairs = s.rt.Collab.PeerPacer.PairCount()
	}
	if ledger := s.letterLedger(); ledger != nil {
		for _, rec := range ledger.ListAll() {
			resp.Total++
			switch rec.Fate {
			case delivery.LetterQueued:
				resp.Queued++
			case delivery.LetterAwaiting:
				resp.Awaiting++
			case delivery.LetterHeld:
				resp.Held++
			case delivery.LetterRead:
				resp.Delivered++
			case delivery.LetterReplied:
				resp.Replied++
			case delivery.LetterRefused:
				resp.Refused++
			default:
				resp.Undelivered++
			}
		}
	}
	return resp
}

func (s *Service) resolvePeerCaller(ctx context.Context, store *session.Store, rawSessionID string) (session.Summary, []session.Summary, error) {
	sid := strings.TrimSpace(rawSessionID)
	if !isSafeCollabID(sid) {
		return session.Summary{}, nil, fmt.Errorf("%w: peer action requires an active top-level caller session", ErrPermissionDenied)
	}
	all, err := store.List(ctx)
	if err != nil {
		return session.Summary{}, nil, err
	}
	for _, item := range all {
		if item.ID == sid {
			if !peer.IsDiscoverable(SummaryToPeerSnapshot(item)) {
				return session.Summary{}, nil, fmt.Errorf("%w: peer action restricted to active unarchived top-level or opted-in peer sessions", ErrPermissionDenied)
			}
			return item, all, nil
		}
	}
	return session.Summary{}, nil, fmt.Errorf("%w: caller session is not visible or does not exist", ErrPermissionDenied)
}

func (s *Service) resolveVisiblePeerTarget(ctx context.Context, self session.Summary, all []session.Summary, to string) (session.Summary, error) {
	selfSnap := SummaryToPeerSnapshot(self)
	allSnaps, byID := summariesToPeerSnapshots(all)
	linkedSet := peer.LinkedSet(selfSnap, allSnaps)
	visible := peer.VisiblePeers(ctx, selfSnap, allSnaps, linkedSet, s.commonDirFn())
	target, err := peer.ResolveTarget(to, visible)
	if err != nil {
		if errors.Is(err, peer.ErrAmbiguousTarget) || errors.Is(err, peer.ErrEmptyTarget) {
			return session.Summary{}, fmt.Errorf("%w: %v", ErrInvalidArgument, err)
		}
		return session.Summary{}, fmt.Errorf("%w: %v", ErrPermissionDenied, err)
	}
	return byID[target.ID], nil
}

func (s *Service) peerLiveStatuses(ctx context.Context, ids []string) map[string]PeerLiveInfo {
	if liveFn := s.peerLiveCallback(); liveFn != nil {
		return liveFn(ctx, ids)
	}
	if s.app == nil || s.rt == nil || len(ids) == 0 {
		return nil
	}
	out := make(map[string]PeerLiveInfo, len(ids))
	_ = s.callUISync(ctx, func() {
		for _, id := range ids {
			var info PeerLiveInfo
			if v := s.app.Views[id]; v != nil {
				info.Running = v.Cancel != nil
			}
			info.WaitingApproval = state.HasPendingApproval(s.app.AgentRuntime.Approvals(), id)
			if s.turns != nil {
				info.ActiveTurnID = s.turns.ActiveTurnID(id)
				perm, _, _ := s.turns.EffectivePermissionForSession(id)
				info.Permission = string(perm)
				info.InboundPolicy = s.turns.EffectiveInboundPolicyForSession(id)
			}
			if s.deps.WorktreeCoord != nil {
				if snap, ok := s.deps.WorktreeCoord.SnapshotOf(id); ok {
					info.WorktreeBranch = strings.TrimSpace(snap.Record.Branch)
				}
			}
			out[id] = info
		}
	})
	return out
}

func (s *Service) resolvePeerSendPolicy(ctx context.Context, self, target session.Summary) (string, string, delivery.InboundPolicy) {
	liveMap := s.peerLiveStatuses(ctx, []string{self.ID, target.ID})
	fromMode := strings.TrimSpace(liveMap[self.ID].Permission)
	toInfo := liveMap[target.ID]
	toMode := strings.TrimSpace(toInfo.Permission)
	var policy delivery.InboundPolicy
	if strings.TrimSpace(string(toInfo.InboundPolicy)) != "" {
		policy = delivery.NormalizeInboundPolicy(string(toInfo.InboundPolicy))
	} else {
		policy = delivery.NormalizeInboundPolicy(target.PeerInbound)
	}
	return fromMode, toMode, policy
}

func peerTextSanitizer() peer.TextSanitizer {
	return peer.TextSanitizer{
		CleanLabel: prompt.SanitizePeerLabel,
		CleanText:  prompt.SanitizePeerText,
	}
}

func mapPeerPacerErr(err error) error {
	switch {
	case errors.Is(err, guard.ErrPeerRateLimited):
		return fmt.Errorf("%w: %v", ErrRetryableQuota, err)
	case errors.Is(err, guard.ErrPeerDuplicate):
		return fmt.Errorf("%w: %v", ErrQuotaExceeded, err)
	default:
		return fmt.Errorf("%w: %v", ErrInvalidArgument, err)
	}
}

func peerVerdictReason(policy delivery.InboundPolicy, verdict delivery.InboundVerdict) string {
	switch verdict {
	case delivery.VerdictRefuse:
		return "refused_by_policy"
	case delivery.VerdictAwait:
		if delivery.NormalizeInboundPolicy(string(policy)) == delivery.InboundPolicyHold {
			return "policy_hold"
		}
		return "mode_parity"
	default:
		return ""
	}
}

func clampPeerPage(limit, offset, defLimit, maxLimit int) (int, int, error) {
	if limit < 0 || offset < 0 {
		return 0, 0, fmt.Errorf("%w: limit and offset must be non-negative", ErrInvalidArgument)
	}
	if limit == 0 {
		limit = defLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	return limit, offset, nil
}

func slicePeerPage[T any](items []T, offset, limit int) []T {
	if offset >= len(items) {
		return nil
	}
	return items[offset:min(offset+limit, len(items))]
}

func newPeerLetterID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("let-%d", time.Now().UnixNano())
	}
	return "let-" + hex.EncodeToString(b[:])
}
