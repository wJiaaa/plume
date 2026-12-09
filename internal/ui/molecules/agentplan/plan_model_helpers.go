// plan_model_helpers.go 提供默认本地化文案兜底、耗时格式化、计划进度指标汇聚、
// 快照结构等值判定与 Footer 状态文案解析，保持数据模型零冗余渲染。
package agentplan

import (
	"fmt"
	"slices"
	"strings"
)

func (l Labels) withDefaults() Labels {
	l = l.withCoreDefaults()
	l = l.withDraftDefaults()
	l = l.withReportDefaults()
	return l
}

func (l Labels) withCoreDefaults() Labels {
	if l.PlanTitle == "" {
		l.PlanTitle = "Plan"
	}
	if l.StepCount == nil {
		l.StepCount = func(n int) string {
			if n == 1 {
				return "1 step"
			}
			return fmt.Sprintf("%d steps", n)
		}
	}
	if l.ProgressCount == nil {
		l.ProgressCount = func(done, total int) string {
			return fmt.Sprintf("%d of %d", done, total)
		}
	}
	if l.AddedByAgent == "" {
		l.AddedByAgent = "Added by agent"
	}
	if l.FailedBadge == "" {
		l.FailedBadge = "Failed"
	}
	if l.SkippedBadge == "" {
		l.SkippedBadge = "Skipped"
	}
	if l.Retry == "" {
		l.Retry = "Retry"
	}
	if l.RetryTip == "" {
		l.RetryTip = "Retry step"
	}
	if l.Skip == "" {
		l.Skip = "Skip"
	}
	if l.Pause == "" {
		l.Pause = "Pause"
	}
	if l.Resume == "" {
		l.Resume = "Resume"
	}
	if l.RunningStep == nil {
		l.RunningStep = func(step int) string { return fmt.Sprintf("Running step %d", step) }
	}
	if l.PausedAtStep == nil {
		l.PausedAtStep = func(step int) string { return fmt.Sprintf("Paused at step %d", step) }
	}
	if l.FailedAtStep == nil {
		l.FailedAtStep = func(step int) string { return fmt.Sprintf("Step %d failed", step) }
	}
	if l.StalledAtStep == nil {
		l.StalledAtStep = func(step int) string { return fmt.Sprintf("Stopped at step %d", step) }
	}
	if l.NotStarted == "" {
		l.NotStarted = "Not started"
	}
	if l.CompletedSummary == nil {
		l.CompletedSummary = func(dur string) string { return "Completed · " + dur }
	}
	if l.CompletedPlain == "" {
		l.CompletedPlain = "Completed"
	}
	if l.PendingCount == nil {
		l.PendingCount = func(n int) string { return fmt.Sprintf("%d to go", n) }
	}
	if l.SubstepCount == nil {
		l.SubstepCount = func(n int) string { return fmt.Sprintf("%d actions", n) }
	}
	if l.SubstepShowAll == nil {
		l.SubstepShowAll = func(n int) string { return fmt.Sprintf("Show all %d actions", n) }
	}
	if l.SubstepShowLess == "" {
		l.SubstepShowLess = "Show recent"
	}
	return l
}

func (l Labels) withDraftDefaults() Labels {
	if l.AddStep == "" {
		l.AddStep = "Add step"
	}
	if l.AddStepPlaceholder == "" {
		l.AddStepPlaceholder = "Describe the step"
	}
	if l.CancelAddStep == "" {
		l.CancelAddStep = "Cancel"
	}
	if l.KeepPlanning == "" {
		l.KeepPlanning = "Keep planning"
	}
	if l.ReviewingPlan == "" {
		l.ReviewingPlan = "Reviewing…"
	}
	if l.ApprovePlan == "" {
		l.ApprovePlan = "Approve plan"
	}
	if l.SuggestedBadge == "" {
		l.SuggestedBadge = "Suggested"
	}
	if l.DragToReorder == "" {
		l.DragToReorder = "Drag to reorder"
	}
	if l.DeleteStep == "" {
		l.DeleteStep = "Remove step"
	}
	if l.StepTitleLabel == "" {
		l.StepTitleLabel = "Edit step title"
	}
	if l.InspectStep == "" {
		l.InspectStep = "Inspect step"
	}
	return l
}

func (l Labels) withReportDefaults() Labels {
	if l.DoneIn == nil {
		l.DoneIn = func(dur string) string { return "Done in " + dur }
	}
	if l.ReportSummaryTitle == "" {
		l.ReportSummaryTitle = "Plan report"
	}
	if l.ReportHighlights == "" {
		l.ReportHighlights = "Highlights"
	}
	if l.ReportFiles == "" {
		l.ReportFiles = "Files changed"
	}
	if l.ReportVerification == "" {
		l.ReportVerification = "Verification"
	}
	if l.ReportExpand == "" {
		l.ReportExpand = "Details"
	}
	if l.ReportCollapse == "" {
		l.ReportCollapse = "Hide"
	}
	if l.OpenFullReport == "" {
		l.OpenFullReport = "Full report"
	}
	if l.ReportCounts == nil {
		l.ReportCounts = func(done, skipped, failed int) string {
			var parts []string
			if done > 0 {
				parts = append(parts, fmt.Sprintf("%d done", done))
			}
			if skipped > 0 {
				parts = append(parts, fmt.Sprintf("%d skipped", skipped))
			}
			if failed > 0 {
				parts = append(parts, fmt.Sprintf("%d failed", failed))
			}
			return strings.Join(parts, " · ")
		}
	}
	return l
}

// FormatDuration 将秒数格式化为紧凑等宽耗时文本（如 21s、1m 12s、1h 02m）。
func FormatDuration(sec int) string {
	if sec <= 0 {
		return ""
	}
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	mins := sec / 60
	remS := sec % 60
	if mins < 60 {
		if remS == 0 {
			return fmt.Sprintf("%dm", mins)
		}
		return fmt.Sprintf("%dm %ds", mins, remS)
	}
	hrs := mins / 60
	remM := mins % 60
	return fmt.Sprintf("%dh %02dm", hrs, remM)
}

func isDraftSnapshot(sn Snapshot, optDraftMode bool) bool {
	return sn.Status == StatusDraft || (optDraftMode && sn.Status == StatusIdle)
}

type planMetrics struct {
	total          int
	done           int
	skipped        int
	failed         int
	settled        int
	pending        int
	activeStepNum  int // 1-based
	activeStepID   string
	activeSubTotal int
	activeSubDone  int
	totalDoneSec   int
	hasValidSteps  bool
}

func computeMetrics(sn Snapshot) planMetrics {
	m := planMetrics{total: len(sn.Steps), totalDoneSec: sn.TotalDoneSec}
	var sumSec int
	var failIdx, activeIdx, pausedIdx int
	var failID, activeID, pausedID string
	for i, st := range sn.Steps {
		if strings.TrimSpace(st.Title) != "" {
			m.hasValidSteps = true
		}
		switch st.State {
		case StepDone:
			m.done++
			m.settled++
			if st.DurationSec > 0 {
				sumSec += st.DurationSec
			}
		case StepSkipped:
			m.skipped++
			m.settled++
		case StepFailed:
			m.failed++
			if failIdx == 0 {
				failIdx, failID = i+1, st.ID
			}
		case StepActive:
			if activeIdx == 0 {
				activeIdx, activeID = i+1, st.ID
			}
		case StepPaused:
			if pausedIdx == 0 {
				pausedIdx, pausedID = i+1, st.ID
			}
		case StepPending:
			m.pending++
		}
	}
	switch {
	case sn.Status == StatusFailed && failIdx > 0:
		m.activeStepNum, m.activeStepID = failIdx, failID
	case sn.Status == StatusRunning && activeIdx > 0:
		m.activeStepNum, m.activeStepID = activeIdx, activeID
	case sn.Status == StatusPaused && pausedIdx > 0:
		m.activeStepNum, m.activeStepID = pausedIdx, pausedID
	case failIdx > 0:
		m.activeStepNum, m.activeStepID = failIdx, failID
	case activeIdx > 0:
		m.activeStepNum, m.activeStepID = activeIdx, activeID
	case pausedIdx > 0:
		m.activeStepNum, m.activeStepID = pausedIdx, pausedID
	}
	if m.activeStepID != "" {
		for _, st := range sn.Steps {
			if st.ID == m.activeStepID {
				m.activeSubTotal = len(st.Substeps)
				for _, sub := range st.Substeps {
					if sub.State != SubstepRunning {
						m.activeSubDone++
					}
				}
				break
			}
		}
	}
	if sn.ActiveStepNum > 0 {
		m.activeStepNum = sn.ActiveStepNum
	}
	if m.totalDoneSec <= 0 && sumSec > 0 {
		m.totalDoneSec = sumSec
	}
	return m
}

func stepEqual(a, b Step) bool {
	if a.ID != b.ID || a.Title != b.Title || a.ActiveTitle != b.ActiveTitle ||
		a.State != b.State || a.DurationSec != b.DurationSec ||
		a.AddedByAgent != b.AddedByAgent || a.Suggested != b.Suggested ||
		a.HasDetail != b.HasDetail || a.Note != b.Note ||
		a.Error != b.Error || a.CanAct != b.CanAct || len(a.Substeps) != len(b.Substeps) {
		return false
	}
	for i := range a.Substeps {
		if a.Substeps[i] != b.Substeps[i] {
			return false
		}
	}
	return true
}

func reportEqual(a, b *ReportData) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Summary == b.Summary &&
		a.Verification == b.Verification &&
		a.TotalDuration == b.TotalDuration &&
		a.CompletedCount == b.CompletedCount &&
		a.SkippedCount == b.SkippedCount &&
		a.FailedCount == b.FailedCount &&
		slices.Equal(a.Highlights, b.Highlights) &&
		slices.Equal(a.FilesChanged, b.FilesChanged)
}

func snapshotEqual(a, b Snapshot) bool {
	if a.Goal != b.Goal || a.Status != b.Status || a.TotalDoneSec != b.TotalDoneSec ||
		a.HasHeadAction != b.HasHeadAction || a.ActiveStepNum != b.ActiveStepNum ||
		a.ListMaxHeight != b.ListMaxHeight || a.CompactHint != b.CompactHint ||
		a.ModelName != b.ModelName || a.Reviewing != b.Reviewing ||
		a.SelectedStepID != b.SelectedStepID || !reportEqual(a.Report, b.Report) ||
		len(a.Steps) != len(b.Steps) {
		return false
	}
	for i := range a.Steps {
		if !stepEqual(a.Steps[i], b.Steps[i]) {
			return false
		}
	}
	return true
}

func formatFooterStatusText(sn Snapshot, m planMetrics, labels Labels) string {
	stepNum := max(1, m.activeStepNum)
	switch sn.Status {
	case StatusRunning:
		return labels.RunningStep(stepNum)
	case StatusPaused:
		return labels.PausedAtStep(stepNum)
	case StatusFailed:
		return labels.FailedAtStep(stepNum)
	case StatusCompleted:
		if dur := FormatDuration(m.totalDoneSec); dur != "" {
			return labels.CompletedSummary(dur)
		}
		return labels.CompletedPlain
	default:
		if m.activeStepNum > 0 {
			return labels.StalledAtStep(m.activeStepNum)
		}
		return labels.NotStarted
	}
}
