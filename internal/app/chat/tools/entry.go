// entry.go 定义 tools 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package tools

import (
	"time"

	"github.com/egoist/mygo/ui"
	chatmd "plume/internal/app/chat/markdown"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/ui/tokens/theme"
)

// Host 定义工具调用分组、审批卡、计划审批与权限切换所需的最小跨大域回调契约。
type Host struct {
	Markdown *chatmd.Host

	BuildThinkingBlock      func(c *ui.Context, view *state.SessionView, m *state.ChatMessage, live bool, p theme.Palette)
	EffectivePermission     func() (mode agent.PermissionMode, tightened bool, warnings []string)
	EffectivePermissionFor  func(cwd string) (mode agent.PermissionMode, tightened bool, warnings []string)
	HasAnyOverlayOpen       func() bool
	HasModalBackdropOpen    func() bool
	OpenFilePreview         func(c *ui.Context, filePath string)
	OpenPlanPanel           func(c *ui.Context, sessionID, reqID, title, filePath, md string)
	OpenSession             func(sessionID string)
	OpenTasksPanel          func(c *ui.Context, locateJobID string)
	PanelFocusWithin        func(c *ui.Context) bool
	RefreshProjectConfigFor func(cwd string)
	ResolveAskUser          func(id string, reply statewf.AskUserReply)
	ResolvePlanApproval     func(id string, reply statewf.PlanReply)
	SessionTitleByID        func(id string) string
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

type view struct {
	*state.App
	host *Host
}

func BuildApprovalBanner(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildApprovalBannerFor(c, p, a.ActivePane())
}

// BuildApprovalBannerFor 为指定 ChatPane 渲染会话隔离的审批/问答横幅与非可见会话提示条。
func BuildApprovalBannerFor(a *state.App, h *Host, c *ui.Context, p theme.Palette, cp *state.ChatPane) {
	(&view{App: a, host: h.orEmpty()}).buildApprovalBannerFor(c, p, cp)
}

func BuildPlanApprovalCard(a *state.App, h *Host, c *ui.Context, pa *state.PendingApproval, extraCount int, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildPlanApprovalCardFor(c, a.ActivePane(), pa, extraCount, p)
}

// BuildPlanApprovalCardFor 在指定 ChatPane 的消息流末尾渲染带焦点门控与分屏宽度自适应的计划审批卡。
func BuildPlanApprovalCardFor(a *state.App, h *Host, c *ui.Context, cp *state.ChatPane, pa *state.PendingApproval, extraCount int, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildPlanApprovalCardFor(c, cp, pa, extraCount, p)
}

func PendingPlanApprovalForSession(a *state.App, sessionID string) (*state.PendingApproval, int) {
	return (&view{App: a}).pendingPlanApprovalForSession(sessionID)
}

func BuildFullAccessConfirmDialog(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildFullAccessConfirmDialog(c, p)
}

func BuildPermissionMenu(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildPermissionMenu(c, p)
}

func BuildPermissionTrigger(a *state.App, h *Host, c *ui.Context, p theme.Palette, iconOnly bool) {
	(&view{App: a, host: h.orEmpty()}).buildPermissionTriggerFor(c, p, iconOnly, a.ActivePane())
}

// BuildPermissionTriggerFor 为指定 ChatPane 渲染按会话工作区生效的权限模式切换触发器。
func BuildPermissionTriggerFor(a *state.App, h *Host, c *ui.Context, p theme.Palette, iconOnly bool, cp *state.ChatPane) {
	(&view{App: a, host: h.orEmpty()}).buildPermissionTriggerFor(c, p, iconOnly, cp)
}

func BuildToolGroup(a *state.App, h *Host, c *ui.Context, sv *state.SessionView, groupKey string, members []state.ToolGroupMember, tailLive bool, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildToolGroupFor(c, sv, a.ActivePane(), groupKey, members, tailLive, p)
}

// BuildToolGroupFor 为指定 ChatPane 与会话视图渲染工具调用聚合分组。
func BuildToolGroupFor(a *state.App, h *Host, c *ui.Context, sv *state.SessionView, cp *state.ChatPane, groupKey string, members []state.ToolGroupMember, tailLive bool, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildToolGroupFor(c, sv, cp, groupKey, members, tailLive, p)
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

func RequestPermissionModeChange(a *state.App, h *Host, mode agent.PermissionMode) {
	(&view{App: a, host: h.orEmpty()}).requestPermissionModeChange(mode)
}

func ResolveApproval(a *state.App, id string, dec agent.ApprovalDecision) {
	(&view{App: a}).resolveApproval(id, dec)
}

// ActiveHumanRequestKindForSession 返回指定会话队首待响应请求类型（审批 / 问答 / 计划），供主窗与独立会话窗隔离使用。
func ActiveHumanRequestKindForSession(a *state.App, sessionID string) statewf.HumanRequestKind {
	if a == nil {
		return ""
	}
	for _, pa := range a.Overlays.Approvals {
		if pa.Req.SessionID == "" || pa.Req.SessionID == sessionID {
			if pa.Kind == "" {
				return statewf.RequestKindApproval
			}
			return pa.Kind
		}
	}
	return ""
}

// ActiveHumanRequestKindForCurrent 返回当前会话队首待响应请求类型（审批 / 问答 / 计划），无则返回空串。
func ActiveHumanRequestKindForCurrent(a *state.App) statewf.HumanRequestKind {
	if a == nil {
		return ""
	}
	return ActiveHumanRequestKindForSession(a, a.CurrentID)
}

// HasActiveHumanCardForCurrent 报告当前会话是否正展开（未折叠）ask_user、submit_plan 或活跃的 MCP Elicitation 交互卡（阻止全局 Esc 抢跑停机）。
func HasActiveHumanCardForCurrent(a *state.App) bool {
	if a == nil {
		return false
	}
	if active := a.AgentRuntime.Elicitation.Active; active != nil && active.SessionID == a.CurrentID {
		return true
	}
	for _, pa := range a.Overlays.Approvals {
		if pa.Req.SessionID == "" || pa.Req.SessionID == a.CurrentID {
			if pa.Kind == statewf.RequestKindPlan {
				return true
			}
			if pa.Req.ID != "" && pa.Req.ID == a.Overlays.CollapsedApprovalID {
				return false
			}
			return pa.Kind == statewf.RequestKindQuestion
		}
	}
	return false
}
