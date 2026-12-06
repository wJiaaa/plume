// prune_rules.go 实现自动压缩阶段触发的四类定向剪枝规则，仅对压缩后保留的尾部消息按需落盘 artifact://。
package compaction

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"plume/internal/core/llm"
	"plume/internal/core/workspace/scratch"
)

type tailToolCall struct {
	name          string
	canonicalArgs string
	path          string
}

type tailToolResultRef struct {
	msgIdx       int
	partIdx      int
	toolUseID    string
	toolName     string
	path         string
	dupKey       string
	isError      bool
	hasImages    bool
	instructions bool
	result       string
}

// PruneForCompaction 在上下文压缩确定保留尾部边界后，对保留尾部（tail）内的工具结果执行四类定向剪枝：
//  1. 无内容结果（空搜索 / 空目录输出，已消费）；
//  2. 被后续同路径 read / write / edit 覆盖的旧工具结果；
//  3. 同工具名 + 同规范化参数 + 同输出的重复结果（保留最后一份，清空更早重复项）；
//  4. 超过 8 KiB（OldResultPruneLimitBytes）且已被后续助手消息消费的旧工具结果（落盘 artifact://）。
//
// 仅对传入的保留尾部 tail 生效并按需落盘 artifact://（被摘要替换的前段绝不落盘，不占 30 份配额）；
// 同时自动清理已脱离保留尾部的旧视图键，返回新的 views 映射与是否发生变化。
func PruneForCompaction(tail []llm.Message, store *scratch.ArtifactStore, sessionID string, existingViews map[string][]string) (map[string][]string, bool) {
	if len(tail) == 0 {
		if len(existingViews) == 0 {
			return existingViews, false
		}
		return nil, true
	}

	calls := collectTailToolCalls(tail)
	lastAssistantIdx := -1
	for i := len(tail) - 1; i >= 0; i-- {
		if tail[i].Role == llm.RoleAssistant {
			lastAssistantIdx = i
			break
		}
	}

	refs := collectTailToolResults(tail, calls)
	if len(refs) == 0 {
		if len(existingViews) == 0 {
			return existingViews, false
		}
		return nil, true
	}

	// 预扫描：记录每条文件路径最后一次成功 read/write/edit 的位置，以及每个重复指纹的最后一次位置。
	lastFileOpIdx := map[string]int{}
	lastFileOpTool := map[string]string{}
	lastDupIdx := map[string]int{}
	for idx, ref := range refs {
		if !ref.isError && ref.path != "" && isFilePathOverwriteTool(ref.toolName) {
			lastFileOpIdx[ref.path] = idx
			lastFileOpTool[ref.path] = ref.toolName
		}
		if ref.dupKey != "" {
			lastDupIdx[ref.dupKey] = idx
		}
	}

	nextViews := map[string][]string{}
	for idx, ref := range refs {
		if ref.toolUseID == "" {
			continue
		}
		consumed := ref.msgIdx < lastAssistantIdx

		// 规则 ②：被后续同路径 read / write / edit 覆盖的旧工具结果（优先于已有截断视图，直接清空）。
		if !ref.isError && ref.path != "" && isFilePathOverwriteTool(ref.toolName) {
			if laterIdx, ok := lastFileOpIdx[ref.path]; ok && laterIdx > idx {
				nextViews[ref.toolUseID] = []string{
					fmt.Sprintf("[Superseded by later %s on %s]", lastFileOpTool[ref.path], ref.path),
				}
				continue
			}
		}

		// 规则 ③：同工具名 + 同规范化参数 + 同输出的重复结果（清空更早副本，保留最后一次完整输出）。
		if ref.dupKey != "" && lastDupIdx[ref.dupKey] > idx {
			nextViews[ref.toolUseID] = []string{
				fmt.Sprintf("[Duplicate %s output cleared; identical result appears later in context]", ref.toolName),
			}
			continue
		}

		// 规则 ①：无内容结果（空搜索 / 空目录输出，仅清理已消费结果，保留图片块）。
		if consumed && !ref.isError && !ref.hasImages && isNoContentToolResult(ref.toolName, ref.result) {
			label := ref.toolName
			if label == "" {
				label = "tool"
			}
			nextViews[ref.toolUseID] = []string{
				fmt.Sprintf("[Cleared empty %s output]", label),
			}
			continue
		}

		// 技能说明书正文（details.instructions=true）全程豁免剪枝，且不沿用历史已截断视图。
		if ref.instructions {
			continue
		}

		// 若该条目已有持久化视图（例如此前按规则 ④ 剪枝过），直接沿用避免重复落盘 artifact://。
		if prev := existingViews[ref.toolUseID]; len(prev) > 0 {
			nextViews[ref.toolUseID] = append([]string(nil), prev...)
			continue
		}

		// 规则 ④：超过 8 KiB 的已消费旧结果，对保留尾部按需落盘 artifact:// 并保留头尾预览。
		if consumed && len(ref.result) > OldResultPruneLimitBytes {
			pruned := pruneSingleResult(store, sessionID, ref.toolName, ref.result)
			nextViews[ref.toolUseID] = []string{pruned}
		}
	}

	if len(nextViews) == 0 {
		nextViews = nil
	}
	return nextViews, !viewsEqual(existingViews, nextViews)
}

func collectTailToolCalls(tail []llm.Message) map[string]tailToolCall {
	calls := map[string]tailToolCall{}
	for _, msg := range tail {
		if msg.Role != llm.RoleAssistant {
			continue
		}
		for _, part := range msg.Content {
			if part.Type != "tool_use" || part.ID == "" {
				continue
			}
			name := strings.ToLower(strings.TrimSpace(part.Name))
			calls[part.ID] = tailToolCall{
				name:          name,
				canonicalArgs: canonicalJSONString(part.Input),
				path:          normalizePrunePath(extractPathArg(part.Input)),
			}
		}
	}
	return calls
}

func collectTailToolResults(tail []llm.Message, calls map[string]tailToolCall) []tailToolResultRef {
	var refs []tailToolResultRef
	for i, msg := range tail {
		if !msg.IsToolResultOnly() {
			continue
		}
		for j, part := range msg.Content {
			if part.Type != "tool_result" {
				continue
			}
			call, hasCall := calls[part.ToolUseID]
			toolName := strings.ToLower(strings.TrimSpace(part.Name))
			if toolName == "" && hasCall {
				toolName = call.name
			}
			dupKey := ""
			if hasCall && strings.TrimSpace(part.Result) != "" && len(part.Images) == 0 {
				errFlag := "ok"
				if part.IsError {
					errFlag = "err"
				}
				dupKey = toolName + "\x00" + call.canonicalArgs + "\x00" + errFlag + "\x00" + part.Result
			}
			refs = append(refs, tailToolResultRef{
				msgIdx:       i,
				partIdx:      j,
				toolUseID:    part.ToolUseID,
				toolName:     toolName,
				path:         call.path,
				dupKey:       dupKey,
				isError:      part.IsError,
				hasImages:    len(part.Images) > 0,
				instructions: IsInstructionDetails(part.Details),
				result:       part.Result,
			})
		}
	}
	return refs
}

// IsInstructionDetails 报告工具结果详情是否标记为技能说明书正文（details.instructions=true）。
// 带此标记的输出须在首次 FreshView 与后续旧结果剪枝中同步豁免截断。
func IsInstructionDetails(details json.RawMessage) bool {
	if len(details) == 0 {
		return false
	}
	var meta struct {
		Instructions bool `json:"instructions"`
	}
	return json.Unmarshal(details, &meta) == nil && meta.Instructions
}

func isFilePathOverwriteTool(toolName string) bool {
	switch toolName {
	case "read", "write", "edit":
		return true
	default:
		return false
	}
}

func normalizePrunePath(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	return filepath.ToSlash(filepath.Clean(trimmed))
}

func isNoContentToolResult(toolName, raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return true
	}
	lower := strings.ToLower(trimmed)
	// 目录/搜索类无内容标准输出（覆盖 Plume 内置 ls / grep / glob / recall 及常见英文输出）。
	switch lower {
	case "(empty directory)", "empty directory", "(empty)", "no matches", "no matches found", "0 matches", "no files found", "no results", "no results found":
		return true
	}
	if strings.HasPrefix(trimmed, "未找到匹配内容") ||
		strings.HasPrefix(trimmed, "未找到匹配的文件") ||
		(strings.HasPrefix(trimmed, "未在当前会话历史中找到与") && strings.HasSuffix(trimmed, "匹配的记录。")) {
		return true
	}
	switch toolName {
	case "grep", "glob", "ls", "find", "search", "recall":
		if strings.Contains(lower, "no matches found") || strings.Contains(lower, "0 matches") || strings.Contains(lower, "no files matched") {
			return true
		}
	}
	return false
}

func canonicalJSONString(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return "{}"
	}
	var v any
	if err := json.Unmarshal([]byte(trimmed), &v); err != nil {
		return trimmed
	}
	var b strings.Builder
	writeCanonicalJSON(&b, v)
	return b.String()
}

func writeCanonicalJSON(b *strings.Builder, v any) {
	switch val := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(val))
		for k := range val {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			kb, _ := json.Marshal(k)
			b.Write(kb)
			b.WriteByte(':')
			writeCanonicalJSON(b, val[k])
		}
		b.WriteByte('}')
	case []any:
		b.WriteByte('[')
		for i, item := range val {
			if i > 0 {
				b.WriteByte(',')
			}
			writeCanonicalJSON(b, item)
		}
		b.WriteByte(']')
	default:
		enc, _ := json.Marshal(val)
		b.Write(enc)
	}
}

func viewsEqual(a, b map[string][]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, av := range a {
		bv, ok := b[k]
		if !ok || len(av) != len(bv) {
			return false
		}
		for i := range av {
			if av[i] != bv[i] {
				return false
			}
		}
	}
	return true
}
