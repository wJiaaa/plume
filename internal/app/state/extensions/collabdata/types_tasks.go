// types_tasks.go 定义协作任务快照 TaskSnapshot、实时运行态 ChildLiveMeta、子智能体面板快照与回报投递行数据原语，
// 直接复用 delivery.TaskState / TaskOrigin 枚举，零 GUI 与零 pkg/pluginapi 依赖。
package collabdata

import (
	"bytes"
	"cmp"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"plume/internal/core/agent/delivery"
	"plume/internal/infra/locales"
)

// TaskState 复用宿主任务账本的五态生命周期枚举，消除插件协议层重复枚举转换。
type TaskState = delivery.TaskState

// TaskQueued 等常量直接映射 delivery 任务生命周期状态。
const (
	TaskQueued  TaskState = delivery.TaskQueued
	TaskRunning TaskState = delivery.TaskRunning
	TaskDone    TaskState = delivery.TaskDone
	TaskFailed  TaskState = delivery.TaskFailed
	TaskStopped TaskState = delivery.TaskStopped
)

// ValidTaskState 报告 s 是否为合法的任务生命周期枚举值。
func ValidTaskState(s TaskState) bool {
	switch s {
	case TaskQueued, TaskRunning, TaskDone, TaskFailed, TaskStopped:
		return true
	default:
		return false
	}
}

// TaskOrigin 复用宿主任务账本的来源枚举。
type TaskOrigin = delivery.TaskOrigin

// TaskOriginLocal 等常量直接映射 delivery 任务来源分类。
const (
	TaskOriginLocal          TaskOrigin = delivery.TaskOriginLocal
	TaskOriginProviderNative TaskOrigin = delivery.TaskOriginProviderNative
	TaskOriginSideChat       TaskOrigin = delivery.TaskOriginSidechat
	TaskOriginSpawn          TaskOrigin = delivery.TaskOriginSpawn
)

// ValidTaskOrigin 报告 o 是否为合法的任务来源枚举值。
func ValidTaskOrigin(o TaskOrigin) bool {
	switch o {
	case TaskOriginLocal, TaskOriginProviderNative, TaskOriginSideChat, TaskOriginSpawn:
		return true
	default:
		return false
	}
}

// IsSubagentTaskRecord 判断任务账本记录是否属于应在胶囊、右侧面板与起始页展示的子智能体任务。
func IsSubagentTaskRecord(rec delivery.TaskRecord) bool {
	return rec.Origin == "" || rec.Origin == delivery.TaskOriginLocal || rec.Origin == delivery.TaskOriginProviderNative
}

// ChildLiveMeta 描述本地子会话的实时运行态元数据（审批、重连、写入与活跃工具活动）。
type ChildLiveMeta struct {
	WaitingApproval bool
	Reconnecting    bool
	Writing         bool
	CurrentActivity string
}

// TaskSnapshot 表示原生协作视图消费的单条任务完整纯值快照，
// 直接匿名内嵌 delivery.TaskRecord（统一覆盖本地托管与外部引擎原生子任务），仅补充实时运行态标记与角色槽位。
type TaskSnapshot struct {
	delivery.TaskRecord
	WaitingApproval bool
	Reconnecting    bool
	Writing         bool
	RoleSlot        int
}

// TaskSnapshotFromRecord 将 delivery.TaskRecord 投影为不可变视图快照。
func TaskSnapshotFromRecord(rec delivery.TaskRecord) TaskSnapshot {
	return TaskSnapshot{TaskRecord: rec.Clone()}
}

// TaskSnapshotsFromRecords 批量将 delivery.TaskRecord 切片投影为 TaskSnapshot 切片。
func TaskSnapshotsFromRecords(recs []delivery.TaskRecord) []TaskSnapshot {
	if len(recs) == 0 {
		return nil
	}
	out := make([]TaskSnapshot, len(recs))
	for i, rec := range recs {
		out[i] = TaskSnapshotFromRecord(rec)
	}
	return out
}

// ToRecord 将视图快照还原为 delivery.TaskRecord 供任务账本算法（如 GroupTasksByRound）复用。
func (t TaskSnapshot) ToRecord() delivery.TaskRecord {
	return t.TaskRecord.Clone()
}

// Clone 返回任务快照的深拷贝副本，避免共享切片或指针。
func (t TaskSnapshot) Clone() TaskSnapshot {
	cp := t
	cp.TaskRecord = t.TaskRecord.Clone()
	return cp
}

// ApplyLiveMeta 将本地子会话的实时状态叠加到任务快照上。
func (t *TaskSnapshot) ApplyLiveMeta(meta ChildLiveMeta) {
	if t == nil {
		return
	}
	t.WaitingApproval = meta.WaitingApproval
	t.Reconnecting = meta.Reconnecting
	t.Writing = meta.Writing
	if act := strings.TrimSpace(meta.CurrentActivity); act != "" {
		t.CurrentActivity = act
	}
}

// IsReadOnly 报告该任务是否无本地可控子会话（外部原生或缺少 ChildSessionID）。
func (t TaskSnapshot) IsReadOnly() bool {
	return t.IsProviderNative() || strings.TrimSpace(t.ChildSessionID) == ""
}

// CanStop 报告界面是否允许对该任务展示停止操作。
func (t TaskSnapshot) CanStop() bool {
	return t.State.IsActive() && !t.IsReadOnly()
}

// IsIncomplete 报告该任务是否处于失败、停止或非正常完成的未完结状态。
func (t TaskSnapshot) IsIncomplete() bool {
	if t.State == TaskStopped || t.State == TaskFailed {
		return true
	}
	reason := strings.ToLower(strings.TrimSpace(t.StopReason))
	return reason != "" && reason != delivery.TaskStopDone && reason != "completed"
}

// ShowWayBack 报告面板是否应展示续跑或重派回退按钮（外部原生、活跃中或正常完成任务均不展示）。
func (t TaskSnapshot) ShowWayBack() bool {
	if t.IsProviderNative() || t.State.IsActive() {
		return false
	}
	return (t.IsIncomplete() && t.Resumable) || t.State == TaskFailed || t.State == TaskStopped
}

// HasReportOutput 报告任务是否包含任意可渲染的结构化或文本回报产物。
func (t TaskSnapshot) HasReportOutput() bool {
	return strings.TrimSpace(t.ResultText) != "" ||
		len(bytes.TrimSpace(t.Yielded)) > 0 ||
		len(t.YieldWarnings) > 0 ||
		strings.TrimSpace(t.Error) != ""
}

// Equal 按值精确比较两个任务快照，供 MyGo Memo/List 跳过 reflect.DeepEqual。
func (t TaskSnapshot) Equal(o TaskSnapshot) bool {
	return t.WaitingApproval == o.WaitingApproval &&
		t.Reconnecting == o.Reconnecting &&
		t.Writing == o.Writing &&
		t.RoleSlot == o.RoleSlot &&
		equalTaskRecord(t.TaskRecord, o.TaskRecord)
}

func equalTaskRecord(a, b delivery.TaskRecord) bool {
	return equalTaskRecordIdentity(a, b) &&
		equalTaskRecordOutcome(a, b) &&
		boolPtrEqual(a.Reported, b.Reported) &&
		bytes.Equal(a.Yielded, b.Yielded) &&
		slices.Equal(a.YieldWarnings, b.YieldWarnings) &&
		slices.Equal(a.ActivityLog, b.ActivityLog)
}

func equalTaskRecordIdentity(a, b delivery.TaskRecord) bool {
	return a.ID == b.ID &&
		a.ParentSessionID == b.ParentSessionID &&
		a.ChildSessionID == b.ChildSessionID &&
		a.ToolCallID == b.ToolCallID &&
		a.Owner == b.Owner &&
		a.Origin == b.Origin &&
		a.Agent == b.Agent &&
		a.Description == b.Description &&
		a.Prompt == b.Prompt &&
		a.CWD == b.CWD &&
		a.Model == b.Model &&
		a.Thinking == b.Thinking &&
		a.PinModel == b.PinModel &&
		a.Provider == b.Provider
}

func equalTaskRecordOutcome(a, b delivery.TaskRecord) bool {
	return a.State == b.State &&
		a.StopReason == b.StopReason &&
		a.Error == b.Error &&
		a.ResultText == b.ResultText &&
		a.Resumable == b.Resumable &&
		a.ResumedCount == b.ResumedCount &&
		a.NativeID == b.NativeID &&
		a.NativeTurnID == b.NativeTurnID &&
		a.CurrentActivity == b.CurrentActivity &&
		a.ToolCallCount == b.ToolCallCount &&
		a.CreatedAt == b.CreatedAt &&
		a.StartedAt == b.StartedAt &&
		a.UpdatedAt == b.UpdatedAt &&
		a.FinishedAt == b.FinishedAt
}

// SubagentPanelSnapshot 描述原生子智能体右侧面板的完整纯值状态快照。
type SubagentPanelSnapshot struct {
	ParentSessionID string
	SelectedTaskID  string
	Tasks           []TaskSnapshot
	Rounds          []RoundWindow
}

// SelectedTask 按显式选中优先、最新活跃其次、最新记录兜底的顺序解析当前面板聚焦的任务。
func (s SubagentPanelSnapshot) SelectedTask() (TaskSnapshot, bool) {
	if len(s.Tasks) == 0 {
		return TaskSnapshot{}, false
	}
	if sel := strings.TrimSpace(s.SelectedTaskID); sel != "" {
		for _, t := range s.Tasks {
			if t.ID == sel {
				return t, true
			}
		}
	}
	for i := len(s.Tasks) - 1; i >= 0; i-- {
		if s.Tasks[i].State.IsActive() {
			return s.Tasks[i], true
		}
	}
	return s.Tasks[len(s.Tasks)-1], true
}

// Equal 按值精确比较两个子智能体面板快照。
func (s SubagentPanelSnapshot) Equal(o SubagentPanelSnapshot) bool {
	return s.ParentSessionID == o.ParentSessionID &&
		s.SelectedTaskID == o.SelectedTaskID &&
		slices.EqualFunc(s.Tasks, o.Tasks, TaskSnapshot.Equal) &&
		slices.EqualFunc(s.Rounds, o.Rounds, roundWindowEqual)
}

// DeliveryEntry 描述单条子智能体后台回报投递元信息。
type DeliveryEntry struct {
	TaskID      string    `json:"taskId"`
	SessionID   string    `json:"sessionId,omitempty"`
	Agent       string    `json:"agent"`
	Description string    `json:"description,omitempty"`
	State       TaskState `json:"status,omitempty"`
	StopReason  string    `json:"stopReason,omitempty"`
}

// DeliveryRowSnapshot 描述对话流后台回报投递行的规范化纯值状态。
type DeliveryRowSnapshot struct {
	SessionID     string
	SourceSession string
	ToolCallID    string
	DeliveryKind  string
	Status        string
	Summary       string
	Body          string
	Entries       []DeliveryEntry
}

// IsSubagentDelivery 报告当前投递行是否归属子智能体回报。
func (d DeliveryRowSnapshot) IsSubagentDelivery() bool {
	if len(d.Entries) > 0 {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(d.DeliveryKind)) {
	// 因为存量 sessions.db 历史后台回报记录已落盘 deliveryKind="plume.subagents"，所以此处保留该历史值匹配。
	case "", "subagent", "subagents", "plume.subagents":
		return true
	default:
		return false
	}
}

// Equal 按值精确比较两条投递行快照。
func (d DeliveryRowSnapshot) Equal(o DeliveryRowSnapshot) bool {
	return d.SessionID == o.SessionID &&
		d.SourceSession == o.SourceSession &&
		d.ToolCallID == o.ToolCallID &&
		d.DeliveryKind == o.DeliveryKind &&
		d.Status == o.Status &&
		d.Summary == o.Summary &&
		d.Body == o.Body &&
		slices.Equal(d.Entries, o.Entries)
}

var (
	deliveryXMLTagPattern  = regexp.MustCompile(`<subagent_result\s+([^>]+)>`)
	deliveryXMLAttrPattern = regexp.MustCompile(`([a-zA-Z0-9_-]+)="([^"]*)"`)
)

// ParseDeliveryEntries 从结构化 JSON 详情（批量 reports/entries 或单条对象）或 <subagent_result> 文本块解析投递条目。
func ParseDeliveryEntries(details json.RawMessage, body, summary, sourceSession, status string) []DeliveryEntry {
	if entries := parseDeliveryEntriesJSON(details); len(entries) > 0 {
		return entries
	}
	return parseDeliveryEntriesFromBody(body, summary, sourceSession, status)
}

func parseDeliveryEntriesJSON(raw json.RawMessage) []DeliveryEntry {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	var batch struct {
		Reports []DeliveryEntry `json:"reports"`
		Entries []DeliveryEntry `json:"entries"`
	}
	if json.Unmarshal(trimmed, &batch) == nil {
		if len(batch.Reports) > 0 {
			return batch.Reports
		}
		if len(batch.Entries) > 0 {
			return batch.Entries
		}
	}
	var single DeliveryEntry
	if json.Unmarshal(trimmed, &single) == nil &&
		(single.TaskID != "" || single.Agent != "" || single.SessionID != "" || single.Description != "") {
		return []DeliveryEntry{single}
	}
	return nil
}

func parseDeliveryEntriesFromBody(body, summary, sourceSession, status string) []DeliveryEntry {
	matches := deliveryXMLTagPattern.FindAllStringSubmatchIndex(body, -1)
	if len(matches) == 0 {
		return nil
	}
	out := make([]DeliveryEntry, 0, len(matches))
	for i, loc := range matches {
		attrs := make(map[string]string)
		for _, pair := range deliveryXMLAttrPattern.FindAllStringSubmatch(body[loc[2]:loc[3]], -1) {
			attrs[strings.ToLower(pair[1])] = pair[2]
		}
		segEnd := len(body)
		if i+1 < len(matches) {
			segEnd = matches[i+1][0]
		}
		desc, stopReason := extractDeliveryBlockMeta(body[loc[1]:segEnd])
		out = append(out, DeliveryEntry{
			TaskID:      strings.TrimSpace(attrs["id"]),
			SessionID:   cmp.Or(strings.TrimSpace(attrs["session_id"]), strings.TrimSpace(sourceSession)),
			Agent:       NormalizeAgentName(attrs["agent"]),
			Description: cmp.Or(desc, strings.TrimSpace(summary)),
			State:       TaskState(cmp.Or(strings.TrimSpace(attrs["status"]), strings.TrimSpace(status))),
			StopReason:  stopReason,
		})
	}
	return out
}

func extractDeliveryBlockMeta(segment string) (desc, stopReason string) {
	if closeIdx := strings.Index(segment, "</subagent_result>"); closeIdx >= 0 {
		segment = segment[:closeIdx]
	}
	for line := range strings.SplitSeq(segment, "\n") {
		trimmed := strings.TrimSpace(line)
		if v, ok := strings.CutPrefix(trimmed, "Description:"); ok && desc == "" {
			desc = strings.TrimSpace(v)
		} else if v, ok := strings.CutPrefix(trimmed, "StopReason:"); ok && stopReason == "" {
			stopReason = strings.TrimSpace(v)
		}
	}
	return desc, stopReason
}

func boolPtrEqual(a, b *bool) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func roundWindowEqual(a, b RoundWindow) bool {
	return a.RoundIdx == b.RoundIdx &&
		a.StartMs == b.StartMs &&
		a.EndMs == b.EndMs &&
		slices.Equal(a.ToolCallIDs, b.ToolCallIDs)
}

// TaskStateLabel 将任务生命周期枚举映射为当前语言的统一展示文案（供子智能体面板与交付行复用）。
func TaskStateLabel(st TaskState) string {
	switch st {
	case TaskQueued:
		return locales.SubagentsStateQueued()
	case TaskRunning:
		return locales.NotifyStatusRunning()
	case TaskDone:
		return locales.CommonDone()
	case TaskFailed:
		return locales.NotifyStatusFailed()
	case TaskStopped:
		return strings.Trim(locales.SessionExportStopped(), "()（）")
	default:
		return string(st)
	}
}

// CleanNativeAgentDisplay 将可能含内部引擎注册前缀（eng-*）的角色名净化为可读短 slug。
func CleanNativeAgentDisplay(agent, provider string, engineMeta func(string) (string, string, bool)) string {
	norm := NormalizeAgentName(agent)
	if !strings.HasPrefix(norm, "eng-") {
		return norm
	}
	if prov := strings.ToLower(strings.TrimSpace(provider)); prov != "" && !strings.HasPrefix(prov, "eng-") {
		return prov
	}
	if engineMeta != nil && strings.TrimSpace(provider) != "" {
		if name, _, ok := engineMeta(strings.TrimSpace(provider)); ok && strings.TrimSpace(name) != "" {
			if idx := strings.Index(name, " ("); idx > 0 {
				name = name[:idx]
			}
			slug := NormalizeAgentName(strings.ReplaceAll(strings.TrimSpace(name), " ", "-"))
			if slug != "" && !strings.HasPrefix(slug, "eng-") {
				return slug
			}
		}
	}
	if idx := strings.LastIndex(norm, "-"); idx > 0 && idx+1 < len(norm) {
		return norm[idx+1:]
	}
	return "subagent"
}
