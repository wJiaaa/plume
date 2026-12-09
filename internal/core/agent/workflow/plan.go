// plan.go 实现只读计划模式提示词、祖先只读继承、计划落盘、新会话交接与压缩摘要 <approved-plan> 保留。
package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"plume/internal/core/llm"
	"plume/internal/core/session"
)

// PlanInput 是 submit_plan 工具的入参，优先支持结构化 goal+steps，同时向后兼容旧 title+plan。
type PlanInput struct {
	PlanID string     `json:"planId,omitempty"`
	Title  string     `json:"title,omitempty"`
	Goal   string     `json:"goal,omitempty"`
	Plan   string     `json:"plan,omitempty"`
	Steps  []PlanStep `json:"steps,omitempty"`
}

// PlanReply 表示用户在计划审批卡上的决策结果（支持批准锁定、Keep planning AI Review、修订与拒绝）。
type PlanReply struct {
	Accept       bool               `json:"accept"`
	Action       PlanDecisionAction `json:"action,omitempty"`
	EnableAuto   bool               `json:"enableAuto,omitempty"`
	Handoff      bool               `json:"handoff,omitempty"`
	HandoffModel string             `json:"handoffModel,omitempty"`
	Note         string             `json:"note,omitempty"`
	Feedback     string             `json:"feedback,omitempty"`
	Declined     bool               `json:"declined,omitempty"`
	Expired      bool               `json:"expired,omitempty"`
	RevisedPlan  *UnifiedPlan       `json:"revisedPlan,omitempty"`
	RevisionDiff *PlanRevisionDiff  `json:"revisionDiff,omitempty"`
}

// ResolvedAction 统一解析新版 Action 与旧版 Accept/Declined 布尔字段。
func (r PlanReply) ResolvedAction() PlanDecisionAction {
	if r.Declined {
		return PlanDecisionDecline
	}
	switch PlanDecisionAction(strings.ToLower(strings.TrimSpace(string(r.Action)))) {
	case PlanDecisionApprove:
		return PlanDecisionApprove
	case PlanDecisionKeepPlanning:
		return PlanDecisionKeepPlanning
	case PlanDecisionRevise:
		return PlanDecisionRevise
	case PlanDecisionDecline:
		return PlanDecisionDecline
	}
	if r.Accept {
		return PlanDecisionApprove
	}
	return PlanDecisionRevise
}

// PlanDetails 序列化落入 submit_plan 的 tool_result.details，供刷新/压缩/环境卡片/计划面板恢复。
type PlanDetails struct {
	PlanID       string            `json:"planId,omitempty"`
	Title        string            `json:"title"`
	Goal         string            `json:"goal,omitempty"`
	Plan         string            `json:"plan"`
	File         string            `json:"file"`
	Status       string            `json:"status"` // "approved" | "keep_planning" | "revise" | "declined" | "expired"
	Phase        PlanPhase         `json:"phase,omitempty"`
	Steps        []PlanStep        `json:"steps,omitempty"`
	RevisionDiff *PlanRevisionDiff `json:"revisionDiff,omitempty"`
	Report       *PlanReport       `json:"report,omitempty"`
	Notes        string            `json:"notes,omitempty"`
	Feedback     string            `json:"feedback,omitempty"`
	Handoff      bool              `json:"handoff,omitempty"`
	HandoffModel string            `json:"handoffModel,omitempty"`
}

// PlanHandoffRequest 描述用户选择「在新会话中执行」时宿主需要创建并启动的新会话参数。
type PlanHandoffRequest struct {
	SourceSessionID string
	ToolCallID      string
	Title           string
	Plan            string
	File            string
	Notes           string
	ModelID         string
	Prompt          string
}

// PlanSessionLauncher 由宿主实现：按计划内容新建独立会话并投递交接提示词；失败时绝不在原会话续跑。
type PlanSessionLauncher func(ctx context.Context, req PlanHandoffRequest) (newSessionID string, err error)

// PlanSectionPrompt 返回计划模式专属系统提示词段（4 阶段工作流 + 结构化 goal/steps 协议与 Keep planning 复核规范）。
func PlanSectionPrompt(plansDir string) string {
	dirLine := ""
	if strings.TrimSpace(plansDir) != "" {
		dir := strings.ReplaceAll(filepath.ToSlash(strings.TrimSpace(plansDir)), "\\", "/")
		dirLine = fmt.Sprintf("\nSubmitted plans are saved under `%s`.", dir)
	}
	return `Plan Mode (Read-Only):
You are currently in Plan Mode. Creating or modifying files is blocked, and commands are restricted to read-only inspection.

Follow this 4-phase workflow:
1. Explore: Inspect the codebase with read-only tools (` + "`read`, `ls`, `glob`, `grep`" + `, read-only ` + "`bash`" + `) to gather verified facts.
2. Clarify: If key requirements or trade-offs are ambiguous, call ` + "`ask_user`" + ` with concrete options before finalizing.
3. Draft: Synthesize a structured, implementation-ready plan with:
   - ` + "`goal`" + `: one crisp sentence summarizing the objective.
   - ` + "`steps`" + `: an ordered array of concrete steps, each with:
     * ` + "`id`" + `: short stable identifier (e.g. ` + "`step-1`" + `, ` + "`step-2`" + `).
     * ` + "`title`" + `: concise action title shown in the inline plan card.
     * ` + "`detail_markdown`" + `: thorough Markdown design details, edge cases, risks, and acceptance checks for the step detail pane.
     * ` + "`files`" + `: expected workspace file paths touched by this step.
   - Optional ` + "`plan`" + ` Markdown summary (if omitted, Plume renders it automatically from ` + "`goal`" + ` and ` + "`steps`" + `).
4. Submit & Iterate: Call ` + "`submit_plan`" + ` with ` + "`goal`" + ` and ` + "`steps`" + ` (plus concise ` + "`title`" + `), then wait for the user's decision. Do not ask for approval in plain text without calling ` + "`submit_plan`" + `.
   - On a ` + "`Keep planning`" + ` review turn, inspect the user's step edits, reorders, deletions, and node-level comments; preserve user edits and existing step IDs, mark any newly proposed steps with ` + "`suggested: true`" + `, and call ` + "`submit_plan`" + ` again.
   - Once approved, Plan Mode turns off and the locked steps become your active execution plan: follow them in order, update progress via ` + "`todo_write`" + ` using the exact locked step IDs, and provide a concise ` + "`report`" + ` summary upon completion.` + dirLine
}

// EffectiveReadOnly 计算会话是否处于有效只读态：自身开启计划模式，
// 或仅当为真子会话（IsChild()）时沿 ParentID() 继承父会话的计划只读锁（防环；顶层 SpawnedFrom 与普通 ForkedFrom 会话均拥有独立计划态）。
func EffectiveReadOnly(ctx context.Context, store *session.Store, sessionID string, selfPlanMode bool) bool {
	if selfPlanMode {
		return true
	}
	if store == nil || strings.TrimSpace(sessionID) == "" {
		return false
	}
	visited := map[string]bool{sessionID: true}
	cur := sessionID
	for depth := 0; depth < 16; depth++ {
		rec, err := store.Context(ctx, cur)
		if err == nil && rec.PlanMode {
			return true
		}
		sum, err := store.Get(ctx, cur)
		if err != nil || !sum.IsChild() {
			return false
		}
		parent := strings.TrimSpace(sum.ParentID())
		if parent == "" || visited[parent] {
			return false
		}
		visited[parent] = true
		cur = parent
	}
	return false
}

// WritePlanFile 将计划正文原子落盘至 <scratchDir>/plans/plan-YYYYMMDD-HHMMSS.md（同秒防重名 + 唯一临时文件 Sync 替换）；
// 若传入已有文件路径（如带 notes 批准重写同文件），则原子重写该同一文件并附注用户批准说明。
func WritePlanFile(scratchDir, existingFile, title, planBody, notes string, now time.Time) (string, error) {
	target := strings.TrimSpace(existingFile)
	if target == "" {
		if strings.TrimSpace(scratchDir) == "" {
			return "", fmt.Errorf("scratch directory unavailable for plan file")
		}
		plansDir := filepath.Join(scratchDir, "plans")
		if err := os.MkdirAll(plansDir, 0o700); err != nil {
			return "", err
		}
		if now.IsZero() {
			now = time.Now()
		}
		stem := fmt.Sprintf("plan-%s", now.Format("20060102-150405"))
		target = filepath.Join(plansDir, stem+".md")
		for seq := 2; seq <= 999; seq++ {
			if _, err := os.Stat(target); os.IsNotExist(err) {
				break
			}
			target = filepath.Join(plansDir, fmt.Sprintf("%s-%d.md", stem, seq))
		}
	} else {
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return "", err
		}
	}

	var b strings.Builder
	if t := strings.TrimSpace(title); t != "" && !strings.HasPrefix(strings.TrimSpace(planBody), "# ") {
		b.WriteString("# ")
		b.WriteString(t)
		b.WriteString("\n\n")
	}
	b.WriteString(strings.TrimSpace(planBody))
	b.WriteString("\n")
	if n := strings.TrimSpace(notes); n != "" {
		b.WriteString("\n## Approval Notes\n\n")
		b.WriteString(n)
		b.WriteString("\n")
	}

	tmp, err := os.CreateTemp(filepath.Dir(target), ".plan-*.tmp")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if _, err := tmp.WriteString(b.String()); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return target, nil
}

func neutralizeApprovedPlanTags(s string) string {
	s = strings.ReplaceAll(s, "</approved-plan>", "&lt;/approved-plan&gt;")
	return strings.ReplaceAll(s, "<approved-plan>", "&lt;approved-plan&gt;")
}

// BuildHandoffPrompt 构造「在新会话中执行」的首条交接提示词（对正文中性化 <approved-plan> 防压缩回读截断）。
func BuildHandoffPrompt(title, planBody, planFile, notes string) string {
	var b strings.Builder
	b.WriteString("Execute the following approved implementation plan.\n")
	if strings.TrimSpace(title) != "" {
		b.WriteString("\nTitle: " + neutralizeApprovedPlanTags(strings.TrimSpace(title)) + "\n")
	}
	if strings.TrimSpace(planFile) != "" {
		b.WriteString("Plan file: `" + filepath.ToSlash(planFile) + "`\n")
	}
	b.WriteString("\n<approved-plan>\n")
	b.WriteString(neutralizeApprovedPlanTags(strings.TrimSpace(planBody)))
	b.WriteString("\n</approved-plan>\n")
	if n := strings.TrimSpace(notes); n != "" {
		b.WriteString("\nAdditional user notes:\n")
		b.WriteString(neutralizeApprovedPlanTags(n))
		b.WriteString("\n")
	}
	b.WriteString("\nProceed step by step, verify your changes, and report the outcome.")
	return b.String()
}

// ShouldNudgeSubmitPlan 判断计划模式顶层会话中，助手探索过代码却未提交计划也未向用户提问时是否需要提醒一次。
func ShouldNudgeSubmitPlan(readOnly, isTopLevel, exploredCode, calledSubmitPlan, calledAskUser, alreadyNudged bool) bool {
	return readOnly && isTopLevel && exploredCode && !calledSubmitPlan && !calledAskUser && !alreadyNudged
}

// PlanNudgeNote 是提醒模型在计划模式下显式调用 submit_plan 的合成消息。
const PlanNudgeNote = "You are in Plan Mode and inspected the codebase without calling `submit_plan` or `ask_user`. Call `submit_plan` with your structured plan so the user can review and approve it (or call `ask_user` if clarification is still required)."

// ExtractLastApprovedPlan 从即将被上下文压缩折叠的消息段中提取最后一份已批准计划（含新会话交接首条用户消息中的 <approved-plan>）。
func ExtractLastApprovedPlan(retired []llm.Message) (PlanDetails, bool) {
	for i := len(retired) - 1; i >= 0; i-- {
		m := retired[i]
		for j := len(m.Content) - 1; j >= 0; j-- {
			p := m.Content[j]
			if p.Type == "tool_result" && p.Name == "submit_plan" && !p.IsError && len(p.Details) > 0 {
				var det PlanDetails
				if json.Unmarshal(p.Details, &det) == nil && det.Status == "approved" && strings.TrimSpace(det.Plan) != "" {
					return det, true
				}
			}
		}
		if m.Synthetic || m.Role == llm.RoleUser {
			if det, ok := ParseApprovedPlanBlock(m.Text()); ok {
				return det, true
			}
		}
	}
	return PlanDetails{}, false
}

// HasTailApprovedPlan 检查保留尾部（非 Synthetic 消息）是否已含更新的已批准计划，避免压缩头重复塞入旧计划。
func HasTailApprovedPlan(tail []llm.Message) bool {
	for i := len(tail) - 1; i >= 0; i-- {
		m := tail[i]
		if m.Synthetic {
			continue
		}
		for _, p := range m.Content {
			if p.Type == "tool_result" && p.Name == "submit_plan" && !p.IsError && len(p.Details) > 0 {
				var det PlanDetails
				if json.Unmarshal(p.Details, &det) == nil && det.Status == "approved" && strings.TrimSpace(det.Plan) != "" {
					return true
				}
			}
		}
		if m.Role == llm.RoleUser {
			if _, ok := ParseApprovedPlanBlock(m.Text()); ok {
				return true
			}
		}
	}
	return false
}

// FormatApprovedPlanBlock 将被折叠的最后一份已批准计划编码进压缩头 <approved-plan> 块。
func FormatApprovedPlanBlock(det PlanDetails) string {
	if strings.TrimSpace(det.Plan) == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString("<approved-plan>\n")
	if det.Title != "" {
		b.WriteString("Title: " + neutralizeApprovedPlanTags(det.Title) + "\n")
	}
	if det.File != "" {
		b.WriteString("File: " + filepath.ToSlash(det.File) + "\n")
	}
	b.WriteString("\n")
	b.WriteString(neutralizeApprovedPlanTags(strings.TrimSpace(det.Plan)))
	if det.Notes != "" {
		b.WriteString("\n\nNotes:\n" + neutralizeApprovedPlanTags(strings.TrimSpace(det.Notes)))
	}
	b.WriteString("\n</approved-plan>")
	return b.String()
}

// ParseApprovedPlanBlock 从既有压缩头或交接首条消息恢复 <approved-plan> 块（用 LastIndex 防正文内嵌同名标签截断）。
func ParseApprovedPlanBlock(text string) (PlanDetails, bool) {
	end := strings.LastIndex(text, "</approved-plan>")
	if end < 0 {
		return PlanDetails{}, false
	}
	start := strings.LastIndex(text[:end], "<approved-plan>")
	if start < 0 {
		return PlanDetails{}, false
	}
	body := strings.TrimSpace(text[start+len("<approved-plan>") : end])
	if body == "" {
		return PlanDetails{}, false
	}
	return PlanDetails{Status: "approved", Plan: body}, true
}
