// budget.go 定义上下文窗口预算分档（128k 分界线）、90% 自动压缩阈值与尾部保留窗口边界算法。
package compaction

import "plume/internal/core/llm"

const (
	// LargeWindowBoundary 区分大上下文窗口与小上下文窗口的分档线（128k tokens）。
	LargeWindowBoundary = 128_000
	// AutoCompactThresholdRatio 达到有效预算的 90% 时触发自动上下文压缩。
	AutoCompactThresholdRatio = 0.90
	// KeepTailRatio 压缩后默认保留尾部最近消息的预算比例（12%）。
	KeepTailRatio = 0.12
	// MinKeepTailMessages 压缩后至少保留的尾部消息条数。
	MinKeepTailMessages = 4
	// MinMessagesToCompact 总消息数不超过 6 条时不触发压缩（压缩收益为负）。
	MinMessagesToCompact = 6
)

// Budget 描述指定模型窗口的输入有效预算、自动压缩触发线与尾部保留预算。
type Budget struct {
	WindowTokens     int
	ReserveOutput    int
	EffectiveInput   int
	TriggerThreshold int
	KeepTailBudget   int
}

// ComputeBudget 按模型上下文窗口大小（128k 分档）计算安全输入预算与压缩阈值。
func ComputeBudget(windowTokens int) Budget {
	if windowTokens <= 0 {
		windowTokens = LargeWindowBoundary
	}
	var reserve int
	if windowTokens >= LargeWindowBoundary {
		reserve = min(16_384, windowTokens/8)
	} else {
		reserve = min(8_192, windowTokens/5)
	}
	eff := max(4096, windowTokens-reserve)
	trigger := int(float64(eff) * AutoCompactThresholdRatio)
	keep := max(4096, int(float64(eff)*KeepTailRatio))
	return Budget{
		WindowTokens:     windowTokens,
		ReserveOutput:    reserve,
		EffectiveInput:   eff,
		TriggerThreshold: trigger,
		KeepTailBudget:   keep,
	}
}

// ShouldAutoCompact 判断当前已用 token 与消息条数是否达到自动压缩条件。
func ShouldAutoCompact(usedTokens int, msgCount int, budget Budget) bool {
	if msgCount <= MinMessagesToCompact || budget.TriggerThreshold <= 0 {
		return false
	}
	return usedTokens >= budget.TriggerThreshold
}

// ChooseSplitIndex 计算压缩切分点 keptFrom（0..len(messages)）：
//   - 从末尾逆向累加直至覆盖 KeepTailBudget 且至少保留 MinKeepTailMessages 条；
//   - 保证不在 tool_use / tool_result 配对中间劈开（若 keptFrom 落在 tool_result 用户消息上，前移一步包含其配对的助手 tool_use）。
//   - 若无足够可退休的前缀消息（keptFrom <= 1 或总数 <= 6），返回 0 表示无需压缩。
func ChooseSplitIndex(messages []llm.Message, keepBudget int) int {
	n := len(messages)
	if n <= MinMessagesToCompact {
		return 0
	}
	if keepBudget <= 0 {
		keepBudget = 4096
	}
	keptTokens := 0
	keptCount := 0
	split := n
	for i := n - 1; i >= 0; i-- {
		keptTokens += EstimateMessageTokens(messages[i])
		keptCount++
		split = i
		if keptCount >= MinKeepTailMessages && keptTokens >= keepBudget {
			break
		}
	}
	// 防止停在纯 tool_result 或 RoleAssistant 上，避免切开 tool_use/tool_result 配对或与压缩头末尾 Assistant 拼接成两条连续 Assistant。
	for split > 0 && (messages[split].IsToolResultOnly() || messages[split].Role != llm.RoleUser) {
		split--
	}
	if split <= 1 {
		return 0
	}
	return split
}
