// tools_date.go 实现 4 组确定性工具排序以及消息流 <env> 日期外置注入。
package prompt

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"plume/internal/core/llm"
)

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
		text := fmt.Sprintf("<env>\nToday is %s (%s, %s). This is environment metadata, not a user request.\n</env>",
			date, ts.Weekday().String(), formatUTCOffset(ts))
		out = append(out, llm.Message{
			Role:      llm.RoleUser,
			Content:   []llm.Content{{Type: "text", Text: text}},
			Timestamp: m.Timestamp,
			Synthetic: true,
		})
	}
	return out
}

func formatUTCOffset(ts time.Time) string {
	if _, offset := ts.Zone(); offset == 0 {
		return "UTC"
	}
	return ts.Format("UTC-07:00")
}
