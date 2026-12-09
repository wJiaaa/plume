// unified_plan_protocol.go 封装 todo_write 与 submit_plan 的统一入参结算、报告融合与结构化 JSON Schema 构造。
package workflow

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// TodoWriteInput 是升级后 todo_write 工具的入参（100% 向后兼容仅传 todos 的历史调用）。
type TodoWriteInput struct {
	PlanID string      `json:"planId,omitempty"`
	Goal   string      `json:"goal,omitempty"`
	Phase  PlanPhase   `json:"phase,omitempty"`
	Todos  []TodoItem  `json:"todos"`
	Report *PlanReport `json:"report,omitempty"`
}

// PlanRequestPayload 是 submit_plan 经 30 分钟非审批通道发往前端的载荷（保留顶层 title/plan/file 字符串兼容）。
type PlanRequestPayload struct {
	Title  string       `json:"title"`
	Plan   string       `json:"plan"`
	File   string       `json:"file"`
	PlanID string       `json:"planId,omitempty"`
	Goal   string       `json:"goal,omitempty"`
	Steps  []PlanStep   `json:"steps,omitempty"`
	Draft  *UnifiedPlan `json:"draft,omitempty"`
}

// PlanSettlement 汇总 submit_plan 用户决策后的落盘内容、序列化 Details 与返回给模型的正文。
type PlanSettlement struct {
	Action           PlanDecisionAction
	Expired          bool
	Declined         bool
	NeedRewriteFile  bool
	FinalTitle       string
	FinalPlanBody    string
	Notes            string
	Details          PlanDetails
	DetailsJSON      json.RawMessage
	Content          string
	Summary          string
	Status           string
	FinalUnifiedPlan *UnifiedPlan
}

// BuildTodoWriteOutcome 校验 todo_write 入参，推导运行/完成阶段，收口时自动汇聚 PlanReport 并输出兼容正文。
func BuildTodoWriteOutcome(in TodoWriteInput, soloToolCall bool, now time.Time) (json.RawMessage, string, string, error) {
	items, stats, err := ValidateTodos(in.Todos)
	if err != nil {
		return nil, "", "", err
	}
	phase := NormalizePlanPhase(in.Phase, "")
	if phase == "" {
		if AllCompleted(items) {
			phase = PhaseDone
		} else {
			phase = PhaseRunning
		}
	}
	var report *PlanReport
	if phase == PhaseDone || in.Report != nil {
		up := &UnifiedPlan{
			PlanID: strings.TrimSpace(in.PlanID),
			Goal:   strings.TrimSpace(in.Goal),
			Phase:  phase,
			Steps:  TodosToPlanSteps(items),
		}
		summaryHint := ""
		if in.Report != nil {
			summaryHint = in.Report.Summary
		}
		merged := SynthesizePlanReport(up, summaryHint, now)
		if in.Report != nil {
			if hl := cleanStringSlice(in.Report.Highlights, true); len(hl) > 0 {
				merged.Highlights = hl
			}
			if fc := cleanStringSlice(in.Report.FilesChanged, true); len(fc) > 0 {
				merged.FilesChanged = cleanStringSlice(append(merged.FilesChanged, fc...), true)
			}
			if v := strings.TrimSpace(in.Report.Verification); v != "" {
				merged.Verification = v
			}
			if in.Report.TotalDurationSec > 0 {
				merged.TotalDurationSec = in.Report.TotalDurationSec
			}
		}
		report = &merged
	}
	det, _ := json.Marshal(TodoDetails{
		PlanID: strings.TrimSpace(in.PlanID),
		Goal:   strings.TrimSpace(in.Goal),
		Phase:  phase,
		Todos:  items,
		Stats:  stats,
		Report: report,
	})
	content := formatTodoUpdateContent(stats)
	if soloToolCall && HasOpenTodos(items) {
		content += SoloTodoNote
	}
	summary := fmt.Sprintf("待办 %d/%d 完成", stats.Completed, stats.Total)
	return det, content, summary, nil
}

func formatTodoUpdateContent(stats TodoStats) string {
	if stats.Skipped == 0 && stats.Failed == 0 {
		return fmt.Sprintf("Todo list updated (%d total: %d completed, %d in_progress, %d pending).",
			stats.Total, stats.Completed, stats.InProgress, stats.Pending)
	}
	parts := []string{fmt.Sprintf("%d completed", stats.Completed)}
	if stats.Skipped > 0 {
		parts = append(parts, fmt.Sprintf("%d skipped", stats.Skipped))
	}
	if stats.Failed > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", stats.Failed))
	}
	parts = append(parts, fmt.Sprintf("%d in_progress", stats.InProgress), fmt.Sprintf("%d pending", stats.Pending))
	return fmt.Sprintf("Todo list updated (%d total: %s).", stats.Total, strings.Join(parts, ", "))
}

// SettlePlanDecision 依据用户对 submit_plan 的回复（批准锁定 / Keep planning / 修订 / 拒绝 / 超时）构造完整结算结果。
func SettlePlanDecision(in PlanInput, baseline *UnifiedPlan, planFile string, reply PlanReply, now time.Time) PlanSettlement {
	if baseline == nil {
		_, baseline, _ = NormalizePlanInput(in, "", "")
	}
	if baseline == nil {
		baseline = &UnifiedPlan{PlanID: in.PlanID, Title: in.Title, Goal: in.Goal, PlanFile: planFile, Phase: PhaseDraft, MarkdownFallback: in.Plan}
	}
	baseTitle := firstNonEmptyStr(in.Title, baseline.Title)
	baseGoal := baseline.DisplayGoal()
	basePlan := firstNonEmptyStr(in.Plan, baseline.RenderMarkdown())

	if reply.Expired {
		det := PlanDetails{
			PlanID: baseline.PlanID, Title: baseTitle, Goal: baseGoal, Plan: basePlan,
			File: planFile, Status: "expired", Phase: PhaseDraft, Steps: ClonePlanSteps(baseline.Steps),
		}
		raw, _ := json.Marshal(det)
		return PlanSettlement{
			Expired: true, FinalTitle: baseTitle, FinalPlanBody: basePlan,
			Details: det, DetailsJSON: raw, Status: "unanswered",
			Content: "Plan approval timed out after 30 minutes without a response.", Summary: "计划超时未响应",
		}
	}
	action := reply.ResolvedAction()
	if action == PlanDecisionDecline {
		det := PlanDetails{
			PlanID: baseline.PlanID, Title: baseTitle, Goal: baseGoal, Plan: basePlan,
			File: planFile, Status: "declined", Phase: PhaseDraft, Steps: ClonePlanSteps(baseline.Steps),
		}
		raw, _ := json.Marshal(det)
		return PlanSettlement{
			Action: PlanDecisionDecline, Declined: true, FinalTitle: baseTitle, FinalPlanBody: basePlan,
			Details: det, DetailsJSON: raw, Status: "unanswered",
			Content: "User declined the plan without requesting revisions.", Summary: "计划已拒绝",
		}
	}
	if action == PlanDecisionKeepPlanning || action == PlanDecisionRevise {
		return settlePlanReviseOrKeep(action, baseline, baseTitle, basePlan, planFile, reply)
	}
	return settlePlanApprove(baseline, baseTitle, basePlan, planFile, reply, now)
}

func settlePlanReviseOrKeep(action PlanDecisionAction, baseline *UnifiedPlan, baseTitle, basePlan, planFile string, reply PlanReply) PlanSettlement {
	revised := baseline.Clone()
	if reply.RevisedPlan != nil {
		revised = reply.RevisedPlan.Clone()
		if revised.PlanID == "" {
			revised.PlanID = baseline.PlanID
		}
		if strings.TrimSpace(revised.Title) == "" {
			revised.Title = baseTitle
		}
		if strings.TrimSpace(revised.Goal) == "" {
			revised.Goal = baseline.DisplayGoal()
		}
		revised.Steps = normalizePlanSteps(revised.Steps, false)
	}
	revised.Phase = PhaseReviewing
	diff := resolveRevisionDiff(baseline, revised, reply.RevisionDiff)
	var diffPtr *PlanRevisionDiff
	if diff.HasChanges() {
		diffCopy := diff
		diffPtr = &diffCopy
	}
	fb := strings.TrimSpace(reply.Feedback)
	statusStr := "revise"
	summary := "需要修改计划"
	content := ""
	if action == PlanDecisionKeepPlanning {
		statusStr = "keep_planning"
		summary = "继续规划复核"
		content = BuildUserRevisionPrompt(baseline, revised, PlanDecisionKeepPlanning, fb)
	} else {
		if fb == "" {
			fb = "Please revise the plan and resubmit."
		}
		content = "User requested revisions to the plan:\n" + fb + "\n\nUpdate your plan and call `submit_plan` again."
		if diff.HasChanges() {
			content += "\n\n" + BuildUserRevisionPrompt(baseline, revised, PlanDecisionRevise, "")
		}
	}
	finalBody := basePlan
	if diff.HasChanges() && len(revised.Steps) > 0 {
		finalBody = revised.RenderMarkdown()
	}
	det := PlanDetails{
		PlanID: revised.PlanID, Title: revised.Title, Goal: revised.DisplayGoal(),
		Plan: finalBody, File: planFile, Status: statusStr, Phase: PhaseReviewing,
		Steps: ClonePlanSteps(revised.Steps), RevisionDiff: diffPtr, Feedback: fb,
	}
	raw, _ := json.Marshal(det)
	return PlanSettlement{
		Action: action, FinalTitle: det.Title, FinalPlanBody: finalBody,
		Details: det, DetailsJSON: raw, Content: content, Summary: summary, FinalUnifiedPlan: revised,
	}
}

func settlePlanApprove(baseline *UnifiedPlan, baseTitle, basePlan, planFile string, reply PlanReply, now time.Time) PlanSettlement {
	finalPlan := baseline.Clone()
	if reply.RevisedPlan != nil {
		finalPlan = reply.RevisedPlan.Clone()
		if finalPlan.PlanID == "" {
			finalPlan.PlanID = baseline.PlanID
		}
		if strings.TrimSpace(finalPlan.Title) == "" {
			finalPlan.Title = baseTitle
		}
		if strings.TrimSpace(finalPlan.Goal) == "" {
			finalPlan.Goal = baseline.DisplayGoal()
		}
	}
	// 批准锁定时清理空标题草稿行并原地切入 PhaseRunning（绝不重置 PlanID）。
	finalPlan.Steps = normalizePlanSteps(finalPlan.Steps, true)
	finalPlan.Phase = PhaseRunning
	finalPlan.PlanFile = planFile
	if !now.IsZero() {
		finalPlan.UpdatedAt = now.UnixMilli()
	}

	diff := resolveRevisionDiff(baseline, finalPlan, reply.RevisionDiff)
	var diffPtr *PlanRevisionDiff
	if diff.HasChanges() {
		diffCopy := diff
		diffPtr = &diffCopy
	}
	finalTitle := strings.TrimSpace(finalPlan.Title)
	if finalTitle == "" {
		finalTitle = baseTitle
	}
	finalBody := basePlan
	if diff.HasChanges() && len(finalPlan.Steps) > 0 {
		finalBody = finalPlan.RenderMarkdown()
	} else if finalBody == "" {
		finalBody = finalPlan.RenderMarkdown()
	}
	finalPlan.MarkdownFallback = finalBody

	notes := strings.TrimSpace(reply.Note)
	det := PlanDetails{
		PlanID: finalPlan.PlanID, Title: finalTitle, Goal: finalPlan.DisplayGoal(),
		Plan: finalBody, File: planFile, Status: "approved", Phase: PhaseRunning,
		Steps: ClonePlanSteps(finalPlan.Steps), RevisionDiff: diffPtr,
		Notes: notes, Handoff: reply.Handoff, HandoffModel: reply.HandoffModel,
	}
	raw, _ := json.Marshal(det)

	msg := fmt.Sprintf("Plan approved and saved to `%s`. Plan Mode is now turned off; proceed to implement the plan step by step.", filepath.ToSlash(planFile))
	if notes != "" {
		msg += "\n\nUser approval notes:\n" + notes
	}
	if len(finalPlan.Steps) > 0 && (diff.HasChanges() || len(baseline.Steps) > 0) {
		msg += "\n\n" + BuildUserRevisionPrompt(baseline, finalPlan, PlanDecisionApprove, "")
	}
	return PlanSettlement{
		Action:           PlanDecisionApprove,
		NeedRewriteFile:  notes != "" || diff.HasChanges(),
		FinalTitle:       finalTitle,
		FinalPlanBody:    finalBody,
		Notes:            notes,
		Details:          det,
		DetailsJSON:      raw,
		Content:          msg,
		Summary:          "计划已批准",
		FinalUnifiedPlan: finalPlan,
	}
}

func resolveRevisionDiff(baseline, revised *UnifiedPlan, provided *PlanRevisionDiff) PlanRevisionDiff {
	computed := BuildPlanRevisionDiff(baseline, revised)
	if computed.HasChanges() {
		return computed
	}
	if provided != nil && provided.HasChanges() {
		return *provided
	}
	return computed
}

// TodoWriteInputSchema 返回升级后 todo_write 工具的 JSON Schema。
func TodoWriteInputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"planId": map[string]any{"type": "string"},
			"goal":   map[string]any{"type": "string"},
			"phase":  map[string]any{"type": "string", "enum": []string{"running", "paused", "done"}},
			"todos": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":              map[string]any{"type": "string"},
						"content":         map[string]any{"type": "string"},
						"status":          map[string]any{"type": "string", "enum": []string{"pending", "in_progress", "completed", "failed", "skipped"}},
						"activeForm":      map[string]any{"type": "string"},
						"detailMarkdown":  map[string]any{"type": "string"},
						"detail_markdown": map[string]any{"type": "string"},
						"files":           map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"note":            map[string]any{"type": "string"},
						"error":           map[string]any{"type": "string"},
						"durationSec":     map[string]any{"type": "integer"},
						"suggested":       map[string]any{"type": "boolean"},
						"addedByAgent":    map[string]any{"type": "boolean"},
						"userEdited":      map[string]any{"type": "boolean"},
						"comments":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"substeps":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					},
					"required": []string{"id", "content", "status"},
				},
			},
			"report": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"summary":          map[string]any{"type": "string"},
					"highlights":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"filesChanged":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"verification":     map[string]any{"type": "string"},
					"totalDurationSec": map[string]any{"type": "integer"},
				},
			},
		},
		"required": []string{"todos"},
	}
}

// SubmitPlanInputSchema 返回升级后 submit_plan 工具的 JSON Schema（原生支持结构化 goal+steps 并向后兼容 title+plan）。
func SubmitPlanInputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"planId": map[string]any{"type": "string"},
			"title":  map[string]any{"type": "string"},
			"goal":   map[string]any{"type": "string"},
			"steps": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"id":              map[string]any{"type": "string"},
						"title":           map[string]any{"type": "string"},
						"detail_markdown": map[string]any{"type": "string"},
						"detailMarkdown":  map[string]any{"type": "string"},
						"files":           map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"note":            map[string]any{"type": "string"},
						"suggested":       map[string]any{"type": "boolean"},
					},
					"required": []string{"title"},
				},
			},
			"plan": map[string]any{"type": "string"},
		},
	}
}
