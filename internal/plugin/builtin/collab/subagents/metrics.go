// metrics.go 提供子智能体单任务指标聚合、完整报告复制文本、通用结构化报告解析（含空数组与嵌套递归）及父截断停止辅助。
package subagents

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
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
	if t.State.IsTerminal() && t.FinishedAt > 0 {
		endMs = t.FinishedAt
	} else if t.State.IsTerminal() && t.UpdatedAt > startMs {
		endMs = t.UpdatedAt
	}
	var elapsed time.Duration
	if startMs > 0 && endMs > startMs {
		elapsed = time.Duration(endMs-startMs) * time.Millisecond
	}
	incomplete := t.State == TaskStopped || t.State == TaskFailed || (t.StopReason != StopNone && t.StopReason != StopDone)
	return TaskMetrics{
		Elapsed: elapsed, ToolCalls: toolCalls,
		Reconnecting: reconnecting && t.State.IsActive(), ReconnectNote: strings.TrimSpace(reconnectNote),
		Incomplete: incomplete, ReportCopyText: BuildReportCopyText(t),
	}
}

// FormatElapsed 将耗时格式化为紧凑易读串（例如 12s / 2m 05s / 1h 03m）。
func FormatElapsed(d time.Duration) string {
	switch {
	case d <= 0:
		return ""
	case d < time.Second:
		return "<1s"
	}
	totalSec := int(d.Seconds())
	if totalSec < 60 {
		return fmt.Sprintf("%ds", totalSec)
	}
	mins, secs := totalSec/60, totalSec%60
	if mins < 60 && secs == 0 {
		return fmt.Sprintf("%dm", mins)
	}
	if mins < 60 {
		return fmt.Sprintf("%dm %02ds", mins, secs)
	}
	return fmt.Sprintf("%dh %02dm", mins/60, mins%60)
}

// FormatTaskMetricsSummary 将耗时、工具数与重连态拼接为单行摘要文本。
func FormatTaskMetricsSummary(m TaskMetrics, en bool) string {
	var parts []string
	if dur := FormatElapsed(m.Elapsed); dur != "" {
		parts = append(parts, dur)
	}
	if m.ToolCalls > 0 {
		if !en {
			parts = append(parts, fmt.Sprintf("%d 次工具", m.ToolCalls))
		} else if m.ToolCalls == 1 {
			parts = append(parts, "1 tool")
		} else {
			parts = append(parts, fmt.Sprintf("%d tools", m.ToolCalls))
		}
	}
	if m.Reconnecting {
		note := m.ReconnectNote
		if note == "" {
			note = "重连中"
			if en {
				note = "Reconnecting"
			}
		}
		parts = append(parts, note)
	}
	return strings.Join(parts, " · ")
}

// BuildReportCopyText 提取最终报告的完整可读纯文本（覆盖任意结构化字段、空数组与嵌套块，不丢非 findings 角色内容）。
func BuildReportCopyText(t TaskRecord) string {
	if sr, ok := ParseStructuredReport(t.Yielded); ok {
		var lines []string
		appendStructuredCopy(&lines, sr, "")
		if txt := strings.TrimSpace(strings.Join(lines, "\n")); txt != "" {
			return txt
		}
	}
	if res := strings.TrimSpace(t.ResultText); res != "" {
		return res
	}
	return strings.TrimSpace(t.Error)
}

func appendStructuredCopy(lines *[]string, sr StructuredReport, indent string) {
	for _, fl := range sr.Flags {
		*lines = append(*lines, fmt.Sprintf("%s%s: %v", indent, fl.Key, fl.Value))
	}
	if sr.Summary != "" {
		*lines = append(*lines, indent+sr.Summary)
	}
	for _, kv := range sr.Scalars {
		*lines = append(*lines, fmt.Sprintf("%s%s: %s", indent, kv.Key, kv.Value))
	}
	for _, list := range sr.Lists {
		if list.Empty {
			*lines = append(*lines, fmt.Sprintf("%s%s: (none)", indent, list.Key))
			continue
		}
		*lines = append(*lines, fmt.Sprintf("%s%s:", indent, list.Key))
		for i, rec := range list.Records {
			pfx := "- "
			if list.Ordered {
				pfx = fmt.Sprintf("%d. ", i+1)
			}
			var parts []string
			if rec.Severity != "" {
				parts = append(parts, "["+strings.ToUpper(rec.Severity)+"]")
			}
			if rec.Title != "" {
				parts = append(parts, rec.Title)
			}
			if rec.Path != "" {
				parts = append(parts, "("+rec.Path+")")
			}
			entry := indent + "  " + pfx + strings.Join(parts, " ")
			if rec.Prose != "" {
				entry += ": " + rec.Prose
			}
			*lines = append(*lines, strings.TrimRight(entry, " "))
			for _, tx := range rec.Texts {
				*lines = append(*lines, fmt.Sprintf("%s    %s: %s", indent, tx.Key, tx.Value))
			}
			for _, n := range rec.Nested {
				*lines = append(*lines, fmt.Sprintf("%s    %s:", indent, n.Key))
				appendStructuredCopy(lines, n.Body, indent+"      ")
			}
		}
		for _, item := range list.PlainItems {
			*lines = append(*lines, indent+"  - "+item)
		}
	}
	for _, sec := range sr.LongTexts {
		*lines = append(*lines, fmt.Sprintf("%s%s:\n%s", indent, sec.Key, sec.Value))
	}
	for _, n := range sr.Nested {
		*lines = append(*lines, fmt.Sprintf("%s%s:", indent, n.Key))
		appendStructuredCopy(lines, n.Body, indent+"  ")
	}
}

// StructuredFlag 表示结构化报告顶部的布尔标记（如 passed）。
type StructuredFlag struct {
	Key             string
	Value, IsPassed bool
}

// StructuredKV 表示结构化报告中的键值条目。
type StructuredKV struct {
	Key, Value string
}

// StructuredRecordItem 表示对象数组中的单条记录（自动抽取严重度、路径、标题、多段说明、标签芯片与嵌套对象）。
type StructuredRecordItem struct {
	Severity, Path, Title, Prose string
	SeverityRank                 int
	Texts                        []StructuredKV
	Chips                        []string
	Extras                       []StructuredKV
	Nested                       []StructuredNested
}

// StructuredList 表示结构化报告中的对象列表、纯文本列表或显式空数组区块。
type StructuredList struct {
	Key            string
	Empty, Ordered bool
	Records        []StructuredRecordItem
	PlainItems     []string
}

// StructuredNested 表示可递归渲染的嵌套对象区块。
type StructuredNested struct {
	Key  string
	Body StructuredReport
}

// StructuredReport 是不依赖固定 schema 的通用结构化 yield 渲染模型（对齐 Electron structured.tsx）。
type StructuredReport struct {
	Flags     []StructuredFlag
	Summary   string
	Scalars   []StructuredKV
	Lists     []StructuredList
	LongTexts []StructuredKV
	Nested    []StructuredNested
}

var structuredKeyPriority = map[string]int{
	"passed": 0, "summary": 1, "conclusion": 1, "verdict": 2, "status": 3, "command": 4,
	"findings": 10, "failures": 11, "files": 12, "steps": 13, "stages": 13, "plan": 14,
	"architecture": 15, "report": 16, "risks": 17, "unknowns": 18,
}

var structuredSeverityRanks = map[string]int{
	"critical": 0, "blocker": 0, "p0": 0, "high": 1, "p1": 1, "error": 2,
	"medium": 3, "moderate": 3, "p2": 3, "warning": 4, "warn": 4,
	"low": 5, "minor": 5, "p3": 5, "info": 6, "note": 7,
}

// StructuredSeverityRank 返回 8 级严重度排序权重（越小越靠前，对齐 Electron SEVERITY_ORDER）。
func StructuredSeverityRank(sev string) int {
	if r, ok := structuredSeverityRanks[strings.ToLower(strings.TrimSpace(sev))]; ok {
		return r
	}
	return 8
}

// ParseStructuredReport 将任意 JSON 对象 yield 载荷解析为通用分层结构化报告模型。
func ParseStructuredReport(raw json.RawMessage) (StructuredReport, bool) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed[0] != '{' {
		return StructuredReport{}, false
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil || len(obj) == 0 {
		return StructuredReport{}, false
	}
	return parseStructuredMap(obj, 0)
}

func parseStructuredMap(obj map[string]any, depth int) (StructuredReport, bool) {
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.SliceStable(keys, func(i, j int) bool {
		pi, okI := structuredKeyPriority[strings.ToLower(keys[i])]
		pj, okJ := structuredKeyPriority[strings.ToLower(keys[j])]
		if okI != okJ {
			return okI
		}
		if okI && pi != pj {
			return pi < pj
		}
		return keys[i] < keys[j]
	})

	var out StructuredReport
	for _, k := range keys {
		lk := strings.ToLower(k)
		switch val := obj[k].(type) {
		case bool:
			out.Flags = append(out.Flags, StructuredFlag{Key: k, Value: val, IsPassed: lk == "passed"})
		case string:
			if s := strings.TrimSpace(val); s == "" {
			} else if lk == "summary" && depth == 0 {
				out.Summary = s
			} else if strings.Contains(s, "\n") || utf8.RuneCountInString(s) > 160 {
				out.LongTexts = append(out.LongTexts, StructuredKV{Key: k, Value: s})
			} else {
				out.Scalars = append(out.Scalars, StructuredKV{Key: k, Value: s})
			}
		case float64:
			out.Scalars = append(out.Scalars, StructuredKV{Key: k, Value: fmt.Sprintf("%g", val)})
		case []any:
			out.Lists = append(out.Lists, parseStructuredList(k, val, depth))
		case map[string]any:
			if depth < 4 {
				if nested, ok := parseStructuredMap(val, depth+1); ok {
					out.Nested = append(out.Nested, StructuredNested{Key: k, Body: nested})
				}
			}
		}
	}
	return out, len(out.Flags) > 0 || out.Summary != "" || len(out.Scalars) > 0 || len(out.Lists) > 0 || len(out.LongTexts) > 0 || len(out.Nested) > 0
}

func parseStructuredList(key string, arr []any, depth int) StructuredList {
	lk := strings.ToLower(strings.TrimSpace(key))
	list := StructuredList{Key: key, Empty: len(arr) == 0, Ordered: lk == "steps" || lk == "stages"}
	hasSeverity := false
	for _, elem := range arr {
		switch item := elem.(type) {
		case map[string]any:
			rec := parseStructuredRecordItem(item, depth)
			if rec.Severity != "" {
				hasSeverity = true
			}
			list.Records = append(list.Records, rec)
		case string:
			if s := strings.TrimSpace(item); s != "" {
				list.PlainItems = append(list.PlainItems, s)
			}
		default:
			if b, err := json.Marshal(item); err == nil {
				list.PlainItems = append(list.PlainItems, string(b))
			}
		}
	}
	if hasSeverity && len(list.Records) > 1 {
		sort.SliceStable(list.Records, func(i, j int) bool {
			return list.Records[i].SeverityRank < list.Records[j].SeverityRank
		})
	}
	if len(list.Records) == 0 && len(list.PlainItems) == 0 {
		list.Empty = true
	}
	return list
}

func parseStructuredRecordItem(m map[string]any, depth int) StructuredRecordItem {
	used := map[string]bool{}
	pickStr := func(names ...string) string {
		for _, n := range names {
			if s, ok := m[n].(string); ok && strings.TrimSpace(s) != "" {
				used[n] = true
				return strings.TrimSpace(s)
			}
		}
		return ""
	}
	sev, path := pickStr("severity", "level", "priority"), pickStr("path", "file", "location")
	if path != "" {
		for _, lnKey := range []string{"line", "start_line", "startLine"} {
			if f, ok := m[lnKey].(float64); ok && f > 0 {
				used[lnKey] = true
				path = fmt.Sprintf("%s:%d", path, int(f))
				break
			}
		}
	}
	item := StructuredRecordItem{
		Severity: sev, SeverityRank: StructuredSeverityRank(sev), Path: path,
		Title: pickStr("title", "name", "issue", "problem", "failure", "what", "step", "command"),
		Prose: pickStr("detail", "description", "explanation", "why", "message", "suggestion", "fix", "notes", "reason", "result", "output"),
	}
	extraKeys := make([]string, 0, len(m))
	for k := range m {
		if !used[k] {
			extraKeys = append(extraKeys, k)
		}
	}
	sort.Strings(extraKeys)
	for _, k := range extraKeys {
		switch x := m[k].(type) {
		case []any:
			for _, e := range x {
				switch v := e.(type) {
				case string:
					if s := strings.TrimSpace(v); s != "" {
						item.Chips = append(item.Chips, s)
					}
				case map[string]any:
					vals := make([]string, 0, len(v))
					for _, mv := range v {
						vals = append(vals, fmt.Sprintf("%v", mv))
					}
					sort.Strings(vals)
					item.Chips = append(item.Chips, strings.Join(vals, " · "))
				}
			}
		case string:
			if s := strings.TrimSpace(x); s != "" {
				if item.Prose == "" {
					item.Prose = s
				} else {
					item.Texts = append(item.Texts, StructuredKV{Key: k, Value: s})
				}
			}
		case bool, float64:
			item.Extras = append(item.Extras, StructuredKV{Key: k, Value: fmt.Sprintf("%v", x)})
		case map[string]any:
			if depth < 4 {
				if sub, ok := parseStructuredMap(x, depth+1); ok {
					item.Nested = append(item.Nested, StructuredNested{Key: k, Body: sub})
				}
			}
		}
	}
	return item
}
