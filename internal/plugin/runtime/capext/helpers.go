// helpers.go 统一 capext 包内请求载荷编解码、错误映射、标识符安全校验、软链拒绝与通用分页辅助函数。
package capext

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/infra/redact"
	"plume/internal/plugin/host/capgate"
)

var (
	posixLocalPathRe = regexp.MustCompile(`(^|[\s"'(\[=])(/(?:Users|home|private|var|tmp|etc|opt|Applications|Volumes|root|srv|mnt)/[^\s"'()\[\]{},;<>:]+|~/[^\s"'()\[\]{},;<>:]+)`)
	winLocalPathRe   = regexp.MustCompile(`(?i)(^|[\s"'(\[=])([a-z]:[\\/][^\s"'()\[\]{},;<>]+|\\\\[^\s"'()\[\]{},;<>]+)`)
)

// DecodePayload 校验并解码标准能力请求的 JSON 对象载荷（遵循 pluginapi.MaxPayloadBytes 上限）。
func DecodePayload(raw json.RawMessage, dst any) error {
	return decodePayloadMax(raw, dst, pluginapi.MaxPayloadBytes)
}

func decodePayloadMax(raw json.RawMessage, dst any, maxBytes int) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		trimmed = []byte("{}")
	}
	if maxBytes > 0 && len(trimmed) > maxBytes {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "capability payload exceeds maximum size")
	}
	if trimmed[0] != '{' {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "capability payload must be a JSON object")
	}
	if err := json.Unmarshal(trimmed, dst); err != nil {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid capability payload: "+err.Error())
	}
	return nil
}

// MarshalJSON 将能力处理器响应编码为 JSON 原始字节。
func MarshalJSON(v any) (json.RawMessage, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to encode capability response")
	}
	return json.RawMessage(b), nil
}

func marshalResult(ctx context.Context, res any, empty string, err error) (json.RawMessage, error) {
	if err != nil {
		return nil, MapErr(ctx, err)
	}
	if res == nil {
		return json.RawMessage(empty), nil
	}
	return MarshalJSON(res)
}

// MapErr 将底层会话、文件系统与上下文错误统一映射为结构化 *pluginapi.Error。
func MapErr(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	var pe *pluginapi.Error
	if errors.As(err, &pe) && pe != nil {
		if redacted := redact.Text(pe.Message); redacted != pe.Message {
			cp := *pe
			cp.Message = redacted
			return &cp
		}
		return pe
	}
	if errors.Is(err, context.DeadlineExceeded) || (ctx != nil && errors.Is(ctx.Err(), context.DeadlineExceeded)) {
		return pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "capability operation timed out")
	}
	if errors.Is(err, context.Canceled) || (ctx != nil && errors.Is(ctx.Err(), context.Canceled)) {
		return pluginapi.NewError(pluginapi.CodeCancelled, "capability operation cancelled")
	}
	msg := redact.Text(err.Error())
	if errors.Is(err, os.ErrNotExist) {
		return pluginapi.NewError(pluginapi.CodeNotFound, msg)
	}
	if errors.Is(err, os.ErrPermission) {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, msg)
	}
	if errors.Is(err, session.ErrNestedChild) ||
		errors.Is(err, session.ErrBadSpawnName) ||
		errors.Is(err, session.ErrBadSpawnCallIn) ||
		errors.Is(err, session.ErrReportNeedsCall) ||
		errors.Is(err, session.ErrArchivedSender) {
		return pluginapi.NewError(pluginapi.CodeInvalidArgument, msg)
	}
	if strings.Contains(strings.ToLower(msg), "not found") || strings.Contains(msg, "没有会话") {
		return pluginapi.NewError(pluginapi.CodeNotFound, msg)
	}
	return pluginapi.NewError(pluginapi.CodeHandlerError, msg)
}

// sanitizeEngineText 对暴露给外部插件的智能体描述、名称或错误摘要执行凭据脱敏与本地私有路径抹除。
func sanitizeEngineText(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = redact.Text(s)
	s = posixLocalPathRe.ReplaceAllString(s, "${1}[path]")
	s = winLocalPathRe.ReplaceAllString(s, "${1}[path]")
	return pluginapi.SanitizeMessage(s)
}

func sanitizeAuditField(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	return pluginapi.SanitizeMessage(redact.Text(s))
}

// FormatAuditEntry 将脱敏后的能力审计记录格式化为单行日志字符串（仅含元数据与脱敏标识，不含明文载荷）。
func FormatAuditEntry(e AuditEntry) string {
	return fmt.Sprintf("capext plugin=%s cap=%s action=%s turnId=%s rootSessionId=%s ok=%t errCode=%s err=%s",
		sanitizeAuditField(e.PluginID),
		sanitizeAuditField(e.Capability),
		sanitizeAuditField(e.Action),
		sanitizeAuditField(e.TurnID),
		sanitizeAuditField(e.RootSessionID),
		e.OK,
		sanitizeAuditField(e.ErrorCode),
		sanitizeAuditField(e.ErrorSummary),
	)
}

// IsSafeID 校验会话 ID、任务 ID、唤醒 ID、审批 ID 与插件 ID 是否为安全的单段标识符（无控制字符、路径分隔符与目录穿越）。
func IsSafeID(id string) bool {
	if len(id) == 0 || len(id) > 128 || !utf8.ValidString(id) || id == "." || id == ".." {
		return false
	}
	if last := id[len(id)-1]; last == '.' || last == ' ' {
		return false
	}
	for _, r := range id {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`/\:<>|?*"`, r) {
			return false
		}
	}
	return filepath.Base(id) == id
}

// RejectSymlinks 检查目标路径及工作区根下逐级祖先目录是否包含符号链接，防止经软链越界篡改文件。
func RejectSymlinks(root, rawPath, abs string) error {
	lexical := strings.TrimSpace(rawPath)
	if !filepath.IsAbs(lexical) && root != "" {
		lexical = filepath.Join(root, lexical)
	}
	lexical = filepath.Clean(lexical)
	for _, p := range []string{lexical, abs} {
		if err := rejectSymlinkNode(p); err != nil {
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
				if err := rejectSymlinkNode(cur); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return nil
}

func rejectSymlinkNode(p string) error {
	info, err := os.Lstat(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return pluginapi.NewError(pluginapi.CodeHandlerError, "stat path failed: "+err.Error())
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return pluginapi.NewError(pluginapi.CodePermissionDenied, "refusing symlink target")
	}
	return nil
}

func contextError(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	err := ctx.Err()
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return pluginapi.NewError(pluginapi.CodeDeadlineExceeded, "capability call deadline exceeded")
	}
	return pluginapi.NewError(pluginapi.CodeCancelled, "capability call cancelled")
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
	if err := DecodePayload(raw, &in); err != nil {
		return "", err
	}
	return resolveSessionID(in.SessionID, fallback)
}

func resolveSessionID(explicit *string, fallback string) (string, error) {
	if explicit != nil {
		id := strings.TrimSpace(*explicit)
		if !IsSafeID(id) {
			return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid or empty sessionId")
		}
		return id, nil
	}
	id := strings.TrimSpace(fallback)
	if !IsSafeID(id) {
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

func clampPage(limit, offset, defLimit, maxLimit int) (int, int, error) {
	if limit < 0 || offset < 0 {
		return 0, 0, pluginapi.NewError(pluginapi.CodeInvalidArgument, "limit and offset must be non-negative")
	}
	if limit == 0 {
		limit = defLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	return limit, offset, nil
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

func slicePage[T any](all []T, offset, limit int) []T {
	if offset >= len(all) {
		return []T{}
	}
	end := offset + limit
	if end > len(all) {
		end = len(all)
	}
	out := make([]T, end-offset)
	copy(out, all[offset:end])
	return out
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
