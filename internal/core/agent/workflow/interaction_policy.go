// interaction_policy.go 实现统一回合末交互资格矩阵（InteractionPolicy）与交互生命周期状态机，
// 供提示词编译器、工具暴露、回复落盘解析与 UI 卡片渲染共用单一事实源。
package workflow

import "strings"

// InteractionKind 标识 Plume 统一交互协议支持的五类交互形态。
type InteractionKind string

// 回合内/回合末交互形态常量。
const (
	InteractionAskUser      InteractionKind = "ask_user"
	InteractionSubmitPlan   InteractionKind = "submit_plan"
	InteractionChoices      InteractionKind = "choices"
	InteractionFollowup     InteractionKind = "followup"
	InteractionNativeAction InteractionKind = "native_action"
)

// InteractionPolicyInput 汇总由五维 ExecutionState 推导交互资格所需的权威会话与角色维度。
type InteractionPolicyInput struct {
	IsTopLevel        bool
	IsolatedContext   bool
	Stewarded         bool
	PlanMode          bool
	EffectiveReadOnly bool
	NativeUIEnabled   bool
	Unattended        bool     // 定时任务或后台无人值守轮次：关闭全部人机交互形态
	RoleAllowed       []string // 源自 RoleBinding.Interactions；为空表示遵循场景默认资格矩阵
}

// InteractionPolicy 描述当前会话与角色组合下各类交互的权威开放资格。
type InteractionPolicy struct {
	AllowAskUser      bool
	AllowSubmitPlan   bool
	AllowChoices      bool
	AllowFollowup     bool
	AllowNativeAction bool
}

// Allows 报告指定交互形态在当前策略下是否允许启用。
func (p InteractionPolicy) Allows(kind InteractionKind) bool {
	switch kind {
	case InteractionAskUser:
		return p.AllowAskUser
	case InteractionSubmitPlan:
		return p.AllowSubmitPlan
	case InteractionChoices:
		return p.AllowChoices
	case InteractionFollowup:
		return p.AllowFollowup
	case InteractionNativeAction:
		return p.AllowNativeAction
	default:
		return false
	}
}

// ResolveInteractionPolicy 按统一场景资格矩阵计算默认交互上限，并在 RoleAllowed 非空时执行单向交集收紧：
// - 无人值守（Unattended）：关闭 ask_user / submit_plan / choices / followup / native_action；
// - 普通顶层非隔离非代管会话：开放 ask_user / choices / followup / native_action（需 NativeUIEnabled）；
// - 顶层 PlanMode：开放 ask_user 与 submit_plan，关闭 choices 与 followup 防干扰计划审批；
// - 子会话、侧聊、代管、隔离会话：默认关闭 choices / followup / submit_plan / native_action。
func ResolveInteractionPolicy(in InteractionPolicyInput) InteractionPolicy {
	// 因为无人值守轮次没有真人在场响应，所以源头关闭全部人机交互形态。
	if in.Unattended {
		return InteractionPolicy{}
	}
	pol := InteractionPolicy{
		AllowAskUser: true,
	}
	if in.IsTopLevel && !in.IsolatedContext {
		if in.PlanMode {
			pol.AllowSubmitPlan = true
		} else if !in.Stewarded && !in.EffectiveReadOnly {
			pol.AllowChoices = true
			pol.AllowFollowup = true
			pol.AllowNativeAction = in.NativeUIEnabled
		}
	}
	if len(in.RoleAllowed) == 0 {
		return pol
	}
	allowed := make(map[InteractionKind]bool, len(in.RoleAllowed))
	for _, raw := range in.RoleAllowed {
		if k := InteractionKind(strings.ToLower(strings.TrimSpace(raw))); k != "" {
			allowed[k] = true
		}
	}
	pol.AllowAskUser = pol.AllowAskUser && allowed[InteractionAskUser]
	pol.AllowSubmitPlan = pol.AllowSubmitPlan && allowed[InteractionSubmitPlan]
	pol.AllowChoices = pol.AllowChoices && allowed[InteractionChoices]
	pol.AllowFollowup = pol.AllowFollowup && allowed[InteractionFollowup]
	pol.AllowNativeAction = pol.AllowNativeAction && allowed[InteractionNativeAction]
	return pol
}

// InteractionState 表示单条交互卡片或阻塞交互请求的统一生命周期状态。
type InteractionState string

// 交互生命周期状态常量。
const (
	InteractionPending    InteractionState = "pending"
	InteractionResolved   InteractionState = "resolved"
	InteractionSuperseded InteractionState = "superseded"
	InteractionCancelled  InteractionState = "cancelled"
	InteractionExpired    InteractionState = "expired"
)

// IsTerminal 报告交互状态是否已进入不可逆终态。
func (s InteractionState) IsTerminal() bool {
	return s != InteractionPending
}

// TransitionInteraction 按单调终态规则推进交互生命周期，已进入终态的交互绝不可倒退或重复结算。
func TransitionInteraction(cur, next InteractionState) (InteractionState, bool) {
	if cur == "" {
		cur = InteractionPending
	}
	if cur.IsTerminal() || next == "" || next == cur {
		return cur, false
	}
	switch next {
	case InteractionResolved, InteractionSuperseded, InteractionCancelled, InteractionExpired:
		return next, true
	default:
		return cur, false
	}
}
