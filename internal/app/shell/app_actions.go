// app_actions.go 负责续跑、重试、行内编辑、撤回确认、会话分叉与消息引用的壳层薄委托入口。
package shell

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/app/state"
	"plume/internal/core/llm"
)

// continueCurrent 接着当前会话中断或失败的回复继续生成，不新增用户气泡。
func (a *app) continueCurrent() {
	a.continueSession(a.CurrentID)
}

// continueSession 接着指定会话中断或失败的回复继续生成（供主窗、分屏与独立会话窗复用）。
func (a *app) continueSession(sessionID string) {
	sessionops.ContinueSession(&a.App, sessionID, a.startTurn)
}

// retryLastTurn 从当前会话最近一条用户消息重新发出。
func (a *app) retryLastTurn() {
	a.retryLastTurnFor(a.CurrentID)
}

// retryLastTurnFor 从指定会话最近一条用户消息重新发出。
func (a *app) retryLastTurnFor(sessionID string) {
	sessionops.RetryLastTurnFor(&a.App, sessionID, a.truncateAndRunTurn)
}

// beginInlineEdit 让用户消息在气泡原地切换成内嵌编辑框（自动按消息归属定位目标会话）。
func (a *app) beginInlineEdit(c *ui.Context, msg *state.ChatMessage) {
	a.beginInlineEditFor(c, "", msg)
}

// beginInlineEditFor 让指定会话的目标用户消息在气泡原地切换成内嵌编辑框。
func (a *app) beginInlineEditFor(c *ui.Context, sessionID string, msg *state.ChatMessage) {
	sessionops.BeginInlineEditFor(&a.App, c, sessionID, msg)
}

func (a *app) cancelInlineEdit(msg *state.ChatMessage) {
	sessionops.CancelInlineEdit(msg)
}

func (a *app) submitInlineEdit(msg *state.ChatMessage) {
	a.submitInlineEditFor("", msg)
}

func (a *app) submitInlineEditFor(sessionID string, msg *state.ChatMessage) {
	sessionops.SubmitInlineEditFor(&a.App, sessionID, msg, turnhost.RequestEditResendWithFilesFor, a.truncateAndRunTurn)
}

// requestRevertMessage 撤回指定用户消息：含文件变更时弹出双按钮预演确认框，否则最后一条直撤、更早弹确认框。
func (a *app) requestRevertMessage(c *ui.Context, msg *state.ChatMessage, isLastUser bool) {
	a.requestRevertMessageFor(c, "", msg, isLastUser)
}

// requestRevertMessageFor 按显式目标会话撤回用户消息。
func (a *app) requestRevertMessageFor(c *ui.Context, sessionID string, msg *state.ChatMessage, isLastUser bool) {
	turnhost.RequestRevertWithFilesFor(&a.App, c, sessionID, msg, isLastUser, a.requestRevertMessageSimpleFor)
}

func (a *app) requestRevertMessageSimple(c *ui.Context, msg *state.ChatMessage, isLastUser bool) {
	a.requestRevertMessageSimpleFor(c, "", msg, isLastUser)
}

func (a *app) requestRevertMessageSimpleFor(c *ui.Context, sessionID string, msg *state.ChatMessage, isLastUser bool) {
	sessionops.RequestRevertMessageSimpleFor(&a.App, c, sessionID, msg, isLastUser, a.confirmRevertMessage)
}

func (a *app) openRevertConfirm(msg *state.ChatMessage) {
	a.openRevertConfirmFor("", msg)
}

func (a *app) openRevertConfirmFor(sessionID string, msg *state.ChatMessage) {
	sessionops.OpenRevertConfirmFor(&a.App, sessionID, msg)
}

func (a *app) confirmRevertMessage(c *ui.Context) {
	sessionops.ConfirmRevertMessage(&a.App, c)
}

func (a *app) truncateAndRunTurn(view *state.SessionView, fromSeq int, text string, images []llm.Content, model state.ComposerModel, fileRefs ...llm.FileAttachment) {
	sessionops.TruncateAndRunTurn(&a.App, view, fromSeq, text, images, model, a.startTurn, fileRefs...)
}

// forkAtMessage 从指定消息分叉出一个新会话并切换过去（自动按消息归属定位目标会话）。
func (a *app) forkAtMessage(msg *state.ChatMessage) {
	a.forkAtMessageFor("", msg)
}

// forkAtMessageFor 从指定会话的目标消息分叉出一个新会话并切换过去。
func (a *app) forkAtMessageFor(sessionID string, msg *state.ChatMessage) {
	sessionops.ForkAtMessageFor(&a.App, sessionID, msg, a.openSession)
}

// addQuote 追加一条对话引用签（支持多引用，来自划词引用或整条消息引用）。
func (a *app) addQuote(c *ui.Context, rawText, from string) {
	text := strings.TrimSpace(rawText)
	if text == "" {
		return
	}
	if r := []rune(text); len(r) > 600 {
		text = string(r[:600]) + "…"
	}
	if from != "user" {
		from = "assistant"
	}
	a.NextQuoteID++
	a.Quotes = append(a.Quotes, state.DraftQuote{
		Id:   fmt.Sprintf("q-%d", a.NextQuoteID),
		Text: text,
		From: from,
	})
	if c != nil {
		a.InputHandle.Focus(c)
	}
}

func (a *app) removeQuote(id string) {
	if a.QuotePreviewID == id {
		a.QuotePreviewID = ""
	}
	next := a.Quotes[:0]
	for _, q := range a.Quotes {
		if q.Id != id {
			next = append(next, q)
		}
	}
	a.Quotes = next
}

// quoteMessage 把一条消息摘要引用到输入框上方。
func (a *app) quoteMessage(c *ui.Context, msg *state.ChatMessage) {
	if msg == nil {
		return
	}
	from := "assistant"
	if msg.Mine {
		from = "user"
	}
	a.addQuote(c, msg.SpokenText(), from)
}
