// Package compaction 实现上下文 token 精确估算、多色来源分段、大输出溢出剪枝、两级超长恢复与四级降级压缩编排。
// token_estimate.go 提供中英混排与多模态图片的确定性 token 估算，对齐 Electron context-estimate 常量。
package compaction

import (
	"encoding/json"
	"math"
	"unicode/utf8"

	"plume/internal/core/llm"
)

const (
	// ASCIICharsPerToken 英文/ASCII 字符平均每 token 占用字符数。
	ASCIICharsPerToken = 3.5
	// ImageEquivalentTokens 单张图片折算的上下文 token 数（约 6000 / 3.5 ≈ 1714）。
	ImageEquivalentTokens = 1714
	// MessageFramingTokens 每条消息角色与协议包装开销估算。
	MessageFramingTokens = 8
)

// EstimateTextTokens 对纯文本按 ASCII=1/3.5、非 ASCII（中日韩等）=1.0 规则估算 token 数。
func EstimateTextTokens(s string) int {
	if s == "" {
		return 0
	}
	var asciiCount, nonASCIICount int
	for _, r := range s {
		if r < utf8.RuneSelf {
			asciiCount++
		} else {
			nonASCIICount++
		}
	}
	total := float64(asciiCount)/ASCIICharsPerToken + float64(nonASCIICount)
	return int(math.Ceil(total))
}

// EstimateContentTokens 估算单个多模态/工具内容块的 token 占用。
func EstimateContentTokens(part llm.Content) int {
	switch part.Type {
	case "text":
		return EstimateTextTokens(part.Text)
	case "thinking":
		return EstimateTextTokens(part.Thinking)
	case "image":
		return ImageEquivalentTokens
	case "tool_use":
		n := EstimateTextTokens(part.Name) + 6
		if len(part.Input) > 0 {
			n += EstimateTextTokens(string(part.Input))
		} else if part.RawInput != "" {
			n += EstimateTextTokens(part.RawInput)
		}
		return n
	case "tool_result":
		n := EstimateTextTokens(part.Result) + 6
		for _, img := range part.Images {
			n += EstimateContentTokens(img)
		}
		return n
	default:
		return EstimateTextTokens(part.Text)
	}
}

// EstimateMessageTokens 估算单条消息的上下文 token 占用。
func EstimateMessageTokens(m llm.Message) int {
	n := MessageFramingTokens
	for _, part := range m.Content {
		n += EstimateContentTokens(part)
	}
	return n
}

// EstimateMessagesTokens 汇总一组消息的上下文 token 总估算。
func EstimateMessagesTokens(messages []llm.Message) int {
	total := 0
	for _, m := range messages {
		total += EstimateMessageTokens(m)
	}
	return total
}

// EstimateToolsTokens 估算发往模型的工具 JSON Schema 定义列表所占用的 token。
func EstimateToolsTokens(defs []llm.ToolDefinition) int {
	if len(defs) == 0 {
		return 0
	}
	b, err := json.Marshal(defs)
	if err != nil {
		return len(defs) * 80
	}
	return EstimateTextTokens(string(b))
}

// ContextUsageSnapshot 描述当前会话最新已知上下文占用（优先取模型实测 Usage.Total + 后续新增估算）。
type ContextUsageSnapshot struct {
	UsedTokens int
	Measured   bool
	Input      int
	Output     int
	CacheRead  int
	CacheWrite int
}

// ComputeContextUsage 从当前生效窗口消息计算实时上下文占用（兼容无压缩边界的直接调用）。
func ComputeContextUsage(systemTokens, toolsTokens int, messages []llm.Message) ContextUsageSnapshot {
	return ComputeContextUsageAfter(systemTokens, toolsTokens, messages, 0)
}

// ComputeContextUsageAfter 在感知最新压缩时间戳的前提下计算实时上下文占用：
// 忽略早于或等于 compactedAtMs 的旧实测 Usage（防止压缩后保留尾部中的旧高额 Usage 误触发二次自动压缩）。
func ComputeContextUsageAfter(systemTokens, toolsTokens int, messages []llm.Message, compactedAtMs int64) ContextUsageSnapshot {
	lastIdx := -1
	var lastUsage *llm.Usage
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if m.Role != llm.RoleAssistant || m.Usage == nil || m.Usage.Total <= 0 {
			continue
		}
		if compactedAtMs > 0 {
			msgTs := m.FinishedAt
			if msgTs == 0 {
				msgTs = m.Timestamp
			}
			if msgTs == 0 || msgTs <= compactedAtMs {
				continue
			}
		}
		lastIdx = i
		lastUsage = m.Usage
		break
	}
	if lastUsage == nil {
		return ContextUsageSnapshot{
			UsedTokens: systemTokens + toolsTokens + EstimateMessagesTokens(messages),
			Measured:   false,
		}
	}
	used := lastUsage.Total
	for i := lastIdx + 1; i < len(messages); i++ {
		used += EstimateMessageTokens(messages[i])
	}
	return ContextUsageSnapshot{
		UsedTokens: used,
		Measured:   true,
		Input:      lastUsage.Input,
		Output:     lastUsage.Output,
		CacheRead:  lastUsage.CacheRead,
		CacheWrite: lastUsage.CacheWrite,
	}
}
