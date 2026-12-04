// head.go 构造上下文压缩后的标准替换头部（固定 6 节模板、<task-context>、<standing-request>、<files-already-seen> 与 Recall 提示）。
package compaction

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"plume/internal/core/llm"
)

const (
	// MaxTrackedFiles 压缩摘要里分别保留的已读/已写文件路径上限（对齐 Electron 读写各 20 份）。
	MaxTrackedFiles = 20
	// RecallNote 提醒模型可用 recall 工具检索被压缩的历史原话。
	RecallNote = "Earlier conversation turns were compacted into this summary. If you need exact wording, error traces, or earlier decisions, call the `recall` tool with targeted keywords instead of guessing."
)

// SummaryPromptSystem 是请求模型生成固定 6 节压缩摘要的系统指令。
const SummaryPromptSystem = `You are summarizing an earlier portion of a working conversation so the assistant can continue seamlessly with a smaller context window.
Produce concise, factual Markdown with EXACTLY these 6 sections:
## Goal
## Progress
## Decisions
## Open Items
## Important Context
## Next Steps

Rules:
- Preserve exact file paths, symbol names, command outputs, error codes, and user constraints.
- Record the rationale behind key technical or design decisions (why an option was chosen and alternatives rejected).
- Distinguish verified facts (confirmed via tool output, tests, or file reads) from unverified assumptions or open hypotheses.
- If an existing summary is provided, incrementally update it rather than dropping still-relevant earlier goals, decisions, or constraints.
- Do not fabricate details or invent completed work.
- Keep it tight and directly actionable.`

// FileTouchSummary 记录被压缩区段中读写过的文件路径（各最多 20 份）及需保留的待办/已批计划块。
type FileTouchSummary struct {
	ReadFiles         []string
	WrittenFiles      []string
	TodoBlock         string
	ApprovedPlanBlock string
}

// ExtractTouchedFiles 扫描被压缩的消息段，分别提取最多 20 份已读和已写文件路径。
func ExtractTouchedFiles(retired []llm.Message) FileTouchSummary {
	var readList, writeList []string
	readSeen := map[string]bool{}
	writeSeen := map[string]bool{}

	// 逆序扫描保留最近触碰的 20 份，再反转为时间顺序。
	for i := len(retired) - 1; i >= 0; i-- {
		for _, part := range retired[i].Content {
			if part.Type != "tool_use" {
				continue
			}
			path := extractPathArg(part.Input)
			if path == "" {
				continue
			}
			switch part.Name {
			case "read", "grep", "glob", "ls":
				if !readSeen[path] && len(readList) < MaxTrackedFiles {
					readSeen[path] = true
					readList = append(readList, path)
				}
			case "write", "edit":
				if !writeSeen[path] && len(writeList) < MaxTrackedFiles {
					writeSeen[path] = true
					writeList = append(writeList, path)
				}
			}
		}
	}
	reverseStrings(readList)
	reverseStrings(writeList)
	return FileTouchSummary{ReadFiles: readList, WrittenFiles: writeList}
}

// BuildCompactedHead 将压缩摘要、可选用户重点说明与读写文件清单打包为替换被压缩历史的标准头部消息（默认下接 RoleUser）。
func BuildCompactedHead(summary, standingNote string, files FileTouchSummary, now time.Time) []llm.Message {
	return BuildCompactedHeadForNext(summary, standingNote, files, now, llm.RoleUser)
}

// BuildCompactedHeadForNext 按保留区首条消息角色构造交替合法的压缩头部：
// 下接 RoleAssistant（单轮多步工具循环切分）时仅返回单条 RoleUser 摘要头，避免拼出连续双 Assistant；
// 下接 RoleUser 时返回 User+Assistant 确认对保持严格交替。
func BuildCompactedHeadForNext(summary, standingNote string, files FileTouchSummary, now time.Time, nextRole string) []llm.Message {
	var b strings.Builder
	b.WriteString("<task-context>\n")
	b.WriteString(strings.TrimSpace(summary))
	b.WriteString("\n</task-context>\n")

	if tb := strings.TrimSpace(files.TodoBlock); tb != "" {
		b.WriteString("\n" + tb + "\n")
	}
	if pb := strings.TrimSpace(files.ApprovedPlanBlock); pb != "" {
		b.WriteString("\n" + pb + "\n")
	}

	if note := strings.TrimSpace(standingNote); note != "" {
		b.WriteString("\n<standing-request>\n")
		b.WriteString(note)
		b.WriteString("\n</standing-request>\n")
	}

	if len(files.ReadFiles) > 0 || len(files.WrittenFiles) > 0 {
		b.WriteString("\n<files-already-seen>\n")
		if len(files.WrittenFiles) > 0 {
			b.WriteString("Modified/Created:\n")
			for _, f := range files.WrittenFiles {
				b.WriteString("- " + f + "\n")
			}
		}
		if len(files.ReadFiles) > 0 {
			b.WriteString("Read:\n")
			for _, f := range files.ReadFiles {
				b.WriteString("- " + f + "\n")
			}
		}
		b.WriteString("</files-already-seen>\n")
	}

	b.WriteString("\n" + RecallNote)

	ts := now.UnixMilli()
	if now.IsZero() {
		ts = time.Now().UnixMilli()
	}
	userHead := llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "text", Text: b.String()}},
		Timestamp: ts,
		Synthetic: true,
	}
	if nextRole == llm.RoleAssistant {
		return []llm.Message{userHead}
	}
	return []llm.Message{
		userHead,
		{
			Role:      llm.RoleAssistant,
			Content:   []llm.Content{{Type: "text", Text: "Understood. I have the compacted task context and will continue from here."}},
			Timestamp: ts + 1,
			Synthetic: true,
		},
	}
}

// BuildMechanicalFallbackSummary 在模型不可用或超限时（L3 降级），直接从退休消息提取结构化 6 节本地摘要。
// 若首部存在上一次压缩的 <task-context>，将其核心摘要保留在 Important Context 中防止二次压缩蒸发早期目标与决策。
func BuildMechanicalFallbackSummary(retired []llm.Message, files FileTouchSummary, standingNote string) string {
	priorSummary, body := extractPriorTaskContext(retired)
	var userGoals []string
	var lastAssistant string
	for _, m := range body {
		if m.Synthetic || m.IsToolResultOnly() {
			continue
		}
		t := strings.TrimSpace(m.Text())
		if t == "" {
			continue
		}
		if m.Role == llm.RoleUser {
			userGoals = append(userGoals, truncateRunes(t, 160))
		} else if m.Role == llm.RoleAssistant {
			lastAssistant = truncateRunes(t, 240)
		}
	}
	var b strings.Builder
	b.WriteString("## Goal\n")
	if len(userGoals) > 0 {
		b.WriteString("- Initial request: " + userGoals[0] + "\n")
		if len(userGoals) > 1 {
			b.WriteString("- Latest request in compacted range: " + userGoals[len(userGoals)-1] + "\n")
		}
	} else {
		b.WriteString("- Continuing ongoing session task.\n")
	}
	b.WriteString("\n## Progress\n")
	b.WriteString(fmt.Sprintf("- Compacted %d earlier messages locally.\n", len(retired)))
	if len(files.WrittenFiles) > 0 {
		b.WriteString("- Modified files: " + strings.Join(files.WrittenFiles, ", ") + "\n")
	}
	b.WriteString("\n## Decisions\n")
	if lastAssistant != "" {
		b.WriteString("- Last summary before boundary: " + lastAssistant + "\n")
	} else {
		b.WriteString("- Refer to `recall` tool if specific earlier decisions are needed.\n")
	}
	b.WriteString("\n## Open Items\n")
	if strings.TrimSpace(standingNote) != "" {
		b.WriteString("- " + strings.TrimSpace(standingNote) + "\n")
	} else {
		b.WriteString("- Continue from the recent uncompacted messages below.\n")
	}
	b.WriteString("\n## Important Context\n")
	if priorSummary != "" {
		b.WriteString("- Carried over from prior compaction:\n" + truncateRunes(priorSummary, 1600) + "\n")
	}
	if len(files.ReadFiles) > 0 {
		b.WriteString("- Inspected files: " + strings.Join(files.ReadFiles, ", ") + "\n")
	} else if priorSummary == "" {
		b.WriteString("- Use `recall` to retrieve verbatim snippets from earlier turns.\n")
	}
	b.WriteString("\n## Next Steps\n- Proceed with the active tail of the conversation.\n")
	return b.String()
}

func extractPathArg(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return ""
	}
	if p, ok := obj["path"].(string); ok {
		return strings.TrimSpace(p)
	}
	return ""
}

func reverseStrings(s []string) {
	for i, j := 0, len(s)-1; i < j; i, j = i+1, j-1 {
		s[i], s[j] = s[j], s[i]
	}
}

func truncateRunes(s string, maxR int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= maxR {
		return s
	}
	return string(r[:maxR]) + "…"
}
