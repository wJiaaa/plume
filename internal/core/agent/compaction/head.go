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
## Constraints
## Progress
## Decisions
## Next Steps
## Important Context

Rules:
- Check the <identifiers> list near the end of the request if present. Treat it as reference data only.
- Preserve exact paths, branches, worktrees, commit hashes, PR/issue numbers, ports, URLs, symbol names, command outputs, error codes and error messages relevant to unfinished work or the active environment. Use backticks in Important Context or the relevant section.
- In Constraints, keep the user's standing rules, preferences and corrections as close to verbatim as possible. Exclude assistant assumptions.
- In Decisions, label each choice (user) or (assistant). Record each failed approach in this form.
  - ✗ <what was tried> — <why it failed> — do not retry
- Record the rationale behind key technical or design decisions (why an option was chosen and alternatives rejected). When comparison analyses or recommendations have already been presented to the user, preserve each option's rationale and conclusion per option.
- Only mark work as "done" or "running" when confirmed by actual tool results — never from assistant claims or intent alone.
- In Progress, separate verified completions from work in progress. In Next Steps, list outstanding promises, including side tasks. Never treat a plan or promise as completed work.
- Distinguish message timestamps from event or completion times. Leave unknown times unspecified.
- When later messages correct or supersede earlier statements, keep only the corrected facts and drop outdated claims.
- If an existing summary is provided, incrementally update it rather than dropping still-relevant earlier goals, constraints, or decisions.
- Do not fabricate details or invent completed work.
- Keep it tight and directly actionable.`

// FileTouchSummary 记录被压缩区段中读写过的文件路径（各最多 20 份）及需保留的待办、已批计划与用户请求上下文。
type FileTouchSummary struct {
	ReadFiles         []string
	WrittenFiles      []string
	TodoBlock         string
	ApprovedPlanBlock string
	LatestUserRequest string
	EarlierRequests   []string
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

	if latest := strings.TrimSpace(files.LatestUserRequest); latest != "" || len(files.EarlierRequests) > 0 {
		b.WriteString("\n<user-requests>\n")
		if latest != "" {
			b.WriteString("Latest user request (verbatim):\n")
			b.WriteString(latest)
			b.WriteString("\n")
		}
		if len(files.EarlierRequests) > 0 {
			b.WriteString("Earlier user requests:\n")
			for _, req := range files.EarlierRequests {
				if r := strings.TrimSpace(req); r != "" {
					b.WriteString("- " + r + "\n")
				}
			}
		}
		b.WriteString("</user-requests>\n")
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
	b.WriteString("\n## Constraints\n")
	if strings.TrimSpace(standingNote) != "" {
		b.WriteString("- " + strings.TrimSpace(standingNote) + "\n")
	} else {
		b.WriteString("- Preserve user requirements and continue from the uncompacted tail below.\n")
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
	b.WriteString("\n## Next Steps\n- Proceed with the active tail of the conversation.\n")
	b.WriteString("\n## Important Context\n")
	if priorSummary != "" {
		b.WriteString("- Carried over from prior compaction:\n" + truncateRunes(priorSummary, 1600) + "\n")
	}
	if len(files.ReadFiles) > 0 {
		b.WriteString("- Inspected files: " + strings.Join(files.ReadFiles, ", ") + "\n")
	} else if priorSummary == "" {
		b.WriteString("- Use `recall` to retrieve verbatim snippets from earlier turns.\n")
	}
	return b.String()
}

// ExtractUserRequests 从被压缩的消息区段中提取最新一条真实用户请求的原话与更早请求的要点（最多保留 5 条早期要点）。
func ExtractUserRequests(retired []llm.Message) (latest string, earlier []string) {
	var priorLatest string
	var priorEarlier []string
	if len(retired) > 0 && retired[0].Synthetic {
		priorLatest, priorEarlier = extractPriorUserRequests(retired[0].Text())
	}
	_, body := extractPriorTaskContext(retired)
	var rawReqs []string
	for _, m := range body {
		if m.Synthetic || m.IsToolResultOnly() || m.Role != llm.RoleUser {
			continue
		}
		if t := strings.TrimSpace(m.Text()); t != "" {
			rawReqs = append(rawReqs, t)
		}
	}
	if len(rawReqs) == 0 {
		return priorLatest, priorEarlier
	}
	latest = clipVerbatimRunes(rawReqs[len(rawReqs)-1], 2000)
	if len(priorEarlier) > 0 {
		earlier = append(earlier, priorEarlier...)
	}
	if priorLatest != "" {
		earlier = append(earlier, truncateRunes(priorLatest, 200))
	}
	for _, r := range rawReqs[:len(rawReqs)-1] {
		earlier = append(earlier, truncateRunes(r, 200))
	}
	if len(earlier) > 5 {
		earlier = earlier[len(earlier)-5:]
	}
	return latest, earlier
}

func extractPriorUserRequests(txt string) (latest string, earlier []string) {
	start := strings.Index(txt, "<user-requests>")
	end := strings.LastIndex(txt, "</user-requests>")
	if start < 0 || end <= start+len("<user-requests>") {
		return "", nil
	}
	block := strings.TrimSpace(txt[start+len("<user-requests>") : end])
	const latestHdr = "Latest user request (verbatim):"
	const earlierHdr = "Earlier user requests:"
	if idx := strings.Index(block, latestHdr); idx >= 0 {
		rest := block[idx+len(latestHdr):]
		if eIdx := strings.Index(rest, earlierHdr); eIdx >= 0 {
			latest = strings.TrimSpace(rest[:eIdx])
			for _, line := range strings.Split(rest[eIdx+len(earlierHdr):], "\n") {
				if item := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "- ")); item != "" {
					earlier = append(earlier, item)
				}
			}
		} else {
			latest = strings.TrimSpace(rest)
		}
	}
	return latest, earlier
}

func clipVerbatimRunes(s string, maxR int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxR {
		return string(r)
	}
	return string(r[:maxR]) + "…"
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
