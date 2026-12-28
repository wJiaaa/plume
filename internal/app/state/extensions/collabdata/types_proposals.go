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
	OfferID           string
	ProposalID        string
	SessionID         string
	Title             string
	UseWorktree       bool
	WorktreeSupported *bool
	Model             string
	ThinkingEffort    string
	ExpiresAt         int64
	Pending           *bool
	Status            ProposalStatus
	ErrorText         string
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

// WorktreeAllowed 报告当前会话所在目录是否支持开启独立 Git Worktree。
func (o OfferView) WorktreeAllowed() bool {
	return o.WorktreeSupported == nil || *o.WorktreeSupported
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
	ProposalID        string
	CallID            string
	Initiation        string
	Title             string
	Prompt            string
	Background        string
	Summary           string
	Context           string
	Name              string
	UseWorktree       bool
	WorktreeSupported *bool
	Model             string
	ThinkingEffort    string
	OriginSessionID   string
	StartedSessionID  string
	WorktreePath      string
	WorktreeBranch    string
	CreatedAt         int64
	Status            ProposalStatus
	StartedStatus     string
	ErrorText         string
	IsHandOff         bool
}

// WorktreeAllowed 报告当前提案是否允许启用独立 Git Worktree。
func (p SpawnProposalView) WorktreeAllowed() bool {
	return p.WorktreeSupported == nil || *p.WorktreeSupported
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
		p.Status == o.Status &&
		p.StartedStatus == o.StartedStatus &&
		p.ErrorText == o.ErrorText &&
		p.IsHandOff == o.IsHandOff
}
