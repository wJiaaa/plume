// filter.go 实现 8 组原生工具差集过滤、顶层/子会话作用域隔离、PlanMode 放行与只读组合过滤器。
package mcpbridge

import (
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
)

// ToolFilterOptions 描述单次 MCP 回合工具过滤的全部声明式边界。
type ToolFilterOptions struct {
	Base            agent.SessionToolFilter
	IsTopLevel      bool
	ReadOnly        bool
	PlanMode        bool
	Unattended      bool
	NativeTools     []string
	AllowedTools    map[string]struct{}
	HasAllowedTools bool
}

// BuildToolFilterWithOptions 构造完整的 8 组声明式差集、顶层/子会话作用域、PlanMode 放行、
// 无人值守交互策略剥离、回合级 model.context allowTools 交集收紧与只读门控过滤器。
func BuildToolFilterWithOptions(opts ToolFilterOptions) agent.SessionToolFilter {
	excluded := ExcludedGroupsSet(opts.NativeTools)
	interactions := workflow.ResolveInteractionPolicy(workflow.InteractionPolicyInput{
		IsTopLevel: opts.IsTopLevel,
		PlanMode:   opts.PlanMode,
		Unattended: opts.Unattended,
	})
	return func(sessionID string, t agent.Tool) bool {
		if t == nil {
			return false
		}
		rawName := strings.TrimSpace(t.Definition().Name)
		name := strings.ToLower(rawName)
		if opts.HasAllowedTools {
			if _, ok := opts.AllowedTools[rawName]; !ok {
				return false
			}
		}
		if grp, ok := ToolGroup(name); ok && excluded[grp] {
			return false
		}
		if !isToolAllowedForSessionScope(name, opts.IsTopLevel) {
			return false
		}
		if opts.Unattended {
			switch orchestrationName(name) {
			case "ask_user":
				if !interactions.AllowAskUser {
					return false
				}
			case "submit_plan":
				if !interactions.AllowSubmitPlan {
					return false
				}
			}
		}
		if opts.ReadOnly && !isToolListReadOnlyAllowed(name, t, opts.IsTopLevel) && !isPlanModeSubmitAllowed(name, opts.IsTopLevel, opts.PlanMode && interactions.AllowSubmitPlan) {
			return false
		}
		if opts.Base != nil && !opts.Base(sessionID, t) {
			return false
		}
		return true
	}
}

func isToolAllowedForSessionScope(lowerName string, isTopLevel bool) bool {
	switch orchestrationName(lowerName) {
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

func isToolListReadOnlyAllowed(lowerName string, t agent.Tool, isTopLevel bool) bool {
	if t == nil {
		return false
	}
	if t.ReadOnly() {
		return true
	}
	if !isTopLevel && lowerName == "yield" {
		return true
	}
	// 如 tool_call 一类按入参判定只读性的工具允许在只读清单可见，具体调用时由 ReadOnlyForInput 严格拦截。
	_, ok := t.(agent.InputAwareReadOnlyTool)
	return ok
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
