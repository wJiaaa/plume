// engine_subagents.go 提供面向外部执行引擎的 Plume MCP 工具名归一化、协作路由提示词与原生子智能体观测转发。
package builtin

import (
	"encoding/json"
	"strings"

	collabsubagents "plume/internal/app/shell/builtin/collab/subagents"
	"plume/internal/app/state"
	subnative "plume/internal/plugin/builtin/collab/subagents/native"
)

// EngineSubagentEvent 是外部执行引擎发出的原生子智能体流式观测载荷（纯值类型，可跨协程传递）。
type EngineSubagentEvent struct {
	SessionID  string
	TurnID     string
	Kind       string
	ToolCallID string
	ToolInput  json.RawMessage
	ToolOutput string
	IsError    bool
}

// NormalizePlumeMCPToolName 将 Plume 本地 MCP 桥接暴露的工具名前缀（mcp__plume__ / mcp__plume_direct__）
// 归一化为宿主原始工具名，以便对话流工具卡片与摘要格式化器无缝匹配。
func NormalizePlumeMCPToolName(name string) (string, bool) {
	trimmed := strings.TrimSpace(name)
	for _, prefix := range []string{"mcp__plume_direct__", "mcp__plume-direct__", "mcp__plume__"} {
		if strings.HasPrefix(trimmed, prefix) {
			if bare := strings.TrimSpace(strings.TrimPrefix(trimmed, prefix)); bare != "" {
				return bare, true
			}
		}
	}
	return trimmed, false
}

// ExternalEngineCollabPrompt 为接入 Plume MCP 桥接的顶层外部引擎会话生成简明协作工具路由指引。
func ExternalEngineCollabPrompt(hasTask, hasSpawnSession bool) string {
	if !hasTask && !hasSpawnSession {
		return ""
	}
	var lines []string
	lines = append(lines, "<plume_orchestration_routing>")
	lines = append(lines, "Plume host orchestration tools are available over MCP (exposed directly under plume_direct or plume):")
	if hasTask {
		lines = append(lines, "- Use Plume's `task` tool (and `stop_subagent`) when the user mentions a Plume role (such as `@explore`, `@review`, `@verify`, `@plan`, or custom `.plume/agents/` roles), wants Plume role/model delegation, or explicitly asks for `task`.")
	}
	if hasSpawnSession {
		lines = append(lines, "- Use Plume's `spawn_session` tool when work should open an independent sibling Plume conversation or git worktree rather than a short subtask.")
	}
	lines = append(lines, "- For routine same-provider parallel subtasks without a specific Plume role requirement, you may use your built-in sub-agent tools; Plume surfaces their live progress and output in the Sub-agents panel as well.")
	lines = append(lines, "</plume_orchestration_routing>")
	return strings.Join(lines, "\n")
}

// ReportEngineSubagentEvent 线程安全地将外部引擎原生 subagent 事件投影写入已启用的 plume.subagents 插件。
func ReportEngineSubagentEvent(rt *state.Runtime, ev EngineSubagentEvent) {
	sp, ok := enabledSubagentsPlugin(rt)
	if !ok {
		return
	}
	subnative.ApplyEvent(sp.Registry(), subnative.Event{
		ParentID:   ev.SessionID,
		TurnID:     ev.TurnID,
		Kind:       ev.Kind,
		ToolCallID: ev.ToolCallID,
		ToolInput:  ev.ToolInput,
		ToolOutput: ev.ToolOutput,
		IsError:    ev.IsError,
	})
}

// FinishEngineSubagents 在外部引擎回合结束或中止后收敛本回合残留的原生子智能体活跃状态。
func FinishEngineSubagents(rt *state.Runtime, sessionID, turnID string, aborted bool) {
	sp, ok := enabledSubagentsPlugin(rt)
	if !ok {
		return
	}
	subnative.FinishForTurn(sp.Registry(), sessionID, turnID, aborted)
}

func enabledSubagentsPlugin(rt *state.Runtime) (*collabsubagents.Plugin, bool) {
	if rt == nil || rt.Plugins == nil || !rt.Plugins.IsEnabled(subnative.PluginID) {
		return nil, false
	}
	p, ok := rt.Plugins.Plugin(subnative.PluginID)
	if !ok {
		return nil, false
	}
	sp, ok := p.(*collabsubagents.Plugin)
	return sp, ok && sp != nil
}
