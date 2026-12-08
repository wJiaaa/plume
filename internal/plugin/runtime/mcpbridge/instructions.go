// instructions.go 生成 MCP initialize 响应中的宿主工具桥说明，帮助外部引擎准确发现 Plume 提供的协作与宿主能力。
package mcpbridge

import (
	"slices"
	"strings"
)

const defaultBridgeInstructions = "Plume host MCP bridge exposing host-side orchestration and workspace tools for the active Plume session (such as Plume sub-agents, sibling sessions, documents, memory, and UI integrations)."

func buildInitializeInstructions(rc requestContext) string {
	if custom := strings.TrimSpace(rc.instructions); custom != "" {
		return custom
	}
	if rc.active == nil || rc.reg == nil {
		return defaultBridgeInstructions
	}
	effectiveReadOnly := rc.active.readOnly || (rc.active.toolCtx != nil && rc.active.toolCtx.EffectiveReadOnly)
	defs := CollectAllowedTools(rc.reg, rc.sessionID, rc.active.isTopLevel, resolveBaseFilter(rc.filterFn), effectiveReadOnly)
	if len(defs) == 0 {
		return defaultBridgeInstructions
	}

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

	var lines []string
	lines = append(lines, "Plume host tools available in this session:")
	if have["task"] {
		line := "- task: dispatch Plume role-based sub-agents (such as @explore, @review, @verify, @plan, or custom user/project roles) with Plume's Sub-agents side panel, per-role models, and structured handoffs."
		if have["stop_subagent"] {
			line += " Use stop_subagent to cancel a running Plume sub-agent."
		}
		lines = append(lines, line)
	}
	if have["spawn_session"] {
		lines = append(lines, "- spawn_session: open or propose an independent sibling Plume conversation (optionally forked or in a git worktree) instead of a short-lived subtask.")
	}
	var others []string
	for _, n := range names {
		if n == "task" || n == "stop_subagent" || n == "spawn_session" {
			continue
		}
		others = append(others, n)
	}
	if len(others) > 0 {
		lines = append(lines, "- Additional host tools: "+strings.Join(others, ", ")+".")
	}
	return strings.Join(lines, "\n")
}
