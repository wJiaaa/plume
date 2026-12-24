// breakdown.go 计算上下文各来源分段（系统提示/项目指令/记忆/工具/MCP/子智能体/插件/技能/对话消息），并用累加取整缩放到实测总量。
package compaction

import (
	"math"
	"strings"
	"time"

	"plume/internal/core/llm"
	"plume/internal/core/session"
)

// SectionInput 供分解系统提示词段落与缓存归因所用的结构化轻量描述，直接承接 ContextPlan.PrefixSegments 元数据，避免反向依赖 prompt 包。
type SectionInput struct {
	ID       string
	Layer    string
	Category string
	Origin   string
	Text     string
}

// BreakdownInput 汇总一次请求构造时的各组成文本与工具定义。
type BreakdownInput struct {
	Sections      []SectionInput
	MemoryFiles   []session.MemoryFileToken
	BuiltinTools  []llm.ToolDefinition
	MCPTools      []llm.ToolDefinition
	SubagentTools []llm.ToolDefinition
	PluginTools   []llm.ToolDefinition
	Messages      []llm.Message
	MeasuredTot   int
	Now           time.Time
}

// EstimateContext 计算上下文的各来源原始估算；若提供了模型实测总 token（MeasuredTot > 0），
// 使用累加取整缩放器（scaler）对齐各段及记忆文件，使总和严丝合缝等于实测总量，无四舍五入漂移。
func EstimateContext(in BreakdownInput) session.ContextEstimate {
	var est session.ContextEstimate
	if !in.Now.IsZero() {
		est.At = in.Now.UnixMilli()
	} else {
		est.At = time.Now().UnixMilli()
	}

	for _, sec := range in.Sections {
		tok := EstimateTextTokens(sec.Text)
		accumulateSectionTokens(&est, sec, tok)
	}
	est.Tools += EstimateToolsTokens(in.BuiltinTools)
	est.MCPTools += EstimateToolsTokens(in.MCPTools)
	est.Subagents += EstimateToolsTokens(in.SubagentTools)
	est.Plugins += EstimateToolsTokens(in.PluginTools)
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

	rawConventions, rawMemory := est.Conventions, est.Memory
	rawSum := est.SystemPrompt + est.Conventions + est.Memory + est.Tools + est.MCPTools + est.Subagents + est.Plugins + est.Skills + est.Messages
	if in.MeasuredTot > 0 && rawSum > 0 {
		vals := []int{est.SystemPrompt, est.Conventions, est.Memory, est.Tools, est.MCPTools, est.Subagents, est.Plugins, est.Skills, est.Messages}
		scaled := scaleWithCumulativeRounding(vals, in.MeasuredTot)
		est.SystemPrompt = scaled[0]
		est.Conventions = scaled[1]
		est.Memory = scaled[2]
		est.Tools = scaled[3]
		est.MCPTools = scaled[4]
		est.Subagents = scaled[5]
		est.Plugins = scaled[6]
		est.Skills = scaled[7]
		est.Messages = scaled[8]
		scaleMemoryFileTokens(est.MemoryFiles, rawConventions, est.Conventions, rawMemory, est.Memory)
	}
	return est
}

func accumulateSectionTokens(est *session.ContextEstimate, sec SectionInput, tok int) {
	if tok <= 0 {
		return
	}
	cat := strings.ToLower(strings.TrimSpace(sec.Category))
	id := strings.TrimSpace(sec.ID)
	origin := strings.ToLower(strings.TrimSpace(sec.Origin))
	switch {
	case cat == "conventions" ||
		origin == "project_authorized" ||
		id == "projectInstructions" ||
		strings.HasPrefix(id, "projectInstructions:") ||
		id == "project_instructions" ||
		strings.HasPrefix(id, "conventions"):
		est.Conventions += tok
	case cat == "memory" || origin == "memory" || id == "memory" || strings.HasPrefix(id, "memory:"):
		est.Memory += tok
	case cat == "skills" || id == "skills" || strings.HasPrefix(id, "skills:"):
		est.Skills += tok
	case cat == "mcp" || id == "mcp_deferred" || strings.HasPrefix(id, "mcp"):
		est.MCPTools += tok
	case cat == "subagents" || strings.HasPrefix(id, "subagent"):
		est.Subagents += tok
	case cat == "plugin" || origin == "plugin" || strings.HasPrefix(id, "plugin:"):
		est.Plugins += tok
	default:
		est.SystemPrompt += tok
	}
}

// scaleMemoryFileTokens 按父段缩放比例等比缩放每份记忆/项目指令文件 token，保证子项之和不超过所属分类。
func scaleMemoryFileTokens(files []session.MemoryFileToken, rawConv, scaledConv, rawMem, scaledMem int) {
	if len(files) == 0 {
		return
	}
	scaleGroup := func(kind string, rawSeg, scaledSeg int) {
		if rawSeg <= 0 {
			return
		}
		var idxs []int
		var rawVals []int
		rawFilesSum := 0
		for i, f := range files {
			k := f.Kind
			if k == "" {
				k = "conventions"
			}
			if k != kind {
				continue
			}
			idxs = append(idxs, i)
			rawVals = append(rawVals, f.Tokens)
			rawFilesSum += f.Tokens
		}
		if len(idxs) == 0 || rawFilesSum <= 0 {
			return
		}
		target := int(math.Round(float64(rawFilesSum) * float64(scaledSeg) / float64(rawSeg)))
		if target > scaledSeg {
			target = scaledSeg
		}
		scaled := scaleWithCumulativeRounding(rawVals, target)
		for pos, idx := range idxs {
			files[idx].Tokens = scaled[pos]
		}
	}
	scaleGroup("conventions", rawConv, scaledConv)
	scaleGroup("memory", rawMem, scaledMem)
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
