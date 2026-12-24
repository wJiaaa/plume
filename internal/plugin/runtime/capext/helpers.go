// helpers.go 提供 capext 专属的软链拒绝、会话参数校验、工作区写入路径守卫及 sessions.peer 策略清洗与脱敏统计辅助。
package capext

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/infra/redact"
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
	// PeerActionStats 复用 pluginapi.PeerActionStats 权威动作常量。
	PeerActionStats = pluginapi.PeerActionStats
	// PeerLetterChangedRPCMethod 是宿主在 LetterLedger 状态变化时通知 plume.sessions 实时刷新回执卡的 UI RPC 方法名。
	PeerLetterChangedRPCMethod = "receipts.changed"
)

// PeerStatsResponse 复用 pluginapi.PeerStatsResponse 权威脱敏聚合统计契约。
type PeerStatsResponse = pluginapi.PeerStatsResponse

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

func (h *peerSessionHandler) peerStats(_ context.Context, _ capgate.Request) (json.RawMessage, error) {
	resp := PeerStatsResponse{
		MaxPairs: guard.PeerPairLRULimit,
	}
	if h.deps.PeerPacer != nil {
		resp.ActivePairs = h.deps.PeerPacer.PairCount()
	}
	if h.deps.LetterLedger != nil {
		for _, rec := range h.deps.LetterLedger.ListAll() {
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
	return capimpl.MarshalJSON(resp)
}

func peerSameWorkspace(
	ctx context.Context,
	a, b session.Summary,
	commonDirFn func(ctx context.Context, cwd string) (string, error),
) bool {
	if projA := strings.TrimSpace(a.ProjectID); projA != "" && projA == strings.TrimSpace(b.ProjectID) {
		return true
	}
	cwdA, cwdB := strings.TrimSpace(a.CWD), strings.TrimSpace(b.CWD)
	if cwdA == "" || cwdB == "" || commonDirFn == nil {
		return false
	}
	commonA, errA := commonDirFn(ctx, cwdA)
	if errA != nil || strings.TrimSpace(commonA) == "" {
		return false
	}
	commonB, errB := commonDirFn(ctx, cwdB)
	if errB != nil || strings.TrimSpace(commonB) == "" {
		return false
	}
	return peerSameCommonDir(filepath.Clean(strings.TrimSpace(commonA)), filepath.Clean(strings.TrimSpace(commonB)))
}

func sanitizePeerLetterPayload(
	ctx context.Context,
	self, target session.Summary,
	rawLabel, rawText string,
	commonDirFn func(ctx context.Context, cwd string) (string, error),
) (label, text, cwd string) {
	label = prompt.SanitizePeerLabel(rawLabel)
	text = prompt.SanitizePeerText(rawText)
	cwd = strings.TrimSpace(self.CWD)
	if !peerSameWorkspace(ctx, self, target, commonDirFn) {
		cwd = ""
		home, _ := os.UserHomeDir()
		text = redact.TextWithHome(text, home)
	}
	return label, text, cwd
}

func sanitizePeerListEntry(peer session.Summary, sameWS bool, rawTodo, homeDir string) (title, cwd, todo string) {
	title = prompt.SanitizePeerLabel(strings.TrimSpace(peer.Title))
	cwd = strings.TrimSpace(peer.CWD)
	todo = prompt.SanitizePeerText(strings.TrimSpace(rawTodo))
	if !sameWS {
		cwd = ""
		title = redact.TextWithHome(title, homeDir)
		todo = redact.TextWithHome(todo, homeDir)
	}
	return title, cwd, todo
}

func buildPeerRecordSanitizer(sameWS bool, homeDir string) func(string) string {
	return func(raw string) string {
		clean := prompt.SanitizePeerText(raw)
		if !sameWS {
			clean = redact.TextWithHome(clean, homeDir)
		}
		return clean
	}
}

func peerSameCommonDir(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func firstPeerLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

func truncatePeerRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || s == "" {
		return ""
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return "…"
	}
	return string(r[:maxRunes-1]) + "…"
}

func resolvePeerSendPolicy(
	ctx context.Context,
	peerOps PeerOps,
	self, target session.Summary,
) (fromMode, toMode string, policy delivery.InboundPolicy) {
	var liveMap map[string]PeerLiveInfo
	if peerOps != nil {
		liveMap = peerOps.LiveStatuses(ctx, []string{self.ID, target.ID})
	}
	fromMode = strings.TrimSpace(liveMap[self.ID].Permission)
	toInfo := liveMap[target.ID]
	toMode = strings.TrimSpace(toInfo.Permission)
	if strings.TrimSpace(string(toInfo.InboundPolicy)) != "" {
		policy = delivery.NormalizeInboundPolicy(string(toInfo.InboundPolicy))
	} else {
		policy = delivery.NormalizeInboundPolicy(target.PeerInbound)
	}
	return fromMode, toMode, policy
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
