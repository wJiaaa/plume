// helpers.go 提供 capext 专属的软链拒绝、会话参数校验与工作区写入路径守卫辅助。
package capext

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/workspace"
	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capimpl"
)

// RejectSymlinks 检查目标路径及工作区根（含命中的 ExtraRoots）下逐级祖先目录是否包含符号链接，防止经软链越界访问。
func RejectSymlinks(root, rawPath, abs string, extraRoots ...string) error {
	pair, _ := workspace.ExpandPathPair(root, rawPath)
	lexical := pair.Lexical
	if lexical == "" {
		lexical = strings.TrimSpace(rawPath)
		if !filepath.IsAbs(lexical) && root != "" {
			lexical = filepath.Join(root, lexical)
		}
		lexical = filepath.Clean(lexical)
	}
	for _, p := range []string{lexical, abs} {
		if err := capgate.RejectSymlinkNode(p); err != nil {
			return err
		}
	}
	roots := make([]string, 0, 1+len(extraRoots))
	if strings.TrimSpace(root) != "" {
		roots = append(roots, root)
	}
	for _, extra := range extraRoots {
		if strings.TrimSpace(extra) != "" {
			roots = append(roots, extra)
		}
	}
	for _, candidateRoot := range roots {
		if err := rejectSymlinkAncestorsUnderRoot(candidateRoot, lexical); err != nil {
			return err
		}
	}
	return nil
}

func rejectSymlinkAncestorsUnderRoot(root, lexical string) error {
	rootPair, _ := workspace.ExpandPathPair("", root)
	cleanRoot := rootPair.Lexical
	if cleanRoot == "" {
		cleanRoot = filepath.Clean(root)
	}
	canonRoot := rootPair.Canon
	if canonRoot == "" {
		canonRoot = workspace.Canonical(root)
	}
	for _, base := range []string{cleanRoot, canonRoot} {
		rel, err := filepath.Rel(base, lexical)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			continue
		}
		cur := canonRoot
		for _, seg := range strings.Split(filepath.ToSlash(rel), "/") {
			if seg == "" || seg == "." {
				continue
			}
			cur = filepath.Join(cur, seg)
			if err := capgate.RejectSymlinkNode(cur); err != nil {
				return err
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

func invokeWorktreeOp[Req any, Resp any](ctx context.Context, raw json.RawMessage, fn func(context.Context, Req) (Resp, error)) (json.RawMessage, error) {
	var in Req
	if err := capimpl.DecodePayload(raw, &in); err != nil {
		return nil, err
	}
	res, err := fn(ctx, in)
	if err != nil {
		return nil, mapWorktreeCollabErr(ctx, err)
	}
	return capimpl.MarshalJSON(res)
}

func mapWorktreeCollabErr(ctx context.Context, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, wt.ErrWorktreeMissing), errors.Is(err, wt.ErrBaseMissing):
		return pluginapi.NewError(pluginapi.CodeNotFound, err.Error())
	case errors.Is(err, wt.ErrSessionRunning), errors.Is(err, wt.ErrMainRepoBusy):
		return pluginapi.NewError(pluginapi.CodeBusy, err.Error())
	case errors.Is(err, wt.ErrGitTooOldForMergeTree):
		return pluginapi.NewError(pluginapi.CodeUnsupported, err.Error())
	default:
		return capimpl.MapErr(ctx, err)
	}
}
