// unified_plan.go 定义统一计划模式与 TodoList 的单一事实源数据模型、步骤转换与克隆原语。
package workflow

import (
	"encoding/json"
	"slices"
	"strings"
)

// PlanPhase 表示统一 Agent Plan 的完整生命周期阶段。
type PlanPhase string

const (
	PhaseDraft     PlanPhase = "draft"     // 计划模式草案待审核编辑
	PhaseReviewing PlanPhase = "reviewing" // 点击 Keep planning 后 AI Review 中
	PhaseRunning   PlanPhase = "running"   // 正在执行中
	PhasePaused    PlanPhase = "paused"    // 执行已暂停
	PhaseDone      PlanPhase = "done"      // 全部收口完成（含结构化报告）
)

// NormalizePlanPhase 规范化计划阶段取值；无法识别时返回给定回退阶段。
func NormalizePlanPhase(raw PlanPhase, fallback PlanPhase) PlanPhase {
	switch PlanPhase(strings.ToLower(strings.TrimSpace(string(raw)))) {
	case PhaseDraft:
		return PhaseDraft
	case PhaseReviewing:
		return PhaseReviewing
	case PhaseRunning:
		return PhaseRunning
	case PhasePaused:
		return PhasePaused
	case PhaseDone:
		return PhaseDone
	default:
		return fallback
	}
}

// PlanDecisionAction 区分用户在计划草案卡上的决策动作。
type PlanDecisionAction string

const (
	PlanDecisionApprove      PlanDecisionAction = "approve"       // 批准并锁定执行
	PlanDecisionKeepPlanning PlanDecisionAction = "keep_planning" // 带结构化修订 diff 触发 AI Review 补充/优化
	PlanDecisionRevise       PlanDecisionAction = "revise"        // 兼容旧版文字修订反馈
	PlanDecisionDecline      PlanDecisionAction = "decline"       // 拒绝计划
)

// PlanStep 是统一计划与待办清单中的单步节点，承载标题、Markdown 详案、目标文件、状态、批注与执行轨迹。
type PlanStep struct {
	ID             string     `json:"id"`
	Title          string     `json:"title"`
	DetailMarkdown string     `json:"detailMarkdown,omitempty"`
	Files          []string   `json:"files,omitempty"`
	Note           string     `json:"note,omitempty"`
	State          TodoStatus `json:"state"`
	ActiveForm     string     `json:"activeForm,omitempty"`
	Suggested      bool       `json:"suggested,omitempty"`
	SuggestedAtMs  int64      `json:"suggestedAtMs,omitempty"`
	AddedByAgent   bool       `json:"addedByAgent,omitempty"`
	UserEdited     bool       `json:"userEdited,omitempty"`
	Comments       []string   `json:"comments,omitempty"`
	DurationSec    int        `json:"durationSec,omitempty"`
	Error          string     `json:"error,omitempty"`
	Substeps       []string   `json:"substeps,omitempty"`
}

// UnmarshalJSON 兼容反序列化新旧与蛇形/驼峰别名（title/content、state/status、detailMarkdown/detail_markdown 等）。
func (s *PlanStep) UnmarshalJSON(data []byte) error {
	var r struct {
		ID             string     `json:"id"`
		Title          string     `json:"title"`
		Content        string     `json:"content"`
		DetailMarkdown string     `json:"detailMarkdown"`
		DetailSnake    string     `json:"detail_markdown"`
		Files          []string   `json:"files"`
		Note           string     `json:"note"`
		State          TodoStatus `json:"state"`
		Status         TodoStatus `json:"status"`
		ActiveForm     string     `json:"activeForm"`
		ActiveSnake    string     `json:"active_form"`
		Suggested      bool       `json:"suggested"`
		SuggestedAtMs  int64      `json:"suggestedAtMs"`
		AddedByAgent   bool       `json:"addedByAgent"`
		AddedSnake     bool       `json:"added_by_agent"`
		UserEdited     bool       `json:"userEdited"`
		UserSnake      bool       `json:"user_edited"`
		Comments       []string   `json:"comments"`
		DurationSec    int        `json:"durationSec"`
		DurationSnake  int        `json:"duration_sec"`
		Error          string     `json:"error"`
		Substeps       []string   `json:"substeps"`
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return err
	}
	state := r.State
	if state == "" {
		state = r.Status
	}
	if state == "" {
		state = TodoPending
	}
	dur := r.DurationSec
	if dur == 0 && r.DurationSnake > 0 {
		dur = r.DurationSnake
	}
	*s = PlanStep{
		ID:             strings.TrimSpace(r.ID),
		Title:          firstNonEmptyStr(r.Title, r.Content),
		DetailMarkdown: firstNonEmptyStr(r.DetailMarkdown, r.DetailSnake),
		Files:          cleanStringSlice(r.Files, true),
		Note:           strings.TrimSpace(r.Note),
		State:          state,
		ActiveForm:     firstNonEmptyStr(r.ActiveForm, r.ActiveSnake),
		Suggested:      r.Suggested,
		SuggestedAtMs:  max(int64(0), r.SuggestedAtMs),
		AddedByAgent:   r.AddedByAgent || r.AddedSnake,
		UserEdited:     r.UserEdited || r.UserSnake,
		Comments:       cleanStringSlice(r.Comments, false),
		DurationSec:    max(0, dur),
		Error:          strings.TrimSpace(r.Error),
		Substeps:       cleanStringSlice(r.Substeps, false),
	}
	return nil
}

// ToTodoItem 将统一计划步骤无损投影为兼容 TodoItem。
func (s PlanStep) ToTodoItem() TodoItem {
	st := s.State
	if st == "" {
		st = TodoPending
	}
	return TodoItem{
		ID:             strings.TrimSpace(s.ID),
		Content:        strings.TrimSpace(s.Title),
		Status:         st,
		ActiveForm:     strings.TrimSpace(s.ActiveForm),
		Note:           strings.TrimSpace(s.Note),
		Error:          strings.TrimSpace(s.Error),
		DurationSec:    max(0, s.DurationSec),
		Substeps:       slices.Clone(s.Substeps),
		DetailMarkdown: strings.TrimSpace(s.DetailMarkdown),
		Files:          slices.Clone(s.Files),
		Suggested:      s.Suggested,
		AddedByAgent:   s.AddedByAgent,
		UserEdited:     s.UserEdited,
		Comments:       slices.Clone(s.Comments),
	}
}

// PlanStepFromTodoItem 将兼容 TodoItem 无损提升为统一 PlanStep。
func PlanStepFromTodoItem(it TodoItem) PlanStep {
	st := it.Status
	if st == "" {
		st = TodoPending
	}
	return PlanStep{
		ID:             strings.TrimSpace(it.ID),
		Title:          strings.TrimSpace(it.Content),
		DetailMarkdown: strings.TrimSpace(it.DetailMarkdown),
		Files:          cleanStringSlice(it.Files, true),
		Note:           strings.TrimSpace(it.Note),
		State:          st,
		ActiveForm:     strings.TrimSpace(it.ActiveForm),
		Suggested:      it.Suggested,
		AddedByAgent:   it.AddedByAgent,
		UserEdited:     it.UserEdited,
		Comments:       cleanStringSlice(it.Comments, false),
		DurationSec:    max(0, it.DurationSec),
		Error:          strings.TrimSpace(it.Error),
		Substeps:       cleanStringSlice(it.Substeps, false),
	}
}

// PlanStepsToTodos 批量将 PlanStep 转换为 TodoItem。
func PlanStepsToTodos(steps []PlanStep) []TodoItem {
	if len(steps) == 0 {
		return nil
	}
	out := make([]TodoItem, len(steps))
	for i, st := range steps {
		out[i] = st.ToTodoItem()
	}
	return out
}

// TodosToPlanSteps 批量将 TodoItem 转换为 PlanStep。
func TodosToPlanSteps(items []TodoItem) []PlanStep {
	if len(items) == 0 {
		return nil
	}
	out := make([]PlanStep, len(items))
	for i, it := range items {
		out[i] = PlanStepFromTodoItem(it)
	}
	return out
}

// ClonePlanStep 返回 PlanStep 的深拷贝。
func ClonePlanStep(s PlanStep) PlanStep {
	cp := s
	cp.Files = slices.Clone(s.Files)
	cp.Comments = slices.Clone(s.Comments)
	cp.Substeps = slices.Clone(s.Substeps)
	return cp
}

// ClonePlanSteps 返回 PlanStep 切片的深拷贝。
func ClonePlanSteps(steps []PlanStep) []PlanStep {
	if len(steps) == 0 {
		return nil
	}
	out := make([]PlanStep, len(steps))
	for i, st := range steps {
		out[i] = ClonePlanStep(st)
	}
	return out
}

// PlanReport 表示计划全部收口后的结构化完成报告。
type PlanReport struct {
	Summary          string   `json:"summary"`
	Highlights       []string `json:"highlights,omitempty"`
	FilesChanged     []string `json:"filesChanged,omitempty"`
	Verification     string   `json:"verification,omitempty"`
	TotalDurationSec int      `json:"totalDurationSec,omitempty"`
	CompletedCount   int      `json:"completedCount"`
	SkippedCount     int      `json:"skippedCount,omitempty"`
	FailedCount      int      `json:"failedCount,omitempty"`
	GeneratedAt      int64    `json:"generatedAt,omitempty"`
}

// Clone 返回 PlanReport 的深拷贝。
func (r *PlanReport) Clone() *PlanReport {
	if r == nil {
		return nil
	}
	cp := *r
	cp.Highlights = slices.Clone(r.Highlights)
	cp.FilesChanged = slices.Clone(r.FilesChanged)
	return &cp
}

// UnifiedPlan 是计划草案、执行清单与完成报告的单一事实源结构。
type UnifiedPlan struct {
	PlanID           string      `json:"planId"`
	SessionID        string      `json:"sessionId,omitempty"`
	Title            string      `json:"title,omitempty"`
	Goal             string      `json:"goal,omitempty"`
	ModelName        string      `json:"modelName,omitempty"`
	ProviderID       string      `json:"providerId,omitempty"`
	Phase            PlanPhase   `json:"phase"`
	PlanFile         string      `json:"file,omitempty"`
	Steps            []PlanStep  `json:"steps"`
	MarkdownFallback string      `json:"markdownFallback,omitempty"`
	Report           *PlanReport `json:"report,omitempty"`
	Revision         uint64      `json:"revision,omitempty"`
	CreatedAt        int64       `json:"createdAt,omitempty"`
	UpdatedAt        int64       `json:"updatedAt,omitempty"`
}

// PlanDraft 为 UnifiedPlan 的语义别名，供草案阶段调用方直接使用。
type PlanDraft = UnifiedPlan

// Clone 返回 UnifiedPlan 的完整深拷贝。
func (p *UnifiedPlan) Clone() *UnifiedPlan {
	if p == nil {
		return nil
	}
	cp := *p
	cp.Steps = ClonePlanSteps(p.Steps)
	cp.Report = p.Report.Clone()
	return &cp
}

// DisplayGoal 返回用于卡片副标题的目标文案（优先 Goal，次选 Title，再回退 Markdown 首个标题）。
func (p *UnifiedPlan) DisplayGoal() string {
	if p == nil {
		return ""
	}
	if g := strings.TrimSpace(p.Goal); g != "" {
		return g
	}
	if t := strings.TrimSpace(p.Title); t != "" {
		return t
	}
	return firstMarkdownHeading(p.MarkdownFallback)
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
