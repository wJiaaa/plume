// types.go 定义 spawncards 的卡片规格（直接匿名嵌入 stateplugins.ToolCardReq / RequestCardReq）、
// 工具匹配器与窄 Host 强类型回调契约（零 JSON-RPC、零重复 DTO）。
package spawncards

import (
	"cmp"
	"encoding/json"
	"strings"

	"plume/internal/app/state/extensions/collabdata"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit/modelpicker"
	statewf "plume/internal/app/state/workflow"
)

const (
	// ModuleID 是原生开新会话与移交模块的唯一标识。
	ModuleID = "plume.spawn-session"

	// ToolSpawnSession 与 ToolHandOffToSession 定义本包承接渲染的两个原生工具名。
	ToolSpawnSession     = "spawn_session"
	ToolHandOffToSession = "hand_off_to_session"
)

// ApproveResult 承载提案批准启动后返回的新会话标识与可选工作树信息。
type ApproveResult struct {
	SessionID      string
	WorktreePath   string
	WorktreeBranch string
}

// ToolCardSpec 封装 spawn_session / hand_off_to_session 对话流工具卡片渲染输入，直接匿名嵌入 stateplugins.ToolCardReq。
type ToolCardSpec struct {
	stateplugins.ToolCardReq
}

// OfferCardSpec 封装另开会话询问卡（request_card）渲染输入，直接匿名嵌入 stateplugins.RequestCardReq。
// 当 SkipCoordinatorClaim 为真时（例如由 composer/spawnbar 回退条复用渲染），参与排他决策但不登记主槽认领位；
// OnBusyChange 在抢占 Coordinator.BeginDecision 前置 true、在决策结束置 false，防止委托槽在异步提交期间误卸载卡片。
type OfferCardSpec struct {
	stateplugins.RequestCardReq
	Offer                collabdata.OfferView
	Coordinator          *OfferCoordinator
	SkipCoordinatorClaim bool
	OnBusyChange         func(busy bool)
}

// Host 定义 spawncards 向宿主申请的最小强类型读写回调契约（UI 主线程调用，零 RPC、零互斥锁）。
type Host struct {
	ProposalView          func(sessionID, proposalID string) (collabdata.SpawnProposalView, bool)
	PendingOffer          func(sessionID string) (collabdata.OfferView, bool)
	Subscribe             func(fn func()) func()
	ApproveProposal       func(sessionID, proposalID string, opts collabdata.SpawnProposalUpdate, done func(ApproveResult, error))
	DismissProposal       func(sessionID, proposalID string, done func(error))
	UpdateProposalOptions func(sessionID, proposalID string, opts collabdata.SpawnProposalUpdate, done func(error))
	ResolveOffer          func(sessionID, offerID string, dec collabdata.SpawnOfferDecision, done func(error))
	OpenSession           func(sessionID string) error
	Models                func() []modelpicker.Option
	ThinkingContext       func(sessionID string) (fallbackModels []string, fallbackEfforts []string)
}

// MatchToolCard 报告对话流工具请求是否应由 spawncards 承接渲染（尊重模块热开关）。
func MatchToolCard(req stateplugins.ToolCardReq, enabled bool) bool {
	if !enabled {
		return false
	}
	name := canonicalToolName(req.ToolName)
	return name == ToolSpawnSession || name == ToolHandOffToSession
}

// MatchOfferCard 报告统一审批队列中的请求卡是否应由 spawncards 另开会话询问卡承接渲染。
func MatchOfferCard(req stateplugins.RequestCardReq, enabled bool) bool {
	if !enabled {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(req.Kind), string(statewf.RequestKindOffer)) {
		return true
	}
	return canonicalToolName(req.ToolName) == ToolSpawnSession
}

func canonicalToolName(raw string) string {
	name := strings.TrimSpace(raw)
	if idx := strings.LastIndex(name, "/"); idx >= 0 {
		name = name[idx+1:]
	}
	return strings.TrimSpace(name)
}

func decodeProposalDetails(raw json.RawMessage) (collabdata.SpawnProposalView, bool) {
	if len(raw) == 0 {
		return collabdata.SpawnProposalView{}, false
	}
	var out collabdata.SpawnProposalView
	if err := json.Unmarshal(raw, &out); err != nil {
		return collabdata.SpawnProposalView{}, false
	}
	out.Status = collabdata.NormalizeProposalStatus(string(out.Status))
	out.ThinkingEffort = modelpicker.NormalizeThinkingEffort(out.ThinkingEffort)
	return out, true
}

func decodeOfferPayload(raw json.RawMessage) (collabdata.OfferView, bool) {
	if len(raw) == 0 {
		return collabdata.OfferView{}, false
	}
	var out collabdata.OfferView
	if err := json.Unmarshal(raw, &out); err != nil {
		return collabdata.OfferView{}, false
	}
	out.Status = collabdata.NormalizeProposalStatus(string(out.Status))
	out.ThinkingEffort = modelpicker.NormalizeThinkingEffort(out.ThinkingEffort)
	return out, true
}

func hydrateInitialProposal(spec ToolCardSpec, host Host, isHandOff bool) collabdata.SpawnProposalView {
	sid := strings.TrimSpace(spec.SessionID)
	cid := strings.TrimSpace(spec.CallID)
	var base collabdata.SpawnProposalView
	if det, ok := decodeProposalDetails(spec.Details); ok {
		base = det
	}
	pid := cmp.Or(strings.TrimSpace(base.ProposalID), cid)
	if host.ProposalView != nil && pid != "" {
		if live, ok := host.ProposalView(sid, pid); ok {
			base = mergeProposalView(base, live)
		}
	}
	preview := collabdata.ExtractStreamedPreview(spec.Input, spec.Partial)
	base.ProposalID = cmp.Or(strings.TrimSpace(base.ProposalID), cid)
	base.CallID = cmp.Or(strings.TrimSpace(base.CallID), cid)
	base.OriginSessionID = cmp.Or(strings.TrimSpace(base.OriginSessionID), sid)
	base.Title = cmp.Or(strings.TrimSpace(base.Title), preview.Title)
	base.Summary = cmp.Or(strings.TrimSpace(base.Summary), preview.Description)
	base.Prompt = cmp.Or(strings.TrimSpace(base.Prompt), preview.Prompt)
	base.Initiation = cmp.Or(strings.TrimSpace(base.Initiation), preview.Initiation)
	base.IsHandOff = base.IsHandOff || isHandOff
	return base
}

func mergeProposalView(base, patch collabdata.SpawnProposalView) collabdata.SpawnProposalView {
	out := base
	out.ProposalID = cmp.Or(strings.TrimSpace(patch.ProposalID), base.ProposalID)
	out.CallID = cmp.Or(strings.TrimSpace(patch.CallID), base.CallID)
	out.Initiation = cmp.Or(strings.TrimSpace(patch.Initiation), base.Initiation)
	out.Title = cmp.Or(strings.TrimSpace(patch.Title), base.Title)
	out.Prompt = cmp.Or(strings.TrimSpace(patch.Prompt), base.Prompt)
	out.Background = cmp.Or(strings.TrimSpace(patch.Background), base.Background)
	out.Summary = cmp.Or(strings.TrimSpace(patch.Summary), base.Summary)
	out.Context = cmp.Or(strings.TrimSpace(patch.Context), base.Context)
	out.Name = cmp.Or(strings.TrimSpace(patch.Name), base.Name)
	out.OriginSessionID = cmp.Or(strings.TrimSpace(patch.OriginSessionID), base.OriginSessionID)
	out.StartedSessionID = cmp.Or(strings.TrimSpace(patch.StartedSessionID), base.StartedSessionID)
	out.WorktreePath = cmp.Or(strings.TrimSpace(patch.WorktreePath), base.WorktreePath)
	out.WorktreeBranch = cmp.Or(strings.TrimSpace(patch.WorktreeBranch), base.WorktreeBranch)
	if patch.CreatedAt > 0 {
		out.CreatedAt = patch.CreatedAt
	}
	if patch.Status != "" {
		out.Status = collabdata.NormalizeProposalStatus(string(patch.Status))
	}
	out.UseWorktree = patch.UseWorktree
	if strings.TrimSpace(patch.Model) != "" {
		out.Model = strings.TrimSpace(patch.Model)
	}
	if strings.TrimSpace(patch.ThinkingEffort) != "" {
		out.ThinkingEffort = modelpicker.NormalizeThinkingEffort(patch.ThinkingEffort)
	}
	if patch.WorktreeSupported != nil {
		b := *patch.WorktreeSupported
		out.WorktreeSupported = &b
	}
	out.ErrorText = strings.TrimSpace(patch.ErrorText)
	out.StartedStatus = strings.TrimSpace(patch.StartedStatus)
	out.IsHandOff = base.IsHandOff || patch.IsHandOff
	return out
}

func strPtr(v string) *string { return &v }
