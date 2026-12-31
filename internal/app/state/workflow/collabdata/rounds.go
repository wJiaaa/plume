// rounds.go 提供任务子集过滤、紧凑耗时格式化及任务工具名/角色名规范化辅助（零 GUI、零互斥锁）。
package collabdata

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
)

var taskIDInTextPattern = regexp.MustCompile(`\b(?:sa|task)-[A-Za-z0-9_-]+\b`)

// FilterTasksByIDs 按任务 ID 集合保序过滤任务快照。
// 当 roundScoped 为 true 且 allowed 为空时返回 nil，防止空回合退化为整会话任务列表。
func FilterTasksByIDs(tasks []TaskSnapshot, allowed []string, roundScoped bool) []TaskSnapshot {
	if len(tasks) == 0 {
		return nil
	}
	if len(allowed) == 0 {
		if roundScoped {
			return nil
		}
		return tasks
	}
	set := make(map[string]struct{}, len(allowed))
	for _, id := range allowed {
		set[id] = struct{}{}
	}
	out := make([]TaskSnapshot, 0, len(allowed))
	for _, t := range tasks {
		if _, ok := set[t.ID]; ok {
			out = append(out, t)
		}
	}
	return out
}

// FormatElapsed 将运行时长格式化为紧凑等宽文本（如 15s、4m、4m 31s、1h 05m）。
func FormatElapsed(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	secs := int(d.Seconds())
	if secs < 60 {
		return fmt.Sprintf("%ds", secs)
	}
	mins, remSecs := secs/60, secs%60
	if mins < 60 {
		if remSecs == 0 {
			return fmt.Sprintf("%dm", mins)
		}
		return fmt.Sprintf("%dm %ds", mins, remSecs)
	}
	return fmt.Sprintf("%dh %02dm", mins/60, mins%60)
}

// MatchesTaskCardTool 判断工具名是否归属子智能体任务卡（含原生 task 与外部引擎 subagent/Agent）。
func MatchesTaskCardTool(toolName string) bool {
	switch strings.TrimSpace(toolName) {
	// 因为存量 sessions.db 历史会话已落盘（及读入归一）tool_use 名称 "plume.subagents/task"，所以此处保留该历史值匹配。
	case "task", "plume.subagents/task", "subagent", "Agent":
		return true
	default:
		return false
	}
}

// IsNativeSubagentTool 报告工具名是否为外部执行引擎原生子智能体工具。
func IsNativeSubagentTool(toolName string) bool {
	switch strings.TrimSpace(toolName) {
	case "subagent", "Agent":
		return true
	default:
		return false
	}
}

// ExtractTaskIDFromResult 从无结构化详情的文本输出中提取 sa-* / task-* 任务标识。
func ExtractTaskIDFromResult(result string) string {
	return taskIDInTextPattern.FindString(strings.TrimSpace(result))
}

// NormalizeAgentName 去除前导 @ 并小写化角色名；空值回退为 "general"。
func NormalizeAgentName(raw string) string {
	trimmed := strings.TrimPrefix(strings.TrimSpace(raw), "@")
	if trimmed == "" {
		return "general"
	}
	return strings.ToLower(trimmed)
}

// HumanizeProviderSlug 将小写连字符/下划线引擎标识转为可读展示名称（已含大写或空格时保持原样）。
func HumanizeProviderSlug(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	for _, r := range trimmed {
		if unicode.IsUpper(r) || unicode.IsSpace(r) {
			return trimmed
		}
	}
	parts := strings.FieldsFunc(trimmed, func(r rune) bool {
		return r == '-' || r == '_' || r == '/'
	})
	if len(parts) == 0 {
		return trimmed
	}
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if runes := []rune(part); len(runes) > 0 {
			runes[0] = unicode.ToUpper(runes[0])
			out = append(out, string(runes))
		}
	}
	return strings.Join(out, " ")
}
