// human_request.go 编排 30 分钟非审批人工请求通道（ask_user / submit_plan）、新会话交接、计划开关与选择卡动作。
package turnhost

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	chatmodelmenu "plume/internal/app/chat/modelmenu"
	deskwin "plume/internal/app/desktop/windows"
	"plume/internal/app/shell/turnhost/sessionops"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/commands"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// HumanRequestTimeout 为 ask_user 与 submit_plan 非审批通道的默认超时时间（30 分钟，测试可覆写）。
var HumanRequestTimeout = 30 * time.Minute

// BuildHumanRequester 构造独立于权限审批的 30 分钟非审批人工请求入口，绕过权限模式、alwaysAllow 与审批钩子。
func BuildHumanRequester(a *state.App, h *Host, sessionID string) workflow.HumanRequester {
	return func(ctx context.Context, req workflow.HumanRequest) (workflow.HumanResponse, error) {
		if a == nil || !a.RT.HasDispatch() {
			return workflow.HumanResponse{Declined: true}, nil
		}
		if req.SessionID == "" {
			req.SessionID = sessionID
		}
		respCh := make(chan workflow.HumanResponse, 1)
		timeout := HumanRequestTimeout
		if timeout <= 0 {
			timeout = 30 * time.Minute
		}
		expiresAt := time.Now().Add(timeout)

		kind := statewf.RequestKindQuestion
		var askPayload *statewf.AskUserPayload
		var planPayload *statewf.PlanPayload
		if req.Kind == workflow.HumanKindPlan {
			kind = statewf.RequestKindPlan
			var pp statewf.PlanPayload
			if len(req.Payload) > 0 && json.Unmarshal(req.Payload, &pp) == nil {
				planPayload = &pp
			}
		} else {
			var ap statewf.AskUserPayload
			if len(req.Payload) > 0 && json.Unmarshal(req.Payload, &ap) == nil {
				askPayload = &ap
			}
		}
		reqCopy := req
		a.RT.Dispatch(func() {
			a.AgentRuntime.Workflow.EnsureInit()
			pa := &state.PendingApproval{
				Kind: kind,
				Req: agent.ApprovalRequest{
					ID:        reqCopy.ID,
					CallID:    reqCopy.CallID,
					SessionID: reqCopy.SessionID,
					Title:     reqCopy.Title,
					ToolName:  string(reqCopy.Kind),
				},
				HumanReq:    &reqCopy,
				HumanRespCh: respCh,
				AskPayload:  askPayload,
				PlanPayload: planPayload,
				ExpiresAt:   expiresAt,
			}
			a.Overlays.Approvals = append(a.Overlays.Approvals, pa)
			if kind == statewf.RequestKindPlan && planPayload != nil {
				a.AgentRuntime.Workflow.PlanReviews[reqCopy.ID] = &statewf.PlanReviewState{
					SessionID: reqCopy.SessionID,
					RequestID: reqCopy.ID,
				}
				// 宽窗口下提交计划等批时自动展开/刷新右侧「计划面板」方便阅读与划线留评；
				// 窄窗口（< 760px）展开面板会盖住计划卡，改为在卡内渲染 Markdown 正文，不自动开板；
				// 可见性统一走 deskwin.IsSessionVisible，兼容双会话分屏与独立会话窗。
				if h != nil && h.OpenPlanPanel != nil && !a.IsCompactWindow() && (reqCopy.SessionID == "" || deskwin.IsSessionVisible(a, reqCopy.SessionID)) {
					h.OpenPlanPanel(nil, reqCopy.SessionID, reqCopy.ID, planPayload.Title, planPayload.File, planPayload.Plan)
				}
			}
			if a.Host.NotifyDesktop != nil {
				title := locales.NotifyDesktopQuestionTitle()
				if kind == statewf.RequestKindPlan {
					title = locales.NotifyDesktopPlanTitle()
				}
				a.Host.NotifyDesktop(reqCopy.SessionID, title, strings.TrimSpace(reqCopy.Title))
			}
			deskwin.NotifyPopoutWindows(a)
		})

		timer := time.NewTimer(timeout)
		defer timer.Stop()
		select {
		case resp := <-respCh:
			return resp, nil
		case <-timer.C:
			removePendingHumanRequest(a, req.ID)
			return workflow.HumanResponse{Expired: true}, nil
		case <-ctx.Done():
			removePendingHumanRequest(a, req.ID)
			return workflow.HumanResponse{}, ctx.Err()
		}
	}
}

func removePendingHumanRequest(a *state.App, id string) {
	if a == nil || !a.RT.HasDispatch() {
		return
	}
	a.RT.Dispatch(func() {
		for i, pa := range a.Overlays.Approvals {
			if pa.Req.ID == id {
				pa.SettleOnce.Do(func() { pa.Answering = true })
				a.Overlays.Approvals = append(a.Overlays.Approvals[:i], a.Overlays.Approvals[i+1:]...)
				if a.Overlays.CollapsedApprovalID == id {
					a.Overlays.CollapsedApprovalID = ""
				}
				break
			}
		}
		if a.AgentRuntime.Workflow.PlanReviews != nil {
			delete(a.AgentRuntime.Workflow.PlanReviews, id)
		}
		deskwin.NotifyPopoutWindows(a)
	})
}

// ResolveAskUser 将用户在 ask_user 卡片上的作答送回等待中的工具协程。
func ResolveAskUser(a *state.App, id string, reply statewf.AskUserReply) {
	raw, _ := json.Marshal(reply)
	settleHumanRequest(a, id, workflow.HumanResponse{Payload: raw, Declined: reply.Declined, Expired: reply.Expired})
}

// ResolvePlanApproval 将用户在计划审批卡上的决策（接受/自动/新会话/修订/拒绝）送回等待中的 submit_plan。
func ResolvePlanApproval(a *state.App, id string, reply statewf.PlanReply) {
	if a != nil && a.AgentRuntime.Workflow.PlanReviews != nil {
		delete(a.AgentRuntime.Workflow.PlanReviews, id)
	}
	raw, _ := json.Marshal(reply)
	settleHumanRequest(a, id, workflow.HumanResponse{Payload: raw, Declined: reply.Declined, Expired: reply.Expired})
}

func settleHumanRequest(a *state.App, id string, resp workflow.HumanResponse) {
	if a == nil {
		return
	}
	for i, pa := range a.Overlays.Approvals {
		if pa.Req.ID != id {
			continue
		}
		settled := false
		pa.SettleOnce.Do(func() {
			pa.Answering = true
			settled = true
		})
		if !settled {
			return
		}
		a.Overlays.Approvals = append(a.Overlays.Approvals[:i], a.Overlays.Approvals[i+1:]...)
		if a.Overlays.CollapsedApprovalID == id {
			a.Overlays.CollapsedApprovalID = ""
		}
		if pa.HumanRespCh != nil {
			select {
			case pa.HumanRespCh <- resp:
			default:
			}
		}
		deskwin.NotifyPopoutWindows(a)
		return
	}
}

// BuildPlanSessionLauncher 构造「在新会话中执行计划」启动器；任一步失败均返回 error 且绝不在原会话续跑。
func BuildPlanSessionLauncher(
	a *state.App,
	h *Host,
	startTurn func(view *state.SessionView, text string, images []llm.Content, isContinue bool, model state.ComposerModel, fileRefs ...llm.FileAttachment),
) workflow.PlanSessionLauncher {
	return func(ctx context.Context, req workflow.PlanHandoffRequest) (string, error) {
		if a == nil || a.RT.Store == nil || !a.RT.HasDispatch() || startTurn == nil {
			return "", fmt.Errorf("plan handoff host unavailable")
		}
		src, err := a.RT.Store.Get(ctx, req.SourceSessionID)
		if err != nil {
			return "", err
		}
		title := strings.TrimSpace(req.Title)
		chosenModelID := strings.TrimSpace(req.ModelID)
		if chosenModelID == "" {
			chosenModelID = src.Model
		}
		toolCallID := strings.TrimSpace(req.ToolCallID)
		if toolCallID == "" {
			toolCallID = latestSubmitPlanCallID(ctx, a.RT.Store, src.ID)
		}
		created, err := a.RT.Store.CreateWithOptions(ctx, session.CreateOptions{
			ProjectID:                  src.ProjectID,
			CWD:                        src.CWD,
			Title:                      title,
			TitleEdited:                title != "",
			Model:                      chosenModelID,
			ThinkingEffort:             src.ThinkingEffort,
			SpawnedFrom:                &session.SpawnedFromInfo{SessionID: src.ID, ToolCallID: toolCallID, ReportBack: true},
			AllowReportWithoutToolCall: toolCallID == "",
		})
		if err != nil {
			return "", err
		}
		doneCh := make(chan error, 1)
		var handoffState atomic.Int32 // 0=pending, 1=committing, 2=canceled
		a.RT.Dispatch(func() {
			// 与后台取消方原子争抢处置权，避免回调排队期间取消后仍注册视图或边启动边删库。
			if ctx.Err() != nil || !handoffState.CompareAndSwap(0, 1) {
				if handoffState.CompareAndSwap(0, 2) {
					doneCh <- ctx.Err()
				}
				return
			}
			model, ok := resolveHandoffModel(a, chosenModelID)
			if ok && model.Id != "" && created.Model != model.Id {
				created.Model = model.Id
				store, sid, mid, eff := a.RT.Store, created.ID, model.Id, src.ThinkingEffort
				doneTurn := a.RT.TrackTurn()
				go func() {
					defer doneTurn()
					_, _ = store.SetModelAndThinking(context.Background(), sid, mid, eff)
				}()
			}
			// 先预建并注册视图，再入列 Sessions 并切窗，避免 showSession 误发后台读盘与 startTurn 并发产生重复气泡。
			view := &state.SessionView{Id: created.ID, GroupExpanded: map[string]bool{}, QnavHovered: -1}
			a.Views[created.ID] = view
			a.Sessions = append([]session.Summary{created}, a.Sessions...)
			if !ok {
				model, ok = chatmodelmenu.ModelForSession(a, h.orEmpty().ModelMenu, created.ID)
			}
			if !ok {
				model, ok = a.ActiveModel()
			}
			if !ok {
				delete(a.Views, created.ID)
				if len(a.Sessions) > 0 && a.Sessions[0].ID == created.ID {
					a.Sessions = a.Sessions[1:]
				}
				doneCh <- fmt.Errorf("no available model for handoff session")
				return
			}
			// 优先经标准 OpenSession 切换会话（保存旧草稿/面板、更新导航历史、清浮层）。
			if h != nil && h.OpenSession != nil {
				h.OpenSession(created.ID)
			} else {
				a.CurrentID = created.ID
			}
			view.Loading = false
			a.RT.SpawnedReports.RegisterSibling(src.ID, created.ID, created.Title)
			startTurn(view, req.Prompt, nil, false, model)
			deskwin.NotifyPopoutWindows(a)
			doneCh <- nil
		})
		var handoffErr error
		select {
		case handoffErr = <-doneCh:
		case <-ctx.Done():
			if handoffState.CompareAndSwap(0, 2) {
				handoffErr = ctx.Err()
			} else {
				handoffErr = <-doneCh
			}
		}
		if handoffErr != nil {
			_ = a.RT.Store.Delete(context.WithoutCancel(ctx), created.ID)
			return "", handoffErr
		}
		return created.ID, nil
	}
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

func resolveHandoffModel(a *state.App, want string) (state.ComposerModel, bool) {
	want = strings.TrimSpace(want)
	if a == nil || want == "" || len(a.Models) == 0 {
		return state.ComposerModel{}, false
	}
	if idx := a.ModelIndexByID(want); idx >= 0 {
		return a.Models[idx], true
	}
	for _, mdl := range a.Models {
		if mdl.ModelID == want {
			return mdl, true
		}
	}
	return state.ComposerModel{}, false
}

// SendChoiceCardMessage 处理当前激活会话的决策选择卡点击发送（兼容旧签名，默认回落 a.CurrentID）。
func SendChoiceCardMessage(a *state.App, h *Host, c *ui.Context, cardKey, text string) {
	if a == nil {
		return
	}
	SendChoiceCardMessageFor(a, h, c, a.CurrentID, cardKey, text)
}

// SendChoiceCardMessageFor 按显式目标会话处理决策选择卡点击发送（对齐 Electron ChoiceCard.pick）：
// 严格定位 a.Views[sessionID] 与 ModelForSession(sessionID)，运行中同样支持经 SendMessageToViewWithDelivery 正常排队发送；
// 发送前校验失败时清除瞬时 picking 状态并写入 ChoiceError，允许用户立即重选。
func SendChoiceCardMessageFor(a *state.App, h *Host, c *ui.Context, sessionID, cardKey, text string) {
	if a == nil || strings.TrimSpace(text) == "" {
		return
	}
	a.AgentRuntime.Workflow.EnsureInit()
	nowMs := time.Now().UnixMilli()
	if c != nil {
		nowMs = c.Now().UnixMilli()
	}
	if prev, ok := a.AgentRuntime.Workflow.ChoicePicking[cardKey]; ok && prev.StartedAt > 0 && nowMs-prev.StartedAt < 1000 && prev.Send == text {
		return
	}
	view := sessionops.ResolveSessionView(a, sessionID)
	if view == nil || view.Disposed || a.RT.Agent == nil || view.Loading || view.Truncating || view.Compacting || h == nil || h.SendMessageToViewWithDelivery == nil {
		delete(a.AgentRuntime.Workflow.ChoicePicking, cardKey)
		a.AgentRuntime.Workflow.ChoiceError[cardKey] = locales.ChoiceCardSendFailed()
		return
	}
	targetSID := strings.TrimSpace(sessionID)
	if targetSID == "" {
		targetSID = view.Id
	}
	if _, ok := chatmodelmenu.ModelForSession(a, h.ModelMenu, targetSID); !ok {
		delete(a.AgentRuntime.Workflow.ChoicePicking, cardKey)
		a.AgentRuntime.Workflow.ChoiceError[cardKey] = locales.ChoiceCardNoModel()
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
	h.SendMessageToViewWithDelivery(view, false, text, nil, nil, commands.DeliveryDefault, false)
}

// DismissChoiceCard 持久隐藏当前会话中的指定选择卡（支持多卡集合并经串行落盘通道写入 sessions.context）。
func DismissChoiceCard(a *state.App, sessionID, cardKey string) {
	if a == nil || strings.TrimSpace(cardKey) == "" {
		return
	}
	a.AgentRuntime.Workflow.EnsureInit()
	merged := appendDismissedChoiceKey(a.AgentRuntime.Workflow.ChoiceDismissed[sessionID], cardKey)
	a.AgentRuntime.Workflow.ChoiceDismissed[sessionID] = merged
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
