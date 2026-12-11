// hook_guard.go 强制构建 hooks.ApprovalGuard 安全护栏，严禁任何钩子 allow 决策绕过提权审批或写 <dataDir> 审批。
package ext

import (
	"path/filepath"
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/hooks"
	"plume/internal/core/agent/runtime/lsp"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
)

// BuildApprovalGuard 根据当前工具调用上下文、工具名与入参强制构造 hooks.ApprovalGuard。
// 命中以下任一条件时，底层 hooks.Engine 与桥接层都会禁止任何 hook allow 跳过人工审批：
//  1. 显式提权（bash/monitor escalate=true）或审批矩阵判定必须人审（MustAskHuman，含密钥/高危命令）；
//  2. 向受保护 <dataDir>（非 scratch 临时目录）写入或修改文件（write/edit/lsp rename/bash 重定向/scratch 路径逃逸）；
//  3. 非审批人机交互卡（ask_user/submit_plan 或显式 nonApproval=true）置 NonApprovalPrompt=true 直接跳过 PermissionRequest 钩子。
func BuildApprovalGuard(
	tc *agent.ToolContext,
	toolName string,
	input map[string]any,
	req *agent.ApprovalRequest,
	nonApproval bool,
) hooks.ApprovalGuard {
	name := strings.TrimSpace(toolName)
	guard := hooks.ApprovalGuard{
		NonApprovalPrompt: nonApproval || isNonApprovalTool(name),
	}
	if input == nil && req != nil && len(req.ToolInput) > 0 {
		decoded, err := decodeJSONObject(req.ToolInput)
		if err != nil {
			// 无法解析原始工具入参时 fail-closed，禁止任何钩子 allow 绕过人工审批。
			guard.ElevationRequired = true
		} else {
			input = decoded
		}
	}
	// 所有不允许「以后不再问」的高危/提权/保护目录/密钥审批一律强制锁护栏（fail-closed）。
	if req != nil && !req.AllowAlways && !guard.NonApprovalPrompt {
		guard.ElevationRequired = true
	}
	if tc != nil {
		guard.DataDir = tc.Scope.DataDir
		guard.ScratchDirs = append([]string(nil), tc.Scope.ScratchDirs...)
	}

	var scope workspace.Scope
	perm := approval.PermissionAuto
	readOnly := false
	if tc != nil {
		scope = tc.Scope
		perm = approval.PermissionMode(agent.NormalizePermissionMode(tc.Permission))
		readOnly = tc.EffectiveReadOnly
	}

	// 1. 优先检查命令类工具（bash / monitor）：提权、MustAskHuman 与命令写 <dataDir> 目标。
	if name == "bash" || name == "monitor" {
		cmd := extractStringArg(input, "command", "cmd")
		if cmd == "" && req != nil {
			cmd = strings.TrimSpace(req.Detail)
		}
		escalate := extractBoolArg(input, "escalate")
		reason := extractStringArg(input, "reason")
		if escalate && (perm != approval.PermissionFull || readOnly) {
			guard.ElevationRequired = true
		}
		if cmd != "" {
			dec := approval.EvaluateBash(scope, cmd, perm, readOnly, escalate, reason)
			if dec.MustAskHuman {
				guard.ElevationRequired = true
			}
			for _, target := range approval.CommandWriteTargets(cmd, scope.CWD) {
				if isProtectedDataDirTarget(scope, target) {
					guard.ProtectedDataDirWrite = true
					guard.TargetPath = target
					break
				}
			}
		}
	}

	// 2. 检查文件写入类工具（write / edit / lsp rename）与审批请求里附带的目标写路径。
	rawPath := extractStringArg(input, "path", "file", "filePath", "file_path", "target", "destination")
	if rawPath == "" && req != nil {
		rawPath = firstNonEmptyStr(req.DiffPath, req.Detail)
	}
	if rawPath != "" {
		resolved, escapedScratch := resolveGuardPath(scope, rawPath)
		if escapedScratch {
			guard.ProtectedDataDirWrite = true
			guard.TargetPath = resolved
		}
		isWriteOp := isWriteToolOperation(name, input, req)
		if isWriteOp {
			guard.TargetPath = resolved
			if isProtectedDataDirTarget(scope, resolved) {
				guard.ProtectedDataDirWrite = true
			}
			if wDec := workspace.CheckWrite(scope, resolved); wDec.MustAskHuman {
				guard.ElevationRequired = true
				if wDec.IsDataDir {
					guard.ProtectedDataDirWrite = true
				}
			}
		} else if isReadToolOperation(name) {
			if rDec := workspace.CheckRead(scope, resolved); rDec.MustAskHuman {
				guard.ElevationRequired = true
			}
		}
	}

	// 3. 对 ApprovalRequest.DiffPath 做无条件兜底核验（保护数据目录 + 密钥/敏感写矩阵）。
	if req != nil && strings.TrimSpace(req.DiffPath) != "" {
		absDiff := workspace.ExpandAndAbs(scope.CWD, req.DiffPath)
		if isProtectedDataDirTarget(scope, absDiff) {
			guard.ProtectedDataDirWrite = true
			guard.TargetPath = absDiff
		}
		if wDec := workspace.CheckWrite(scope, absDiff); wDec.MustAskHuman {
			guard.ElevationRequired = true
			if wDec.IsDataDir {
				guard.ProtectedDataDirWrite = true
				guard.TargetPath = absDiff
			}
		}
	}

	return guard
}

// isGuardLocked 报告安全护栏是否已锁定人工审批（任何钩子 allow 决策绝不可绕过）。
func isGuardLocked(g hooks.ApprovalGuard) bool {
	if g.ElevationRequired || g.ProtectedDataDirWrite {
		return true
	}
	if g.DataDir != "" && g.TargetPath != "" {
		return workspace.IsDataDirPath(g.DataDir, g.TargetPath) && !workspace.IsScratchPath(g.ScratchDirs, g.TargetPath)
	}
	return false
}

func isNonApprovalTool(name string) bool {
	switch name {
	case "ask_user", "submit_plan":
		return true
	default:
		return false
	}
}

func isWriteToolOperation(name string, input map[string]any, req *agent.ApprovalRequest) bool {
	switch name {
	case "write", "edit":
		return true
	case "lsp":
		op := extractStringArg(input, "operation", "op", "action")
		return lsp.OperationPermissionClass(lsp.Operation(strings.ToLower(op))) == lsp.PermissionWrite
	default:
		return req != nil && strings.TrimSpace(req.DiffPath) != ""
	}
}

func isReadToolOperation(name string) bool {
	switch name {
	case "read", "ls", "glob", "grep", "lsp":
		return true
	default:
		return false
	}
}

func isProtectedDataDirTarget(scope workspace.Scope, rawOrAbs string) bool {
	if strings.TrimSpace(scope.DataDir) == "" || strings.TrimSpace(rawOrAbs) == "" {
		return false
	}
	abs := workspace.ExpandAndAbs(scope.CWD, rawOrAbs)
	return workspace.IsDataDirPath(scope.DataDir, abs) && !workspace.IsScratchPath(scope.ScratchDirs, abs)
}

func resolveGuardPath(scope workspace.Scope, raw string) (string, bool) {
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

func extractStringArg(input map[string]any, keys ...string) string {
	if len(input) == 0 {
		return ""
	}
	for _, k := range keys {
		if raw, ok := input[k]; ok {
			if s, ok := raw.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func extractBoolArg(input map[string]any, keys ...string) bool {
	if len(input) == 0 {
		return false
	}
	for _, k := range keys {
		raw, ok := input[k]
		if !ok {
			continue
		}
		switch v := raw.(type) {
		case bool:
			if v {
				return true
			}
		case string:
			if strings.EqualFold(strings.TrimSpace(v), "true") || strings.TrimSpace(v) == "1" {
				return true
			}
		case float64:
			if v != 0 {
				return true
			}
		case int:
			if v != 0 {
				return true
			}
		}
	}
	return false
}
