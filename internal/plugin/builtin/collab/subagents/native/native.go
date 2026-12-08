// Package native 将外部执行引擎（如 Codex、Antigravity/ACP）原生派发的子智能体事件投影为 Plume 的只读 TaskRecord，
// 使右侧子 Agent 面板、输入框上方 AgentsBar、环境栏与对话流卡片对自托管与引擎原生子智能体保持一致体验。
package native

import (
	"cmp"
	"encoding/json"
	"strings"
	"time"

	"plume/internal/plugin/builtin/collab/subagents"
)

// PluginID 复导出子智能体插件 ID，便于壳层按需定位注册实例。
const PluginID = subagents.PluginID

// Event 描述外部执行引擎推送的单条原生子智能体工具流事件。
type Event struct {
	ParentID   string
	TurnID     string
	Kind       string
	ToolCallID string
	ToolInput  json.RawMessage
	ToolOutput string
	IsError    bool
}

// ApplyEvent 将单条外部引擎原生子智能体流事件投影写入 subagents.Registry，并触发界面重绘。
func ApplyEvent(reg *subagents.Registry, ev Event) (subagents.TaskRecord, bool) {
	if reg == nil || reg.Store() == nil {
		return subagents.TaskRecord{}, false
	}
	parentID := strings.TrimSpace(ev.ParentID)
	if parentID == "" {
		return subagents.TaskRecord{}, false
	}
	parsed := ParseToolInput(ev.ToolInput)
	toolCallID := strings.TrimSpace(ev.ToolCallID)
	if toolCallID == "" && parsed.NativeID == "" {
		return subagents.TaskRecord{}, false
	}

	taskID := TaskID(parentID, toolCallID, parsed.NativeID)
	st := reg.Store()
	rec, exists := st.GetTask(taskID)
	now := time.Now().UnixMilli()
	if !exists {
		rec = subagents.TaskRecord{
			ID:         taskID,
			ParentID:   parentID,
			SessionID:  "",
			ToolCallID: toolCallID,
			Origin:     subagents.TaskOriginProviderNative,
			State:      subagents.TaskRunning,
			Resumable:  false,
			CreatedAt:  now,
			StartedAt:  now,
		}
	}

	rec.Origin = subagents.TaskOriginProviderNative
	rec.Resumable = false
	if toolCallID != "" {
		rec.ToolCallID = toolCallID
	}
	if turnID := strings.TrimSpace(ev.TurnID); turnID != "" {
		rec.NativeTurnID = turnID
	}
	mergeParsedMeta(&rec, parsed)

	shouldFlush := !exists
	switch ev.Kind {
	case "tool_use_start", "tool_start":
		if applyStartStatus(&rec, parsed.Status, now) {
			shouldFlush = true
		}
	case "tool_output_delta":
		var latest string
		rec.ActivityLog, latest = AppendActivity(rec.ActivityLog, ev.ToolOutput)
		if parsed.Activity == "" && latest != "" {
			rec.CurrentActivity = latest
		}
		if rec.State != subagents.TaskRunning && !rec.State.IsTerminal() {
			rec.State = subagents.TaskRunning
		}
	case "tool_done":
		applyDoneOutcome(&rec, ev, parsed, now)
		shouldFlush = true
	default:
		if !exists {
			return subagents.TaskRecord{}, false
		}
	}

	if rec.Agent == "" {
		rec.Agent = cmp.Or(sanitizeAgentSlug(rec.Provider), "subagent")
	}
	if rec.Description == "" {
		rec.Description = cmp.Or(parsed.Label, firstNonEmptyLine(rec.Prompt, 72), "Subagent")
	}

	if shouldFlush {
		_ = st.SaveTask(rec)
	} else {
		_ = st.SaveTaskMemory(rec)
	}
	reg.NotifyChanged()
	return rec, true
}

// FinishForTurn 在父会话外部引擎回合结束或中止时，将本回合仍处于活跃态的原生子智能体任务收敛至终态。
func FinishForTurn(reg *subagents.Registry, parentID, turnID string, aborted bool) int {
	if reg == nil || reg.Store() == nil {
		return 0
	}
	pid := strings.TrimSpace(parentID)
	tid := strings.TrimSpace(turnID)
	if pid == "" {
		return 0
	}
	st := reg.Store()
	now := time.Now().UnixMilli()
	updated := 0
	for _, rec := range st.ListTasks(pid) {
		if !rec.IsProviderNative() || !rec.State.IsActive() {
			continue
		}
		if tid != "" && rec.NativeTurnID != "" && rec.NativeTurnID != tid {
			continue
		}
		rec.CurrentActivity = ""
		rec.FinishedAt = now
		if aborted {
			f := false
			rec.State, rec.StopReason, rec.Reported = subagents.TaskStopped, subagents.StopAborted, &f
		} else {
			t := true
			rec.State, rec.StopReason, rec.Reported = subagents.TaskDone, subagents.StopDone, &t
		}
		_ = st.SaveTask(rec)
		updated++
	}
	if updated > 0 {
		reg.NotifyChanged()
	}
	return updated
}

func mergeParsedMeta(rec *subagents.TaskRecord, parsed ParsedInput) {
	if parsed.Provider != "" {
		rec.Provider = parsed.Provider
	}
	if parsed.NativeID != "" {
		rec.NativeID = parsed.NativeID
	}
	if parsed.Agent != "" && (rec.Agent == "" || rec.Agent == "subagent" || rec.Agent == sanitizeAgentSlug(rec.Provider)) {
		rec.Agent = parsed.Agent
	}
	if parsed.Description != "" && (rec.Description == "" || strings.HasPrefix(rec.Description, "Subagent ") || parsed.Description != parsed.Label) {
		rec.Description = parsed.Description
	}
	if parsed.Prompt != "" {
		rec.Prompt = parsed.Prompt
	}
	if parsed.Model != "" {
		rec.Model = parsed.Model
	}
	if parsed.Thinking != "" {
		rec.Thinking = parsed.Thinking
	}
	if parsed.Activity != "" {
		rec.CurrentActivity = parsed.Activity
	}
	if parsed.ToolCalls > rec.ToolCallCount {
		rec.ToolCallCount = parsed.ToolCalls
	}
}

func applyStartStatus(rec *subagents.TaskRecord, status string, now int64) bool {
	switch status {
	case "queued", "pending", "pending_init":
		if rec.State != subagents.TaskQueued {
			rec.State = subagents.TaskQueued
			return true
		}
	case "running", "working", "in_progress", "inprogress", "":
		changed := rec.State != subagents.TaskRunning
		rec.State = subagents.TaskRunning
		rec.StopReason = subagents.StopNone
		rec.FinishedAt = 0
		if rec.StartedAt == 0 {
			rec.StartedAt = now
		}
		return changed
	}
	return false
}

func applyDoneOutcome(rec *subagents.TaskRecord, ev Event, parsed ParsedInput, now int64) {
	out := strings.TrimSpace(ev.ToolOutput)
	rec.CurrentActivity = ""
	rec.FinishedAt = now
	if rec.StartedAt == 0 {
		rec.StartedAt = rec.CreatedAt
	}
	switch {
	case ev.IsError || parsed.Status == "failed" || parsed.Status == "errored" || parsed.Status == "error":
		f := false
		rec.State = subagents.TaskFailed
		rec.StopReason = subagents.StopError
		rec.Reported = &f
		if out != "" {
			rec.Error = out
		} else if rec.Error == "" {
			rec.Error = "Subagent failed"
		}
	case parsed.Status == "stopped" || parsed.Status == "cancelled" || parsed.Status == "canceled" || parsed.Status == "interrupted" || parsed.Status == "shutdown":
		f := false
		rec.State = subagents.TaskStopped
		rec.StopReason = subagents.StopAborted
		rec.Reported = &f
		if out != "" {
			rec.ResultText = out
		}
	default:
		t := true
		rec.State = subagents.TaskDone
		rec.StopReason = subagents.StopDone
		rec.Reported = &t
		if out != "" {
			rec.ResultText = out
		}
	}
}
