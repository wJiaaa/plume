// plan.go 实现祖先只读继承、计划落盘、新会话交接与压缩摘要 <approved-plan> 保留。
package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/resources"
	"plume/internal/infra/storage/atomicfile"
)

// PlanInput 是 submit_plan 工具的结构化入参，统一要求提供 goal 与 steps（可选附带 planId 与简洁 title）。
type PlanInput struct {
	PlanID string     `json:"planId,omitempty"`
	Title  string     `json:"title,omitempty"`
	Goal   string     `json:"goal"`
	Steps  []PlanStep `json:"steps"`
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
	Notes        string            `json:"notes,omitempty"`
	Feedback     string            `json:"feedback,omitempty"`
	Handoff      bool              `json:"handoff,omitempty"`
	HandoffModel string            `json:"handoffModel,omitempty"`
}

// ApprovedPlanEntry 表示会话历史上已批准落盘的一份计划（供右侧计划面板切换与环境卡片 output 分区展示）。
type ApprovedPlanEntry struct {
	ToolCallID string    `json:"toolCallId"`
	Title      string    `json:"title"`
	Plan       string    `json:"plan"`
	File       string    `json:"file"`
	Notes      string    `json:"notes,omitempty"`
	ApprovedAt time.Time `json:"approvedAt"`
	Handoff    bool      `json:"handoff,omitempty"`
	Model      string    `json:"model,omitempty"`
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

// EffectiveReadOnly 计算会话是否处于有效只读态：自身开启计划模式，
// 或仅当为真子会话（IsChild()）时沿 ParentID() 继承父会话的计划只读锁（防环；顶层 SpawnedFrom 与普通 ForkedFrom 会话均拥有独立计划态）。
func EffectiveReadOnly(ctx context.Context, store *session.Store, sessionID string, selfPlanMode bool) bool {
	return EffectiveReadOnlyWithLookup(ctx, store, sessionID, selfPlanMode, nil)
}

// EffectiveReadOnlyWithLookup 与 EffectiveReadOnly 同口径计算计划继承只读态，
// 当提供 livePlanMode 时优先读取进程内已生效的最新计划开关（消除 UI 切档与异步落库间的时间窗），未命中时回落 SQLite 持久化记录。
func EffectiveReadOnlyWithLookup(
	ctx context.Context,
	store *session.Store,
	sessionID string,
	selfPlanMode bool,
	livePlanMode func(sessionID string) (on bool, known bool),
) bool {
	if selfPlanMode {
		return true
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" || (store == nil && livePlanMode == nil) {
		return false
	}
	visited := map[string]bool{sid: true}
	cur := sid
	for depth := 0; depth < 16; depth++ {
		liveKnown := false
		if livePlanMode != nil {
			if on, known := livePlanMode(cur); known {
				if on {
					return true
				}
				liveKnown = true
			}
		}
		if !liveKnown && store != nil {
			rec, err := store.ContextStrict(ctx, cur)
			if err != nil {
				// 存储读取或 context 解码出错时按 fail-closed 维持只读，避免静默丢失 PlanMode 写保护。
				return true
			}
			if rec.PlanMode {
				return true
			}
		}
		if store == nil {
			return false
		}
		sum, err := store.Get(ctx, cur)
		if err != nil {
			if errors.Is(err, session.ErrSessionNotFound) {
				return false
			}
			// 无法核验会话父子血缘时按 fail-closed 维持只读，避免子会话丢失父级计划只读继承。
			return true
		}
		if !sum.IsChild() {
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

	if err := atomicfile.WritePrivate(target, []byte(b.String())); err != nil {
		return "", err
	}
	return target, nil
}

// EscapePlanAndCompactionTags 复用全仓单一边界编码器，在计划块与压缩头渲染边界最小转义全部宿主保留标签
// （抗大小写与零宽/双向控制字符混淆），同时原样保留原文中的零宽字符与普通代码。
func EscapePlanAndCompactionTags(raw string) string {
	return resources.EscapeBoundaryText(raw)
}

func neutralizeApprovedPlanTags(s string) string {
	return EscapePlanAndCompactionTags(s)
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

// PlanHandoffDeliveryKind 是新会话计划交接消息在持久化记录上的受信任结构化投递类型。
const PlanHandoffDeliveryKind = "plan_handoff"

// NewPlanHandoffDeliveryMeta 为「在新会话中执行」的首条交接记录构造不可伪造的结构化投递元数据。
func NewPlanHandoffDeliveryMeta(det PlanDetails) *session.RecordDeliveryMeta {
	det.Status = "approved"
	raw, err := json.Marshal(det)
	if err != nil {
		return nil
	}
	return &session.RecordDeliveryMeta{
		Kind:    PlanHandoffDeliveryKind,
		Status:  "approved",
		Summary: strings.TrimSpace(det.Title),
		Details: raw,
	}
}

// ParseApprovedPlanMetadata 仅从宿主持久化的结构化 PlanDetails JSON 中解码已批准计划，绝不扫描自由文本标签。
func ParseApprovedPlanMetadata(raw json.RawMessage) (PlanDetails, bool) {
	if len(raw) == 0 {
		return PlanDetails{}, false
	}
	var det PlanDetails
	if err := json.Unmarshal(raw, &det); err != nil {
		return PlanDetails{}, false
	}
	if det.Status != "approved" || strings.TrimSpace(det.Plan) == "" {
		return PlanDetails{}, false
	}
	return det, true
}

func extractApprovedPlanFromMessage(m llm.Message) (PlanDetails, bool) {
	for j := len(m.Content) - 1; j >= 0; j-- {
		p := m.Content[j]
		if p.Type == "tool_result" && p.Name == "submit_plan" && !p.IsError && len(p.Details) > 0 {
			if det, ok := ParseApprovedPlanMetadata(p.Details); ok {
				return det, true
			}
		}
	}
	return PlanDetails{}, false
}

// ExtractLastApprovedPlan 仅从结构化 submit_plan 工具结果提取最后一份已批准计划，
// 绝不从普通用户消息或压缩摘要正文嗅探 <approved-plan> 文本。
func ExtractLastApprovedPlan(retired []llm.Message) (PlanDetails, bool) {
	for i := len(retired) - 1; i >= 0; i-- {
		if det, ok := extractApprovedPlanFromMessage(retired[i]); ok {
			return det, true
		}
	}
	return PlanDetails{}, false
}

// ExtractLastApprovedPlanFromRecords 从带结构化投递元数据的持久化记录列表中提取最后一份已批准计划
// （覆盖 submit_plan 工具结果与带 PlanHandoffDeliveryKind 元数据的计划交接首条记录）。
func ExtractLastApprovedPlanFromRecords(recs []session.Record) (PlanDetails, bool) {
	for i := len(recs) - 1; i >= 0; i-- {
		rec := recs[i]
		if det, ok := extractApprovedPlanFromMessage(rec.Message); ok {
			return det, true
		}
		if rec.Delivery != nil && strings.EqualFold(strings.TrimSpace(rec.Delivery.Kind), PlanHandoffDeliveryKind) {
			if det, ok := ParseApprovedPlanMetadata(rec.Delivery.Details); ok {
				return det, true
			}
		}
	}
	return PlanDetails{}, false
}

// HasTailApprovedPlan 检查保留尾部是否已含结构化 submit_plan 已批准工具结果，绝不从用户正文嗅探标签。
func HasTailApprovedPlan(tail []llm.Message) bool {
	for i := len(tail) - 1; i >= 0; i-- {
		if tail[i].Synthetic {
			continue
		}
		if _, ok := extractApprovedPlanFromMessage(tail[i]); ok {
			return true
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
