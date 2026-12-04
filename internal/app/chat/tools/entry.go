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
	(&view{App: a}).buildApprovalBanner(c, p)
}

func BuildPlanApprovalCard(a *state.App, c *ui.Context, pa *state.PendingApproval, extraCount int, p theme.Palette) {
	(&view{App: a}).buildPlanApprovalCard(c, pa, extraCount, p)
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
	(&view{App: a}).buildPermissionTrigger(c, p, iconOnly)
}

func BuildToolGroup(a *state.App, c *ui.Context, sv *state.SessionView, groupKey string, members []state.ToolGroupMember, tailLive bool, p theme.Palette) {
	(&view{App: a}).buildToolGroup(c, sv, groupKey, members, tailLive, p)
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
