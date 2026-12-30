// human_request.go 编排非审批人工请求通道（ask_user 统一 5 分钟超时与直回结算、submit_plan 30 分钟、MCP Elicitation 统一浮卡结算）、计划开关与选择卡动作。
package turnhost

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	deskwin "plume/internal/app/desktop/windows"
	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/commands"
	"plume/internal/core/session"
	"plume/internal/core/workspace/approval"
	"plume/internal/infra/locales"
)

// AskUserTimeout 为全场景 ask_user 提问卡的默认自动推进等待时长（5 分钟，测试可覆写）。
var AskUserTimeout = workflow.DefaultAskUserTimeout

// HumanRequestTimeout 为 submit_plan 等计划审核类非审批通道的默认超时时间（30 分钟，测试可覆写）。
var HumanRequestTimeout = 30 * time.Minute

const maxAskMetaBytes = 16 * 1024

// BuildHumanRequester 构造独立于权限审批的非审批人工请求入口，绕过权限模式、永久授权与审批钩子：
//   - ask_user：全档位（ask/auto/bypass）与全会话统一 5 分钟超时，到期自动按推荐推进；
//   - submit_plan：保留 30 分钟计划审阅超时。
func BuildHumanRequester(a *state.App, h *Host, sessionID string) workflow.HumanRequester {
	return func(ctx context.Context, req workflow.HumanRequest) (workflow.HumanResponse, error) {
		if a == nil || !a.RT.HasDispatch() {
			return workflow.HumanResponse{Declined: true}, nil
		}
		if req.SessionID == "" {
			req.SessionID = sessionID
		}
		respCh := make(chan workflow.HumanResponse, 1)

		kind := statewf.RequestKindQuestion
		timeout := HumanRequestTimeout
		if req.Kind == workflow.HumanKindQuestion {
			timeout = AskUserTimeout
			if timeout <= 0 {
				timeout = workflow.DefaultAskUserTimeout
			}
		} else if timeout <= 0 {
			timeout = 30 * time.Minute
		}

		var askPayload *workflow.AskUserInput
		var askMeta json.RawMessage
		var planPayload *statewf.PlanPayload
		if req.Kind == workflow.HumanKindPlan {
			kind = statewf.RequestKindPlan
			var pp statewf.PlanPayload
			if len(req.Payload) > 0 && json.Unmarshal(req.Payload, &pp) == nil {
				planPayload = &pp
			}
		} else if len(req.Payload) > 0 {
			ap, meta := decodeHumanAskPayload(req.Payload)
			if ap != nil {
				if strings.TrimSpace(req.Title) == "" && len(ap.Questions) > 0 {
					req.Title = strings.TrimSpace(ap.Questions[0].Question)
				}
				askPayload = ap
				askMeta = meta
			}
		}
		reqCopy := req
		err := enqueueAfterReplyReveal(ctx, a, a.RT.Dispatch, reqCopy.SessionID, func() {
			now := time.Now()
			a.AgentRuntime.Workflow.EnsureInit()
			reqToolName := strings.TrimSpace(reqCopy.ToolName)
			if reqToolName == "" {
				reqToolName = string(reqCopy.Kind)
			}
			pa := &state.PendingApproval{
				Kind: kind, HumanReq: &reqCopy, HumanRespCh: respCh,
				AskPayload: askPayload, AskMeta: askMeta, PlanPayload: planPayload, ExpiresAt: now.Add(timeout),
				Req: agent.ApprovalRequest{ID: reqCopy.ID, CallID: reqCopy.CallID, SessionID: reqCopy.SessionID, Title: reqCopy.Title, ToolName: reqToolName},
			}
			a.AgentRuntime.Approvals = append(a.AgentRuntime.Approvals, pa)
			a.SyncHumanWaitMetrics(reqCopy.SessionID, now)
			if kind == statewf.RequestKindPlan && planPayload != nil {
				a.AgentRuntime.Workflow.PlanReviews[reqCopy.ID] = &statewf.PlanReviewState{SessionID: reqCopy.SessionID, RequestID: reqCopy.ID}
				mName, pID := "", ""
				if mdl, ok := a.ModelForSession(reqCopy.SessionID); ok {
					mName, pID = mdl.Name, mdl.ProviderID
				} else if mdl, ok := a.ActiveModel(); ok {
					mName, pID = mdl.Name, mdl.ProviderID
				}
				a.AgentRuntime.Workflow.Plans.LoadDraftFromPayload(reqCopy.SessionID, reqCopy.ID, mName, pID, planPayload)
				a.AgentRuntime.Workflow.BumpPlanModeRev()
			}
			a.BumpApprovals()
			a.ViewSignal(reqCopy.SessionID, a.Views[reqCopy.SessionID]).BumpRunning()
			title := locales.NotifyDesktopQuestionTitle()
			if kind == statewf.RequestKindPlan {
				title = locales.NotifyDesktopPlanTitle()
			}
			dedupKey := strings.TrimSpace(reqCopy.CallID)
			if dedupKey == "" {
				dedupKey = strings.TrimSpace(reqCopy.ID)
			}
			a.NotifyApprovalDesktop(reqCopy.SessionID, dedupKey, title, strings.TrimSpace(reqCopy.Title))
			deskwin.NotifyPopoutWindows(a)
		})
		if err != nil {
			return workflow.HumanResponse{}, err
		}

		timer := time.NewTimer(timeout)
		defer timer.Stop()
		select {
		case resp := <-respCh:
			return resp, nil
		case <-timer.C:
			removePendingHumanRequest(a, h, req.ID)
			return workflow.HumanResponse{Expired: true}, nil
		case <-ctx.Done():
			removePendingHumanRequest(a, h, req.ID)
			return workflow.HumanResponse{}, ctx.Err()
		}
	}
}

func decodeHumanAskPayload(raw json.RawMessage) (*workflow.AskUserInput, json.RawMessage) {
	var env struct {
		workflow.AskUserInput
		Meta json.RawMessage `json:"meta,omitempty"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, nil
	}
	in := env.AskUserInput
	if in.Action != nil && in.Action.DisplayHost() == "" {
		in.Action = nil
	}
	var meta json.RawMessage
	if trimmed := bytes.TrimSpace(env.Meta); len(trimmed) > 0 && len(trimmed) <= maxAskMetaBytes && !bytes.Equal(trimmed, []byte("null")) {
		meta = append(json.RawMessage(nil), trimmed...)
	}
	return &in, meta
}

func removePendingHumanRequest(a *state.App, h *Host, id string) {
	if a == nil || !a.RT.HasDispatch() {
		return
	}
	a.RT.Dispatch(func() {
		reqSID := ""
		for i, pa := range a.AgentRuntime.Approvals {
			if pa.Req.ID != id {
				continue
			}
			reqSID = pa.Req.SessionID
			pa.SettleOnce.Do(func() { pa.Answering = true })
			a.AgentRuntime.Approvals = append(a.AgentRuntime.Approvals[:i], a.AgentRuntime.Approvals[i+1:]...)
			a.SyncHumanWaitMetrics(reqSID, time.Now())
			a.ClearCollapsedApprovalID(id)
			if h != nil && h.CleanupRequestCard != nil {
				h.CleanupRequestCard(id)
			}
			break
		}
		delete(a.AgentRuntime.Workflow.PlanReviews, id)
		if reqSID != "" {
			a.AgentRuntime.Workflow.Plans.ClearRequestID(reqSID, id)
		}
		a.BumpApprovals()
		a.AgentRuntime.Workflow.BumpPlanModeRev()
		if reqSID != "" {
			a.ViewSignal(reqSID, a.Views[reqSID]).BumpRunning()
		}
		deskwin.NotifyPopoutWindows(a)
	})
}

// ResolveAskUser 将用户在 ask_user 卡片或对话直回上的纯单轨作答送回等待中的工具协程。
func ResolveAskUser(a *state.App, h *Host, id string, reply workflow.AskUserReply) {
	raw, _ := json.Marshal(reply)
	_ = settleHumanRequest(a, h, id, workflow.HumanResponse{
		Payload:  raw,
		Declined: reply.Outcome == workflow.AskOutcomeDismissed,
		Expired:  reply.Outcome == workflow.AskOutcomeExpired,
	})
}

// TryAnswerPendingQuestionFromChat 在 UI 主线程尝试用用户在聊天输入框直发的纯文本结算当前窗格绑定会话的队首 ask_user 卡片：
// 严格匹配 pa.Req.SessionID == sid（绝不误答冒泡子会话），显式排除已挂起 choices OutcomeReply，并经 SettleOnce 保证与点卡/取消互斥。
func TryAnswerPendingQuestionFromChat(a *state.App, h *Host, sessionID, text string) bool {
	sid := strings.TrimSpace(sessionID)
	msg := strings.TrimSpace(text)
	if a == nil || sid == "" || msg == "" {
		return false
	}
	if a.AgentRuntime.Workflow.PendingOutcomeReply != nil && a.AgentRuntime.Workflow.PendingOutcomeReply[sid] != nil {
		return false
	}
	for _, pa := range a.AgentRuntime.Approvals {
		if pa == nil || pa.Kind != statewf.RequestKindQuestion || pa.Answering || pa.Req.SessionID != sid {
			continue
		}
		reply := workflow.AskUserReply{
			Outcome:     workflow.AskOutcomeRepliedInChat,
			ChatMessage: msg,
		}
		raw, _ := json.Marshal(reply)
		return settleHumanRequest(a, h, pa.Req.ID, workflow.HumanResponse{Payload: raw})
	}
	return false
}

// ResolveElicitation 在 UI 主线程一次性结算统一浮卡槽位中的 MCP Elicitation 表单项（由卡片校验通过后调用）。
func ResolveElicitation(a *state.App, h *Host, id string, ans mcp.ElicitAnswer) error {
	if a == nil {
		return nil
	}
	for i, pa := range a.AgentRuntime.Approvals {
		if pa == nil || pa.Req.ID != id || pa.Kind != statewf.RequestKindElicitation {
			continue
		}
		settled := false
		pa.SettleOnce.Do(func() {
			pa.Answering = true
			settled = true
		})
		if !settled {
			return nil
		}
		a.AgentRuntime.Approvals = append(a.AgentRuntime.Approvals[:i], a.AgentRuntime.Approvals[i+1:]...)
		a.SyncHumanWaitMetrics(pa.Req.SessionID, time.Now())
		a.ClearCollapsedApprovalID(id)
		if h != nil && h.CleanupRequestCard != nil {
			h.CleanupRequestCard(id)
		}
		var err error
		if pa.Elicit != nil {
			err = pa.Elicit.Resolve(ans)
		}
		a.BumpApprovals()
		a.ViewSignal(pa.Req.SessionID, a.Views[pa.Req.SessionID]).BumpRunning()
		deskwin.NotifyPopoutWindows(a)
		return err
	}
	return nil
}

// ResolvePlanApproval 将用户在计划审批卡上的决策（接受/自动/新会话/修订/拒绝）送回等待中的 submit_plan。
func ResolvePlanApproval(a *state.App, h *Host, id string, reply statewf.PlanReply) {
	stewardActive := false
	if a != nil {
		for _, pending := range a.AgentRuntime.Approvals {
			if pending != nil && pending.Req.ID == id {
				stewardActive = a.IsSessionStewardActive(pending.Req.SessionID)
				break
			}
		}
	}
	if stewardActive && reply.EnableAuto {
		// Steward 代管期间禁止通过计划审批永久切换为全自动执行模式。
		reply.EnableAuto = false
	}
	if a != nil && reply.Accept && reply.Handoff && reply.EnableAuto {
		applyHandoffEnableAutoOverride(a, h, id)
	}
	if a != nil && a.AgentRuntime.Workflow.PlanReviews != nil {
		delete(a.AgentRuntime.Workflow.PlanReviews, id)
	}
	if a != nil && a.AgentRuntime.Workflow.Plans != nil {
		var reqSID string
		for _, pa := range a.AgentRuntime.Approvals {
			if pa != nil && pa.Req.ID == id && pa.Req.SessionID != "" {
				reqSID = pa.Req.SessionID
				break
			}
		}
		if reqSID != "" {
			act := reply.ResolvedAction()
			switch {
			case reply.Expired || act == workflow.PlanDecisionDecline:
				a.AgentRuntime.Workflow.Plans.DismissDraft(reqSID, id)
			case act == workflow.PlanDecisionKeepPlanning:
				a.AgentRuntime.Workflow.Plans.ConsumeRequestID(reqSID, id)
			case act == workflow.PlanDecisionApprove:
				if reply.Handoff {
					a.AgentRuntime.Workflow.Plans.DismissDraft(reqSID, id)
				} else {
					a.AgentRuntime.Workflow.Plans.ApproveIfDraft(reqSID)
				}
			}
		}
	}
	raw, _ := json.Marshal(reply)
	settleHumanRequest(a, h, id, workflow.HumanResponse{Payload: raw, Declined: reply.Declined, Expired: reply.Expired})
}

func applyHandoffEnableAutoOverride(a *state.App, h *Host, reqID string) {
	var sid string
	for _, pa := range a.AgentRuntime.Approvals {
		if pa != nil && pa.Req.ID == reqID {
			sid = strings.TrimSpace(pa.Req.SessionID)
			break
		}
	}
	if sid == "" {
		return
	}
	cwd := a.SessionCWD(sid)
	if cfg, ok := a.ProjectCfgFor(cwd); ok && strings.EqualFold(strings.TrimSpace(cfg.PermissionMode), string(agent.PermissionAsk)) {
		return
	}
	if sessionops.ResolveSessionPermission(a, sid).Mode == agent.PermissionAsk {
		var onApplied func(string, bool)
		if h != nil && h.OnSessionPermissionApplied != nil {
			cb := h.OnSessionPermissionApplied
			onApplied = func(targetSID string, _ bool) { cb(targetSID) }
		}
		sessionops.SetSessionPermissionAsync(a, sid, approval.PermissionAuto, onApplied)
	}
}

func settleHumanRequest(a *state.App, h *Host, id string, resp workflow.HumanResponse) bool {
	if a == nil {
		return false
	}
	for i, pa := range a.AgentRuntime.Approvals {
		if pa.Req.ID != id {
			continue
		}
		settled := false
		pa.SettleOnce.Do(func() {
			pa.Answering = true
			settled = true
		})
		if !settled {
			return false
		}
		a.AgentRuntime.Approvals = append(a.AgentRuntime.Approvals[:i], a.AgentRuntime.Approvals[i+1:]...)
		a.SyncHumanWaitMetrics(pa.Req.SessionID, time.Now())
		a.ClearCollapsedApprovalID(id)
		if h != nil && h.CleanupRequestCard != nil {
			h.CleanupRequestCard(id)
		}
		resp.AnsweredBy = pa.AnsweredBy
		if pa.HumanRespCh != nil {
			select {
			case pa.HumanRespCh <- resp:
			default:
			}
		}
		a.BumpApprovals()
		if pa.Kind == statewf.RequestKindPlan {
			a.AgentRuntime.Workflow.BumpPlanModeRev()
		}
		a.ViewSignal(pa.Req.SessionID, a.Views[pa.Req.SessionID]).BumpRunning()
		notifyPopoutWindows(a)
		return true
	}
	return false
}

// SendChoiceCardMessageFor 按显式目标会话处理决策选择卡点击发送（对齐 Electron ChoiceCard.pick）：
// 严格定位 a.Views[sessionID] 与 ModelForSession(sessionID)，运行中同样支持经 SendMessageToViewWithDelivery 正常排队发送；
// 当 reply 非空时自动维护 PendingOutcomeReply，并在发送前校验失败或未入队时清理该暂存状态与瞬时 picking 状态。
func SendChoiceCardMessageFor(a *state.App, h *Host, sessionID, cardKey, text string, reply *workflow.OutcomeReply) {
	if a == nil || strings.TrimSpace(text) == "" {
		return
	}
	a.AgentRuntime.Workflow.EnsureInit()
	resolvedSID := cmp.Or(strings.TrimSpace(sessionID), a.ActiveSessionID())
	nowMs := time.Now().UnixMilli()
	if prev, ok := a.AgentRuntime.Workflow.ChoicePicking[cardKey]; ok && prev.StartedAt > 0 && nowMs-prev.StartedAt < 1000 && prev.Send == text {
		return
	}
	view := sessionops.ResolveSessionView(a, resolvedSID)
	if view == nil || view.Disposed || a.RT.Agent == nil || view.Loading || view.Truncating || view.Compacting || h == nil || h.SendMessageToViewWithDelivery == nil {
		delete(a.AgentRuntime.Workflow.ChoicePicking, cardKey)
		a.AgentRuntime.Workflow.ChoiceError[cardKey] = locales.ChoiceCardSendFailed()
		a.ViewSignal(resolvedSID, view).BumpMeta()
		return
	}
	targetSID := strings.TrimSpace(resolvedSID)
	if targetSID == "" {
		targetSID = view.Id
	}
	if a.IsSessionStewardActive(targetSID) {
		delete(a.AgentRuntime.Workflow.ChoicePicking, cardKey)
		a.ViewSignal(targetSID, view).BumpMeta()
		return
	}
	if _, ok := a.ModelForSession(targetSID); !ok {
		delete(a.AgentRuntime.Workflow.ChoicePicking, cardKey)
		a.AgentRuntime.Workflow.ChoiceError[cardKey] = locales.ChoiceCardNoModel()
		a.ViewSignal(targetSID, view).BumpMeta()
		return
	}
	delete(a.AgentRuntime.Workflow.ChoiceError, cardKey)
	pick := a.AgentRuntime.Workflow.ChoicePicking[cardKey]
	if pick.Label == "" {
		pick.Label = strings.TrimSpace(text)
	}
	pick.Send = text
	pick.StartedAt = nowMs
	pick.SeenRun = view.Cancel != nil
	pick.SettleAt = 0
	a.AgentRuntime.Workflow.ChoicePicking[cardKey] = pick
	a.ViewSignal(targetSID, view).BumpMeta()
	if reply != nil {
		a.AgentRuntime.Workflow.SetPendingOutcomeReply(targetSID, reply)
	}
	if !h.SendMessageToViewWithDelivery(view, false, text, nil, nil, commands.DeliveryDefault, false) {
		if reply != nil {
			a.AgentRuntime.Workflow.ClearPendingOutcomeReply(targetSID)
		}
		delete(a.AgentRuntime.Workflow.ChoicePicking, cardKey)
		a.ViewSignal(targetSID, view).BumpMeta()
	}
}

// DismissChoiceCard 持久隐藏当前会话中的指定选择卡（支持多卡集合并经串行落盘通道写入 sessions.context）。
func DismissChoiceCard(a *state.App, sessionID, cardKey string) {
	if a == nil || strings.TrimSpace(cardKey) == "" {
		return
	}
	a.AgentRuntime.Workflow.EnsureInit()
	merged := appendDismissedChoiceKey(a.AgentRuntime.Workflow.ChoiceDismissed[sessionID], cardKey)
	a.AgentRuntime.Workflow.ChoiceDismissed[sessionID] = merged
	a.ViewSignal(sessionID, a.Views[sessionID]).BumpMeta()
	PersistSessionContextAsync(a.RT, sessionID, func(cur *session.ContextRecord) {
		cur.DismissedChoiceCard = appendDismissedChoiceKey(cur.DismissedChoiceCard, cardKey)
	})
}

func appendDismissedChoiceKey(existing, key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return existing
	}
	if existing == "" {
		return key
	}
	for _, part := range strings.Split(existing, ",") {
		if strings.TrimSpace(part) == key {
			return existing
		}
	}
	return existing + "," + key
}

// SendNativeUIMessage 将 ```ui 原生界面块按钮触发的文本发送到目标会话：
// 发给模型的 modelText 附带 <interface-values>，用户气泡展示由 startTurn / NewQueueItem 自动剥离为干净 displayText。
func SendNativeUIMessage(a *state.App, h *Host, sessionID, _ string, displayText, modelText string) bool {
	if a == nil {
		return false
	}
	payload := strings.TrimSpace(modelText)
	if payload == "" {
		payload = strings.TrimSpace(displayText)
	}
	if payload == "" {
		return false
	}
	view := sessionops.ResolveSessionView(a, sessionID)
	host := h.orEmpty()
	if view == nil || view.Disposed || a.RT == nil || a.RT.Agent == nil || view.Loading || view.Truncating || view.Compacting || host.SendMessageToViewWithDelivery == nil {
		a.PushToast(ui.Toast{Title: locales.ChoiceCardSendFailed(), Type: "warning"})
		return false
	}
	targetSID := strings.TrimSpace(sessionID)
	if targetSID == "" {
		targetSID = view.Id
	}
	if _, ok := a.ModelForSession(targetSID); !ok {
		a.PushToast(ui.Toast{Title: locales.ChoiceCardNoModel(), Type: "warning"})
		return false
	}
	return host.SendMessageToViewWithDelivery(view, false, payload, nil, nil, commands.DeliveryDefault, false)
}

// SaveNativeUIState 经 Runtime.DBWriter 串行队列单调落盘 ```ui 交互状态，
// 防止快速连续交互时旧写盘协程后发先至覆写新状态，并纳入 Runtime.Close 退出排空。
func SaveNativeUIState(a *state.App, sessionID, blockKey string, stateJSON json.RawMessage) {
	if a == nil || a.RT == nil || a.RT.Data == nil || a.RT.Data.Store == nil || strings.TrimSpace(sessionID) == "" || strings.TrimSpace(blockKey) == "" {
		return
	}
	store := a.RT.Data.Store
	sid := strings.TrimSpace(sessionID)
	key := strings.TrimSpace(blockKey)
	copied := append(json.RawMessage(nil), stateJSON...)
	task := func() {
		// 后台落盘失败时记日志并保留内存状态，下次状态变更或重开会话自动重试。
		if err := store.SaveNativeUIState(context.Background(), sid, key, copied); err != nil {
			log.Printf("plume: save native ui state (session=%q, block=%q) failed: %v", sid, key, err)
		}
	}
	if a.RT.Data.DBWriter != nil {
		a.RT.Data.DBWriter.Submit(task)
		return
	}
	task()
}
