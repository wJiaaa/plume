// plan_mode.go 编排 /plan 斜杠命令、顶层会话与未建会话草稿的计划模式开关持久化。
package turnhost

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/ui"

	chatmodelmenu "plume/internal/app/chat/modelmenu"
	deskwin "plume/internal/app/desktop/windows"
	"plume/internal/app/state"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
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

// BuildPlanSessionLauncher 构造「在新会话中执行计划」启动器；任一步失败均返回 error 且绝不在原会话续跑。
func BuildPlanSessionLauncher(
	a *state.App,
	startTurn func(view *state.SessionView, text string, images []llm.Content, isContinue bool, model state.ComposerModel, fileRefs ...llm.FileAttachment),
) workflow.PlanSessionLauncher {
	return func(ctx context.Context, req workflow.PlanHandoffRequest) (string, error) {
		if a == nil || a.Store == nil || a.Update == nil || startTurn == nil {
			return "", fmt.Errorf("plan handoff host unavailable")
		}
		src, err := a.Store.Get(ctx, req.SourceSessionID)
		if err != nil {
			return "", err
		}
		title := strings.TrimSpace(req.Title)
		chosenModelID := strings.TrimSpace(req.ModelID)
		if chosenModelID == "" {
			chosenModelID = src.Model
		}
		toolCallID := strings.TrimSpace(req.ToolCallID)
		if toolCallID == "" {
			toolCallID = latestSubmitPlanCallID(ctx, a.Store, src.ID)
		}
		created, err := a.Store.CreateWithOptions(ctx, session.CreateOptions{
			ProjectID:                  src.ProjectID,
			CWD:                        src.CWD,
			Title:                      title,
			TitleEdited:                title != "",
			Model:                      chosenModelID,
			ThinkingEffort:             src.ThinkingEffort,
			SpawnedFrom:                &session.SpawnedFromInfo{SessionID: src.ID, ToolCallID: toolCallID, ReportBack: true},
			AllowReportWithoutToolCall: toolCallID == "",
		})
		if err != nil {
			return "", err
		}
		doneCh := make(chan error, 1)
		var committed atomic.Bool
		a.Update(func() {
			if ctx.Err() != nil {
				doneCh <- ctx.Err()
				return
			}
			model, ok := resolveHandoffModel(a, chosenModelID)
			if ok && model.Id != "" && created.Model != model.Id {
				created.Model = model.Id
				store, sid, mid, eff := a.Store, created.ID, model.Id, src.ThinkingEffort
				a.TurnWG.Add(1)
				go func() {
					defer a.TurnWG.Done()
					_, _ = store.SetModelAndThinking(context.Background(), sid, mid, eff)
				}()
			}
			view := &state.SessionView{Id: created.ID, GroupExpanded: map[string]bool{}, QnavHovered: -1}
			a.Views[created.ID] = view
			a.Sessions = append([]session.Summary{created}, a.Sessions...)
			if !ok {
				model, ok = chatmodelmenu.ModelForSession(a, created.ID)
			}
			if !ok {
				model, ok = a.ActiveModel()
			}
			if !ok {
				delete(a.Views, created.ID)
				if len(a.Sessions) > 0 && a.Sessions[0].ID == created.ID {
					a.Sessions = a.Sessions[1:]
				}
				doneCh <- fmt.Errorf("no available model for handoff session")
				return
			}
			if a.Bus.OpenSession != nil {
				a.Bus.OpenSession(created.ID)
			} else {
				a.CurrentID = created.ID
			}
			view.Loading = false
			a.AgentRuntime.EnsureCollabRuntime()
			a.AgentRuntime.SpawnedReports.RegisterSibling(src.ID, created.ID, created.Title)
			committed.Store(true)
			startTurn(view, req.Prompt, nil, false, model)
			deskwin.NotifyPopoutWindows(a)
			doneCh <- nil
		})
		var handoffErr error
		select {
		case handoffErr = <-doneCh:
		case <-ctx.Done():
			handoffErr = ctx.Err()
		}
		if handoffErr != nil {
			if !committed.Load() {
				_ = a.Store.Delete(context.WithoutCancel(ctx), created.ID)
			}
			return "", handoffErr
		}
		return created.ID, nil
	}
}

func latestSubmitPlanCallID(ctx context.Context, store *session.Store, sessionID string) string {
	recs, err := store.Records(ctx, sessionID)
	if err != nil {
		return ""
	}
	for i := len(recs) - 1; i >= 0; i-- {
		for j := len(recs[i].Message.Content) - 1; j >= 0; j-- {
			if p := recs[i].Message.Content[j]; p.Type == "tool_use" && p.Name == "submit_plan" {
				if id := strings.TrimSpace(p.ID); id != "" {
					return id
				}
			}
		}
	}
	return ""
}

func resolveHandoffModel(a *state.App, want string) (state.ComposerModel, bool) {
	want = strings.TrimSpace(want)
	if a == nil || want == "" || len(a.Models) == 0 {
		return state.ComposerModel{}, false
	}
	if idx := a.ModelIndexByID(want); idx >= 0 {
		return a.Models[idx], true
	}
	for _, mdl := range a.Models {
		if mdl.ModelID == want {
			return mdl, true
		}
	}
	return state.ComposerModel{}, false
}
