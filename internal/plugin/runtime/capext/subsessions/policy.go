// policy.go 实现子会话能力网关边界的权限档位与批准共享域规整、不可伪造的受限作用域与调用方身份注入，
// 以及委托 L1 delivery/rolepolicy 单一真源的工具读写安全分类封装。
package subsessions

import (
	"context"
	"strings"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/workspace/approval"
	"plume/internal/plugin/host/capgate"
)

// MaxApprovalScopeBytes 是插件声明的批准共享域长度上限（不含宿主追加的插件 ID 前缀）。
const MaxApprovalScopeBytes = 128

// PermissionInherit 是子会话显式清除已存权限收紧上限、恢复跟随全局或父会话档位的哨兵值。
const PermissionInherit = "inherit"

// LaunchPolicy 是 sessions.subsession 的 Launch 与 Start 两条路径在网关边界共享的规整启动策略快照。
type LaunchPolicy struct {
	PermissionMode string
	ApprovalScope  string
	PeerInbound    string
}

// IsEmpty 报告策略快照是否不包含任何权限档位、批准共享域或入站策略。
func (p LaunchPolicy) IsEmpty() bool {
	return p.PermissionMode == "" && p.ApprovalScope == "" && p.PeerInbound == ""
}

// NormalizePluginPeerInbound 严格校验插件声明的跨会话来信入站策略（单向收紧，严禁自报 accept）：
// 仅允许空串、mode_parity、hold、refuse；自报 accept 返回 CodePermissionDenied，其余未知值返回 CodeInvalidArgument。
func NormalizePluginPeerInbound(raw string) (string, error) {
	norm := strings.ToLower(strings.TrimSpace(raw))
	switch norm {
	case "":
		return "", nil
	case "mode_parity", "hold", "refuse":
		return norm, nil
	case "accept":
		return "", pluginapi.NewError(pluginapi.CodePermissionDenied, "plugins cannot self-declare accept peerInbound policy")
	default:
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, "invalid peerInbound policy")
	}
}

// NormalizePermissionMode 规整启动方声明的会话权限上限：仅保留 ask / auto（由 approval.NormalizeCapMode 裁决）
// 以及显式清除上限哨兵 inherit；其余未知值或宽松档位一律归空，绝不借此放宽权限。
func NormalizePermissionMode(raw string) string {
	norm := strings.ToLower(strings.TrimSpace(raw))
	if norm == PermissionInherit {
		return PermissionInherit
	}
	return string(approval.NormalizeCapMode(approval.PermissionMode(norm)))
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

// NormalizeLaunchPolicy 在网关边界统一规整 Launch 与 Start 的权限档位、批准共享域与入站策略。
func NormalizeLaunchPolicy(callerPluginID, rawPerm, rawScope, rawPeerInbound string) (LaunchPolicy, error) {
	scope, err := NormalizeApprovalScope(callerPluginID, rawScope)
	if err != nil {
		return LaunchPolicy{}, err
	}
	inbound, err := NormalizePluginPeerInbound(rawPeerInbound)
	if err != nil {
		return LaunchPolicy{}, err
	}
	return LaunchPolicy{
		PermissionMode: NormalizePermissionMode(rawPerm),
		ApprovalScope:  scope,
		PeerInbound:    inbound,
	}, nil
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

// WithCollabCallerPlugin 将可信能力路由鉴权后的调用方插件 ID 写入上下文，用于协作任务与角色边界隔离。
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
