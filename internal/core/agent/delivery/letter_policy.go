// letter_policy.go 定义跨会话来信的两档权限对等入站策略（Mode Parity）与纯函数裁决器 DecideInbound。
// 核心入口：InboundPolicy、InboundVerdict、NormalizeInboundPolicy、DecideInbound。
package delivery

import "strings"

const (
	// PeerLetterApprovalTool 标识跨会话来信待人审卡片在 AgentRuntime.Approvals 中的固定工具名。
	PeerLetterApprovalTool = "plume.sessions/peer_letter"
	// MaxPendingLettersPerRecipient 限制单个收件会话同时处于未决态（queued + awaiting + held）的来信上限。
	MaxPendingLettersPerRecipient = 200
)

// InboundPolicy 控制会话接收跨会话来信的入站放行策略。
type InboundPolicy string

const (
	// InboundPolicyDefault 表示默认入站策略（等价于 InboundPolicyModeParity）。
	InboundPolicyDefault InboundPolicy = ""
	// InboundPolicyModeParity 默认两档权限对等策略：非 bypass 发往 bypass 扣留人工确认，其余放行。
	InboundPolicyModeParity InboundPolicy = "mode_parity"
	// InboundPolicyHold 一律扣留来信进入人工审批队列（awaiting）。
	InboundPolicyHold InboundPolicy = "hold"
	// InboundPolicyRefuse 一律拒收跨会话来信（refused）。
	InboundPolicyRefuse InboundPolicy = "refuse"
)

// InboundVerdict 表示入站策略对单封跨会话来信的最终裁决动作。
type InboundVerdict uint8

const (
	// VerdictQueue 允许来信入队等待投递。
	VerdictQueue InboundVerdict = iota
	// VerdictAwait 扣留来信进入人工审批池（awaiting），物理隔离于 Hub 调度队列之外。
	VerdictAwait
	// VerdictRefuse 直接拒收来信（refused）。
	VerdictRefuse
)

// String 返回入站裁决动作的可读名称。
func (v InboundVerdict) String() string {
	switch v {
	case VerdictQueue:
		return "queue"
	case VerdictAwait:
		return "await"
	case VerdictRefuse:
		return "refuse"
	default:
		return "unknown"
	}
}

// NormalizeInboundPolicy 规范化入站策略取值：空值归为 mode_parity，未知或已退役取值按 fail-closed 原则收紧为 hold。
func NormalizeInboundPolicy(raw string) InboundPolicy {
	switch InboundPolicy(strings.ToLower(strings.TrimSpace(raw))) {
	case InboundPolicyDefault, InboundPolicyModeParity:
		return InboundPolicyModeParity
	case InboundPolicyHold:
		return InboundPolicyHold
	case InboundPolicyRefuse:
		return InboundPolicyRefuse
	default:
		return InboundPolicyHold
	}
}

// DecideInbound 按入站策略与双端实时权限档位执行纯函数裁决，遵循 fail-closed 铁律：
//   - hold -> VerdictAwait；refuse -> VerdictRefuse；
//   - "" / mode_parity：未知/空 toMode 视同 "bypass"，未知/空 fromMode 视同 "ask"；
//     当 toMode == "bypass" 且 fromMode != "bypass" 时返回 VerdictAwait，其余返回 VerdictQueue。
func DecideInbound(policy InboundPolicy, fromMode, toMode string) InboundVerdict {
	switch NormalizeInboundPolicy(string(policy)) {
	case InboundPolicyRefuse:
		return VerdictRefuse
	case InboundPolicyHold:
		return VerdictAwait
	default:
		fromNorm := normalizePeerModeFailClosed(fromMode, "ask")
		toNorm := normalizePeerModeFailClosed(toMode, "bypass")
		if toNorm == "bypass" && fromNorm != "bypass" {
			return VerdictAwait
		}
		return VerdictQueue
	}
}

func normalizePeerModeFailClosed(mode, fallback string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "ask":
		return "ask"
	case "auto":
		return "auto"
	case "bypass":
		return "bypass"
	default:
		return fallback
	}
}
