// stale.go 实现超长/被拒请求的两级临时收起（Withhold / Undo）与供应商超长错误识别（始终保留所有 image 块）。
package compaction

import (
	"fmt"
	"sort"
	"strings"

	"plume/internal/core/llm"
)

const (
	// WithholdMinBytes 单条工具输出至少超过 2 KiB 才纳入超长临时收起候选。
	WithholdMinBytes = 2048
)

// OverflowState 追踪单步模型请求上下文超长时的两级恢复状态：
//   - Stage 0：未触发；
//   - Stage 1：已完成第 1 级强制压缩并准备重发；
//   - Stage 2：已完成第 2 级临时收起大工具结果并重发，若重发仍失败需按 AddedWithheld 撤销。
type OverflowState struct {
	Stage         int
	AddedWithheld []string
}

// Reset 在请求成功接受后清零本步超长恢复状态。
func (s *OverflowState) Reset() {
	if s == nil {
		return
	}
	s.Stage = 0
	s.AddedWithheld = nil
}

// ApplyWithheld 在发往模型的请求副本中，将 withheldIDs 集合内的工具结果正文替换为简短占位提示，
// 同时完整保留所有 image 块；绝不修改磁盘原始记录。
func ApplyWithheld(messages []llm.Message, withheldIDs []string) []llm.Message {
	if len(messages) == 0 || len(withheldIDs) == 0 {
		return messages
	}
	set := make(map[string]bool, len(withheldIDs))
	for _, id := range withheldIDs {
		if id != "" {
			set[id] = true
		}
	}
	var out []llm.Message
	for i, msg := range messages {
		if !msg.IsToolResultOnly() {
			continue
		}
		var copied []llm.Content
		for j, part := range msg.Content {
			if part.Type != "tool_result" || !set[part.ToolUseID] {
				continue
			}
			if out == nil {
				out = make([]llm.Message, len(messages))
				copy(out, messages)
			}
			if copied == nil {
				copied = make([]llm.Content, len(msg.Content))
				copy(copied, msg.Content)
			}
			copied[j].Result = fmt.Sprintf("[Large tool output temporarily withheld (%d chars) to fit model context limit; re-read if needed.]", len(part.Result))
			// 始终保留图片块。
		}
		if copied != nil {
			out[i].Content = copied
		}
	}
	if out == nil {
		return messages
	}
	return out
}

// PickWithholdCandidates 在发生上下文超长或请求被拒时，挑选体积最大的旧工具输出作为临时收起候选（兼容旧调用）。
func PickWithholdCandidates(messages []llm.Message, already []string) []string {
	return pickWithholdRange(messages, 0, max(0, len(messages)-2), already, true)
}

// PickWithholdCandidatesSinceModel 在第 1 级强制压缩后仍超长时，挑选「同一个模型上一次成功接受请求之后进来的大工具结果」；
// 若用户更换了模型（或此前尚无同一模型成功接受的回复），则整段 history 都纳入候选范围。
func PickWithholdCandidatesSinceModel(messages []llm.Message, providerID, modelID string, already []string) []string {
	startIdx := 0
	curProvider := strings.TrimSpace(providerID)
	curModel := strings.TrimSpace(modelID)
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if m.Role != llm.RoleAssistant || m.Synthetic {
			continue
		}
		if m.StopReason == llm.StopError || m.StopReason == llm.StopAborted || strings.TrimSpace(m.ErrorMessage) != "" {
			continue
		}
		if isSameAcceptedModel(m.Provider, m.Model, curProvider, curModel) {
			startIdx = i + 1
		} else {
			startIdx = 0
		}
		break
	}
	return pickWithholdRange(messages, startIdx, len(messages), already, false)
}

func isSameAcceptedModel(msgProvider, msgModel, curProvider, curModel string) bool {
	mp := strings.TrimSpace(msgProvider)
	mm := strings.TrimSpace(msgModel)
	if curModel == "" || mm == "" || curModel != mm {
		return false
	}
	if curProvider != "" && mp != "" && curProvider != mp {
		return false
	}
	return true
}

func pickWithholdRange(messages []llm.Message, startIdx, endIdx int, already []string, halfCap bool) []string {
	if startIdx < 0 {
		startIdx = 0
	}
	if endIdx > len(messages) {
		endIdx = len(messages)
	}
	if startIdx >= endIdx {
		return nil
	}
	existing := make(map[string]bool, len(already))
	for _, id := range already {
		existing[id] = true
	}
	type cand struct {
		id   string
		size int
	}
	var cands []cand
	for i := startIdx; i < endIdx; i++ {
		if !messages[i].IsToolResultOnly() {
			continue
		}
		for _, part := range messages[i].Content {
			if part.Type == "tool_result" && part.ToolUseID != "" && !existing[part.ToolUseID] && len(part.Result) >= WithholdMinBytes {
				cands = append(cands, cand{id: part.ToolUseID, size: len(part.Result)})
			}
		}
	}
	if len(cands) == 0 {
		return nil
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].size > cands[j].size })
	take := len(cands)
	if halfCap {
		take = max(1, (len(cands)+1)/2)
		if take > 8 {
			take = 8
		}
	}
	added := make([]string, 0, take)
	for i := 0; i < take; i++ {
		added = append(added, cands[i].id)
	}
	return added
}

// RemoveWithheld 从现有收起列表中撤销指定 ID（用于第 2 级收起后重发仍失败时的安全回滚）。
func RemoveWithheld(cur, remove []string) []string {
	if len(cur) == 0 || len(remove) == 0 {
		return cur
	}
	drop := make(map[string]bool, len(remove))
	for _, id := range remove {
		drop[id] = true
	}
	var out []string
	for _, id := range cur {
		if !drop[id] {
			out = append(out, id)
		}
	}
	return out
}

// IsContextOverflowError 识别常见 LLM 供应商返回的上下文窗口超长 / 请求体过大错误。
func IsContextOverflowError(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	for _, needle := range []string{
		"context_length_exceeded",
		"context length",
		"prompt is too long",
		"too many tokens",
		"maximum context",
		"token limit",
		"request too large",
		"exceeds the model",
		"input is too long",
	} {
		if strings.Contains(s, needle) {
			return true
		}
	}
	return false
}
