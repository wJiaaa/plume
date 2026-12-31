// types_proposals.go 定义另开会话询问卡 OfferView、派生提案视图 SpawnProposalView 与提案生命周期状态机。
package collabdata

import (
	"cmp"
	"strings"
	"time"
)

// ProposalStatus 表示另开会话询问（Offer）与派生会话提案的生命周期状态。
type ProposalStatus string

const (
	ProposalPending       ProposalStatus = "pending"
	ProposalStarted       ProposalStatus = "started"
	ProposalDismissed     ProposalStatus = "dismissed"
	ProposalWithdrawn     ProposalStatus = "withdrawn"
	ProposalExpired       ProposalStatus = "expired"
	ProposalInherited     ProposalStatus = "inherited"
	ProposalOfferWaiting  ProposalStatus = "offer_waiting" // 已经问了用户，还没答复
	ProposalOfferAccepted ProposalStatus = "offer_accepted"
	ProposalOfferDeclined ProposalStatus = "offer_declined"
)

// ProposalTTL 是未开启派生会话提案的默认有效期（7 天）。
const ProposalTTL = 7 * 24 * time.Hour

// NormalizeProposalStatus 将原始状态串规范化为 ProposalStatus。
func NormalizeProposalStatus(raw string) ProposalStatus {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(ProposalStarted):
		return ProposalStarted
	case string(ProposalDismissed):
		return ProposalDismissed
	case string(ProposalWithdrawn):
		return ProposalWithdrawn
	case string(ProposalExpired):
		return ProposalExpired
	case string(ProposalInherited):
		return ProposalInherited
	case string(ProposalOfferWaiting):
		return ProposalOfferWaiting
	case string(ProposalOfferAccepted), "accepted":
		return ProposalOfferAccepted
	case string(ProposalOfferDeclined), "declined":
		return ProposalOfferDeclined
	case string(ProposalPending), "waiting", "":
		return ProposalPending
	default:
		return ProposalStatus(strings.ToLower(strings.TrimSpace(raw)))
	}
}

// OfferView 描述另开会话询问卡的纯值视图快照。
type OfferView struct {
	OfferID           string         `json:"offerId,omitempty"`
	ProposalID        string         `json:"proposalId,omitempty"`
	SessionID         string         `json:"sessionId,omitempty"`
	Title             string         `json:"title,omitempty"`
	UseWorktree       bool           `json:"useWorktree,omitempty"`
	WorktreeSupported *bool          `json:"worktreeSupported,omitempty"`
	Model             string         `json:"model,omitempty"`
	ThinkingEffort    string         `json:"thinkingEffort,omitempty"`
	ExpiresAt         int64          `json:"expiresAt,omitempty"`
	Pending           *bool          `json:"pending,omitempty"`
	Status            ProposalStatus `json:"status,omitempty"`
	ErrorText         string         `json:"errorText,omitempty"`
}

// ID 返回规范询问标识（优先 OfferID，回退 ProposalID）。
func (o OfferView) ID() string {
	return cmp.Or(strings.TrimSpace(o.OfferID), strings.TrimSpace(o.ProposalID))
}

// IsPending 报告询问卡当前是否仍等待用户决策。
func (o OfferView) IsPending() bool {
	if o.Pending != nil && !*o.Pending {
		return false
	}
	return NormalizeProposalStatus(string(o.Status)) == ProposalPending
}

// IsExpired 报告询问卡在 now 时刻是否已超过 ExpiresAt 截止毫秒时间戳。
func (o OfferView) IsExpired(now time.Time) bool {
	if o.ExpiresAt <= 0 || now.IsZero() {
		return false
	}
	return !now.Before(time.UnixMilli(o.ExpiresAt))
}

// WorktreeAllowed 报告当前会话所在目录是否已明确支持开启独立 Git Worktree（未知态 nil 视为不允许）。
func (o OfferView) WorktreeAllowed() bool {
	return o.WorktreeSupported != nil && *o.WorktreeSupported
}

// Equal 按值精确比较两个 OfferView 快照。
func (o OfferView) Equal(other OfferView) bool {
	return o.OfferID == other.OfferID &&
		o.ProposalID == other.ProposalID &&
		o.SessionID == other.SessionID &&
		o.Title == other.Title &&
		o.UseWorktree == other.UseWorktree &&
		boolPtrEqual(o.WorktreeSupported, other.WorktreeSupported) &&
		o.Model == other.Model &&
		o.ThinkingEffort == other.ThinkingEffort &&
		o.ExpiresAt == other.ExpiresAt &&
		boolPtrEqual(o.Pending, other.Pending) &&
		o.Status == other.Status &&
		o.ErrorText == other.ErrorText
}

// SpawnProposalView 描述 spawn_session 与 hand_off_to_session 工具卡片的统一纯值视图快照。
type SpawnProposalView struct {
	ProposalID        string         `json:"proposalId,omitempty"`
	CallID            string         `json:"callId,omitempty"`
	Initiation        string         `json:"initiation,omitempty"`
	Title             string         `json:"title,omitempty"`
	Prompt            string         `json:"prompt,omitempty"`
	Background        string         `json:"background,omitempty"`
	Summary           string         `json:"summary,omitempty"`
	Context           string         `json:"context,omitempty"`
	Name              string         `json:"name,omitempty"`
	UseWorktree       bool           `json:"useWorktree,omitempty"`
	WorktreeSupported *bool          `json:"worktreeSupported,omitempty"`
	Model             string         `json:"model,omitempty"`
	ThinkingEffort    string         `json:"thinkingEffort,omitempty"`
	OriginSessionID   string         `json:"originSessionId,omitempty"`
	StartedSessionID  string         `json:"startedSessionId,omitempty"`
	WorktreePath      string         `json:"worktreePath,omitempty"`
	WorktreeBranch    string         `json:"worktreeBranch,omitempty"`
	CreatedAt         int64          `json:"createdAt,omitempty"`
	ExpiresAt         int64          `json:"expiresAt,omitempty"` // 仅询问使用：过了这个时间算没答复
	Status            ProposalStatus `json:"status,omitempty"`
	StartedStatus     string         `json:"startedStatus,omitempty"`
	ErrorText         string         `json:"errorText,omitempty"`
	IsHandOff         bool           `json:"isHandOff,omitempty"`
}

// WorktreeAllowed 报告当前提案是否已明确允许启用独立 Git Worktree（未知态 nil 视为不允许）。
func (p SpawnProposalView) WorktreeAllowed() bool {
	return p.WorktreeSupported != nil && *p.WorktreeSupported
}

// EffectiveStatus 解析提案在目标会话视图与当前时间下的最终展示状态。
// 继承态（来自源会话的历史 fork 提案）优先级严格高于 started，避免在派生子会话误显「本会话已开启」。
func (p SpawnProposalView) EffectiveStatus(viewSessionID string, now time.Time) ProposalStatus {
	st := NormalizeProposalStatus(string(p.Status))
	curSID := strings.TrimSpace(viewSessionID)
	originSID := strings.TrimSpace(p.OriginSessionID)
	if st == ProposalInherited || (originSID != "" && curSID != "" && originSID != curSID) {
		return ProposalInherited
	}
	if st == ProposalStarted || strings.TrimSpace(p.StartedSessionID) != "" {
		return ProposalStarted
	}
	switch st {
	case ProposalOfferAccepted, ProposalOfferDeclined, ProposalWithdrawn, ProposalDismissed, ProposalExpired:
		return st
	case ProposalOfferWaiting:
		if p.ExpiresAt > 0 && !now.IsZero() && !now.Before(time.UnixMilli(p.ExpiresAt)) {
			return ProposalExpired
		}
		return st
	}
	if p.CreatedAt > 0 && !now.IsZero() && now.Sub(time.UnixMilli(p.CreatedAt)) >= ProposalTTL {
		return ProposalExpired
	}
	return ProposalPending
}

// Equal 按值精确比较两个派生提案视图快照。
func (p SpawnProposalView) Equal(o SpawnProposalView) bool {
	return p.equalPromptMeta(o) &&
		p.equalLaunchOutcome(o) &&
		boolPtrEqual(p.WorktreeSupported, o.WorktreeSupported)
}

func (p SpawnProposalView) equalPromptMeta(o SpawnProposalView) bool {
	return p.ProposalID == o.ProposalID &&
		p.CallID == o.CallID &&
		p.Initiation == o.Initiation &&
		p.Title == o.Title &&
		p.Prompt == o.Prompt &&
		p.Background == o.Background &&
		p.Summary == o.Summary &&
		p.Context == o.Context &&
		p.Name == o.Name &&
		p.UseWorktree == o.UseWorktree
}

func (p SpawnProposalView) equalLaunchOutcome(o SpawnProposalView) bool {
	return p.Model == o.Model &&
		p.ThinkingEffort == o.ThinkingEffort &&
		p.OriginSessionID == o.OriginSessionID &&
		p.StartedSessionID == o.StartedSessionID &&
		p.WorktreePath == o.WorktreePath &&
		p.WorktreeBranch == o.WorktreeBranch &&
		p.CreatedAt == o.CreatedAt &&
		p.ExpiresAt == o.ExpiresAt &&
		p.Status == o.Status &&
		p.StartedStatus == o.StartedStatus &&
		p.ErrorText == o.ErrorText &&
		p.IsHandOff == o.IsHandOff
}

// SpawnOfferAction 标识用户在另开会话询问卡上做出的决策（跨包单一真源）。
type SpawnOfferAction string

const (
	SpawnOfferAccept   SpawnOfferAction = "accept"
	SpawnOfferDecline  SpawnOfferAction = "decline"
	SpawnOfferNeverAsk SpawnOfferAction = "never_ask"
	SpawnOfferDismiss  SpawnOfferAction = "dismiss"
)

// SpawnOfferDecision 携带用户在询问卡上的决策与可选工作树/模型/思考档位覆盖。
type SpawnOfferDecision struct {
	Action         SpawnOfferAction
	Model          string
	HasModelSet    bool
	ThinkingEffort string
	HasEffortSet   bool
	UseWorktree    *bool
}

// SpawnProposalUpdate 描述待开启提案卡上的参数更新或批准覆写。
type SpawnProposalUpdate struct {
	UseWorktree    *bool
	Model          *string
	ThinkingEffort *string
}

// SpawnModuleStats 汇总设置页与后端共享的另开会话开关、已忽略建议数与活跃关联会话数。
type SpawnModuleStats struct {
	OffersEnabled  bool
	DismissedCount int
	MaxDismissed   int
	ActiveLinks    int
}

// IsTimestampExpired 判定截止时间 ts 相对 now 是否已过期；若 now 与 ts 处于不同纪元（单测模拟时钟 vs 墙钟）则回退真实当前时间。
func IsTimestampExpired(now, ts time.Time) bool {
	if ts.IsZero() {
		return false
	}
	if !now.IsZero() && (now.Year() < 2020) == (ts.Year() < 2020) {
		return !now.Before(ts)
	}
	return !time.Now().Before(ts)
}
