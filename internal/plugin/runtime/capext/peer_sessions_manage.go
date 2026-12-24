// peer_sessions_manage.go 实现同伴会话互通（sessions.peer）的三项精选轻治理动作：
// detach（仅直属源或自身解绑独立工作树 AI 派生会话且保留 forkedFrom）、
// search（仅扫描调用方可见最新 30 会话 × 尾部 400 条，限 20 命中并做反注入与跨工作区脱敏）与
// stop（仅直属源停止运行中且未卡人工审批的派生会话，强绑活跃 TurnID 防误停新轮）。
package capext

import (
	"cmp"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/session"
	"plume/internal/infra/redact"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capimpl"
)

const (
	peerSearchMaxSessions  = 30
	peerSearchTailRecords  = 400
	peerSearchMaxHits      = 20
	peerSearchSnippetRunes = 160
)

func (h *peerSessionHandler) isCallerPeerTriggered(sessionID string) bool {
	if h.deps.CauseTracker == nil || strings.TrimSpace(sessionID) == "" {
		return false
	}
	cause, ok := h.deps.CauseTracker.Current(sessionID)
	return ok && cause.By == delivery.CausePeer
}

func (h *peerSessionHandler) peerDetach(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	store, err := h.requireStore()
	if err != nil {
		return nil, err
	}
	var in pluginapi.PeerDetachRequest
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	to := strings.TrimSpace(in.To)
	if to == "" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "sessions.peer detach requires non-empty to")
	}
	self, all, err := h.resolveCaller(ctx, store, req.SessionID)
	if err != nil {
		return nil, err
	}
	if h.isCallerPeerTriggered(self.ID) {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "sessions.peer detach is forbidden during a peer-triggered turn")
	}

	var target session.Summary
	if strings.EqualFold(to, "self") || to == self.ID {
		target = self
	} else {
		target, err = h.resolveVisibleTarget(ctx, self, all, to)
		if err != nil {
			return nil, err
		}
	}

	if target.SpawnedFromMeta == nil || strings.TrimSpace(target.SpawnedFromMeta.SessionID) == "" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "target session is not a spawned session")
	}
	// 手动分叉或非 AI 工具发起的派生会话（ToolCallID 为空）禁止经 detach_session 解绑。
	if strings.TrimSpace(target.SpawnedFromMeta.ToolCallID) == "" {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "cannot detach manual fork or non-tool-initiated session")
	}
	originID := strings.TrimSpace(target.SpawnedFromMeta.SessionID)
	if target.ID != self.ID && originID != self.ID {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "only the direct origin session or the spawned session itself may detach")
	}

	var originSum session.Summary
	for _, s := range all {
		if s.ID == originID {
			originSum = s
			break
		}
	}
	if originSum.ID == "" {
		if fetched, gErr := store.Get(ctx, originID); gErr == nil {
			originSum = fetched
		}
	}

	if !h.hasIsolatedWorktreeFromOrigin(ctx, originSum, target) {
		return nil, pluginapi.NewError(
			pluginapi.CodePermissionDenied,
			"cannot detach session that shares a checkout directory with its origin; only isolated worktree spawns may be detached",
		)
	}

	updated, err := store.ClearSpawnedFrom(ctx, target.ID)
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	if h.deps.SpawnedReports != nil {
		h.deps.SpawnedReports.ForgetSession(target.ID)
	}
	return capimpl.MarshalJSON(pluginapi.PeerDetachResponse{
		OK:                  true,
		SessionID:           updated.ID,
		Address:             peerSessionAddress(updated),
		DetachedFrom:        originID,
		ForkedFromPreserved: strings.TrimSpace(updated.ForkedFrom) != "",
	})
}

func (h *peerSessionHandler) hasIsolatedWorktreeFromOrigin(ctx context.Context, origin, target session.Summary) bool {
	targetRoot, targetWTCWD, targetHasWT := h.lookupManagedWorktree(ctx, target.ID)
	if !targetHasWT || targetRoot == "" {
		return false
	}
	originRoot, originWTCWD, originHasWT := h.lookupManagedWorktree(ctx, origin.ID)
	if originHasWT && originRoot != "" && sameCleanCheckoutPath(targetRoot, originRoot) {
		return false
	}
	if originHasWT && originWTCWD != "" && targetWTCWD != "" && sameCleanCheckoutPath(targetWTCWD, originWTCWD) {
		return false
	}
	if originCWD := strings.TrimSpace(origin.CWD); originCWD != "" {
		if sameCleanCheckoutPath(targetRoot, originCWD) {
			return false
		}
		if targetWTCWD != "" && sameCleanCheckoutPath(targetWTCWD, originCWD) {
			return false
		}
		if targetCWD := strings.TrimSpace(target.CWD); targetCWD != "" && sameCleanCheckoutPath(targetCWD, originCWD) {
			return false
		}
	}
	return true
}

func (h *peerSessionHandler) lookupManagedWorktree(ctx context.Context, sessionID string) (root, cwd string, active bool) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return "", "", false
	}
	if h.deps.WorktreeCoord != nil {
		if snap, ok := h.deps.WorktreeCoord.SnapshotOf(sid); ok {
			r := strings.TrimSpace(snap.Record.Root)
			c := strings.TrimSpace(snap.Record.CWD)
			if r != "" && !snap.Record.Detached && strings.TrimSpace(snap.Record.Error) == "" {
				return r, c, true
			}
		}
	}
	if h.deps.WorktreeOps != nil {
		if st, err := h.deps.WorktreeOps.Status(ctx, pluginapi.WorktreeStatusRequest{SessionID: sid}); err == nil && st.HasActiveWorktree {
			r := strings.TrimSpace(st.Root)
			if r != "" {
				return r, strings.TrimSpace(st.CWD), true
			}
		}
	}
	return "", "", false
}

func sameCleanCheckoutPath(a, b string) bool {
	ca := filepath.Clean(strings.TrimSpace(a))
	cb := filepath.Clean(strings.TrimSpace(b))
	if ca == "." || cb == "." || ca == "" || cb == "" {
		return false
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

func (h *peerSessionHandler) peerSearch(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	store, err := h.requireStore()
	if err != nil {
		return nil, err
	}
	var in pluginapi.PeerSearchRequest
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	query := strings.TrimSpace(in.Query)
	terms := peerSplitQueryTerms(query)
	if len(terms) == 0 {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "sessions.peer search requires non-empty query")
	}
	if in.Limit < 0 {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "limit must be non-negative")
	}
	limit := in.Limit
	if limit == 0 || limit > peerSearchMaxHits {
		limit = peerSearchMaxHits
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

	var candidates []session.Summary
	if in.Linked {
		for _, s := range linkedGroup {
			if s.ID != self.ID {
				candidates = append(candidates, s)
			}
		}
	} else {
		candidates = peerVisiblePeers(ctx, self, all, linkedSet, h.commonDirFn())
	}

	// 按最近活跃时间倒序取最多 30 个可见同伴会话，防止大仓扫库阻塞。
	slices.SortStableFunc(candidates, func(a, b session.Summary) int {
		return cmp.Or(cmp.Compare(b.UpdatedAt, a.UpdatedAt), cmp.Compare(b.CreatedAt, a.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	truncated := false
	if len(candidates) > peerSearchMaxSessions {
		candidates = candidates[:peerSearchMaxSessions]
		truncated = true
	}

	homeDir, _ := os.UserHomeDir()
	hits := make([]pluginapi.PeerSearchHit, 0, min(limit, len(candidates)*2))
	scanned := 0
	for _, cand := range candidates {
		if err := ctx.Err(); err != nil {
			return nil, capimpl.MapErr(ctx, err)
		}
		scanned++
		recs, rErr := store.RecordsTail(ctx, cand.ID, peerSearchTailRecords)
		if rErr != nil {
			if ctx.Err() != nil {
				return nil, capimpl.MapErr(ctx, ctx.Err())
			}
			continue
		}
		sameWS := peerSameWorkspace(ctx, self, cand, h.commonDirFn())
		addr := peerSessionAddress(cand)
		cleanTitle := prompt.SanitizePeerLabel(strings.TrimSpace(cand.Title))
		if !sameWS {
			cleanTitle = redact.TextWithHome(cleanTitle, homeDir)
		}
		sanitizeBody := buildPeerRecordSanitizer(sameWS, homeDir)
		for i := len(recs) - 1; i >= 0; i-- {
			if err := ctx.Err(); err != nil {
				return nil, capimpl.MapErr(ctx, err)
			}
			ent, ok := formatPeerRecordForRead(recs[i])
			if !ok {
				continue
			}
			cleanText := strings.TrimSpace(sanitizeBody(ent.Text))
			if cleanText == "" || !peerTextMatchesAllTerms(cleanText, terms) {
				continue
			}
			snippet := buildPeerSearchSnippet(cleanText, terms, peerSearchSnippetRunes)
			snippet = prompt.SanitizePeerText(snippet)
			if !sameWS {
				snippet = redact.TextWithHome(snippet, homeDir)
			}
			snippet = truncatePeerRunes(snippet, peerSearchSnippetRunes)
			hits = append(hits, pluginapi.PeerSearchHit{
				SessionID:     cand.ID,
				Address:       addr,
				Title:         cleanTitle,
				Seq:           ent.Seq,
				Role:          ent.Role,
				Snippet:       snippet,
				CreatedAtUnix: ent.CreatedAtUnix,
				Linked:        linkedSet[cand.ID],
			})
			if len(hits) >= limit {
				truncated = true
				return capimpl.MarshalJSON(pluginapi.PeerSearchResponse{
					Query:           query,
					ScannedSessions: scanned,
					Hits:            hits,
					Truncated:       truncated,
				})
			}
		}
	}

	return capimpl.MarshalJSON(pluginapi.PeerSearchResponse{
		Query:           query,
		ScannedSessions: scanned,
		Hits:            hits,
		Truncated:       truncated,
	})
}

func buildPeerSearchSnippet(text string, terms []string, maxRunes int) string {
	collapsed := strings.Join(strings.Fields(text), " ")
	runes := []rune(collapsed)
	if len(runes) <= maxRunes {
		return collapsed
	}
	lower := strings.ToLower(collapsed)
	byteIdx := -1
	for _, term := range terms {
		if idx := strings.Index(lower, term); idx >= 0 && (byteIdx < 0 || idx < byteIdx) {
			byteIdx = idx
		}
	}
	if byteIdx <= 0 {
		return truncatePeerRunes(collapsed, maxRunes)
	}
	matchRune := len([]rune(lower[:byteIdx]))
	half := maxRunes / 3
	start := max(0, matchRune-half)
	end := min(len(runes), start+maxRunes)
	if end-start < maxRunes {
		start = max(0, end-maxRunes)
	}
	var b strings.Builder
	if start > 0 {
		b.WriteString("…")
	}
	b.WriteString(string(runes[start:end]))
	if end < len(runes) {
		b.WriteString("…")
	}
	return truncatePeerRunes(b.String(), maxRunes)
}

func (h *peerSessionHandler) peerStop(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	store, err := h.requireStore()
	if err != nil {
		return nil, err
	}
	var in pluginapi.PeerStopRequest
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	to := strings.TrimSpace(in.To)
	if to == "" {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "sessions.peer stop requires non-empty to")
	}
	self, all, err := h.resolveCaller(ctx, store, req.SessionID)
	if err != nil {
		return nil, err
	}
	if h.isCallerPeerTriggered(self.ID) {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "sessions.peer stop is forbidden during a peer-triggered turn")
	}
	target, err := h.resolveVisibleTarget(ctx, self, all, to)
	if err != nil {
		return nil, err
	}
	if target.SpawnedFromMeta == nil || strings.TrimSpace(target.SpawnedFromMeta.SessionID) != self.ID {
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, "only the direct origin session may stop a spawned session")
	}
	if h.deps.PeerOps == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "peer live status probe is unavailable; refusing to stop without approval check")
	}

	live := h.deps.PeerOps.LiveStatuses(ctx, []string{target.ID})[target.ID]
	if live.WaitingApproval {
		return nil, pluginapi.NewError(
			pluginapi.CodePermissionDenied,
			"cannot stop spawned session while it is waiting for human approval; ask the user to respond instead",
		)
	}
	reqTurnID := strings.TrimSpace(in.TurnID)
	activeTurnID := strings.TrimSpace(live.ActiveTurnID)
	if reqTurnID != "" && activeTurnID != "" && reqTurnID != activeTurnID {
		return nil, pluginapi.NewError(
			pluginapi.CodeInvalidArgument,
			"target session active turnId changed; refusing to stop a newer turn",
		)
	}
	if !live.Running {
		if reqTurnID != "" {
			return nil, pluginapi.NewError(
				pluginapi.CodeInvalidArgument,
				"target session is no longer running the specified turnId",
			)
		}
		return capimpl.MarshalJSON(pluginapi.PeerStopResponse{
			OK:          true,
			SessionID:   target.ID,
			Address:     peerSessionAddress(target),
			Stopped:     false,
			AlreadyIdle: true,
			Reason:      "already_idle",
		})
	}

	boundTurnID := cmp.Or(reqTurnID, activeTurnID)
	var stopped bool
	switch {
	case h.deps.StopSessionSync != nil:
		stopped, err = h.deps.StopSessionSync(ctx, target.ID, boundTurnID)
		if err != nil {
			return nil, capimpl.MapErr(ctx, err)
		}
	case h.deps.SessionOps != nil:
		if reqTurnID != "" && activeTurnID == "" {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "cannot verify expected turnId without synchronous turn stop support")
		}
		if err = h.deps.SessionOps.StopSession(ctx, target.ID); err != nil {
			return nil, capimpl.MapErr(ctx, err)
		}
		stopped = true
	default:
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "session stop handler is not configured")
	}

	return capimpl.MarshalJSON(pluginapi.PeerStopResponse{
		OK:          true,
		SessionID:   target.ID,
		Address:     peerSessionAddress(target),
		Stopped:     stopped,
		AlreadyIdle: !stopped,
		TurnID:      boundTurnID,
		Reason:      strings.TrimSpace(in.Reason),
	})
}
