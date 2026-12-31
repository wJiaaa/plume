// todo_card_extract.go 委托 state/workflow 共享时间线推导引擎提取会话待办清单与缓存快照，
// 并提供统一计划在对话流/停靠区可见性与互斥落位判断。
package cards

import (
	"strings"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/workflow"
)

type sessionTimelineSource struct {
	app  *state.App
	view *state.SessionView
}

func (s sessionTimelineSource) CacheKey() string {
	if s.view == nil {
		return ""
	}
	return s.view.UiKey()
}

func (s sessionTimelineSource) SessionTitle() string {
	if s.app == nil || s.view == nil || s.view.Id == "" {
		return ""
	}
	for _, sess := range s.app.Sessions {
		if sess.ID == s.view.Id {
			return strings.TrimSpace(sess.Title)
		}
	}
	return ""
}

func (s sessionTimelineSource) FallbackModel() (string, string) {
	if s.app == nil {
		return "", ""
	}
	models := s.app.Models()
	if idx := s.app.ModelIdx(); idx >= 0 && idx < len(models) {
		return models[idx].ModelID, models[idx].Name
	}
	return "", ""
}

func (s sessionTimelineSource) ResolveModelName(modelID string) string {
	if s.app == nil || modelID == "" {
		return ""
	}
	for _, m := range s.app.Models() {
		if m.ModelID == modelID || m.Id == modelID {
			return m.Name
		}
	}
	return ""
}

func (s sessionTimelineSource) MessageCount() int {
	if s.view == nil {
		return 0
	}
	return len(s.view.Messages)
}

func (s sessionTimelineSource) MessageAt(msgIdx int) statewf.TodoMessageSnapshot {
	if s.view == nil || msgIdx < 0 || msgIdx >= len(s.view.Messages) {
		return statewf.TodoMessageSnapshot{}
	}
	m := s.view.Messages[msgIdx]
	if m == nil {
		return statewf.TodoMessageSnapshot{}
	}
	return statewf.TodoMessageSnapshot{
		Valid:       true,
		ID:          m.Id,
		Mine:        m.Mine,
		Steered:     m.Steered,
		HasDelivery: m.Delivery != nil,
		HasPeer:     m.Peer != nil,
		Done:        m.Done,
		Stopped:     m.Stopped,
		Text:        m.Text,
		ModelID:     m.ModelID,
		Failed:      m.Failed,
		CreatedAt:   m.CreatedAt,
		StartedAt:   m.StartedAt,
		FinishedAt:  m.FinishedAt,
	}
}

func (s sessionTimelineSource) MessageSpokenText(msgIdx int) string {
	if s.view == nil || msgIdx < 0 || msgIdx >= len(s.view.Messages) || s.view.Messages[msgIdx] == nil {
		return ""
	}
	return s.view.Messages[msgIdx].SpokenText()
}

func (s sessionTimelineSource) ToolCallCount(msgIdx int) int {
	if s.view == nil || msgIdx < 0 || msgIdx >= len(s.view.Messages) || s.view.Messages[msgIdx] == nil {
		return 0
	}
	return len(s.view.Messages[msgIdx].ToolCalls)
}

func (s sessionTimelineSource) ToolCallAt(msgIdx, callIdx int) statewf.TodoToolCallSnapshot {
	if s.view == nil || msgIdx < 0 || msgIdx >= len(s.view.Messages) {
		return statewf.TodoToolCallSnapshot{}
	}
	m := s.view.Messages[msgIdx]
	if m == nil || callIdx < 0 || callIdx >= len(m.ToolCalls) || m.ToolCalls[callIdx] == nil {
		return statewf.TodoToolCallSnapshot{}
	}
	tc := m.ToolCalls[callIdx]
	pa := tc.EnsureParsedArgs()
	return statewf.TodoToolCallSnapshot{
		Valid:           true,
		ID:              tc.Id,
		Name:            tc.Name,
		Status:          tc.Status,
		Summary:         tc.Summary,
		StreamedPath:    tc.StreamedPath,
		DiffPath:        tc.DiffPath,
		PartialInput:    tc.PartialInput,
		Result:          tc.Result,
		Input:           tc.Input,
		Details:         tc.Details,
		Done:            tc.Done,
		IsError:         tc.IsError,
		Pending:         tc.Pending,
		RealFailure:     tc.IsRealFailure(),
		DurationMs:      tc.DurationMs,
		StartedAt:       tc.StartedAt,
		FinishedAt:      tc.FinishedAt,
		ParsedPartial:   pa.PartialLen,
		ParsedDesc:      pa.Description,
		ParsedPath:      pa.Path,
		ParsedCommand:   pa.Command,
		ParsedBashSum:   pa.BashSummary,
		ParsedPattern:   pa.Pattern,
		ParsedQuery:     pa.Query,
		ParsedURL:       pa.URL,
		ParsedEffective: pa.Effective,
	}
}

// ExtractSessionTodos 从当前会话消息流逆序提取最新一次成功 todo_write 写入的任务清单。
func ExtractSessionTodos(view *state.SessionView) []workflow.TodoItem {
	if view == nil {
		return nil
	}
	for i := len(view.Messages) - 1; i >= 0; i-- {
		m := view.Messages[i]
		if m == nil || m.Mine {
			continue
		}
		for j := len(m.ToolCalls) - 1; j >= 0; j-- {
			tc := m.ToolCalls[j]
			if tc != nil && tc.Name == "todo_write" && !tc.IsError && tc.Done {
				if items := statewf.DecodeTodoItems(tc.Details, tc.Input); items != nil {
					return items
				}
			}
		}
	}
	return nil
}

// HasOpenSessionTodos 报告非统一计划会话是否存在尚未全部完结的旧待办清单（供输入框上方兼容回落条判断，统一计划永不占输入框上方）。
func HasOpenSessionTodos(a *state.App, view *state.SessionView) bool {
	return !HasActiveUnifiedPlan(a, view, "") && workflow.HasOpenTodos(ExtractSessionTodosCached(a, view))
}

// ExtractSessionTodosCached 带消息签名缓存提取待办清单，避免渲染热路径重复 json.Unmarshal。
func ExtractSessionTodosCached(a *state.App, view *state.SessionView) []workflow.TodoItem {
	return ExtractSessionTodoTimelineCached(a, view).Items
}

// ExtractSessionTodoTimelineCached 带全量并发签名缓存构建完整待办时间线快照，热路径零重复扫描且并发工具状态变动 0 漏刷。
func ExtractSessionTodoTimelineCached(a *state.App, view *state.SessionView) statewf.TodoTimelineSnap {
	if view == nil {
		return statewf.TodoTimelineSnap{}
	}
	var cache map[string]statewf.TodoCacheEntry
	if a != nil {
		a.AgentRuntime.Workflow.EnsureInit()
		cache = a.AgentRuntime.Workflow.TodoCache
	}
	return statewf.ExtractTodoTimelineCached(cache, sessionTimelineSource{app: a, view: view})
}

type todoCardMotionState struct {
	lastSID                string
	hadOpen, pendingAppear bool
}

func (m *todoCardMotionState) recordEmpty(sid string) {
	m.lastSID, m.hadOpen, m.pendingAppear = sid, false, false
}

func (m *todoCardMotionState) recordVisible(sid string) {
	if !m.hadOpen {
		m.pendingAppear = m.lastSID == sid
	}
	m.lastSID, m.hadOpen = sid, true
}

func planSessionKey(view *state.SessionView, sid string) string {
	if s := strings.TrimSpace(sid); s != "" {
		return s
	}
	if view == nil {
		return ""
	}
	if s := strings.TrimSpace(view.Id); s != "" {
		return s
	}
	return view.UiKey()
}

// FindPendingPlanForSession 返回指定会话队列中首个挂起的 submit_plan 请求（纯只读）。
func FindPendingPlanForSession(a *state.App, sid string) *state.PendingApproval {
	if a == nil {
		return nil
	}
	for _, pa := range a.AgentRuntime.Approvals() {
		if pa != nil && pa.Kind == statewf.RequestKindPlan && pa.PlanPayload != nil && (pa.Req.SessionID == "" || pa.Req.SessionID == sid) {
			return pa
		}
	}
	return nil
}

// HasActiveUnifiedPlan 报告指定会话是否存在活跃的统一计划（Draft/Reviewing/Running/Paused/Done）。
func HasActiveUnifiedPlan(a *state.App, view *state.SessionView, sid string) bool {
	if a == nil {
		return false
	}
	key := planSessionKey(view, sid)
	if FindPendingPlanForSession(a, key) != nil {
		return true
	}
	if plans := a.AgentRuntime.Workflow.Plans; plans != nil && key != "" {
		st := plans.Get(key)
		return st != nil && st.Plan != nil && len(st.Plan.Steps) > 0
	}
	return false
}

// isUnifiedPlanDone 报告统一计划是否已全部完结（PhaseDone 或非 Draft/Reviewing 态且全部步骤均已 settled）。
func isUnifiedPlanDone(st *statewf.SessionPlanState) bool {
	if st == nil || st.Plan == nil || len(st.Plan.Steps) == 0 {
		return false
	}
	ph := st.Plan.Phase
	if ph == workflow.PhaseDraft || ph == workflow.PhaseReviewing {
		return false
	}
	if ph == workflow.PhaseDone {
		return true
	}
	for _, sp := range st.Plan.Steps {
		if !workflow.IsTodoSettled(sp.State) {
			return false
		}
	}
	return true
}

// ShouldEmbedPlanInTranscript 仅在 Draft/Reviewing 草案审核或用户显式偏好会话末尾模式且计划未完成时在对话流挂载计划卡；
// 计划进入 PhaseDone 全部完成后自动消失不再常驻；常规执行/暂停/收起态计划卡回归底部输入框正上方专属停靠区。
func ShouldEmbedPlanInTranscript(a *state.App, view *state.SessionView, sid string) bool {
	if a == nil || view == nil {
		return false
	}
	key := planSessionKey(view, sid)
	if FindPendingPlanForSession(a, key) != nil {
		return true
	}
	if plans := a.AgentRuntime.Workflow.Plans; plans != nil && key != "" {
		if st := plans.Get(key); st != nil && st.Plan != nil && len(st.Plan.Steps) > 0 {
			if isUnifiedPlanDone(st) {
				return false
			}
			ph := st.Plan.Phase
			return ph == workflow.PhaseDraft || ph == workflow.PhaseReviewing || a.Prefs.TodoInTranscript()
		}
	}
	return a.Prefs.TodoInTranscript() && workflow.HasOpenTodos(ExtractSessionTodosCached(a, view))
}

// HasVisiblePlanCard 报告会话是否已在对话流、宽屏右上角栏或输入框正上方停靠区展示统一计划或未完结待办卡片（用于隐藏重复未完成提示行）。
func HasVisiblePlanCard(a *state.App, view *state.SessionView, sid string) bool {
	if a == nil || view == nil {
		return false
	}
	if ShouldEmbedPlanInTranscript(a, view, sid) || HasDockedComposerPlan(a, view, sid) {
		return true
	}
	// 因为重开历史会话后 Workflow.Plans 尚未水合（HasActiveUnifiedPlan 为 false），
	// 未完结 todo_write 会经 BuildInlineTodoCardLive 在输入框正上方呈现，所以须一并视为可见计划卡以隐藏重复提示行。
	if !HasActiveUnifiedPlan(a, view, sid) && workflow.HasOpenTodos(ExtractSessionTodosCached(a, view)) {
		return true
	}
	if isPaneRightPlanDocked(a, a.CurrentWindow().RenderPane) && HasRightDockedPlan(a, view, sid) {
		return true
	}
	return false
}
