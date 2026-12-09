// chat_tools_diff.go 负责内联 Diff 统计与状态构建、read 工具输出解析及通用 JSON/时长提取辅助。
package tools

import (
	"cmp"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	"plume/internal/core/agent/runtime/wakeups"
	"plume/internal/infra/locales"
)

// computeDiffCounts 计算旧新文本的增删行数，供工具行尾与工具组汇总的 +N −M 展示。
func ComputeDiffCounts(oldText, newText string) (added, removed int) {
	if oldText == newText {
		return 0, 0
	}
	splitLines := func(s string) []string {
		if s == "" {
			return nil
		}
		s = strings.TrimSuffix(s, "\n")
		return strings.Split(s, "\n")
	}
	a := splitLines(oldText)
	b := splitLines(newText)
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		a = a[1:]
		b = b[1:]
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a = a[:len(a)-1]
		b = b[:len(b)-1]
	}
	m, n := len(a), len(b)
	if m == 0 {
		return n, 0
	}
	if n == 0 {
		return 0, m
	}
	if m*n > 250_000 {
		counts := make(map[string]int, m)
		for _, line := range a {
			counts[line]++
		}
		common := 0
		for _, line := range b {
			if counts[line] > 0 {
				counts[line]--
				common++
			}
		}
		return n - common, m - common
	}
	prev := make([]int, n+1)
	cur := make([]int, n+1)
	for i := 1; i <= m; i++ {
		for j := 1; j <= n; j++ {
			if a[i-1] == b[j-1] {
				cur[j] = prev[j-1] + 1
			} else if prev[j] >= cur[j-1] {
				cur[j] = prev[j]
			} else {
				cur[j] = cur[j-1]
			}
		}
		prev, cur = cur, prev
	}
	lcs := prev[n]
	return n - lcs, m - lcs
}

const maxInlineDiffLines = 600

func clampLines(text string, limit int) (string, int) {
	if limit <= 0 || text == "" {
		return text, 0
	}
	lines := strings.Split(text, "\n")
	if len(lines) <= limit {
		return text, 0
	}
	return strings.Join(lines[:limit], "\n"), len(lines) - limit
}

// buildInlineDiffState 为工具调用结果或审批卡构造高亮 DiffState：
// 使用 editor.DiffBars（左缘实色增删条）与词级行内高亮，超过 600 行温和截断防卡顿。
func buildInlineDiffState(path, oldText, newText string) (ds *editor.DiffState, fitContent bool) {
	ds, fitContent, _ = buildInlineDiffStateWithClamp(path, oldText, newText)
	return ds, fitContent
}

func buildInlineDiffStateWithClamp(path, oldText, newText string) (ds *editor.DiffState, fitContent bool, omitted int) {
	cOld, dropOld := clampLines(oldText, maxInlineDiffLines)
	cNew, dropNew := clampLines(newText, maxInlineDiffLines)
	omitted = max(dropOld, dropNew)

	oldBuf := editor.NewBuffer(cOld)
	newBuf := editor.NewBuffer(cNew)
	if lang := editor.LanguageFor(filepath.Base(path)); lang != nil {
		oldBuf.SetLanguage(lang)
		newBuf.SetLanguage(lang)
	}
	return &editor.DiffState{
		Old:          oldBuf,
		New:          newBuf,
		Layout:       editor.DiffUnified,
		Inline:       editor.DiffInlineWordAlt,
		Indicators:   editor.DiffBars,
		ContextLines: 3,
		Wrap:         true,
		FitContent:   true,
	}, true, omitted
}

// parseReadToolOutput 解析 read 工具输出的 "%d: %s" 编号行和尾部省略说明，用于构造语法高亮 + 独立行号栏视图。
func ParseReadToolOutput(raw string) (code string, startLine int, tailNote string, ok bool) {
	if strings.TrimSpace(raw) == "" {
		return "", 0, "", false
	}
	lines := strings.Split(strings.TrimRight(raw, "\n"), "\n")
	var codeLines []string
	var notes []string
	firstNum := 0
	parsedCount := 0
	for idx, line := range lines {
		colon := strings.Index(line, ": ")
		if colon > 0 && colon <= 8 {
			numStr := strings.TrimSpace(line[:colon])
			if n, err := strconv.Atoi(numStr); err == nil && n > 0 {
				if firstNum == 0 {
					firstNum = n
				}
				codeLines = append(codeLines, line[colon+2:])
				parsedCount++
				continue
			}
		}
		// 末尾的非行号附注（例如 "… 还有 120 行"）单独收集
		if parsedCount > 0 && idx >= len(lines)-2 {
			if t := strings.TrimSpace(line); t != "" {
				notes = append(notes, t)
			}
			continue
		}
		return "", 0, "", false
	}
	if parsedCount == 0 {
		return "", 0, "", false
	}
	return strings.Join(codeLines, "\n"), firstNum, strings.Join(notes, " "), true
}

func ExtractToolJSONString(raw json.RawMessage, key string) string {
	if len(raw) == 0 {
		return ""
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return ""
	}
	if s, ok := m[key].(string); ok {
		return s
	}
	return ""
}

func extractToolJSONInt(raw json.RawMessage, key string) (int, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return 0, false
	}
	if f, ok := m[key].(float64); ok {
		return int(f), true
	}
	return 0, false
}

func SummarizeToolInput(name string, raw json.RawMessage) string {
	switch name {
	case "read", "write", "edit", "ls":
		return ExtractToolJSONString(raw, "path")
	case "glob", "grep":
		return ExtractToolJSONString(raw, "pattern")
	case "recall":
		return ExtractToolJSONString(raw, "query")
	case "skill":
		return strings.TrimSpace(cmp.Or(
			ExtractToolJSONString(raw, "name"),
			ExtractToolJSONString(raw, "skill"),
			ExtractToolJSONString(raw, "skill_name"),
			ExtractToolJSONString(raw, "skillName"),
		))
	case "bash":
		cmd := strings.TrimSpace(ExtractToolJSONString(raw, "command"))
		if idx := strings.IndexByte(cmd, '\n'); idx >= 0 {
			cmd = cmd[:idx] + " …"
		}
		if r := []rune(cmd); len(r) > 60 {
			cmd = string(r[:60]) + "…"
		}
		return cmd
	default:
		return cmp.Or(ExtractToolJSONString(raw, "path"), SummarizeToolInput("bash", raw),
			ExtractToolJSONString(raw, "pattern"), ExtractToolJSONString(raw, "query"), ExtractToolJSONString(raw, "label"),
			strings.TrimSpace(ExtractToolJSONString(raw, "action")), strings.TrimSpace(ExtractToolJSONString(raw, "summary")))
	}
}

func formatDurationMs(ms int64) string {
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	return fmt.Sprintf("%.1fs", float64(ms)/1000.0)
}

func extractToolJSONBool(raw json.RawMessage, key string) bool {
	if len(raw) == 0 {
		return false
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return false
	}
	b, _ := m[key].(bool)
	return b
}

func formatDelaySecondsZH(sec int) string {
	if sec <= 0 {
		return ""
	}
	if sec < 60 {
		return fmt.Sprintf("%d 秒后", sec)
	}
	if sec%3600 == 0 {
		return fmt.Sprintf("%d 小时后", sec/3600)
	}
	if sec%60 == 0 {
		return fmt.Sprintf("%d 分钟后", sec/60)
	}
	return fmt.Sprintf("%d 分 %d 秒后", sec/60, sec%60)
}

func extractBgDeliveryCount(tc *state.ToolCallEntry) int {
	if tc == nil {
		return 1
	}
	if n, ok := extractToolJSONInt(tc.Details, "count"); ok && n > 0 {
		return n
	}
	return 1
}

// formatSpecializedToolLabel 为 bash_output、后台送达、monitor、协作工具、定时唤醒与 MCP 工具生成专属中文标签。
func formatSpecializedToolLabel(m locales.Messages, tc *state.ToolCallEntry, running bool, zh bool) (ToolCallLabel, bool) {
	raw := tc.EffectiveInput()
	switch tc.Name {
	case "stop_subagent", "yield", "spawn_session", "hand_off_to_session", "dismiss_task", "archive_session":
		return formatSubagentToolLabel(m, tc, running)
	case "bg_delivery":
		lbl := strings.TrimSpace(tc.Summary)
		if lbl == "" {
			if n := extractBgDeliveryCount(tc); n > 1 {
				lbl = fmt.Sprintf("%d 个后台命令结束", n)
			} else {
				lbl = "后台命令结束"
			}
		}
		return ToolCallLabel{Verb: lbl}, true
	case "bash_output":
		if n, ok := extractToolJSONInt(tc.Details, "mergedCount"); ok && n > 1 {
			desc := strings.TrimSpace(ExtractToolJSONString(tc.Details, "jobDescription"))
			if desc == "" {
				desc = strings.TrimSpace(ExtractToolJSONString(tc.Details, "jobId"))
			}
			if desc != "" {
				return ToolCallLabel{Verb: fmt.Sprintf("查看「%s」的输出（%d 次）", desc, n)}, true
			}
			return ToolCallLabel{Verb: fmt.Sprintf("查看后台输出（%d 次）", n)}, true
		}
		jobID := strings.TrimSpace(ExtractToolJSONString(raw, "job_id"))
		if jobID == "" {
			jobID = strings.TrimSpace(ExtractToolJSONString(raw, "id"))
		}
		if extractToolJSONBool(raw, "kill") {
			return ToolCallLabel{Verb: "停止后台任务", Subject: jobID}, true
		}
		desc := strings.TrimSpace(ExtractToolJSONString(tc.Details, "command"))
		if desc == "" {
			desc = jobID
		}
		if desc != "" {
			return ToolCallLabel{Verb: fmt.Sprintf("查看「%s」的输出", desc)}, true
		}
		return ToolCallLabel{Verb: m.ToolVerbBashOutput()}, true
	case "monitor":
		subj := strings.TrimSpace(tc.EnsureParsedArgs().Description)
		if subj == "" {
			subj = strings.TrimSpace(ExtractToolJSONString(raw, "command"))
		}
		verb := "已开始监视"
		if running {
			verb = "监视中"
		}
		return ToolCallLabel{Verb: verb, Subject: subj}, true
	case "read_main_chat":
		verb := "翻看主会话"
		if running {
			verb = "正在翻看主会话"
		}
		subj := strings.TrimSpace(ExtractToolJSONString(raw, "query"))
		if subj == "" {
			switch strings.ToLower(strings.TrimSpace(ExtractToolJSONString(raw, "start"))) {
			case "oldest":
				subj = "从最早开始"
			case "latest":
				subj = "最近消息"
			}
		}
		return ToolCallLabel{Verb: verb, Subject: subj}, true
	case "control_main":
		act := strings.ToLower(strings.TrimSpace(ExtractToolJSONString(raw, "action")))
		verb := "控制主会话"
		switch act {
		case "pause":
			verb = "暂停主会话"
		case "resume":
			verb = "继续主会话"
		case "status":
			verb = "查看主会话"
		}
		note := ""
		if act == "pause" && extractToolJSONBool(raw, "discardPlan") {
			note = "（清理待执行计划）"
		}
		return ToolCallLabel{Verb: verb, Note: note}, true
	case "send_to_session":
		verb := "发给其他会话"
		if running {
			verb = "正在发给其他会话"
		}
		subj := strings.TrimSpace(ExtractToolJSONString(tc.Details, "toTitle"))
		if subj == "" {
			subj = strings.TrimSpace(ExtractToolJSONString(raw, "to"))
		}
		return ToolCallLabel{Verb: verb, Subject: subj}, true
	case "cron_create":
		cronExpr := strings.TrimSpace(ExtractToolJSONString(raw, "cron"))
		desc := wakeups.DescribeCron(cronExpr, zh)
		if desc == "" {
			desc = cronExpr
		}
		reason := strings.TrimSpace(ExtractToolJSONString(raw, "reason"))
		subj := desc
		if reason != "" && subj != "" {
			subj = desc + " · " + reason
		} else if reason != "" {
			subj = reason
		}
		return ToolCallLabel{Verb: "创建定时任务", Subject: subj}, true
	case "cron_list":
		return ToolCallLabel{Verb: "查看定时任务", Subject: strings.TrimSpace(tc.Summary)}, true
	case "cron_delete":
		id := strings.TrimSpace(ExtractToolJSONString(raw, "id"))
		return ToolCallLabel{Verb: "取消定时任务", Subject: id}, true
	case "schedule_wakeup":
		reason := strings.TrimSpace(ExtractToolJSONString(raw, "reason"))
		delaySec, _ := extractToolJSONInt(raw, "delay_seconds")
		return ToolCallLabel{Verb: "安排定时唤醒", Subject: reason, Note: formatDelaySecondsZH(delaySec)}, true
	case "mcp_search":
		q := strings.TrimSpace(ExtractToolJSONString(raw, "query"))
		return ToolCallLabel{Verb: m.ToolVerbMCPSearch(), Subject: q}, true
	case "mcp_call":
		toolName := strings.TrimSpace(ExtractToolJSONString(raw, "tool"))
		if srv := strings.TrimSpace(ExtractToolJSONString(tc.Details, "serverName")); srv != "" {
			if rawName := strings.TrimSpace(ExtractToolJSONString(tc.Details, "toolName")); rawName != "" {
				toolName = srv + " → " + rawName
			}
		}
		return ToolCallLabel{Verb: m.ToolVerbMCPCall(), Subject: toolName}, true
	default:
		if strings.HasPrefix(tc.Name, "mcp__") {
			subj := strings.TrimPrefix(tc.Name, "mcp__")
			if srv := strings.TrimSpace(ExtractToolJSONString(tc.Details, "serverName")); srv != "" {
				if rawName := strings.TrimSpace(ExtractToolJSONString(tc.Details, "toolName")); rawName != "" {
					subj = srv + " → " + rawName
				}
			}
			return ToolCallLabel{Verb: m.ToolVerbMCPCall(), Subject: subj}, true
		}
		return ToolCallLabel{}, false
	}
}
