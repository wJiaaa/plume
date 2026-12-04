// tools_date.go 实现 4 组确定性工具排序、冻结工具表尾部追加合并以及消息流 <env> 日期外置注入。
package prompt

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"plume/internal/core/llm"
)

// MergeTools 保留冻结工具表中仍存活工具的原始顺序（更新为最新定义），新增工具严格追加到末尾以保护前缀缓存。
func MergeTools(frozen, current []llm.ToolDefinition) []llm.ToolDefinition {
	byName := make(map[string]llm.ToolDefinition, len(current))
	for _, t := range current {
		byName[t.Name] = t
	}
	out := make([]llm.ToolDefinition, 0, len(current))
	seen := make(map[string]bool, len(current))
	for _, old := range frozen {
		if latest, ok := byName[old.Name]; ok && !seen[old.Name] {
			out = append(out, latest)
			seen[old.Name] = true
		}
	}
	for _, cur := range current {
		if !seen[cur.Name] {
			out = append(out, cur)
			seen[cur.Name] = true
		}
	}
	return out
}

// SortTools 按确定性 4 组顺序排列工具定义：内置带 Kind -> 内置无 Kind -> 第三方非 MCP -> MCP。
func SortTools(defs []llm.ToolDefinition, metas map[string]ToolMeta) []llm.ToolDefinition {
	out := slices.Clone(defs)
	slices.SortStableFunc(out, func(a, b llm.ToolDefinition) int {
		ka := toolSortKeyOf(metas[a.Name])
		kb := toolSortKeyOf(metas[b.Name])
		if ka.group != kb.group {
			return ka.group - kb.group
		}
		if ka.kindRank != kb.kindRank {
			return ka.kindRank - kb.kindRank
		}
		if c := strings.Compare(ka.plugin, kb.plugin); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out
}

type toolSortKey struct {
	group    int
	kindRank int
	plugin   string
}

func toolSortKeyOf(m ToolMeta) toolSortKey {
	if m.Category == "mcp" {
		return toolSortKey{group: 3, kindRank: 99, plugin: m.Plugin}
	}
	if m.Builtin {
		if r, ok := kindRank(m.Kind); ok {
			return toolSortKey{group: 0, kindRank: r, plugin: m.Plugin}
		}
		return toolSortKey{group: 1, kindRank: 99, plugin: m.Plugin}
	}
	return toolSortKey{group: 2, kindRank: 99, plugin: m.Plugin}
}

func kindRank(k ToolKind) (int, bool) {
	switch k {
	case ToolKindView:
		return 0, true
	case ToolKindList:
		return 1, true
	case ToolKindFind:
		return 2, true
	case ToolKindSearch:
		return 3, true
	case ToolKindCreate:
		return 4, true
	case ToolKindModify:
		return 5, true
	case ToolKindCommand:
		return 6, true
	case ToolKindWatch:
		return 7, true
	case ToolKindJob:
		return 8, true
	default:
		return 99, false
	}
}

// WithEnvironmentDate 将日期从系统提示词外置到消息流：首条非工具结果用户消息及每次跨日真人消息后注入隐藏 <env> 提示。
func WithEnvironmentDate(messages []llm.Message, now time.Time) []llm.Message {
	if len(messages) == 0 {
		return nil
	}
	if now.IsZero() {
		now = time.Now()
	}
	out := make([]llm.Message, 0, len(messages)+2)
	firstAnchorSeen := false
	lastDate := ""

	for _, m := range messages {
		out = append(out, m)
		if m.Role != llm.RoleUser || m.IsToolResultOnly() {
			continue
		}
		isAnchor := !m.Synthetic
		if !firstAnchorSeen {
			firstAnchorSeen = true
			isAnchor = true
		}
		if !isAnchor {
			continue
		}
		ts := now
		if m.Timestamp > 0 {
			ts = time.UnixMilli(m.Timestamp).In(now.Location())
		}
		date := ts.Format("2006-01-02")
		if date == lastDate {
			continue
		}
		lastDate = date
		out = append(out, llm.Message{
			Role:      llm.RoleUser,
			Content:   []llm.Content{{Type: "text", Text: fmt.Sprintf("<env>\n今天是 %s。这是环境信息，不是用户的请求。\n</env>", date)}},
			Timestamp: m.Timestamp,
			Synthetic: true,
		})
	}
	return out
}
