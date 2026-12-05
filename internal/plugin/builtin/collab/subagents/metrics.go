// metrics.go 提供子智能体单任务指标聚合（耗时、工具调用数、重连状态、中断未完成回报与复制文本）及主会话截断停止辅助。
package subagents

import (
	"fmt"
	"strings"
	"time"
)

// TaskMetrics 汇总单个子智能体任务的运行耗时、工具调用次数、重连态与中断未完成状态。
type TaskMetrics struct {
	Elapsed        time.Duration
	ToolCalls      int
	Reconnecting   bool
	ReconnectNote  string
	Incomplete     bool
	ReportCopyText string
}

// ComputeTaskMetrics 按任务时间戳、外部观测到的工具调用数与重连态计算统一指标快照。
func ComputeTaskMetrics(t TaskRecord, now time.Time, toolCalls int, reconnecting bool, reconnectNote string) TaskMetrics {
	if toolCalls < 0 {
		toolCalls = 0
	}
	startMs := t.StartedAt
	if startMs <= 0 {
		startMs = t.CreatedAt
	}
	endMs := now.UnixMilli()
	if t.State.IsTerminal() {
		if t.FinishedAt > 0 {
			endMs = t.FinishedAt
		} else if t.UpdatedAt > startMs {
			endMs = t.UpdatedAt
		}
	}
	var elapsed time.Duration
	if startMs > 0 && endMs > startMs {
		elapsed = time.Duration(endMs-startMs) * time.Millisecond
	}

	incomplete := t.State == TaskStopped || t.State == TaskFailed ||
		(t.StopReason != StopNone && t.StopReason != StopDone)

	return TaskMetrics{
		Elapsed:        elapsed,
		ToolCalls:      toolCalls,
		Reconnecting:   reconnecting && t.State.IsActive(),
		ReconnectNote:  strings.TrimSpace(reconnectNote),
		Incomplete:     incomplete,
		ReportCopyText: BuildReportCopyText(t),
	}
}

// FormatElapsed 将耗时格式化为紧凑易读串（例如 12s / 2m 05s / 1h 03m）。
func FormatElapsed(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	if d < time.Second {
		return "<1s"
	}
	totalSec := int(d.Seconds())
	if totalSec < 60 {
		return fmt.Sprintf("%ds", totalSec)
	}
	mins := totalSec / 60
	secs := totalSec % 60
	if mins < 60 {
		if secs == 0 {
			return fmt.Sprintf("%dm", mins)
		}
		return fmt.Sprintf("%dm %02ds", mins, secs)
	}
	hours := mins / 60
	remMin := mins % 60
	return fmt.Sprintf("%dh %02dm", hours, remMin)
}

// FormatTaskMetricsSummary 将耗时、工具数与重连态拼接为单行摘要文本。
func FormatTaskMetricsSummary(m TaskMetrics, en bool) string {
	var parts []string
	if dur := FormatElapsed(m.Elapsed); dur != "" {
		parts = append(parts, dur)
	}
	if m.ToolCalls > 0 {
		if en {
			if m.ToolCalls == 1 {
				parts = append(parts, "1 tool")
			} else {
				parts = append(parts, fmt.Sprintf("%d tools", m.ToolCalls))
			}
		} else {
			parts = append(parts, fmt.Sprintf("%d 次工具", m.ToolCalls))
		}
	}
	if m.Reconnecting {
		note := m.ReconnectNote
		if note == "" {
			if en {
				note = "Reconnecting"
			} else {
				note = "重连中"
			}
		}
		parts = append(parts, note)
	}
	return strings.Join(parts, " · ")
}

// BuildReportCopyText 提取最终报告的可复制纯文本（结论优先 + 发现列表 + 错误说明）。
func BuildReportCopyText(t TaskRecord) string {
	structured, hasStructured := ExtractStructuredSummary(t.Yielded)
	var lines []string
	conclusion := strings.TrimSpace(structured.Conclusion)
	if conclusion == "" {
		conclusion = strings.TrimSpace(t.ResultText)
	}
	if conclusion == "" && strings.TrimSpace(t.Error) != "" {
		conclusion = strings.TrimSpace(t.Error)
	}
	if conclusion != "" {
		lines = append(lines, conclusion)
	}
	if hasStructured && len(structured.Findings) > 0 {
		for _, f := range structured.Findings {
			entry := fmt.Sprintf("- [%s] %s", strings.ToUpper(strings.TrimSpace(f.Severity)), strings.TrimSpace(f.Title))
			if loc := strings.TrimSpace(f.Location); loc != "" {
				entry += " (" + loc + ")"
			}
			if det := strings.TrimSpace(f.Detail); det != "" {
				entry += ": " + det
			}
			lines = append(lines, entry)
		}
	}
	return strings.Join(lines, "\n")
}

// StopTruncatedTasks 在主会话撤回或编辑截断后，停止挂在被截断区间上的运行中/排队中子智能体任务。
func (r *Registry) StopTruncatedTasks(parentID string, removedToolCallIDs []string, keptRecords int, cutoffMs int64) []TaskRecord {
	pid := strings.TrimSpace(parentID)
	if r == nil || pid == "" {
		return nil
	}
	removedSet := make(map[string]bool, len(removedToolCallIDs))
	for _, cid := range removedToolCallIDs {
		if trimmed := strings.TrimSpace(cid); trimmed != "" {
			removedSet[trimmed] = true
		}
	}
	tasks := r.store.ListTasks(pid)
	var stopped []TaskRecord
	for _, t := range tasks {
		if !t.State.IsActive() {
			continue
		}
		match := false
		if t.ToolCallID != "" {
			match = removedSet[t.ToolCallID]
		}
		if !match && keptRecords == 0 {
			match = true
		}
		if !match && t.ToolCallID == "" && cutoffMs > 0 && t.CreatedAt >= cutoffMs {
			match = true
		}
		if !match {
			continue
		}
		if rec, err := r.StopTask(pid, t.ID); err == nil {
			stopped = append(stopped, rec)
		}
	}
	return stopped
}
