// plan_todo.go 定义待办浮卡、ask_user 问答请求、计划审批卡评论修订与右侧「计划面板」的共享状态模型。
package workflow

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	corewf "plume/internal/core/agent/workflow"
)

// HumanRequestKind 区分共用请求队列中的四类人工响应形态。
type HumanRequestKind string

const (
	RequestKindApproval HumanRequestKind = "approval"      // 5 分钟权限审批
	RequestKindQuestion HumanRequestKind = "question"      // 30 分钟 ask_user 非审批问答
	RequestKindPlan     HumanRequestKind = "plan"          // 30 分钟 submit_plan 计划审批
	RequestKindOffer    HumanRequestKind = "session_offer" // 30 分钟另开会话询问（对齐 Electron SESSION_OFFER）
)

// AskUserOption 表示 ask_user 卡片中的一个候选项。
type AskUserOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Recommended bool   `json:"recommended,omitempty"`
}

// AskUserPayload 携带 ask_user 工具向前端卡片展示的全部问题字段。
type AskUserPayload struct {
	Question           string          `json:"question"`
	Options            []AskUserOption `json:"options"`
	SelectionMode      string          `json:"selectionMode"` // "single" | "multi"
	AllowCustomInput   bool            `json:"allowCustomInput"`
	AllowSkip          bool            `json:"allowSkip"`
	DefaultOptionIndex *int            `json:"defaultOptionIndex,omitempty"`
	ChildTitle         string          `json:"childTitle,omitempty"`
	ActionURL          string          `json:"actionUrl,omitempty"`
	ActionLabel        string          `json:"actionLabel,omitempty"`
	Meta               json.RawMessage `json:"meta,omitempty"`
}

// AskUserReply 表示用户在 ask_user 卡片上的作答。
type AskUserReply struct {
	Answer   any  `json:"answer,omitempty"` // string 或 []string
	Skipped  bool `json:"skipped,omitempty"`
	Declined bool `json:"declined,omitempty"`
	Expired  bool `json:"expired,omitempty"`
}

// PlanComment 表示用户在右侧「计划面板」文档态划线留下的单条带序号评论（按纯文本偏移锚定）。
type PlanComment struct {
	ID    string `json:"id"`
	Start int    `json:"start"`
	End   int    `json:"end"`
	Quote string `json:"quote"`
	Note  string `json:"note"`
}

// PlanReply 表示用户在计划卡上做出的决策（接受锁定 / Keep planning AI Review / 接受并自动 / 新会话执行 / 带评论修订 / 拒绝）。
type PlanReply struct {
	Accept       bool                      `json:"accept"`
	Action       corewf.PlanDecisionAction `json:"action,omitempty"`
	EnableAuto   bool                      `json:"enableAuto,omitempty"`
	Handoff      bool                      `json:"handoff,omitempty"`
	HandoffModel string                    `json:"handoffModel,omitempty"`
	Note         string                    `json:"note,omitempty"`
	Feedback     string                    `json:"feedback,omitempty"`
	Declined     bool                      `json:"declined,omitempty"`
	Expired      bool                      `json:"expired,omitempty"`
	RevisedPlan  *corewf.UnifiedPlan       `json:"revisedPlan,omitempty"`
	RevisionDiff *corewf.PlanRevisionDiff  `json:"revisionDiff,omitempty"`
}

// ResolvedAction 统一解析新版 Action 与旧版 Accept/Declined 布尔字段（与 core/agent/workflow.PlanReply 保持一致）。
func (r PlanReply) ResolvedAction() corewf.PlanDecisionAction {
	if r.Declined {
		return corewf.PlanDecisionDecline
	}
	switch corewf.PlanDecisionAction(strings.ToLower(strings.TrimSpace(string(r.Action)))) {
	case corewf.PlanDecisionApprove:
		return corewf.PlanDecisionApprove
	case corewf.PlanDecisionKeepPlanning:
		return corewf.PlanDecisionKeepPlanning
	case corewf.PlanDecisionRevise:
		return corewf.PlanDecisionRevise
	case corewf.PlanDecisionDecline:
		return corewf.PlanDecisionDecline
	}
	if r.Accept {
		return corewf.PlanDecisionApprove
	}
	return corewf.PlanDecisionRevise
}

// PlanPayload 携带 submit_plan 审批卡、统一计划草案与右侧计划面板的展示信息（100% 兼容旧三字段载荷）。
type PlanPayload struct {
	Title  string              `json:"title"`
	Plan   string              `json:"plan"`
	File   string              `json:"file"`
	PlanID string              `json:"planId,omitempty"`
	Goal   string              `json:"goal,omitempty"`
	Steps  []corewf.PlanStep   `json:"steps,omitempty"`
	Draft  *corewf.UnifiedPlan `json:"draft,omitempty"`
}

// DisplayTitle 返回计划副标题：优先 Title，次选 Goal，缺失时提取 Markdown 首个标题行（对齐 Electron planTitle）。
func (pp *PlanPayload) DisplayTitle() string {
	if pp == nil {
		return ""
	}
	if t := strings.TrimSpace(pp.Title); t != "" {
		return t
	}
	if g := strings.TrimSpace(pp.Goal); g != "" {
		return g
	}
	for _, line := range strings.Split(pp.Plan, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			if heading := strings.TrimSpace(strings.TrimLeft(trimmed, "#")); heading != "" {
				return heading
			}
		}
	}
	return ""
}

// ToUnifiedPlan 将 PlanPayload 无损转换为统一计划草案（优先 Draft/Steps，缺失时自动从 Markdown 解析）。
func (pp *PlanPayload) ToUnifiedPlan(sessionID string) *corewf.UnifiedPlan {
	if pp == nil {
		return nil
	}
	if pp.Draft != nil {
		cp := pp.Draft.Clone()
		if cp.SessionID == "" {
			cp.SessionID = strings.TrimSpace(sessionID)
		}
		if cp.PlanFile == "" {
			cp.PlanFile = strings.TrimSpace(pp.File)
		}
		return cp
	}
	_, up, err := corewf.NormalizePlanInput(corewf.PlanInput{
		PlanID: pp.PlanID,
		Title:  pp.Title,
		Goal:   pp.Goal,
		Plan:   pp.Plan,
		Steps:  pp.Steps,
	}, sessionID, "")
	if err != nil {
		return nil
	}
	up.PlanFile = strings.TrimSpace(pp.File)
	return up
}

// PlanReviewState 保存单次待批计划在计划卡与右侧计划面板之间实时同步的修订草稿、评论与新会话目标模型。
type PlanReviewState struct {
	SessionID           string
	RequestID           string
	Revising            bool
	Feedback            string
	FeedbackInputHandle ui.Element
	FeedbackFocus       string // 经 ui.FocusBind 支持按 Esc 真正失焦（rt.focused = 0）
	Comments            []PlanComment
	HandoffModel        string
	ModelMenuOpen       bool
	ModelBtnHandle      ui.Element
	DraftComment        string
	PendingStart        int
	PendingEnd          int
	PendingQuote        string
	CommentBoxOpen      bool
	CommentAnchorPt     ui.Point
}

// CommentNotes 仅将用户已提交的带引文编号评论汇总为执行时注意事项（不含修订框未提交草稿）。
func (rev *PlanReviewState) CommentNotes() string {
	if rev == nil {
		return ""
	}
	var parts []string
	for idx, cm := range rev.Comments {
		q := strings.TrimSpace(cm.Quote)
		n := strings.TrimSpace(cm.Note)
		if q != "" && n != "" {
			parts = append(parts, fmt.Sprintf("%d. Re \"%s\": %s", idx+1, q, n))
		} else if n != "" {
			parts = append(parts, fmt.Sprintf("%d. %s", idx+1, n))
		}
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

// CombineNotes 将带引文的编号评论与补充修订文本合并为单段发回模型的修订反馈。
func (rev *PlanReviewState) CombineNotes() string {
	if rev == nil {
		return ""
	}
	var parts []string
	if notes := rev.CommentNotes(); notes != "" {
		parts = append(parts, notes)
	}
	if fb := strings.TrimSpace(rev.Feedback); fb != "" {
		parts = append(parts, fb)
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}

// RemoveComment 按稳定评论 ID 删除对应评论（空 ID 时回退到下标），避免删除前项引发控件身份错位。
func (rev *PlanReviewState) RemoveComment(id string, fallbackIdx int) {
	if rev == nil {
		return
	}
	if id != "" {
		for i, cm := range rev.Comments {
			if cm.ID == id {
				rev.Comments = append(rev.Comments[:i], rev.Comments[i+1:]...)
				return
			}
		}
		return
	}
	if fallbackIdx >= 0 && fallbackIdx < len(rev.Comments) {
		rev.Comments = append(rev.Comments[:fallbackIdx], rev.Comments[fallbackIdx+1:]...)
	}
}

// StartRevise 进入修订态并将焦点绑定到修订输入框。
func (rev *PlanReviewState) StartRevise() {
	if rev == nil {
		return
	}
	rev.Revising = true
	rev.FeedbackFocus = "feedback"
}

// CancelRevise 经 FocusBind 置零清焦；有评论保持输入框挂载仅失焦，无评论时退出修订并清空草稿。
func (rev *PlanReviewState) CancelRevise() {
	if rev == nil {
		return
	}
	rev.FeedbackFocus = ""
	if len(rev.Comments) == 0 {
		rev.Revising = false
		rev.Feedback = ""
	}
}

// ApprovedPlanEntry 表示会话历史上已批准落盘的一份计划（供右侧计划面板切换与环境卡片 output 分区展示）。
type ApprovedPlanEntry struct {
	ToolCallID string    `json:"toolCallId"`
	Title      string    `json:"title"`
	Plan       string    `json:"plan"`
	File       string    `json:"file"`
	Notes      string    `json:"notes,omitempty"`
	ApprovedAt time.Time `json:"approvedAt"`
	Handoff    bool      `json:"handoff,omitempty"`
	Model      string    `json:"model,omitempty"`
}

// PlanPanelState 保存右侧「计划面板」的文档/源码切换、多计划选择与滚动状态。
type PlanPanelState struct {
	SessionID          string
	RequestID          string // 非空时正预览等审批的计划（启用划线留评论）
	Title              string
	FilePath           string
	Markdown           string
	Loading            bool
	ShowSource         bool
	SelectedIndex      int
	Plans              []ApprovedPlanEntry
	PickerOpen         bool
	PickerBtnHandle    ui.Element
	CommentInputHandle ui.Element
	Scroll             *ui.ScrollState
}

// ScrollState 返回计划面板的非空滚动状态（首次访问时惰性创建）。
func (s *PlanPanelState) ScrollState() *ui.ScrollState {
	if s == nil {
		return ui.NewScrollState()
	}
	return ensureScroll(&s.Scroll)
}

// ResetScroll 将计划面板滚动位置安全复位至顶部（未初始化时先创建滚动状态）。
func (s *PlanPanelState) ResetScroll() {
	if s == nil {
		return
	}
	resetScroll(&s.Scroll)
}

const (
	// TodoCardFloatWidth 等常量定义旧待办浮卡与停靠卡的尺寸基准。
	TodoCardFloatWidth     float32 = 320
	TodoCardDockWidth      float32 = 280
	TodoCardFloatTop       float32 = 12
	TodoCardFloatRight     float32 = 16
	TodoCardEnvGap         float32 = 12
	TodoCardChromeHeight   float32 = 100
	TodoCardListMaxHeight  float32 = 280
	TodoCardListVHFraction float32 = 0.38
)

// TodoFloatGeom 描述右上角悬浮待办卡的响应位置与列表高度上限。
type TodoFloatGeom struct {
	Visible                     bool
	SID                         string
	Top, Right, Width, ListMaxH float32
}

// ClampTodoListMaxH 按视口高度与可用余高限制待办列表最大高度。
func ClampTodoListMaxH(viewportH, availH float32) float32 {
	capH := TodoCardListMaxHeight
	if viewportH > 0 {
		capH = min(capH, max(float32(88), viewportH*TodoCardListVHFraction))
		if availH > 0 {
			capH = min(capH, max(float32(88), availH))
		}
	}
	return capH
}

// ComputeFloatingTodoGeom 计算避开右上角环境卡后的悬浮待办卡坐标与列表高度上限。
func ComputeFloatingTodoGeom(envVisible bool, envH float32, sid string, colHeight float32) TodoFloatGeom {
	targetW, targetRight, targetTop := TodoCardFloatWidth, TodoCardFloatRight, TodoCardFloatTop
	listMaxH := ClampTodoListMaxH(colHeight, colHeight-targetTop-TodoCardChromeHeight-16)
	if envVisible {
		if envH <= 0 {
			envH = 210
		}
		belowTop := TodoCardFloatTop + envH + TodoCardEnvGap
		availBelow := colHeight - belowTop - TodoCardFloatTop
		if colHeight > 0 && availBelow < 164 {
			targetW, targetRight, targetTop = 260, TodoCardFloatTop+TodoCardDockWidth+10, TodoCardFloatTop
			listMaxH = ClampTodoListMaxH(colHeight, colHeight-TodoCardChromeHeight-24)
		} else {
			targetW, targetRight, targetTop = TodoCardDockWidth, TodoCardFloatTop, belowTop
			if colHeight > 0 {
				listMaxH = ClampTodoListMaxH(colHeight, availBelow-TodoCardChromeHeight-8)
			}
		}
	}
	return TodoFloatGeom{Visible: true, SID: sid, Top: targetTop, Right: targetRight, Width: targetW, ListMaxH: listMaxH}
}

// TodoCarryOnPrompt 按终止原因与未完成步数生成续跑/重试的合成提示词。
func TodoCarryOnPrompt(failed bool, stopReason string, unfinished int) string {
	if failed {
		return "重试刚才失败的那一步。"
	}
	switch stopReason {
	case "aborted":
		return "继续，从暂停的地方接着做。"
	case "error", "interrupted", "max_turns", "stalled":
		return "继续，从中断的地方接着做。"
	default:
		if unfinished > 0 {
			return "继续，把清单里没做完的做完。"
		}
		return "继续，从暂停的地方接着做。"
	}
}

// TodoSkipStepPrompt 生成跳过指定失败步骤并继续下一步的合成提示词。
func TodoSkipStepPrompt(stepID string) string {
	if id := strings.TrimSpace(stepID); id != "" {
		return fmt.Sprintf("跳过失败的步骤（id=%s），在待办清单里将其标记为 skipped，然后继续执行下一步。", id)
	}
	return "跳过刚才失败的那一步，在待办清单里将其标记为 skipped，然后继续执行下一步。"
}

// PreparePlanStepAction 更新统一计划目标节点状态并返回与中栏一致的重试/跳过续跑提示词。
func PreparePlanStepAction(plans *UnifiedPlanManager, sid, stepID string, skip bool, stopReason string) string {
	stepTrim := strings.TrimSpace(stepID)
	if skip {
		if plans != nil && plans.Get(sid) != nil && stepTrim != "" {
			plans.UpdateStepState(sid, stepTrim, corewf.TodoSkipped, "")
		}
		return TodoSkipStepPrompt(stepID)
	}
	unfinished := 0
	failed := false
	if plans != nil && plans.Get(sid) != nil {
		if up := plans.ActivePlan(sid); up != nil {
			for _, sp := range up.Steps {
				if (stepTrim != "" && sp.ID == stepTrim && sp.State == corewf.TodoFailed) || (stepTrim == "" && sp.State == corewf.TodoFailed) {
					failed = true
				}
			}
		}
		if stepTrim != "" {
			plans.UpdateStepState(sid, stepTrim, corewf.TodoInProgress, "")
		}
		if up := plans.ActivePlan(sid); up != nil {
			for _, sp := range up.Steps {
				if !corewf.IsTodoSettled(sp.State) {
					unfinished++
				}
			}
		}
	}
	return TodoCarryOnPrompt(failed, stopReason, unfinished)
}
