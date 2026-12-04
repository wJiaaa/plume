// command_writes.go 委托 internal/core/workspace/approval 提供命令行写目标提取与 DataDir 写判定。
package agent

import (
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
)

// CommandWriteTargets 提取 shell 命令中明确声明的写目标绝对路径。
func CommandWriteTargets(command, cwd string) []string {
	return approval.CommandWriteTargets(command, cwd)
}

// CommandWritesDataDir 判断命令行是否明确向 Plume 数据目录执行写/改/删操作。
func CommandWritesDataDir(command string, scope workspace.Scope) bool {
	return approval.CommandWritesDataDir(command, scope)
}
