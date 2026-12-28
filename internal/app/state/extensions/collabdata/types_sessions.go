// types_sessions.go 定义原生子会话纯值摘要 ChildSessionSummary 与侧边聊天面板/派单数据快照，
// 彻底取代 pkg/pluginapi.ChildSessionViewState 及其附属横幅/标签 DTO。
package collabdata

import (
	"cmp"
	"slices"
	"strings"
)

// SessionMode 描述原生子会话详情面板的交互形态。
type SessionMode string

const (
	// SessionModeSingle 表示绑定真实本地子会话的可交互对话流。
	SessionModeSingle SessionMode = "single"
	// SessionModeReadOnlyDetail 表示无本地子会话（如外部引擎原生子任务）的只读详情视图。
	SessionModeReadOnlyDetail SessionMode = "readonly_detail"
)

// ChildSessionSummary 是取代 pkg/pluginapi.ChildSessionViewState 的原生子会话纯值摘要快照，
// 直接匿名内嵌 TaskSnapshot（复用 ID/ChildSessionID/ParentSessionID/Error/ResultText 等任务字段），
// 仅补充面板展示与交互所需的视图派生字段。
type ChildSessionSummary struct {
	TaskSnapshot
	TabKey           string
	Title            string
	Subtitle         string
	Mode             SessionMode
	ReadOnly         bool
	SteerMode        bool
	ComposerDisabled bool
	Unread           bool
}

// ChildSessionSummaryFromTask 从任务快照构建标准化的子会话摘要（自动区分本地可控与外部只读态）。
func ChildSessionSummaryFromTask(task TaskSnapshot) ChildSessionSummary {
	cp := task.Clone()
	cp.ID = strings.TrimSpace(cp.ID)
	cp.ParentSessionID = strings.TrimSpace(cp.ParentSessionID)
	cp.ChildSessionID = strings.TrimSpace(cp.ChildSessionID)
	cp.Agent = NormalizeAgentName(cp.Agent)
	cp.Provider = strings.TrimSpace(cp.Provider)
	cp.Model = strings.TrimSpace(cp.Model)
	cp.Thinking = strings.TrimSpace(cp.Thinking)
	cp.ResultText = cmp.Or(strings.TrimSpace(cp.ResultText), BuildTaskReportCopyText(cp))
	readOnly := cp.IsReadOnly()
	mode := SessionModeSingle
	if readOnly {
		mode = SessionModeReadOnlyDetail
	}
	return ChildSessionSummary{
		TaskSnapshot:     cp,
		Title:            cmp.Or(strings.TrimSpace(cp.Description), "@"+cp.Agent, cp.ID),
		Subtitle:         "@" + cp.Agent,
		Mode:             mode,
		ReadOnly:         readOnly,
		SteerMode:        !readOnly,
		ComposerDisabled: readOnly || cp.State != TaskRunning,
	}
}

// Equal 按值精确比较两个子会话摘要。
func (s ChildSessionSummary) Equal(o ChildSessionSummary) bool {
	return s.TabKey == o.TabKey &&
		s.Title == o.Title &&
		s.Subtitle == o.Subtitle &&
		s.Mode == o.Mode &&
		s.ReadOnly == o.ReadOnly &&
		s.SteerMode == o.SteerMode &&
		s.ComposerDisabled == o.ComposerDisabled &&
		s.Unread == o.Unread &&
		s.TaskSnapshot.Equal(o.TaskSnapshot)
}

// SideChatDispatchStatus 表示侧边聊天向主会话或新会话派单的执行状态。
type SideChatDispatchStatus string

const (
	DispatchPending   SideChatDispatchStatus = "pending"
	DispatchQueued    SideChatDispatchStatus = "queued"
	DispatchRunning   SideChatDispatchStatus = "running"
	DispatchDone      SideChatDispatchStatus = "done"
	DispatchFailed    SideChatDispatchStatus = "failed"
	DispatchStopped   SideChatDispatchStatus = "stopped"
	DispatchDismissed SideChatDispatchStatus = "dismissed"
)

// NormalizeDispatchStatus 将原始派单状态串规范化为 SideChatDispatchStatus。
func NormalizeDispatchStatus(raw string) SideChatDispatchStatus {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "queued":
		return DispatchQueued
	case "running", "working", "started":
		return DispatchRunning
	case "done", "completed", "ok", "success":
		return DispatchDone
	case "failed", "error":
		return DispatchFailed
	case "stopped", "interrupted", "cancelled", "canceled":
		return DispatchStopped
	case "dismissed":
		return DispatchDismissed
	default:
		return DispatchPending
	}
}

// SideChatPeerOption 描述侧聊派单卡可选的已有目标会话条目。
type SideChatPeerOption struct {
	SessionID string `json:"sessionId,omitempty"`
	Title     string `json:"title,omitempty"`
	Archived  bool   `json:"archived,omitempty"`
	IsChild   bool   `json:"isChild,omitempty"`
	CallIn    string `json:"callIn,omitempty"`
}

// EligiblePeers 过滤出可作为侧聊派单目标的有效顶层活跃会话（自动去重并排除归档与子会话）。
func EligiblePeers(childSessionID string, groups ...[]SideChatPeerOption) []SideChatPeerOption {
	cid := strings.TrimSpace(childSessionID)
	seen := make(map[string]bool)
	var out []SideChatPeerOption
	for _, list := range groups {
		for _, item := range list {
			id := strings.TrimSpace(item.SessionID)
			if id == "" || seen[id] || item.Archived || item.IsChild {
				continue
			}
			callIn := strings.TrimSpace(item.CallIn)
			if callIn != "" && cid != "" && callIn != cid {
				continue
			}
			seen[id] = true
			out = append(out, SideChatPeerOption{
				SessionID: id,
				Title:     cmp.Or(strings.TrimSpace(item.Title), id),
				CallIn:    callIn,
			})
		}
	}
	return out
}

// SideChatDispatchItem 描述侧边聊天 TaskStrip 与派单卡消费的单条派单纯值快照。
type SideChatDispatchItem struct {
	TaskID          string                 `json:"taskId,omitempty"`
	CallID          string                 `json:"callId,omitempty"`
	QueueItemID     string                 `json:"queueItemId,omitempty"`
	ParentSessionID string                 `json:"parentSessionId,omitempty"`
	ChildSessionID  string                 `json:"childSessionId,omitempty"`
	Title           string                 `json:"title,omitempty"`
	Instruction     string                 `json:"instruction,omitempty"`
	Status          SideChatDispatchStatus `json:"status,omitempty"`
	Destination     string                 `json:"destination,omitempty"`
	TargetSessionID string                 `json:"targetSessionId,omitempty"`
	TargetTitle     string                 `json:"targetTitle,omitempty"`
	ErrorText       string                 `json:"errorText,omitempty"`
	UpdatedAt       int64                  `json:"updatedAt,omitempty"`
}

// Equal 按值精确比较两条侧聊派单条目。
func (d SideChatDispatchItem) Equal(o SideChatDispatchItem) bool {
	return d == o
}

// SideChatQuote 描述待注入或展示在侧聊子会话输入框中的结构化引用芯片。
type SideChatQuote struct {
	QuoteID   string `json:"quoteId,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
	Text      string `json:"text,omitempty"`
	FromRole  string `json:"fromRole,omitempty"`
}

// SideChatPanelSnapshot 描述原生侧边聊天顶层单标签面板的完整纯值状态快照。
type SideChatPanelSnapshot struct {
	ParentSessionID     string                 `json:"parentSessionId,omitempty"`
	ChildSessionID      string                 `json:"childSessionId,omitempty"`
	TabKey              string                 `json:"tabKey,omitempty"`
	Title               string                 `json:"title,omitempty"`
	Unread              bool                   `json:"unread,omitempty"`
	ConfirmClosePending bool                   `json:"confirmClosePending,omitempty"`
	Dispatches          []SideChatDispatchItem `json:"dispatches,omitempty"`
	PendingQuotes       []SideChatQuote        `json:"pendingQuotes,omitempty"`
	UpdatedAt           int64                  `json:"updatedAt,omitempty"`
}

// Equal 按值精确比较两个侧聊面板快照。
func (s SideChatPanelSnapshot) Equal(o SideChatPanelSnapshot) bool {
	return s.ParentSessionID == o.ParentSessionID &&
		s.ChildSessionID == o.ChildSessionID &&
		s.TabKey == o.TabKey &&
		s.Title == o.Title &&
		s.Unread == o.Unread &&
		s.ConfirmClosePending == o.ConfirmClosePending &&
		s.UpdatedAt == o.UpdatedAt &&
		slices.Equal(s.Dispatches, o.Dispatches) &&
		slices.Equal(s.PendingQuotes, o.PendingQuotes)
}

// SideChatDispatchActionRequest 描述侧聊派单卡、任务条与后端共享的强类型派单动作请求（跨包单一真源）。
type SideChatDispatchActionRequest struct {
	Action          string
	CallID          string
	TaskID          string
	ParentSessionID string
	ChildSessionID  string
	Title           string
	Instruction     string
	Target          string
	Model           string
	ThinkingEffort  string
	ReportBack      bool
}

// SideChatDispatchActionResult 描述侧聊派单动作执行后的最新派单条目与可选撤回草稿。
type SideChatDispatchActionResult struct {
	Item  SideChatDispatchItem
	Draft string
}

// PeerStatsSnapshot 描述跨会话互通的全局脱敏回执统计与限流配额对计数（后端与设置页单一真源）。
type PeerStatsSnapshot struct {
	Total       int `json:"total"`
	MaxFates    int `json:"maxFates,omitempty"`
	Queued      int `json:"queued"`
	Awaiting    int `json:"awaiting"`
	Held        int `json:"held"`
	Delivered   int `json:"delivered"`
	Replied     int `json:"replied"`
	Refused     int `json:"refused"`
	Undelivered int `json:"undelivered"`
	ActivePairs int `json:"activePairs"`
	MaxPairs    int `json:"maxPairs"`
}

// SanitizeKey 将任意字符串规范化为安全的 UI 节点/标签键（仅保留 ASCII 字母、数字、`-` 与 `_`）。
func SanitizeKey(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "default"
	}
	var b strings.Builder
	b.Grow(len(trimmed))
	for _, r := range trimmed {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}
