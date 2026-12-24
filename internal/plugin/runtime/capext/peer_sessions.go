// peer_sessions.go 实现同伴会话互通能力（sessions.peer）的 list/read/send/receipts/stats 网关入口，
// 编排统一谱系可见性校验、反注入清洗与跨区脱敏、Mode Parity 入站策略分流、原子限流预留与严格回执隐私隔离。
package capext

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/session"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/infra/redact"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capimpl"
)

const (
	peerDefaultListLimit  = 50
	peerMaxListLimit      = 200
	peerDefaultReadChars  = 12000
	peerMaxReadChars      = 100000
	peerPreviewMaxRunes   = 120
	peerToolInputMaxRunes = 300
)

var (
	errPeerEmptyTarget     = errors.New("sessions.peer: target session cannot be empty")
	errPeerTargetNotFound  = errors.New("sessions.peer: target session not found or not visible")
	errPeerAmbiguousTarget = errors.New("sessions.peer: target session reference is ambiguous")
)

type peerSessionHandler struct {
	deps Deps
}

func registerPeerSessionHandlers(r *capimpl.Router, deps Deps) {
	if r == nil {
		return
	}
	h := &peerSessionHandler{deps: deps}
	registerAudited(r, deps, pluginapi.CapSessionPeer, h.handlePeer)
}

func (h *peerSessionHandler) handlePeer(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	if err := capgate.ContextError(ctx); err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(req.Action)) {
	case pluginapi.PeerActionList:
		return h.peerList(ctx, req)
	case pluginapi.PeerActionRead:
		return h.peerRead(ctx, req)
	case pluginapi.PeerActionSend:
		return h.peerSend(ctx, req)
	case pluginapi.PeerActionReceipts:
		return h.peerReceipts(ctx, req)
	case pluginapi.PeerActionStats:
		return h.peerStats(ctx, req)
	case pluginapi.PeerActionDetach:
		return h.peerDetach(ctx, req)
	case pluginapi.PeerActionSearch:
		return h.peerSearch(ctx, req)
	case pluginapi.PeerActionStop:
		return h.peerStop(ctx, req)
	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unknown sessions.peer action %q", req.Action))
	}
}

func (h *peerSessionHandler) requireStore() (*session.Store, error) {
	if h.deps.Store == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "session store is not configured")
	}
	return h.deps.Store, nil
}

func (h *peerSessionHandler) now() time.Time {
	if h.deps.PeerClock != nil {
		return h.deps.PeerClock()
	}
	return time.Now()
}

func (h *peerSessionHandler) commonDirFn() func(ctx context.Context, cwd string) (string, error) {
	if h.deps.CommonDirFn != nil {
		return h.deps.CommonDirFn
	}
	return gitutil.CommonDir
}

func (h *peerSessionHandler) resolveCaller(ctx context.Context, store *session.Store, rawSessionID string) (session.Summary, []session.Summary, error) {
	sid := strings.TrimSpace(rawSessionID)
	if !capimpl.IsSafeID(sid) {
		return session.Summary{}, nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "sessions.peer requires an active top-level caller session")
	}
	all, err := store.List(ctx)
	if err != nil {
		return session.Summary{}, nil, capimpl.MapErr(ctx, err)
	}
	for _, s := range all {
		if s.ID == sid {
			if !peerIsDiscoverable(s) {
				return session.Summary{}, nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "sessions.peer is restricted to active unarchived top-level or opted-in peer sessions")
			}
			return s, all, nil
		}
	}
	return session.Summary{}, nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "caller session is not visible or does not exist")
}

func (h *peerSessionHandler) peerList(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	store, err := h.requireStore()
	if err != nil {
		return nil, err
	}
	var in pluginapi.PeerListRequest
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	limit, offset, err := capimpl.ClampPage(in.Limit, in.Offset, peerDefaultListLimit, peerMaxListLimit)
	if err != nil {
		return nil, err
	}
	self, all, err := h.resolveCaller(ctx, store, req.SessionID)
	if err != nil {
		return nil, err
	}

	linkedGroup := peerLinkedGroup(self, all)
	linkedSet := make(map[string]bool, len(linkedGroup))
	for _, s := range linkedGroup {
		if s.ID != self.ID {
			linkedSet[s.ID] = true
		}
	}

	var peers []session.Summary
	if in.Linked {
		peers = make([]session.Summary, 0, max(0, len(linkedGroup)-1))
		for _, s := range linkedGroup {
			if s.ID != self.ID {
				peers = append(peers, s)
			}
		}
	} else {
		peers = peerVisiblePeers(ctx, self, all, linkedSet, h.commonDirFn())
	}

	terms := peerSplitQueryTerms(strings.TrimSpace(in.Query))
	filtered := peers
	if len(terms) > 0 {
		filtered = make([]session.Summary, 0, len(peers))
		for _, p := range peers {
			if peerMatchesFilter(p, terms) {
				filtered = append(filtered, p)
			}
		}
	}

	total := len(filtered)
	page := capimpl.SlicePage(filtered, offset, limit)

	// 因为上千条同伴会话全量查询实时状态与记录会破坏亚毫秒级分页目标，
	// 所以仅对当前调用会话自身及当前页内的会话批量查询实时状态与按需提取当前 todo。
	var liveMap map[string]PeerLiveInfo
	if h.deps.PeerOps != nil {
		ids := make([]string, 0, len(page)+1)
		ids = append(ids, self.ID)
		for _, p := range page {
			ids = append(ids, p.ID)
		}
		liveMap = h.deps.PeerOps.LiveStatuses(ctx, ids)
	}

	homeDir, _ := os.UserHomeDir()
	selfCtx := buildPeerSelfContext(self, all, liveMap[self.ID])
	items := make([]pluginapi.PeerSessionInfo, 0, len(page))
	for _, p := range page {
		live := liveMap[p.ID]
		todo := strings.TrimSpace(live.CurrentTodo)
		if todo == "" && p.MessageCount > 0 {
			if recs, rErr := store.Records(ctx, p.ID); rErr == nil && len(recs) > 0 {
				todo = peerCurrentTodoFromRecords(recs)
			}
		}
		sameWS := peerSameWorkspace(ctx, self, p, h.commonDirFn())
		cleanTitle, cleanCWD, cleanTodo := sanitizePeerListEntry(p, sameWS, todo, homeDir)
		status, label := peerStatusAndLabel(live)
		items = append(items, pluginapi.PeerSessionInfo{
			ID:            p.ID,
			Address:       peerSessionAddress(p),
			Name:          peerSpawnName(p),
			Title:         cleanTitle,
			Linked:        linkedSet[p.ID],
			Status:        status,
			StatusLabel:   label,
			WaitingReason: strings.TrimSpace(live.WaitingReason),
			CurrentTodo:   cleanTodo,
			ProjectID:     strings.TrimSpace(p.ProjectID),
			CWD:           cleanCWD,
			UpdatedAtUnix: p.UpdatedAt / 1000,
		})
	}

	return capimpl.MarshalJSON(pluginapi.PeerListResponse{
		Self:    selfCtx,
		Items:   items,
		Total:   total,
		Offset:  offset,
		Limit:   limit,
		HasMore: offset+len(items) < total,
	})
}

func (h *peerSessionHandler) peerRead(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	store, err := h.requireStore()
	if err != nil {
		return nil, err
	}
	var in pluginapi.PeerReadRequest
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.To) == "" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "sessions.peer read requires non-empty to")
	}
	if in.Offset < 0 || in.Limit < 0 || in.MaxChars < 0 {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "offset, limit and maxChars must be non-negative")
	}
	self, all, err := h.resolveCaller(ctx, store, req.SessionID)
	if err != nil {
		return nil, err
	}
	target, err := h.resolveVisibleTarget(ctx, self, all, in.To)
	if err != nil {
		return nil, err
	}
	recs, err := store.Records(ctx, target.ID)
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	sameWS := peerSameWorkspace(ctx, self, target, h.commonDirFn())
	homeDir, _ := os.UserHomeDir()
	cleanTarget := target
	cleanTarget.Title = prompt.SanitizePeerLabel(strings.TrimSpace(target.Title))
	if !sameWS {
		cleanTarget.Title = redact.TextWithHome(cleanTarget.Title, homeDir)
	}
	return capimpl.MarshalJSON(peerReadSessionRecords(cleanTarget, recs, in, buildPeerRecordSanitizer(sameWS, homeDir)))
}

func (h *peerSessionHandler) peerSend(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	store, err := h.requireStore()
	if err != nil {
		return nil, err
	}
	var in pluginapi.PeerSendRequest
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	to := strings.TrimSpace(in.To)
	msg := strings.TrimSpace(in.Message)
	if to == "" || msg == "" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "sessions.peer send requires non-empty to and message")
	}
	self, all, err := h.resolveCaller(ctx, store, req.SessionID)
	if err != nil {
		return nil, err
	}
	target, err := h.resolveVisibleTarget(ctx, self, all, to)
	if err != nil {
		return nil, err
	}

	// 汇报防双份守卫与因果链采集：同时取出当前轮快照（含 Chain 令牌与已读来信 ID 列表）。
	var (
		chain          string
		readFromTarget []string
	)
	if h.deps.CauseTracker != nil {
		if snap, ok := h.deps.CauseTracker.CurrentSnapshot(self.ID); ok {
			if peerShouldBlockReportBackReply(self, target.ID, snap) {
				return nil, pluginapi.NewError(
					pluginapi.CodePermissionDenied,
					fmt.Sprintf("blocked duplicate reply to origin session %s: reportBack is enabled for this turn", peerSessionAddress(target)),
				)
			}
			chain = strings.TrimSpace(snap.Cause.Chain)
			readFromTarget = snap.ReadLetterIDsFrom(target.ID)
		}
	}

	// 发送前原子预留长度、30s 原文去重与令牌桶；失败时 defer 自动归还配额并解除 LRU 锁定。
	var (
		pacerRes *guard.PeerReservation
		accepted bool
	)
	if h.deps.PeerPacer != nil {
		var rErr error
		pacerRes, rErr = h.deps.PeerPacer.Reserve(self.ID, target.ID, in.Message)
		if rErr != nil {
			return nil, mapPeerPacerErr(rErr)
		}
		defer func() {
			h.deps.PeerPacer.Finish(pacerRes, accepted)
		}()
	}

	fromLabel := peerSessionLabel(self)
	if strings.TrimSpace(req.Caller.PluginID) == "plume.side-chat" {
		fromLabel += "（侧边聊天）"
	}
	cleanLabel, cleanText, cleanCWD := sanitizePeerLetterPayload(ctx, self, target, fromLabel, in.Message, h.commonDirFn())
	if strings.TrimSpace(cleanText) == "" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "sessions.peer send message is empty after sanitization")
	}

	fromMode, toMode, effPolicy := resolvePeerSendPolicy(ctx, h.deps.PeerOps, self, target)
	verdict := delivery.DecideInbound(effPolicy, fromMode, toMode)
	reason := peerVerdictReason(effPolicy, verdict)

	letter := delivery.PeerLetter{
		ID:            newPeerLetterID(),
		FromSessionID: self.ID,
		FromLabel:     cleanLabel,
		FromMode:      fromMode,
		ToSessionID:   target.ID,
		Text:          cleanText,
		CWD:           cleanCWD,
		Chain:         chain,
		SentAt:        h.now(),
	}
	receipt, err := h.deliverPeerLetter(ctx, letter, verdict, reason)
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	accepted = true

	// 仅在来信成功入队时，对当前会话已读（LetterRead）的对方来信精准结清为 replied，绝不误触 awaiting/queued/held。
	if h.deps.LetterLedger != nil && receipt.Fate == delivery.LetterQueued {
		h.deps.LetterLedger.MarkRepliedForReadLetters(self.ID, target.ID, readFromTarget, letter.ID)
	}
	if h.deps.PeerOps != nil {
		h.deps.PeerOps.OnLetterSent(letter, receipt)
	}

	sentAt := receipt.Letter.SentAt
	if sentAt.IsZero() {
		sentAt = letter.SentAt
	}
	return capimpl.MarshalJSON(pluginapi.PeerSendResponse{
		LetterID:    letter.ID,
		FromSession: self.ID,
		ToSession:   target.ID,
		ToAddress:   peerSessionAddress(target),
		ToLabel:     peerSessionLabel(target),
		ToName:      peerSpawnName(target),
		Preview:     truncatePeerRunes(firstPeerLine(cleanText), peerPreviewMaxRunes),
		Fate:        string(receipt.Fate),
		Reason:      strings.TrimSpace(receipt.Reason),
		SentAtUnix:  sentAt.Unix(),
	})
}

func (h *peerSessionHandler) peerReceipts(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	var in pluginapi.PeerReceiptsRequest
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	if in.Limit < 0 {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "limit must be non-negative")
	}
	limit := in.Limit
	if limit == 0 || limit > delivery.FatesKept {
		limit = delivery.FatesKept
	}

	reqSID := strings.TrimSpace(req.SessionID)
	inSID := strings.TrimSpace(in.SessionID)
	if inSID != "" && !capimpl.IsSafeID(inSID) {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid sessionId")
	}
	// D20 隐私红线：sessions.peer/receipts 严格要求绑定活跃顶层调用会话，禁止无作用域全仓扫描回执；
	// 全局统计页面统一改调 sessions.peer/stats 获取脱敏聚合计数。
	if reqSID == "" {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "sessions.peer receipts requires an active top-level caller session")
	}
	store, err := h.requireStore()
	if err != nil {
		return nil, err
	}
	self, all, err := h.resolveCaller(ctx, store, reqSID)
	if err != nil {
		return nil, err
	}
	if inSID != "" && inSID != self.ID {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "cannot query receipts belonging to another session")
	}

	labelCache := make(map[string]session.Summary, len(all))
	for _, s := range all {
		labelCache[s.ID] = s
	}

	var rawRecs []delivery.LetterReceipt
	if h.deps.LetterLedger != nil {
		if len(in.LetterIDs) > 0 {
			var checkErr error
			rawRecs, checkErr = h.collectReceiptsByIDs(in.LetterIDs, limit, self.ID)
			if checkErr != nil {
				return nil, checkErr
			}
		} else {
			rawRecs = clampLatestReceipts(h.deps.LetterLedger.ListForSession(self.ID), limit)
		}
	}

	lookupTarget := func(targetID string) (label, name string) {
		if targetID == "" || h.deps.Store == nil {
			return targetID, ""
		}
		sum, ok := labelCache[targetID]
		if !ok {
			if fetched, err := h.deps.Store.Get(ctx, targetID); err == nil {
				sum = fetched
			}
			labelCache[targetID] = sum
		}
		if sum.ID != "" {
			return peerSessionLabel(sum), peerSpawnName(sum)
		}
		return targetID, ""
	}

	out := make([]pluginapi.PeerReceipt, 0, len(rawRecs))
	for _, rec := range rawRecs {
		toLabel, toName := lookupTarget(strings.TrimSpace(rec.Letter.ToSessionID))
		out = append(out, pluginapi.PeerReceipt{
			LetterID:      rec.Letter.ID,
			FromSession:   rec.Letter.FromSessionID,
			ToSession:     rec.Letter.ToSessionID,
			ToLabel:       toLabel,
			ToName:        toName,
			Preview:       truncatePeerRunes(firstPeerLine(rec.Letter.Text), peerPreviewMaxRunes),
			Fate:          string(rec.Fate),
			Reason:        strings.TrimSpace(rec.Reason),
			UpdatedAtUnix: rec.UpdatedAt.Unix(),
		})
	}
	return capimpl.MarshalJSON(pluginapi.PeerReceiptsResponse{Receipts: out})
}

func (h *peerSessionHandler) collectReceiptsByIDs(letterIDs []string, limit int, callerID string) ([]delivery.LetterReceipt, error) {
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
		rec, ok := h.deps.LetterLedger.Get(id)
		if !ok {
			continue
		}
		// 严禁单边可见越权窥探第三方通信：仅当调用会话本身是发件方或收件方时才允许读取回执。
		if strings.TrimSpace(rec.Letter.FromSessionID) != callerID && strings.TrimSpace(rec.Letter.ToSessionID) != callerID {
			return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "letter receipt does not belong to caller session")
		}
		out = append(out, rec)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func clampLatestReceipts(recs []delivery.LetterReceipt, limit int) []delivery.LetterReceipt {
	if len(recs) > limit {
		return recs[len(recs)-limit:]
	}
	return recs
}

func (h *peerSessionHandler) resolveVisibleTarget(ctx context.Context, self session.Summary, all []session.Summary, to string) (session.Summary, error) {
	linked := peerLinkedGroup(self, all)
	linkedSet := make(map[string]bool, len(linked))
	for _, s := range linked {
		if s.ID != self.ID {
			linkedSet[s.ID] = true
		}
	}
	visible := peerVisiblePeers(ctx, self, all, linkedSet, h.commonDirFn())
	target, err := peerResolveTarget(to, visible)
	if err != nil {
		if errors.Is(err, errPeerAmbiguousTarget) || errors.Is(err, errPeerEmptyTarget) {
			return session.Summary{}, pluginapi.NewError(pluginapi.CodeInvalidArgument, err.Error())
		}
		// 对不存在、跨项目、已归档或非顶层目标统一返回 CodePermissionDenied，防止探测隔离边界外的会话存在性。
		return session.Summary{}, pluginapi.NewError(pluginapi.CodePermissionDenied, err.Error())
	}
	return target, nil
}

func (h *peerSessionHandler) deliverPeerLetter(
	_ context.Context,
	letter delivery.PeerLetter,
	verdict delivery.InboundVerdict,
	reason string,
) (delivery.LetterReceipt, error) {
	if h.deps.CollabHub == nil {
		return delivery.LetterReceipt{}, pluginapi.NewError(pluginapi.CodeUnsupported, "collaboration delivery hub unavailable")
	}
	receipt, err := h.deps.CollabHub.Submit(letter, verdict, reason)
	if errors.Is(err, delivery.ErrRecipientInboxFull) && receipt.Letter.ID != "" {
		return receipt, nil
	}
	if err != nil {
		return delivery.LetterReceipt{}, err
	}
	return receipt, nil
}

func mapPeerPacerErr(err error) error {
	switch {
	case errors.Is(err, guard.ErrPeerRateLimited):
		return pluginapi.NewRetryableError(pluginapi.CodeQuotaExceeded, err.Error(), 2000)
	case errors.Is(err, guard.ErrPeerDuplicate):
		return pluginapi.NewError(pluginapi.CodeQuotaExceeded, err.Error())
	default:
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, err.Error())
	}
}

func newPeerLetterID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("let-%d", time.Now().UnixNano())
	}
	return "let-" + hex.EncodeToString(b[:])
}
