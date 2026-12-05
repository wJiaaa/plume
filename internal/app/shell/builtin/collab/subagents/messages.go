// Package subagents 实现 plume.subagents 内置插件的 L3 原生 MyGo UI 贡献与宿主运行时集成。
// 本包严禁反向导入 plume/internal/app/shell，亦严禁直引 internal/plugin/host 或 pkg/pluginsdk。
// messages.go 提供子智能体插件自包含的中英双语文案与语义角色颜色/状态映射。
package subagents

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/subagents"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type msgBundle struct {
	en                    bool
	PluginName            string
	PluginDesc            string
	PanelTitle            string
	PanelDesc             string
	EmptyTitle            string
	EmptySubtitle         string
	SourceCardTitle       string
	ReportTitle           string
	FindingsTitle         string
	WarningsTitle         string
	ContinueBtn           string
	RedispatchBtn         string
	StopBtn               string
	OpenPanelTip          string
	DraftFilledToast      string
	StatusQueued          string
	StatusRunning         string
	StatusDone            string
	StatusFailed          string
	StatusStopped         string
	StatusWaitingApproval string
	EnvSectionTitle       string
	EnvAttentionApproval  string
	MentionCategory       string
	CmdOpenPanel          string
	CmdStopAll            string
	SettingsHeader        string
	SettingsInheritModel  string
	SettingsThinkingLabel string
	SettingsModelLabel    string
	SettingsSourceBuiltin string
	SettingsSourceUser    string
	SettingsSourceProject string
	SettingsMarkdownHint  string
	DeliveryPrefix        string
	StoppedActionTitle    string
	IncompleteHint        string
	ThinkingInherit       string
	ThinkingOff           string
	ThinkingLow           string
	ThinkingMedium        string
	ThinkingHigh          string
}

func isEnglishLocale(c *ui.Context, m locales.Messages) bool {
	if c != nil {
		if loc := strings.ToLower(strings.TrimSpace(c.Locale())); loc != "" {
			return strings.HasPrefix(loc, "en")
		}
	}
	return strings.HasPrefix(m.MenuAboutApp(), "About")
}

func bundleFor(c *ui.Context, m locales.Messages) msgBundle {
	if isEnglishLocale(c, m) {
		return msgBundle{
			en:                    true,
			PluginName:            "Subagents",
			PluginDesc:            "Dispatch specialized background subagents in parallel with role personas, structured handoffs, and live inspection.",
			PanelTitle:            "Subagents",
			PanelDesc:             "Inspect background subagent runs, structured findings, and steer active tasks.",
			EmptyTitle:            "No subagents yet",
			EmptySubtitle:         "Mention @explore, @review, or ask the assistant to delegate tasks in parallel.",
			SourceCardTitle:       "Task Prompt & Origin",
			ReportTitle:           "Conclusion & Report",
			FindingsTitle:         "Findings",
			WarningsTitle:         "Validation Warnings",
			ContinueBtn:           "Continue",
			RedispatchBtn:         "Re-dispatch",
			StopBtn:               "Stop",
			OpenPanelTip:          "Open Subagents panel",
			DraftFilledToast:      "Draft placed in parent composer (press Enter to send)",
			StatusQueued:          "Queued",
			StatusRunning:         "Running",
			StatusDone:            "Done",
			StatusFailed:          "Failed",
			StatusStopped:         "Stopped",
			StatusWaitingApproval: "Awaiting approval",
			EnvSectionTitle:       "Subagents",
			EnvAttentionApproval:  "Subagent awaiting approval",
			MentionCategory:       "Subagents",
			CmdOpenPanel:          "Toggle Subagents Panel",
			CmdStopAll:            "Stop All Running Subagents",
			SettingsHeader:        "Subagent Roles",
			SettingsInheritModel:  "Follow session model",
			SettingsThinkingLabel: "Thinking",
			SettingsModelLabel:    "Model",
			SettingsSourceBuiltin: "Built-in",
			SettingsSourceUser:    "User",
			SettingsSourceProject: "Project",
			SettingsMarkdownHint:  "Markdown roles loaded from ~/.plume/agents (%d) and .plume/agents (%d)",
			DeliveryPrefix:        "Message from @%s · %s",
			StoppedActionTitle:    "Stopped subagent",
			IncompleteHint:        "Incomplete run — load a follow-up draft into the main composer:",
			ThinkingInherit:       "Inherit",
			ThinkingOff:           "Off",
			ThinkingLow:           "Low",
			ThinkingMedium:        "Medium",
			ThinkingHigh:          "High",
		}
	}
	return msgBundle{
		en:                    false,
		PluginName:            "子 Agent",
		PluginDesc:            "后台并行派发专职子智能体（内置 8 种角色、支持自定义 Markdown 角色、检查点护栏与实时插话查看）。",
		PanelTitle:            "子 Agent",
		PanelDesc:             "查看后台子智能体运行进度、结构化结论与发现，并在运行中实时插话。",
		EmptyTitle:            "当前会话暂无子 Agent",
		EmptySubtitle:         "可在输入框输入 @explore / @review 提及角色，或让助手并行派发后台子任务。",
		SourceCardTitle:       "任务来源与指令",
		ReportTitle:           "最终结论与汇报",
		FindingsTitle:         "发现列表",
		WarningsTitle:         "结构化校验告警",
		ContinueBtn:           "接着跑",
		RedispatchBtn:         "重新派发",
		StopBtn:               "停止",
		OpenPanelTip:          "打开子 Agent 面板",
		DraftFilledToast:      "已写入父会话输入框草稿，确认后手动发送",
		StatusQueued:          "排队中",
		StatusRunning:         "运行中",
		StatusDone:            "已完成",
		StatusFailed:          "失败",
		StatusStopped:         "已停止",
		StatusWaitingApproval: "等待审批",
		EnvSectionTitle:       "子 Agent",
		EnvAttentionApproval:  "子 Agent 等待审批",
		MentionCategory:       "子 Agent 角色",
		CmdOpenPanel:          "打开 / 收起子 Agent 面板",
		CmdStopAll:            "停止当前会话全部运行中子 Agent",
		SettingsHeader:        "子 Agent 角色配置",
		SettingsInheritModel:  "跟随主会话模型",
		SettingsThinkingLabel: "思考档位",
		SettingsModelLabel:    "模型",
		SettingsSourceBuiltin: "内置",
		SettingsSourceUser:    "用户",
		SettingsSourceProject: "项目",
		SettingsMarkdownHint:  "自定义 Markdown 角色：用户目录 ~/.plume/agents（%d 个）· 项目目录 .plume/agents（%d 个）",
		DeliveryPrefix:        "消息来自 @%s · %s",
		StoppedActionTitle:    "已停止子任务",
		IncompleteHint:        "任务未完成，可将续跑指令填入主输入框草稿（不自动发送）：",
		ThinkingInherit:       "继承",
		ThinkingOff:           "关闭",
		ThinkingLow:           "低",
		ThinkingMedium:        "中",
		ThinkingHigh:          "高",
	}
}

func (b msgBundle) statusLabel(st domain.TaskState) string {
	switch st {
	case domain.TaskQueued:
		return b.StatusQueued
	case domain.TaskRunning:
		return b.StatusRunning
	case domain.TaskDone:
		return b.StatusDone
	case domain.TaskFailed:
		return b.StatusFailed
	default:
		return b.StatusStopped
	}
}

func (b msgBundle) barSummary(running, queued int) string {
	if b.en {
		switch {
		case running > 0 && queued > 0:
			return fmt.Sprintf("%d subagent(s) running · %d queued", running, queued)
		case running > 0:
			return fmt.Sprintf("%d subagent(s) running", running)
		default:
			return fmt.Sprintf("%d subagent(s) queued", queued)
		}
	}
	switch {
	case running > 0 && queued > 0:
		return fmt.Sprintf("%d 个子 Agent 运行中 · %d 个排队", running, queued)
	case running > 0:
		return fmt.Sprintf("%d 个子 Agent 运行中", running)
	default:
		return fmt.Sprintf("%d 个子 Agent 排队中", queued)
	}
}

func (b msgBundle) continueDraft(t domain.TaskRecord) string {
	if b.en {
		return fmt.Sprintf("Continue subagent @%s (resume %s): %s", t.Agent, t.ID, t.Description)
	}
	return fmt.Sprintf("请接着跑之前的 @%s 子任务（resume: %s）：%s", t.Agent, t.ID, t.Description)
}

func (b msgBundle) redispatchDraft(t domain.TaskRecord) string {
	if b.en {
		return fmt.Sprintf("Re-dispatch a fresh @%s subagent task: %s", t.Agent, t.Description)
	}
	return fmt.Sprintf("请重新派发 @%s 子任务：%s", t.Agent, t.Description)
}

func (b msgBundle) thinkingLabel(effort string) string {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "off":
		return b.ThinkingOff
	case "low":
		return b.ThinkingLow
	case "medium":
		return b.ThinkingMedium
	case "high":
		return b.ThinkingHigh
	default:
		return b.ThinkingInherit
	}
}

func (b msgBundle) sourceLabel(src domain.RoleSource) string {
	switch src {
	case domain.RoleSourceWorkspace:
		return b.SettingsSourceProject
	case domain.RoleSourceUser:
		return b.SettingsSourceUser
	default:
		return b.SettingsSourceBuiltin
	}
}

func (b msgBundle) roleDesc(r domain.RoleSpec) string {
	if !b.en && strings.TrimSpace(r.DescriptionZH) != "" {
		return r.DescriptionZH
	}
	if strings.TrimSpace(r.Description) != "" {
		return r.Description
	}
	return r.DescriptionZH
}

func panelShortcutHint() string {
	if runtime.GOOS == "darwin" {
		return "⌥⌘U"
	}
	return "Ctrl+Alt+U"
}

// roleAccentColor 将角色语义色键映射到 theme 令牌色板，避免在业务 UI 代码内硬编码 #hex。
func roleAccentColor(colorKey string, p theme.Palette) ui.Color {
	switch strings.ToLower(strings.TrimSpace(colorKey)) {
	case "emerald", "green":
		return theme.AccentEmerald
	case "amber", "orange", "yellow":
		return theme.AccentAmber
	case "rose", "red":
		return theme.AccentRose
	case "violet", "purple":
		return theme.AccentViolet
	case "cyan", "teal":
		return p.Chart2
	case "indigo":
		return p.Chart5
	case "slate", "gray", "neutral":
		return p.InkMuted
	default:
		if strings.HasPrefix(colorKey, "#") && (len(colorKey) == 7 || len(colorKey) == 4) {
			return ui.Hex(colorKey)
		}
		return theme.AccentBlue
	}
}

func roleIcon(roleName string) *ui.SVG {
	switch strings.ToLower(strings.TrimSpace(roleName)) {
	case "explore":
		return icons.Compass
	case "review":
		return icons.Eye
	case "verify":
		return icons.ShieldCheck
	case "plan":
		return icons.ListTodo
	case "plan-review":
		return icons.ListChecks
	case "simple":
		return icons.Zap
	case "reason":
		return icons.Brain
	default:
		return icons.Layers
	}
}

func taskStatusTone(st domain.TaskState, waitingApproval bool) display.BadgeTone {
	if waitingApproval {
		return display.BadgeWarning
	}
	switch st {
	case domain.TaskRunning:
		return display.BadgeInfo
	case domain.TaskDone:
		return display.BadgeSuccess
	case domain.TaskFailed:
		return display.BadgeDanger
	case domain.TaskQueued:
		return display.BadgeWarning
	default:
		return display.BadgeNeutral
	}
}

func severityTone(sev string) display.BadgeTone {
	switch strings.ToLower(strings.TrimSpace(sev)) {
	case "critical", "high", "blocker", "error", "p0", "p1":
		return display.BadgeDanger
	case "medium", "moderate", "warning", "warn", "p2":
		return display.BadgeWarning
	case "low", "minor", "p3":
		return display.BadgeInfo
	default:
		return display.BadgeNeutral
	}
}
