// workspace_git.go 实现只读 workspace.git 能力处理器：白名单参数解析、工作区边界校验与统一 JSON 对象响应规范化。
package capext

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/workspace"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capimpl"
)

const (
	extDefaultGitLogLimit = 20
	extMaxGitLogLimit     = 200
)

func (g *extGateway) handleWorkspaceGit(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	if g.deps.GitOps == nil {
		return nil, pluginapi.NewError(pluginapi.CodeUnsupported, "workspace.git capability is not configured")
	}
	tc, ok := g.r.LookupCall(req.CallID)
	if !ok || tc == nil {
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "missing active tool context for callId")
	}
	var in struct {
		Op, CWD, Path string
		Staged        bool
		Limit         int
		Args          []string
	}
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action == "" || action == "git" {
		action = strings.ToLower(strings.TrimSpace(in.Op))
	}
	switch action {
	case "status", "diff", "log":
		if err := applyGitReadArgs(action, in.Args, &in.Staged, &in.Path, &in.Limit); err != nil {
			return nil, err
		}
		absCWD, err := extValidateGitPath(tc.Scope, g.deps.DataDir, pickFirst(in.CWD, tc.Scope.CWD), append([]string{tc.Scope.CWD}, tc.Scope.ExtraRoots...))
		if err != nil {
			return nil, err
		}
		if action == "status" {
			res, err := g.deps.GitOps.Status(ctx, absCWD)
			if err != nil {
				return nil, capimpl.MapErr(ctx, err)
			}
			return normalizeGitStatusResponse(res)
		}
		if action == "diff" {
			safePath, err := extValidateGitDiffRel(tc.Scope, g.deps.DataDir, absCWD, in.Path)
			if err != nil {
				return nil, err
			}
			diff, err := g.deps.GitOps.Diff(ctx, absCWD, in.Staged, safePath)
			return capimpl.MarshalResult(ctx, map[string]any{"output": diff, "diff": diff, "cwd": absCWD, "staged": in.Staged}, "{}", err)
		}
		if in.Limit < 0 {
			return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, "git log limit must be non-negative")
		}
		if in.Limit == 0 {
			in.Limit = extDefaultGitLogLimit
		}
		res, err := g.deps.GitOps.Log(ctx, absCWD, min(in.Limit, extMaxGitLogLimit))
		if err != nil {
			return nil, capimpl.MapErr(ctx, err)
		}
		return normalizeGitLogResponse(res)
	case "commit", "push", "pull", "fetch", "checkout", "switch", "reset", "clean", "add",
		"rm", "mv", "merge", "rebase", "cherry-pick", "stash", "tag", "branch", "init", "clone", "apply", "am", "revert", "restore":
		return nil, pluginapi.NewError(pluginapi.CodePermissionDenied, fmt.Sprintf("workspace.git is read-only; action %q is forbidden", action))
	default:
		return nil, pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unsupported workspace.git action %q", action))
	}
}

func applyGitReadArgs(action string, args []string, staged *bool, diffPath *string, limit *int) error {
	if len(args) == 0 {
		return nil
	}
	switch action {
	case "status":
		for _, a := range args {
			switch strings.TrimSpace(a) {
			case "", "-s", "--short", "--porcelain", "-b", "--branch":
			default:
				return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unsupported git status arg %q", a))
			}
		}
	case "diff":
		afterDash := false
		for _, raw := range args {
			a := strings.TrimSpace(raw)
			if a == "" {
				continue
			}
			if !afterDash && a == "--" {
				afterDash = true
				continue
			}
			if !afterDash && (a == "--staged" || a == "--cached") {
				*staged = true
				continue
			}
			if !afterDash && strings.HasPrefix(a, "-") {
				return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unsupported git diff arg %q", a))
			}
			if strings.TrimSpace(*diffPath) == "" {
				*diffPath = a
			}
		}
	case "log":
		for i := 0; i < len(args); i++ {
			a := strings.TrimSpace(args[i])
			if a == "" {
				continue
			}
			var rawN string
			switch {
			case a == "-n" || a == "--max-count":
				if i+1 >= len(args) {
					return pluginapi.NewError(pluginapi.CodeInvalidArgument, "missing git log limit value")
				}
				i++
				rawN = strings.TrimSpace(args[i])
			case strings.HasPrefix(a, "-n"):
				rawN = strings.TrimPrefix(a, "-n")
			case strings.HasPrefix(a, "--max-count="):
				rawN = strings.TrimPrefix(a, "--max-count=")
			case strings.HasPrefix(a, "-") && len(a) > 1 && a[1] >= '0' && a[1] <= '9':
				rawN = a[1:]
			default:
				return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("unsupported git log arg %q", a))
			}
			n, err := strconv.Atoi(rawN)
			if err != nil || n < 0 {
				return pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("invalid git log limit %q", rawN))
			}
			if *limit == 0 {
				*limit = n
			}
		}
	}
	return nil
}

func normalizeGitStatusResponse(res any) (json.RawMessage, error) {
	if res == nil {
		return capimpl.MarshalJSON(map[string]any{"output": ""})
	}
	if s, ok := res.(string); ok {
		return capimpl.MarshalJSON(map[string]any{"output": s})
	}
	raw, err := capimpl.MarshalJSON(res)
	if err != nil {
		return nil, err
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return capimpl.MarshalJSON(map[string]any{"output": string(raw)})
	}
	out := map[string]any{}
	branch := gitMapString(obj, "branch", "Branch")
	if branch != "" {
		out["branch"] = branch
	}
	dirty, hasDirty := gitMapBool(obj, "dirty", "Dirty")
	entries := gitMapSlice(obj, "entries", "changes", "Changes")
	if !hasDirty && entries != nil {
		dirty, hasDirty = len(entries) > 0, true
	}
	if hasDirty {
		out["dirty"] = dirty
	}
	if entries != nil {
		out["entries"] = entries
	}
	output := gitMapString(obj, "output", "Output")
	if output == "" {
		if branch != "" {
			state := "clean"
			if dirty {
				state = "dirty"
			}
			output = fmt.Sprintf("branch: %s (%s)", branch, state)
		} else {
			output = string(raw)
		}
	}
	out["output"] = output
	return capimpl.MarshalJSON(out)
}

func normalizeGitLogResponse(res any) (json.RawMessage, error) {
	if res == nil {
		return capimpl.MarshalJSON(map[string]any{"output": "", "entries": []any{}})
	}
	if s, ok := res.(string); ok {
		return capimpl.MarshalJSON(map[string]any{"output": s, "entries": []any{}})
	}
	raw, err := capimpl.MarshalJSON(res)
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		var obj map[string]any
		if json.Unmarshal(trimmed, &obj) == nil && obj != nil {
			entries := gitMapSlice(obj, "entries", "commits", "Commits")
			if entries == nil {
				entries = []any{}
			}
			output := gitMapString(obj, "output", "Output")
			if output == "" {
				output = formatGitLogEntries(entries)
			}
			return capimpl.MarshalJSON(map[string]any{"output": output, "entries": entries})
		}
	}
	var entries []any
	if err := json.Unmarshal(trimmed, &entries); err != nil {
		return capimpl.MarshalJSON(map[string]any{"output": string(trimmed), "entries": []any{}})
	}
	if entries == nil {
		entries = []any{}
	}
	return capimpl.MarshalJSON(map[string]any{"output": formatGitLogEntries(entries), "entries": entries})
}

func formatGitLogEntries(entries []any) string {
	lines := make([]string, 0, len(entries))
	for _, item := range entries {
		m, ok := item.(map[string]any)
		if !ok {
			if b, err := json.Marshal(item); err == nil {
				lines = append(lines, string(b))
			}
			continue
		}
		hash := gitMapString(m, "shortSHA", "ShortSHA", "hash", "sha", "SHA")
		subj := gitMapString(m, "subject", "Subject", "message", "Message")
		if hash != "" || subj != "" {
			lines = append(lines, strings.TrimSpace(hash+" "+subj))
		}
	}
	return strings.Join(lines, "\n")
}

func gitMapString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func gitMapBool(m map[string]any, keys ...string) (bool, bool) {
	for _, k := range keys {
		if v, ok := m[k].(bool); ok {
			return v, true
		}
	}
	return false, false
}

func gitMapSlice(m map[string]any, keys ...string) []any {
	for _, k := range keys {
		if v, ok := m[k].([]any); ok {
			return v
		}
	}
	return nil
}

func extValidateGitPath(scope workspace.Scope, depsDataDir, raw string, roots []string) (string, error) {
	if raw == "" || strings.ContainsRune(raw, '\x00') {
		return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "workspace cwd is not set")
	}
	if _, escaped := workspace.CheckSymlinkWriteEscape(scope, raw); escaped {
		return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "git path symlink escapes workspace boundary")
	}
	abs := workspace.ExpandAndAbs(scope.CWD, raw)
	if abs == "" {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid git path")
	}
	if extTouchesDataDir(scope.DataDir, depsDataDir, abs) || workspace.IsSecretPath(abs) {
		return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "git path targets protected directory")
	}
	for _, root := range roots {
		if root != "" && workspace.WithinOrIs(root, abs) {
			return abs, nil
		}
	}
	return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "git path is outside workspace boundary")
}

func extValidateGitDiffRel(scope workspace.Scope, depsDataDir, absCWD, rawPath string) (string, error) {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" {
		return "", nil
	}
	if strings.ContainsRune(trimmed, '\x00') || strings.HasPrefix(trimmed, "-") {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid git diff path")
	}
	absFile, err := extValidateGitPath(workspace.Scope{CWD: absCWD, DataDir: scope.DataDir}, depsDataDir, trimmed, []string{absCWD})
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(workspace.Canonical(absCWD), workspace.Canonical(absFile))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "git diff path is outside git cwd")
	}
	return filepath.ToSlash(rel), nil
}
