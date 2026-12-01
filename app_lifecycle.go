// 回复收尾落定、停止生成、会话 Markdown/SQLite 导出、附件导入与重试/触达文件辅助。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/agent"
	"plume/internal/llm"
)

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

	// 若用户点了「现在就发」打断当前轮，立即发出该条排队消息。
	if view.pendingSendNow != nil {
		next := view.pendingSendNow
		view.pendingSendNow = nil
		if model, ok := a.activeModel(); ok {
			a.startTurn(view, next.Text, next.Attachments, false, model)
			return
		}
	}

	// 本轮正常完成且队列有待发消息：自动继续发出下一条。
	if !reply.stopped && err == nil && len(view.queue) > 0 {
		next := view.queue[0]
		view.queue = view.queue[1:]
		if view.id != "" && a.store != nil {
			store, sid, qid := a.store, view.id, next.ID
			go func() { _ = store.RemoveQueueItem(context.Background(), sid, qid) }()
		}
		if model, ok := a.activeModel(); ok {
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
					Title:    fmt.Sprintf("「%s」执行失败", title),
					Type:     "error",
					Action:   "跳转",
					OnAction: func() { a.openSession(sessionID) },
				})
			} else {
				a.setSessionActivity(sessionID, activityDone)
				a.pushToast(ui.Toast{
					ID:       "session-done-" + sessionID,
					Title:    fmt.Sprintf("「%s」已完成", title),
					Type:     "success",
					Action:   "跳转",
					OnAction: func() { a.openSession(sessionID) },
				})
			}
		}
		if a.prefs.notificationsEnabled() && a.notifyDesktop != nil {
			body := "已完成回复"
			if failed {
				body = "执行失败"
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
	return "新会话"
}

func (a *app) stopCurrent() {
	if view := a.currentView(); view != nil && view.cancel != nil {
		view.pendingSendNow = nil
		view.cancel()
	}
}

// exportSessionMarkdown 经系统保存框导出单个会话为 Markdown。
func (a *app) exportSessionMarkdown(sessionID string) {
	if a.store == nil || a.saveFileDialog == nil {
		return
	}
	title := sanitizeFilename(a.sessionTitleByID(sessionID))
	store, saveDlg, update := a.store, a.saveFileDialog, a.update
	go func() {
		dst, err := saveDlg(mygo.SaveDialogOptions{
			Title:       "导出会话为 Markdown",
			DefaultPath: title + ".md",
			Filters:     []mygo.FileFilter{{Name: "Markdown", Extensions: []string{"md"}}},
		})
		if err != nil || dst == "" {
			return
		}
		md, err := store.ExportMarkdown(context.Background(), sessionID)
		if err == nil {
			err = os.WriteFile(dst, []byte(md), 0o644)
		}
		update(func() {
			if err != nil {
				a.pushToast(ui.Toast{Title: "导出 Markdown 失败：" + err.Error(), Type: "error"})
				return
			}
			out := dst
			a.pushToast(ui.Toast{
				Title:    "已导出为 Markdown",
				Type:     "success",
				Action:   "在访达中显示",
				OnAction: func() { mygo.Shell.ShowItemInFolder(out) },
			})
		})
	}()
}

// exportSessionSQLite 经系统保存框导出单个会话为独立 SQLite 文件。
func (a *app) exportSessionSQLite(sessionID string) {
	if a.store == nil || a.saveFileDialog == nil {
		return
	}
	title := sanitizeFilename(a.sessionTitleByID(sessionID))
	store, saveDlg, update := a.store, a.saveFileDialog, a.update
	go func() {
		dst, err := saveDlg(mygo.SaveDialogOptions{
			Title:       "导出会话为 SQLite",
			DefaultPath: title + ".db",
			Filters:     []mygo.FileFilter{{Name: "SQLite 数据库", Extensions: []string{"db", "sqlite"}}},
		})
		if err != nil || dst == "" {
			return
		}
		err = store.ExportSessionSQLite(context.Background(), sessionID, dst)
		update(func() {
			if err != nil {
				a.pushToast(ui.Toast{Title: "导出 SQLite 失败：" + err.Error(), Type: "error"})
				return
			}
			out := dst
			a.pushToast(ui.Toast{
				Title:    "已导出为 SQLite",
				Type:     "success",
				Action:   "在访达中显示",
				OnAction: func() { mygo.Shell.ShowItemInFolder(out) },
			})
		})
	}()
}

// exportAllSQLite 导出整个会话库。
func (a *app) exportAllSQLite() {
	if a.store == nil || a.saveFileDialog == nil {
		return
	}
	store, saveDlg, update := a.store, a.saveFileDialog, a.update
	go func() {
		dst, err := saveDlg(mygo.SaveDialogOptions{
			Title:       "导出全部会话",
			DefaultPath: "plume-sessions.db",
			Filters:     []mygo.FileFilter{{Name: "SQLite 数据库", Extensions: []string{"db", "sqlite"}}},
		})
		if err != nil || dst == "" {
			return
		}
		err = store.ExportAllSQLite(context.Background(), dst)
		update(func() {
			if err != nil {
				a.pushToast(ui.Toast{Title: "导出全部会话失败：" + err.Error(), Type: "error"})
				return
			}
			out := dst
			a.pushToast(ui.Toast{
				Title:    "已导出全部会话记录",
				Type:     "success",
				Action:   "在访达中显示",
				OnAction: func() { mygo.Shell.ShowItemInFolder(out) },
			})
		})
	}()
}

func sanitizeFilename(name string) string {
	replacer := strings.NewReplacer("/", "-", "\\", "-", ":", "-", "*", "-", "?", "", "\"", "", "<", "", ">", "", "|", "-")
	clean := strings.TrimSpace(replacer.Replace(name))
	if clean == "" {
		return "session"
	}
	return clean
}

// addAttachmentsFromDialog 弹系统文件选择框添加图片或文本文件附件。
func (a *app) addAttachmentsFromDialog() {
	if a.openFileDialog == nil {
		return
	}
	openDlg, update := a.openFileDialog, a.update
	go func() {
		paths, err := openDlg(mygo.OpenDialogOptions{
			Title:    "添加附件",
			Multiple: true,
			Filters: []mygo.FileFilter{
				{Name: "图片与文本", Extensions: []string{"png", "jpg", "jpeg", "gif", "webp", "txt", "md", "go", "ts", "tsx", "js", "json", "yaml", "yml", "py", "rs", "sh", "css", "html", "sql", "csv"}},
				{Name: "所有文件", Extensions: []string{"*"}},
			},
		})
		if err != nil || len(paths) == 0 {
			return
		}
		update(func() { a.attachFilePaths(paths) })
	}()
}

// attachFilePaths 把拖拽或选中的本地路径加载为待发附件。
func (a *app) attachFilePaths(paths []string) {
	added := 0
	for _, p := range paths {
		att, err := a.loadFileAttachment(p)
		if err != nil {
			a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
			continue
		}
		a.attachments = append(a.attachments, att)
		added++
	}
	if added > 0 {
		a.pendingFocus = true
	}
}

// tryPasteClipboardImage 尝试从系统剪贴板读取图片并添加为附件；若剪贴板里没有图片返回 false，交还默认文本粘贴。
func (a *app) tryPasteClipboardImage() bool {
	if a.readClipboardImage == nil {
		return false
	}
	raw := a.readClipboardImage()
	if len(raw) == 0 {
		return false
	}
	att, err := a.saveImageAttachment("", raw, "")
	if err != nil {
		a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
		return true
	}
	a.attachments = append(a.attachments, att)
	return true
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
