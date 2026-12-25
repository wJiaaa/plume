// native_actions.go 实现受控原生动作提案白名单注册表与点击瞬间二次鉴权、世代核验及幂等防重入守卫。
package workflow

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

// NativeActionProposal 描述模型在回复或原生 ui 块中提议的动作引用；模型输出提案绝不等于获得执行授权。
type NativeActionProposal struct {
	ProposalID string          `json:"proposalId"`
	Action     string          `json:"action"`
	SessionID  string          `json:"sessionId"`
	Epoch      uint64          `json:"epoch"`
	Payload    json.RawMessage `json:"payload,omitempty"`
}

// NativeActionPolicy 声明单个已注册受控原生动作的只读属性、强制审批要求与最低权限档位。
type NativeActionPolicy struct {
	Action           string
	ReadOnly         bool
	RequiresApproval bool
	MinPermission    string // "ask" | "auto" | "bypass"
}

// NativeActionCheckInput 汇总用户点击原生动作瞬间宿主重新核验所需的权威运行时状态。
type NativeActionCheckInput struct {
	Proposal          NativeActionProposal
	CurrentSessionID  string
	CurrentEpoch      uint64
	EffectiveReadOnly bool
	PermissionMode    string // "ask" | "auto" | "bypass"
	UserGesture       bool
}

// NativeActionCheckDecision 描述点击瞬间二次鉴权的最终裁决。
type NativeActionCheckDecision struct {
	Allowed       bool
	NeedsApproval bool
	Reason        string
}

// NativeActionRegistry 线程安全维护已注册原生动作白名单与一次性幂等执行去重表。
type NativeActionRegistry struct {
	mu       sync.RWMutex
	policies map[string]NativeActionPolicy
	claimed  map[string]bool
}

// NewNativeActionRegistry 构造空的受控原生动作注册表。
func NewNativeActionRegistry() *NativeActionRegistry {
	return &NativeActionRegistry{
		policies: make(map[string]NativeActionPolicy),
		claimed:  make(map[string]bool),
	}
}

// Register 向白名单登记受控原生动作策略；空动作名忽略。
func (r *NativeActionRegistry) Register(p NativeActionPolicy) {
	if r == nil {
		return
	}
	name := normalizeActionName(p.Action)
	if name == "" {
		return
	}
	p.Action = name
	r.mu.Lock()
	if r.policies == nil {
		r.policies = make(map[string]NativeActionPolicy)
	}
	r.policies[name] = p
	r.mu.Unlock()
}

// Lookup 查询指定动作是否在宿主或插件已注册白名单中。
func (r *NativeActionRegistry) Lookup(action string) (NativeActionPolicy, bool) {
	if r == nil {
		return NativeActionPolicy{}, false
	}
	name := normalizeActionName(action)
	if name == "" {
		return NativeActionPolicy{}, false
	}
	r.mu.RLock()
	p, ok := r.policies[name]
	r.mu.RUnlock()
	return p, ok
}

// EvaluateClick 在用户点击动作提案瞬间执行全链路二次核验：
// 必须具备真实用户手势、命中已注册白名单、会话 ID 与 ContextEpoch 一致、满足只读门控与权限档位；
// 对非只读或显式要求审批的动作在 ask/auto 档下强制标记 NeedsApproval=true。
func (r *NativeActionRegistry) EvaluateClick(in NativeActionCheckInput) NativeActionCheckDecision {
	if !in.UserGesture {
		return NativeActionCheckDecision{Reason: "native action requires an explicit user click gesture"}
	}
	action := normalizeActionName(in.Proposal.Action)
	if action == "" {
		return NativeActionCheckDecision{Reason: "native action name is empty"}
	}
	pol, ok := r.Lookup(action)
	if !ok {
		return NativeActionCheckDecision{Reason: fmt.Sprintf("native action %q is not in host allowlist", action)}
	}
	propSID := strings.TrimSpace(in.Proposal.SessionID)
	curSID := strings.TrimSpace(in.CurrentSessionID)
	if propSID == "" || curSID == "" || propSID != curSID {
		return NativeActionCheckDecision{Reason: "native action proposal session mismatch"}
	}
	if in.Proposal.Epoch != in.CurrentEpoch {
		return NativeActionCheckDecision{
			Reason: fmt.Sprintf("native action proposal expired: epoch %d != current %d", in.Proposal.Epoch, in.CurrentEpoch),
		}
	}
	if in.EffectiveReadOnly && !pol.ReadOnly {
		return NativeActionCheckDecision{Reason: fmt.Sprintf("native action %q is blocked in read-only mode", action)}
	}
	curPerm := normalizePermName(in.PermissionMode)
	minPerm := normalizePermName(pol.MinPermission)
	if minPerm != "" && permRank(curPerm) < permRank(minPerm) {
		return NativeActionCheckDecision{
			Reason: fmt.Sprintf("native action %q requires permission %q (current %q)", action, minPerm, curPerm),
		}
	}
	needsApproval := pol.RequiresApproval || (!pol.ReadOnly && curPerm != "bypass")
	return NativeActionCheckDecision{
		Allowed:       true,
		NeedsApproval: needsApproval,
	}
}

// ClaimIdempotent 原子认领提案 ID 的唯一执行权；重复点击同一 ProposalID 返回 false 防止重复执行。
func (r *NativeActionRegistry) ClaimIdempotent(proposalID string) bool {
	if r == nil {
		return false
	}
	id := strings.TrimSpace(proposalID)
	if id == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.claimed == nil {
		r.claimed = make(map[string]bool)
	}
	if r.claimed[id] {
		return false
	}
	r.claimed[id] = true
	return true
}

// ReleaseIdempotent 在审批拒绝或前置失败未真正执行时释放提案 ID 占坑，允许用户稍后重试。
func (r *NativeActionRegistry) ReleaseIdempotent(proposalID string) {
	if r == nil {
		return
	}
	id := strings.TrimSpace(proposalID)
	if id == "" {
		return
	}
	r.mu.Lock()
	delete(r.claimed, id)
	r.mu.Unlock()
}

func normalizeActionName(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

func normalizePermName(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "ask", "auto", "bypass":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return ""
	}
}

func permRank(perm string) int {
	switch perm {
	case "ask":
		return 1
	case "auto":
		return 2
	case "bypass":
		return 3
	default:
		return 1
	}
}
