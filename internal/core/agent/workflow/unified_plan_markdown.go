// unified_plan_markdown.go 提供结构化计划渲染 Markdown 与 submit_plan 入参规范化纯函数。
package workflow

import (
	"fmt"
	"strings"
	"time"
)

// RenderMarkdown 将结构化 UnifiedPlan 渲染为可读 Markdown（用于落盘、压缩头与面板原文展示）。
func (p *UnifiedPlan) RenderMarkdown() string {
	if p == nil {
		return ""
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

// NormalizePlanInput 校验并规范化 submit_plan 结构化入参，统一要求提供非空 goal 与至少一条有效步骤。
func NormalizePlanInput(in PlanInput, sessionID, callID string) (PlanInput, *UnifiedPlan, error) {
	norm := PlanInput{
		PlanID: strings.TrimSpace(in.PlanID),
		Title:  strings.TrimSpace(in.Title),
		Goal:   strings.TrimSpace(in.Goal),
	}
	steps := NormalizePlanSteps(in.Steps, true)
	if norm.Goal == "" || len(steps) == 0 {
		return norm, nil, fmt.Errorf("submit_plan requires non-empty goal and steps")
	}
	if norm.Title == "" {
		norm.Title = trimSingleLine(norm.Goal, 80)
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
		PlanID:    planID,
		SessionID: strings.TrimSpace(sessionID),
		Title:     norm.Title,
		Goal:      norm.Goal,
		Phase:     PhaseDraft,
		Steps:     steps,
		CreatedAt: nowMs,
		UpdatedAt: nowMs,
	}
	norm.PlanID = planID
	norm.Steps = ClonePlanSteps(steps)
	return norm, up, nil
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

func collectPlanFiles(steps []PlanStep) []string {
	var raw []string
	for _, st := range steps {
		raw = append(raw, st.Files...)
	}
	return cleanStringSlice(raw, true)
}
