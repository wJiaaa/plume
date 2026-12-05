// human_request.go 编排 30 分钟非审批人工请求通道（ask_user / submit_plan）、新会话交接、计划开关与选择卡动作。
package turnhost

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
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
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// HumanRequestTimeout 为 ask_user 与 submit_plan 非审批通道的默认超时时间（30 分钟，测试可覆写）。
var HumanRequestTimeout = 30 * time.Minute

// BuildHumanRequester 构造独立于权限审批的 30 分钟非审批人工请求入口，绕过权限模式、alwaysAllow 与审批钩子。
func BuildHumanRequester(a *state.App, sessionID string) workflow.HumanRequester {
	return func(ctx context.Context, req workflow.HumanRequest) (workflow.HumanResponse, error) {
		if a == nil || a.Update == nil {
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
		a.Update(func() {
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
			a.Approvals = append(a.Approvals, pa)
			if kind == statewf.RequestKindPlan && planPayload != nil {
				a.AgentRuntime.Workflow.PlanReviews[reqCopy.ID] = &statewf.PlanReviewState{
					SessionID: reqCopy.SessionID,
					RequestID: reqCopy.ID,
				}
				// 宽窗口下提交计划等批时自动展开/刷新右侧「计划面板」方便阅读与划线留评；
				// 窄窗口（< 760px）展开面板会盖住计划卡，改为在卡内渲染 Markdown 正文，不自动开板；
				// 可见性统一走 deskwin.IsSessionVisible，兼容双会话分屏与独立会话窗。
				if a.Bus.OpenPlanPanel != nil && !a.IsCompactWindow() && (reqCopy.SessionID == "" || deskwin.IsSessionVisible(a, reqCopy.SessionID)) {
					a.Bus.OpenPlanPanel(nil, reqCopy.SessionID, reqCopy.ID, planPayload.Title, planPayload.File, planPayload.Plan)
				}
			}
			if a.NotifyDesktop != nil {
				if targetID, ok := a.ResolveDesktopNotifySessionID(reqCopy.SessionID); ok {
					title := locales.NotifyDesktopQuestionTitle()
					if kind == statewf.RequestKindPlan {
						title = locales.NotifyDesktopPlanTitle()
					}
					a.NotifyDesktop(targetID, title, strings.TrimSpace(reqCopy.Title))
				}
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
	if a == nil || a.Update == nil {
		return
	}
	a.Update(func() {
		for i, pa := range a.Approvals {
			if pa.Req.ID == id {
				pa.SettleOnce.Do(func() { pa.Answering = true })
				a.Approvals = append(a.Approvals[:i], a.Approvals[i+1:]...)
				if a.CollapsedApprovalID == id {
					a.CollapsedApprovalID = ""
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
	if a != nil && a.IsStewardActiveNow() && reply.EnableAuto {
		// Steward 代管期间禁止通过计划审批永久切换为全自动执行模式。
		reply.EnableAuto = false
	}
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
	for i, pa := range a.Approvals {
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
		a.Approvals = append(a.Approvals[:i], a.Approvals[i+1:]...)
		if a.CollapsedApprovalID == id {
			a.CollapsedApprovalID = ""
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

// SendChoiceCardMessage 处理当前激活会话的决策选择卡点击发送（兼容旧签名，默认回落 a.CurrentID）。
func SendChoiceCardMessage(a *state.App, c *ui.Context, cardKey, text string) {
	if a == nil {
		return
	}
	SendChoiceCardMessageFor(a, c, a.CurrentID, cardKey, text)
}

// SendChoiceCardMessageFor 按显式目标会话处理决策选择卡点击发送（对齐 Electron ChoiceCard.pick）：
// 严格定位 a.Views[sessionID] 与 ModelForSession(sessionID)，运行中同样支持经 SendMessageToViewWithDelivery 正常排队发送；
// 发送前校验失败时清除瞬时 picking 状态并写入 ChoiceError，允许用户立即重选。
func SendChoiceCardMessageFor(a *state.App, c *ui.Context, sessionID, cardKey, text string) {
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
	if view == nil || view.Disposed || a.Agent == nil || view.Loading || view.Truncating || view.Compacting || a.Bus.SendMessageToViewWithDelivery == nil {
		delete(a.AgentRuntime.Workflow.ChoicePicking, cardKey)
		a.AgentRuntime.Workflow.ChoiceError[cardKey] = locales.ChoiceCardSendFailed()
		return
	}
	targetSID := strings.TrimSpace(sessionID)
	if targetSID == "" {
		targetSID = view.Id
	}
	if _, ok := chatmodelmenu.ModelForSession(a, targetSID); !ok {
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
	a.Bus.SendMessageToViewWithDelivery(view, false, text, nil, nil, commands.DeliveryDefault, false)
}

// DismissChoiceCard 持久隐藏当前会话中的指定选择卡（支持多卡集合并经串行落盘通道写入 sessions.context）。
func DismissChoiceCard(a *state.App, sessionID, cardKey string) {
	if a == nil || strings.TrimSpace(cardKey) == "" {
		return
	}
	a.AgentRuntime.Workflow.EnsureInit()
	merged := appendDismissedChoiceKey(a.AgentRuntime.Workflow.ChoiceDismissed[sessionID], cardKey)
	a.AgentRuntime.Workflow.ChoiceDismissed[sessionID] = merged
	PersistSessionContextAsync(a, sessionID, func(cur *session.ContextRecord) {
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
func SendNativeUIMessage(a *state.App, _ *ui.Context, sessionID, _ string, displayText, modelText string) bool {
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
	if view == nil || view.Disposed || a.Agent == nil || view.Loading || view.Truncating || view.Compacting || a.Bus.SendMessageToViewWithDelivery == nil {
		a.PushToast(ui.Toast{Title: locales.ChoiceCardSendFailed(), Type: "warning"})
		return false
	}
	targetSID := strings.TrimSpace(sessionID)
	if targetSID == "" {
		targetSID = view.Id
	}
	if _, ok := chatmodelmenu.ModelForSession(a, targetSID); !ok {
		a.PushToast(ui.Toast{Title: locales.ChoiceCardNoModel(), Type: "warning"})
		return false
	}
	a.Bus.SendMessageToViewWithDelivery(view, false, payload, nil, nil, commands.DeliveryDefault, false)
	return true
}

type nativeUIWriteKey struct {
	store     *session.Store
	sessionID string
	blockKey  string
}

type nativeUIWriteSlot struct {
	mu      sync.Mutex
	latest  json.RawMessage
	seq     uint64
	running bool
}

var (
	nativeUIWritersMu sync.Mutex
	nativeUIWriters   = map[nativeUIWriteKey]*nativeUIWriteSlot{}
)

// SaveNativeUIState 按 (sessionID, blockKey) 单调串行落盘 ```ui 交互状态，
// 防止快速连续交互时旧写盘协程后发先至覆写新状态，并纳入 TurnWG 退出回收。
func SaveNativeUIState(a *state.App, sessionID, blockKey string, stateJSON json.RawMessage) {
	if a == nil || a.Store == nil || strings.TrimSpace(sessionID) == "" || strings.TrimSpace(blockKey) == "" {
		return
	}
	store := a.Store
	sid := strings.TrimSpace(sessionID)
	key := strings.TrimSpace(blockKey)
	copied := append(json.RawMessage(nil), stateJSON...)
	wk := nativeUIWriteKey{store: store, sessionID: sid, blockKey: key}

	nativeUIWritersMu.Lock()
	slot := nativeUIWriters[wk]
	if slot == nil {
		slot = &nativeUIWriteSlot{}
		nativeUIWriters[wk] = slot
	}
	slot.mu.Lock()
	slot.latest = copied
	slot.seq++
	if slot.running {
		slot.mu.Unlock()
		nativeUIWritersMu.Unlock()
		return
	}
	slot.running = true
	slot.mu.Unlock()
	nativeUIWritersMu.Unlock()

	a.TurnWG.Add(1)
	go func() {
		defer a.TurnWG.Done()
		for {
			slot.mu.Lock()
			seq := slot.seq
			raw := append(json.RawMessage(nil), slot.latest...)
			slot.mu.Unlock()

			// 后台落盘失败时保留内存状态，下次状态变更或重开会话自动重试。
			_ = store.SaveNativeUIState(context.Background(), sid, key, raw)

			nativeUIWritersMu.Lock()
			slot.mu.Lock()
			if slot.seq == seq {
				slot.running = false
				if nativeUIWriters[wk] == slot {
					delete(nativeUIWriters, wk)
				}
				slot.mu.Unlock()
				nativeUIWritersMu.Unlock()
				return
			}
			slot.mu.Unlock()
			nativeUIWritersMu.Unlock()
		}
	}()
}
