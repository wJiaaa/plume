// tool_safety.go 提供全仓唯一的工具安全分类真源，统一只读工具、会话内暂存工具（todo_write）、
// 只读角色显式交付工具（如 yield）与写/执行高风险工具的判定逻辑。
package rolepolicy

import (
	"slices"
	"strings"
)

// ToolSafety 描述工具在全仓统一安全分类表中的风险级别。
type ToolSafety string

const (
	// SafetyReadOnly 表示纯只读、无副作用的工具（读文件、检索代码、只读查询等）。
	SafetyReadOnly ToolSafety = "readonly"
	// SafetyScratchpad 表示仅操作当前会话内进度/草稿、对工作区与外部环境零副作用的工具（如 todo_write）。
	SafetyScratchpad ToolSafety = "scratchpad"
	// SafetyWriteOrExec 表示写文件、改目录、执行命令、调度/派生或跨会话变更等高风险写/执行工具。
	SafetyWriteOrExec ToolSafety = "write_or_exec"
	// SafetyUnknown 表示未命中静态分类表的工具；只读角色下默认按 fail-closed 拒绝，除非显式只读或命中交付工具列表。
	SafetyUnknown ToolSafety = "unknown"
)

// ToolScopePluginOwned 标识仅允许在归属模块/插件专属会话内暴露的工具作用域。
const ToolScopePluginOwned = "plugin_owned"

// ToolDescriptor 描述参与工具安全分类与角色过滤计算的纯值工具快照（零 agent.Tool / pluginapi 依赖）。
type ToolDescriptor struct {
	Name         string
	Category     string
	PluginID     string
	SessionScope string // "" | "plugin_owned"
	Builtin      bool
	ReadOnly     bool
	Mutating     bool
}

// scratchpadToolNames 收录仅读写会话内部暂存状态、在只读角色下显式豁免保留的工具。
var scratchpadToolNames = map[string]bool{
	"todo_write": true,
}

// writeOrExecToolNames 收录所有写文件、变更目录、执行命令、工作树变更与跨会话/派生控制工具。
// todo_write 与只读交付工具（如 yield）刻意不在此列，防止只读角色构建策略时误剔除。
var writeOrExecToolNames = map[string]bool{
	"write":               true,
	"write_file":          true,
	"file_write":          true,
	"edit":                true,
	"edit_file":           true,
	"file_edit":           true,
	"multi_edit":          true,
	"notebook_edit":       true,
	"patch":               true,
	"apply_patch":         true,
	"delete":              true,
	"delete_file":         true,
	"file_delete":         true,
	"rm":                  true,
	"remove":              true,
	"remove_file":         true,
	"create_file":         true,
	"mkdir":               true,
	"mv":                  true,
	"move":                true,
	"move_file":           true,
	"rename":              true,
	"rename_file":         true,
	"lsp_rename":          true,
	"cp":                  true,
	"copy":                true,
	"bash":                true,
	"bash_output":         true,
	"powershell":          true,
	"shell":               true,
	"exec":                true,
	"run_command":         true,
	"terminal":            true,
	"terminal_write":      true,
	"monitor":             true,
	"worktree_create":     true,
	"worktree_remove":     true,
	"worktree_merge":      true,
	"ask_user":            true,
	"submit_plan":         true,
	"learn":               true,
	"schedule_wakeup":     true,
	"cron_create":         true,
	"cron_delete":         true,
	"tool_call":           true,
	"spawn_session":       true,
	"hand_off_to_session": true,
	"archive_session":     true,
	"task":                true,
	"subagent":            true,
	"stop_subagent":       true,
	"dispatch_task":       true,
	"control_main":        true,
	"send_to_session":     true,
	"send_message":        true,
}

var writeOrExecToolPrefixes = []string{
	"write_",
	"edit_",
	"delete_",
	"remove_",
	"create_",
	"update_",
	"set_",
	"put_",
	"post_",
	"patch_",
	"exec_",
	"run_",
	"bash_",
	"shell_",
	"kill_",
	"stop_",
	"cancel_",
	"send_",
	"dispatch_",
	"spawn_",
	"archive_",
	"git_commit",
	"git_push",
	"git_reset",
	"git_merge",
	"worktree_",
}

var writeOrExecCategories = map[string]bool{
	"write":    true,
	"edit":     true,
	"exec":     true,
	"shell":    true,
	"mutating": true,
	"mutation": true,
	"command":  true,
	"create":   true,
	"modify":   true,
}

var knownReadOnlyToolNames = map[string]bool{
	"read":              true,
	"read_file":         true,
	"view_file":         true,
	"view_file_outline": true,
	"view_code_item":    true,
	"ls":                true,
	"list":              true,
	"list_dir":          true,
	"glob":              true,
	"find":              true,
	"find_files":        true,
	"grep":              true,
	"search":            true,
	"search_codebase":   true,
	"recall":            true,
	"symbol":            true,
	"symbols":           true,
	"lsp":               true,
	"diagnostics":       true,
	"read_resource":     true,
	"web_search":        true,
	"web_fetch":         true,
	"search_web":        true,
	"skill":             true,
	"tool_search":       true,
	"cron_list":         true,
	"native_ui_help":    true,
	"read_main_chat":    true,
	"list_sessions":     true,
	"read_session":      true,
	"git_status":        true,
	"git_diff":          true,
	"git_log":           true,
}

var localFSReadOnlyNames = map[string]bool{
	"read":            true,
	"read_file":       true,
	"view_file":       true,
	"ls":              true,
	"list":            true,
	"list_dir":        true,
	"glob":            true,
	"find":            true,
	"find_files":      true,
	"grep":            true,
	"search":          true,
	"search_codebase": true,
}

var nestedDelegationToolNames = []string{
	"task",
	"subagent",
	"stop_subagent",
}

var defaultReadOnlyToolNames = []string{
	"read",
	"glob",
	"grep",
	"ls",
}

// IsBuiltinSandboxShellTool 判定工具名是否为内置只读沙箱受控 Shell 工具（仅精确匹配内置 bash / bash_output，绝不剥离第三方或 MCP 前缀）。
func IsBuiltinSandboxShellTool(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "bash", "bash_output", "plume.tools/bash", "plume.tools/bash_output":
		return true
	default:
		return false
	}
}

// LocalToolName 规范化工具名并剥离 `<owner>/` 与 `mcp__<server>__` 命名空间前缀。
func LocalToolName(name string) string {
	low := strings.ToLower(strings.TrimSpace(name))
	if _, after, ok := strings.Cut(low, "/"); ok && after != "" {
		low = after
	}
	if strings.HasPrefix(low, "mcp__") {
		if idx := strings.LastIndex(low, "__"); idx >= 0 && idx+2 < len(low) {
			low = low[idx+2:]
		}
	}
	return low
}

// ClassifyTool 按全仓唯一工具安全分类表返回指定工具名与分类的安全级别。
func ClassifyTool(name, category string) ToolSafety {
	loc := LocalToolName(name)
	if loc != "" && scratchpadToolNames[loc] {
		return SafetyScratchpad
	}
	if loc != "" && (writeOrExecToolNames[loc] || hasWriteOrExecPrefix(loc)) {
		return SafetyWriteOrExec
	}
	if cat := strings.ToLower(strings.TrimSpace(category)); writeOrExecCategories[cat] {
		return SafetyWriteOrExec
	}
	if loc != "" && knownReadOnlyToolNames[loc] {
		return SafetyReadOnly
	}
	return SafetyUnknown
}

func hasWriteOrExecPrefix(localName string) bool {
	for _, pref := range writeOrExecToolPrefixes {
		if strings.HasPrefix(localName, pref) {
			return true
		}
	}
	return false
}

// IsWriteOrExecTool 判定工具名或分类是否属于写操作、命令执行或高风险变更工具。
// todo_write 与只读角色交付工具（如 yield）不在此列，返回 false。
func IsWriteOrExecTool(name, category string) bool {
	return ClassifyTool(name, category) == SafetyWriteOrExec
}

// IsKnownReadOnlyTool 判定工具名是否命中内置纯只读工具白名单。
func IsKnownReadOnlyTool(name string) bool {
	return ClassifyTool(name, "") == SafetyReadOnly
}

// IsScratchpadTool 判定工具名是否属于仅改写会话内暂存态、在只读角色下豁免保留的工具（如 todo_write）。
func IsScratchpadTool(name string) bool {
	return ClassifyTool(name, "") == SafetyScratchpad
}

// IsLocalFSReadOnlyTool 判定工具名是否属于本地文件系统纯只读工具别名集合。
func IsLocalFSReadOnlyTool(name string) bool {
	return localFSReadOnlyNames[LocalToolName(name)]
}

// IsNestedDelegationTool 判定工具名是否属于子会话禁止嵌套调用的派生/停止工具。
func IsNestedDelegationTool(name string) bool {
	loc := LocalToolName(name)
	return slices.Contains(nestedDelegationToolNames, loc)
}

// NestedDelegationTools 返回子会话禁止嵌套调用的工具短名清单副本。
func NestedDelegationTools() []string {
	return slices.Clone(nestedDelegationToolNames)
}

// DefaultReadOnlyTools 返回只读角色的最小基础工具列表副本（read/glob/grep/ls）。
func DefaultReadOnlyTools() []string {
	return slices.Clone(defaultReadOnlyToolNames)
}

// IsRiskyTool 综合工具名、类别、只读声明与可变声明判断工具是否应在设置面板中标记为高风险写/执行工具。
func IsRiskyTool(name, kind string, readOnly, mutating bool) bool {
	if mutating || IsWriteOrExecTool(name, kind) {
		return true
	}
	if IsScratchpadTool(name) || IsKnownReadOnlyTool(name) || readOnly {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "", "view", "find", "search", "list":
		return false
	default:
		return true
	}
}

// IsReadOnlyAllowedTool 判定工具在只读角色下是否安全放行：
//  1. 任何 Mutating 或命中 SafetyWriteOrExec 的真写/执行工具一律硬拒绝（即使误列入交付工具列表）；
//  2. 会话内暂存工具（todo_write）默认豁免放行；
//  3. 非写/非执行且显式声明在 deliveryTools 中的交付工具（如 yield）豁免放行；
//  4. 其余工具遵循 fail-closed，须显式声明 ReadOnly 或命中内置只读白名单。
func IsReadOnlyAllowedTool(tool ToolDescriptor, deliveryTools []string) bool {
	if tool.Mutating || IsWriteOrExecTool(tool.Name, tool.Category) {
		return false
	}
	if IsScratchpadTool(tool.Name) {
		return true
	}
	if len(deliveryTools) > 0 && MatchesToolList(deliveryTools, tool.Name) {
		return true
	}
	return tool.ReadOnly || IsKnownReadOnlyTool(tool.Name)
}

// MatchesToolList 判断候选工具名是否命中规则列表：
// 规则含命名空间（含 "/" 或 "mcp__" 前缀）时要求完整名精确匹配，无命名空间短名规则可匹配同名带前缀工具。
func MatchesToolList(list []string, candidateName string) bool {
	candFull := strings.ToLower(strings.TrimSpace(candidateName))
	if candFull == "" || len(list) == 0 {
		return false
	}
	candLocal := LocalToolName(candFull)
	for _, raw := range list {
		rule := strings.ToLower(strings.TrimSpace(raw))
		if rule == "" {
			continue
		}
		if rule == candFull {
			return true
		}
		if !isQualifiedToolName(rule) && rule == candLocal {
			return true
		}
	}
	return false
}

func isQualifiedToolName(lowerName string) bool {
	return strings.Contains(lowerName, "/") || strings.HasPrefix(lowerName, "mcp__")
}

func stripReadOnlyDisallowedTools(tools []string) []string {
	out := make([]string, 0, len(tools))
	seen := make(map[string]struct{}, len(tools))
	for _, raw := range tools {
		trimmed := strings.TrimSpace(raw)
		key := strings.ToLower(trimmed)
		if key == "" {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		if IsWriteOrExecTool(trimmed, "") && !IsBuiltinSandboxShellTool(trimmed) {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

// FilterStrictReadOnlyTools 按 fail-closed 静态安全白名单过滤工具名称列表：
// 仅保留内置纯只读工具、todo_write、显式声明在 deliveryTools 中的非写交付工具，以及显式列出的内置只读沙箱 Shell（bash/bash_output）；
// 剔除一切真写工具、非内置 shell、第三方同名工具及未知工具名，去重且保序。
func FilterStrictReadOnlyTools(tools, deliveryTools []string) []string {
	out := make([]string, 0, len(tools))
	seen := make(map[string]struct{}, len(tools))
	for _, raw := range tools {
		trimmed := strings.TrimSpace(raw)
		key := strings.ToLower(trimmed)
		if key == "" {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		if IsBuiltinSandboxShellTool(trimmed) {
			seen[key] = struct{}{}
			out = append(out, trimmed)
			continue
		}
		if IsWriteOrExecTool(trimmed, "") {
			continue
		}
		safe := IsKnownReadOnlyTool(trimmed) ||
			IsScratchpadTool(trimmed) ||
			(len(deliveryTools) > 0 && MatchesToolList(deliveryTools, trimmed))
		if !safe {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}
