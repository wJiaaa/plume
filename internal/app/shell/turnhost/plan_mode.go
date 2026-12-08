// plan_mode.go 编排 /plan 斜杠命令、顶层会话与未建会话草稿的计划模式开关持久化。
package turnhost

import (
	"context"
	"fmt"
	"hash/fnv"
	"log"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	chatmodelmenu "plume/internal/app/chat/modelmenu"
	deskwin "plume/internal/app/desktop/windows"
	sidebarext "plume/internal/app/sidebar/extensions"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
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
		notifyDomains(a, kit.DomainComposer, kit.DomainChat)
		return
	}
	a.AgentRuntime.Workflow.PlanModeBySess[sessionID] = on
	a.AgentRuntime.Workflow.PlanModeRev[sessionID]++
	notifyDomains(a, kit.DomainComposer, kit.DomainChat)
	PersistSessionContextAsync(a.RT, sessionID, func(cur *session.ContextRecord) {
		cur.PlanMode = on
	})
}

// TogglePlanModeFor 切换指定会话（空 ID 表示未建会话草稿）的计划模式，并给出轻提示。
func TogglePlanModeFor(a *state.App, sessionID string) {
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
		TogglePlanModeFor(a, sessionID)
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
	h *Host,
	startTurn func(view *state.SessionView, text string, images []llm.Content, isContinue bool, model state.ComposerModel, fileRefs ...llm.FileAttachment),
) workflow.PlanSessionLauncher {
	return func(ctx context.Context, req workflow.PlanHandoffRequest) (string, error) {
		if a == nil || a.RT == nil || a.RT.Store == nil || !a.RT.HasDispatch() || startTurn == nil {
			return "", fmt.Errorf("plan handoff host unavailable")
		}
		src, err := a.RT.Store.Get(ctx, req.SourceSessionID)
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
			toolCallID = latestSubmitPlanCallID(ctx, a.RT.Store, src.ID)
		}
		created, err := a.RT.Store.CreateWithOptions(ctx, session.CreateOptions{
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
		var handoffState atomic.Int32 // 0=pending, 1=committing, 2=canceled
		a.RT.Dispatch(func() {
			// 与后台取消方原子争抢处置权，避免回调排队期间取消后仍注册视图或边启动边删库。
			if ctx.Err() != nil || !handoffState.CompareAndSwap(0, 1) {
				if handoffState.CompareAndSwap(0, 2) {
					doneCh <- ctx.Err()
				}
				return
			}
			model, ok := resolveHandoffModel(a, chosenModelID)
			if ok && model.Id != "" && created.Model != model.Id {
				created.Model = model.Id
				store, sid, mid, eff := a.RT.Store, created.ID, model.Id, src.ThinkingEffort
				doneTurn := a.RT.TrackTurn()
				go func() {
					defer doneTurn()
					_, _ = store.SetModelAndThinking(context.Background(), sid, mid, eff)
				}()
			}
			// 先预建并注册视图，再入列 Sessions 并切窗，避免 showSession 误发后台读盘与 startTurn 并发产生重复气泡。
			view := &state.SessionView{Id: created.ID, GroupExpanded: map[string]bool{}, QnavHovered: -1}
			a.Views[created.ID] = view
			a.Sessions = append([]session.Summary{created}, a.Sessions...)
			if !ok {
				model, ok = chatmodelmenu.ModelForSession(a, h.orEmpty().ModelMenu, created.ID)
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
			// 优先经标准 OpenSession 切换会话（保存旧草稿/面板、更新导航历史、清浮层）。
			if h != nil && h.OpenSession != nil {
				h.OpenSession(created.ID)
			} else {
				a.CurrentID = created.ID
			}
			view.Loading = false
			a.RT.SpawnedReports.RegisterSibling(src.ID, created.ID, created.Title)
			startTurn(view, req.Prompt, nil, false, model)
			notifyDomains(a, kit.DomainSidebar, kit.DomainChat, kit.DomainComposer)
			deskwin.NotifyPopoutWindows(a)
			doneCh <- nil
		})
		var handoffErr error
		select {
		case handoffErr = <-doneCh:
		case <-ctx.Done():
			if handoffState.CompareAndSwap(0, 2) {
				handoffErr = ctx.Err()
			} else {
				handoffErr = <-doneCh
			}
		}
		if handoffErr != nil {
			_ = a.RT.Store.Delete(context.WithoutCancel(ctx), created.ID)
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

// pushEngineWarningToast 将外部引擎告警规范为单行截断并带去重 ID 的非阻断提示；后台子会话静默记录不弹全局 Toast。
func pushEngineWarningToast(a *state.App, sessionID, raw string) {
	if a == nil {
		return
	}
	if sum, ok := a.FindSession(sessionID); ok && sum.IsSubsession() {
		log.Printf("plume: engine warning suppressed for subsession %q: %.200s", sessionID, strings.TrimSpace(raw))
		return
	}
	text := strings.Join(strings.Fields(raw), " ")
	if text == "" {
		return
	}
	if runes := []rune(text); len(runes) > 180 {
		text = string(runes[:177]) + "..."
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(text))
	a.PushToast(ui.Toast{ID: fmt.Sprintf("engine-warn:%s:%08x", sessionID, h.Sum32()), Title: text, Type: "warning"})
}

func notifyDomains(a *state.App, domains ...kit.UIDomain) {
	if a != nil {
		a.Signals.Notify(domains...)
	}
}

func currentUILocale() (loc string) {
	defer func() { _ = recover() }()
	if cur := ui.Current(); cur != nil {
		return cur.Locale()
	}
	return ""
}

func writeCurrentClipboard(text string) (ok bool) {
	defer func() { _ = recover() }()
	if cur := ui.Current(); cur != nil {
		cur.WriteClipboard(text)
		return true
	}
	return false
}

func syncExtensionsHub(s *state.App) {
	if s == nil {
		return
	}
	sidebarext.SyncHubState(&s.AgentRuntime.ExtensionsHub)
	s.Signals.Notify(kit.DomainPlugins, kit.DomainOverlays)
}

func cancelSessionElicitation(s *state.App, sessionID string) {
	if s == nil {
		return
	}
	s.AgentRuntime.Elicitation.CancelSession(sessionID)
	sidebarext.SyncElicitationState(&s.AgentRuntime.Elicitation)
	s.Signals.Notify(kit.DomainComposer)
}

const (
	streamFallbackNotifyInterval = 150 * time.Millisecond
	toolDeltaNotifyInterval      = 120 * time.Millisecond
)

// isTurnSessionVisible 在主线程 O(1) 判断会话当前是否挂载于主窗、分屏或独立会话窗。
// 后台并行子代理会话未在任何可见窗格渲染时，中间流式碎片仅写内存与局部信号，禁止逐 token 广播全局 DomainChat。
func isTurnSessionVisible(a *state.App, sid string) bool {
	if a == nil || sid == "" || a.CurrentID == sid {
		return true
	}
	if p := a.Composer.Panes.Primary; p != nil && p.SessionID == sid {
		return true
	}
	if p := a.Composer.Panes.Secondary; p != nil && p.SessionID == sid {
		return true
	}
	return a.Panels.SessionWindows != nil && a.Panels.SessionWindows[sid] != nil
}

func notifyStreamDelta(a *state.App, sid string, cur *state.ChatMessage, force bool, now time.Time, lastNotify *time.Time) {
	should := force
	if !should && cur != nil && cur.Stream == nil && isTurnSessionVisible(a, sid) {
		should = lastNotify.IsZero() || now.Sub(*lastNotify) >= streamFallbackNotifyInterval
	}
	if !should {
		return
	}
	*lastNotify = now
	notifyDomains(a, kit.DomainChat)
	if a != nil && sid != "" && a.Panels.SessionWindows != nil && a.Panels.SessionWindows[sid] != nil {
		deskwin.NotifyPopoutWindows(a)
	}
}

func notifyToolDelta(a *state.App, sid string, force bool, now time.Time, lastNotify *time.Time) {
	if !force && (!isTurnSessionVisible(a, sid) || (!lastNotify.IsZero() && now.Sub(*lastNotify) < toolDeltaNotifyInterval)) {
		return
	}
	*lastNotify = now
	notifyDomains(a, kit.DomainChat)
	if a != nil && sid != "" && a.Panels.SessionWindows != nil && a.Panels.SessionWindows[sid] != nil {
		deskwin.NotifyPopoutWindows(a)
	}
}
