// instructions.go 按活跃回合实际经差集过滤后暴露的工具与只读资源协议动态生成 MCP initialize 说明，
// 不硬编码假定外部引擎必然具备或缺少任何原生工具组。
package mcpbridge

import (
	"slices"
	"strings"

	"plume/internal/core/llm"
)

const minimalBridgeInstructions = "Plume host MCP bridge for the active session."

func buildInitializeInstructions(rc requestContext) string {
	if custom := strings.TrimSpace(rc.instructions); custom != "" {
		return custom
	}
	if rc.active == nil {
		return minimalBridgeInstructions
	}
	var defs []llm.ToolDefinition
	if rc.reg != nil {
		opts := rc.active.filterOptions(resolveBaseFilter(rc.filterFn), rc.active.effectiveReadOnly())
		defs = CollectAllowedToolsWithOptions(rc.reg, rc.sessionID, opts)
	}
	return BuildTurnInstructions(defs, activeResourceSchemes(rc))
}

// BuildTurnInstructions 依据实际通过差集过滤后暴露的工具定义与只读资源协议动态生成简洁说明。
func BuildTurnInstructions(defs []llm.ToolDefinition, resourceSchemes []string) string {
	have := make(map[string]bool, len(defs))
	names := make([]string, 0, len(defs))
	for _, def := range defs {
		name := strings.TrimSpace(def.Name)
		if name == "" || have[name] {
			continue
		}
		have[name] = true
		names = append(names, name)
	}
	slices.Sort(names)

	var cleanSchemes []string
	seenScheme := make(map[string]bool, len(resourceSchemes))
	for _, raw := range resourceSchemes {
		sch := strings.TrimSpace(raw)
		if sch == "" || seenScheme[sch] {
			continue
		}
		seenScheme[sch] = true
		cleanSchemes = append(cleanSchemes, sch)
	}
	slices.Sort(cleanSchemes)

	if len(names) == 0 && len(cleanSchemes) == 0 {
		return minimalBridgeInstructions
	}

	var lines []string
	if len(names) > 0 {
		lines = append(lines, "Plume host tools exposed in this session:")
		handled := map[string]bool{}
		if have["task"] {
			line := "- task: dispatch Plume role-based sub-agents."
			handled["task"] = true
			if have["stop_subagent"] {
				line += " Use stop_subagent to cancel a running Plume sub-agent."
				handled["stop_subagent"] = true
			}
			lines = append(lines, line)
		} else if have["stop_subagent"] {
			lines = append(lines, "- stop_subagent: cancel a running Plume sub-agent.")
			handled["stop_subagent"] = true
		}
		if have["yield"] {
			lines = append(lines, "- yield: submit structured sub-agent output back to the parent session.")
			handled["yield"] = true
		}
		if have["spawn_session"] {
			lines = append(lines, "- spawn_session: open an independent sibling Plume session.")
			handled["spawn_session"] = true
		}
		if have["submit_plan"] {
			lines = append(lines, "- submit_plan: submit a structured implementation plan for user approval.")
			handled["submit_plan"] = true
		}
		var others []string
		for _, n := range names {
			if !handled[n] {
				others = append(others, n)
			}
		}
		if len(others) > 0 {
			lines = append(lines, "- Additional host tools: "+strings.Join(others, ", ")+".")
		}
	}
	if len(cleanSchemes) > 0 {
		lines = append(lines, "Plume host resources readable via resources/list and resources/read: "+strings.Join(cleanSchemes, ", ")+".")
	}
	return strings.Join(lines, "\n")
}
