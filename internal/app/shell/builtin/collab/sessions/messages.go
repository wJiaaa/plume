// messages.go 提供 plume.sessions 内置插件自包含的中英双语文案（零改动 internal/infra/locales/*）。
package sessions

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
)

type uiMessages struct {
	PluginName string
	PluginDesc string

	SentToPrefix      string
	TargetFallback    string
	OpenTargetSession string

	StateQueued      string
	StateHeld        string
	StateDelivered   string
	StateReplied     string
	StateUndelivered string

	ReasonStopped       string
	ReasonAutoWakeLimit string
	ReasonArchived      string
	ReasonDeleted       string
	ReasonClosed        string

	CmdKInspectTitle    string
	CmdKInspectSubtitle string
	CmdKNoActiveSession string

	SettingsStatsTitle      string
	SettingsTotalReceipts   func(total, cap int) string
	SettingsActivePairs     func(pairs, cap int) string
	SettingsVisibilityTitle string
	SettingsVisibilityRules []string
	SettingsLimitsTitle     string
	SettingsLimitMaxChars   string
	SettingsLimitDedup      string
	SettingsLimitBucket     string
	SettingsLimitAutoWake   string
	SettingsLimitReadPage   string

	InspectSummary func(visible, linked, activeReceipts, replied int) string
}

var zhMessages = uiMessages{
	PluginName: "会话互通",
	PluginDesc: "允许同项目、同 Git 仓库或同源派生链的未归档顶层会话互相查阅、无打扰只读与单向发信。",

	SentToPrefix:      "发给 ",
	TargetFallback:    "目标会话",
	OpenTargetSession: "前往目标会话",

	StateQueued:      "排队中",
	StateHeld:        "等对方开口",
	StateDelivered:   "已送达",
	StateReplied:     "已回复",
	StateUndelivered: "未送达",

	ReasonStopped:       "对方会话已停止，消息已暂存待对方下次开口时读取。",
	ReasonAutoWakeLimit: "对方已达连续自动唤醒上限（10 轮），消息已暂存待人工介入。",
	ReasonArchived:      "目标会话已归档，未读来信已结清关闭。",
	ReasonDeleted:       "目标会话已删除，未读来信已结清关闭。",
	ReasonClosed:        "目标会话已关闭，未读来信已结清。",

	CmdKInspectTitle:    "查看关联会话互通状态",
	CmdKInspectSubtitle: "可见同级会话与信件回执统计",
	CmdKNoActiveSession: "当前无已打开的顶层会话",

	SettingsStatsTitle: "活跃回执统计",
	SettingsTotalReceipts: func(total, cap int) string {
		return fmt.Sprintf("回执 %d / %d", total, cap)
	},
	SettingsActivePairs: func(pairs, cap int) string {
		return fmt.Sprintf("限流会话对 %d / %d", pairs, cap)
	},
	SettingsVisibilityTitle: "可见性隔离规则",
	SettingsVisibilityRules: []string{
		"仅允许未归档的顶层会话互通（自动排除子智能体、侧边聊天与已归档会话）。",
		"满足以下任一条件互相可见：同一非空项目、同一 Git 仓库（含主仓/worktree/子目录）或互为派生连通链。",
		"散聊与无项目主目录会话互相严格不可见，防止跨上下文串话。",
	},
	SettingsLimitsTitle:   "限流与防循环护栏",
	SettingsLimitMaxChars: "单封上限 20,000 字",
	SettingsLimitDedup:    "30s 原文去重",
	SettingsLimitBucket:   "令牌桶 30 / 回充 0.5/s（LRU 256 对）",
	SettingsLimitAutoWake: "连续自动唤醒上限 10 轮",
	SettingsLimitReadPage: "只读分页 12,000 字/页",

	InspectSummary: func(visible, linked, activeReceipts, replied int) string {
		return fmt.Sprintf("会话互通：可见 %d 个同级会话（同源关联 %d 个），待处理回执 %d 条，已回复 %d 条。", visible, linked, activeReceipts, replied)
	},
}

var enMessages = uiMessages{
	PluginName: "Session Messaging",
	PluginDesc: "Allow unarchived top-level sessions in the same project, Git repository, or linked spawn group to list, read, and message each other.",

	SentToPrefix:      "Sent to ",
	TargetFallback:    "target session",
	OpenTargetSession: "Open target session",

	StateQueued:      "Queued",
	StateHeld:        "Waiting for user",
	StateDelivered:   "Delivered",
	StateReplied:     "Replied",
	StateUndelivered: "Undelivered",

	ReasonStopped:       "Target session is stopped; letter is held until the user speaks next.",
	ReasonAutoWakeLimit: "Target reached the 10-turn auto-wake limit; letter is held for human input.",
	ReasonArchived:      "Target session was archived; unread letter closed.",
	ReasonDeleted:       "Target session was deleted; unread letter closed.",
	ReasonClosed:        "Target session closed; unread letter could not be delivered.",

	CmdKInspectTitle:    "Inspect linked sessions status",
	CmdKInspectSubtitle: "Visible peer sessions and live receipt stats",
	CmdKNoActiveSession: "No active top-level session open",

	SettingsStatsTitle: "Active Receipt Statistics",
	SettingsTotalReceipts: func(total, cap int) string {
		return fmt.Sprintf("Receipts %d / %d", total, cap)
	},
	SettingsActivePairs: func(pairs, cap int) string {
		return fmt.Sprintf("Rate-limit pairs %d / %d", pairs, cap)
	},
	SettingsVisibilityTitle: "Visibility Isolation Rules",
	SettingsVisibilityRules: []string{
		"Restricted to unarchived top-level sessions (excludes subagents, side chats, and archived sessions).",
		"Peers are visible when sharing a non-empty project, Git common directory (main repo, worktree, or subdir), or spawnedFrom chain.",
		"Loose chats and projectless home-directory chats are strictly isolated from each other.",
	},
	SettingsLimitsTitle:   "Rate Limits & Safety Guardrails",
	SettingsLimitMaxChars: "Max 20,000 chars / message",
	SettingsLimitDedup:    "30s exact dedup window",
	SettingsLimitBucket:   "Bucket 30 / refill 0.5/s (256-pair LRU)",
	SettingsLimitAutoWake: "Auto-wake cap: 10 turns",
	SettingsLimitReadPage: "Read pagination: 12,000 chars / page",

	InspectSummary: func(visible, linked, activeReceipts, replied int) string {
		return fmt.Sprintf("Session messaging: %d visible peers (%d linked), %d active receipts, %d replied.", visible, linked, activeReceipts, replied)
	},
}

func currentUIContext() (c *ui.Context) {
	defer func() { _ = recover() }()
	return ui.Current()
}

func currentUILocale() string {
	if c := currentUIContext(); c != nil {
		return strings.ToLower(strings.TrimSpace(ui.Untrack(c.Locale)))
	}
	return ""
}

func readMessagesForUI(c *ui.Context, m locales.Messages) func() uiMessages {
	return func() uiMessages {
		if c != nil {
			if loc := strings.TrimSpace(c.Locale()); loc != "" {
				return messagesFromLocales(locales.In(loc))
			}
		}
		return messagesFromLocales(m)
	}
}

func isEnglishLocale(m locales.Messages) bool {
	if loc := currentUILocale(); loc != "" {
		return strings.HasPrefix(loc, "en")
	}
	return isEnglishMessages(m)
}

func isEnglishMessages(m locales.Messages) bool {
	return strings.EqualFold(strings.TrimSpace(m.MenuFile()), "File")
}

func messagesFor(m locales.Messages) uiMessages {
	if isEnglishLocale(m) {
		return enMessages
	}
	return zhMessages
}

func messagesFromLocales(m locales.Messages) uiMessages {
	if isEnglishMessages(m) {
		return enMessages
	}
	return zhMessages
}

func (m uiMessages) reasonLabel(code string) string {
	switch strings.ToLower(strings.TrimSpace(code)) {
	case "session_stopped":
		return m.ReasonStopped
	case "auto_wake_limit":
		return m.ReasonAutoWakeLimit
	case "session_archived":
		return m.ReasonArchived
	case "session_deleted":
		return m.ReasonDeleted
	case "session_closed":
		return m.ReasonClosed
	default:
		return strings.TrimSpace(code)
	}
}
