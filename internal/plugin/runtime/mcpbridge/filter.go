// filter.go 定义外部引擎原生基础工具排除清单、只读与会话级组合过滤器以及允许暴露的工具收集入口。
package mcpbridge

import (
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
)

// NativeBaseToolNames 列出由外部执行引擎原生提供、工具桥固定排除的 9 个基础工具名（统一小写）。
var NativeBaseToolNames = map[string]bool{
	"read":        true,
	"write":       true,
	"edit":        true,
	"bash":        true,
	"bash_output": true,
	"glob":        true,
	"grep":        true,
	"ls":          true,
	"monitor":     true,
}

// IsNativeBaseTool 判断工具名是否属于固定排除的外部引擎原生基础工具（忽略首尾空白且大小写不敏感）。
func IsNativeBaseTool(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "read", "write", "edit", "bash", "bash_output", "glob", "grep", "ls", "monitor":
		return true
	default:
		return false
	}
}

// BuildToolFilter 构造组合会话工具过滤器：固定剔除原生基础工具，按需收紧为只读，并叠加基础过滤器。
func BuildToolFilter(base agent.SessionToolFilter, readOnly bool) agent.SessionToolFilter {
	return func(sessionID string, t agent.Tool) bool {
		if t == nil {
			return false
		}
		if IsNativeBaseTool(t.Definition().Name) {
			return false
		}
		if readOnly && !isToolListReadOnlyAllowed(t) {
			return false
		}
		if base != nil && !base(sessionID, t) {
			return false
		}
		return true
	}
}

func isToolListReadOnlyAllowed(t agent.Tool) bool {
	if t == nil {
		return false
	}
	if t.ReadOnly() {
		return true
	}
	// 如 mcp_call 一类按入参判定只读性的工具允许在只读清单可见，具体调用时由 ReadOnlyForInput 严格拦截。
	_, ok := t.(agent.InputAwareReadOnlyTool)
	return ok
}

// CollectAllowedTools 收集指定会话在顶层资格、原生工具排除、只读限制与会话过滤后的允许工具定义列表。
func CollectAllowedTools(
	reg *agent.Registry,
	sessionID string,
	isTopLevel bool,
	base agent.SessionToolFilter,
	readOnly bool,
) []llm.ToolDefinition {
	if reg == nil {
		return nil
	}
	return reg.DefinitionsForSession(sessionID, isTopLevel, BuildToolFilter(base, readOnly))
}

func resolveBaseFilter(fn func() agent.SessionToolFilter) agent.SessionToolFilter {
	if fn == nil {
		return nil
	}
	return fn()
}
