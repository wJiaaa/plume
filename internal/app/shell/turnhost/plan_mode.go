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

type sessionContextLockEntry struct {
	mu   sync.Mutex
	refs int
}

// sessionContextLocker 按 sessionID 分配键控互斥锁并带引用计数自动回收：
// 同一会话的 sessions.context 写盘严格串行，不同会话并发写入互不阻塞且零内存泄漏。
type sessionContextLocker struct {
	mu    sync.Mutex
	locks map[string]*sessionContextLockEntry
}

func (l *sessionContextLocker) lock(sessionID string) func() {
	l.mu.Lock()
	if l.locks == nil {
		l.locks = map[string]*sessionContextLockEntry{}
	}
	entry := l.locks[sessionID]
	if entry == nil {
		entry = &sessionContextLockEntry{}
		l.locks[sessionID] = entry
	}
	entry.refs++
	l.mu.Unlock()

	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		l.mu.Lock()
		entry.refs--
		if entry.refs == 0 && l.locks[sessionID] == entry {
			delete(l.locks, sessionID)
		}
		l.mu.Unlock()
	}
}

var sessionContextLocks sessionContextLocker

// PersistSessionContextAsync 按目标 sessionID 串行在后台更新 sessions.context 并纳入 TurnWG 生命周期回收。
func PersistSessionContextAsync(a *state.App, sessionID string, mutate func(*session.ContextRecord)) {
	if a == nil || a.Store == nil || sessionID == "" || mutate == nil {
		return
	}
	store := a.Store
	a.TurnWG.Add(1)
	go func() {
		defer a.TurnWG.Done()
		unlock := sessionContextLocks.lock(sessionID)
		defer unlock()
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
