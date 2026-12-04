// breakdown.go 计算上下文 7 类来源分段（系统提示词/项目指令/记忆/工具/MCP/技能/对话消息），并用累加取整缩放到实测总量。
package compaction

import (
	"math"
	"strings"
	"time"

	"plume/internal/core/llm"
	"plume/internal/core/session"
)

// SectionInput 供分解系统提示词段落所用的轻量结构体，避免反向依赖 prompt 包。
type SectionInput struct {
	ID   string
	Text string
}

// BreakdownInput 汇总一次请求构造时的各组成文本与工具定义。
type BreakdownInput struct {
	Sections     []SectionInput
	MemoryFiles  []session.MemoryFileToken
	BuiltinTools []llm.ToolDefinition
	MCPTools     []llm.ToolDefinition
	Messages     []llm.Message
	MeasuredTot  int
	Now          time.Time
}

// EstimateContext 计算上下文的 7 段原始估算；若提供了模型实测总 token（MeasuredTot > 0），
// 使用累加取整缩放器（scaler）对齐各段使总和严丝合缝等于实测总量，无四舍五入漂移。
func EstimateContext(in BreakdownInput) session.ContextEstimate {
	var est session.ContextEstimate
	if !in.Now.IsZero() {
		est.At = in.Now.UnixMilli()
	} else {
		est.At = time.Now().UnixMilli()
	}

	for _, sec := range in.Sections {
		tok := EstimateTextTokens(sec.Text)
		switch {
		case sec.ID == "projectInstructions" || sec.ID == "project_instructions" || strings.HasPrefix(sec.ID, "conventions"):
			est.Conventions += tok
		case sec.ID == "memory" || strings.HasPrefix(sec.ID, "memory:"):
			est.Memory += tok
		case sec.ID == "skills" || strings.HasPrefix(sec.ID, "skills:"):
			est.Skills += tok
		default:
			est.SystemPrompt += tok
		}
	}
	est.Tools = EstimateToolsTokens(in.BuiltinTools)
	est.MCPTools = EstimateToolsTokens(in.MCPTools)
	est.Messages = EstimateMessagesTokens(in.Messages)
	if len(in.MemoryFiles) > 0 {
		est.MemoryFiles = make([]session.MemoryFileToken, len(in.MemoryFiles))
		copy(est.MemoryFiles, in.MemoryFiles)
		for i := range est.MemoryFiles {
			if est.MemoryFiles[i].Tokens <= 0 && est.MemoryFiles[i].Chars > 0 {
				est.MemoryFiles[i].Tokens = int(math.Ceil(float64(est.MemoryFiles[i].Chars) / ASCIICharsPerToken))
			}
		}
	}

	rawSum := est.SystemPrompt + est.Conventions + est.Memory + est.Tools + est.MCPTools + est.Skills + est.Messages
	if in.MeasuredTot > 0 && rawSum > 0 {
		vals := []int{est.SystemPrompt, est.Conventions, est.Memory, est.Tools, est.MCPTools, est.Skills, est.Messages}
		scaled := scaleWithCumulativeRounding(vals, in.MeasuredTot)
		est.SystemPrompt = scaled[0]
		est.Conventions = scaled[1]
		est.Memory = scaled[2]
		est.Tools = scaled[3]
		est.MCPTools = scaled[4]
		est.Skills = scaled[5]
		est.Messages = scaled[6]
	}
	return est
}

// scaleWithCumulativeRounding 使用累加误差分配法将一组非负估算值缩放到精确目标总和，保证所有非零段之和严格等于 target。
func scaleWithCumulativeRounding(raw []int, target int) []int {
	sum := 0
	for _, v := range raw {
		if v > 0 {
			sum += v
		}
	}
	out := make([]int, len(raw))
	if sum <= 0 || target <= 0 {
		return out
	}
	ratio := float64(target) / float64(sum)
	var cumRaw float64
	cumOut := 0
	for i, v := range raw {
		if v <= 0 {
			continue
		}
		cumRaw += float64(v) * ratio
		nextCum := int(math.Round(cumRaw))
		if nextCum > target {
			nextCum = target
		}
		delta := nextCum - cumOut
		if delta < 0 {
			delta = 0
		}
		out[i] = delta
		cumOut += delta
	}
	// 把极少数尾差补到最大非零段，确保 sum(out) == target。
	if diff := target - cumOut; diff != 0 {
		maxIdx := -1
		for i, v := range out {
			if maxIdx < 0 || v > out[maxIdx] {
				maxIdx = i
			}
		}
		if maxIdx >= 0 && out[maxIdx]+diff >= 0 {
			out[maxIdx] += diff
		}
	}
	return out
}
