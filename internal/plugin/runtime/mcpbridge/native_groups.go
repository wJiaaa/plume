// native_groups.go 定义与 pkg/pluginapi 严格对齐的 8 组原生工具映射表及差集分组判定辅助。
package mcpbridge

import (
	"slices"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

// 8 组与 pkg/pluginapi 白名单严格一致的外部引擎原生工具组名常量。
const (
	GroupFS          = "fs"
	GroupShell       = "shell"
	GroupSearch      = "search"
	GroupMonitor     = "monitor"
	GroupSubagents   = "subagents"
	GroupWeb         = "web"
	GroupInteraction = "interaction"
	GroupSchedule    = "schedule"
)

var (
	canonicalNativeToolGroups = []string{
		GroupFS,
		GroupShell,
		GroupSearch,
		GroupMonitor,
		GroupSubagents,
		GroupWeb,
		GroupInteraction,
		GroupSchedule,
	}

	// defaultNativeToolGroups 在旧调用方未显式传入 NativeTools（nil）时维持基础 4 组（9 个工具）默认排除行为。
	defaultNativeToolGroups = []string{
		GroupFS,
		GroupShell,
		GroupSearch,
		GroupMonitor,
	}
)

// AllNativeToolGroups 按协议固定顺序返回 8 组原生工具白名单副本。
func AllNativeToolGroups() []string {
	return slices.Clone(canonicalNativeToolGroups)
}

// DefaultNativeToolGroups 返回未声明 NativeTools 时默认排除的基础 4 组副本。
func DefaultNativeToolGroups() []string {
	return slices.Clone(defaultNativeToolGroups)
}

// ToolGroup 返回工具名归属的 8 组原生工具组名（忽略首尾空白与大小写）；
// 不属于这 8 组的宿主/插件/外部 MCP 工具返回 ("", false)。
func ToolGroup(toolName string) (string, bool) {
	name := strings.ToLower(strings.TrimSpace(toolName))
	switch name {
	case "read", "write", "edit", "ls":
		return GroupFS, true
	case "bash", "bash_output":
		return GroupShell, true
	case "glob", "grep":
		return GroupSearch, true
	case "monitor":
		return GroupMonitor, true
	case "task", "stop_subagent", "yield":
		return GroupSubagents, true
	case "web_search", "web_fetch":
		return GroupWeb, true
	case "ask_user", "todo_write":
		return GroupInteraction, true
	case "schedule_wakeup":
		return GroupSchedule, true
	default:
		if strings.HasPrefix(name, "cron_") {
			return GroupSchedule, true
		}
		return "", false
	}
}

// ExcludedGroupsSet 将外部引擎声明的 NativeTools 规范化为待排除的工具组集合。
// nativeTools == nil 时回退默认基础 4 组；非 nil 空切片表示引擎无原生工具（返回空集合，全量补齐 8 组）。
func ExcludedGroupsSet(nativeTools []string) map[string]bool {
	if nativeTools == nil {
		out := make(map[string]bool, len(defaultNativeToolGroups))
		for _, g := range defaultNativeToolGroups {
			out[g] = true
		}
		return out
	}
	out := make(map[string]bool, len(nativeTools))
	for _, raw := range nativeTools {
		g := strings.ToLower(strings.TrimSpace(raw))
		if g != "" && pluginapi.ValidEngineNativeToolGroup(g) {
			out[g] = true
		}
	}
	return out
}

func cloneNativeToolsSlice(src []string) []string {
	if src == nil {
		return nil
	}
	if len(src) == 0 {
		return []string{}
	}
	return slices.Clone(src)
}
