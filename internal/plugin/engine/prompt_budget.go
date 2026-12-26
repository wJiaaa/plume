// prompt_budget.go 实现外部引擎 60 KiB 系统提示词增量优先级编译裁剪、工作区撤回通知构造与 UTF-8 安全字节截断。
package engine

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"plume/internal/core/agent"
)

const (
	// MaxSystemPromptAppendBytes 是宿主向外部引擎透传的会话级静态系统提示词增量字节上限。
	MaxSystemPromptAppendBytes = 60 * 1024
	// MaxTurnContextBytes 是宿主向外部引擎透传的单回合动态上下文字节上限。
	MaxTurnContextBytes = 60 * 1024
	// MaxBriefingBytes 是交接摘要的字节上限。
	MaxBriefingBytes      = 64 * 1024
	maxBriefingEntryBytes = 2048
	maxBriefingEntries    = 40
	maxDirtyNoticePaths   = 64

	promptPriorityMandatory = 0
	promptPriorityCore      = 1
	promptPriorityTools     = 2
	promptPrioritySecondary = 3
)

type systemPromptBlock struct {
	key      string
	priority int
	order    int
	text     string
	atomic   bool
}

// AppendSystemPromptBlock 将非空附加段拼入外部引擎系统提示词增量并执行 UTF-8 字节上限裁切。
func AppendSystemPromptBlock(base, extra string) string {
	extra = strings.TrimSpace(extra)
	if extra == "" {
		return base
	}
	if strings.TrimSpace(base) == "" {
		return TruncateUTF8ByBytes(extra, MaxSystemPromptAppendBytes, "\n...[truncated]")
	}
	return TruncateUTF8ByBytes(base+"\n\n"+extra, MaxSystemPromptAppendBytes, "\n...[truncated]")
}

// compileSystemPromptBlocks 在 maxBytes 预算内按优先级（P0 强制边界与撤回通知 > P1 核心提示词 > P2 MCP 工具 > P3 面板状态）
// 编译外部引擎 SystemPromptAppend，并准确返回实际编入结果的块键集合。
// 标记为 atomic 的块要么完整保留、要么彻底不纳入，绝不截断半个标签或误报送达。
func compileSystemPromptBlocks(blocks []systemPromptBlock, maxBytes int) (string, map[string]bool) {
	included := make(map[string]bool, len(blocks))
	if maxBytes <= 0 || len(blocks) == 0 {
		return "", included
	}
	clean := make([]systemPromptBlock, 0, len(blocks))
	totalBytes := 0
	for _, b := range blocks {
		text := strings.TrimSpace(b.text)
		if text == "" {
			continue
		}
		b.text = text
		if len(clean) > 0 {
			totalBytes += 2
		}
		totalBytes += len(text)
		clean = append(clean, b)
	}
	if len(clean) == 0 {
		return "", included
	}
	if totalBytes <= maxBytes {
		slices.SortFunc(clean, func(a, b systemPromptBlock) int {
			return cmp.Compare(a.order, b.order)
		})
		parts := make([]string, 0, len(clean))
		for _, b := range clean {
			parts = append(parts, b.text)
			if b.key != "" {
				included[b.key] = true
			}
		}
		return strings.Join(parts, "\n\n"), included
	}

	byPriority := slices.Clone(clean)
	slices.SortFunc(byPriority, func(a, b systemPromptBlock) int {
		if a.priority != b.priority {
			return cmp.Compare(a.priority, b.priority)
		}
		return cmp.Compare(a.order, b.order)
	})

	const truncSuffix = "\n...[truncated]"
	remaining := maxBytes
	kept := make([]systemPromptBlock, 0, len(byPriority))
	for _, b := range byPriority {
		sep := 0
		if len(kept) > 0 {
			sep = 2
		}
		avail := remaining - sep
		if avail <= 0 {
			continue
		}
		if len(b.text) <= avail {
			remaining -= sep + len(b.text)
			kept = append(kept, b)
			if b.key != "" {
				included[b.key] = true
			}
			continue
		}
		if b.atomic {
			// 原子通知块（如 <workspace_reverted_notice>）在预算不足以完整容纳时绝不半截截断，
			// 且不标记为已编入，以便调用方保留未确认水位留待下轮投递。
			continue
		}
		if avail <= len(truncSuffix) {
			continue
		}
		b.text = TruncateUTF8ByBytes(b.text, avail, truncSuffix)
		remaining -= sep + len(b.text)
		kept = append(kept, b)
		if b.key != "" {
			included[b.key] = true
		}
	}
	if len(kept) == 0 {
		return "", included
	}
	slices.SortFunc(kept, func(a, b systemPromptBlock) int {
		return cmp.Compare(a.order, b.order)
	})
	parts := make([]string, 0, len(kept))
	for _, b := range kept {
		parts = append(parts, b.text)
	}
	return strings.Join(parts, "\n\n"), included
}

type externalPromptInput struct {
	corePrompt      string
	mcpToolsNote    string
	turnEvents      string
	promptSubmit    string
	panelContext    string
	interruptedPrev bool
	revertedNotice  string
}

type externalPromptOutput struct {
	systemPromptAppend   string
	turnContext          string
	dirtyNoticeDelivered bool
}

// compileExternalPromptChannels 将外部引擎上下文拆为「会话级稳定前缀 SystemPromptAppend」与
// 「单回合动态上下文 TurnContext」两条独立预算通道，避免面板状态、撤回/中断通知与 H2 事件污染模型前缀缓存。
func compileExternalPromptChannels(in externalPromptInput) externalPromptOutput {
	sysBlocks := []systemPromptBlock{
		{key: "core", priority: promptPriorityCore, order: 0, text: in.corePrompt},
		{key: "mcp_tools", priority: promptPriorityTools, order: 1, text: in.mcpToolsNote},
	}
	sysAppend, _ := compileSystemPromptBlocks(sysBlocks, MaxSystemPromptAppendBytes)

	turnBlocks := []systemPromptBlock{
		{key: "turn_events", priority: promptPriorityCore, order: 0, text: in.turnEvents},
		{key: "prompt_submit", priority: promptPriorityCore, order: 1, text: in.promptSubmit},
		{key: "panel_context", priority: promptPrioritySecondary, order: 2, text: in.panelContext},
	}
	if in.interruptedPrev {
		turnBlocks = append(turnBlocks, systemPromptBlock{
			key: "interrupted_notice", priority: promptPriorityMandatory, order: 3,
			text: agent.InterruptedTurnNotice, atomic: true,
		})
	}
	if in.revertedNotice != "" {
		turnBlocks = append(turnBlocks, systemPromptBlock{
			key: "workspace_reverted_notice", priority: promptPriorityMandatory, order: 4,
			text: in.revertedNotice, atomic: true,
		})
	}
	turnCtx, included := compileSystemPromptBlocks(turnBlocks, MaxTurnContextBytes)
	return externalPromptOutput{
		systemPromptAppend:   sysAppend,
		turnContext:          turnCtx,
		dirtyNoticeDelivered: in.revertedNotice != "" && included["workspace_reverted_notice"],
	}
}

// BuildWorkspaceRevertedNotice 为工作区撤回或分支切换后的下一轮外部引擎生成标准 `<workspace_reverted_notice>` 提示块。
func BuildWorkspaceRevertedNotice(dirtyPaths []string) string {
	if len(dirtyPaths) == 0 {
		return ""
	}
	shown := dirtyPaths
	omitted := 0
	if len(shown) > maxDirtyNoticePaths {
		omitted = len(shown) - maxDirtyNoticePaths
		shown = shown[len(shown)-maxDirtyNoticePaths:]
	}
	var b strings.Builder
	b.WriteString("<workspace_reverted_notice>\n")
	b.WriteString("Workspace files were reverted or switched on disk since the previous turn. Re-read any affected files before making further assumptions or edits:\n")
	for _, p := range shown {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			b.WriteString("- ")
			b.WriteString(trimmed)
			b.WriteByte('\n')
		}
	}
	if omitted > 0 {
		fmt.Fprintf(&b, "- ... and %d earlier mutated paths\n", omitted)
	}
	b.WriteString("</workspace_reverted_notice>")
	return b.String()
}

// TruncateUTF8ByBytes 按字节上限安全截断 UTF-8 字符串，绝不破坏多字节字符边界。
func TruncateUTF8ByBytes(s string, maxBytes int, suffix string) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	limit := maxBytes - len(suffix)
	if limit <= 0 {
		limit = maxBytes
		suffix = ""
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + suffix
}
