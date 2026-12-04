// readonly_shell.go 统一只读 Shell 命令、入参感知只读工具与计划模式工具白名单判定。
package agent

import (
	"encoding/json"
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

// toolReadOnlyForCall 判定单次工具调用是否只读：优先按 InputAwareReadOnlyTool 依据具体入参判定，否则回退 tool.ReadOnly()。
func toolReadOnlyForCall(tool Tool, input json.RawMessage) bool {
	if tool == nil {
		return false
	}
	if aware, ok := tool.(InputAwareReadOnlyTool); ok {
		return aware.ReadOnlyForInput(input)
	}
	return tool.ReadOnly()
}

// isAllowedInPlanReadOnly 计划只读模式下采用严格显式白名单：仅允许只读工具调用、bash（内嵌只读沙箱）与工作流编排工具，封杀一切写工具及第三方变更工具。
func isAllowedInPlanReadOnly(name string, tool Tool, input json.RawMessage) bool {
	if toolReadOnlyForCall(tool, input) {
		return true
	}
	switch name {
	case "bash", "bash_output", "todo_write", "ask_user", "submit_plan":
		return true
	default:
		return false
	}
}
