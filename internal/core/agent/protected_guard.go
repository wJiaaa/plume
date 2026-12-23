// protected_guard.go 实现宿主权威工具入参与审批红线核验 CheckProtectedToolInput 及严格 JSON 键冲突解码。
package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
)

// ProtectedCheck 描述宿主对单次工具入参或审批请求的权威安全护栏核验结果。
type ProtectedCheck struct {
	IsEscalation   bool
	IsDataDirWrite bool
	MustAskHuman   bool
	MalformedInput bool
}

// Protected 报告该调用或审批请求是否命中任一不可被插件自动放行绕过的硬安全红线。
func (c ProtectedCheck) Protected() bool {
	return c.IsEscalation || c.IsDataDirWrite || c.MustAskHuman || c.MalformedInput
}

// CheckProtectedToolInput 按当前权限档与计划只读态，对工具入参（或审批请求）执行权威安全核验。
// 覆盖严格 JSON 键冲突拒绝、提权、显式 MustAskHuman、写 DataDir、scratch 路径逃逸、密钥与敏感文件读写红线及 LSP rename。
func CheckProtectedToolInput(
	scope workspace.Scope,
	perm PermissionMode,
	readOnly bool,
	toolName string,
	rawInput json.RawMessage,
	req *ApprovalRequest,
) ProtectedCheck {
	var out ProtectedCheck
	name := strings.TrimSpace(toolName)
	if name == "" && req != nil {
		name = strings.TrimSpace(req.ToolName)
	}
	if req != nil {
		out.IsEscalation = req.IsEscalation
		out.MustAskHuman = req.MustAskHuman
		if len(rawInput) == 0 && len(req.ToolInput) > 0 {
			rawInput = req.ToolInput
		}
	}

	var input map[string]any
	if trimmed := bytes.TrimSpace(rawInput); len(trimmed) > 0 {
		decoded, err := decodeStrictJSONObject(trimmed)
		if err != nil {
			out.MalformedInput = true
			return out
		}
		input = decoded
	}

	permNorm := approval.PermissionMode(NormalizePermissionMode(perm))
	escalateArg := approvalBoolArg(input, "escalate")
	if escalateArg && (permNorm != approval.PermissionFull || readOnly) {
		out.IsEscalation = true
	}
	if strings.EqualFold(name, "process.escalate") {
		out.IsEscalation = true
	}
	if name == "bash" || name == "monitor" {
		cmd := approvalStrArg(input, "command", "cmd")
		if cmd == "" && req != nil {
			cmd = strings.TrimSpace(req.Detail)
		}
		if cmd != "" {
			if approval.EvaluateBash(scope, cmd, permNorm, readOnly, escalateArg, "").MustAskHuman {
				out.IsEscalation = true
				out.MustAskHuman = true
			}
			if CommandWritesDataDir(cmd, scope) {
				out.IsDataDirWrite = true
			}
		}
	}

	rawPath := approvalStrArg(input, "path", "file", "filePath", "file_path", "target", "destination")
	if rawPath == "" && req != nil && name != "bash" && name != "monitor" {
		if strings.TrimSpace(req.DiffPath) != "" {
			rawPath = strings.TrimSpace(req.DiffPath)
		} else {
			rawPath = strings.TrimSpace(req.Detail)
		}
	}
	if rawPath != "" {
		resolved, escapedScratch := resolveProtectedGuardPath(scope, rawPath)
		if escapedScratch {
			out.IsDataDirWrite = true
		}
		if isProtectedWriteTool(name, input, req) {
			if isProtectedDataDirTarget(scope, rawPath) || isProtectedDataDirTarget(scope, resolved) {
				out.IsDataDirWrite = true
			}
			if isProjectPlumeConfigPath(resolved) {
				out.MustAskHuman = true
			}
			if wDec := workspace.CheckWrite(scope, resolved); wDec.MustAskHuman {
				out.MustAskHuman = true
				if wDec.IsDataDir {
					out.IsDataDirWrite = true
				}
			}
		} else if isProtectedReadTool(name) {
			if rDec := workspace.CheckRead(scope, resolved); rDec.MustAskHuman {
				out.MustAskHuman = true
			}
		}
	}

	if req != nil && strings.TrimSpace(req.DiffPath) != "" {
		if isProtectedDataDirTarget(scope, req.DiffPath) {
			out.IsDataDirWrite = true
		}
		absDiff := workspace.ExpandAndAbs(scope.CWD, req.DiffPath)
		if isProjectPlumeConfigPath(absDiff) {
			out.MustAskHuman = true
		}
		if wDec := workspace.CheckWrite(scope, absDiff); wDec.MustAskHuman {
			out.MustAskHuman = true
			if wDec.IsDataDir {
				out.IsDataDirWrite = true
			}
		}
	}
	if req != nil && strings.TrimSpace(scope.DataDir) != "" && CommandWritesDataDir(req.Detail, scope) {
		out.IsDataDirWrite = true
	}
	if strings.TrimSpace(scope.DataDir) != "" && rawPath != "" && isProtectedDataDirTarget(scope, rawPath) && !isProtectedReadTool(name) {
		out.IsDataDirWrite = true
	}
	return out
}

func isProtectedWriteTool(name string, input map[string]any, req *ApprovalRequest) bool {
	switch name {
	case "write", "edit":
		return true
	case "lsp":
		op := strings.ToLower(approvalStrArg(input, "operation", "op", "action"))
		return op == "rename"
	default:
		return req != nil && strings.TrimSpace(req.DiffPath) != ""
	}
}

func isProtectedReadTool(name string) bool {
	switch name {
	case "read", "ls", "glob", "grep", "lsp":
		return true
	default:
		return false
	}
}

func isProjectPlumeConfigPath(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	slash := strings.ToLower(strings.ReplaceAll(filepath.ToSlash(workspace.Canonical(path)), `\`, "/"))
	return slash == ".plume/config.json" || strings.HasSuffix(slash, "/.plume/config.json")
}

func resolveProtectedGuardPath(scope workspace.Scope, raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "scratch://") {
		if len(scope.ScratchDirs) == 0 {
			return trimmed, false
		}
		rel := strings.TrimLeft(strings.TrimPrefix(trimmed, "scratch://"), "/")
		base := scope.ScratchDirs[0]
		target := filepath.Clean(filepath.Join(base, filepath.FromSlash(rel)))
		if !workspace.WithinOrIs(base, target) {
			return target, true
		}
		return target, false
	}
	return workspace.ExpandAndAbs(scope.CWD, trimmed), false
}

// decodeStrictJSONObject 严格解析顶层 JSON 对象，拒绝非对象根、尾随垃圾以及大小写折叠后冲突的重复键
// （防止 {"path":"safe.txt","PATH":".env"} 绕过 map 键查询却命中大小写不敏感的结构体解码）。
func decodeStrictJSONObject(raw []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return nil, fmt.Errorf("tool input must be a JSON object")
	}
	out := make(map[string]any)
	seenFold := make(map[string]struct{})
	for dec.More() {
		ktok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := ktok.(string)
		if !ok {
			return nil, fmt.Errorf("invalid object key")
		}
		folded := strings.ToLower(key)
		if _, dup := seenFold[folded]; dup {
			return nil, fmt.Errorf("duplicate or case-colliding key %q", key)
		}
		seenFold[folded] = struct{}{}
		var val any
		if err := dec.Decode(&val); err != nil {
			return nil, err
		}
		out[key] = val
	}
	endTok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if endDelim, ok := endTok.(json.Delim); !ok || endDelim != '}' {
		return nil, fmt.Errorf("unterminated JSON object")
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, fmt.Errorf("unexpected trailing JSON data")
	}
	return out, nil
}
