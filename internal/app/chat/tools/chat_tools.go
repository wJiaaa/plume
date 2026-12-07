// chat_tools.go 定义工具调用状态模型、流式 JSON 参数增量解析缓存与语义图标分类。
package tools

import (
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/infra/locales"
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
	case "bash_output":
		return icons.ListTodo
	case "monitor":
		return icons.Eye
	case "schedule_wakeup":
		return icons.AlarmClock
	case "cron_create", "cron_list", "cron_delete":
		return icons.Repeat
	case "skill":
		return icons.BookOpen
	case "web_search", "web_fetch":
		return icons.Globe
	case "mcp_search", "mcp_call":
		return icons.Plug
	case "learn":
		return icons.Brain
	case "lsp", "symbol":
		return icons.Code2
	case "skin_studio_theme":
		return icons.Palette
	case "todo_write":
		return icons.ListTodo
	case "ask_user":
		return icons.Sparkles
	case "submit_plan":
		return icons.FileText
	case "read_main_chat":
		return icons.MessagesSquare
	case "control_main":
		return icons.Sliders
	case "send_to_session":
		return icons.Send
	case "spawn_session":
		return icons.SquarePen
	case "hand_off_to_session":
		return icons.Forward
	case "dismiss_task":
		return icons.Undo2
	case "archive_session":
		return icons.Archive
	case "stop_subagent":
		return icons.UserX
	case "yield":
		return icons.CornerLeftUp
	case "bg_delivery":
		return icons.Terminal
	default:
		if strings.HasPrefix(name, "mcp__") {
			return icons.Plug
		}
		return icons.Terminal
	}
}

// ToolCategory 返回工具在对话流中的分组类别：symbol 并入 explore，连续 mcp_* 合为 mcp，后台/监视归入 terminal。
func ToolCategory(tc *state.ToolCallEntry) string {
	if tc == nil {
		return ""
	}
	return toolKindCategory(tc.Name, tc.EffectiveInput())
}

// toolKindCategory 对齐旧 Plume tool-category.ts 的归类。
func toolKindCategory(name string, raw json.RawMessage) string {
	switch name {
	case "read", "ls", "glob", "grep", "recall", "symbol":
		return "explore"
	case "write", "edit":
		return "files"
	case "bash", "bash_output", "monitor", "bg_delivery":
		if name == "bash" && agent.IsReadOnlyShellCommand(ExtractToolJSONString(raw, "command")) {
			return "explore"
		}
		return "terminal"
	case "web_search", "web_fetch":
		return "web"
	case "mcp_search", "mcp_call":
		return "mcp"
	default:
		if strings.HasPrefix(name, "mcp__") {
			return "mcp"
		}
		return name
	}
}

// ToolCategoryMerges 控制连续工具调用是否聚合为同一颗高质感工具胶囊：
// 除独立交互卡片（ask_user / submit_plan / todo_write / skin_studio_theme）外，
// 连续的联网搜索、网页抓取、文件探索、修改、终端命令与 MCP 调用统一顺滑聚合，避免堆叠多颗零散胶囊。
func ToolCategoryMerges(cat string) bool {
	switch cat {
	case "", "ask_user", "submit_plan", "todo_write", "skin_studio_theme":
		return false
	default:
		return true
	}
}

func toolDisplayNameFor(m locales.Messages, name string) string {
	switch name {
	case "read":
		return m.ToolVerbRead()
	case "write":
		return m.ToolVerbCreate()
	case "edit":
		return m.ToolVerbEdit()
	case "ls":
		return m.ToolVerbList()
	case "glob":
		return m.ToolFoundFiles()
	case "grep":
		return m.ToolVerbSearch()
	case "recall":
		return m.ToolVerbRecall()
	case "bash":
		return m.ToolVerbRun()
	case "bash_output":
		return m.ToolVerbBashOutput()
	case "monitor":
		return m.ToolVerbMonitor()
	case "schedule_wakeup":
		return m.ToolVerbScheduleWakeup()
	case "cron_create":
		return m.ToolVerbCronCreate()
	case "cron_list":
		return m.ToolVerbCronList()
	case "cron_delete":
		return m.ToolVerbCronDelete()
	case "skill":
		return m.ToolVerbSkill()
	case "web_search":
		return m.ToolVerbWebSearch()
	case "web_fetch":
		return m.ToolVerbWebFetch()
	case "mcp_search":
		return m.ToolVerbMCPSearch()
	case "mcp_call":
		return m.ToolVerbMCPCall()
	case "learn":
		return m.ToolVerbLearn()
	case "lsp":
		return m.ToolVerbLSP()
	case "symbol":
		return m.ToolVerbSymbol()
	case "skin_studio_theme":
		return m.SkinStudioToolVerb()
	case "todo_write":
		return m.ToolVerbTodoWrite()
	case "ask_user":
		return m.ToolVerbAskUser()
	case "submit_plan":
		return m.ToolVerbSubmitPlan()
	case "read_main_chat":
		return "翻看主会话"
	case "control_main":
		return "控制主会话"
	case "send_to_session":
		return "发给其他会话"
	case "spawn_session":
		return "建议新会话"
	case "hand_off_to_session":
		return "移交给新会话"
	case "dismiss_task":
		return "撤回建议"
	case "archive_session":
		return "归档会话"
	case "stop_subagent":
		return "停止子任务"
	case "yield":
		return "提交结果"
	case "bg_delivery":
		return "后台命令结束"
	case "guardian_review":
		return "自动审批审查"
	default:
		if strings.HasPrefix(name, "mcp__") {
			return m.ToolVerbMCPCall()
		}
		return name
	}
}

func paneScopedKey(cp *state.ChatPane, name string) string {
	if cp != nil {
		return cp.ScopedKey(name)
	}
	return name
}

func paneKey(cp *state.ChatPane, c *ui.Context, name string) *ui.Context {
	if cp != nil {
		return cp.Key(c, name)
	}
	return c.Key(name)
}

func paneSessionID(a *state.App, cp *state.ChatPane) string {
	if cp != nil {
		return cp.SessionID
	}
	if a != nil {
		return a.CurrentID
	}
	return ""
}

func paneCollapsedApprovalPtr(a *state.App, cp *state.ChatPane) *string {
	if cp != nil && !a.IsLegacyPrimaryPane(cp) {
		return &cp.CollapsedApprovalID
	}
	return &a.Overlays.CollapsedApprovalID
}

func clearPaneCollapsedApproval(a *state.App, id string) {
	if a == nil || id == "" {
		return
	}
	if a.Overlays.CollapsedApprovalID == id {
		a.Overlays.CollapsedApprovalID = ""
	}
	for _, cp := range a.VisiblePanes() {
		if cp != nil && cp.CollapsedApprovalID == id {
			cp.CollapsedApprovalID = ""
		}
	}
}

func focusPaneComposerInput(a *state.App, c *ui.Context, cp *state.ChatPane) {
	if c == nil {
		return
	}
	if cp != nil && cp.Composer.InputHandle != (ui.Handle{}) {
		cp.Composer.InputHandle.Focus(c)
		return
	}
	a.Composer.InputHandle.Focus(c)
}

func paneColumnHandle(a *state.App, cp *state.ChatPane) ui.Handle {
	if cp != nil && cp.PaneHandle != (ui.Handle{}) {
		return cp.PaneHandle
	}
	if a != nil {
		return a.ChatPaneHandle
	}
	return ui.Handle{}
}

func planCardViewportCompactAndHeight(a *state.App, c *ui.Context, cp *state.ChatPane) (compact bool, maxCardH, stageW float32) {
	winW, winH := c.Size()
	stageW = a.ChatSplit.StageW
	if cp != nil && cp.StageW > 0 {
		stageW = cp.StageW
	}
	compact = winW > 0 && winW < kit.CompactWindowWidth
	if a.Composer.Panes.IsSplit() && stageW > 0 && stageW < kit.CompactWindowWidth {
		compact = true
	}
	maxCardH = planCardMaxHeight
	if winH > 0 {
		maxCardH = min(planCardMaxHeight, max(float32(240), winH-planCardViewportMargin))
	}
	return compact, maxCardH, stageW
}

func planCardActionMetrics(a *state.App, c *ui.Context, cp *state.ChatPane, card ui.Element, stageW float32) (actionsW float32, showKeys bool) {
	winW, _ := c.Size()
	cardW := card.Bounds().W
	if cardW <= 0 && stageW > 0 {
		pl, pr := kit.ChatColumnInsets(stageW, a.ChatMaxWidth())
		cardW = min(planCardMaxWidth, max(0, stageW-pl-pr))
	} else if cardW <= 0 && winW > 0 {
		cardW = min(planCardMaxWidth, max(0, winW-96))
	}
	if cardW > 0 {
		actionsW = max(0, cardW-2*planCardMainPadX)
	}
	return actionsW, cardW <= 0 || actionsW > planCardHideKeysWidth
}

func buildAskReply(ap *statewf.AskUserPayload, st *askCardState, isMulti bool) (statewf.AskUserReply, bool) {
	custom := strings.TrimSpace(st.customText)
	if isMulti {
		var vals []string
		for i, opt := range ap.Options {
			if st.selected[i] {
				vals = append(vals, opt.Label)
			}
		}
		if st.customOn && custom != "" {
			vals = append(vals, custom)
		}
		if len(vals) == 0 {
			return statewf.AskUserReply{}, false
		}
		return statewf.AskUserReply{Answer: vals}, true
	}
	if st.customOn {
		return statewf.AskUserReply{Answer: custom}, custom != ""
	}
	for i, opt := range ap.Options {
		if st.selected[i] {
			return statewf.AskUserReply{Answer: opt.Label}, true
		}
	}
	return statewf.AskUserReply{}, false
}
