// revert_files.go 编排带文件快照预演的异步连文件撤回/编辑重发流程（交付卡撤销见 delivery_undo.go）。
package turnhost

import (
	"context"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	deskmedia "plume/internal/app/desktop/media"
	deskwin "plume/internal/app/desktop/windows"
	"plume/internal/app/shell/turnhost/sessionops"
	sidebarext "plume/internal/app/sidebar/extensions"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/tools"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/infra/locales"
)

// CollectChangeRefsFromSeq 收集指定消息序号起（含）截断区间内的全部文件快照引用与快照 ID。
func CollectChangeRefsFromSeq(view *state.SessionView, fromSeq int) ([]*llm.FileChangeRef, []string) {
	if view == nil {
		return nil, nil
	}
	var refs []*llm.FileChangeRef
	var ids []string
	for _, m := range view.Messages {
		if m == nil || (m.Seq >= 0 && m.Seq < fromSeq) {
			continue
		}
		if m.FileChanges != nil {
			refs = append(refs, m.FileChanges)
			ids = append(ids, m.FileChanges.IDs...)
		}
		for _, tc := range m.ToolCalls {
			if tc == nil || tc.Changes == nil {
				continue
			}
			refs = append(refs, tc.Changes)
			ids = append(ids, tc.Changes.IDs...)
		}
	}
	return refs, ids
}

// RunningCWDs 返回除 excludeSessionID 外所有正在运行的会话、独立后台任务与项目托管脚本的工作目录列表，供同项目运行锁校验。
func RunningCWDs(a *state.App, excludeSessionID string) []string {
	if a == nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(dir string) {
		clean := strings.TrimSpace(dir)
		if clean == "" || seen[clean] {
			return
		}
		seen[clean] = true
		out = append(out, clean)
	}
	for sid, v := range a.Views {
		if sid == excludeSessionID || v == nil || v.Cancel == nil || v.Disposed {
			continue
		}
		add(a.SessionCWD(sid))
	}
	if a.RT != nil && a.RT.Ext != nil && a.RT.Ext.BgJobs != nil {
		for _, job := range a.RT.Ext.BgJobs.ListRunning() {
			if job.CWD != "" {
				add(job.CWD)
			} else if job.SessionID != "" {
				add(a.SessionCWD(job.SessionID))
			}
		}
	}
	for sid, sc := range a.AgentRuntime.RunningScripts {
		if sc == nil {
			continue
		}
		add(a.SessionCWD(sid))
	}
	return out
}

// hasActiveBackgroundWorkForUndo 核验目标会话或与 targetCWD 重叠目录下是否仍有运行中的独立后台任务（含 monitor）或托管项目脚本。
func hasActiveBackgroundWorkForUndo(a *state.App, sessionID, targetCWD string) bool {
	if a == nil {
		return false
	}
	if a.RT != nil && a.RT.Ext != nil && a.RT.Ext.BgJobs != nil {
		for _, job := range a.RT.Ext.BgJobs.ListRunning() {
			if sessionID != "" && job.SessionID == sessionID {
				return true
			}
			jobCWD := strings.TrimSpace(job.CWD)
			if jobCWD == "" && job.SessionID != "" {
				jobCWD = strings.TrimSpace(a.SessionCWD(job.SessionID))
			}
			if targetCWD != "" && jobCWD != "" && filechanges.HasOverlappingRunningSession(targetCWD, []string{jobCWD}) {
				return true
			}
		}
	}
	for sid, sc := range a.AgentRuntime.RunningScripts {
		if sc == nil {
			continue
		}
		if sessionID != "" && sid == sessionID {
			return true
		}
		if scCWD := strings.TrimSpace(a.SessionCWD(sid)); targetCWD != "" && scCWD != "" && filechanges.HasOverlappingRunningSession(targetCWD, []string{scCWD}) {
			return true
		}
	}
	return false
}

// RequestRevertWithFilesFor 按目标 sessionID 处理用户消息撤回：若截断区间包含文件变更则异步预演并弹出双按钮确认框，否则回落到原有快捷撤回。
func RequestRevertWithFilesFor(
	a *state.App,
	sessionID string,
	msg *statetranscript.ChatMessage,
	isLastUser bool,
	fallback func(sessionID string, msg *statetranscript.ChatMessage, isLastUser bool),
) {
	view := sessionops.ResolveViewForMessage(a, sessionID, msg)
	if view == nil || view.Disposed || view.Id == "" || view.Cancel != nil || view.Truncating || view.Compacting || msg == nil || !msg.Mine || msg.Seq < 0 {
		return
	}
	mgr := a.AgentRuntime.Workflow.FileChanges
	refs, ids := CollectChangeRefsFromSeq(view, msg.Seq)
	if mgr == nil || !slices.ContainsFunc(refs, (*llm.FileChangeRef).HasRecord) {
		hintCommandsOutsideGit(a, refs)
		if fallback != nil {
			fallback(view.Id, msg, isLastUser)
		}
		return
	}
	preview := strings.TrimSpace(msg.SpokenText())
	if r := []rune(preview); len(r) > 60 {
		preview = string(r[:60]) + "…"
	}
	cwd := a.SessionCWD(view.Id)
	st := &statewf.RevertWithFilesState{
		SessionID:   view.Id,
		WindowID:    a.ResolveConfirmWindowID(view.Id),
		CWD:         cwd,
		Seq:         msg.Seq,
		Preview:     preview,
		RestoreText: msg.Text,
		ChangeIDs:   ids,
		Checking:    true,
	}
	a.AgentRuntime.Workflow.RevertModal = st
	a.AgentRuntime.Workflow.BumpRevertModal()
	computeRevertPlanAsync(a, mgr, st, refs)
}

// RequestEditResendWithFilesFor 按目标 sessionID 处理行内编辑重发：使用目标会话模型，有文件变更先弹双按钮确认框，否则直接截断重发。
func RequestEditResendWithFilesFor(
	a *state.App,
	h *Host,
	sessionID string,
	msg *statetranscript.ChatMessage,
	editedText string,
	fallback func(view *state.SessionView, fromSeq int, text string, images []llm.Content, model pane.ComposerModel, fileRefs ...llm.FileAttachment),
) {
	view := sessionops.ResolveViewForMessage(a, sessionID, msg)
	if a == nil || a.RT.Agent == nil ||
		view == nil || view.Disposed || view.Id == "" ||
		view.Cancel != nil || view.Truncating || view.Compacting ||
		msg == nil || !msg.Mine || msg.Seq < 0 {
		return
	}
	model, ok := a.ModelForSession(view.Id)
	if !ok {
		return
	}
	mgr := a.AgentRuntime.Workflow.FileChanges
	refs, ids := CollectChangeRefsFromSeq(view, msg.Seq)
	if mgr == nil || !slices.ContainsFunc(refs, (*llm.FileChangeRef).HasRecord) {
		hintCommandsOutsideGit(a, refs)
		if fallback != nil {
			fallback(view, msg.Seq, editedText, msg.Images, model, msg.FileRefs...)
		}
		return
	}
	cwd := a.SessionCWD(view.Id)
	st := &statewf.RevertWithFilesState{
		SessionID:      view.Id,
		WindowID:       a.ResolveConfirmWindowID(view.Id),
		CWD:            cwd,
		Seq:            msg.Seq,
		IsEditResend:   true,
		EditedText:     editedText,
		EditedImages:   append([]llm.Content(nil), msg.Images...),
		EditedFileRefs: append([]llm.FileAttachment(nil), msg.FileRefs...),
		ChangeIDs:      ids,
		Checking:       true,
	}
	a.AgentRuntime.Workflow.RevertModal = st
	a.AgentRuntime.Workflow.BumpRevertModal()
	computeRevertPlanAsync(a, mgr, st, refs)
}

// hintCommandsOutsideGit 在没有文件可退、但命令在没有 Git 的目录里跑过时说明一句；有文件可退时由确认框里的同一句话说明。
func hintCommandsOutsideGit(a *state.App, refs []*llm.FileChangeRef) {
	if slices.ContainsFunc(refs, func(r *llm.FileChangeRef) bool { return r != nil && r.NoGit }) {
		a.PushToast(ui.Toast{Title: locales.RevertNoGitHint(), Type: "info"})
	}
}

func computeRevertPlanAsync(a *state.App, mgr *filechanges.Manager, st *statewf.RevertWithFilesState, refs []*llm.FileChangeRef) {
	if !a.RT.HasDispatch() {
		st.Plan = mgr.ComputeRevertPlan(st.SessionID, st.CWD, refs)
		st.Checking = false
		a.AgentRuntime.Workflow.BumpRevertModal()
		return
	}
	update := a.RT.Dispatch
	sid, cwd := st.SessionID, st.CWD
	refsCopy := append([]*llm.FileChangeRef(nil), refs...)
	if !a.RT.TrySpawn(func() {
		plan := mgr.ComputeRevertPlan(sid, cwd, refsCopy)
		update(func() {
			if a.AgentRuntime.Workflow.RevertModal != st {
				return
			}
			st.Plan = plan
			st.Checking = false
			a.AgentRuntime.Workflow.BumpRevertModal()
		})
	}) {
		st.Checking = false
		a.AgentRuntime.Workflow.BumpRevertModal()
	}
}

// ExecuteRevertWithFiles 严格按「先实测并全有或全无退回文件 -> 再截断会话记录 -> 最后确认更新界面与刷新面板」顺序执行。
func ExecuteRevertWithFiles(
	a *state.App,
	h *Host,
	undoFiles bool,
	startTurn sessionops.StartTurnFn,
) {
	st := a.AgentRuntime.Workflow.RevertModal
	if st == nil || st.Checking || st.Submitting {
		return
	}
	view := a.Views[st.SessionID]
	if view == nil || view.Disposed || view.Cancel != nil || view.Truncating || view.Compacting || a.RT.Data.Store == nil {
		a.AgentRuntime.Workflow.RevertModal = nil
		a.AgentRuntime.Workflow.BumpRevertModal()
		return
	}
	st.Submitting = true
	view.Truncating = true
	a.AgentRuntime.Workflow.BumpRevertModal()
	a.ViewSignal(st.SessionID, view).BumpRunning()

	if a.RT.Agent != nil && st.SessionID != "" {
		a.RT.Agent.DeliveryBus().CancelIdle(st.SessionID)
	}
	// 重新从视图收集最新快照 ID，并在后台执行实时核验与原子退回，绝不盲信预演结果。
	_, liveIDs := CollectChangeRefsFromSeq(view, st.Seq)
	if len(liveIDs) == 0 {
		liveIDs = append([]string(nil), st.ChangeIDs...)
	}
	runningCWDs := RunningCWDs(a, st.SessionID)
	mgr := a.AgentRuntime.Workflow.FileChanges
	rt := a.RT
	dataDir := a.DataDir
	store := rt.Data.Store
	presets := rt.Data.PromptPresets
	lifeCtx := rt.LifeCtx
	onTruncated := rt.Ext.OnSessionTruncated
	sid, cwd, seq := st.SessionID, st.CWD, st.Seq
	isEdit := st.IsEditResend
	editedText := st.EditedText
	editedImages := append([]llm.Content(nil), st.EditedImages...)
	editedFileRefs := append([]llm.FileAttachment(nil), st.EditedFileRefs...)
	restoreFallback := st.RestoreText

	run := func(async bool) {
		if lifeCtx != nil && lifeCtx.Err() != nil {
			return
		}
		var undoErr, truncErr error
		var restored []string
		var updated session.Summary
		var ctxRec session.ContextRecord
		commitTrunc := func() error {
			var cerr error
			updated, cerr = store.TruncateFrom(context.Background(), sid, seq)
			if cerr != nil {
				truncErr = cerr
				return cerr
			}
			ctxRec, _ = store.Context(context.Background(), sid)
			if updated.MessageCount == 0 && presets != nil {
				presets.Forget(sid)
			}
			return nil
		}
		if undoFiles && mgr != nil && len(liveIDs) > 0 {
			// 在单次独占撤销锁保护内完成「磁盘回滚 -> 截断数据库 -> 失败则同锁逆序补偿」，彻底消除无锁窗口与静默吞错。
			var err error
			if restored, err = mgr.UndoFilesWithCommit(sid, cwd, liveIDs, runningCWDs, commitTrunc); err != nil {
				if truncErr != nil {
					truncErr = err
					log.Printf("plume: revert truncate+rollback error for session %q: %v", sid, err)
				} else {
					undoErr = err
				}
			}
		} else if err := commitTrunc(); err != nil {
			log.Printf("plume: revert truncate error for session %q: %v", sid, err)
		}
		if undoErr == nil && truncErr == nil && undoFiles && len(restored) > 0 {
			tools.InvalidateSessionPaths(dataDir, sid, restored)
		}
		if undoErr == nil && truncErr == nil && onTruncated != nil && sid != "" {
			onTruncated(sid)
		}
		apply := func() {
			view.Truncating = false
			st.Submitting = false
			if view.Disposed || a.Views[sid] != view {
				if a.AgentRuntime.Workflow.RevertModal == st {
					a.AgentRuntime.Workflow.RevertModal = nil
				}
				a.AgentRuntime.Workflow.BumpRevertModal()
				a.ViewSignal(sid, view).BumpRunning()
				return
			}
			if undoErr != nil {
				a.PushToast(ui.Toast{Title: locales.FileUndoFailedToast(undoErr.Error()), Type: "error"})
				// 异步重新预演更新弹窗中受阻原因，绝不在主线程同步读盘，也不关闭弹窗方便用户选择「仅撤回消息」。
				refs, ids := CollectChangeRefsFromSeq(view, seq)
				st.ChangeIDs = ids
				if mgr != nil {
					st.Checking = true
					computeRevertPlanAsync(a, mgr, st, refs)
				}
				a.AgentRuntime.Workflow.BumpRevertModal()
				a.ViewSignal(sid, view).BumpRunning()
				return
			}
			if truncErr != nil {
				a.PushToast(ui.Toast{Title: locales.AppRevertFailedToast(truncErr.Error()), Type: "error"})
				a.AgentRuntime.Workflow.BumpRevertModal()
				a.ViewSignal(sid, view).BumpRunning()
				return
			}
			if a.AgentRuntime.Workflow.RevertModal == st {
				a.AgentRuntime.Workflow.RevertModal = nil
			}
			kept := make([]*statetranscript.ChatMessage, 0, len(view.Messages))
			var targetMsg *statetranscript.ChatMessage
			for _, m := range view.Messages {
				if m.Seq == seq {
					targetMsg = m
				}
				if m.Seq >= 0 && m.Seq < seq {
					kept = append(kept, m)
				}
			}
			view.Messages = kept
			view.NativeUI.PruneFromSeq(seq)
			sessionops.ApplyTruncatedHistory(a, view, updated, ctxRec)
			view.RebuildEnvProjection()
			a.AgentRuntime.Workflow.EnsureInit()
			a.AgentRuntime.Workflow.Delivery.Bump()
			if undoFiles {
				if h != nil && h.OnWorkspaceMutated != nil {
					h.OnWorkspaceMutated(cwd, restored...)
				}
				refreshAfterDiskChange(a, h, cwd)
			}
			if isEdit {
				if model, ok := a.ModelForSession(sid); ok && startTurn != nil && view.Cancel == nil {
					startTurn(view, editedText, editedImages, false, model, editedFileRefs...)
				}
			} else {
				restoredDraft, restoredAtts := deskmedia.RestoreAttachmentsFromMessage(a, targetMsg)
				if targetMsg == nil {
					restoredDraft = restoreFallback
				}
				sessionops.RestoreSessionDraft(a, sid, restoredDraft, restoredAtts, true)
			}
			a.SidebarSignals().BumpSessions()
			a.AgentRuntime.Workflow.BumpRevertModal()
			sig := a.ViewSignal(sid, view)
			sig.BumpRunning()
			sig.BumpMessages()
			sig.BumpMeta()
			deskwin.NotifyPopoutWindows(a)
		}
		if async {
			rt.Dispatch(apply)
			return
		}
		apply()
	}
	if !rt.HasDispatch() {
		run(false)
		return
	}
	rt.Spawn(func() { run(true) })
}

func syncExtensionsHub(s *state.App, th *Host) {
	if s == nil {
		return
	}
	if hub := th.ExtensionsHub(); hub != nil {
		sidebarext.SyncHubState(hub)
	}
	s.PluginsSignals().BumpExtHub()
}

func cancelSessionElicitation(s *state.App, sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if s == nil || sid == "" || len(s.AgentRuntime.Approvals()) == 0 {
		return
	}
	removed := s.AgentRuntime.RemoveApprovalsWhere(func(pa *state.PendingApproval) bool {
		if pa != nil && pa.Kind == statewf.RequestKindElicitation && pa.Req.SessionID == sid {
			pa.SettleOnce.Do(func() {
				pa.Answering = true
				if pa.Elicit != nil {
					pa.Elicit.Cancel()
				}
			})
			s.ClearCollapsedApprovalID(pa.Req.ID)
			return true
		}
		return false
	})
	if removed == 0 {
		return
	}
	s.SyncHumanWaitMetrics(sid, time.Now())
	s.ViewSignal(sid, s.Views[sid]).BumpRunning()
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
