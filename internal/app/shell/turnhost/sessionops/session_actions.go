// session_actions.go 承接按目标会话作用域化的视图定位、草稿恢复、续跑、重试、行内编辑与分叉编排。
package sessionops

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo/ui"

	deskmedia "plume/internal/app/desktop/media"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/approval"
	"plume/internal/infra/locales"
)

// StartTurnFn 定义启动目标会话单轮对话的壳层回调函数签名，返回 true 表示本轮已进入执行。
type StartTurnFn = func(view *state.SessionView, text string, images []llm.Content, isContinue bool, model pane.ComposerModel, fileRefs ...llm.FileAttachment) bool

// TruncateAndRunFn 定义截断目标会话并重发单轮对话的壳层回调函数签名。
type TruncateAndRunFn = func(view *state.SessionView, fromSeq int, text string, images []llm.Content, model pane.ComposerModel, fileRefs ...llm.FileAttachment)

// RequestEditResendFn 定义带文件变更预演的行内编辑重发回调签名，避免 sessionops 反向依赖 turnhost。
type RequestEditResendFn = func(a *state.App, sessionID string, msg *statetranscript.ChatMessage, editedText string, fallback TruncateAndRunFn)

// ResolveSessionView 按显式 sessionID 定位会话视图；显式传入非空 ID 时严格查找 a.Views[sessionID]，不回落到当前会话。
func ResolveSessionView(a *state.App, sessionID string) *state.SessionView {
	if a == nil {
		return nil
	}
	sid := strings.TrimSpace(sessionID)
	if sid != "" {
		if a.Views == nil {
			return nil
		}
		return a.Views[sid]
	}
	return a.CurrentView()
}

// ResolveViewForMessage 按显式 sessionID 或消息归属查找目标会话视图；显式传入非空 ID 时严格定位该会话。
func ResolveViewForMessage(a *state.App, sessionID string, msg *statetranscript.ChatMessage) *state.SessionView {
	if a == nil {
		return nil
	}
	if strings.TrimSpace(sessionID) != "" {
		return ResolveSessionView(a, sessionID)
	}
	cur := a.CurrentView()
	if msg == nil {
		return cur
	}
	if viewContainsMessage(cur, msg) {
		return cur
	}
	for _, v := range a.Views {
		if viewContainsMessage(v, msg) {
			return v
		}
	}
	return cur
}

func viewContainsMessage(view *state.SessionView, msg *statetranscript.ChatMessage) bool {
	if view == nil || msg == nil {
		return false
	}
	for _, m := range view.Messages {
		if m == msg {
			return true
		}
	}
	return false
}

// RestoreSessionDraft 将撤回或编辑排队恢复出的草稿写回目标会话，保留既有引用签并仅允许当前窗格获得焦点。
func RestoreSessionDraft(a *state.App, sessionID, text string, atts []pane.PendingAttachment, focus bool) {
	if a == nil {
		return
	}
	draft := a.SnapshotSessionDraft(sessionID)
	RestoreSessionDraftWithQuotes(a, sessionID, text, atts, draft.Quotes, focus)
}

// RestoreSessionDraftWithQuotes 将发送失败或撤回恢复出的完整草稿（含文本、附件与引用签）写回目标会话。
func RestoreSessionDraftWithQuotes(
	a *state.App,
	sessionID, text string,
	atts []pane.PendingAttachment,
	quotes []pane.DraftQuote,
	focus bool,
) {
	if a == nil {
		return
	}
	draft := a.SnapshotSessionDraft(sessionID)
	draft.Text = text
	draft.Attachments = atts
	draft.Quotes = quotes
	a.UpdateSessionDraft(sessionID, draft)
	if target := a.MainDraftPane(sessionID); target != nil {
		composer := target.EnsureComposer()
		composer.InputHistoryCursor = -1
		composer.InputHistoryBackup = ""
		composer.AttachmentChips.Reset()
		composer.QuoteChips.Reset()
		if focus && a.IsActivePane(target) {
			if composer.InputHandle != (ui.Element{}) {
				composer.InputHandle.Focus()
			} else {
				composer.PendingFocus = true
			}
		}
	}
}

// isManagedSubagentSession 报告目标会话是否归属 plume.subagents 托管子智能体；
// 此类子会话严禁绕过 subagents.Module 以 CauseHuman 自行续跑、重试或编辑重发。
func isManagedSubagentSession(a *state.App, sessionID string) bool {
	sid := strings.TrimSpace(sessionID)
	if a == nil || sid == "" {
		return false
	}
	if sum, ok := a.FindSession(sid); ok && strings.EqualFold(strings.TrimSpace(sum.Owner), subagent.ModuleID) {
		return true
	}
	if a.RT != nil && a.RT.Collab != nil && a.RT.Collab.Tasks() != nil {
		if rec, ok := a.RT.Collab.Tasks().FindBySession(sid); ok && rec.OwnedBy(subagent.ModuleID) {
			return true
		}
	}
	return false
}

// ContinueSession 接着指定会话中断或失败的回复继续生成（供主窗、分屏与独立会话窗复用）。
func ContinueSession(a *state.App, sessionID string, startTurn StartTurnFn) {
	CarryOnSession(a, sessionID, "", startTurn)
}

// CarryOnSession 以界面合成续跑指令接着指定会话继续执行，不画成用户气泡（对齐 Electron carryOn）。
// 拒绝以 CauseHuman 直跑 plume.subagents 托管子会话，须统一经 subagents.Module.ResumeTask 受控续跑。
func CarryOnSession(a *state.App, sessionID, prompt string, startTurn StartTurnFn) {
	if a == nil || a.RT.Agent == nil || startTurn == nil {
		return
	}
	view := ResolveSessionView(a, sessionID)
	if view == nil || view.Disposed || view.Id == "" || view.Cancel != nil || view.Loading || view.Truncating || view.Compacting {
		return
	}
	if isManagedSubagentSession(a, view.Id) {
		return
	}
	model, ok := a.ModelForSession(view.Id)
	if !ok {
		return
	}
	startTurn(view, prompt, nil, true, model)
}

// RetryLastTurnFor 从指定会话最近一条用户消息重新发出；拒绝以 CauseHuman 直跑 plume.subagents 托管子会话。
func RetryLastTurnFor(a *state.App, sessionID string, truncateAndRun TruncateAndRunFn) {
	if a == nil || a.RT.Agent == nil || truncateAndRun == nil {
		return
	}
	view := ResolveSessionView(a, sessionID)
	if view == nil || view.Disposed || view.Id == "" || view.Cancel != nil || view.Loading || view.Truncating || view.Compacting {
		return
	}
	if isManagedSubagentSession(a, view.Id) {
		return
	}
	model, ok := a.ModelForSession(view.Id)
	if !ok {
		return
	}
	var lastUser *statetranscript.ChatMessage
	for i := len(view.Messages) - 1; i >= 0; i-- {
		if view.Messages[i].Mine && view.Messages[i].Seq >= 0 {
			lastUser = view.Messages[i]
			break
		}
	}
	if lastUser == nil {
		return
	}
	truncateAndRun(view, lastUser.Seq, lastUser.Text, lastUser.Images, model, lastUser.FileRefs...)
}

// BeginInlineEditFor 让指定会话的目标用户消息在气泡原地切换为内嵌编辑框；托管子智能体会话禁止编辑重发。
func BeginInlineEditFor(a *state.App, sessionID string, msg *statetranscript.ChatMessage) {
	view := ResolveViewForMessage(a, sessionID, msg)
	if view == nil || view.Disposed || view.Cancel != nil || view.Truncating || view.Compacting || msg == nil || !msg.Mine || msg.Seq < 0 {
		return
	}
	if isManagedSubagentSession(a, view.Id) {
		return
	}
	for _, m := range view.Messages {
		m.InlineEditing = false
	}
	msg.InlineEditing = true
	msg.InlineEditDraft = msg.SpokenText()
	msg.InlineEditFocus = true
	if msg.InlineEditHandle != (ui.Element{}) {
		msg.InlineEditHandle.Focus()
	}
	a.ViewSignal(view.Id, view).BumpMeta()
}

// CancelInlineEdit 退出指定消息的原地编辑态并清空临时编辑草稿。
func CancelInlineEdit(msg *statetranscript.ChatMessage) {
	if msg == nil {
		return
	}
	msg.InlineEditing = false
	msg.InlineEditDraft = ""
}

// SubmitInlineEditFor 提交指定会话的用户气泡原地编辑，使用目标会话模型截断重发或弹出连文件撤回确认。
func SubmitInlineEditFor(
	a *state.App,

	sessionID string,
	msg *statetranscript.ChatMessage,
	requestEditResend RequestEditResendFn,
	truncateAndRun TruncateAndRunFn,
) {
	view := ResolveViewForMessage(a, sessionID, msg)
	if a == nil || a.RT.Agent == nil ||
		view == nil || view.Disposed || view.Id == "" ||
		view.Cancel != nil || view.Truncating || view.Compacting ||
		msg == nil || !msg.Mine || msg.Seq < 0 {
		return
	}
	if isManagedSubagentSession(a, view.Id) {
		return
	}
	if _, ok := a.ModelForSession(view.Id); !ok {
		return
	}
	edited := strings.TrimSpace(msg.InlineEditDraft)
	msg.InlineEditing = false
	msg.InlineEditDraft = ""
	a.ViewSignal(view.Id, view).BumpMeta()
	if edited == "" && len(msg.Images) == 0 && len(msg.FileRefs) == 0 {
		return
	}
	outText := deskmedia.RecomposeInlineEditText(a, msg, edited)
	if requestEditResend != nil {
		requestEditResend(a, view.Id, msg, outText, truncateAndRun)
	}
}

// ForkAtMessageFor 从指定会话的目标消息分叉出新会话并切换打开，用户消息分叉时将正文与附件放回新会话草稿。
func ForkAtMessageFor(a *state.App, sessionID string, msg *statetranscript.ChatMessage, openSession func(string), reloadSessions func()) {
	if a == nil || a.RT == nil || a.RT.Data == nil || a.RT.Data.Store == nil {
		return
	}
	view := ResolveViewForMessage(a, sessionID, msg)
	win := a.CurrentWindow()
	if win == nil || view == nil || view.Disposed || view.Id == "" || a.SessionList.PendingDeletes[view.Id] || msg == nil || msg.Seq < 0 || win.Confirms.ForkingSession {
		return
	}
	win.Confirms.ForkingSession = true
	throughSeq := msg.Seq
	var restoreMsg *statetranscript.ChatMessage
	if msg.Mine {
		throughSeq = msg.Seq - 1
		cp := *msg
		cp.Images = append([]llm.Content(nil), msg.Images...)
		cp.FileRefs = append([]llm.FileAttachment(nil), msg.FileRefs...)
		restoreMsg = &cp
	}
	rt, sid := a.RT, view.Id
	// 在主线程取来源此刻的收紧，随分叉一起写成新会话自己的选择；来源还没读到时不定死，新会话会继续实时跟随。
	lock, lockKnown := InheritedPermissionLock(a, sid)
	if !lockKnown {
		lock = ""
	}
	var onForked func(string, string)
	if rt.Ext != nil {
		onForked = rt.Ext.OnSessionForked
	}
	run := func() {
		result, err := forkSession(rt, sid, throughSeq, lock, onForked)
		rt.PostUI(func() {
			defer result.unsubscribe()
			win.Confirms.ForkingSession = false
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.AppForkFailedToast(err.Error()), Type: "error"})
				if result.summary.ID != "" && reloadSessions != nil {
					reloadSessions()
				}
				return
			}
			forked := result.summary
			if result.targetDeleted.Load() || a.SessionList.PendingDeletes[forked.ID] {
				return
			}
			target := a.Views[forked.ID]
			if target != nil && target.Disposed {
				return
			}
			invalid := view.Disposed || a.Views[sid] != view || result.sourceDeleted.Load()
			if rt.LifeCtx != nil && rt.LifeCtx.Err() != nil {
				a.PushToast(ui.Toast{Title: locales.AppForkFailedToast(rt.LifeCtx.Err().Error()), Type: "error"})
				invalid = true
			}
			if invalid {
				if target == nil {
					cleanupForkedOrphan(a, rt, forked.ID, reloadSessions)
				}
				return
			}
			// 重读可能先发布本次分叉。保留已经合并的摘要并继续打开与恢复草稿。
			a.InsertSessionSummary(forked, 0)
			if openSession != nil {
				openSession(forked.ID)
			}
			if restoreMsg != nil {
				draft, atts := deskmedia.RestoreAttachmentsFromMessage(a, restoreMsg)
				if draft != "" || len(atts) > 0 {
					RestoreSessionDraft(a, forked.ID, draft, atts, true)
				}
			}
			a.SidebarSignals().BumpSessions()
			a.ViewSignal(forked.ID, a.Views[forked.ID]).BumpMessages()
		})
	}
	if rt.HasDispatch() {
		rt.Spawn(run)
		return
	}
	run()
}

// 订阅从建库前持续到主线程接管，覆盖创建完成与 UI 回流之间的删除。
type forkResult struct {
	summary                      session.Summary
	sourceDeleted, targetDeleted atomic.Bool
	unsubscribe                  func()
}

func forkSession(
	rt *state.Runtime,
	sid string,
	throughSeq int,
	lock approval.PermissionMode,
	onForked func(string, string),
) (*forkResult, error) {
	store := rt.Data.Store
	ctx := cmp.Or(rt.LifeCtx, context.Background())
	result := &forkResult{}
	var targetID atomic.Value
	remove := store.OnDeleted(func(id string) {
		if id == sid {
			result.sourceDeleted.Store(true)
		}
		if id == targetID.Load() {
			result.targetDeleted.Store(true)
		}
	})
	unregister := rt.OnClose(remove)
	result.unsubscribe = func() {
		unregister()
		remove()
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	forked, err := store.ForkWithPermission(ctx, sid, throughSeq, string(lock))
	if err != nil {
		return result, err
	}
	result.summary = forked
	targetID.Store(forked.ID)
	// 注册目标 ID 前可能已被删除。只有明确的缺行才表示目标已消失。
	if _, err := store.Get(context.Background(), forked.ID); err != nil {
		if errors.Is(err, session.ErrSessionNotFound) {
			result.targetDeleted.Store(true)
			return result, nil
		}
		return result, err
	}
	if !result.targetDeleted.Load() && rt.Data.PromptPresets != nil {
		rt.Data.PromptPresets.ForRequest(forked.ID, sid, true)
	}
	if onForked != nil && !result.sourceDeleted.Load() && !result.targetDeleted.Load() && ctx.Err() == nil {
		onForked(sid, forked.ID)
	}
	return result, nil
}

func cleanupForkedOrphan(a *state.App, rt *state.Runtime, id string, reloadSessions func()) {
	run := func() {
		err := rt.Data.Store.DeleteOrphan(rt.LifeCtx, id)
		if err == nil && rt.Data.PromptPresets != nil {
			rt.Data.PromptPresets.Forget(id)
		}
		rt.PostUI(func() {
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.AppForkFailedToast(err.Error()), Type: "error"})
			} else {
				a.RemoveSessionSummaries(map[string]bool{id: true})
			}
			if reloadSessions != nil {
				reloadSessions()
			}
			a.SidebarSignals().BumpSessions()
		})
	}
	if rt.HasDispatch() {
		rt.Spawn(run)
		return
	}
	run()
}

// ForgetSessionScratchAsync 异步回收被删会话的临时目录、身份预设、文件变更存档、权限覆写与 Agent 运行态。
func ForgetSessionScratchAsync(s *state.App, ids ...string) {
	if s == nil {
		return
	}
	deskmedia.ForgetSessionScratchAsync(s, ids...)
	presets := s.RT.Data.PromptPresets
	fc := s.AgentRuntime.Workflow.FileChanges
	hasFC := fc != nil && fc.Store != nil
	if len(ids) > 0 && (presets != nil || hasFC) {
		copied := append([]string(nil), ids...)
		doneTurn := s.RT.TrackTurn()
		go func() {
			defer doneTurn()
			for _, id := range copied {
				if presets != nil {
					presets.Forget(id)
				}
				if hasFC {
					fc.Store.Forget(id)
				}
			}
		}()
	}
	for _, id := range ids {
		s.AgentRuntime.Workflow.ClearSessionPerm(id)
	}
	if s.RT.Agent != nil {
		for _, id := range ids {
			s.RT.Agent.ForgetSession(id)
		}
	}
}
