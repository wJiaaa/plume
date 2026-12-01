// 工具调用前端状态模型、权限档文案图标、流式参数解析与工具语义分类归并规则。
package main

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/agent"
)

// chat_tools.go 对齐旧 Plume ToolGroup.tsx / ToolBody.tsx / call-words.ts / shell-reads.ts /
// streamed-arguments.ts / ApprovalFrame.tsx / ApprovalOverlay.tsx / PermissionPicker.tsx。

type toolCallEntry struct {
	id             string
	name           string
	input          json.RawMessage
	partialInput   string
	pending        bool
	summary        string
	result         string
	liveOutput     string
	isError        bool
	status         string // "stopped" | "denied" | ""
	done           bool
	expanded       bool
	durationMs     int64
	startedAt      time.Time
	finishedAt     time.Time
	diffPath       string
	diffOld        string
	diffNew        string
	diffAdded      int
	diffRemoved    int
	diffTruncated  int
	diffState      *editor.DiffState
	diffFits       bool
	readEdState    *editor.State
	readEdFits     bool
	readEdParsed   bool
	readEdTailNote string
	copiedUntil    time.Time
	outCopiedUntil time.Time
}

// toolGroupMember 是聚合工具组内的单个成员：一次工具调用或穿插在其中的思考块。
type toolGroupMember struct {
	call         *toolCallEntry
	thinkingMsg  *chatMessage
	thinkingLive bool
}

type pendingApproval struct {
	req         agent.ApprovalRequest
	respCh      chan agent.ApprovalDecision
	diffState   *editor.DiffState
	diffFits    bool
	expiresAt   time.Time
	answering   bool
	copiedUntil time.Time
}

type toolCallLabel struct {
	verb    string
	subject string
	note    string
}

func (tc *toolCallEntry) isRealFailure() bool {
	return tc.done && tc.isError && tc.status != "stopped" && tc.status != "denied"
}

func (tc *toolCallEntry) effectiveInput() json.RawMessage {
	if len(tc.input) > 0 {
		return tc.input
	}
	if strings.TrimSpace(tc.partialInput) != "" && json.Valid([]byte(tc.partialInput)) {
		return json.RawMessage(tc.partialInput)
	}
	return nil
}

// extractStreamedJSONString 在不完整流式 JSON 中轻量提取指定 key 的已闭合字符串值（对齐 streamed-arguments.ts）。
func extractStreamedJSONString(partial, key string) string {
	if partial == "" || key == "" {
		return ""
	}
	needle := `"` + key + `"`
	idx := strings.Index(partial, needle)
	if idx < 0 {
		return ""
	}
	rest := partial[idx+len(needle):]
	colon := strings.IndexByte(rest, ':')
	if colon < 0 {
		return ""
	}
	rest = strings.TrimLeft(rest[colon+1:], " \t\r\n")
	if len(rest) == 0 || rest[0] != '"' {
		return ""
	}
	var out strings.Builder
	escaped := false
	for i := 1; i < len(rest); i++ {
		ch := rest[i]
		if escaped {
			switch ch {
			case 'n':
				out.WriteByte('\n')
			case 't':
				out.WriteByte('\t')
			case 'r':
				out.WriteByte('\r')
			case '"', '\\', '/':
				out.WriteByte(ch)
			default:
				out.WriteByte(ch)
			}
			escaped = false
			continue
		}
		if ch == '\\' {
			escaped = true
			continue
		}
		if ch == '"' {
			return out.String()
		}
		out.WriteByte(ch)
	}
	return ""
}

// countStreamedContentLines 轻量统计流式 write 参数 `"content"` 字段已写出的换行数（对齐 streamedLines）。
func countStreamedContentLines(partial string) int {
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
func isUnclassifiedPendingTool(tc *toolCallEntry) bool {
	if tc == nil || !tc.pending || tc.done {
		return false
	}
	if tc.name != "bash" {
		return false
	}
	cmd := extractToolJSONString(tc.effectiveInput(), "command")
	if cmd == "" {
		cmd = extractStreamedJSONString(tc.partialInput, "command")
	}
	return strings.TrimSpace(cmd) == ""
}

func permissionModeLabel(mode agent.PermissionMode) string {
	switch agent.NormalizePermissionMode(mode) {
	case agent.PermissionAsk:
		return "请求批准"
	case agent.PermissionFull:
		return "完全访问"
	default:
		return "帮我批准"
	}
}

func permissionModeDesc(mode agent.PermissionMode) string {
	switch agent.NormalizePermissionMode(mode) {
	case agent.PermissionAsk:
		return "编辑文件和运行会改动东西的命令时始终询问"
	case agent.PermissionFull:
		return "可不受限制地访问网络和你电脑上的任何文件"
	default:
		return "仅对检测到的风险操作请求批准"
	}
}

func permissionMenuIcon(mode agent.PermissionMode) *ui.SVG {
	switch agent.NormalizePermissionMode(mode) {
	case agent.PermissionAsk:
		return iconHand
	case agent.PermissionFull:
		return iconCircleAlert
	default:
		return iconSquareTerminal
	}
}

// toolSemanticIcon 对齐旧 Plume tool-icons.tsx 的工具语义图标。
func toolSemanticIcon(name string) *ui.SVG {
	switch name {
	case "read":
		return iconFileText
	case "write":
		return iconFilePlus
	case "edit":
		return iconFileCode
	case "ls":
		return iconFolderTree
	case "glob", "grep":
		return iconSearch
	case "bash":
		return iconTerminal
	default:
		return iconTerminal
	}
}

// toolKindCategory 对齐旧 Plume tool-category.ts 的归类。
func toolKindCategory(name string, raw json.RawMessage) string {
	switch name {
	case "read", "ls", "glob", "grep":
		return "explore"
	case "write", "edit":
		return "files"
	case "bash":
		if isReadOnlyShellCommand(extractToolJSONString(raw, "command")) {
			return "explore"
		}
		return "terminal"
	default:
		return name
	}
}

// toolCategoryMerges 对齐旧 Plume turn-blocks.ts MERGES：连续的探索、改文件和终端调用合为同一工作流 Step。
func toolCategoryMerges(cat string) bool {
	return cat == "explore" || cat == "files" || cat == "terminal"
}
