// queue_scheduler.go 负责输入框发送调度、斜杠命令与异步扩展触发以及发送/排队入口路由。
package turnctl

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	chatmodelmenu "plume/internal/app/chat/modelmenu"
	deskmedia "plume/internal/app/desktop/media"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/commands"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// Send 以纯文本发送一条当前会话消息。
func (t *Controller) Send(text string) { t.SendMessage(text, nil, "") }

// SendMessage 以文本、附件与可选引用发送当前会话消息。
func (t *Controller) SendMessage(rawText string, atts []state.PendingAttachment, quote string) {
	var qs []state.DraftQuote
	if q := strings.TrimSpace(quote); q != "" {
		qs = []state.DraftQuote{{Text: q}}
	}
	t.SendMessageWithQuotes(rawText, atts, qs)
}

// SubmitComposer 统一处理回车与发送按钮：本地内置命令免模型校验，普通消息按可用态放行。
func (t *Controller) SubmitComposer(raw string, later bool, setText func(string)) {
	a := t.App
	trimmed := strings.TrimSpace(raw)
	if kit.IsLocalBuiltinSlashCommand(trimmed) || turnhost.IsCompactCommandInput(trimmed) {
		t.SendFromComposerCore(raw, later, setText)
		return
	}
	if inv, ok := commands.ParseInvocation(trimmed); ok && a.RT != nil && a.RT.Plugins != nil {
		if (inv.Trigger == '/' && a.RT.Plugins.HasSlashCommand(inv.Name)) ||
			(inv.Trigger == '$' && chatcomposer.HasPluginDollarCommand(a, inv.Name)) {
			t.SendFromComposerCore(raw, later, setText)
			return
		}
	}
	view := a.CurrentView()
	loading := view != nil && view.Loading
	_, hasModel := a.ActiveModel()
	draft, _ := t.Sessions.ActiveDraftStorage()
	if loading || !hasModel || a.RT == nil || a.RT.Agent == nil || draft.HasLoadingAttachments() || (trimmed == "" && len(draft.Attachments) == 0 && len(draft.Quotes) == 0) {
		return
	}
	t.SendFromComposerCore(raw, later, setText)
}

// SendFromComposer 以默认立即/插话模式发送输入框内容。
func (t *Controller) SendFromComposer(text string) { t.SendFromComposerWithMode(text, false) }

// SendFromComposerWithMode 按是否排入本轮之后（later）发送输入框内容。
func (t *Controller) SendFromComposerWithMode(text string, later bool) {
	t.SendFromComposerCore(text, later, nil)
}

// SendFromComposerCore 路由内置斜杠命令、异步命令/技能扩展以及最终消息投递。
func (t *Controller) SendFromComposerCore(text string, later bool, setText func(string)) {
	a := t.App
	if inv, ok := commands.ParseInvocation(strings.TrimSpace(text)); ok && inv.Trigger == '/' {
		switch inv.Name {
		case "clear":
			chatcomposer.ExecuteBuiltinClear(a, t.ChatComposer, inv.Rest, setText)
			return
		case "commands":
			chatcomposer.ExecuteBuiltinManage(a, t.ChatComposer, inv.Rest, setText)
			return
		case "compact":
			t.ExecuteBuiltinCompact(inv.Rest, setText)
			return
		case "plan":
			turnhost.ExecuteSlashPlan(a, inv.Rest, setText, func(fn func(string)) {
				chatcomposer.ClearComposerDraft(a, t.ChatComposer, fn)
			}, func(task string) {
				t.SendFromComposerCore(task, later, setText)
			})
			return
		default:
			if a.RT != nil && a.RT.Plugins != nil && a.RT.Plugins.ExecuteSlashCommand(a.ActiveSessionID(), inv.Name, inv.Rest) {
				chatcomposer.ClearComposerDraft(a, t.ChatComposer, setText)
				return
			}
		}
	}
	if inv, ok := commands.ParseInvocation(strings.TrimSpace(text)); ok && inv.Trigger == '$' &&
		chatcomposer.ExecutePluginDollarCommand(a, a.ActiveSessionID(), inv.Name, inv.Rest) {
		chatcomposer.ClearComposerDraft(a, t.ChatComposer, setText)
		return
	}
	if note, ok := turnhost.ParseAtCompactCommand(strings.TrimSpace(text)); ok {
		t.ExecuteBuiltinCompact(note, setText)
		return
	}
	ac := t.Sessions.ActiveAc()
	if ac.Expanding {
		return
	}
	draft, _ := t.Sessions.ActiveDraftStorage()
	if draft.HasLoadingAttachments() {
		return
	}
	atts := make([]state.PendingAttachment, len(draft.Attachments))
	copy(atts, draft.Attachments)
	qs := make([]state.DraftQuote, len(draft.Quotes))
	copy(qs, draft.Quotes)

	if text != "" {
		snap, needsIO := chatcomposer.CaptureComposerExpandSnapshot(a, text)
		if needsIO && a.RT != nil && a.RT.HasDispatch() {
			ac.Expanding = true
			rt := a.RT
			originAc := ac
			targetID := a.CurrentID
			targetView := a.CurrentView()
			initialInput := draft.Input
			savedRaw := text
			rt.Spawn(func() {
				res := chatcomposer.ExpandComposerTextWithSnapshot(savedRaw, snap)
				rt.Dispatch(func() {
					chatcomposer.FinishAsyncComposerSend(a, t.ChatComposer, originAc, snap.ExtKey, targetID, targetView, initialInput, atts, qs, later, res)
				})
			})
			return
		}
		res := chatcomposer.ExpandComposerTextWithSnapshot(text, snap)
		if res.Scanned {
			chatcomposer.ApplyScannedLocalExtensions(a, snap.ExtKey, res.Cmds, res.Skills)
		}
		if res.ErrMsg != "" {
			a.PushToast(ui.Toast{Title: res.ErrMsg, Type: "error"})
			return
		}
		chatcomposer.ClearComposerDraft(a, t.ChatComposer, setText)
		t.SendMessageToViewWithDelivery(a.CurrentView(), true, res.Text, atts, qs, res.Deliver, later)
		return
	}
	chatcomposer.ClearComposerDraft(a, t.ChatComposer, setText)
	t.SendMessageToViewWithDelivery(a.CurrentView(), true, "", atts, qs, commands.DeliveryDefault, later)
}

// SendMessageWithQuotes 向当前会话发送带多条引用签与附件的消息。
func (t *Controller) SendMessageWithQuotes(rawText string, atts []state.PendingAttachment, quotes []state.DraftQuote) {
	t.SendMessageToView(t.App.CurrentView(), true, rawText, atts, quotes)
}

// SendMessageToView 向指定会话视图发送消息。
func (t *Controller) SendMessageToView(view *state.SessionView, allowCreateDraft bool, rawText string, atts []state.PendingAttachment, quotes []state.DraftQuote) {
	t.SendMessageToViewWithDelivery(view, allowCreateDraft, rawText, atts, quotes, commands.DeliveryDefault, false)
}

// DeliverBackgroundMessageToView 由后台任务/唤醒器在主线程向目标会话投递非人类触发的跟进消息。
func (t *Controller) DeliverBackgroundMessageToView(view *state.SessionView, payload string) {
	t.DeliverBackgroundBatchToView(view, payload, nil)
}

// DeliverBackgroundBatchToView 向目标会话投递携带可选结构化投递元数据（如子智能体回报）的后台消息。
func (t *Controller) DeliverBackgroundBatchToView(view *state.SessionView, payload string, deliveryMeta *session.RecordDeliveryMeta) {
	if view == nil {
		return
	}
	sessionops.MarkBackgroundWakeCause(t.App.RT, view.Id)
	t.sendMessageToViewWithDeliveryCore(view, false, payload, nil, nil, commands.DeliveryFollowUp, false, false, deliveryMeta)
}

// PumpIdleQueueHead 在目标会话空闲时按 FIFO 队首顺序消费下一项排队任务（不抢占队首、不将子会话交办误记为人类触发，且在 StartTurn 拒启时不丢弃队列项）。
func (t *Controller) PumpIdleQueueHead(view *state.SessionView) (string, bool) {
	a := t.App
	if view == nil || view.Cancel != nil || view.Loading || view.Truncating || view.Compacting || view.PendingSendNow != nil || len(view.Queue) == 0 {
		return "", false
	}
	if err := chatmodelmenu.ValidateSessionEngineAvailable(a, view.Id); err != nil {
		return "", false
	}
	model, ok := chatmodelmenu.ModelForSession(a, t.ChatModelMenu, view.Id)
	if !ok || a.RT == nil || a.RT.Agent == nil {
		return "", false
	}
	next := view.Queue[0]
	if next.Origin == "child" || next.Origin == "background" || next.Delivery != nil {
		sessionops.MarkBackgroundWakeCause(a.RT, view.Id)
	} else {
		sessionops.MarkHumanTurnStart(a.RT, view.Id)
	}
	t.startTurnCore(view, next.Text, next.Attachments, false, model, next.Delivery, next.FileRefs...)
	if view.Cancel == nil {
		return "", false
	}
	if len(view.Queue) > 0 && view.Queue[0].ID == next.ID {
		view.Queue = view.Queue[1:]
	}
	if a.RT.Agent != nil && view.Id != "" {
		a.RT.Agent.DeliveryBus().RemoveSteered(view.Id, next.ID)
	}
	t.RemoveQueueItemDB(view.Id, next.ID)
	t.NotifyQueueChanged()
	return next.ID, true
}

// SendMessageToViewWithDelivery 按指定投递语义与排队模式向会话发送人类消息。
func (t *Controller) SendMessageToViewWithDelivery(
	view *state.SessionView,
	allowCreateDraft bool,
	rawText string,
	atts []state.PendingAttachment,
	quotes []state.DraftQuote,
	deliver commands.Delivery,
	later bool,
) {
	t.sendMessageToViewWithDeliveryCore(view, allowCreateDraft, rawText, atts, quotes, deliver, later, true, nil)
}

func (t *Controller) sendMessageToViewWithDeliveryCore(
	view *state.SessionView,
	allowCreateDraft bool,
	rawText string,
	atts []state.PendingAttachment,
	quotes []state.DraftQuote,
	deliver commands.Delivery,
	later bool,
	isHuman bool,
	deliveryMeta *session.RecordDeliveryMeta,
) {
	a := t.App
	outText, images := deskmedia.ComposeOutgoingPayloadWithQuotes(rawText, quotes, atts)
	if outText == "" && len(images) == 0 {
		return
	}
	fileRefs := state.ExtractFileAttachmentRefs(atts)
	targetSessionID := a.CurrentID
	if view != nil {
		targetSessionID = view.Id
	}
	if err := chatmodelmenu.ValidateSessionEngineAvailable(a, targetSessionID); err != nil {
		a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		return
	}
	model, ok := chatmodelmenu.ModelForSession(a, t.ChatModelMenu, targetSessionID)
	if !ok || a.RT == nil || a.RT.Agent == nil {
		return
	}
	if view == nil {
		if !allowCreateDraft {
			return
		}
		view = &state.SessionView{
			GroupExpanded: map[string]bool{},
			QnavHovered:   -1,
		}
		a.Draft = view
		a.Composer.ComposerArriveAt = time.Now()
		a.Composer.ComposerFlightPending = true
	}
	if view.Loading || view.Truncating {
		return
	}
	if view.Compacting {
		a.PushToast(ui.Toast{Title: locales.CompactBusyError(), Type: "error"})
		return
	}

	if view.Cancel != nil {
		if !later && deliver != commands.DeliveryFollowUp {
			if isHuman {
				sessionops.MarkHumanSteer(a.RT, targetSessionID)
			}
			t.EnqueueSteeredToView(view, outText, images, fileRefs...)
			return
		}
		t.enqueueToViewWithDelivery(view, outText, images, deliveryMeta, fileRefs...)
		return
	}

	if isHuman {
		sessionops.MarkHumanTurnStart(a.RT, targetSessionID)
	}

	if len(view.Queue) > 0 && (deliver != commands.DeliverySteer || later) {
		t.enqueueToViewWithDelivery(view, outText, images, deliveryMeta, fileRefs...)
		next := view.Queue[0]
		view.Queue = view.Queue[1:]
		if a.RT.Agent != nil && view.Id != "" {
			a.RT.Agent.DeliveryBus().RemoveSteered(view.Id, next.ID)
		}
		t.RemoveQueueItemDB(view.Id, next.ID)
		t.startTurnCore(view, next.Text, next.Attachments, false, model, next.Delivery, next.FileRefs...)
		return
	}

	t.startTurnCore(view, outText, images, false, model, deliveryMeta, fileRefs...)
}
