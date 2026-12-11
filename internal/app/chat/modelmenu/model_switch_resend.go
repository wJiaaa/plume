// model_switch_resend.go 实现连接/重试期切换模型的确认弹窗、原位截断重发与衍生子会话遍历。
package modelmenu

import (
	"context"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

func (a *view) confirmModelSwitchAndResend() {
	st := a.Overlays.Confirms.ModelSwitch
	if st == nil {
		return
	}
	a.Overlays.Confirms.ModelSwitch = nil
	a.Signals.Notify(kit.DomainOverlays, kit.DomainComposer)
	idx := a.ModelIndexByID(st.ModelID)
	if idx < 0 {
		return
	}
	if !a.sessionEngineLockFor(st.SessionID).Allows(a.Models[idx]) {
		return
	}
	if st.SessionID == a.ActiveSessionID() {
		a.ModelIdx = idx
	}
	if st.SessionID == "" {
		a.Composer.DraftModelID = st.ModelID
	} else {
		a.persistSessionModelOrEffort(st.SessionID, st.ModelID, "")
	}
	var view *state.SessionView
	if st.SessionID == "" {
		view = a.Draft
	} else {
		view = a.Views[st.SessionID]
	}
	if view == nil {
		return
	}
	// 提取当前轮最后一条用户消息（完整保留文字、图片附件与数据库 seq，避免丢附件或产生重复气泡）。
	var resend *state.PendingModelResend
	for i := len(view.Messages) - 1; i >= 0; i-- {
		msg := view.Messages[i]
		if msg.Mine && (strings.TrimSpace(msg.Text) != "" || len(msg.Images) > 0 || len(msg.FileRefs) > 0) {
			resend = &state.PendingModelResend{
				MsgID:   msg.Id,
				Seq:     msg.Seq,
				Text:    msg.Text,
				Images:  append([]llm.Content(nil), msg.Images...),
				ModelID: st.ModelID,
			}
			break
		}
	}
	if resend == nil {
		if view.Cancel != nil {
			view.Cancel()
		}
		return
	}
	if view.Cancel != nil {
		// 先挂起原位重发载荷再取消旧轮，待 finishReply 确认旧轮收敛后直接截断并按新模型重发。
		view.PendingResend = resend
		view.Cancel()
		return
	}
	a.executeModelResend(view, resend)
}

// executeModelResend 原位截断旧轮的失败/中止消息，再用新模型重新发起该轮请求（不产生重复用户气泡）。
func (a *view) executeModelResend(view *state.SessionView, req *state.PendingModelResend) {
	if view == nil || req == nil || view.Compacting || view.Truncating {
		return
	}
	model, ok := a.modelForSession(view.Id)
	if idx := a.ModelIndexByID(req.ModelID); idx >= 0 {
		model = a.Models[idx]
		ok = true
	}
	if !ok {
		return
	}
	// 刷新最新 seq 并同步提取文件附件元数据：在截断 view.Messages 前完成拷贝，避免丢失纯文件或混合附件。
	var fileRefs []llm.FileAttachment
	for i := len(view.Messages) - 1; i >= 0; i-- {
		msg := view.Messages[i]
		if (req.MsgID != 0 && msg.Id == req.MsgID) || (req.MsgID == 0 && msg.Mine) {
			if req.Seq < 0 && msg.Seq >= 0 {
				req.Seq = msg.Seq
			}
			if len(msg.FileRefs) > 0 {
				fileRefs = append([]llm.FileAttachment(nil), msg.FileRefs...)
			}
			break
		}
	}
	// 截断内存中旧轮用户消息及后续回复的辅助动作（仅在无持久化或 SQLite 截断成功后执行，避免失败时丢失内存状态）。
	trimLastUserTurn := func() {
		cutIdx := len(view.Messages)
		for i := len(view.Messages) - 1; i >= 0; i-- {
			msg := view.Messages[i]
			if (req.MsgID != 0 && msg.Id == req.MsgID) || (req.MsgID == 0 && msg.Mine) {
				cutIdx = i
				break
			}
		}
		view.Messages = view.Messages[:cutIdx]
	}
	if view.Id == "" || (a.RT == nil || a.RT.Data == nil || a.RT.Data.Store == nil) || req.Seq < 0 {
		trimLastUserTurn()
		a.host.StartTurn(view, req.Text, req.Images, false, model, fileRefs...)
		return
	}
	view.Truncating = true
	if a.RT != nil && a.RT.Agent != nil && view.Id != "" {
		a.RT.Agent.DeliveryBus().CancelIdle(view.Id)
	}
	rt := a.RT
	store, update, sid, seq := rt.Data.Store, rt.DispatchFn(), view.Id, req.Seq
	presets, lifeCtx, onTruncated := rt.Data.PromptPresets, rt.LifeCtx, rt.Ext.OnSessionTruncated
	rt.Spawn(func() {
		if lifeCtx != nil && lifeCtx.Err() != nil {
			return
		}
		updated, err := store.TruncateFrom(context.Background(), sid, seq)
		if err == nil && onTruncated != nil && sid != "" {
			onTruncated(sid)
		}
		ctxRec, ctxErr := store.Context(context.Background(), sid)
		if err == nil && updated.MessageCount == 0 && presets != nil {
			presets.Forget(sid)
		}
		if update != nil {
			update(func() {
				view.Truncating = false
				if view.Disposed || a.Views[sid] != view {
					return
				}
				if err != nil {
					a.PushToast(ui.Toast{Title: locales.AppRevertFailedToast(err.Error()), Type: "error"})
					return
				}
				trimLastUserTurn()
				if ctxErr == nil {
					view.CompactionRuns = ctxRec.Runs
					view.ContextEstimate = ctxRec.Estimate
				} else {
					view.CompactionRuns = nil
					view.ContextEstimate = nil
				}
				view.LastStop = updated.Stop
				a.host.ReplaceSessionSummary(updated)
				if a.host.NotifyPopoutWindows != nil {
					a.host.NotifyPopoutWindows()
				}
				a.host.StartTurn(view, req.Text, req.Images, false, model, fileRefs...)
			})
		}
	})
}

func (a *view) buildModelSwitchConfirmDialog() {
	confirmMemo := ui.NewMemoFunc(func() *state.ModelSwitchConfirmState {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.Overlays.Confirms.ModelSwitch
	}, func(x, y *state.ModelSwitchConfirmState) bool {
		return x == y
	})

	c := ui.Current()
	type confirmKey struct {
		st  *state.ModelSwitchConfirmState
		loc string
	}
	ui.DynamicOn(func() confirmKey {
		return confirmKey{st: confirmMemo.Get(), loc: c.Locale()}
	}, func(k confirmKey) {
		st := k.st
		if st == nil {
			return
		}
		m := locales.In(k.loc)
		kit.ConfirmDialog(kit.ConfirmDialogSpec{
			BackdropKey:  "mswitch-backdrop",
			DialogKey:    "mswitch-dialog",
			Width:        400,
			EstHeight:    176,
			Title:        m.ModelSwitchResendTitle(),
			Detail:       m.ModelSwitchResendDetail(st.ModelName),
			CancelKey:    "mswitch-cancel",
			ConfirmKey:   "mswitch-confirm",
			ConfirmLabel: m.ModelSwitchResendConfirm(),
			ConfirmTone:  kit.DialogTonePrimary,
			OnCancel: func() {
				a.Overlays.Confirms.ModelSwitch = nil
				a.Signals.Notify(kit.DomainOverlays)
			},
			OnConfirm: a.confirmModelSwitchAndResend,
		})
	})
}

// sessionDescendants 递归找出所有从 rootID 分叉或派生的后续会话 ID（保持拓扑子代顺序）。
func (a *view) sessionDescendants(rootID string) []string {
	if rootID == "" {
		return nil
	}
	childrenOf := map[string][]string{}
	for _, s := range a.Sessions {
		if pid := s.ParentID(); pid != "" {
			childrenOf[pid] = append(childrenOf[pid], s.ID)
		}
	}
	visited := map[string]bool{rootID: true}
	var out []string
	var walk func(id string)
	walk = func(id string) {
		for _, cid := range childrenOf[id] {
			if visited[cid] {
				continue
			}
			visited[cid] = true
			out = append(out, cid)
			walk(cid)
		}
	}
	walk(rootID)
	return out
}
