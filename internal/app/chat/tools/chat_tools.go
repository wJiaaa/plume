// chat_tools.go 定义工具调用状态模型、流式 JSON 参数增量解析缓存与语义图标分类。
package tools

import (
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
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
	case "bash", "bash_output", "monitor":
		if name == "bash" && agent.IsReadOnlyShellCommand(ExtractToolJSONString(raw, "command")) {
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
	default:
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
	return &a.CollapsedApprovalID
}

func clearPaneCollapsedApproval(a *state.App, id string) {
	if a == nil || id == "" {
		return
	}
	if a.CollapsedApprovalID == id {
		a.CollapsedApprovalID = ""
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
	a.InputHandle.Focus(c)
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

func effectivePermissionForCWD(a *state.App, cwd string) (agent.PermissionMode, bool, []string) {
	if a == nil {
		return agent.PermissionAuto, false, nil
	}
	if a.Bus.EffectivePermissionFor != nil {
		return a.Bus.EffectivePermissionFor(cwd)
	}
	if a.Bus.EffectivePermission != nil {
		return a.Bus.EffectivePermission()
	}
	return a.Prefs.ResolvedPermissionMode(), false, nil
}

func planCardViewportCompactAndHeight(a *state.App, c *ui.Context, cp *state.ChatPane) (compact bool, maxCardH, stageW float32) {
	winW, winH := c.Size()
	stageW = a.ChatSplit.StageW
	if cp != nil && cp.StageW > 0 {
		stageW = cp.StageW
	}
	compact = winW > 0 && winW < kit.CompactWindowWidth
	if a.Panes.IsSplit() && stageW > 0 && stageW < kit.CompactWindowWidth {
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
		if cp != nil && cp.IsChild() {
			cardW = min(planCardMaxWidth, max(0, stageW-24))
		} else {
			pl, pr := kit.ChatColumnInsets(stageW, a.ChatMaxWidth())
			cardW = min(planCardMaxWidth, max(0, stageW-pl-pr))
		}
	} else if cardW <= 0 && winW > 0 {
		cardW = min(planCardMaxWidth, max(0, winW-96))
	}
	if cardW > 0 {
		actionsW = max(0, cardW-2*planCardMainPadX)
	}
	return actionsW, cardW <= 0 || actionsW > planCardHideKeysWidth
}
