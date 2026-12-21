// helpers.go 提供 capext 专属的软链拒绝、会话参数校验、工作区写入路径守卫及 sessions.peer 扩展辅助。
package capext

import (
	"cmp"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/guard"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capimpl"
)

// RejectSymlinks 检查目标路径及工作区根下逐级祖先目录是否包含符号链接，防止经软链越界篡改文件。
func RejectSymlinks(root, rawPath, abs string) error {
	lexical := strings.TrimSpace(rawPath)
	if !filepath.IsAbs(lexical) && root != "" {
		lexical = filepath.Join(root, lexical)
	}
	lexical = filepath.Clean(lexical)
	for _, p := range []string{lexical, abs} {
		if err := capgate.RejectSymlinkNode(p); err != nil {
			return err
		}
	}
	canonRoot := workspace.Canonical(root)
	for _, base := range []string{filepath.Clean(root), canonRoot} {
		rel, err := filepath.Rel(base, lexical)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			continue
		}
		cur := canonRoot
		for _, seg := range strings.Split(filepath.ToSlash(rel), "/") {
			if seg != "" && seg != "." {
				cur = filepath.Join(cur, seg)
				if err := capgate.RejectSymlinkNode(cur); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return nil
}

func pickFirst(a, b string) string {
	if s := strings.TrimSpace(a); s != "" {
		return s
	}
	return strings.TrimSpace(b)
}

func isLowerAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
}

func resolvePayloadSessionID(raw json.RawMessage, fallback string) (string, error) {
	var in struct {
		SessionID *string `json:"sessionId,omitempty"`
	}
	if err := capimpl.DecodePayload(raw, &in); err != nil {
		return "", err
	}
	return resolveSessionID(in.SessionID, fallback)
}

func resolveSessionID(explicit *string, fallback string) (string, error) {
	if explicit != nil {
		id := strings.TrimSpace(*explicit)
		if !capimpl.IsSafeID(id) {
			return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid or empty sessionId")
		}
		return id, nil
	}
	id := strings.TrimSpace(fallback)
	if !capimpl.IsSafeID(id) {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "sessionId is required")
	}
	return id, nil
}

func validateText(raw, op string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, op+" requires non-empty text")
	}
	if !utf8.ValidString(trimmed) || strings.ContainsRune(trimmed, 0) || len(trimmed) > pluginapi.MaxPayloadBytes {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, op+" text is invalid or exceeds size limit")
	}
	return trimmed, nil
}

func validateTitle(title string) error {
	if title == "" {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "title is required")
	}
	if !utf8.ValidString(title) || utf8.RuneCountInString(title) > sessMaxTitleRunes {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "title is invalid or exceeds 256 runes")
	}
	for _, r := range title {
		if r < 0x20 || r == 0x7f {
			return pluginapi.NewError(pluginapi.CodeInvalidArgument, "title contains control character")
		}
	}
	return nil
}

func (g *extGateway) resolveWorkspaceScope(ctx context.Context, req capgate.Request) (workspace.Scope, bool) {
	if tc, ok := g.r.LookupCall(req.CallID); ok && tc != nil {
		return tc.Scope, tc.EffectiveReadOnly
	}
	if g.deps.Store != nil && strings.TrimSpace(req.SessionID) != "" {
		if sess, err := g.deps.Store.Get(ctx, strings.TrimSpace(req.SessionID)); err == nil && strings.TrimSpace(sess.CWD) != "" {
			return workspace.Scope{CWD: sess.CWD, DataDir: g.deps.DataDir}, false
		}
	}
	return workspace.Scope{DataDir: g.deps.DataDir}, false
}

func extValidateWorkspaceMutationPath(scope workspace.Scope, depsDataDir string, readOnly bool, rawPath string) (string, error) {
	if readOnly {
		return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "workspace session is read-only")
	}
	if strings.TrimSpace(scope.CWD) == "" {
		if (filepath.IsAbs(rawPath) || strings.HasPrefix(rawPath, "~")) && extTouchesDataDir(scope.DataDir, depsDataDir, workspace.ExpandAndAbs("", rawPath)) {
			return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "operation on Plume data directory is forbidden")
		}
		return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "active workspace boundary is required")
	}
	if _, escaped := workspace.CheckSymlinkWriteEscape(scope, rawPath); escaped {
		return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "symlink escapes workspace boundary")
	}
	abs := workspace.ExpandAndAbs(scope.CWD, rawPath)
	if abs == "" {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid workspace path")
	}
	if err := RejectSymlinks(scope.CWD, rawPath, abs); err != nil {
		return "", err
	}
	if extTouchesDataDir(scope.DataDir, depsDataDir, abs) || workspace.IsSecretPath(abs) || workspace.IsSensitiveWritePathForRoots([]string{scope.CWD}, abs) {
		return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "operation on protected path is forbidden")
	}
	if !workspace.WithinOrIs(scope.CWD, abs) || workspace.IsProtectedRoot([]string{scope.CWD}, abs) {
		return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "path is outside workspace boundary")
	}
	return abs, nil
}

func extTouchesDataDir(scopeDataDir, depsDataDir, abs string) bool {
	for _, dir := range []string{scopeDataDir, depsDataDir} {
		if strings.TrimSpace(dir) != "" && (workspace.IsDataDirPath(dir, abs) || workspace.WithinOrIs(abs, dir)) {
			return true
		}
	}
	return false
}

const (
	// PeerActionMarkReplied 标识 sessions.peer 将指定来源发往当前会话的未终结来信结清为已回复的动作名。
	PeerActionMarkReplied = "mark_replied"
	// PeerActionStats 标识 sessions.peer 查询限流定向会话对数量与配额上限的动作名。
	PeerActionStats = "stats"
	// PeerLetterChangedRPCMethod 是宿主在 LetterLedger 状态变化时通知 plume.sessions 实时刷新回执卡的 UI RPC 方法名。
	PeerLetterChangedRPCMethod = "receipts.changed"
)

// PeerLetterChangedPayload 描述 LetterLedger 单条回执状态变更后推送给 plume.sessions 的实时刷新载荷。
type PeerLetterChangedPayload struct {
	LetterID      string `json:"letterId"`
	FromSession   string `json:"fromSession"`
	ToSession     string `json:"toSession"`
	ToLabel       string `json:"toLabel,omitempty"`
	ToName        string `json:"toName,omitempty"`
	Preview       string `json:"preview,omitempty"`
	Fate          string `json:"fate"`
	Reason        string `json:"reason,omitempty"`
	UpdatedAtUnix int64  `json:"updatedAtUnix,omitempty"`
}

// PeerStatsResponse 描述 sessions.peer/stats 返回的定向会话对限流计数与容量上限。
type PeerStatsResponse struct {
	ActivePairs int `json:"activePairs"`
	MaxPairs    int `json:"maxPairs"`
}

type peerMarkRepliedRequest struct {
	SessionID       string `json:"sessionId,omitempty"`
	TargetSessionID string `json:"targetSessionId,omitempty"`
	PeerTo          string `json:"peerTo,omitempty"`
	ReportTo        string `json:"reportTo,omitempty"`
	LetterID        string `json:"letterId,omitempty"`
	ReplyRef        string `json:"replyRef,omitempty"`
	Outcome         string `json:"outcome,omitempty"`
}

// HandleLetterLedgerChange 在新来信入队时同步结清收件方此前寄往发件方的未终结来信，覆盖经账本发信的非 send 路径。
func HandleLetterLedgerChange(ledger *delivery.LetterLedger, rec delivery.LetterReceipt) int {
	if ledger == nil || rec.Fate != delivery.LetterQueued {
		return 0
	}
	return peerMarkLettersReplied(ledger, rec.Letter.FromSessionID, rec.Letter.ToSessionID, rec.Letter.ID)
}

// BuildPeerLetterChangedPayload 将 LetterLedger 变更回调收到的单条回执转换为推送给 plume.sessions 的实时载荷。
func BuildPeerLetterChangedPayload(ctx context.Context, store *session.Store, rec delivery.LetterReceipt) PeerLetterChangedPayload {
	toID := strings.TrimSpace(rec.Letter.ToSessionID)
	toLabel, toName := toID, ""
	if store != nil && toID != "" {
		if sum, err := store.Get(ctx, toID); err == nil && sum.ID != "" {
			toLabel = peerSessionLabel(sum)
			toName = peerSpawnName(sum)
		}
	}
	return PeerLetterChangedPayload{
		LetterID:      strings.TrimSpace(rec.Letter.ID),
		FromSession:   strings.TrimSpace(rec.Letter.FromSessionID),
		ToSession:     toID,
		ToLabel:       toLabel,
		ToName:        toName,
		Preview:       truncatePeerRunes(firstPeerLine(rec.Letter.Text), peerPreviewMaxRunes),
		Fate:          string(rec.Fate),
		Reason:        strings.TrimSpace(rec.Reason),
		UpdatedAtUnix: rec.UpdatedAt.Unix(),
	}
}

func (h *peerSessionHandler) peerMarkReplied(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	var in peerMarkRepliedRequest
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	outcome := strings.ToLower(strings.TrimSpace(in.Outcome))
	if outcome != "" && outcome != "completed" && outcome != "done" {
		return capimpl.MarshalJSON(map[string]any{"ok": true, "marked": 0})
	}
	replierID := cmp.Or(strings.TrimSpace(in.SessionID), strings.TrimSpace(req.SessionID))
	if replierID == "" || h.deps.LetterLedger == nil {
		return capimpl.MarshalJSON(map[string]any{"ok": true, "marked": 0})
	}
	marked := 0
	replyRef := strings.TrimSpace(in.ReplyRef)
	if target := strings.TrimSpace(in.TargetSessionID); target != "" {
		marked += peerMarkLettersReplied(h.deps.LetterLedger, replierID, target, cmp.Or(strings.TrimSpace(in.LetterID), replyRef))
	}
	if h.deps.Store != nil {
		if sum, err := h.deps.Store.Get(ctx, replierID); err == nil {
			if originID := peerReportsTo(sum); originID != "" {
				marked += peerMarkLettersReplied(h.deps.LetterLedger, replierID, originID, replyRef)
			}
		}
	}
	if peerTo := strings.TrimSpace(in.PeerTo); peerTo != "" {
		marked += peerMarkLettersReplied(h.deps.LetterLedger, replierID, peerTo, cmp.Or(strings.TrimSpace(in.LetterID), replyRef))
	}
	if reportTo := strings.TrimSpace(in.ReportTo); reportTo != "" {
		marked += peerMarkLettersReplied(h.deps.LetterLedger, replierID, reportTo, replyRef)
	}
	return capimpl.MarshalJSON(map[string]any{"ok": true, "marked": marked})
}

func (h *peerSessionHandler) peerStats(_ context.Context, _ capgate.Request) (json.RawMessage, error) {
	active := 0
	if h.deps.PeerPacer != nil {
		active = h.deps.PeerPacer.PairCount()
	}
	return capimpl.MarshalJSON(PeerStatsResponse{
		ActivePairs: active,
		MaxPairs:    guard.PeerPairLRULimit,
	})
}

func peerReportsTo(sum session.Summary) string {
	if sum.SpawnedFromMeta == nil || !sum.SpawnedFromMeta.ReportBack {
		return ""
	}
	return cmp.Or(strings.TrimSpace(sum.SpawnedFromMeta.CallIn), strings.TrimSpace(sum.SpawnedFromMeta.SessionID))
}
