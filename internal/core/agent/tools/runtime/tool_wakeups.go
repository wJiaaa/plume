// tool_wakeups.go 实现顶层会话专属的 4 个唤醒/定时工具：schedule_wakeup（一次性检查）、cron_create（一次性定时/周期轮询）、cron_list 与 cron_delete。
package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/runtime/wakeups"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

const topLevelWakeupErr = "Wakeup and cron tools are only available in top-level conversations (sub-sessions and detached sidechats cannot receive scheduled deliveries)."

// --- schedule_wakeup ---

type scheduleWakeupTool struct{ deps Deps }

// ReadOnly 返回 false，登记延迟唤醒会修改会话调度表。
func (scheduleWakeupTool) ReadOnly() bool { return false }

// TopLevelOnly 返回 true，仅顶层会话允许预约延迟唤醒。
func (scheduleWakeupTool) TopLevelOnly() bool { return true }

// Meta 返回 schedule_wakeup 工具的系统提示词元信息。
func (scheduleWakeupTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: "schedule_wakeup", Kind: prompt.ToolKindWatch, Plugin: "plume.tools", Builtin: true}
}

// Definition 返回 schedule_wakeup 工具的 JSON Schema 定义。
func (scheduleWakeupTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name: "schedule_wakeup",
		Description: "Schedule a ONE-TIME DELAYED CHECK in this conversation after N seconds (60s..24h), e.g. check CI status in 10 minutes. " +
			"Distinct from cron_create (fixed-clock or recurring polling) and monitor (continuous streaming process output). " +
			"Not needed for background bash commands or sub-agents, which already report when finished. Top-level conversations only.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"delay_seconds": map[string]any{"type": "number", "description": fmt.Sprintf("Delay in seconds (%d..%d; values <60 are raised to 60).", wakeups.MinDelaySeconds, wakeups.MaxDelaySeconds)},
				"prompt":        map[string]any{"type": "string", "description": "Instructions to yourself for what to check when woken up."},
				"reason":        map[string]any{"type": "string", "description": "Required non-empty short reason shown to the user (e.g. 'waiting for CI on PR 42')."},
			},
			"required": []string{"delay_seconds", "prompt", "reason"},
		},
	}
}

// Execute 为当前会话预约一次延迟自动唤醒任务。
func (t scheduleWakeupTool) Execute(_ context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if tc == nil || !tc.IsTopLevel {
		return agent.ToolOutput{Content: topLevelWakeupErr, IsError: true, Summary: "schedule_wakeup 仅限顶层会话使用"}
	}
	var args struct {
		DelaySeconds *float64 `json:"delay_seconds"`
		Prompt       string   `json:"prompt"`
		Reason       string   `json:"reason"`
	}
	if err := json.Unmarshal(input, &args); err != nil {
		return agent.ToolOutput{Content: "schedule_wakeup 参数无效：" + err.Error(), IsError: true, Summary: locales.ToolSummaryInvalidArgs("schedule_wakeup")}
	}
	if args.DelaySeconds == nil || math.IsNaN(*args.DelaySeconds) || math.IsInf(*args.DelaySeconds, 0) {
		return agent.ToolOutput{Content: "delay_seconds is required and must be a finite number of seconds.", IsError: true, Summary: locales.ToolSummaryInvalidArgs("schedule_wakeup")}
	}
	if strings.TrimSpace(args.Reason) == "" {
		return agent.ToolOutput{Content: "reason is required and must be non-empty text.", IsError: true, Summary: locales.ToolSummaryInvalidArgs("schedule_wakeup")}
	}
	mgr := t.deps.resolveWakeups(tc)
	if mgr == nil {
		return agent.ToolOutput{Content: "唤醒调度器不可用。", IsError: true, Summary: "唤醒调度器不可用"}
	}

	delaySec := int(math.Round(*args.DelaySeconds))
	ent, clamped, err := mgr.ScheduleWakeup(tc.SessionID, tc.CallID, delaySec, args.Prompt, args.Reason)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: "安排延迟检查失败"}
	}
	clampNote := ""
	if clamped {
		clampNote = fmt.Sprintf(" (raised to the %ds minimum)", wakeups.MinDelaySeconds)
	}
	det, _ := json.Marshal(map[string]any{"kind": "wakeup", "wakeup": ent})
	msg := fmt.Sprintf(
		"Scheduled one-time delayed check %s for %s%s (reason: %s). Nothing runs until then; finish this turn normally. Cancel it with cron_delete.",
		ent.ID, formatLocalClock(ent.NextAt), clampNote, ent.Reason,
	)
	return agent.ToolOutput{
		Content: msg,
		Summary: fmt.Sprintf("已安排延迟检查：%s", ent.Reason),
		Details: det,
	}
}

// --- cron_create ---

type cronCreateTool struct{ deps Deps }

// ReadOnly 返回 false，创建定时任务会写入会话调度表。
func (cronCreateTool) ReadOnly() bool { return false }

// TopLevelOnly 返回 true，仅顶层会话允许创建定时任务。
func (cronCreateTool) TopLevelOnly() bool { return true }

// Meta 返回 cron_create 工具的系统提示词元信息。
func (cronCreateTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: "cron_create", Kind: prompt.ToolKindWatch, Plugin: "plume.tools", Builtin: true}
}

// Definition 返回 cron_create 工具的 JSON Schema 定义。
func (cronCreateTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name: "cron_create",
		Description: "Create a 5-field local-time cron schedule in this conversation: recurring=true (default) for RECURRING POLLING until settled (expires after 3 days), or recurring=false for a ONE-TIME CLOCK SCHEDULE. " +
			"Distinct from schedule_wakeup (relative one-time delay) and monitor (continuous streaming process output). " +
			"Not the app's Scheduled page (定时任务): for permanent schedules across restarts, ask the user to create it there. Top-level conversations only.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"cron":      map[string]any{"type": "string", "description": "5-field local-time cron expression (min hour dom mon dow), e.g. '*/5 * * * *' or '30 14 * * *'."},
				"prompt":    map[string]any{"type": "string", "description": "What to do each time it fires, including when to stop via cron_delete."},
				"reason":    map[string]any{"type": "string", "description": "Required non-empty short reason shown to the user (e.g. 'polling deploy rollout')."},
				"recurring": map[string]any{"type": "boolean", "description": "Default true (recurring polling); false fires once at the next matching clock time."},
			},
			"required": []string{"cron", "prompt", "reason"},
		},
	}
}

// Execute 校验 Cron 表达式并在唤醒管理器中登记一次性或周期定时任务。
func (t cronCreateTool) Execute(_ context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if tc == nil || !tc.IsTopLevel {
		return agent.ToolOutput{Content: topLevelWakeupErr, IsError: true, Summary: "cron_create 仅限顶层会话使用"}
	}
	var args struct {
		Cron      string `json:"cron"`
		Prompt    string `json:"prompt"`
		Reason    string `json:"reason"`
		Recurring *bool  `json:"recurring"`
	}
	if err := json.Unmarshal(input, &args); err != nil {
		return agent.ToolOutput{Content: "cron_create 参数无效：" + err.Error(), IsError: true, Summary: locales.ToolSummaryInvalidArgs("cron_create")}
	}
	if strings.TrimSpace(args.Cron) == "" {
		return agent.ToolOutput{Content: "cron is required: provide a 5-field local-time cron expression.", IsError: true, Summary: locales.ToolSummaryInvalidArgs("cron_create")}
	}
	if strings.TrimSpace(args.Reason) == "" {
		return agent.ToolOutput{Content: "reason is required and must be non-empty text.", IsError: true, Summary: locales.ToolSummaryInvalidArgs("cron_create")}
	}
	mgr := t.deps.resolveWakeups(tc)
	if mgr == nil {
		return agent.ToolOutput{Content: "唤醒调度器不可用。", IsError: true, Summary: "唤醒调度器不可用"}
	}

	recurring := true
	if args.Recurring != nil {
		recurring = *args.Recurring
	}
	ent, err := mgr.CreateCron(tc.SessionID, tc.CallID, args.Cron, args.Prompt, args.Reason, recurring)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: "创建定时任务失败"}
	}

	freqEN := formatCronFrequency(ent.CronExpr, false)
	freqZH := formatCronFrequency(ent.CronExpr, true)
	kindLabel := "recurring poll"
	tail := fmt.Sprintf("Repeats (%s) until %s when it expires; overlapping firings are skipped.", freqEN, formatLocalClock(ent.ExpiresAt))
	summaryPrefix := "已创建周期轮询"
	if !ent.Recurring {
		kindLabel = "one-time schedule"
		tail = fmt.Sprintf("Fires once (%s), then is deleted automatically.", freqEN)
		summaryPrefix = "已创建定时触发"
	}
	det, _ := json.Marshal(map[string]any{
		"kind":      "wakeup",
		"wakeup":    ent,
		"frequency": freqEN,
	})
	msg := fmt.Sprintf(
		"Created %s %s (%s). Next firing: %s. %s Nothing runs until then; finish this turn normally. Cancel it with cron_delete.",
		kindLabel, ent.ID, freqEN, formatLocalClock(ent.NextAt), tail,
	)
	return agent.ToolOutput{
		Content: msg,
		Summary: fmt.Sprintf("%s（%s）：%s", summaryPrefix, freqZH, ent.Reason),
		Details: det,
	}
}

// --- cron_list ---

type cronListTool struct{ deps Deps }

// ReadOnly 返回 true，列举定时任务列表为只读查询。
func (cronListTool) ReadOnly() bool { return true }

// TopLevelOnly 返回 true，仅顶层会话可查阅会话级定时任务列表。
func (cronListTool) TopLevelOnly() bool { return true }

// Meta 返回 cron_list 工具的系统提示词元信息。
func (cronListTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: "cron_list", Kind: prompt.ToolKindWatch, Plugin: "plume.tools", Builtin: true}
}

// Definition 返回 cron_list 工具的 JSON Schema 定义。
func (cronListTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "cron_list",
		Description: "List this conversation's pending one-time checks, one-time schedules, and recurring cron polls with IDs, human-readable frequencies, and next firing times. Top-level conversations only.",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
	}
}

// Execute 返回当前会话下全部活跃的唤醒与定时任务清单。
func (t cronListTool) Execute(_ context.Context, tc *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
	if tc == nil || !tc.IsTopLevel {
		return agent.ToolOutput{Content: topLevelWakeupErr, IsError: true, Summary: "cron_list 仅限顶层会话使用"}
	}
	mgr := t.deps.resolveWakeups(tc)
	if mgr == nil {
		return agent.ToolOutput{Content: "唤醒调度器不可用。", IsError: true, Summary: "唤醒调度器不可用"}
	}
	list := mgr.List(tc.SessionID)
	det, _ := json.Marshal(map[string]any{"kind": "wakeups", "wakeups": list})
	if len(list) == 0 {
		return agent.ToolOutput{
			Content: "No pending wakeups or cron jobs in this conversation.",
			Summary: "暂无待触发定时项",
			Details: det,
		}
	}
	lines := make([]string, 0, len(list))
	for _, ent := range list {
		lines = append(lines, formatWakeupLine(ent))
	}
	return agent.ToolOutput{
		Content: strings.Join(lines, "\n"),
		Summary: fmt.Sprintf("待触发定时项（%d 条）", len(list)),
		Details: det,
	}
}

// --- cron_delete ---

type cronDeleteTool struct{ deps Deps }

// ReadOnly 返回 false，删除定时任务会变更调度状态。
func (cronDeleteTool) ReadOnly() bool { return false }

// TopLevelOnly 返回 true，仅顶层会话可取消定时任务。
func (cronDeleteTool) TopLevelOnly() bool { return true }

// Meta 返回 cron_delete 工具的系统提示词元信息。
func (cronDeleteTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: "cron_delete", Kind: prompt.ToolKindWatch, Plugin: "plume.tools", Builtin: true}
}

// Definition 返回 cron_delete 工具的 JSON Schema 定义。
func (cronDeleteTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "cron_delete",
		Description: "Cancel a pending wakeup or cron job in this conversation by its ID. Top-level conversations only.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id": map[string]any{"type": "string", "description": "Pending wakeup or cron ID (e.g. 'wake-1' or 'cron-2')."},
			},
			"required": []string{"id"},
		},
	}
}

// Execute 按任务 ID 取消当前会话下的指定定时或唤醒任务。
func (t cronDeleteTool) Execute(_ context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if tc == nil || !tc.IsTopLevel {
		return agent.ToolOutput{Content: topLevelWakeupErr, IsError: true, Summary: "cron_delete 仅限顶层会话使用"}
	}
	var args struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(input, &args); err != nil || strings.TrimSpace(args.ID) == "" {
		return agent.ToolOutput{Content: "id is required.", IsError: true, Summary: locales.ToolSummaryInvalidArgs("cron_delete")}
	}
	mgr := t.deps.resolveWakeups(tc)
	if mgr == nil {
		return agent.ToolOutput{Content: "唤醒调度器不可用。", IsError: true, Summary: "唤醒调度器不可用"}
	}
	id := strings.TrimSpace(args.ID)
	removed, ok := mgr.Delete(tc.SessionID, id)
	if !ok {
		return agent.ToolOutput{
			Content: fmt.Sprintf("No pending wakeup or cron job %q in this conversation; it may have fired already. Use cron_list to inspect pending items.", id),
			IsError: true,
			Summary: fmt.Sprintf("未找到定时项 %s", id),
		}
	}
	det, _ := json.Marshal(map[string]any{"kind": "wakeup", "wakeup": removed, "cancelled": true})
	return agent.ToolOutput{
		Content: fmt.Sprintf("Cancelled %s (%s).", removed.ID, removed.Reason),
		Summary: fmt.Sprintf("已取消 %s", removed.ID),
		Details: det,
	}
}

func formatCronFrequency(cronExpr string, zh bool) string {
	if human := wakeups.DescribeCron(cronExpr, zh); human != "" {
		return fmt.Sprintf("%s (%s)", human, cronExpr)
	}
	return cronExpr
}

func formatWakeupLine(ent wakeups.Entry) string {
	var kindText string
	switch ent.Kind {
	case wakeups.KindWakeup:
		kindText = "one-time check"
	case wakeups.KindCronOnce:
		kindText = "one-time schedule: " + formatCronFrequency(ent.CronExpr, false)
	default:
		kindText = "recurring poll: " + formatCronFrequency(ent.CronExpr, false)
	}
	expiry := ""
	if !ent.ExpiresAt.IsZero() && ent.Recurring {
		expiry = ", expires " + formatLocalClock(ent.ExpiresAt)
	}
	return fmt.Sprintf("%s: [%s] next %s%s — %s", ent.ID, kindText, formatLocalClock(ent.NextAt), expiry, ent.Reason)
}

func formatLocalClock(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	lt := t.Local()
	_, offsetSec := lt.Zone()
	sign := "+"
	if offsetSec < 0 {
		sign = "-"
		offsetSec = -offsetSec
	}
	h := offsetSec / 3600
	m := (offsetSec % 3600) / 60
	return fmt.Sprintf("%s (UTC%s%02d:%02d)", lt.Format("2006-01-02 15:04"), sign, h, m)
}
