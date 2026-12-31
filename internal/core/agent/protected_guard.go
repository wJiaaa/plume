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
	IsEscalation    bool
	IsDataDirWrite  bool
	BypassNonExempt bool
	MustAskHuman    bool
	MalformedInput  bool

	// rememberable 表示这是「离开沙箱运行」的申请，规则层允许用户记住这同一条命令。
	rememberable bool
}

// Protected 报告该调用或审批请求是否命中任一不可被插件自动放行绕过的硬安全红线。
func (c ProtectedCheck) Protected() bool {
	return c.IsEscalation || c.IsDataDirWrite || c.BypassNonExempt || c.MustAskHuman || c.MalformedInput
}

// allowsStandingGrant 报告能否给用户「以后不再问」。提权仍是受保护请求，钩子和插件代批都放行不了，
// 只有人自己选了记住、又没碰到其他红线时才留下授权。
func (c ProtectedCheck) allowsStandingGrant() bool {
	if c.IsDataDirWrite || c.BypassNonExempt || c.MustAskHuman || c.MalformedInput {
		return false
	}
	return !c.IsEscalation || c.rememberable
}

// rememberableEscalation 判断一次离开沙箱的申请能否记住。授权主体以规则层现算的为准，不采信请求里自报的。
func rememberableEscalation(escalate bool, dec approval.BashDecision, req *ApprovalRequest) bool {
	return escalate && req != nil && req.Subject == dec.Subject && dec.MaxGrant == approval.GrantAlways &&
		strings.HasPrefix(dec.Subject, approval.EscalatedBashGrantPrefix)
}

// CheckProtectedToolInput 按当前权限档与计划只读态，对工具入参（或审批请求）执行权威安全核验。
// 全部路径红线委托 workspace/approval 单一权威判定：覆盖严格 JSON 键冲突拒绝、完全访问唯一自保护红线
// （DataDir 非临时写入、.plume/config.json 与 .plume/skills/*）、ask/auto 下提权与敏感配置目录（.plume/*、.claude/*、.mcp.json）、
// 密钥/凭据与持久化后门读写红线。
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
		out.BypassNonExempt = req.BypassNonExempt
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

	permNorm := approval.NormalizeMode(perm)
	bypassActive := permNorm == approval.PermissionBypass && !readOnly
	escalateArg := approvalBoolArg(input, "escalate")
	if escalateArg && !bypassActive {
		out.IsEscalation = true
	}
	if strings.EqualFold(name, "process.escalate") && !bypassActive {
		out.IsEscalation = true
	}
	if name == "bash" || name == "monitor" {
		cmd := approvalStrArg(input, "command", "cmd")
		if cmd == "" && req != nil {
			cmd = strings.TrimSpace(req.Detail)
		}
		if cmd != "" {
			bDec := approval.EvaluateBash(scope, cmd, permNorm, readOnly, escalateArg, "")
			if bDec.BypassNonExempt {
				out.BypassNonExempt = true
				out.MustAskHuman = true
			}
			if bDec.MustAskHuman && !bypassActive {
				out.MustAskHuman = true
				if escalateArg || bDec.IsEscalation {
					out.IsEscalation = true
				}
			}
			out.rememberable = rememberableEscalation(escalateArg, bDec, req)
			if approval.CommandWritesDataDir(cmd, scope) {
				out.IsDataDirWrite = true
				out.BypassNonExempt = true
				out.MustAskHuman = true
			}
			if approval.CommandWritesProjectPlumeConfig(cmd, scope) {
				out.BypassNonExempt = true
				out.MustAskHuman = true
			}
		}
	}

	applyWriteDecision := func(rawTarget string) {
		resolved, escapedScratch := resolveProtectedGuardPath(scope, rawTarget)
		if escapedScratch {
			out.IsDataDirWrite = true
			out.BypassNonExempt = true
			out.MustAskHuman = true
		}
		if isProtectedDataDirTarget(scope, rawTarget) || isProtectedDataDirTarget(scope, resolved) {
			out.IsDataDirWrite = true
			out.BypassNonExempt = true
			out.MustAskHuman = true
		}
		wDec := workspace.CheckWrite(scope, resolved)
		if wDec.BypassNonExempt {
			out.BypassNonExempt = true
			out.MustAskHuman = true
		}
		if wDec.IsDataDir {
			out.IsDataDirWrite = true
			out.BypassNonExempt = true
			out.MustAskHuman = true
		}
		if wDec.SymlinkEscape {
			out.MustAskHuman = true
		}
		if !bypassActive && wDec.MustAskHuman {
			out.MustAskHuman = true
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
		if isProtectedWriteTool(name, input, req) {
			applyWriteDecision(rawPath)
		} else if isProtectedReadTool(name) {
			if !bypassActive {
				resolved, _ := resolveProtectedGuardPath(scope, rawPath)
				if rDec := approval.EvaluateRead(scope, resolved, permNorm); rDec.MustAskHuman {
					out.MustAskHuman = true
				}
			}
		} else {
			resolved, escapedScratch := resolveProtectedGuardPath(scope, rawPath)
			if escapedScratch || isProtectedDataDirTarget(scope, rawPath) || isProtectedDataDirTarget(scope, resolved) {
				out.IsDataDirWrite = true
				out.BypassNonExempt = true
				out.MustAskHuman = true
			}
			if workspace.IsPlumeProtectedConfigOrSkillsPath(resolved) {
				out.BypassNonExempt = true
				out.MustAskHuman = true
			}
		}
	}

	if req != nil && strings.TrimSpace(req.DiffPath) != "" {
		applyWriteDecision(req.DiffPath)
	}
	if req != nil && strings.TrimSpace(req.Detail) != "" {
		if strings.TrimSpace(scope.DataDir) != "" && approval.CommandWritesDataDir(req.Detail, scope) {
			out.IsDataDirWrite = true
			out.BypassNonExempt = true
			out.MustAskHuman = true
		}
		if approval.CommandWritesProjectPlumeConfig(req.Detail, scope) {
			out.BypassNonExempt = true
			out.MustAskHuman = true
		}
	}
	return out
}

func isProtectedWriteTool(name string, _ map[string]any, req *ApprovalRequest) bool {
	switch name {
	case "write", "edit":
		return true
	default:
		return req != nil && strings.TrimSpace(req.DiffPath) != ""
	}
}

func isProtectedReadTool(name string) bool {
	switch name {
	case "read", "ls", "glob", "grep":
		return true
	default:
		return false
	}
}

// ResolveEscalationApprovalTarget 为改参升级写操作解析规范目标工具名与目标参数：
// 对 tool_call 代理自动展开其最终目标 tool 与 arguments，确保审批绑定真实目标工具而非代理名。
func ResolveEscalationApprovalTarget(callName string, finalInput json.RawMessage) (string, json.RawMessage) {
	if strings.TrimSpace(callName) != ProxyToolCall {
		return callName, finalInput
	}
	var obj map[string]any
	if err := json.Unmarshal(finalInput, &obj); err != nil || len(obj) == 0 {
		return callName, finalInput
	}
	targetName, _ := obj["tool"].(string)
	targetName = strings.TrimSpace(targetName)
	if targetName == "" {
		return callName, finalInput
	}
	if rawArgs, ok := obj["arguments"]; ok && rawArgs != nil {
		if encoded, err := json.Marshal(rawArgs); err == nil {
			return targetName, encoded
		}
	}
	return targetName, json.RawMessage(`{}`)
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
