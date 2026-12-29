// types.go 定义子智能体任务卡 CardSpec、后台回报行 DeliverySpec、窄 Host 契约及 collabdata 快照解码辅助。
package subagentcards

import (
	"bytes"
	"cmp"
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/extensions/collabdata"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent/delivery"
	"plume/internal/ui/atoms/display"
)

// CardSpec 描述对话流中单张子智能体任务卡的渲染输入，直接匿名嵌入 stateplugins.ToolCardReq。
type CardSpec struct {
	stateplugins.ToolCardReq
	Task    *collabdata.TaskSnapshot
	Visible ui.Reader[bool]
}

// DeliverySpec 描述对话流中单条后台回报交付行的渲染输入，直接匿名嵌入 collabdata.DeliveryRowSnapshot 消除重复字段手抄。
type DeliverySpec struct {
	collabdata.DeliveryRowSnapshot
	PaneID     string
	MessageSeq int
	Details    json.RawMessage
	Width      float32
}

// OpenTaskReq 描述点击任务卡或交付行后请求宿主打开并聚焦目标子智能体面板的参数。
type OpenTaskReq struct {
	ParentSessionID string
	TaskID          string
	ChildSessionID  string
	ToolCallID      string
	Agent           string
}

// Host 定义子智能体任务卡与交付行向宿主申请的最小强类型依赖契约（主线程独占，零 RPC、零互斥锁）。
type Host struct {
	GetTask       func(parentSessionID, taskID, toolCallID string) (collabdata.TaskSnapshot, bool)
	WatchTasks    func(c *ui.Context, fn func()) func()
	ChildLiveMeta func(childSessionID string) collabdata.ChildLiveMeta
	EngineMeta    func(provider string) (displayName, icon string, ok bool)
	OpenTask      func(req OpenTaskReq)
	RoleAvatars   func() map[string]display.Avatar
}

type taskDetailsPayload struct {
	delivery.TaskRecord
	TaskID          string `json:"taskId,omitempty"`
	SessionID       string `json:"sessionId,omitempty"`
	WaitingApproval bool   `json:"waitingApproval,omitempty"`
	RoleSlot        int    `json:"roleSlot,omitempty"`
}

// ParseTaskCardSnapshot 从 CardSpec（优先实时 Task 快照，其次 Details JSON，再次流式/完整 Input 与 Result）
// 解码规范化的 collabdata.TaskSnapshot；provider_native 与无本地子会话任务保持只读且清空远端 ChildSessionID。
func ParseTaskCardSnapshot(spec CardSpec, engineMeta func(string) (string, string, bool)) collabdata.TaskSnapshot {
	if spec.Task != nil && strings.TrimSpace(spec.Task.ID) != "" {
		cp := spec.Task.Clone()
		cp.Agent = collabdata.CleanNativeAgentDisplay(cp.Agent, cp.Provider, engineMeta)
		if cp.IsProviderNative() {
			cp.ChildSessionID = ""
		}
		return cp
	}
	var det taskDetailsPayload
	if raw := bytes.TrimSpace(spec.Details); len(raw) > 0 && raw[0] == '{' {
		_ = json.Unmarshal(raw, &det)
	}
	preview := collabdata.ExtractStreamedPreview(spec.Input, spec.Partial)
	isNative := collabdata.IsNativeSubagentTool(spec.ToolName)

	snap := collabdata.TaskSnapshot{
		TaskRecord:      det.TaskRecord,
		WaitingApproval: det.WaitingApproval,
		RoleSlot:        det.RoleSlot,
	}
	snap.ID = cmp.Or(strings.TrimSpace(det.TaskID), strings.TrimSpace(det.ID), collabdata.ExtractTaskIDFromResult(spec.Result))
	snap.ParentSessionID = cmp.Or(strings.TrimSpace(det.ParentSessionID), strings.TrimSpace(spec.SessionID))
	snap.ToolCallID = cmp.Or(strings.TrimSpace(det.ToolCallID), strings.TrimSpace(spec.CallID))
	snap.ChildSessionID = strings.TrimSpace(cmp.Or(det.ChildSessionID, det.SessionID))
	snap.Provider = strings.TrimSpace(det.Provider)

	if snap.Origin == "" {
		if isNative || (snap.Provider != "" && snap.ChildSessionID == "") {
			snap.Origin = collabdata.TaskOriginProviderNative
		} else if snap.ChildSessionID != "" {
			snap.Origin = collabdata.TaskOriginLocal
		}
	}
	if snap.Origin == collabdata.TaskOriginProviderNative {
		snap.ChildSessionID = ""
	}

	defaultAgent := "general"
	if isNative || snap.Origin == collabdata.TaskOriginProviderNative {
		defaultAgent = cmp.Or(snap.Provider, "subagent")
	}
	rawAgent := cmp.Or(strings.TrimSpace(det.Agent), strings.TrimSpace(preview.Agent), defaultAgent)
	snap.Agent = collabdata.CleanNativeAgentDisplay(rawAgent, snap.Provider, engineMeta)
	snap.Description = cmp.Or(
		strings.TrimSpace(det.Description),
		strings.TrimSpace(preview.Description),
		strings.TrimSpace(preview.Title),
		sanitizeCardSummary(spec.Summary),
	)
	snap.Prompt = cmp.Or(strings.TrimSpace(det.Prompt), strings.TrimSpace(preview.Prompt))
	if snap.State == "" {
		snap.State = inferCardTaskState(spec.Status, spec.Done, spec.IsError)
	}
	snap.Model = strings.TrimSpace(det.Model)
	snap.CurrentActivity = strings.TrimSpace(det.CurrentActivity)
	snap.Error = strings.TrimSpace(det.Error)
	if snap.Error == "" && spec.IsError {
		snap.Error = cmp.Or(strings.TrimSpace(spec.Result), strings.TrimSpace(spec.Summary))
	}
	return snap
}

// ParseDeliveryRowSnapshot 从 DeliverySpec 规范化 collabdata.DeliveryRowSnapshot（匿名嵌入免手抄，空条目时直复用 ParseDeliveryEntries）。
func ParseDeliveryRowSnapshot(spec DeliverySpec) collabdata.DeliveryRowSnapshot {
	sn := spec.DeliveryRowSnapshot
	sn.SessionID = strings.TrimSpace(sn.SessionID)
	sn.SourceSession = strings.TrimSpace(sn.SourceSession)
	sn.ToolCallID = strings.TrimSpace(sn.ToolCallID)
	sn.DeliveryKind = strings.TrimSpace(sn.DeliveryKind)
	sn.Status = strings.TrimSpace(sn.Status)
	sn.Summary = strings.TrimSpace(sn.Summary)
	sn.Body = strings.TrimSpace(sn.Body)
	if len(sn.Entries) == 0 {
		sn.Entries = collabdata.ParseDeliveryEntries(spec.Details, sn.Body, sn.Summary, sn.SourceSession, sn.Status)
	}
	return sn
}

// AvatarMoodForTask 将任务状态与审批等待标志映射为头像表情。
func AvatarMoodForTask(state collabdata.TaskState, waiting bool) display.AvatarMood {
	if waiting {
		return display.AvatarMoodWaiting
	}
	switch state {
	case collabdata.TaskQueued:
		return display.AvatarMoodWaiting
	case collabdata.TaskRunning:
		return display.AvatarMoodWorking
	case collabdata.TaskDone:
		return display.AvatarMoodDone
	case collabdata.TaskFailed:
		return display.AvatarMoodFailed
	case collabdata.TaskStopped:
		return display.AvatarMoodStopped
	default:
		return display.AvatarMoodIdle
	}
}

func inferCardTaskState(status string, done, isErr bool) collabdata.TaskState {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "queued":
		return collabdata.TaskQueued
	case "running", "pending":
		return collabdata.TaskRunning
	case "done", "completed", "success":
		return collabdata.TaskDone
	case "failed", "error":
		return collabdata.TaskFailed
	case "stopped", "cancelled", "canceled":
		return collabdata.TaskStopped
	}
	if isErr {
		return collabdata.TaskFailed
	}
	if done {
		return collabdata.TaskDone
	}
	return collabdata.TaskRunning
}

func sanitizeCardSummary(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.HasPrefix(trimmed, "sa-") || strings.HasPrefix(trimmed, "task-") {
		return ""
	}
	return trimmed
}
