// chat_tools.go 定义工具调用状态模型、流式 JSON 参数增量解析缓存与语义图标分类。
package app

import (
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/agent"
)

// chat_tools.go 对齐旧 Plume ToolGroup.tsx / ToolBody.tsx / call-words.ts / shell-reads.ts /
// streamed-arguments.ts / ApprovalFrame.tsx / ApprovalOverlay.tsx / PermissionPicker.tsx。

type parsedToolArgs struct {
	valid       bool
	name        string
	pending     bool
	done        bool
	inputPtr    *byte
	inputLen    int
	partial     string
	effective   json.RawMessage
	category    string
	path        string
	command     string
	pattern     string
	description string
	offset      int
	hasOffset   bool
	limit       int
	hasLimit    bool
	bashSummary string
}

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
	parsedArgs     parsedToolArgs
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
	settleOnce  sync.Once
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

func (tc *toolCallEntry) ensureParsedArgs() *parsedToolArgs {
	p := &tc.parsedArgs
	var ptr *byte
	if len(tc.input) > 0 {
		ptr = &tc.input[0]
	}
	if p.valid && p.name == tc.name && p.pending == tc.pending && p.done == tc.done &&
		p.inputPtr == ptr && p.inputLen == len(tc.input) && p.partial == tc.partialInput {
		return p
	}
	var eff json.RawMessage
	if len(tc.input) > 0 {
		eff = tc.input
	} else if !tc.pending && strings.TrimSpace(tc.partialInput) != "" && json.Valid([]byte(tc.partialInput)) {
		eff = json.RawMessage(tc.partialInput)
	}
	next := parsedToolArgs{
		valid:     true,
		name:      tc.name,
		pending:   tc.pending,
		done:      tc.done,
		inputPtr:  ptr,
		inputLen:  len(tc.input),
		partial:   tc.partialInput,
		effective: eff,
	}
	var effCmd string
	if len(eff) > 0 {
		var m map[string]any
		if json.Unmarshal(eff, &m) == nil {
			if s, ok := m["path"].(string); ok {
				next.path = s
			}
			if s, ok := m["command"].(string); ok {
				effCmd = s
				next.command = s
			}
			if s, ok := m["pattern"].(string); ok {
				next.pattern = s
			}
			if s, ok := m["description"].(string); ok {
				next.description = s
			}
			if f, ok := m["offset"].(float64); ok {
				next.offset, next.hasOffset = int(f), true
			}
			if f, ok := m["limit"].(float64); ok {
				next.limit, next.hasLimit = int(f), true
			}
		}
	}
	// 对齐旧 Plume ToolCard.tsx writeDraft + streamed-arguments.ts：
	// 参数流式未收尾时仅 write 提前提取路径（配合行数统计），其余工具等参数落定（tc.input）再解析。
	if tc.name == "write" && tc.pending && !tc.done && tc.partialInput != "" && next.path == "" {
		next.path = extractStreamedJSONString(tc.partialInput, "path")
	}
	switch tc.name {
	case "read", "ls", "glob", "grep":
		next.category = "explore"
	case "write", "edit":
		next.category = "files"
	case "bash":
		if agent.IsReadOnlyShellCommand(effCmd) {
			next.category = "explore"
		} else {
			next.category = "terminal"
		}
		if cmd := strings.TrimSpace(next.command); cmd != "" {
			if idx := strings.IndexByte(cmd, '\n'); idx >= 0 {
				cmd = cmd[:idx] + " …"
			}
			if r := []rune(cmd); len(r) > 60 {
				cmd = string(r[:60]) + "…"
			}
			next.bashSummary = cmd
		}
	default:
		next.category = tc.name
	}
	*p = next
	return p
}

func (tc *toolCallEntry) effectiveInput() json.RawMessage {
	if tc == nil {
		return nil
	}
	return tc.ensureParsedArgs().effective
}

func (tc *toolCallEntry) category() string {
	if tc == nil {
		return ""
	}
	return tc.ensureParsedArgs().category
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
	return strings.TrimSpace(tc.ensureParsedArgs().command) == ""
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
	case "skin_studio_theme":
		return iconPalette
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
		if agent.IsReadOnlyShellCommand(extractToolJSONString(raw, "command")) {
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
