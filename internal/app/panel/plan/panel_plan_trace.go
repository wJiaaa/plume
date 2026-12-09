// panel_plan_trace.go 提供统一计划节点执行档案的纯数据汇聚：从会话消息流与步骤子活动
// 融合提取工具调用时间线（含入参/输出/报错/耗时）、涉及文件与关联子智能体记录。
package plan

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	corewf "plume/internal/core/agent/workflow"
	"plume/internal/ui/tokens/icons"
)

const maxTracePreviewRunes = 2400

// planTraceEntry 表示计划节点执行时间线中的单条工具调用或子活动记录。
type planTraceEntry struct {
	ID           string
	Kind         string // "read" | "create" | "edit" | "search" | "run" | "test" | "agent" | "web" | "other"
	ToolName     string
	Summary      string
	State        statewf.TodoSubstepState
	DurationText string
	InputText    string
	OutputText   string
	IsError      bool
	FilePath     string
	SubagentID   string
	SubagentRole string
	SubagentDesc string
}

// planSubagentRecord 表示计划节点关联的一条子智能体执行记录。
type planSubagentRecord struct {
	ID           string
	Role         string
	Task         string
	State        statewf.TodoSubstepState
	DurationText string
}

// planStepArchive 汇总单个执行中/已完成/失败节点的全部可审查执行档案。
type planStepArchive struct {
	Traces    []planTraceEntry
	Files     []string
	Subagents []planSubagentRecord
}

func collectStepArchive(a *state.App, sid string, step corewf.PlanStep) planStepArchive {
	var out planStepArchive
	seenFiles := map[string]bool{}
	addFile := func(raw string) {
		if clean := strings.TrimSpace(raw); clean != "" && !seenFiles[clean] {
			seenFiles[clean] = true
			out.Files = append(out.Files, clean)
		}
	}
	for _, f := range step.Files {
		addFile(f)
	}

	var toolTraces []planTraceEntry
	if a != nil && sid != "" {
		if sv := a.Views[sid]; sv != nil {
			toolTraces = extractToolTracesForStep(sv, step.ID)
		}
	}

	seenSummary := map[string]bool{}
	for _, tr := range toolTraces {
		out.Traces = append(out.Traces, tr)
		seenSummary[strings.ToLower(strings.TrimSpace(tr.Summary))] = true
		addFile(tr.FilePath)
		if tr.Kind == "agent" {
			out.Subagents = append(out.Subagents, planSubagentRecord{
				ID: firstNonBlank(tr.SubagentID, tr.ID), Role: tr.SubagentRole,
				Task: firstNonBlank(tr.SubagentDesc, tr.Summary), State: tr.State, DurationText: tr.DurationText,
			})
		}
	}

	// 将 step.Substeps 中未由消息流覆盖的显式子活动补全进时间线与子智能体记录。
	for idx, raw := range step.Substeps {
		line := strings.TrimSpace(raw)
		if line == "" || seenSummary[strings.ToLower(line)] {
			continue
		}
		seenSummary[strings.ToLower(line)] = true
		kind := statewf.InferSubstepKindFromText(line)
		st := inferLiteralSubstepState(line, step.State, idx == len(step.Substeps)-1)
		entry := planTraceEntry{
			ID: fmt.Sprintf("sub-%s-%d", step.ID, idx), Kind: kind,
			Summary: line, State: st, IsError: st == statewf.TodoSubstepFailed,
		}
		if kind == "agent" {
			role, desc := parseAgentLiteral(line)
			entry.SubagentRole, entry.SubagentDesc = role, desc
			entry.SubagentID = firstNonBlank(role, entry.ID)
			out.Subagents = append(out.Subagents, planSubagentRecord{
				ID: entry.SubagentID, Role: role, Task: firstNonBlank(desc, line), State: st,
			})
		}
		out.Traces = append(out.Traces, entry)
	}
	return out
}

func extractToolTracesForStep(sv *state.SessionView, stepID string) []planTraceEntry {
	if sv == nil || strings.TrimSpace(stepID) == "" || len(sv.Messages) == 0 {
		return nil
	}
	tracker := statewf.NewStepSpanTracker()
	for mi, msg := range sv.Messages {
		if msg == nil || msg.Mine {
			continue
		}
		for ci, tc := range msg.ToolCalls {
			if tc == nil || statewf.NormalizePlumeToolName(tc.Name) != "todo_write" {
				continue
			}
			activeID := ""
			for _, it := range statewf.DecodeTodoItems(tc.Details, tc.EffectiveInput()) {
				if it.Status == corewf.TodoInProgress {
					activeID = strings.TrimSpace(it.ID)
					break
				}
			}
			tracker.Advance(activeID, statewf.TodoToolPos{Msg: mi, Call: ci})
		}
	}
	spans := tracker.Spans[strings.TrimSpace(stepID)]
	if len(spans) == 0 {
		return nil
	}
	var out []planTraceEntry
	for mi, msg := range sv.Messages {
		if msg == nil || msg.Mine {
			continue
		}
		for ci, tc := range msg.ToolCalls {
			if tc == nil || isWorkflowMetaTool(tc.Name) || !posInSpans(statewf.TodoToolPos{Msg: mi, Call: ci}, spans) {
				continue
			}
			if tr, ok := buildTraceEntryFromToolCall(tc); ok {
				out = append(out, tr)
			}
		}
	}
	return out
}

func isWorkflowMetaTool(name string) bool {
	switch statewf.NormalizePlumeToolName(name) {
	case "todo_write", "submit_plan", "ask_user":
		return true
	default:
		return false
	}
}

func posInSpans(pos statewf.TodoToolPos, spans []statewf.TodoToolSpan) bool {
	for _, sp := range spans {
		if pos.Msg < sp.Start.Msg || (pos.Msg == sp.Start.Msg && pos.Call <= sp.Start.Call) {
			continue
		}
		if sp.End.Msg < 0 || pos.Msg < sp.End.Msg || (pos.Msg == sp.End.Msg && pos.Call < sp.End.Call) {
			return true
		}
	}
	return false
}

func buildTraceEntryFromToolCall(tc *state.ToolCallEntry) (planTraceEntry, bool) {
	pa := tc.EnsureParsedArgs()
	meta, ok := statewf.BuildSubstepFromToolInput(statewf.TodoToolInputSnapshot{
		ID: tc.Id, Name: tc.Name, Summary: tc.Summary, Description: pa.Description,
		Path: pa.Path, StreamedPath: tc.StreamedPath, Command: pa.Command, BashSummary: pa.BashSummary,
		Pattern: pa.Pattern, Query: pa.Query, URL: pa.URL, Input: pa.Effective,
		PartialInput: tc.PartialInput, Done: tc.Done, Failed: tc.IsRealFailure(), DurationSec: int(tc.DurationMs / 1000),
	})
	if !ok {
		return planTraceEntry{}, false
	}
	summary := firstNonBlank(meta.Literal, meta.Target, statewf.NormalizePlumeToolName(tc.Name))
	tr := planTraceEntry{
		ID:   firstNonBlank(tc.Id, fmt.Sprintf("tc-%s-%s", tc.Name, summary)),
		Kind: meta.Kind, ToolName: statewf.NormalizePlumeToolName(tc.Name), Summary: summary,
		State: meta.State, DurationText: formatPlanDurationMs(tc.DurationMs),
		InputText:  prettyCompactJSON(pa.Effective, tc.PartialInput),
		OutputText: trimTraceBlock(firstNonBlank(tc.Result, tc.LiveOutput)),
		IsError:    tc.IsError, FilePath: firstNonBlank(tc.DiffPath, pa.Path, tc.StreamedPath),
	}
	if meta.Kind == "agent" {
		tr.SubagentID, tr.SubagentRole, tr.SubagentDesc = extractSubagentMeta(tc, pa.Effective, summary)
	}
	return tr, true
}

func extractSubagentMeta(tc *state.ToolCallEntry, input json.RawMessage, fallback string) (id, role, desc string) {
	if len(input) > 0 {
		var raw map[string]any
		if json.Unmarshal(input, &raw) == nil {
			role = firstNonBlank(jsonStr(raw, "subagent_type"), jsonStr(raw, "agent_type"), jsonStr(raw, "agent"), jsonStr(raw, "role"), jsonStr(raw, "worker"), jsonStr(raw, "name"))
			desc = firstNonBlank(jsonStr(raw, "description"), jsonStr(raw, "title"), statewf.TodoFirstNonEmptyLine(jsonStr(raw, "task")), statewf.TodoFirstNonEmptyLine(jsonStr(raw, "prompt")))
			id = firstNonBlank(jsonStr(raw, "session_id"), jsonStr(raw, "task_id"), jsonStr(raw, "id"))
		}
	}
	if len(tc.Details) > 0 && id == "" {
		var det map[string]any
		if json.Unmarshal(tc.Details, &det) == nil {
			id = firstNonBlank(jsonStr(det, "sessionId"), jsonStr(det, "session_id"), jsonStr(det, "taskId"), jsonStr(det, "id"))
		}
	}
	if role == "" {
		pRole, pDesc := parseAgentLiteral(fallback)
		role = pRole
		if desc == "" {
			desc = pDesc
		}
	}
	return firstNonBlank(id, tc.Id, role), role, desc
}

func parseAgentLiteral(text string) (role, desc string) {
	trimmed := strings.TrimSpace(text)
	if idx := strings.Index(trimmed, "@"); idx >= 0 {
		rest := trimmed[idx+1:]
		if end := strings.IndexAny(rest, " ·:：,，\t"); end > 0 {
			role = strings.TrimSpace(rest[:end])
			desc = strings.TrimLeft(strings.TrimSpace(rest[end:]), "·:：- ")
		} else {
			role = strings.TrimSpace(rest)
		}
	}
	if desc == "" {
		desc = trimmed
	}
	return role, desc
}

func inferLiteralSubstepState(line string, stepState corewf.TodoStatus, isLast bool) statewf.TodoSubstepState {
	low := strings.ToLower(line)
	if strings.Contains(low, "failed") || strings.Contains(low, "error") || strings.Contains(line, "失败") || strings.Contains(line, "报错") {
		return statewf.TodoSubstepFailed
	}
	if isLast && stepState == corewf.TodoInProgress {
		return statewf.TodoSubstepRunning
	}
	if isLast && stepState == corewf.TodoFailed {
		return statewf.TodoSubstepFailed
	}
	return statewf.TodoSubstepDone
}

func prettyCompactJSON(raw json.RawMessage, fallback string) string {
	src := bytes.TrimSpace(raw)
	if len(src) == 0 {
		src = []byte(strings.TrimSpace(fallback))
	}
	if len(src) == 0 {
		return ""
	}
	var buf bytes.Buffer
	if json.Indent(&buf, src, "", "  ") == nil {
		return trimTraceBlock(buf.String())
	}
	return trimTraceBlock(string(src))
}

func trimTraceBlock(text string) string {
	text = strings.TrimSpace(text)
	if r := []rune(text); len(r) > maxTracePreviewRunes {
		return string(r[:maxTracePreviewRunes]) + "\n…"
	}
	return text
}

func jsonStr(m map[string]any, key string) string {
	if v, ok := m[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func firstNonBlank(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func formatPlanDuration(sec int) string {
	if sec <= 0 {
		return ""
	}
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	mins, rem := sec/60, sec%60
	if mins < 60 {
		if rem == 0 {
			return fmt.Sprintf("%dm", mins)
		}
		return fmt.Sprintf("%dm %ds", mins, rem)
	}
	return fmt.Sprintf("%dh %02dm", mins/60, mins%60)
}

func formatPlanDurationMs(ms int64) string {
	if ms <= 0 {
		return ""
	}
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	return formatPlanDuration(int((ms + 500) / 1000))
}

func traceKindIcon(kind string, st statewf.TodoSubstepState) *ui.SVG {
	if st == statewf.TodoSubstepFailed {
		return icons.CircleAlert
	}
	switch kind {
	case "read":
		return icons.FileText
	case "create":
		return icons.FilePlus
	case "edit":
		return icons.Pencil
	case "search":
		return icons.Search
	case "run":
		return icons.SquareTerminal
	case "test":
		return icons.FlaskConical
	case "agent":
		return icons.Bot
	case "web":
		return icons.Globe
	default:
		return icons.Wrench
	}
}

type execStepSnap struct {
	found        bool
	step         corewf.PlanStep
	index, total int
	phase        corewf.PlanPhase
	docDir       string
	archive      planStepArchive
}

func execSnapEqual(a, b execStepSnap) bool {
	return a.found == b.found && a.index == b.index && a.total == b.total && a.phase == b.phase && a.docDir == b.docDir &&
		a.step.ID == b.step.ID && a.step.Title == b.step.Title && a.step.State == b.step.State &&
		a.step.DurationSec == b.step.DurationSec && a.step.Error == b.step.Error &&
		a.step.DetailMarkdown == b.step.DetailMarkdown && a.step.Note == b.step.Note &&
		a.step.AddedByAgent == b.step.AddedByAgent && a.step.UserEdited == b.step.UserEdited &&
		slices.Equal(a.step.Comments, b.step.Comments) && slices.Equal(a.archive.Files, b.archive.Files) &&
		slices.Equal(a.archive.Traces, b.archive.Traces) && slices.Equal(a.archive.Subagents, b.archive.Subagents)
}

func planTracesKey(traces []planTraceEntry) string {
	h := fnv.New64a()
	write := func(s string) {
		_, _ = h.Write([]byte(s))
		_, _ = h.Write([]byte{0})
	}
	for _, tr := range traces {
		write(tr.ID)
		write(tr.Kind)
		write(tr.Summary)
		write(tr.DurationText)
		write(tr.InputText)
		write(tr.OutputText)
		write(tr.FilePath)
		errByte := byte(0)
		if tr.IsError {
			errByte = 1
		}
		_, _ = h.Write([]byte{byte(tr.State), errByte})
	}
	return fmt.Sprintf("%d:%016x", len(traces), h.Sum64())
}

func planSubagentsKey(subs []planSubagentRecord) string {
	var b strings.Builder
	for _, sub := range subs {
		fmt.Fprintf(&b, "%s|%s|%s|%d|%s\x00", sub.ID, sub.Role, sub.Task, sub.State, sub.DurationText)
	}
	return b.String()
}
