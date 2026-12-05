// entry.go 定义 tools 原子业务包的控制器视图壳与对外公开入口。
package tools

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/ui/tokens/theme"
	"time"
)

type view struct {
	*state.App
}

func BuildApprovalBanner(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildApprovalBannerFor(c, p, a.ActivePane())
}

// BuildApprovalBannerFor 为指定 ChatPane 渲染会话隔离的审批/问答横幅与非可见会话提示条。
func BuildApprovalBannerFor(a *state.App, c *ui.Context, p theme.Palette, cp *state.ChatPane) {
	(&view{App: a}).buildApprovalBannerFor(c, p, cp)
}

func BuildPlanApprovalCard(a *state.App, c *ui.Context, pa *state.PendingApproval, extraCount int, p theme.Palette) {
	(&view{App: a}).buildPlanApprovalCardFor(c, a.ActivePane(), pa, extraCount, p)
}

// BuildPlanApprovalCardFor 在指定 ChatPane 的消息流末尾渲染带焦点门控与分屏宽度自适应的计划审批卡。
func BuildPlanApprovalCardFor(a *state.App, c *ui.Context, cp *state.ChatPane, pa *state.PendingApproval, extraCount int, p theme.Palette) {
	(&view{App: a}).buildPlanApprovalCardFor(c, cp, pa, extraCount, p)
}

func PendingPlanApprovalForSession(a *state.App, sessionID string) (*state.PendingApproval, int) {
	return (&view{App: a}).pendingPlanApprovalForSession(sessionID)
}

func BuildFullAccessConfirmDialog(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildFullAccessConfirmDialog(c, p)
}

func BuildPermissionMenu(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildPermissionMenu(c, p)
}

func BuildPermissionTrigger(a *state.App, c *ui.Context, p theme.Palette, iconOnly bool) {
	(&view{App: a}).buildPermissionTriggerFor(c, p, iconOnly, a.ActivePane())
}

// BuildPermissionTriggerFor 为指定 ChatPane 渲染按会话工作区生效的权限模式切换触发器。
func BuildPermissionTriggerFor(a *state.App, c *ui.Context, p theme.Palette, iconOnly bool, cp *state.ChatPane) {
	(&view{App: a}).buildPermissionTriggerFor(c, p, iconOnly, cp)
}

func BuildToolGroup(a *state.App, c *ui.Context, sv *state.SessionView, groupKey string, members []state.ToolGroupMember, tailLive bool, p theme.Palette) {
	(&view{App: a}).buildToolGroupFor(c, sv, a.ActivePane(), groupKey, members, tailLive, p)
}

// BuildToolGroupFor 为指定 ChatPane 与会话视图渲染工具调用聚合分组。
func BuildToolGroupFor(a *state.App, c *ui.Context, sv *state.SessionView, cp *state.ChatPane, groupKey string, members []state.ToolGroupMember, tailLive bool, p theme.Palette) {
	(&view{App: a}).buildToolGroupFor(c, sv, cp, groupKey, members, tailLive, p)
}

func CancelApproval(a *state.App, id string) {
	(&view{App: a}).cancelApproval(id)
}

func EnqueueApproval(a *state.App, req agent.ApprovalRequest, respCh chan agent.ApprovalDecision, expiresAt time.Time) {
	(&view{App: a}).enqueueApproval(req, respCh, expiresAt)
}

func HasPendingApprovalForCall(a *state.App, callID string) bool {
	return (&view{App: a}).hasPendingApprovalForCall(callID)
}

func HasPendingApprovalForCurrent(a *state.App) bool {
	return (&view{App: a}).hasPendingApprovalForCurrent()
}

func HasPendingApprovalForSession(a *state.App, sessionID string) bool {
	return (&view{App: a}).hasPendingApprovalForSession(sessionID)
}

func RequestPermissionModeChange(a *state.App, mode agent.PermissionMode) {
	(&view{App: a}).requestPermissionModeChange(mode)
}

func ResolveApproval(a *state.App, id string, dec agent.ApprovalDecision) {
	(&view{App: a}).resolveApproval(id, dec)
}
