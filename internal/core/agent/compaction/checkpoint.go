// checkpoint.go 统一模型摘要的六节结构，并在滚动合并时补回遗漏的约束和活跃句柄。
package compaction

import (
	"regexp"
	"slices"
	"strings"

	"plume/internal/core/llm"
)

const (
	// MaxCarriedConstraints 限制单次合并从旧摘要补回的约束条数。
	MaxCarriedConstraints = 25
	// MaxCarriedHardFacts 限制单次合并从旧摘要补回的活跃句柄行数。
	MaxCarriedHardFacts = 30
)

var (
	summaryHeadings = []string{"Goal", "Constraints", "Progress", "Decisions", "Next Steps", "Important Context"}
	headingNumber   = regexp.MustCompile(`^\d+[.)、]\s*`)
	listMarker      = regexp.MustCompile(`^(?:[-*+]|\d+[.)])\s+`)
	quotedCore      = regexp.MustCompile(`\x60[^\x60]+\x60|"[^"]+"|“[^”]+”|「[^」]+」`)
	revocation      = regexp.MustCompile(`(?i)\b(?:revoked|no longer)\b|不再|取消|撤销|作废`)
	codeOrPath      = regexp.MustCompile(`\x60[^\x60]*\x60|\S*[/\\]\S*`)
	retiredStatus   = regexp.MustCompile(`(?i)\b(?:merged|shipped|closed|completed|done|resolved|deleted|retired|superseded|cancelled|canceled)\b|已(?:合并|发布|关闭|完成|解决|删除|弃用|替代|取消|作废)`)
	negatedStatus   = regexp.MustCompile(`(?i)(?:\bnot|\bnever|n['’]t)(?:\s+(?:yet|been))*\s+(?:` + retiredStatus.String() + `)`)
	digitRun        = regexp.MustCompile(`[0-9]+`)
)

// FinalizeSummary 规范可识别的模型摘要，按本段真实对话中的撤销和完成声明筛选旧摘要要点。
func FinalizeSummary(summary, priorSummary string, retired []llm.Message) string {
	summary = strings.TrimSpace(summary)
	sections := parseSummarySections(summary)
	if sections == nil {
		return summary
	}
	// 只折叠本轮的序言和非标准节，旧摘要只从指定的两节续传。
	sections["Important Context"] = append(sections["Important Context"], sections[""]...)
	if priorSummary != "" {
		prior := parseSummarySections(priorSummary)
		revoked, completed := retirementEvidence(retired)
		// 仅匹配正文，避免 Goal 等固定标题误命中 Go 之类的短约束。
		var lines []string
		for _, heading := range summaryHeadings {
			lines = append(lines, sections[heading]...)
		}
		body := strings.Join(lines, "\n")
		sections["Constraints"] = carryConstraints(sections["Constraints"], prior["Constraints"], body, revoked)
		sections["Important Context"] = carryHardFacts(sections["Important Context"], prior["Important Context"], body, completed)
	}
	return renderSummary(sections)
}

func canonicalHeading(title string) string {
	name := headingNumber.ReplaceAllString(title, "")
	name = strings.TrimSpace(strings.TrimRight(name, ":："))
	for _, heading := range summaryHeadings {
		if strings.EqualFold(name, heading) {
			return heading
		}
	}
	return ""
}

func parseSummarySections(text string) map[string][]string {
	sections := make(map[string][]string)
	current := ""
	found := false
	for line := range strings.SplitSeq(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if title, ok := strings.CutPrefix(trimmed, "## "); ok {
			title = strings.TrimSpace(title)
			current = canonicalHeading(title)
			if current == "" {
				sections[""] = append(sections[""], "### "+title)
			} else {
				found = true
			}
			continue
		}
		if current != "" && strings.EqualFold(strings.TrimRight(listMarker.ReplaceAllString(trimmed, ""), ".。"), "None") {
			continue
		}
		sections[current] = append(sections[current], strings.TrimRight(line, " \t\r"))
	}
	if !found {
		return nil
	}
	return sections
}

func renderSummary(sections map[string][]string) string {
	var blocks []string
	for _, heading := range summaryHeadings {
		body := strings.TrimSpace(strings.Join(sections[heading], "\n"))
		if body == "" {
			body = "- None"
		}
		blocks = append(blocks, "## "+heading+"\n"+body)
	}
	return strings.Join(blocks, "\n\n")
}

func isRetiredFactLine(line string) bool {
	if !retiredStatus.MatchString(line) {
		return false
	}
	// 分支名和路径中的 closed、done 等词不代表工作已经结束。
	prose := codeOrPath.ReplaceAllString(line, " ")
	return retiredStatus.MatchString(negatedStatus.ReplaceAllString(prose, " "))
}

func retirementEvidence(messages []llm.Message) (revoked []string, completed map[string]bool) {
	completed = make(map[string]bool)
	for _, message := range messages {
		// 旧摘要等合成消息和工具输出不构成新的撤销或完成声明。
		if message.Synthetic || (message.Role != llm.RoleUser && message.Role != llm.RoleAssistant) {
			continue
		}
		for line := range strings.SplitSeq(message.Text(), "\n") {
			if revocation.MatchString(line) {
				revoked = append(revoked, normalizeConstraint(line))
			}
			if isRetiredFactLine(line) {
				for _, handle := range identifierValues(line, argumentPattern) {
					completed[handle] = true
				}
			}
		}
	}
	return revoked, completed
}

func normalizeConstraint(text string) string {
	return strings.ToLower(strings.Join(strings.Fields(text), " "))
}

func constraintTokens(item string) []string {
	quoted := quotedCore.FindAllString(item, -1)
	if len(quoted) == 0 {
		return []string{normalizeConstraint(strings.TrimRight(item, ".。"))}
	}
	for i, token := range quoted {
		quoted[i] = normalizeConstraint(strings.Trim(token, "`\"“”「」"))
	}
	return quoted
}

func containsConstraint(text string, tokens []string) bool {
	for _, token := range tokens {
		if !strings.Contains(text, token) {
			return false
		}
	}
	return true
}

func carryListItems(current, prior []string, limit int, restore func(string) string) []string {
	for _, line := range prior {
		line = strings.TrimSpace(line)
		if !listMarker.MatchString(line) {
			continue
		}
		// L2 逐段合并后还要统一收口，已原样续传的条目也占用同一上限。
		if !slices.Contains(current, line) {
			item := restore(line)
			if item == "" {
				continue
			}
			current = append(current, item)
		}
		limit--
		if limit == 0 {
			break
		}
	}
	return current
}

func carryConstraints(current, prior []string, body string, revoked []string) []string {
	text := normalizeConstraint(body)
	return carryListItems(current, prior, MaxCarriedConstraints, func(line string) string {
		tokens := constraintTokens(listMarker.ReplaceAllString(line, ""))
		if containsConstraint(text, tokens) {
			return ""
		}
		for _, statement := range revoked {
			if containsConstraint(statement, tokens) {
				return ""
			}
		}
		text += "\n" + normalizeConstraint(line)
		return line
	})
}

func handleShape(handle string) string {
	return digitRun.ReplaceAllString(handle, "0")
}

// 仅对不含路径/协议/冒号且非 commit hash 的多段版本号或构建号启用同形更新归并，
// 避免不同 PR 编号（#12 与 #42）或端口与年份（8080 与 2026）碰撞误删。
func isUpdatableVersionHandle(handle string) bool {
	if strings.HasPrefix(handle, "#") || strings.ContainsAny(handle, "/\\:") || commitHash.MatchString(handle) {
		return false
	}
	return len(digitRun.FindAllStringIndex(handle, -1)) >= 2
}

func carryHardFacts(current, prior []string, body string, completed map[string]bool) []string {
	exact := make(map[string]bool)
	versionShapes := make(map[string]bool)
	for _, handle := range identifierValues(body, argumentPattern) {
		exact[handle] = true
		if isUpdatableVersionHandle(handle) {
			versionShapes[handleShape(handle)] = true
		}
	}
	return carryListItems(current, prior, MaxCarriedHardFacts, func(line string) string {
		if isRetiredFactLine(line) {
			return ""
		}
		handles := identifierValues(line, identifierPattern)
		var missing []string
		for _, handle := range handles {
			updated := isUpdatableVersionHandle(handle) && versionShapes[handleShape(handle)]
			if !completed[handle] && !exact[handle] && !updated {
				missing = append(missing, handle)
			}
		}
		if len(missing) == 0 {
			return ""
		}
		if len(missing) == len(handles) {
			return line
		}
		// 混合行只补缺失句柄，避免连带恢复已更新的版本或已关闭的工作项。
		return "- `" + strings.Join(missing, "`, `") + "`"
	})
}
