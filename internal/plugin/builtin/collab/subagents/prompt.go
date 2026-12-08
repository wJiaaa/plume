// prompt.go 实现 agent.SessionPromptHook（父会话启用角色名单与在途提醒、子会话角色身份与检查点工作提示）、
// 按角色会话级工具过滤（剔除 task/stop_subagent，必留 todo_write 与按需 yield）及父会话 AwaitWatch 防空转钩子。
package subagents

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	"plume/internal/core/agent"
	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
)

var (
	readOnlyBlockedTools = map[string]bool{
		"write":          true,
		"write_file":     true,
		"edit":           true,
		"edit_file":      true,
		"multi_edit":     true,
		"apply_patch":    true,
		"delete_file":    true,
		"move_file":      true,
		"create_file":    true,
		"bash":           true,
		"run_command":    true,
		"exec":           true,
		"shell":          true,
		"notebook_edit":  true,
		"terminal_write": true,
	}
	readOnlyAllowedNames = map[string]bool{
		"read":            true,
		"read_file":       true,
		"ls":              true,
		"list":            true,
		"list_dir":        true,
		"glob":            true,
		"find":            true,
		"find_files":      true,
		"grep":            true,
		"search":          true,
		"lsp":             true,
		"read_resource":   true,
		"todo_write":      true,
		"web_search":      true,
		"web_fetch":       true,
		"list_sessions":   true,
		"read_session":    true,
		"read_main_chat":  true,
		"diagnostics":     true,
		"symbols":         true,
		"git_status":      true,
		"git_diff":        true,
		"git_log":         true,
		"search_web":      true,
		"search_codebase": true,
	}
)

// PromptHook 实现 agent.SessionPromptHook，为父会话与子会话按需生成静态和动态系统提示词段。
type PromptHook struct {
	reg *Registry
}

var _ agent.SessionPromptHook = (*PromptHook)(nil)

// StepBudgetForSession 返回指定子会话当前段落的步数上限（供 Agent.SendTurn 执行 60 步检查点与 2 步讨交接）。
func (r *Registry) StepBudgetForSession(sessionID string) int {
	if r == nil || strings.TrimSpace(sessionID) == "" {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if run := r.runBySession[strings.TrimSpace(sessionID)]; run != nil && !run.cancelled && run.stepBudget > 0 {
		return run.stepBudget
	}
	return 0
}

// IsSessionReadOnly 判断目标会话是否绑定了只读子智能体角色，供外部引擎和宿主安全门控复用。
func (r *Registry) IsSessionReadOnly(sessionID string) bool {
	if r == nil {
		return false
	}
	role, _, isSub := r.lookupRoleForSession(strings.TrimSpace(sessionID))
	return isSub && role.ReadOnly
}

// NewPromptHook 构造绑定指定调度器的会话提示词钩子。
func NewPromptHook(reg *Registry) *PromptHook {
	return &PromptHook{reg: reg}
}

// AgentHook 返回注册到 agent.Registry 的完整 Hook（挂载 SessionPromptHook 与父会话 AwaitWatch 提醒）。
func (r *Registry) AgentHook() agent.Hook {
	var watchMu sync.Mutex
	watches := map[string]*guard.AwaitWatch{}
	watchFor := func(sessionID string) *guard.AwaitWatch {
		watchMu.Lock()
		defer watchMu.Unlock()
		w := watches[sessionID]
		if w == nil {
			w = guard.NewAwaitWatch()
			watches[sessionID] = w
		}
		return w
	}

	return agent.Hook{
		Name:            PluginID,
		PromptHook:      NewPromptHook(r),
		SessionMaxSteps: r.StepBudgetForSession,
		SessionReadOnly: r.IsSessionReadOnly,
		AfterTool: func(_ context.Context, tc *agent.ToolContext, call llm.Content, out agent.ToolOutput) agent.ToolOutput {
			if tc == nil || !tc.IsTopLevel || tc.SessionID == "" {
				return out
			}
			// 仅在父会话存在在途子任务且连续只读轮询达 4 步时附加防空转提示。
			w := watchFor(tc.SessionID)
			isRO := readOnlyAllowedNames[strings.ToLower(strings.TrimSpace(call.Name))]
			if nudge := w.Observe(tc.SessionID, isRO, r); nudge != "" {
				if strings.TrimSpace(out.Content) != "" {
					out.Content += "\n\n" + nudge
				} else {
					out.Content = nudge
				}
			}
			return out
		},
	}
}

// StaticPromptSections 为父会话注入启用的子智能体角色名单，为子会话替换角色身份并附加检查点工作提示。
func (h *PromptHook) StaticPromptSections(pctx agent.PromptHookContext) []prompt.Section {
	if h == nil || h.reg == nil {
		return nil
	}
	if role, _, ok := h.resolveChildRole(pctx); ok {
		return h.childStaticSections(role)
	}
	if pctx.IsChild {
		return nil
	}
	return h.parentStaticSections(pctx.CWD)
}

// DynamicPromptSections 为父会话注入在途子任务防抢答提醒，为进入讨交接阶段的子会话注入 HANDOFF_SCHEMA 提示。
func (h *PromptHook) DynamicPromptSections(pctx agent.PromptHookContext) []prompt.Section {
	if h == nil || h.reg == nil || strings.TrimSpace(pctx.SessionID) == "" {
		return nil
	}
	if role, salvage, ok := h.resolveChildRole(pctx); ok {
		if !salvage {
			return nil
		}
		schema := string(HandoffSchemaJSON)
		if role.HasOutputSchema() {
			schema = string(role.OutputSchema)
		}
		return []prompt.Section{{
			ID: "subagents:salvage",
			Text: fmt.Sprintf(
				"Checkpoint salvage phase active (%d final steps remaining). Stop new work immediately and call `yield` with a valid JSON payload matching:\n```json\n%s\n```",
				guard.SalvageSteps, schema,
			),
		}}
	}
	if pctx.IsChild {
		return nil
	}
	count, summary := h.reg.PendingSummary(pctx.SessionID)
	if count <= 0 {
		return nil
	}
	return []prompt.Section{{
		ID: "subagents:inflight",
		Text: fmt.Sprintf(
			"In-flight subagents (%d active: %s): results will arrive automatically in `<subagent_result>`. Do not fabricate their findings or rush a final conclusion while they are still running.",
			count, summary,
		),
	}}
}

// ApplySections 将会话提示词钩子的静态与动态段合入基础段落列表，并在子会话场景下原位替换 `identity` 身份段。
func (h *PromptHook) ApplySections(base []prompt.Section, pctx agent.PromptHookContext) []prompt.Section {
	out := slices.Clone(base)
	statics := h.StaticPromptSections(pctx)
	for _, sec := range statics {
		if sec.ID == "identity" {
			replaced := false
			for i := range out {
				if out[i].ID == "identity" {
					out[i] = sec
					replaced = true
					break
				}
			}
			if !replaced {
				out = append([]prompt.Section{sec}, out...)
			}
			continue
		}
		out = append(out, sec)
	}
	out = append(out, h.DynamicPromptSections(pctx)...)
	return out
}

func (h *PromptHook) resolveChildRole(pctx agent.PromptHookContext) (RoleSpec, bool, bool) {
	sid := strings.TrimSpace(pctx.SessionID)
	if sid == "" {
		return RoleSpec{}, false, false
	}
	if role, salvage, ok := h.reg.ActiveRunForSession(sid); ok {
		return role, salvage, true
	}
	task, ok := h.reg.store.FindBySession(sid)
	if !ok {
		return RoleSpec{}, false, false
	}
	cwd := pctx.CWD
	if cwd == "" {
		cwd = task.CWD
	}
	if role, found := h.reg.ResolveRole(cwd, task.Agent); found {
		return role, false, true
	}
	return fallbackReadOnlyRole(task.Agent), false, true
}

func (h *PromptHook) parentStaticSections(cwd string) []prompt.Section {
	roles := h.reg.EnabledRolesFor(cwd)
	if len(roles) == 0 {
		return nil
	}
	var b strings.Builder
	b.WriteString("Available Subagent Roles (dispatch via `task`, cancel via `stop_subagent`, inspect outputs via `agent://<id>[/<field.path>]`; dispatched tasks run asynchronously and deliver `<subagent_result>` automatically — do not sleep or poll waiting for them):\n")
	for _, role := range roles {
		fmt.Fprintf(&b, "- `@%s`", role.Name)
		if role.ReadOnly {
			b.WriteString(" [read-only]")
		}
		if role.HasOutputSchema() {
			b.WriteString(" [structured yield]")
		}
		if desc := strings.TrimSpace(role.Description); desc != "" {
			b.WriteString(": ")
			b.WriteString(desc)
		}
		b.WriteByte('\n')
	}
	return []prompt.Section{{
		ID:   "subagents:roster",
		Text: strings.TrimSpace(b.String()),
	}}
}

func (h *PromptHook) childStaticSections(role RoleSpec) []prompt.Section {
	identityText := fmt.Sprintf("Subagent Identity (@%s):\n%s", role.Name, strings.TrimSpace(role.Prompt))
	var work strings.Builder
	fmt.Fprintf(&work, "Subagent Working Protocol:\n")
	fmt.Fprintf(&work, "- Checkpoint segment limit: %d steps (hard cap %d). Maintain a concise `todo_write` checklist and mark items completed as you finish them so checkpoint evaluations verify progress.\n",
		role.EffectiveCheckpointTurns(), guard.HardTurnStepsCap)
	work.WriteString("- Batch independent read-only searches and file reads in parallel to minimize round-trips.\n")
	work.WriteString("- Do not attempt to spawn nested subagents (`task`/`stop_subagent` are unavailable).\n")
	if role.HasOutputSchema() {
		fmt.Fprintf(&work, "- Finish by calling `yield` with a JSON object strictly matching this schema (mode=%s):\n```json\n%s\n```",
			role.EffectiveYieldMode(), strings.TrimSpace(string(role.OutputSchema)))
	}
	return []prompt.Section{
		{ID: "identity", Category: "identity", Text: identityText},
		{ID: "subagents:working-note", Text: strings.TrimSpace(work.String())},
	}
}

// AllowToolForSession 按子智能体角色规则过滤可用工具：
//   - 非子智能体会话隐藏 `yield`，其余工具全部放行；
//   - 子智能体会话强制剔除 `task`/`stop_subagent`，必留 `todo_write`，仅在声明 output 或讨交接阶段开放 `yield`，
//     并严格执行角色的 Tools 白名单、DisallowedTools 黑名单与 ReadOnly 只读约束。
func (r *Registry) AllowToolForSession(sessionID, toolName string) bool {
	name := strings.ToLower(strings.TrimSpace(toolName))
	if name == "" {
		return true
	}
	sid := strings.TrimSpace(sessionID)
	role, salvage, isSub := r.lookupRoleForSession(sid)
	if !isSub {
		return name != "yield"
	}

	if name == "task" || name == "stop_subagent" {
		return false
	}
	if name == "todo_write" {
		return true
	}
	if name == "yield" {
		return role.HasOutputSchema() || salvage
	}
	for _, blocked := range role.DisallowedTools {
		if strings.ToLower(strings.TrimSpace(blocked)) == name {
			return false
		}
	}
	// 只读硬约束优先于白名单且 fail-closed：阻断写工具、MCP 副作用工具与跨会话写操作绕过。
	if role.ReadOnly && !readOnlyAllowedNames[name] {
		return false
	}
	if !role.AllTools && (role.Tools != nil || len(role.ToolKinds) > 0) {
		for _, allowed := range role.Tools {
			if strings.ToLower(strings.TrimSpace(allowed)) == name {
				return true
			}
		}
		return false
	}
	return true
}

func (r *Registry) lookupRoleForSession(sessionID string) (RoleSpec, bool, bool) {
	if sessionID == "" {
		return RoleSpec{}, false, false
	}
	if role, salvage, ok := r.ActiveRunForSession(sessionID); ok {
		return role, salvage, true
	}
	task, ok := r.store.FindBySession(sessionID)
	if !ok {
		return RoleSpec{}, false, false
	}
	if role, found := r.ResolveRole(task.CWD, task.Agent); found {
		return role, false, true
	}
	return fallbackReadOnlyRole(task.Agent), false, true
}

func (r *Registry) effectiveRoleModel(role RoleSpec) (string, string) {
	modelID, thinking := role.Model, role.Thinking
	if ch, ok := r.store.Choice(role.Name); ok {
		modelID, thinking = firstNonEmpty(ch.Model, modelID), firstNonEmpty(ch.Thinking, thinking)
	}
	return modelID, thinking
}

func firstSummaryLine(text string, maxRunes int) string {
	line := strings.TrimSpace(strings.Split(text, "\n")[0])
	if runes := []rune(line); len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "…"
	}
	return line
}

// FormatSubagentResult 将子智能体完成结果包裹为 <subagent_result> 块供父会话消费。
func FormatSubagentResult(t TaskRecord) string {
	body := firstNonEmpty(strings.TrimSpace(string(t.Yielded)), strings.TrimSpace(t.ResultText))
	if body == "" && t.Error != "" {
		body = "Error: " + t.Error
	}
	if body == "" {
		body = "(no textual output)"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<subagent_result id=%q agent=%q status=%q>\n", t.ID, t.Agent, string(t.State))
	if t.Description != "" {
		fmt.Fprintf(&b, "Description: %s\n", t.Description)
	}
	if len(t.YieldWarnings) > 0 {
		fmt.Fprintf(&b, "Warnings: %s\n", strings.Join(t.YieldWarnings, "; "))
	}
	b.WriteString(body + "\n</subagent_result>")
	return b.String()
}

// TaskAgentSlot 返回目标任务在同父会话同角色任务中的稳定创建序号（0 表示首个，保持角色默认形象）。
func TaskAgentSlot(tasks []TaskRecord, taskID, agent string) int {
	var cur *TaskRecord
	for i := range tasks {
		if tasks[i].ID == taskID {
			cur = &tasks[i]
			break
		}
	}
	if cur == nil || agent == "" {
		return 0
	}
	slot := 0
	for _, t := range tasks {
		if t.Agent == agent && (t.CreatedAt < cur.CreatedAt || (t.CreatedAt == cur.CreatedAt && t.ID < cur.ID)) {
			slot++
		}
	}
	return slot
}
