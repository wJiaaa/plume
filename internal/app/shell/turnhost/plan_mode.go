// plan_mode.go 编排 /plan 斜杠命令、顶层会话与未建会话草稿的计划模式开关持久化。
package turnhost

import (
	"context"
	"log"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// PersistSessionContextAsync 将 sessions.context 更新提交到 Runtime.DBWriter 串行队列，保证写盘严格 FIFO 保序与退出排空。
func PersistSessionContextAsync(rt *state.Runtime, sessionID string, mutate func(*session.ContextRecord)) {
	if rt == nil || rt.Store == nil || sessionID == "" || mutate == nil {
		return
	}
	store := rt.Store
	task := func() {
		if err := store.UpdateContext(context.Background(), sessionID, mutate); err != nil {
			log.Printf("plume: persist session context failed for %q: %v", sessionID, err)
		}
	}
	if rt.DBWriter != nil {
		rt.DBWriter.Submit(task)
		return
	}
	rt.Spawn(task)
}

// IsSessionPlanMode 返回当前会话（或未建会话草稿）是否处于计划模式。
func IsSessionPlanMode(a *state.App, sessionID string) bool {
	if a == nil {
		return false
	}
	a.AgentRuntime.Workflow.EnsureInit()
	if sessionID == "" {
		return a.AgentRuntime.Workflow.PlanDraftMode
	}
	return a.AgentRuntime.Workflow.PlanModeBySess[sessionID]
}

// SetSessionPlanMode 设置并持久化指定会话（或未建会话草稿）的计划模式开关；子会话静默忽略。
func SetSessionPlanMode(a *state.App, sessionID string, on bool) {
	if a == nil {
		return
	}
	if sessionID != "" {
		if sum, ok := a.FindSession(sessionID); ok && sum.IsSubsession() {
			return
		}
	}
	a.AgentRuntime.Workflow.EnsureInit()
	if sessionID == "" {
		a.AgentRuntime.Workflow.PlanDraftMode = on
		return
	}
	a.AgentRuntime.Workflow.PlanModeBySess[sessionID] = on
	a.AgentRuntime.Workflow.PlanModeRev[sessionID]++
	PersistSessionContextAsync(a.RT, sessionID, func(cur *session.ContextRecord) {
		cur.PlanMode = on
	})
}

// TogglePlanMode 切换当前活跃会话或草稿的计划模式，并给出轻提示。
func TogglePlanMode(a *state.App, c *ui.Context) {
	if a == nil {
		return
	}
	TogglePlanModeFor(a, c, a.CurrentID)
}

// TogglePlanModeFor 切换指定会话（空 ID 表示未建会话草稿）的计划模式，并给出轻提示。
func TogglePlanModeFor(a *state.App, _ *ui.Context, sessionID string) {
	if a == nil {
		return
	}
	if sessionID != "" {
		if sum, ok := a.FindSession(sessionID); ok && sum.IsSubsession() {
			a.PushToast(ui.Toast{Title: locales.PlanModeSubsessionDenied()})
			return
		}
	}
	next := !IsSessionPlanMode(a, sessionID)
	SetSessionPlanMode(a, sessionID, next)
	if next {
		a.PushToast(ui.Toast{Title: locales.PlanModeEnabledToast()})
	} else {
		a.PushToast(ui.Toast{Title: locales.PlanModeDisabledToast()})
	}
}

// ExecuteSlashPlan 对当前活跃会话执行 `/plan` 或 `/plan <任务>`。
func ExecuteSlashPlan(
	a *state.App,
	rest string,
	setText func(string),
	clearDraft func(setText func(string)),
	sendRest func(text string),
) {
	if a == nil {
		return
	}
	ExecuteSlashPlanFor(a, a.CurrentID, rest, setText, clearDraft, sendRest)
}

// ExecuteSlashPlanFor 对指定会话执行 `/plan` 或 `/plan <任务>`：无参仅切换并清空草稿；带任务时强开计划模式并立即发送任务。
func ExecuteSlashPlanFor(
	a *state.App,
	sessionID string,
	rest string,
	setText func(string),
	clearDraft func(setText func(string)),
	sendRest func(text string),
) {
	if a == nil {
		return
	}
	if sessionID != "" {
		if sum, ok := a.FindSession(sessionID); ok && sum.IsSubsession() {
			a.PushToast(ui.Toast{Title: locales.PlanModeSubsessionDenied()})
			return
		}
	}
	task := strings.TrimSpace(rest)
	if task == "" {
		TogglePlanModeFor(a, nil, sessionID)
		if clearDraft != nil {
			clearDraft(setText)
		}
		return
	}
	SetSessionPlanMode(a, sessionID, true)
	if sendRest != nil {
		sendRest(task)
	}
}
