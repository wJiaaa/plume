// app_lifecycle.go 负责草稿转正式会话、回复收尾、停止生成、重试状态记录与触碰文件追踪。
package shell

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	chatmodelmenu "plume/internal/app/chat/modelmenu"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"

	chattools "plume/internal/app/chat/tools"
	deskwin "plume/internal/app/desktop/windows"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
)

// disposeSessionView 标记会话视图已废弃，清空待续发/排队队列并取消在途请求与自动标题，防止回调在孤儿视图上重启新轮。
func (a *app) disposeSessionView(view *state.SessionView) {
	if view == nil {
		return
	}
	view.Disposed = true
	view.PendingSendNow = nil
	view.PendingResend = nil
	view.Queue = nil
	if view.Cancel != nil {
		view.Cancel()
		view.Cancel = nil
	}
	if view.TitleCancel != nil {
		view.TitleCancel()
		view.TitleCancel = nil
	}
}

// startAutoTitleAsync 启动首轮后台智能标题生成：正常首轮结束不取消它，但删除/弃置会话或退出应用时立即取消。
func (a *app) startAutoTitleAsync(
	view *state.SessionView,
	turnAgent *agent.Agent,
	titleModel agent.Model,
	sid, firstText, providerID, modelID string,
	pricing *llm.ModelPricing,
	updateAndNotify func(func()),
) {
	parentCtx := a.LifeCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	titleCtx, titleCancel := context.WithTimeout(parentCtx, 20*time.Second)
	updateAndNotify(func() {
		if view.Disposed || (view.Id != "" && a.Views[view.Id] != view) {
			titleCancel()
			return
		}
		view.TitleCancel = titleCancel
	})
	a.TurnWG.Add(1)
	go func() {
		defer a.TurnWG.Done()
		defer titleCancel()
		if titleCtx.Err() != nil {
			return
		}
		updated, ok, err := turnAgent.GenerateTitleWithMeta(titleCtx, titleModel, sid, firstText, providerID, modelID, pricing)
		updateAndNotify(func() {
			if view.TitleCancel != nil {
				view.TitleCancel = nil
			}
			if err == nil && ok && !view.Disposed && a.Views[sid] == view {
				sidebarsess.ReplaceSessionSummary(&a.App, updated)
			}
		})
	}()
}

// adoptDraft 是新对话在会话库里建好了：记到它的 id 下，人还停在新对话上的话就换成它。
func (a *app) adoptDraft(view *state.SessionView, summary session.Summary) {
	if view == nil || view.Disposed {
		if a.Store != nil && summary.ID != "" {
			store, update, sid := a.Store, a.Update, summary.ID
			a.TurnWG.Add(1)
			go func() {
				defer a.TurnWG.Done()
				_ = store.Delete(context.Background(), sid)
				if update != nil {
					update(func() { a.reloadSessions() })
				}
			}()
		}
		return
	}
	view.Id = summary.ID
	a.Views[summary.ID] = view
	a.Sessions = append([]session.Summary{summary}, a.Sessions...)
	// 若在建库完成前已经入队过消息，走串行队列补写进数据库，并同步 Steered 项到 DeliveryBus。
	if len(view.Queue) > 0 && a.Store != nil {
		pending := make([]session.QueueItem, len(view.Queue))
		copy(pending, view.Queue)
		if a.Agent != nil {
			for _, item := range pending {
				if item.Steered {
					a.Agent.DeliveryBus().PushSteered(summary.ID, item)
				}
			}
		}
		store, sid := a.Store, summary.ID
		a.submitQueueDB(func() {
			for _, item := range pending {
				if item.Steered {
					_, _ = store.PushSteered(context.Background(), sid, item)
				} else {
					_, _ = store.Enqueue(context.Background(), sid, item)
				}
			}
		})
	}
	if a.Draft != view {
		return
	}
	a.Draft = nil
	a.DraftModelID = ""
	a.DraftThinkingEffort = ""
	if a.CurrentID == "" {
		deskwin.MigrateDraftPanelState(&a.App, summary.ID)
		a.CurrentID = summary.ID
		// 后退不回到一个已经发出去的空白新对话。
		a.History[a.HistoryIdx] = summary.ID
	}
	if a.RefreshTray != nil {
		a.RefreshTray()
	}
}

func (a *app) finishReply(view *state.SessionView, reply *state.ChatMessage, res agent.TurnResult, err error) {
	stored := res.Reply
	if res.ReplySeq >= 0 {
		reply.Seq = res.ReplySeq
	}
	reply.Done = true
	reply.Retry = nil
	if stored.FinishedAt > 0 {
		reply.FinishedAt = time.UnixMilli(stored.FinishedAt)
	} else {
		reply.FinishedAt = time.Now()
	}
	reply.Stopped = stored.StopReason == llm.StopAborted || res.Stop.Reason == session.StopReasonAborted
	if res.Stop.Reason != "" && res.Stop.Reason != session.StopReasonDone {
		cp := res.Stop
		view.LastStop = &cp
	} else if err != nil {
		view.LastStop = &session.TurnStop{Reason: session.StopReasonError, Error: err.Error()}
	} else if reply.Stopped {
		view.LastStop = &session.TurnStop{Reason: session.StopReasonAborted}
	} else {
		view.LastStop = nil
	}
	if err != nil {
		reply.Failed = err.Error()
		reply.FailedHint = classifyFailureHint(reply.Failed)
		markWaitingRetries(reply, "gave_up")
	} else if reply.Stopped {
		markWaitingRetries(reply, "stopped")
	} else {
		markWaitingRetries(reply, "recovered")
	}
	if stored.Usage != nil {
		u := *stored.Usage
		reply.Usage = &u
		reply.OutputTokens = stored.Usage.Output
	}
	if reply.Thinking != "" {
		reply.ThinkingOpen = false
	}
	if view.Cancel != nil {
		view.Cancel()
		view.Cancel = nil
	}
	a.SyncKeepAwake()

	// 若会话在运行期间已被删除或草稿已被切项目弃置，仅完成清理即止步，绝不在孤儿视图上续发或弹完成通知。
	orphaned := view.Disposed ||
		(view.Id != "" && a.Views[view.Id] != view) ||
		(view.Id == "" && a.Draft != view)
	if orphaned {
		view.PendingResend = nil
		view.PendingSendNow = nil
		view.Queue = nil
		deskwin.NotifyPopoutWindows(&a.App)
		if a.RefreshTray != nil {
			a.RefreshTray()
		}
		return
	}

	// 若用户在连接/等重试期间确认了切换模型并重发，等待旧轮收尾后在此原位截断重发；
	// 若同时挂起了待插发消息，先挪回队首并清零 PendingSendNow，避免重发后锁死后续 steer。
	if view.PendingResend != nil {
		if view.PendingSendNow != nil {
			pending := view.PendingSendNow
			view.PendingSendNow = nil
			a.prependToQueue(view, *pending)
		}
		req := view.PendingResend
		view.PendingResend = nil
		chatmodelmenu.ExecuteModelResend(&a.App, view, req)
		return
	}

	// 若用户点了「现在就发」打断当前轮，立即发出该条排队消息；模型暂不可用时放回队首不静默丢失。
	if view.PendingSendNow != nil {
		next := view.PendingSendNow
		view.PendingSendNow = nil
		if model, ok := chatmodelmenu.ModelForSession(&a.App, view.Id); ok {
			a.startTurn(view, next.Text, next.Attachments, false, model, next.FileRefs...)
			return
		}
		a.prependToQueue(view, *next)
	}

	// 本轮正常完成且队列有待发消息：先确认有可用模型再出队，避免网关断开时静默丢消息。
	if !reply.Stopped && err == nil && len(view.Queue) > 0 {
		if model, ok := chatmodelmenu.ModelForSession(&a.App, view.Id); ok {
			next := view.Queue[0]
			view.Queue = view.Queue[1:]
			a.removeQueueItemDB(view.Id, next.ID)
			a.startTurn(view, next.Text, next.Attachments, false, model, next.FileRefs...)
			return
		}
	}

	// 人没看着的会话跑完或出错时在侧栏标上未查看结果，弹 Toast 并在窗口失焦时发系统通知。
	if view.Id != "" && !reply.Stopped {
		sessionID := view.Id
		title := a.sessionTitleByID(sessionID)
		failed := err != nil || stored.StopReason == llm.StopError
		if !deskwin.IsSessionVisible(&a.App, sessionID) {
			if failed {
				sidebarsess.SetSessionActivity(&a.App, sessionID, state.ActivityFailed)
				a.PushToast(ui.Toast{
					ID:       "session-done-" + sessionID,
					Title:    locales.AppSessionFailedToast(title),
					Type:     "error",
					Action:   locales.AppToastJump(),
					OnAction: func() { a.openSession(sessionID) },
				})
			} else {
				sidebarsess.SetSessionActivity(&a.App, sessionID, state.ActivityDone)
				a.PushToast(ui.Toast{
					ID:       "session-done-" + sessionID,
					Title:    locales.AppSessionDoneToast(title),
					Type:     "success",
					Action:   locales.AppToastJump(),
					OnAction: func() { a.openSession(sessionID) },
				})
			}
		}
		if a.Prefs.NotificationsEnabled() && a.NotifyDesktop != nil {
			body := locales.AppNotifyReplyDone()
			if failed {
				body = locales.NotifyStatusFailed()
			}
			a.NotifyDesktop(sessionID, title, body)
		}
	}
	deskwin.NotifyPopoutWindows(&a.App)
	if a.RefreshTray != nil {
		a.RefreshTray()
	}
}

func (a *app) sessionTitleByID(id string) string {
	for _, s := range a.Sessions {
		if s.ID == id && s.Title != "" {
			return s.Title
		}
	}
	return locales.TrayNewSessionFallback()
}

func (a *app) stopCurrent() {
	if view := a.CurrentView(); view != nil && view.Cancel != nil {
		view.PendingSendNow = nil
		view.PendingResend = nil
		view.Cancel()
	}
}

func recordRetryWaiting(m *state.ChatMessage, notice llm.RetryNotice, now time.Time) {
	if m == nil {
		return
	}
	delay := notice.Delay
	if delay < time.Second {
		delay = time.Second
	}
	if n := len(m.Retries); n > 0 && m.Retries[n-1].Outcome == "waiting" {
		prev := m.Retries[n-1]
		if strings.TrimSpace(prev.Reason) == strings.TrimSpace(notice.Reason) {
			prev.Repeated++
		} else {
			prev.Repeated = 1
		}
		prev.Attempt = notice.Attempt
		prev.MaxTries = notice.MaxAttempts
		prev.Reason = notice.Reason
		prev.Detail = notice.Detail
		prev.Hint = classifyFailureHint(notice.Reason + " " + notice.Detail)
		prev.Deadline = now.Add(delay)
		return
	}
	m.Retries = append(m.Retries, &state.RetryEntry{
		Outcome:  "waiting",
		Attempt:  notice.Attempt,
		MaxTries: notice.MaxAttempts,
		Reason:   notice.Reason,
		Detail:   notice.Detail,
		Hint:     classifyFailureHint(notice.Reason + " " + notice.Detail),
		Repeated: 1,
		Deadline: now.Add(delay),
	})
}

func markWaitingRetries(m *state.ChatMessage, outcome string) {
	if m == nil {
		return
	}
	for _, r := range m.Retries {
		if r.Outcome == "waiting" {
			r.Outcome = outcome
		}
	}
}

func classifyFailureHint(msg string) string {
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "401") || strings.Contains(lower, "403") ||
		strings.Contains(lower, "api key") || strings.Contains(lower, "unauthorized") ||
		strings.Contains(lower, "authentication") || strings.Contains(lower, "disconnected") ||
		strings.Contains(lower, "密钥") || strings.Contains(lower, "鉴权") || strings.Contains(lower, "未连接"):
		return "check-key"
	case strings.Contains(lower, "model") && (strings.Contains(lower, "not found") || strings.Contains(lower, "invalid") || strings.Contains(lower, "不支持") || strings.Contains(lower, "不存在")):
		return "check-model"
	default:
		return ""
	}
}

func (a *app) recordTouchedFile(view *state.SessionView, cwd, toolName string, input json.RawMessage, diffPath string) {
	if view == nil {
		return
	}
	raw := diffPath
	if raw == "" && (toolName == "read" || toolName == "write" || toolName == "edit") {
		raw = chattools.ExtractToolJSONString(input, "path")
	}
	if raw == "" {
		return
	}
	abs := raw
	if !filepath.IsAbs(abs) {
		if cwd == "" {
			return
		}
		abs = filepath.Join(cwd, filepath.FromSlash(raw))
	}
	abs = filepath.Clean(abs)
	if view.TouchedFiles == nil {
		view.TouchedFiles = map[string]bool{}
	}
	view.TouchedFiles[abs] = true
}
