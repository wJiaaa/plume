// unified_plan_diff.go 提供 Draft 用户修订结构化 Diff 计算、AI Review/执行指令提示词生成与完成报告汇聚纯函数。
package workflow

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// StepRename 记录单步节点标题修订。
type StepRename struct {
	StepID string `json:"stepId"`
	From   string `json:"from"`
	To     string `json:"to"`
}

// StepDetailEdit 记录用户在右侧边栏对单个节点的详细方案、目标文件或批注的修订摘要。
type StepDetailEdit struct {
	StepID         string   `json:"stepId"`
	Title          string   `json:"title"`
	DetailChanged  bool     `json:"detailChanged,omitempty"`
	DetailMarkdown string   `json:"detailMarkdown,omitempty"`
	FilesAdded     []string `json:"filesAdded,omitempty"`
	FilesRemoved   []string `json:"filesRemoved,omitempty"`
	Files          []string `json:"files,omitempty"`
	CommentsAdded  []string `json:"commentsAdded,omitempty"`
	Comments       []string `json:"comments,omitempty"`
}

// PlanRevisionDiff 精确描述用户在 Draft 态与右侧详情面板对计划所做的全部结构化变更。
type PlanRevisionDiff struct {
	GoalChanged  bool             `json:"goalChanged,omitempty"`
	OldGoal      string           `json:"oldGoal,omitempty"`
	NewGoal      string           `json:"newGoal,omitempty"`
	AddedSteps   []PlanStep       `json:"addedSteps,omitempty"`
	RemovedSteps []PlanStep       `json:"removedSteps,omitempty"`
	RenamedSteps []StepRename     `json:"renamedSteps,omitempty"`
	Reordered    bool             `json:"reordered,omitempty"`
	OldOrder     []string         `json:"oldOrder,omitempty"`
	NewOrder     []string         `json:"newOrder,omitempty"`
	DetailEdits  []StepDetailEdit `json:"detailEdits,omitempty"`
}

// HasChanges 报告基线计划与修订计划之间是否存在任意实质变更。
func (d PlanRevisionDiff) HasChanges() bool {
	return d.GoalChanged ||
		len(d.AddedSteps) > 0 ||
		len(d.RemovedSteps) > 0 ||
		len(d.RenamedSteps) > 0 ||
		d.Reordered ||
		len(d.DetailEdits) > 0
}

// BuildPlanRevisionDiff 对比基线与修订后的 UnifiedPlan，汇总 Goal、增删步骤、改名、重排与节点细节/文件/批注差异。
func BuildPlanRevisionDiff(baseline, revised *UnifiedPlan) PlanRevisionDiff {
	var diff PlanRevisionDiff
	if baseline == nil && revised == nil {
		return diff
	}
	if baseline == nil {
		diff.GoalChanged = strings.TrimSpace(revised.Goal) != ""
		diff.NewGoal = strings.TrimSpace(revised.Goal)
		diff.AddedSteps = ClonePlanSteps(revised.Steps)
		return diff
	}
	if revised == nil {
		diff.RemovedSteps = ClonePlanSteps(baseline.Steps)
		return diff
	}

	oldGoal := strings.TrimSpace(baseline.Goal)
	newGoal := strings.TrimSpace(revised.Goal)
	if oldGoal != newGoal {
		diff.GoalChanged = true
		diff.OldGoal = oldGoal
		diff.NewGoal = newGoal
	}

	baseByID := make(map[string]PlanStep, len(baseline.Steps))
	baseIDs := make([]string, 0, len(baseline.Steps))
	for _, st := range baseline.Steps {
		baseByID[st.ID] = st
		baseIDs = append(baseIDs, st.ID)
	}
	revByID := make(map[string]PlanStep, len(revised.Steps))
	revIDs := make([]string, 0, len(revised.Steps))
	for _, st := range revised.Steps {
		revByID[st.ID] = st
		revIDs = append(revIDs, st.ID)
	}

	for _, st := range baseline.Steps {
		if _, ok := revByID[st.ID]; !ok {
			diff.RemovedSteps = append(diff.RemovedSteps, ClonePlanStep(st))
		}
	}
	for _, st := range revised.Steps {
		prev, existed := baseByID[st.ID]
		if !existed {
			diff.AddedSteps = append(diff.AddedSteps, ClonePlanStep(st))
			continue
		}
		if strings.TrimSpace(prev.Title) != strings.TrimSpace(st.Title) {
			diff.RenamedSteps = append(diff.RenamedSteps, StepRename{
				StepID: st.ID,
				From:   strings.TrimSpace(prev.Title),
				To:     strings.TrimSpace(st.Title),
			})
		}
		if ed, changed := diffStepDetails(prev, st); changed {
			diff.DetailEdits = append(diff.DetailEdits, ed)
		}
	}

	// 仅比较双方共有的步骤相对顺序，避免单纯增删步骤被误报为拖拽重排。
	var commonOld, commonNew []string
	for _, id := range baseIDs {
		if _, ok := revByID[id]; ok {
			commonOld = append(commonOld, id)
		}
	}
	for _, id := range revIDs {
		if _, ok := baseByID[id]; ok {
			commonNew = append(commonNew, id)
		}
	}
	if len(commonOld) > 1 && !slices.Equal(commonOld, commonNew) {
		diff.Reordered = true
		diff.OldOrder = baseIDs
		diff.NewOrder = revIDs
	}
	return diff
}

func diffStepDetails(prev, cur PlanStep) (StepDetailEdit, bool) {
	oldDetail := strings.TrimSpace(prev.DetailMarkdown)
	newDetail := strings.TrimSpace(cur.DetailMarkdown)
	detailChanged := oldDetail != newDetail

	oldFiles := cleanStringSlice(prev.Files, true)
	newFiles := cleanStringSlice(cur.Files, true)
	filesAdded, filesRemoved := diffStringSet(oldFiles, newFiles)

	oldComments := cleanStringSlice(prev.Comments, false)
	newComments := cleanStringSlice(cur.Comments, false)
	commentsAdded := diffAddedComments(oldComments, newComments)
	commentsChanged := !slices.Equal(oldComments, newComments)

	if !detailChanged && len(filesAdded) == 0 && len(filesRemoved) == 0 && !commentsChanged {
		return StepDetailEdit{}, false
	}
	return StepDetailEdit{
		StepID:         cur.ID,
		Title:          strings.TrimSpace(cur.Title),
		DetailChanged:  detailChanged,
		DetailMarkdown: newDetail,
		FilesAdded:     filesAdded,
		FilesRemoved:   filesRemoved,
		Files:          newFiles,
		CommentsAdded:  commentsAdded,
		Comments:       newComments,
	}, true
}

func diffStringSet(oldItems, newItems []string) (added, removed []string) {
	oldSet := make(map[string]bool, len(oldItems))
	for _, v := range oldItems {
		oldSet[v] = true
	}
	newSet := make(map[string]bool, len(newItems))
	for _, v := range newItems {
		newSet[v] = true
		if !oldSet[v] {
			added = append(added, v)
		}
	}
	for _, v := range oldItems {
		if !newSet[v] {
			removed = append(removed, v)
		}
	}
	return added, removed
}

func diffAddedComments(oldItems, newItems []string) []string {
	counts := make(map[string]int, len(oldItems))
	for _, c := range oldItems {
		counts[c]++
	}
	var added []string
	for _, c := range newItems {
		if counts[c] > 0 {
			counts[c]--
			continue
		}
		added = append(added, c)
	}
	return added
}

// BuildUserRevisionPrompt 生成给模型消费的结构化修订摘要与后续动作指令（支持 Keep planning 与 Approve）。
func BuildUserRevisionPrompt(baseline, revised *UnifiedPlan, action PlanDecisionAction, extraFeedback string) string {
	target := revised
	if target == nil {
		target = baseline
	}
	diff := BuildPlanRevisionDiff(baseline, target)
	var b strings.Builder

	switch action {
	case PlanDecisionKeepPlanning:
		b.WriteString("The user clicked \"Keep planning\" and requested an AI review of the current plan draft.\n")
	case PlanDecisionApprove:
		b.WriteString("The user approved and locked the plan. Follow the approved steps in order and keep step IDs consistent when calling `todo_write`.\n")
	default:
		b.WriteString("The user requested revisions to the plan.\n")
	}

	if diff.HasChanges() {
		b.WriteString("\n### User Revisions\n")
		writeRevisionDiffLines(&b, diff)
	}
	if fb := strings.TrimSpace(extraFeedback); fb != "" {
		b.WriteString("\n### Additional User Feedback\n")
		b.WriteString(fb)
		b.WriteString("\n")
	}
	if target != nil && len(target.Steps) > 0 {
		b.WriteString("\n### Current Plan Structure\n")
		if goal := target.DisplayGoal(); goal != "" {
			b.WriteString("Goal: " + goal + "\n")
		}
		for i, st := range target.Steps {
			fmt.Fprintf(&b, "%d. [%s] %s", i+1, st.ID, strings.TrimSpace(st.Title))
			if st.UserEdited {
				b.WriteString(" (user edited)")
			}
			b.WriteString("\n")
			if len(st.Files) > 0 {
				b.WriteString("   Files: " + strings.Join(st.Files, ", ") + "\n")
			}
			if d := strings.TrimSpace(st.DetailMarkdown); d != "" {
				b.WriteString("   Detail: " + d + "\n")
			}
			for _, cm := range st.Comments {
				b.WriteString("   User comment: " + cm + "\n")
			}
		}
	}

	if action == PlanDecisionKeepPlanning {
		b.WriteString("\nReview the user's edits and comments, preserve all user-authored changes and step IDs, add or refine any missing steps with `suggested: true`, and call `submit_plan` again.")
	} else if action == PlanDecisionApprove {
		b.WriteString("\nExecute the locked plan step by step, report real-time progress with `todo_write` using the exact step IDs above, and include a concise `report` summary when all steps finish.")
	}
	return strings.TrimSpace(b.String())
}

func writeRevisionDiffLines(b *strings.Builder, diff PlanRevisionDiff) {
	if diff.GoalChanged {
		fmt.Fprintf(b, "- Goal updated: %q -> %q\n", diff.OldGoal, diff.NewGoal)
	}
	for _, st := range diff.AddedSteps {
		fmt.Fprintf(b, "- Added step [%s]: %s\n", st.ID, strings.TrimSpace(st.Title))
	}
	for _, st := range diff.RemovedSteps {
		fmt.Fprintf(b, "- Removed step [%s]: %s\n", st.ID, strings.TrimSpace(st.Title))
	}
	for _, rn := range diff.RenamedSteps {
		fmt.Fprintf(b, "- Renamed step [%s]: %q -> %q\n", rn.StepID, rn.From, rn.To)
	}
	if diff.Reordered {
		fmt.Fprintf(b, "- Reordered steps: %s -> %s\n", strings.Join(diff.OldOrder, ", "), strings.Join(diff.NewOrder, ", "))
	}
	for _, ed := range diff.DetailEdits {
		var parts []string
		if ed.DetailChanged {
			parts = append(parts, "updated detail_markdown")
		}
		if len(ed.FilesAdded) > 0 {
			parts = append(parts, "added files ["+strings.Join(ed.FilesAdded, ", ")+"]")
		}
		if len(ed.FilesRemoved) > 0 {
			parts = append(parts, "removed files ["+strings.Join(ed.FilesRemoved, ", ")+"]")
		}
		if len(ed.CommentsAdded) > 0 {
			parts = append(parts, "added comments ["+strings.Join(ed.CommentsAdded, "; ")+"]")
		}
		if len(parts) == 0 {
			parts = append(parts, "updated comments")
		}
		fmt.Fprintf(b, "- Edited node [%s] (%s): %s\n", ed.StepID, ed.Title, strings.Join(parts, "; "))
	}
}

// SynthesizePlanReport 根据最终步骤状态、子活动、涉及文件与模型总评自动汇聚结构化 PlanReport。
func SynthesizePlanReport(plan *UnifiedPlan, modelSummary string, now time.Time) PlanReport {
	if now.IsZero() {
		now = time.Now()
	}
	rep := PlanReport{GeneratedAt: now.UnixMilli()}
	if plan == nil {
		rep.Summary = strings.TrimSpace(modelSummary)
		return rep
	}

	var highlights, filesRaw, verifyNotes []string
	for _, st := range plan.Steps {
		if st.DurationSec > 0 {
			rep.TotalDurationSec += st.DurationSec
		}
		filesRaw = append(filesRaw, st.Files...)
		switch st.State {
		case TodoCompleted:
			rep.CompletedCount++
			title := strings.TrimSpace(st.Title)
			if title != "" {
				if note := strings.TrimSpace(st.Note); note != "" {
					highlights = append(highlights, title+" — "+note)
				} else {
					highlights = append(highlights, title)
				}
			}
			if isVerificationText(title) {
				if len(st.Substeps) > 0 {
					verifyNotes = append(verifyNotes, st.Substeps[len(st.Substeps)-1])
				} else {
					verifyNotes = append(verifyNotes, title)
				}
			}
		case TodoSkipped:
			rep.SkippedCount++
		case TodoFailed:
			rep.FailedCount++
		}
		for _, sub := range st.Substeps {
			if f := extractBacktickFiles(sub); len(f) > 0 {
				filesRaw = append(filesRaw, f...)
			}
			if isVerificationText(sub) {
				verifyNotes = append(verifyNotes, strings.TrimSpace(sub))
			}
		}
	}

	rep.FilesChanged = cleanStringSlice(filesRaw, true)
	rep.Highlights = cleanStringSlice(highlights, true)
	if len(verifyNotes) > 0 {
		rep.Verification = strings.Join(cleanStringSlice(verifyNotes, true), "; ")
	}
	rep.Summary = strings.TrimSpace(modelSummary)
	if rep.Summary == "" {
		rep.Summary = buildFallbackReportSummary(plan, rep)
	}
	return rep
}

func isVerificationText(text string) bool {
	low := strings.ToLower(strings.TrimSpace(text))
	for _, kw := range []string{"test", "verify", "check", "lint", "vet", "build", "验证", "测试", "检查", "构建"} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func buildFallbackReportSummary(plan *UnifiedPlan, rep PlanReport) string {
	goal := ""
	if plan != nil {
		goal = plan.DisplayGoal()
	}
	counts := fmt.Sprintf("%d completed", rep.CompletedCount)
	if rep.SkippedCount > 0 {
		counts += fmt.Sprintf(", %d skipped", rep.SkippedCount)
	}
	if rep.FailedCount > 0 {
		counts += fmt.Sprintf(", %d failed", rep.FailedCount)
	}
	if goal != "" {
		return fmt.Sprintf("%s (%s)", goal, counts)
	}
	return fmt.Sprintf("Plan finished (%s)", counts)
}
