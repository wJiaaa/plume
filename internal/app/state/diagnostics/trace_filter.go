// trace_filter.go 实现调用轨迹的多维筛选（关键词/14 来源多选/5 状态/时间框选）、轮次平铺行构建、关联记录查找与汇总统计。
package diagnostics

import (
	"fmt"
	"strings"

	corediag "plume/internal/core/agent/runtime/diagnostics"
)

// FilterEntries 按关键词、14 来源多选、5 状态筛选与框选时间范围过滤轨迹条目。
func (s *TracePanelState) FilterEntries(entries []corediag.Entry) []corediag.Entry {
	if len(entries) == 0 {
		return nil
	}
	var (
		needle     string
		hasSources bool
		status     corediag.Status
		tr         *TimeRange
	)
	if s != nil {
		needle = strings.ToLower(strings.TrimSpace(s.Query))
		hasSources = len(s.SelectedSources) > 0
		status = s.SelectedStatus
		tr = s.TimeRange
	}
	out := make([]corediag.Entry, 0, len(entries))
	for _, e := range entries {
		if hasSources && !s.SelectedSources[e.Source] {
			continue
		}
		if status != "" && e.Status != status {
			continue
		}
		if tr != nil && !tr.ContainsEntry(e) {
			continue
		}
		if needle != "" && !entryMatchesQuery(e, needle) {
			continue
		}
		out = append(out, e)
	}
	return out
}

func entryMatchesQuery(e corediag.Entry, needle string) bool {
	fields := []string{
		e.ID,
		string(e.Source),
		string(e.Status),
		e.Summary,
		e.Detail,
		e.Input,
		e.Output,
		e.ToolName,
		e.CallID,
		e.RequestID,
		e.Provider,
		e.Model,
		fmt.Sprintf("#%d", e.Seq),
	}
	for _, f := range fields {
		if f != "" && strings.Contains(strings.ToLower(f), needle) {
			return true
		}
	}
	for _, hk := range e.Hooks {
		if strings.Contains(strings.ToLower(hk.Hook), needle) {
			return true
		}
		for _, layer := range hk.Layers {
			if strings.Contains(strings.ToLower(layer.Plugin), needle) {
				return true
			}
		}
	}
	return false
}

// SourceCounts 统计每种轨迹来源在原始条目中的出现次数。
func SourceCounts(entries []corediag.Entry) map[corediag.Source]int {
	counts := make(map[corediag.Source]int, len(corediag.AllSources))
	for _, e := range entries {
		counts[e.Source]++
	}
	return counts
}

// BuildTraceRows 根据当前轮次折叠态，将过滤后的轨迹条目平铺为「轮次头 + 条目行」列表。
func (s *TracePanelState) BuildTraceRows(entries []corediag.Entry) []TraceRow {
	if len(entries) == 0 {
		return nil
	}
	out := make([]TraceRow, 0, len(entries)+8)
	lastTurn := -1
	for i := range entries {
		turn := entries[i].Turn
		if turn != lastTurn {
			lastTurn = turn
			out = append(out, TraceRow{Turn: turn})
		}
		if s != nil && s.CollapsedTurns[turn] {
			continue
		}
		ent := entries[i]
		out = append(out, TraceRow{Turn: turn, Entry: &ent})
	}
	return out
}

// SummarizeTotals 汇总轨迹条目中的工具调用次数、Token 消耗与估算费用。
func SummarizeTotals(entries []corediag.Entry) TraceTotals {
	var t TraceTotals
	for _, e := range entries {
		if e.Source == corediag.SourceToolCall {
			t.Tools++
		}
		if e.Source == corediag.SourceRequest && e.Usage != nil {
			t.Tokens += e.Usage.Input + e.Usage.Output
			t.Cost += e.Usage.CostUSD
		}
	}
	return t
}

// RelatedEntries 返回与 target 具有相同 CallID 或 RequestID 的关联轨迹条目（排除自身）。
func RelatedEntries(all []corediag.Entry, target corediag.Entry) []corediag.Entry {
	if target.CallID == "" && target.RequestID == "" {
		return nil
	}
	var out []corediag.Entry
	for _, other := range all {
		if other.ID == target.ID {
			continue
		}
		if target.CallID != "" && other.CallID == target.CallID {
			out = append(out, other)
			continue
		}
		if target.RequestID != "" && other.RequestID == target.RequestID {
			out = append(out, other)
		}
	}
	return out
}
