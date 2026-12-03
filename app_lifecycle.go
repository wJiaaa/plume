// app_lifecycle.go 负责草稿转正式会话、回复收尾、停止生成、重试状态记录与触碰文件追踪。
package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/agent"
	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/session"
)

// disposeSessionView 标记会话视图已废弃，清空待续发/排队队列并取消在途请求与自动标题，防止回调在孤儿视图上重启新轮。
func (a *app) disposeSessionView(view *sessionView) {
	if view == nil {
		return
	}
	view.disposed = true
	view.pendingSendNow = nil
	view.pendingResend = nil
	view.queue = nil
	if view.cancel != nil {
		view.cancel()
		view.cancel = nil
	}
	if view.titleCancel != nil {
		view.titleCancel()
		view.titleCancel = nil
	}
}

// startAutoTitleAsync 启动首轮后台智能标题生成：正常首轮结束不取消它，但删除/弃置会话或退出应用时立即取消。
func (a *app) startAutoTitleAsync(
	view *sessionView,
	turnAgent *agent.Agent,
	titleModel agent.Model,
	sid, firstText, providerID, modelID string,
	pricing *llm.ModelPricing,
	updateAndNotify func(func()),
) {
	parentCtx := a.lifeCtx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	titleCtx, titleCancel := context.WithTimeout(parentCtx, 20*time.Second)
	updateAndNotify(func() {
		if view.disposed || (view.id != "" && a.views[view.id] != view) {
			titleCancel()
			return
		}
		view.titleCancel = titleCancel
	})
	a.turnWG.Add(1)
	go func() {
		defer a.turnWG.Done()
		defer titleCancel()
		if titleCtx.Err() != nil {
			return
		}
		updated, ok, err := turnAgent.GenerateTitleWithMeta(titleCtx, titleModel, sid, firstText, providerID, modelID, pricing)
		updateAndNotify(func() {
			if view.titleCancel != nil {
				view.titleCancel = nil
			}
			if err == nil && ok && !view.disposed && a.views[sid] == view {
				a.replaceSessionSummary(updated)
			}
		})
	}()
}

// adoptDraft 是新对话在会话库里建好了：记到它的 id 下，人还停在新对话上的话就换成它。
func (a *app) adoptDraft(view *sessionView, summary session.Summary) {
	if view == nil || view.disposed {
		if a.store != nil && summary.ID != "" {
			store, update, sid := a.store, a.update, summary.ID
			a.turnWG.Add(1)
			go func() {
				defer a.turnWG.Done()
				_ = store.Delete(context.Background(), sid)
				if update != nil {
					update(func() { a.reloadSessions() })
				}
			}()
		}
		return
	}
	view.id = summary.ID
	a.views[summary.ID] = view
	a.sessions = append([]session.Summary{summary}, a.sessions...)
	// 若在建库完成前已经入队过消息，走串行队列补写进数据库，确保不与后续 Remove/Move 乱序。
	if len(view.queue) > 0 && a.store != nil {
		pending := make([]session.QueueItem, len(view.queue))
		copy(pending, view.queue)
		store, sid := a.store, summary.ID
		a.submitQueueDB(func() {
			for _, item := range pending {
				_, _ = store.Enqueue(context.Background(), sid, item)
			}
		})
	}
	if a.draft != view {
		return
	}
	a.draft = nil
	a.draftModelID = ""
	a.draftThinkingEffort = ""
	if a.currentID == "" {
		a.migrateDraftPanelState(summary.ID)
		a.currentID = summary.ID
		// 后退不回到一个已经发出去的空白新对话。
		a.history[a.historyIdx] = summary.ID
	}
	if a.refreshTray != nil {
		a.refreshTray()
	}
}

func (a *app) finishReply(view *sessionView, reply *chatMessage, res agent.TurnResult, err error) {
	stored := res.Reply
	if res.ReplySeq >= 0 {
		reply.seq = res.ReplySeq
	}
	reply.done = true
	reply.retry = nil
	if stored.FinishedAt > 0 {
		reply.finishedAt = time.UnixMilli(stored.FinishedAt)
	} else {
		reply.finishedAt = time.Now()
	}
	reply.stopped = stored.StopReason == llm.StopAborted
	if err != nil {
		reply.failed = err.Error()
		reply.failedHint = classifyFailureHint(reply.failed)
		markWaitingRetries(reply, "gave_up")
	} else if reply.stopped {
		markWaitingRetries(reply, "stopped")
	} else {
		markWaitingRetries(reply, "recovered")
	}
	if stored.Usage != nil {
		u := *stored.Usage
		reply.usage = &u
		reply.outputTokens = stored.Usage.Output
	}
	if reply.thinking != "" {
		reply.thinkingOpen = false
	}
	if view.cancel != nil {
		view.cancel()
		view.cancel = nil
	}
	a.syncKeepAwake()

	// 若会话在运行期间已被删除或草稿已被切项目弃置，仅完成清理即止步，绝不在孤儿视图上续发或弹完成通知。
	orphaned := view.disposed ||
		(view.id != "" && a.views[view.id] != view) ||
		(view.id == "" && a.draft != view)
	if orphaned {
		view.pendingResend = nil
		view.pendingSendNow = nil
		view.queue = nil
		a.notifyPopoutWindows()
		if a.refreshTray != nil {
			a.refreshTray()
		}
		return
	}

	// 若用户在连接/等重试期间确认了切换模型并重发，等待旧轮收尾后在此原位截断重发。
	if view.pendingResend != nil {
		req := view.pendingResend
		view.pendingResend = nil
		a.executeModelResend(view, req)
		return
	}

	// 若用户点了「现在就发」打断当前轮，立即发出该条排队消息；模型暂不可用时放回队首不静默丢失。
	if view.pendingSendNow != nil {
		next := view.pendingSendNow
		view.pendingSendNow = nil
		if model, ok := a.modelForSession(view.id); ok {
			a.startTurn(view, next.Text, next.Attachments, false, model)
			return
		}
		view.queue = append([]session.QueueItem{*next}, view.queue...)
	}

	// 本轮正常完成且队列有待发消息：先确认有可用模型再出队，避免网关断开时静默丢消息。
	if !reply.stopped && err == nil && len(view.queue) > 0 {
		if model, ok := a.modelForSession(view.id); ok {
			next := view.queue[0]
			view.queue = view.queue[1:]
			if view.id != "" && a.store != nil {
				store, update, sid, qid := a.store, a.update, view.id, next.ID
				a.submitQueueDB(func() {
					if rerr := store.RemoveQueueItem(context.Background(), sid, qid); rerr != nil && update != nil {
						update(func() { a.pushToast(ui.Toast{Title: locales.AppQueueWriteFailedToast(rerr.Error()), Type: "error"}) })
					}
				})
			}
			a.startTurn(view, next.Text, next.Attachments, false, model)
			return
		}
	}

	// 人没看着的会话跑完或出错时在侧栏标上未查看结果，弹 Toast 并在窗口失焦时发系统通知。
	if view.id != "" && !reply.stopped {
		sessionID := view.id
		title := a.sessionTitleByID(sessionID)
		failed := err != nil || stored.StopReason == llm.StopError
		if !a.isSessionVisible(sessionID) {
			if failed {
				a.setSessionActivity(sessionID, activityFailed)
				a.pushToast(ui.Toast{
					ID:       "session-done-" + sessionID,
					Title:    locales.AppSessionFailedToast(title),
					Type:     "error",
					Action:   locales.AppToastJump(),
					OnAction: func() { a.openSession(sessionID) },
				})
			} else {
				a.setSessionActivity(sessionID, activityDone)
				a.pushToast(ui.Toast{
					ID:       "session-done-" + sessionID,
					Title:    locales.AppSessionDoneToast(title),
					Type:     "success",
					Action:   locales.AppToastJump(),
					OnAction: func() { a.openSession(sessionID) },
				})
			}
		}
		if a.prefs.notificationsEnabled() && a.notifyDesktop != nil {
			body := locales.AppNotifyReplyDone()
			if failed {
				body = locales.NotifyStatusFailed()
			}
			a.notifyDesktop(sessionID, title, body)
		}
	}
	a.notifyPopoutWindows()
	if a.refreshTray != nil {
		a.refreshTray()
	}
}

func (a *app) sessionTitleByID(id string) string {
	for _, s := range a.sessions {
		if s.ID == id && s.Title != "" {
			return s.Title
		}
	}
	return locales.TrayNewSessionFallback()
}

func (a *app) stopCurrent() {
	if view := a.currentView(); view != nil && view.cancel != nil {
		view.pendingSendNow = nil
		view.pendingResend = nil
		view.cancel()
	}
}

func recordRetryWaiting(m *chatMessage, notice llm.RetryNotice, now time.Time) {
	if m == nil {
		return
	}
	delay := notice.Delay
	if delay < time.Second {
		delay = time.Second
	}
	if n := len(m.retries); n > 0 && m.retries[n-1].outcome == "waiting" {
		prev := m.retries[n-1]
		if strings.TrimSpace(prev.reason) == strings.TrimSpace(notice.Reason) {
			prev.repeated++
		} else {
			prev.repeated = 1
		}
		prev.attempt = notice.Attempt
		prev.maxTries = notice.MaxAttempts
		prev.reason = notice.Reason
		prev.detail = notice.Detail
		prev.hint = classifyFailureHint(notice.Reason + " " + notice.Detail)
		prev.deadline = now.Add(delay)
		return
	}
	m.retries = append(m.retries, &retryEntry{
		outcome:  "waiting",
		attempt:  notice.Attempt,
		maxTries: notice.MaxAttempts,
		reason:   notice.Reason,
		detail:   notice.Detail,
		hint:     classifyFailureHint(notice.Reason + " " + notice.Detail),
		repeated: 1,
		deadline: now.Add(delay),
	})
}

func markWaitingRetries(m *chatMessage, outcome string) {
	if m == nil {
		return
	}
	for _, r := range m.retries {
		if r.outcome == "waiting" {
			r.outcome = outcome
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

func (a *app) recordTouchedFile(view *sessionView, cwd, toolName string, input json.RawMessage, diffPath string) {
	if view == nil {
		return
	}
	raw := diffPath
	if raw == "" && (toolName == "read" || toolName == "write" || toolName == "edit") {
		raw = extractToolJSONString(input, "path")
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
	if view.touchedFiles == nil {
		view.touchedFiles = map[string]bool{}
	}
	view.touchedFiles[abs] = true
}
