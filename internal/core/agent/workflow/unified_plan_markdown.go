// unified_plan_markdown.go 提供结构化计划渲染 Markdown、旧纯 Markdown 自动拆解步骤以及入参规范化纯函数。
package workflow

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

var (
	reNumberedItem = regexp.MustCompile(`^\s*(\d+)[\.\)]\s+(.+)$`)
	reTaskBullet   = regexp.MustCompile(`^\s*[-*]\s+\[([ xX~-])\]\s+(.+)$`)
	reBacktickPath = regexp.MustCompile("`([^`\\s]+/[^`\\s]+|[^`\\s]+\\.[A-Za-z0-9]{1,8})`")
)

// RenderMarkdown 将结构化 UnifiedPlan 渲染为可读 Markdown（用于落盘、压缩头兼容与旧版面板回退展示）。
func (p *UnifiedPlan) RenderMarkdown() string {
	if p == nil {
		return ""
	}
	if len(p.Steps) == 0 && strings.TrimSpace(p.MarkdownFallback) != "" {
		return strings.TrimSpace(p.MarkdownFallback)
	}
	var b strings.Builder
	if goal := p.DisplayGoal(); goal != "" {
		b.WriteString("## Goal\n\n" + goal + "\n")
	}
	if len(p.Steps) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString("## Steps\n")
		for i, st := range p.Steps {
			fmt.Fprintf(&b, "\n### %d. %s (`%s`)\n", i+1, strings.TrimSpace(st.Title), strings.TrimSpace(st.ID))
			if d := strings.TrimSpace(st.DetailMarkdown); d != "" {
				b.WriteString("\n" + d + "\n")
			}
			if len(st.Files) > 0 {
				b.WriteString("\nFiles:\n")
				for _, f := range st.Files {
					b.WriteString("- `" + f + "`\n")
				}
			}
			if len(st.Comments) > 0 {
				b.WriteString("\nUser notes:\n")
				for _, cm := range st.Comments {
					b.WriteString("- " + cm + "\n")
				}
			}
		}
	}
	if allFiles := collectPlanFiles(p.Steps); len(allFiles) > 0 {
		b.WriteString("\n## Files\n\n")
		for _, f := range allFiles {
			b.WriteString("- `" + f + "`\n")
		}
	}
	return strings.TrimSpace(b.String())
}

// NormalizePlanInput 校验并规范化 submit_plan 入参（同时兼容新版 goal+steps 与旧版 title+plan）。
func NormalizePlanInput(in PlanInput, sessionID, callID string) (PlanInput, *UnifiedPlan, error) {
	norm := PlanInput{
		PlanID: strings.TrimSpace(in.PlanID),
		Title:  strings.TrimSpace(in.Title),
		Goal:   strings.TrimSpace(in.Goal),
		Plan:   strings.TrimSpace(in.Plan),
	}
	steps := normalizePlanSteps(in.Steps, false)
	if len(steps) == 0 && norm.Plan != "" {
		parsedGoal, parsedSteps := ParseMarkdownPlanSteps(norm.Plan)
		if norm.Goal == "" {
			norm.Goal = parsedGoal
		}
		steps = parsedSteps
	}
	if norm.Goal == "" {
		norm.Goal = norm.Title
	}
	if norm.Title == "" {
		norm.Title = trimSingleLine(norm.Goal, 80)
	}
	if norm.Title == "" && len(steps) > 0 {
		norm.Title = trimSingleLine(steps[0].Title, 80)
	}
	if norm.Title == "" || (norm.Plan == "" && len(steps) == 0) {
		return norm, nil, fmt.Errorf("submit_plan requires non-empty title/goal and either steps or plan")
	}
	if len(steps) == 0 {
		steps = []PlanStep{{ID: "step-1", Title: norm.Title, DetailMarkdown: norm.Plan, State: TodoPending}}
	}
	planID := norm.PlanID
	if planID == "" {
		if cid := strings.TrimSpace(callID); cid != "" {
			planID = "plan-" + cid
		} else {
			planID = fmt.Sprintf("plan-%d", time.Now().UnixNano())
		}
	}
	nowMs := time.Now().UnixMilli()
	up := &UnifiedPlan{
		PlanID:           planID,
		SessionID:        strings.TrimSpace(sessionID),
		Title:            norm.Title,
		Goal:             norm.Goal,
		Phase:            PhaseDraft,
		Steps:            steps,
		MarkdownFallback: norm.Plan,
		CreatedAt:        nowMs,
		UpdatedAt:        nowMs,
	}
	if norm.Plan == "" {
		norm.Plan = up.RenderMarkdown()
		up.MarkdownFallback = norm.Plan
	}
	norm.PlanID = planID
	norm.Steps = ClonePlanSteps(steps)
	return norm, up, nil
}

// ParseMarkdownPlanSteps 从旧纯 Markdown 计划正文中自动解析目标 Goal 与结构化步骤列表。
func ParseMarkdownPlanSteps(markdown string) (string, []PlanStep) {
	text := strings.ReplaceAll(strings.TrimSpace(markdown), "\r\n", "\n")
	if text == "" {
		return "", nil
	}
	lines := strings.Split(text, "\n")
	var goalLines, globalFiles []string
	section := ""
	type rawParsed struct {
		title  string
		state  TodoStatus
		detail []string
	}
	var parsed []rawParsed
	var cur *rawParsed
	flushCur := func() {
		if cur != nil {
			parsed = append(parsed, *cur)
			cur = nil
		}
	}

	inFence := false
	fenceChar := byte(0)
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if fence := markdownFencePrefix(trimmed); fence != 0 {
			if !inFence {
				inFence = true
				fenceChar = fence
			} else if fence == fenceChar {
				inFence = false
				fenceChar = 0
			}
			if cur != nil {
				cur.detail = append(cur.detail, line)
			}
			continue
		}
		if inFence {
			if cur != nil {
				cur.detail = append(cur.detail, line)
			}
			continue
		}
		if strings.HasPrefix(trimmed, "## ") {
			flushCur()
			section = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(trimmed, "## ")))
			continue
		}
		if strings.HasPrefix(trimmed, "# ") {
			if len(goalLines) == 0 {
				goalLines = append(goalLines, strings.TrimSpace(strings.TrimPrefix(trimmed, "# ")))
			}
			continue
		}
		switch {
		case strings.Contains(section, "goal") || strings.Contains(section, "目标") || strings.Contains(section, "overview"):
			if trimmed != "" {
				goalLines = append(goalLines, trimmed)
			}
		case strings.Contains(section, "file") || strings.Contains(section, "文件"):
			if f := extractMarkdownFileLine(trimmed); f != "" {
				globalFiles = append(globalFiles, f)
			}
		case isPlanStepSection(section):
			if strings.HasPrefix(trimmed, "### ") {
				flushCur()
				h := strings.TrimSpace(strings.TrimPrefix(trimmed, "### "))
				if m := reNumberedItem.FindStringSubmatch(h); len(m) == 3 {
					h = strings.TrimSpace(m[2])
				}
				if h != "" {
					cur = &rawParsed{title: h, state: TodoPending}
				}
				continue
			}
			if m := reTaskBullet.FindStringSubmatch(line); len(m) == 3 {
				flushCur()
				cur = &rawParsed{title: strings.TrimSpace(m[2]), state: parseCheckboxState(m[1])}
				continue
			}
			if m := reNumberedItem.FindStringSubmatch(line); len(m) == 3 && !strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "\t") {
				flushCur()
				cur = &rawParsed{title: strings.TrimSpace(m[2]), state: TodoPending}
				continue
			}
			if cur != nil && (trimmed != "" || len(cur.detail) > 0) {
				cur.detail = append(cur.detail, line)
			}
		}
	}
	flushCur()

	goal := strings.TrimSpace(strings.Join(goalLines, " "))
	if goal == "" {
		goal = firstMarkdownHeading(text)
	}
	if len(parsed) == 0 {
		for _, line := range lines {
			if strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") {
				if item := strings.TrimSpace(line[2:]); item != "" {
					parsed = append(parsed, rawParsed{title: item, state: TodoPending})
				}
			}
		}
	}
	steps := make([]PlanStep, 0, len(parsed))
	usedIDs := make(map[string]bool, len(parsed))
	for i, p := range parsed {
		title, parsedID := stripTrailingStepIDTag(p.title)
		id := parsedID
		if id == "" || usedIDs[id] {
			id = fmt.Sprintf("step-%d", i+1)
			for seq := i + 1; usedIDs[id]; seq++ {
				id = fmt.Sprintf("step-%d", seq)
			}
		}
		usedIDs[id] = true
		detail := strings.TrimSpace(strings.Join(p.detail, "\n"))
		steps = append(steps, PlanStep{
			ID:             id,
			Title:          title,
			DetailMarkdown: detail,
			Files:          extractBacktickFiles(title + "\n" + detail),
			State:          p.state,
		})
	}
	if len(steps) == 1 && len(steps[0].Files) == 0 && len(globalFiles) > 0 {
		steps[0].Files = cleanStringSlice(globalFiles, true)
	}
	return goal, steps
}

func isPlanStepSection(section string) bool {
	return section == "" || strings.Contains(section, "step") || strings.Contains(section, "approach") ||
		strings.Contains(section, "plan") || strings.Contains(section, "impl") ||
		strings.Contains(section, "步骤") || strings.Contains(section, "方案")
}

func firstMarkdownHeading(md string) string {
	for _, line := range strings.Split(md, "\n") {
		if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, "#") {
			if h := strings.TrimSpace(strings.TrimLeft(trimmed, "#")); h != "" {
				return h
			}
		}
	}
	return ""
}

func trimSingleLine(s string, maxRunes int) string {
	for _, line := range strings.Split(strings.TrimSpace(s), "\n") {
		if t := strings.TrimSpace(line); t != "" {
			if r := []rune(t); maxRunes > 0 && len(r) > maxRunes {
				return string(r[:maxRunes])
			}
			return t
		}
	}
	return ""
}

func parseCheckboxState(mark string) TodoStatus {
	switch strings.ToLower(strings.TrimSpace(mark)) {
	case "x":
		return TodoCompleted
	case "~":
		return TodoInProgress
	case "-":
		return TodoSkipped
	default:
		return TodoPending
	}
}

func markdownFencePrefix(trimmed string) byte {
	if strings.HasPrefix(trimmed, "```") {
		return '`'
	}
	if strings.HasPrefix(trimmed, "~~~") {
		return '~'
	}
	return 0
}

func stripTrailingStepIDTag(title string) (string, string) {
	t := strings.TrimSpace(title)
	if idx := strings.LastIndex(t, " (`"); idx > 0 && strings.HasSuffix(t, "`)") {
		id := strings.TrimSpace(t[idx+3 : len(t)-2])
		return strings.TrimSpace(t[:idx]), id
	}
	return t, ""
}

func extractMarkdownFileLine(trimmed string) string {
	if !strings.HasPrefix(trimmed, "- ") && !strings.HasPrefix(trimmed, "* ") {
		return ""
	}
	rest := strings.TrimSpace(trimmed[2:])
	if m := reBacktickPath.FindStringSubmatch(rest); len(m) == 2 && looksLikeFilePath(m[1]) {
		return strings.TrimSpace(m[1])
	}
	if fields := strings.Fields(rest); len(fields) > 0 {
		cand := strings.Trim(fields[0], "`*,:")
		if looksLikeFilePath(cand) {
			return cand
		}
	}
	return ""
}

func extractBacktickFiles(text string) []string {
	matches := reBacktickPath.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return nil
	}
	raw := make([]string, 0, len(matches))
	for _, m := range matches {
		if len(m) == 2 && looksLikeFilePath(m[1]) {
			raw = append(raw, m[1])
		}
	}
	return cleanStringSlice(raw, true)
}

var knownFileExtensions = map[string]bool{
	"go": true, "mod": true, "sum": true, "md": true, "txt": true,
	"json": true, "yaml": true, "yml": true, "toml": true, "xml": true, "ini": true, "env": true,
	"ts": true, "tsx": true, "js": true, "jsx": true, "mjs": true, "cjs": true,
	"py": true, "rs": true, "sh": true, "bash": true, "zsh": true, "sql": true,
	"css": true, "scss": true, "less": true, "html": true, "htm": true, "svg": true,
	"c": true, "h": true, "cc": true, "cpp": true, "hpp": true, "swift": true, "kt": true, "kts": true, "java": true, "zig": true,
	"proto": true, "graphql": true, "lock": true, "cfg": true, "conf": true, "plist": true, "gradle": true,
}

// looksLikeFilePath 过滤普通代码符号引用（如 ui.NewMemo、plan.Steps、v1.0），仅保留真实路径或已知文件后缀。
func looksLikeFilePath(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		return false
	}
	if strings.Contains(s, "/") {
		return !strings.HasPrefix(s, "//") && !strings.HasSuffix(s, "/")
	}
	dot := strings.LastIndexByte(s, '.')
	if dot <= 0 || dot >= len(s)-1 {
		return false
	}
	ext := s[dot+1:]
	return knownFileExtensions[ext]
}

func collectPlanFiles(steps []PlanStep) []string {
	var raw []string
	for _, st := range steps {
		raw = append(raw, st.Files...)
	}
	return cleanStringSlice(raw, true)
}
