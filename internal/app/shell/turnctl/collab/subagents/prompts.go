// prompts.go 集中维护原生子智能体的工具说明、父会话角色目录与并行派发指引、
// 仅依赖稳定角色定义的子会话工作协议（保障 S3 缓存稳定）及动态 yield Schema 解析。
package subagents

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"plume/internal/core/agent/delivery/rolepolicy"
	"plume/internal/core/agent/delivery/subagent"
)

const (
	taskToolDescription = "Run a sub-agent in its own context window (or resume an existing one by ID). " +
		"It starts from nothing — your `prompt` is all it knows, and it cannot ask you questions. " +
		"It runs in the background and returns its ID immediately; when finished, its result arrives automatically in `<subagent_result>`. " +
		"Do not poll, resume, or duplicate running work, and write no final answer or summary until every dispatched sub-agent has reported. " +
		"Two kinds of work are worth delegating: work whose intermediate output is large and whose conclusion is all you need (sweeping dozens of files for one answer, running a command with long output for its failures), and a sizeable independent piece of work. " +
		"Do everything else yourself: a change of a step or two, tests for code you are actively writing, or work whose interface explanation costs as much as doing it. " +
		"Dispatch independent tasks together in one reply (up to 4 run in parallel, extras queue); skip builds/tests inside parallel edits and verify once after all report; never assign two writers to the same file."

	stopToolDescription = "Stop a queued or running sub-agent task and release its parent concurrency slot. " +
		"Never stop the parent or unrelated sibling tasks, and do not restart a stopped task unless the user asks."
)

func buildParentRosterText(roles []subagent.RoleSpec) string {
	var b strings.Builder
	b.WriteString("Sub-agents for `task` (pass `agent` / `subagent_type`; cancel via `stop_subagent`; inspect structured fields via `agent://<id>[/<field.path>]`; inspect models via `agent://models`). When the user mentions `@name`, dispatch that role.\n\n")
	b.WriteString("<available_subagents>\n")
	for _, r := range roles {
		fmt.Fprintf(&b, "- `@%s`", r.Name)
		if subagent.IsReadOnlyRole(r) {
			if roleHasBuiltinSandboxShell(r) {
				b.WriteString(" [read-only + read-only shell]")
			} else {
				b.WriteString(" [read-only]")
			}
		}
		if r.HasOutputSchema() {
			b.WriteString(" [structured yield]")
		}
		if desc := strings.TrimSpace(r.Description); desc != "" {
			b.WriteString(": " + desc)
		}
		if !r.AllTools && len(r.Tools) > 0 {
			fmt.Fprintf(&b, " (tools: %s)", strings.Join(r.Tools, ", "))
		}
		b.WriteByte('\n')
	}
	b.WriteString("</available_subagents>\n\n")
	fmt.Fprintf(
		&b,
		"Dispatch independent tasks together in one reply (up to %d run in parallel, extra ones queue automatically). "+
			"Sub-agents cannot spawn nested sub-agents; decompose parallel work at the parent level. "+
			"When `<subagent_result>` arrives, treat it as material for the parent: wait until all dispatched sub-agents return before writing a final answer, synthesize by question, and if you already answered earlier only report what changed.",
		subagent.MaxRunning,
	)
	return b.String()
}

// buildChildWorkingNote 仅基于稳定的角色定义生成子会话工作协议（不依赖单步波动的 toolNames），保障 S3 系统前缀缓存字节稳定。
func buildChildWorkingNote(role subagent.RoleSpec) string {
	rounds := subagent.ClampTurnSteps(role.CheckpointTurns)
	var b strings.Builder
	fmt.Fprintf(&b, "Subagent Working Protocol (@%s):\n", role.Name)
	fmt.Fprintf(&b, "- Each step resends the full context, with a checkpoint every %d steps (hard cap %d). Batch all independent file reads and searches in a single reply; issuing one tool call per step wastes turns.\n", rounds, subagent.HardCheckpointTurnsCap)
	b.WriteString("- Use `todo_write` only for multi-step work (3+ steps) to track progress across checkpoints; do not burn an extra turn updating todos for a 1-2 step lookup.\n")
	b.WriteString("- Report directly to the parent agent: lead with the conclusion, cite `path:line` for key facts, separate observed facts from inference, and do not narrate the search process.\n")
	b.WriteString("- Do not attempt to spawn or stop nested sub-agents.\n")
	if subagent.IsReadOnlyRole(role) {
		if roleHasBuiltinSandboxShell(role) {
			b.WriteString("- Read-only mode is enforced: never create or modify files. `bash` only permits read-only commands (such as `git log`/`git diff`/`git status`); writes and escalation are blocked. Prefer `read`/`grep`/`glob` for file inspection.\n")
		} else {
			b.WriteString("- Strict read-only mode is enforced: never modify files or execute shell commands.\n")
		}
	}
	if role.HasOutputSchema() {
		fmt.Fprintf(&b, "- Finish by calling `yield` matching its parameter schema (mode=%s); do not duplicate the full report as plain prose.", role.EffectiveYieldMode())
	}
	return strings.TrimSpace(b.String())
}

func roleHasBuiltinSandboxShell(role subagent.RoleSpec) bool {
	return slices.ContainsFunc(role.Tools, rolepolicy.IsBuiltinSandboxShellTool)
}

func buildChildYieldSchemaOverride(role subagent.RoleSpec, salvage bool) map[string]map[string]any {
	var raw json.RawMessage
	switch {
	case role.HasOutputSchema():
		raw = role.OutputSchema
	case salvage:
		raw = subagent.HandoffSchemaJSON
	default:
		return nil
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil
	}
	var parsed map[string]any
	if err := json.Unmarshal(trimmed, &parsed); err != nil || len(parsed) == 0 {
		return nil
	}
	return map[string]map[string]any{
		subagent.ToolYield: parsed,
	}
}
