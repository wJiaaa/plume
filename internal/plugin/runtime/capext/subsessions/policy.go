// policy.go 统一收敛子会话启动与开轮阶段的权限档位（PermissionMode）和批准共享域（ApprovalScope）策略，
// 并承载受限派生上下文标记、调用方插件身份隔离、工具读写分类与会话/来信共享辅助。
package subsessions

import (
	"context"
	"slices"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/session"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capimpl"
)

// MaxApprovalScopeBytes 是插件声明的批准共享域长度上限（不含宿主追加的插件 ID 前缀）。
const MaxApprovalScopeBytes = 128

// LaunchPolicy 是 sessions.subsession 的 Launch 与 Start 两条路径共享的唯一权威启动策略快照。
type LaunchPolicy struct {
	PermissionMode string
	ApprovalScope  string
}

// IsEmpty 报告策略快照是否不包含任何需要写入会话的权限档位或批准共享域。
func (p LaunchPolicy) IsEmpty() bool {
	return p.PermissionMode == "" && p.ApprovalScope == ""
}

// NormalizePermissionMode 规整启动方声明的会话权限档位：未知值一律归空（绝不因此放宽权限），仅保留 ask/auto/full。
func NormalizePermissionMode(raw string) string {
	switch m := agent.PermissionMode(strings.ToLower(strings.TrimSpace(raw))); m {
	case agent.PermissionAsk, agent.PermissionAuto, agent.PermissionFull:
		return string(m)
	default:
		return ""
	}
}

// NormalizeApprovalScope 为插件声明的批准共享域强制追加调用方插件 ID 命名空间前缀，防止跨插件借用审批；
// 空串原样返回，超长或缺失调用方插件 ID 时返回 CodeInvalidArgument。
func NormalizeApprovalScope(callerPluginID, rawScope string) (string, error) {
	scope := strings.TrimSpace(rawScope)
	if scope == "" {
		return "", nil
	}
	pid := strings.TrimSpace(callerPluginID)
	if len(scope) > MaxApprovalScopeBytes || pid == "" {
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid approvalScope")
	}
	return pid + "/" + scope, nil
}

// NormalizeLaunchPolicy 在网关边界统一规整 Launch 与 Start 的权限档位和批准共享域，确保两条路径语义严格一致。
func NormalizeLaunchPolicy(callerPluginID, rawPerm, rawScope string) (LaunchPolicy, error) {
	scope, err := NormalizeApprovalScope(callerPluginID, rawScope)
	if err != nil {
		return LaunchPolicy{}, err
	}
	return LaunchPolicy{
		PermissionMode: NormalizePermissionMode(rawPerm),
		ApprovalScope:  scope,
	}, nil
}

// ApplyLaunchPolicy 将规整后的启动策略持久化到目标会话；仅策略为空时无操作。
// 非空策略在 store 未装配或持久化失败时一律返回映射后的插件错误，调用方须阻断开轮以防止旧宽松档位继续执行。
func ApplyLaunchPolicy(ctx context.Context, store *session.Store, sessionID string, pol LaunchPolicy) error {
	if pol.IsEmpty() {
		return nil
	}
	if store == nil {
		return pluginapi.NewError(pluginapi.CodeUnsupported, "session store unavailable for subsession launch policy")
	}
	if _, _, err := store.SetLaunchSettings(ctx, sessionID, pol.PermissionMode, pol.ApprovalScope); err != nil {
		return capimpl.MapErr(ctx, err)
	}
	return nil
}

type subsessionScopeFlagsKey struct{}

// SubsessionScopeFlags 描述由宿主能力网关注入的受限派生上下文标记（不可由插件请求载荷伪造）。
type SubsessionScopeFlags struct {
	Restricted      bool
	ReadOnly        bool
	IsolatedContext bool
	RequireWorktree bool
}

// WithSubsessionScopeFlags 将宿主能力网关核定的受限派生标记写入上下文。
func WithSubsessionScopeFlags(ctx context.Context, flags SubsessionScopeFlags) context.Context {
	return context.WithValue(ctx, subsessionScopeFlagsKey{}, flags)
}

// ScopeFlagsFromContext 从上下文读取宿主核定的受限派生标记，缺失时返回零值。
func ScopeFlagsFromContext(ctx context.Context) SubsessionScopeFlags {
	if ctx == nil {
		return SubsessionScopeFlags{}
	}
	f, _ := ctx.Value(subsessionScopeFlagsKey{}).(SubsessionScopeFlags)
	return f
}

type collabCallerPluginCtxKey struct{}

// WithCollabCallerPlugin 将可信能力路由鉴权后的调用方插件 ID 写入上下文，用于协作任务跨插件归属隔离。
func WithCollabCallerPlugin(ctx context.Context, pluginID string) context.Context {
	id := strings.TrimSpace(pluginID)
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, collabCallerPluginCtxKey{}, id)
}

// CollabCallerPluginFromContext 从上下文读取经网关鉴权的调用方插件 ID。
func CollabCallerPluginFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(collabCallerPluginCtxKey{}).(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

// IsOwnedSubsessionScope 报告 sessions.subsession 能力作用域是否属于受限自有子会话档位。
func IsOwnedSubsessionScope(scope string) bool {
	return scope == "owned-readonly" || scope == "owned-worktree"
}

// PrepareScopedLaunch 按调用方身份与 sessions.subsession 作用域强校验派生请求并注入不可伪造的上下文标记。
func PrepareScopedLaunch(
	ctx context.Context,
	caller capgate.CallerIdentity,
	in pluginapi.SubsessionLaunchRequest,
) (context.Context, pluginapi.SubsessionLaunchRequest, error) {
	callerID := strings.TrimSpace(caller.PluginID)
	reqOwner := strings.TrimSpace(in.Owner)
	if callerID != "" && !strings.HasPrefix(callerID, "plume.") && reqOwner != "" && !strings.EqualFold(reqOwner, callerID) {
		return ctx, in, pluginapi.NewError(pluginapi.CodePermissionDenied, "external plugin cannot forge session owner")
	}
	scope := capgate.CapabilityScope(caller, pluginapi.CapSessionsSubsession)
	if !IsOwnedSubsessionScope(scope) {
		return ctx, in, nil
	}
	if callerID == "" {
		return ctx, in, pluginapi.NewError(pluginapi.CodePermissionDenied, "scoped launch requires authenticated caller pluginId")
	}
	if reqOwner != "" && !strings.EqualFold(reqOwner, callerID) {
		return ctx, in, pluginapi.NewError(pluginapi.CodePermissionDenied, "scoped launch owner must match calling plugin")
	}
	if strings.TrimSpace(in.ParentSessionID) != "" || strings.TrimSpace(in.ForkFromSessionID) != "" || strings.TrimSpace(in.Steward) != "" {
		return ctx, in, pluginapi.NewError(pluginapi.CodePermissionDenied, "scoped launch forbids parentSessionId, forkFromSessionId, and steward")
	}
	in.Owner = callerID
	if scope == "owned-readonly" {
		if in.UseWorktree || in.RunWorktreeInit {
			return ctx, in, pluginapi.NewError(pluginapi.CodePermissionDenied, "owned-readonly scope forbids worktree creation")
		}
		in.ReadOnly = true
		return WithSubsessionScopeFlags(ctx, SubsessionScopeFlags{Restricted: true, ReadOnly: true, IsolatedContext: true}), in, nil
	}
	if in.RunWorktreeInit {
		return ctx, in, pluginapi.NewError(pluginapi.CodePermissionDenied, "owned-worktree scope forbids runWorktreeInit")
	}
	if !in.ReadOnly && !in.UseWorktree {
		return ctx, in, pluginapi.NewError(pluginapi.CodePermissionDenied, "owned-worktree writable launch requires useWorktree=true")
	}
	return WithSubsessionScopeFlags(ctx, SubsessionScopeFlags{
		Restricted: true, IsolatedContext: true, RequireWorktree: in.UseWorktree,
	}), in, nil
}

// SessionLabel 返回会话用于同伴通信与派生汇报的展示标签（优先派生名，其次标题，最后会话 ID）。
func SessionLabel(s session.Summary) string {
	if s.SpawnedFromMeta != nil {
		if name := strings.TrimSpace(s.SpawnedFromMeta.Name); name != "" {
			return name
		}
	}
	if title := strings.TrimSpace(s.Title); title != "" {
		return title
	}
	return strings.TrimSpace(s.ID)
}

// MarkLettersReplied 将 targetID 发往 replierID 且尚未终结的同伴来信统一结算为已回复。
func MarkLettersReplied(ledger *delivery.LetterLedger, replierID, targetID, replyRef string) int {
	replierID = strings.TrimSpace(replierID)
	targetID = strings.TrimSpace(targetID)
	if ledger == nil || replierID == "" || targetID == "" || replierID == targetID {
		return 0
	}
	count := 0
	for _, rec := range ledger.ListForSession(replierID) {
		if rec.Letter.FromSessionID != targetID || rec.Letter.ToSessionID != replierID || rec.Fate.IsTerminal() {
			continue
		}
		if _, ok := ledger.MarkReplied(rec.Letter.ID, replyRef); ok {
			count++
		}
	}
	return count
}

var writeOrExecToolNames = map[string]bool{
	"write": true, "write_file": true, "edit": true, "edit_file": true, "multi_edit": true,
	"patch": true, "apply_patch": true, "bash": true, "bash_output": true, "shell": true,
	"exec": true, "run_command": true, "terminal": true, "delete": true, "delete_file": true,
	"rm": true, "remove": true, "remove_file": true, "mkdir": true, "mv": true, "move": true,
	"rename": true, "lsp_rename": true, "cp": true, "copy": true, "todo_write": true, "ask_user": true,
	"submit_plan": true, "learn": true, "schedule_wakeup": true, "cron_create": true,
	"cron_delete": true, "monitor": true, "mcp_call": true, "spawn_session": true,
	"hand_off_to_session": true, "archive_session": true, "task": true, "stop_subagent": true,
	"dispatch_task": true, "control_main": true, "send_to_session": true,
}

var writeOrExecToolPrefixes = []string{
	"write_", "edit_", "delete_", "remove_", "create_", "update_", "set_", "put_", "post_",
	"patch_", "exec_", "run_", "bash_", "shell_", "kill_", "stop_", "cancel_", "send_",
	"dispatch_", "spawn_", "archive_", "git_commit", "git_push", "git_reset", "git_merge",
}

var knownReadOnlyToolNames = map[string]bool{
	"read": true, "read_file": true, "glob": true, "grep": true, "ls": true, "list_dir": true,
	"recall": true, "symbol": true, "lsp": true, "web_search": true, "web_fetch": true,
	"skill": true, "mcp_search": true, "cron_list": true, "native_ui_help": true,
	"read_main_chat": true, "yield": true, "list_sessions": true, "read_session": true,
}

func localToolName(name string) string {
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

// IsWriteOrExecToolName 判定工具名称或分类是否属于写操作、命令执行或变更类高风险工具。
func IsWriteOrExecToolName(name, category string) bool {
	loc := localToolName(name)
	if writeOrExecToolNames[loc] {
		return true
	}
	for _, pref := range writeOrExecToolPrefixes {
		if strings.HasPrefix(loc, pref) {
			return true
		}
	}
	cat := strings.ToLower(strings.TrimSpace(category))
	return cat == "write" || cat == "exec" || cat == "shell" || cat == "mutating" || cat == "mutation"
}

// IsKnownReadOnlyToolName 判定工具名称是否命中宿主内置只读安全白名单。
func IsKnownReadOnlyToolName(name string) bool {
	return knownReadOnlyToolNames[localToolName(name)]
}

func isToolSafeReadOnly(t pluginapi.SubsessionToolInfo) bool {
	if t.Mutating || IsWriteOrExecToolName(t.Name, t.Category) {
		return false
	}
	// 只读角色采取默认拒绝策略：必须显式声明 ReadOnly 或命中已知只读工具集合。
	return t.ReadOnly || IsKnownReadOnlyToolName(t.Name)
}

func isMCPTool(t pluginapi.SubsessionToolInfo) bool {
	return strings.EqualFold(strings.TrimSpace(t.Source), "mcp") ||
		strings.HasPrefix(strings.ToLower(strings.TrimSpace(t.Name)), "mcp__")
}

func makeToolNameSet(names []string) map[string]bool {
	if len(names) == 0 {
		return nil
	}
	out := make(map[string]bool, len(names))
	for _, n := range names {
		if s := strings.ToLower(strings.TrimSpace(n)); s != "" {
			out[s] = true
		}
	}
	return out
}

func matchesToolSet(name string, set map[string]bool) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	return set[low] || set[localToolName(low)]
}

func hasRoleToolPolicy(req pluginapi.SubsessionLaunchRequest) bool {
	return req.Role != "" || req.ReadOnly || req.ToolAllowlist != nil || len(req.ToolDenylist) > 0 || req.SystemPromptAppend != ""
}

func buildRoleToolPolicy(ctx context.Context, sessionID string, req pluginapi.SubsessionLaunchRequest) RoleToolPolicy {
	readOnly := req.ReadOnly || ScopeFlagsFromContext(ctx).ReadOnly
	strict := req.ToolAllowlist != nil
	var allow []string
	if req.ToolAllowlist != nil {
		allow = slices.Clone(*req.ToolAllowlist)
		if allow == nil {
			allow = []string{}
		}
	}
	if readOnly && len(allow) > 0 {
		filtered := make([]string, 0, len(allow))
		for _, name := range allow {
			if !IsWriteOrExecToolName(name, "") {
				filtered = append(filtered, name)
			}
		}
		allow = filtered
	}
	return RoleToolPolicy{
		SessionID:          sessionID,
		Role:               req.Role,
		ReadOnly:           readOnly,
		StrictAllowlist:    strict,
		ToolAllowlist:      allow,
		ToolDenylist:       slices.Clone(req.ToolDenylist),
		SystemPromptAppend: req.SystemPromptAppend,
	}
}
