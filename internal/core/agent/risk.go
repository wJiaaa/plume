// risk.go 委托 internal/core/workspace/approval 提供命令风险评估、写目标提取、只读与复合命令判定，保持包内既有 API 兼容。
package agent

import (
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
)

// CommandRisk 描述对一条 shell 命令的风险判定。
type CommandRisk = approval.CommandRisk

// AssessCommand 评估一条 shell 命令在默认受限模式下的风险（任何档位对密钥和 Plume 数据目录均强拦截）。
func AssessCommand(command string, scope workspace.Scope) CommandRisk {
	return AssessCommandFor(command, scope, PermissionAuto)
}

// AssessCommandFor 按权限档位评估 shell 命令风险（经 approval 双语法与包装器递归引擎统一判定）。
func AssessCommandFor(command string, scope workspace.Scope, perm PermissionMode) CommandRisk {
	return approval.AssessCommand(command, scope, approval.PermissionMode(NormalizePermissionMode(perm)))
}

// IsCompoundCommand 判断命令是否包含管道、重定向、后台符或子 Shell 等复合语法。
func IsCompoundCommand(command string) bool {
	return approval.IsCompoundCommand(command)
}

// IsReadOnlyCommand 判定一条命令是否为纯只读（单一权威入口，与 IsReadOnlyShellCommand 同源）。
func IsReadOnlyCommand(command string) bool {
	return approval.IsReadOnlyCommand(command)
}

func expandShellHomePrefix(tok, homeDir string) string {
	return approval.ExpandShellHomePrefix(tok, homeDir)
}

// CommandWriteTargets 提取 shell 命令中明确声明的写目标绝对路径。
func CommandWriteTargets(command, cwd string) []string {
	return approval.CommandWriteTargets(command, cwd)
}

// CommandWritesDataDir 判断命令行是否明确向 Plume 数据目录执行写/改/删操作。
func CommandWritesDataDir(command string, scope workspace.Scope) bool {
	return approval.CommandWritesDataDir(command, scope)
}
