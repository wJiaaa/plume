// model_switch_resend.go 实现连接/重试期切换模型的确认弹窗与重发请求。
package modelmenu

import (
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
	var view *state.SessionView
	if st.SessionID == "" {
		view = a.Draft
	} else {
		view = a.Views[st.SessionID]
	}
	if view != nil && view.Disposed || st.SessionID != "" && view == nil {
		return
	}
	if !a.selectModel(st.SessionID, idx, st.SessionID == a.ActiveSessionID()) || view == nil {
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
	if a.host.Resend != nil {
		a.host.Resend(view, resend)
	}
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
