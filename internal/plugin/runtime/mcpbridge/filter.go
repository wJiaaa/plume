// filter.go 实现 8 组原生工具差集过滤、顶层/子会话作用域隔离、PlanMode 放行与只读组合过滤器。
package mcpbridge

import (
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
)

// NativeBaseToolNames 列出未声明 NativeTools 时默认排除的 9 个基础工具名（fs/shell/search/monitor）。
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

// ToolFilterOptions 描述单次 MCP 回合工具过滤的全部声明式边界。
type ToolFilterOptions struct {
	Base        agent.SessionToolFilter
	IsTopLevel  bool
	ReadOnly    bool
	PlanMode    bool
	NativeTools []string
}

// IsNativeBaseTool 判断工具名是否属于默认排除的基础 4 组原生工具（忽略首尾空白且大小写不敏感）。
func IsNativeBaseTool(name string) bool {
	grp, ok := ToolGroup(name)
	if !ok {
		return false
	}
	switch grp {
	case GroupFS, GroupShell, GroupSearch, GroupMonitor:
		return true
	default:
		return false
	}
}

// BuildToolFilter 构造默认基础 4 组排除 + 只读门控 + 基础过滤器的组合过滤器（保持旧签名兼容）。
func BuildToolFilter(base agent.SessionToolFilter, readOnly bool) agent.SessionToolFilter {
	return BuildToolFilterWithOptions(ToolFilterOptions{
		Base:       base,
		IsTopLevel: true,
		ReadOnly:   readOnly,
	})
}

// BuildToolFilterWithOptions 构造完整的 8 组声明式差集、顶层/子会话作用域、PlanMode 放行与只读门控过滤器。
func BuildToolFilterWithOptions(opts ToolFilterOptions) agent.SessionToolFilter {
	excluded := ExcludedGroupsSet(opts.NativeTools)
	return func(sessionID string, t agent.Tool) bool {
		if t == nil {
			return false
		}
		name := strings.ToLower(strings.TrimSpace(t.Definition().Name))
		if grp, ok := ToolGroup(name); ok && excluded[grp] {
			return false
		}
		if !isToolAllowedForSessionScope(name, opts.IsTopLevel) {
			return false
		}
		if opts.ReadOnly && !isToolListReadOnlyAllowed(t) && !isPlanModeSubmitAllowed(name, opts.IsTopLevel, opts.PlanMode) {
			return false
		}
		if opts.Base != nil && !opts.Base(sessionID, t) {
			return false
		}
		return true
	}
}

func isToolAllowedForSessionScope(lowerName string, isTopLevel bool) bool {
	switch lowerName {
	case "task", "stop_subagent", "submit_plan":
		return isTopLevel
	case "yield":
		return !isTopLevel
	default:
		return true
	}
}

func isPlanModeSubmitAllowed(name string, isTopLevel, planMode bool) bool {
	return isTopLevel && planMode && strings.EqualFold(strings.TrimSpace(name), "submit_plan")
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

// CollectAllowedTools 使用默认基础 4 组排除规则收集指定会话允许暴露的工具定义列表。
func CollectAllowedTools(
	reg *agent.Registry,
	sessionID string,
	isTopLevel bool,
	base agent.SessionToolFilter,
	readOnly bool,
) []llm.ToolDefinition {
	return CollectAllowedToolsWithOptions(reg, sessionID, ToolFilterOptions{
		Base:       base,
		IsTopLevel: isTopLevel,
		ReadOnly:   readOnly,
	})
}

// CollectAllowedToolsWithOptions 按 8 组声明式差集、顶层/子会话资格、PlanMode 与只读门控收集允许工具定义列表。
func CollectAllowedToolsWithOptions(reg *agent.Registry, sessionID string, opts ToolFilterOptions) []llm.ToolDefinition {
	if reg == nil {
		return nil
	}
	return reg.DefinitionsForSession(sessionID, opts.IsTopLevel, BuildToolFilterWithOptions(opts))
}

func resolveBaseFilter(fn func() agent.SessionToolFilter) agent.SessionToolFilter {
	if fn == nil {
		return nil
	}
	return fn()
}
