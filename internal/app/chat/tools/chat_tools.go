// chat_tools.go 定义工具调用状态模型、流式 JSON 参数增量解析缓存与语义图标分类。
package tools

import (
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/ui/tokens/icons"
)

// chat_tools.go 对齐旧 Plume ToolGroup.tsx / ToolBody.tsx / call-words.ts / shell-reads.ts /
// streamed-arguments.ts / ApprovalFrame.tsx / ApprovalOverlay.tsx / PermissionPicker.tsx。

type ToolCallLabel struct {
	Verb    string
	Subject string
	Note    string
}

// countStreamedContentLines 轻量统计流式 write 参数 `"content"` 字段已写出的换行数（对齐 streamedLines）。
func CountStreamedContentLines(partial string) int {
	needle := `"content"`
	idx := strings.Index(partial, needle)
	if idx < 0 {
		return 0
	}
	rest := partial[idx+len(needle):]
	colon := strings.IndexByte(rest, ':')
	if colon < 0 {
		return 0
	}
	rest = strings.TrimLeft(rest[colon+1:], " \t\r\n")
	if len(rest) == 0 || rest[0] != '"' {
		return 0
	}
	lines := 1
	hasChar := false
	for i := 1; i < len(rest); i++ {
		ch := rest[i]
		if ch == '\\' && i+1 < len(rest) {
			next := rest[i+1]
			if next == 'n' {
				lines++
			}
			hasChar = true
			i++
			continue
		}
		if ch == '"' {
			break
		}
		hasChar = true
	}
	if !hasChar {
		return 0
	}
	return lines
}

// isUnclassifiedPendingTool 对齐 turn-blocks.ts unclassified：命令尚未出齐的 pending bash 暂缓上屏，防分类跳动。
func IsUnclassifiedPendingTool(tc *state.ToolCallEntry) bool {
	if tc == nil || !tc.Pending || tc.Done {
		return false
	}
	if tc.Name != "bash" {
		return false
	}
	return strings.TrimSpace(tc.EnsureParsedArgs().Command) == ""
}

// toolSemanticIcon 对齐旧 Plume tool-icons.tsx 的工具语义图标。
func ToolSemanticIcon(name string) *ui.SVG {
	switch name {
	case "read":
		return icons.FileText
	case "write":
		return icons.FilePlus
	case "edit":
		return icons.FileCode
	case "ls":
		return icons.FolderTree
	case "glob", "grep", "recall":
		return icons.Search
	case "bash":
		return icons.Terminal
	case "skin_studio_theme":
		return icons.Palette
	case "todo_write":
		return icons.List
	case "ask_user":
		return icons.Sparkles
	case "submit_plan":
		return icons.FileText
	default:
		return icons.Terminal
	}
}

// toolKindCategory 对齐旧 Plume tool-category.ts 的归类。
func toolKindCategory(name string, raw json.RawMessage) string {
	switch name {
	case "read", "ls", "glob", "grep", "recall":
		return "explore"
	case "write", "edit":
		return "files"
	case "bash":
		if agent.IsReadOnlyShellCommand(ExtractToolJSONString(raw, "command")) {
			return "explore"
		}
		return "terminal"
	default:
		return name
	}
}

// toolCategoryMerges 对齐旧 Plume turn-blocks.ts MERGES：连续的探索、改文件和终端调用合为同一工作流 Step。
func ToolCategoryMerges(cat string) bool {
	return cat == "explore" || cat == "files" || cat == "terminal"
}
