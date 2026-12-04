// readonly_shell.go 委托 internal/core/workspace/approval 统一只读 Shell 命令判定，消除双口径分裂。
package agent

import (
	"strings"

	"plume/internal/core/workspace/approval"
)

// IsReadOnlyShellCommand 判断 Shell 命令串是否仅执行安全只读操作（与 IsReadOnlyCommand 共用同一引擎）。
func IsReadOnlyShellCommand(cmd string) bool {
	if strings.TrimSpace(cmd) == "" {
		return false
	}
	return approval.IsReadOnlyCommand(cmd)
}

// IsShellEnvAssign 判断词元是否为合法的前导环境变量赋值（如 KEY=val）。
func IsShellEnvAssign(tok string) bool {
	eq := strings.IndexByte(tok, '=')
	if eq <= 0 {
		return false
	}
	for i := 0; i < eq; i++ {
		c := tok[i]
		if !(c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (i > 0 && c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}
