// yield_report.go 提供结构化 yield 报告解析、8 级严重度排序、完整复制文本生成与 <subagent_result> 格式化，
// 作为前后端唯一的报告解析真源。
package collabdata

import (
	"cmp"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"plume/internal/core/agent/delivery"
)

const (
	maxStructuredReportDepth = 4
	longTextRuneThreshold    = 160
)

// StructuredFlag 表示结构化 yield 报告顶部的布尔标记（如 passed / approved）。
type StructuredFlag struct {
	Key      string
	Value    bool
	IsPassed bool
}

// StructuredKV 表示结构化 yield 报告中的键值对条目。
type StructuredKV struct {
	Key   string
	Value string
}

// StructuredRecordItem 表示对象数组中的单条结构化记录（自动抽取严重度、路径行号、标题、正文与嵌套对象）。
type StructuredRecordItem struct {
	Severity     string
	SeverityRank int
	Path         string
	Title        string
	Prose        string
	Texts        []StructuredKV
	Extras       []StructuredKV
	Chips        []string
	Nested       []StructuredNested
}

// StructuredList 表示结构化报告中的对象列表、纯文本列表或显式空数组区块。
type StructuredList struct {
	Key        string
	Empty      bool
	Ordered    bool
	Records    []StructuredRecordItem
	PlainItems []string
}

// StructuredNested 表示可递归展示的嵌套对象区块。
type StructuredNested struct {
	Key  string
	Body StructuredReport
}

// StructuredReport 是不依赖固定 Schema 的通用结构化 yield 展示与摘要提取模型。
type StructuredReport struct {
	Flags     []StructuredFlag
	Summary   string
	Scalars   []StructuredKV
	Lists     []StructuredList
	LongTexts []StructuredKV
	Nested    []StructuredNested
}

var structuredKeyPriority = map[string]int{
	"passed":       0,
	"approved":     0,
	"summary":      1,
	"conclusion":   1,
	"verdict":      2,
	"status":       3,
	"command":      4,
	"findings":     10,
	"blockers":     10,
	"failures":     11,
	"files":        12,
	"steps":        13,
	"stages":       13,
	"plan":         14,
	"architecture": 15,
	"report":       16,
	"risks":        17,
	"unknowns":     18,
}

var structuredSeverityRanks = map[string]int{
	"critical": 0,
	"blocker":  0,
	"p0":       0,
	"high":     1,
	"p1":       1,
	"error":    2,
	"medium":   3,
	"moderate": 3,
	"p2":       3,
	"warning":  4,
	"warn":     4,
	"low":      5,
	"minor":    5,
	"p3":       5,
	"info":     6,
	"note":     7,
}

// StructuredSeverityRank 返回 8 级严重度排序权重（0 最严重，未知级别返回 8）。
func StructuredSeverityRank(severity string) int {
	if rank, ok := structuredSeverityRanks[strings.ToLower(strings.TrimSpace(severity))]; ok {
		return rank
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
	keys := sortedStructuredKeys(obj)
	var out StructuredReport
	for _, k := range keys {
		applyStructuredMapField(&out, k, obj[k], depth)
	}
	hasAny := len(out.Flags) > 0 || out.Summary != "" || len(out.Scalars) > 0 ||
		len(out.Lists) > 0 || len(out.LongTexts) > 0 || len(out.Nested) > 0
	return out, hasAny
}

func sortedStructuredKeys(obj map[string]any) []string {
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
	return keys
}

func applyStructuredMapField(out *StructuredReport, key string, rawVal any, depth int) {
	lk := strings.ToLower(key)
	switch val := rawVal.(type) {
	case bool:
		out.Flags = append(out.Flags, StructuredFlag{
			Key:      key,
			Value:    val,
			IsPassed: lk == "passed" || lk == "approved",
		})
	case string:
		str := strings.TrimSpace(val)
		if str == "" {
			return
		}
		if (lk == "summary" || lk == "conclusion") && depth == 0 && out.Summary == "" {
			out.Summary = str
		} else if strings.Contains(str, "\n") || utf8.RuneCountInString(str) > longTextRuneThreshold {
			out.LongTexts = append(out.LongTexts, StructuredKV{Key: key, Value: str})
		} else {
			out.Scalars = append(out.Scalars, StructuredKV{Key: key, Value: str})
		}
	case float64:
		out.Scalars = append(out.Scalars, StructuredKV{Key: key, Value: fmt.Sprintf("%g", val)})
	case []any:
		out.Lists = append(out.Lists, parseStructuredList(key, val, depth))
	case map[string]any:
		if depth < maxStructuredReportDepth {
			if nested, ok := parseStructuredMap(val, depth+1); ok {
				out.Nested = append(out.Nested, StructuredNested{Key: key, Body: nested})
			}
		}
	}
}

func parseStructuredList(key string, arr []any, depth int) StructuredList {
	lk := strings.ToLower(strings.TrimSpace(key))
	list := StructuredList{
		Key:     key,
		Ordered: lk == "steps" || lk == "stages",
	}
	hasSeverity := false
	for _, elem := range arr {
		switch item := elem.(type) {
		case map[string]any:
			rec := parseStructuredRecordItem(item, depth)
			hasSeverity = hasSeverity || rec.Severity != ""
			list.Records = append(list.Records, rec)
		case string:
			if str := strings.TrimSpace(item); str != "" {
				list.PlainItems = append(list.PlainItems, str)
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
	list.Empty = len(list.Records) == 0 && len(list.PlainItems) == 0
	return list
}

func parseStructuredRecordItem(m map[string]any, depth int) StructuredRecordItem {
	used := make(map[string]bool, 8)
	sev := pickRecordString(m, used, "severity", "level", "priority")
	loc := pickRecordLocation(m, used)
	item := StructuredRecordItem{
		Severity:     sev,
		SeverityRank: StructuredSeverityRank(sev),
		Path:         loc,
		Title:        pickRecordString(m, used, "title", "name", "issue", "problem", "failure", "what", "step", "command"),
		Prose:        pickRecordString(m, used, "detail", "description", "explanation", "why", "message", "suggestion", "fix", "notes", "reason", "result", "output"),
	}
	extraKeys := make([]string, 0, len(m))
	for k := range m {
		if !used[k] {
			extraKeys = append(extraKeys, k)
		}
	}
	sort.Strings(extraKeys)
	for _, k := range extraKeys {
		applyRecordExtraField(&item, k, m[k], depth)
	}
	return item
}

func pickRecordString(m map[string]any, used map[string]bool, names ...string) string {
	for _, n := range names {
		if str, ok := m[n].(string); ok && strings.TrimSpace(str) != "" {
			used[n] = true
			return strings.TrimSpace(str)
		}
	}
	return ""
}

func pickRecordLocation(m map[string]any, used map[string]bool) string {
	loc := pickRecordString(m, used, "path", "file", "location")
	if loc == "" {
		return ""
	}
	for _, lnKey := range []string{"line", "start_line", "startLine"} {
		if f, ok := m[lnKey].(float64); ok && f > 0 {
			used[lnKey] = true
			return fmt.Sprintf("%s:%d", loc, int(f))
		}
	}
	return loc
}

func applyRecordExtraField(item *StructuredRecordItem, key string, val any, depth int) {
	switch x := val.(type) {
	case []any:
		for _, elem := range x {
			if str, ok := elem.(string); ok && strings.TrimSpace(str) != "" {
				item.Chips = append(item.Chips, strings.TrimSpace(str))
			}
		}
	case string:
		str := strings.TrimSpace(x)
		if str == "" {
			return
		}
		if item.Prose == "" {
			item.Prose = str
		} else {
			item.Texts = append(item.Texts, StructuredKV{Key: key, Value: str})
		}
	case bool, float64:
		item.Extras = append(item.Extras, StructuredKV{Key: key, Value: fmt.Sprintf("%v", x)})
	case map[string]any:
		if depth < maxStructuredReportDepth {
			if sub, ok := parseStructuredMap(x, depth+1); ok {
				item.Nested = append(item.Nested, StructuredNested{Key: key, Body: sub})
			}
		}
	}
}

// FormatStructuredReportText 将已解析的结构化报告渲染为层次清晰的纯文本（供复制与日志归档）。
func FormatStructuredReportText(report StructuredReport) string {
	var lines []string
	appendStructuredCopy(&lines, report, "")
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// BuildReportCopyText 从结构化 yield、结果正文与错误文本中提取完整可读报告复制文本。
func BuildReportCopyText(yielded json.RawMessage, resultText, errText string) string {
	if sr, ok := ParseStructuredReport(yielded); ok {
		if txt := FormatStructuredReportText(sr); txt != "" {
			return txt
		}
	}
	return cmp.Or(strings.TrimSpace(resultText), strings.TrimSpace(errText))
}

// BuildTaskReportCopyText 从任务快照提取完整可读报告复制文本。
func BuildTaskReportCopyText(task TaskSnapshot) string {
	return BuildReportCopyText(task.Yielded, task.ResultText, task.Error)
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
		appendStructuredListCopy(lines, list, indent)
	}
	for _, sec := range sr.LongTexts {
		*lines = append(*lines, fmt.Sprintf("%s%s:\n%s", indent, sec.Key, sec.Value))
	}
	for _, n := range sr.Nested {
		*lines = append(*lines, fmt.Sprintf("%s%s:", indent, n.Key))
		appendStructuredCopy(lines, n.Body, indent+"  ")
	}
}

func appendStructuredListCopy(lines *[]string, list StructuredList, indent string) {
	if list.Empty {
		*lines = append(*lines, fmt.Sprintf("%s%s: (none)", indent, list.Key))
		return
	}
	*lines = append(*lines, fmt.Sprintf("%s%s:", indent, list.Key))
	for i, rec := range list.Records {
		appendStructuredRecordCopy(lines, rec, list.Ordered, i, indent)
	}
	for _, item := range list.PlainItems {
		*lines = append(*lines, indent+"  - "+item)
	}
}

func appendStructuredRecordCopy(lines *[]string, rec StructuredRecordItem, ordered bool, idx int, indent string) {
	pfx := "- "
	if ordered {
		pfx = fmt.Sprintf("%d. ", idx+1)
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

// FormatSubagentResultBlock 将任务终态产物包裹为 <subagent_result> 文本块供父会话消费。
func FormatSubagentResultBlock(task TaskSnapshot) string {
	body := cmp.Or(strings.TrimSpace(string(task.Yielded)), strings.TrimSpace(task.ResultText))
	errText := strings.TrimSpace(task.Error)
	stopReason := strings.TrimSpace(task.StopReason)
	if body == "" && errText != "" {
		body = "Error: " + errText
		errText = ""
	}
	if body == "" {
		body = "(no textual output)"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<subagent_result id=%q agent=%q status=%q>\n", task.ID, task.Agent, string(task.State))
	if desc := strings.TrimSpace(task.Description); desc != "" {
		fmt.Fprintf(&b, "Description: %s\n", desc)
	}
	if stopReason != "" && (task.State == delivery.TaskFailed || task.State == delivery.TaskStopped) {
		fmt.Fprintf(&b, "StopReason: %s\n", stopReason)
	}
	if errText != "" && (task.State == delivery.TaskFailed || task.State == delivery.TaskStopped) {
		fmt.Fprintf(&b, "Error: %s\n", errText)
	}
	if len(task.YieldWarnings) > 0 {
		fmt.Fprintf(&b, "Warnings: %s\n", strings.Join(task.YieldWarnings, "; "))
	}
	b.WriteString(body + "\n</subagent_result>")
	return b.String()
}

// HumanizeStructuredKey 将 snake_case / kebab-case / camelCase 字段名转换为可读空格短语。
func HumanizeStructuredKey(key string) string {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return ""
	}
	var b strings.Builder
	prevLower := false
	for _, r := range trimmed {
		if r == '_' || r == '-' {
			b.WriteByte(' ')
			prevLower = false
			continue
		}
		if prevLower && unicode.IsUpper(r) {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
		prevLower = unicode.IsLower(r)
	}
	return strings.TrimSpace(b.String())
}

// LooksLikePathOrCommand 判断短文本是否类似文件路径或命令（供 UI 决定是否用等宽样式展示）。
func LooksLikePathOrCommand(text string) bool {
	if text == "" || strings.Contains(text, "\n") {
		return false
	}
	if strings.Contains(text, "/") && !strings.Contains(text, " ") {
		return true
	}
	for _, pfx := range []string{"go ", "npm ", "pnpm ", "cargo ", "pytest ", "git ", "bash ", "make "} {
		if strings.HasPrefix(text, pfx) {
			return true
		}
	}
	return false
}

// IncompleteReportNote 提取未完成任务的简洁摘要说明（优先错误文本，其次回复首段）。
func IncompleteReportNote(errText, answer string) string {
	if trimmed := strings.TrimSpace(errText); trimmed != "" {
		return trimmed
	}
	if idx := strings.Index(answer, "\n\n"); idx >= 0 {
		answer = answer[:idx]
	}
	return strings.TrimSpace(answer)
}
