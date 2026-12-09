// Package workflow 承载 Phase 4 待办清单、ask_user 问答校验、决策选择卡与只读计划模式的纯 Go 核心领域逻辑。
package workflow

import (
	"encoding/json"
	"fmt"
	"strings"

	"plume/internal/core/llm"
)

// TodoStatus 表示待办项的合法状态（pending / in_progress / completed / failed / skipped）。
type TodoStatus string

const (
	TodoPending    TodoStatus = "pending"
	TodoInProgress TodoStatus = "in_progress"
	TodoCompleted  TodoStatus = "completed"
	TodoFailed     TodoStatus = "failed"
	TodoSkipped    TodoStatus = "skipped"
)

// TodoItem 表示任务清单中的单条任务（新增元数据字段均为可选 omitempty，完全向后兼容历史会话）。
type TodoItem struct {
	ID             string     `json:"id"`
	Content        string     `json:"content"`
	Status         TodoStatus `json:"status"`
	ActiveForm     string     `json:"activeForm,omitempty"`
	Note           string     `json:"note,omitempty"`
	Error          string     `json:"error,omitempty"`
	DurationSec    int        `json:"durationSec,omitempty"`
	Substeps       []string   `json:"substeps,omitempty"`
	DetailMarkdown string     `json:"detailMarkdown,omitempty"`
	Files          []string   `json:"files,omitempty"`
	Suggested      bool       `json:"suggested,omitempty"`
	AddedByAgent   bool       `json:"addedByAgent,omitempty"`
	UserEdited     bool       `json:"userEdited,omitempty"`
	Comments       []string   `json:"comments,omitempty"`
}

// UnmarshalJSON 兼容历史与新版蛇形/驼峰字段名（content/title、status/state、detailMarkdown/detail_markdown）。
func (it *TodoItem) UnmarshalJSON(data []byte) error {
	var st PlanStep
	if err := json.Unmarshal(data, &st); err != nil {
		return err
	}
	*it = st.ToTodoItem()
	return nil
}

// TodoStats 汇总清单各状态数量。
type TodoStats struct {
	Total      int `json:"total"`
	Pending    int `json:"pending"`
	InProgress int `json:"inProgress"`
	Completed  int `json:"completed"`
	Failed     int `json:"failed,omitempty"`
	Skipped    int `json:"skipped,omitempty"`
}

// TodoDetails 序列化存入 tool_result.details，供前端待办浮卡、统一计划卡片与历史回放零歧义读取。
type TodoDetails struct {
	PlanID string      `json:"planId,omitempty"`
	Goal   string      `json:"goal,omitempty"`
	Phase  PlanPhase   `json:"phase,omitempty"`
	Todos  []TodoItem  `json:"todos"`
	Stats  TodoStats   `json:"stats"`
	Report *PlanReport `json:"report,omitempty"`
}

// SoloTodoNote 在模型本步只调用了 todo_write 且有其他工具可用时附加到工具结果中，提醒其紧接着推进实质工作。
const SoloTodoNote = "\n[Note: You updated the todo list without taking any other action in this step. Continue immediately with the next in_progress task rather than stopping.]"

// ValidateTodos 严格校验 todo_write 传入的任务列表：非空 ID/Content、无重复 ID、合法四态、且同时最多 1 条 in_progress。
func ValidateTodos(raw []TodoItem) ([]TodoItem, TodoStats, error) {
	clean := make([]TodoItem, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	var stats TodoStats
	for i, it := range raw {
		id := strings.TrimSpace(it.ID)
		content := strings.TrimSpace(it.Content)
		if id == "" {
			return nil, stats, fmt.Errorf("todo[%d]: id cannot be empty", i)
		}
		if content == "" {
			return nil, stats, fmt.Errorf("todo[%d] (%s): content cannot be empty", i, id)
		}
		if seen[id] {
			return nil, stats, fmt.Errorf("duplicate todo id %q", id)
		}
		seen[id] = true
		switch it.Status {
		case TodoPending:
			stats.Pending++
		case TodoInProgress:
			stats.InProgress++
		case TodoCompleted:
			stats.Completed++
		case TodoFailed:
			stats.Failed++
		case TodoSkipped:
			stats.Skipped++
		default:
			return nil, stats, fmt.Errorf("todo %q has invalid status %q (must be pending, in_progress, completed, failed, or skipped)", id, it.Status)
		}
		clean = append(clean, TodoItem{
			ID:             id,
			Content:        content,
			Status:         it.Status,
			ActiveForm:     strings.TrimSpace(it.ActiveForm),
			Note:           strings.TrimSpace(it.Note),
			Error:          strings.TrimSpace(it.Error),
			DurationSec:    max(0, it.DurationSec),
			Substeps:       cleanStringSlice(it.Substeps, false),
			DetailMarkdown: strings.TrimSpace(it.DetailMarkdown),
			Files:          cleanStringSlice(it.Files, true),
			Suggested:      it.Suggested,
			AddedByAgent:   it.AddedByAgent,
			UserEdited:     it.UserEdited,
			Comments:       cleanStringSlice(it.Comments, false),
		})
	}
	if stats.InProgress > 1 {
		return nil, stats, fmt.Errorf("at most one todo item may be in_progress at a time (got %d)", stats.InProgress)
	}
	stats.Total = len(clean)
	return clean, stats, nil
}

// IsTodoSettled 报告单条待办是否已完结（completed 或 skipped）。
func IsTodoSettled(st TodoStatus) bool {
	return st == TodoCompleted || st == TodoSkipped
}

// HasOpenTodos 报告清单中是否仍存在未完结项（pending 或 in_progress）。
func HasOpenTodos(items []TodoItem) bool {
	for _, it := range items {
		if !IsTodoSettled(it.Status) {
			return true
		}
	}
	return false
}

// HasInProgressTodo 报告清单中是否仍有正在进行中的任务项。
func HasInProgressTodo(items []TodoItem) bool {
	for _, it := range items {
		if it.Status == TodoInProgress {
			return true
		}
	}
	return false
}

// AllCompleted 报告非空清单是否已全部勾选完成。
func AllCompleted(items []TodoItem) bool {
	return len(items) > 0 && !HasOpenTodos(items)
}

// LatestTodoList 从消息流中逆序恢复最近一次成功的 todo_write 清单；若消息流前部已被压缩则回退解析压缩头 <todo-list>。
func LatestTodoList(messages []llm.Message) []TodoItem {
	// 先建 tool_use_id -> raw input 索引，用于兼容仅落盘 tool_use.Input 的历史会话。
	useInputs := map[string]json.RawMessage{}
	for _, m := range messages {
		if m.Role != llm.RoleAssistant {
			continue
		}
		for _, p := range m.Content {
			if p.Type == "tool_use" && p.Name == "todo_write" && p.ID != "" {
				useInputs[p.ID] = p.Input
			}
		}
	}
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		for j := len(m.Content) - 1; j >= 0; j-- {
			p := m.Content[j]
			if p.Type == "tool_result" && p.Name == "todo_write" && !p.IsError {
				if items, ok := parseTodoDetails(p.Details); ok {
					return items
				}
				if raw, ok := useInputs[p.ToolUseID]; ok {
					if items, ok := parseTodoInput(raw); ok {
						return items
					}
				}
			}
		}
	}
	for i := len(messages) - 1; i >= 0; i-- {
		if !messages[i].Synthetic {
			continue
		}
		if items, ok := ParseTodoBlock(messages[i].Text()); ok {
			return items
		}
	}
	return nil
}

func parseTodoDetails(raw json.RawMessage) ([]TodoItem, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	var det TodoDetails
	if err := json.Unmarshal(raw, &det); err != nil {
		return nil, false
	}
	if det.Todos == nil {
		return nil, false
	}
	return det.Todos, true
}

func parseTodoInput(raw json.RawMessage) ([]TodoItem, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	var in struct {
		Todos []TodoItem `json:"todos"`
	}
	if err := json.Unmarshal(raw, &in); err != nil || in.Todos == nil {
		return nil, false
	}
	return in.Todos, true
}

// HasTailTodoUpdate 检查保留尾部（非 Synthetic 消息）中是否存在新的成功 todo_write 调用。
func HasTailTodoUpdate(messages []llm.Message) bool {
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if m.Synthetic {
			continue
		}
		for _, p := range m.Content {
			if p.Type == "tool_result" && p.Name == "todo_write" && !p.IsError {
				return true
			}
		}
	}
	return false
}

// FormatTodoBlock 将待办清单序列化为嵌入压缩头部的 <todo-list> 块（全部完成或为空返回空串；对人类可读行与 JSON 做标签中性化防截断）。
func FormatTodoBlock(items []TodoItem) string {
	if !HasOpenTodos(items) {
		return ""
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return ""
	}
	// JSON 中的 "-->" 与 "</todo-list>" 用 \u003c / \u003e 逃逸，确保内嵌注释解析绝对无歧义。
	safeJSON := strings.ReplaceAll(string(raw), "-->", `--\u003e`)
	safeJSON = strings.ReplaceAll(safeJSON, "</todo-list>", `\u003c/todo-list\u003e`)
	neutralLine := func(s string) string {
		s = strings.ReplaceAll(s, "</todo-list>", "&lt;/todo-list&gt;")
		s = strings.ReplaceAll(s, "<todo-list>", "&lt;todo-list&gt;")
		return strings.ReplaceAll(s, "<!--json:", "&lt;!--json:")
	}
	var b strings.Builder
	b.WriteString("<todo-list>\n")
	for _, it := range items {
		mark := "[ ]"
		switch it.Status {
		case TodoInProgress:
			mark = "[~]"
		case TodoCompleted:
			mark = "[x]"
		case TodoFailed:
			mark = "[!]"
		case TodoSkipped:
			mark = "[-]"
		}
		b.WriteString(fmt.Sprintf("- %s (%s) %s\n", mark, neutralLine(it.ID), neutralLine(it.Content)))
	}
	b.WriteString("<!--json:")
	b.WriteString(safeJSON)
	b.WriteString("-->\n</todo-list>")
	return b.String()
}

// ParseTodoBlock 从压缩头文本中恢复 <todo-list> 块记录的待办清单（用 LastIndex 防正文或摘要内嵌同名标签误匹配）。
func ParseTodoBlock(text string) ([]TodoItem, bool) {
	end := strings.LastIndex(text, "</todo-list>")
	if end < 0 {
		return nil, false
	}
	start := strings.LastIndex(text[:end], "<todo-list>")
	if start < 0 {
		return nil, false
	}
	block := text[start:end]
	jStart := strings.LastIndex(block, "<!--json:")
	if jStart < 0 {
		return nil, false
	}
	rest := block[jStart+len("<!--json:"):]
	jEnd := strings.LastIndex(rest, "-->")
	if jEnd < 0 {
		return nil, false
	}
	var items []TodoItem
	if err := json.Unmarshal([]byte(rest[:jEnd]), &items); err != nil {
		return nil, false
	}
	return items, true
}

// StripTodoBlock 移除压缩头消息中已过期的 <todo-list>...</todo-list> 段落，避免新旧两份清单冲突。
func StripTodoBlock(text string) string {
	end := strings.LastIndex(text, "</todo-list>")
	if end < 0 {
		return text
	}
	start := strings.LastIndex(text[:end], "<todo-list>")
	if start < 0 {
		return text
	}
	after := end + len("</todo-list>")
	for after < len(text) && (text[after] == '\n' || text[after] == '\r') {
		after++
	}
	prefix := strings.TrimRight(text[:start], "\r\n")
	suffix := strings.TrimLeft(text[after:], "\r\n")
	if prefix == "" {
		return suffix
	}
	if suffix == "" {
		return prefix
	}
	return prefix + "\n\n" + suffix
}

// ProgressReportNote 返回 20 步进展汇报提示：存在未完待办清单时只认 todo_write 刷新进展，不认普通正文。
func ProgressReportNote(hasOpenTodos bool) string {
	if hasOpenTodos {
		return "You have executed many steps with an active todo list. Call `todo_write` right now to reflect your actual progress (mark completed items as `completed` and keep only the current task `in_progress`)."
	}
	return "You have executed many tool steps in a row without updating the user. Briefly share your progress and next step in plain text before continuing."
}

// IncompleteTodoFollowUpNote 当助手自然收尾但待办清单仍含未勾完的 in_progress 项时，构造每轮最多一次的追问提示。
func IncompleteTodoFollowUpNote(items []TodoItem) string {
	var active []string
	open := 0
	for _, it := range items {
		if it.Status == TodoInProgress {
			active = append(active, fmt.Sprintf("%s (%s)", it.Content, it.ID))
		}
		if !IsTodoSettled(it.Status) {
			open++
		}
	}
	return fmt.Sprintf(
		"Your todo list still has %d incomplete item(s), including in_progress: %s. "+
			"If everything is actually done, call `todo_write` to mark them `completed` (you do not need to repeat your answer); otherwise continue finishing the remaining work.",
		open, strings.Join(active, "; "),
	)
}
