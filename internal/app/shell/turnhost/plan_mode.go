// plan_mode.go 编排 /plan 斜杠命令、顶层会话与未建会话草稿的计划模式开关持久化。
package turnhost

import (
	"context"
	"log"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// contextWriteMu 序列化同一会话的计划模式与选择卡关闭等 sessions.context 局部写盘，杜绝快速连点引发后台协程乱序覆盖。
var contextWriteMu sync.Mutex

// PersistSessionContextAsync 在后台串行更新 sessions.context 并纳入 TurnWG 生命周期回收。
func PersistSessionContextAsync(a *state.App, sessionID string, mutate func(*session.ContextRecord)) {
	if a == nil || a.Store == nil || sessionID == "" || mutate == nil {
		return
	}
	store := a.Store
	a.TurnWG.Add(1)
	go func() {
		defer a.TurnWG.Done()
		contextWriteMu.Lock()
		defer contextWriteMu.Unlock()
		if err := store.UpdateContext(context.Background(), sessionID, mutate); err != nil {
			log.Printf("plume: persist session context failed for %q: %v", sessionID, err)
		}
	}()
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
	PersistSessionContextAsync(a, sessionID, func(cur *session.ContextRecord) {
		cur.PlanMode = on
	})
}

// TogglePlanMode 切换当前活跃会话或草稿的计划模式，并给出轻提示。
func TogglePlanMode(a *state.App, _ *ui.Context) {
	if a == nil {
		return
	}
	sid := a.CurrentID
	if sid != "" {
		if sum, ok := a.FindSession(sid); ok && sum.IsSubsession() {
			a.PushToast(ui.Toast{Title: locales.PlanModeSubsessionDenied()})
			return
		}
	}
	next := !IsSessionPlanMode(a, sid)
	SetSessionPlanMode(a, sid, next)
	if next {
		a.PushToast(ui.Toast{Title: locales.PlanModeEnabledToast()})
	} else {
		a.PushToast(ui.Toast{Title: locales.PlanModeDisabledToast()})
	}
}

// ExecuteSlashPlan 执行 `/plan` 或 `/plan <任务>`：无参仅切换并清空草稿；带任务时强开计划模式并立即发送任务。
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
	sid := a.CurrentID
	if sid != "" {
		if sum, ok := a.FindSession(sid); ok && sum.IsSubsession() {
			a.PushToast(ui.Toast{Title: locales.PlanModeSubsessionDenied()})
			return
		}
	}
	task := strings.TrimSpace(rest)
	if task == "" {
		TogglePlanMode(a, nil)
		if clearDraft != nil {
			clearDraft(setText)
		}
		return
	}
	SetSessionPlanMode(a, sid, true)
	if sendRest != nil {
		sendRest(task)
	}
}
