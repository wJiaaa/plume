// policy.go 实现子智能体角色的只读权限收紧策略、宿主 ListTools 协商过滤与 tool.execute 同步兜底拦截判定。
package subagents

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
)

// localFSReadOnlyAliases 仅包含纯本地文件系统只读工具别名（供工作区覆盖白名单交集计算）。
var localFSReadOnlyAliases = map[string]bool{
	"read": true, "read_file": true, "view_file": true,
	"ls": true, "list": true, "list_dir": true,
	"glob": true, "find": true, "find_files": true,
	"grep": true, "search": true, "search_codebase": true,
}

// readOnlyAllowedTools 是只读子智能体角色 fail-closed 放行的纯只读工具白名单。
var readOnlyAllowedTools = map[string]bool{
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
	"lsp":               true,
	"read_resource":     true,
	"todo_write":        true,
	"web_search":        true,
	"web_fetch":         true,
	"search_web":        true,
	"list_sessions":     true,
	"read_session":      true,
	"read_main_chat":    true,
	"diagnostics":       true,
	"symbol":            true,
	"symbols":           true,
	"git_status":        true,
	"git_diff":          true,
	"git_log":           true,
}

// mutatingOrExecTools 是只读子智能体角色绝对禁止的写文件、改目录、执行命令与跨会话写工具清单。
var mutatingOrExecTools = map[string]bool{
	"write":           true,
	"write_file":      true,
	"file_write":      true,
	"edit":            true,
	"edit_file":       true,
	"file_edit":       true,
	"multi_edit":      true,
	"apply_patch":     true,
	"patch":           true,
	"delete":          true,
	"delete_file":     true,
	"file_delete":     true,
	"remove_file":     true,
	"rm":              true,
	"move_file":       true,
	"rename_file":     true,
	"lsp_rename":      true,
	"create_file":     true,
	"mkdir":           true,
	"bash":            true,
	"bash_output":     true,
	"run_command":     true,
	"exec":            true,
	"shell":           true,
	"terminal":        true,
	"terminal_write":  true,
	"notebook_edit":   true,
	"send_message":    true,
	"worktree_create": true,
	"worktree_remove": true,
	"worktree_merge":  true,
}

// nestedDelegationTools 是所有子智能体会话一律禁止嵌套调用的派发与停止工具。
var nestedDelegationTools = []string{
	ToolTask, "subagent", ToolStopSubagent,
}

// resolvedToolPolicy 描述传给宿主 Launch 与运行时拦截器的最终角色权限边界。
type resolvedToolPolicy struct {
	ReadOnly  bool
	Allowlist []string
	Denylist  []string
}

func isBuiltinReadOnlyRole(name string) bool {
	switch normalizeRoleName(name) {
	case "explore", "review", "plan", "plan-review":
		return true
	default:
		return false
	}
}

// isReadOnlyRole 判断角色是否必须强制以 ReadOnly=true 运行：
// 覆盖 4 类内置只读角色（explore/review/plan/plan-review）、显式声明 readOnly=true 的自定义角色，
// 以及显式列出全只读工具白名单的自定义角色。
func isReadOnlyRole(role RoleSpec) bool {
	if role.ReadOnly || isBuiltinReadOnlyRole(role.Name) {
		return true
	}
	if role.AllTools || len(role.Tools) == 0 {
		return false
	}
	for _, raw := range role.Tools {
		name := normalizeToolName(raw)
		loc := localToolName(name)
		if name == "" || loc == ToolYield || loc == "todo_write" {
			continue
		}
		if isMutatingOrExecTool(name) || !isReadOnlySafeTool(name) {
			return false
		}
	}
	return true
}

func normalizeToolName(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

func localToolName(raw string) string {
	n := normalizeToolName(raw)
	if _, after, ok := strings.Cut(n, "/"); ok && after != "" {
		return after
	}
	return n
}

func toolNameMatches(candidate, rule string) bool {
	c := normalizeToolName(candidate)
	r := normalizeToolName(rule)
	if c == "" || r == "" {
		return false
	}
	if c == r {
		return true
	}
	// 角色规则未携带 `<pluginID>/` 前缀时，允许按短工具名匹配外部插件规范名。
	return !strings.Contains(r, "/") && localToolName(c) == r
}

func toolMatchesSet(name string, set map[string]bool) bool {
	if len(set) == 0 {
		return false
	}
	n := normalizeToolName(name)
	if n == "" {
		return false
	}
	return set[n] || set[localToolName(n)]
}

func isNestedDelegationTool(name string) bool {
	n := normalizeToolName(name)
	switch n {
	case ToolTask, "subagent", ToolStopSubagent:
		return true
	}
	loc := localToolName(n)
	return loc == ToolTask || loc == "subagent" || loc == ToolStopSubagent
}

func isMutatingOrExecTool(name string) bool {
	n := normalizeToolName(name)
	return mutatingOrExecTools[n] || mutatingOrExecTools[localToolName(n)]
}

func isReadOnlySafeTool(name string) bool {
	n := normalizeToolName(name)
	if n == "" || isNestedDelegationTool(n) || isMutatingOrExecTool(n) {
		return false
	}
	return readOnlyAllowedTools[n] || readOnlyAllowedTools[localToolName(n)]
}

// sanitizeReadOnlyToolList 对只读角色声明的工具列表做 fail-closed 过滤，剔除所有写/执行/嵌套派发工具。
func sanitizeReadOnlyToolList(tools []string) []string {
	out := make([]string, 0, len(tools))
	seen := make(map[string]bool, len(tools))
	for _, raw := range tools {
		name := normalizeToolName(raw)
		if name == "" || seen[name] {
			continue
		}
		if !isReadOnlySafeTool(name) && localToolName(name) != ToolYield {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	if len(out) == 0 {
		return slices.Clone(defaultReadOnlyTools)
	}
	return out
}

type toolFilterOpts struct {
	readOnly   bool
	allowYield bool
}

// allowlistPtr 将可选工具白名单切片转为三态指针（nil 保持未限制，非 nil 保留严格白名单含空集语义）。
func allowlistPtr(list []string) *[]string {
	if list == nil {
		return nil
	}
	cp := slices.Clone(list)
	return &cp
}

// resolveRoleToolPolicy 经宿主 sessions.subsession/list_tools 协商并生成严格的 Launch 权限边界。
// 只读角色强制向 ListTools 与 Launch 同时下发 ReadOnly=true，并双层过滤一切写/执行/可变工具。
// 因为无 OutputSchema 子智能体在检查点耗尽后可能动态进入 salvage 阶段并调用 yield 交卷，
// 所以启动期不可变策略绝不因 !HasOutputSchema 将 yield 写死进 ToolDenylist 或排除出白名单，
// 非 salvage 阶段对 yield 的拦截改由 model.context(allowTools)、tool.execute 与 handleYieldTool 动态执行。
func resolveRoleToolPolicy(
	ctx context.Context,
	host *pluginsdk.Host,
	parentSessionID string,
	role RoleSpec,
	salvage bool,
) resolvedToolPolicy {
	denySet := make(map[string]bool, len(nestedDelegationTools)+len(role.DisallowedTools)+len(mutatingOrExecTools)+1)
	for _, t := range nestedDelegationTools {
		denySet[t] = true
	}
	for _, raw := range role.DisallowedTools {
		if n := normalizeToolName(raw); n != "" {
			denySet[n] = true
		}
	}
	opts := toolFilterOpts{
		readOnly:   isReadOnlyRole(role),
		allowYield: role.HasOutputSchema() || salvage || !denySet[ToolYield],
	}
	if opts.readOnly {
		for t := range mutatingOrExecTools {
			denySet[t] = true
		}
	}

	denylist := make([]string, 0, len(denySet))
	for t := range denySet {
		denylist = append(denylist, t)
	}
	slices.Sort(denylist)

	var reqAllow []string
	if opts.readOnly || !role.AllTools {
		baseTools := role.Tools
		if opts.readOnly {
			baseTools = sanitizeReadOnlyToolList(baseTools)
		}
		reqAllow = buildCandidateAllowlist(baseTools, denySet, opts)
	}

	policy := resolvedToolPolicy{
		ReadOnly:  opts.readOnly,
		Allowlist: reqAllow,
		Denylist:  denylist,
	}
	if host == nil {
		return policy
	}

	resp, err := host.Subsessions().ListTools(ctx, pluginapi.SubsessionListToolsRequest{
		SessionID:  strings.TrimSpace(parentSessionID),
		ReadOnly:   opts.readOnly,
		Allowlist:  reqAllow,
		Denylist:   denylist,
		IncludeMCP: !opts.readOnly,
	})
	if err != nil {
		// 宿主未启用 list_tools 时直接回退到本地已收紧的白/黑名单，绝不放宽只读约束。
		return policy
	}

	filtered := filterHostListedTools(resp.Tools, reqAllow, denySet, opts)
	if len(filtered) > 0 {
		policy.Allowlist = filtered
	} else if opts.readOnly {
		policy.Allowlist = reqAllow
	}
	return policy
}

func buildCandidateAllowlist(base []string, denySet map[string]bool, opts toolFilterOpts) []string {
	out := make([]string, 0, len(base)+2)
	seen := make(map[string]bool, len(base)+2)
	add := func(raw string) {
		n := normalizeToolName(raw)
		if n == "" || seen[n] || toolMatchesSet(n, denySet) {
			return
		}
		loc := localToolName(n)
		if opts.readOnly && loc != ToolYield && loc != "todo_write" && !isReadOnlySafeTool(n) {
			return
		}
		seen[n] = true
		out = append(out, n)
	}
	for _, t := range base {
		add(t)
	}
	add("todo_write")
	if opts.allowYield {
		add(ToolYield)
	}
	return out
}

func filterHostListedTools(
	listed []pluginapi.SubsessionToolInfo,
	reqAllow []string,
	denySet map[string]bool,
	opts toolFilterOpts,
) []string {
	reqSet := make(map[string]bool, len(reqAllow))
	for _, name := range reqAllow {
		reqSet[normalizeToolName(name)] = true
	}

	out := make([]string, 0, len(listed)+2)
	seen := make(map[string]bool, len(listed)+2)
	for _, info := range listed {
		name := normalizeToolName(info.Name)
		if name == "" || seen[name] || toolMatchesSet(name, denySet) || isNestedDelegationTool(name) {
			continue
		}
		loc := localToolName(name)
		if loc == ToolYield && !opts.allowYield {
			continue
		}
		if opts.readOnly {
			// 双重兜底：即使宿主列表遗漏 ReadOnly 标志或误返回写/执行工具，此处仍 fail-closed 剔除。
			if info.Mutating || isMutatingOrExecTool(name) {
				continue
			}
			if loc != ToolYield && loc != "todo_write" && !isReadOnlySafeTool(name) {
				continue
			}
		}
		if len(reqSet) > 0 && !toolMatchesSet(name, reqSet) {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	if !denySet["todo_write"] && !seen["todo_write"] && (len(reqSet) == 0 || reqSet["todo_write"]) {
		out = append(out, "todo_write")
	}
	if opts.allowYield && !denySet[ToolYield] && !seen[ToolYield] {
		out = append(out, ToolYield)
	}
	return out
}

// evaluateToolExecuteIntercept 在 tool.execute(before) 阶段对子会话实施二次安全拦截：
// 1. 阻断所有子会话嵌套调用 task / subagent / stop_subagent；
// 2. 阻断角色 DisallowedTools 与只读角色上的所有写/执行/未知副作用工具，并对放行调用注入 readOnly=true 补丁；
// 3. 阻断受限角色白名单之外的工具调用。
func evaluateToolExecuteIntercept(role RoleSpec, salvage bool, rawToolName string) pluginapi.HookInterceptResponse {
	name := normalizeToolName(rawToolName)
	if name == "" {
		return pluginapi.HookInterceptResponse{}
	}
	if isNestedDelegationTool(name) {
		return pluginapi.HookInterceptResponse{
			Block:  true,
			Reason: fmt.Sprintf("nested subagent dispatch tool %q is forbidden inside subagent role @%s", name, role.Name),
		}
	}
	loc := localToolName(name)
	if loc == "todo_write" {
		if isReadOnlyRole(role) {
			return pluginapi.HookInterceptResponse{Patch: json.RawMessage(`{"readOnly":true}`)}
		}
		return pluginapi.HookInterceptResponse{}
	}
	if loc == ToolYield {
		if !role.HasOutputSchema() && !salvage {
			return pluginapi.HookInterceptResponse{
				Block:  true,
				Reason: fmt.Sprintf("tool %q is only enabled for structured-output or checkpoint-salvage subagents", ToolYield),
			}
		}
		if isReadOnlyRole(role) {
			return pluginapi.HookInterceptResponse{Patch: json.RawMessage(`{"readOnly":true}`)}
		}
		return pluginapi.HookInterceptResponse{}
	}
	for _, blocked := range role.DisallowedTools {
		if toolNameMatches(name, blocked) {
			return pluginapi.HookInterceptResponse{
				Block:  true,
				Reason: fmt.Sprintf("tool %q is disallowed for subagent role @%s", name, role.Name),
			}
		}
	}
	if isReadOnlyRole(role) {
		if isMutatingOrExecTool(name) || !isReadOnlySafeTool(name) {
			return pluginapi.HookInterceptResponse{
				Block:  true,
				Reason: fmt.Sprintf("read-only subagent role @%s forbids mutating or shell tool %q", role.Name, name),
			}
		}
		return pluginapi.HookInterceptResponse{Patch: json.RawMessage(`{"readOnly":true}`)}
	}
	if !role.AllTools && len(role.Tools) > 0 {
		allowed := false
		for _, t := range role.Tools {
			if toolNameMatches(name, t) {
				allowed = true
				break
			}
		}
		if !allowed {
			return pluginapi.HookInterceptResponse{
				Block:  true,
				Reason: fmt.Sprintf("tool %q is outside allowed tool list for subagent role @%s", name, role.Name),
			}
		}
	}
	return pluginapi.HookInterceptResponse{}
}
