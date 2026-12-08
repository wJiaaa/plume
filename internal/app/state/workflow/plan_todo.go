// plan_todo.go 定义待办浮卡、ask_user 问答请求、计划审批卡评论修订与右侧「计划面板」的共享状态模型。
package workflow

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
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

// PlanReply 表示用户在计划卡上做出的决策（接受 / 接受并自动 / 新会话执行 / 带评论修订 / 拒绝）。
type PlanReply struct {
	Accept       bool   `json:"accept"`
	EnableAuto   bool   `json:"enableAuto,omitempty"`
	Handoff      bool   `json:"handoff,omitempty"`
	HandoffModel string `json:"handoffModel,omitempty"`
	Note         string `json:"note,omitempty"`
	Feedback     string `json:"feedback,omitempty"`
	Declined     bool   `json:"declined,omitempty"`
	Expired      bool   `json:"expired,omitempty"`
}

// PlanPayload 携带 submit_plan 审批卡与右侧计划面板的展示信息。
type PlanPayload struct {
	Title string `json:"title"`
	Plan  string `json:"plan"`
	File  string `json:"file"`
}

// DisplayTitle 返回计划副标题：优先 Title，缺失时提取 Markdown 首个标题行（对齐 Electron planTitle）。
func (pp *PlanPayload) DisplayTitle() string {
	if pp == nil {
		return ""
	}
	if t := strings.TrimSpace(pp.Title); t != "" {
		return t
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
