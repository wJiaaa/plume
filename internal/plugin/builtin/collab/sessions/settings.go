// settings.go 定义 plume.sessions 的中英双语文案与 native_settings 原生声明式设置文档构建。
package sessions

import (
	"fmt"
	"strings"

	"github.com/wJiaaa/plume/pkg/uischema"
)

type uiTexts struct {
	pluginName string
	pluginDesc string

	stateQueued      string
	stateAwaiting    string
	stateHeld        string
	stateDelivered   string
	stateReplied     string
	stateRefused     string
	stateUndelivered string

	settingsStatsTitle      string
	settingsTotalFmt        string
	settingsPairsFmt        string
	inspectCmdTitle         string
	inspectCmdDesc          string
	settingsVisibilityTitle string
	settingsVisibilityRules []string
	settingsLimitsTitle     string
	settingsLimits          []string
}

var zhTexts = uiTexts{
	pluginName: "会话互通",
	pluginDesc: "允许同项目、同 Git 仓库或同源派生链的未归档顶层会话互相查阅、无打扰只读与单向发信。",

	stateQueued:      "排队中",
	stateAwaiting:    "等待批准",
	stateHeld:        "等对方开口",
	stateDelivered:   "已送达",
	stateReplied:     "已回复",
	stateRefused:     "已拒收",
	stateUndelivered: "未送达",

	settingsStatsTitle:      "活跃回执统计",
	settingsTotalFmt:        "回执 %d / %d",
	settingsPairsFmt:        "限流对 %d / %d",
	inspectCmdTitle:         "查看会话互通状态",
	inspectCmdDesc:          "查看可见同级会话、关联组、回执统计与限流配额对（sessions/peers/status）",
	settingsVisibilityTitle: "可见性隔离规则",
	settingsVisibilityRules: []string{
		"仅允许未归档的顶层会话互通（自动排除子智能体、侧边聊天与已归档会话）。",
		"满足以下任一条件互相可见：同一非空项目、同一 Git 仓库（含主仓/worktree/子目录）或互为派生连通链。",
		"散聊与无项目主目录会话互相严格不可见，防止跨上下文串话。",
	},
	settingsLimitsTitle: "限流与防循环护栏",
	settingsLimits: []string{
		"单封上限 20,000 字",
		"30s 原文去重",
		"令牌桶 30 / 回充 0.5/s（LRU 256 对）",
		"连续自动唤醒上限 10 轮",
		"只读分页 12,000 字/页",
	},
}

var enTexts = uiTexts{
	pluginName: "Session Messaging",
	pluginDesc: "Allow unarchived top-level sessions in the same project, Git repository, or linked spawn group to list, read, and message each other.",

	stateQueued:      "Queued",
	stateAwaiting:    "Awaiting approval",
	stateHeld:        "Waiting for user",
	stateDelivered:   "Delivered",
	stateReplied:     "Replied",
	stateRefused:     "Refused",
	stateUndelivered: "Undelivered",

	settingsStatsTitle:      "Active Receipt Statistics",
	settingsTotalFmt:        "Receipts %d / %d",
	settingsPairsFmt:        "Active pairs %d / %d",
	inspectCmdTitle:         "Inspect Session Messaging Status",
	inspectCmdDesc:          "Inspect visible peer sessions, linked group, receipt stats, and rate-limit pairs",
	settingsVisibilityTitle: "Visibility Isolation Rules",
	settingsVisibilityRules: []string{
		"Restricted to unarchived top-level sessions (excludes subagents, side chats, and archived sessions).",
		"Peers are visible when sharing a non-empty project, Git common directory (main repo, worktree, or subdir), or spawnedFrom chain.",
		"Loose chats and projectless home-directory chats are strictly isolated from each other.",
	},
	settingsLimitsTitle: "Rate Limits & Safety Guardrails",
	settingsLimits: []string{
		"Max 20,000 chars / message",
		"30s exact dedup window",
		"Bucket 30 / refill 0.5/s (256-pair LRU)",
		"Auto-wake cap: 10 turns",
		"Read pagination: 12,000 chars / page",
	},
}

func textsForLocale(locale string) uiTexts {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(locale)), "en") {
		return enTexts
	}
	return zhTexts
}

func buildSettingsDocument(locale string, stats ReceiptStats) uischema.Document {
	txt := textsForLocale(locale)
	maxPairs := stats.MaxPairs
	if maxPairs <= 0 {
		maxPairs = PeerPairLRULimit
	}

	ruleNodes := make([]uischema.Node, 0, len(txt.settingsVisibilityRules))
	for _, rule := range txt.settingsVisibilityRules {
		ruleNodes = append(ruleNodes, uischema.Node{
			Kind:  uischema.NodeText,
			Text:  "• " + rule,
			Muted: true,
		})
	}

	limitBadges := make([]uischema.Node, 0, len(txt.settingsLimits))
	for _, chip := range txt.settingsLimits {
		limitBadges = append(limitBadges, uischema.Node{
			Kind: uischema.NodeBadge,
			Text: chip,
			Tone: uischema.ToneNeutral,
		})
	}

	return uischema.Document{
		SchemaVersion: uischema.SchemaVersion,
		Slot:          uischema.SlotNativeSettings,
		ID:            SettingsSlotID,
		Title:         txt.pluginName,
		Subtitle:      txt.pluginDesc,
		Icon:          "messages-square",
		Priority:      pluginPriority,
		Nodes: []uischema.Node{
			{
				Kind: uischema.NodeStack,
				Gap:  8,
				Children: []uischema.Node{
					{
						Kind:  uischema.NodeRow,
						Gap:   8,
						Align: "center",
						Wrap:  true,
						Children: []uischema.Node{
							{Kind: uischema.NodeText, Text: txt.settingsStatsTitle},
							{
								Kind: uischema.NodeBadge,
								Text: fmt.Sprintf(txt.settingsTotalFmt, stats.Total, FatesKept),
								Tone: uischema.ToneNeutral,
							},
							{
								Kind: uischema.NodeBadge,
								Text: fmt.Sprintf(txt.settingsPairsFmt, stats.ActivePairs, maxPairs),
								Tone: uischema.ToneNeutral,
							},
						},
					},
					{
						Kind:  uischema.NodeRow,
						Gap:   6,
						Align: "center",
						Wrap:  true,
						Children: []uischema.Node{
							{Kind: uischema.NodeBadge, Text: fmt.Sprintf("%s %d", txt.stateQueued, stats.Queued), Tone: uischema.ToneInfo},
							{Kind: uischema.NodeBadge, Text: fmt.Sprintf("%s %d", txt.stateAwaiting, stats.Awaiting), Tone: uischema.ToneWarning},
							{Kind: uischema.NodeBadge, Text: fmt.Sprintf("%s %d", txt.stateHeld, stats.Held), Tone: uischema.ToneWarning},
							{Kind: uischema.NodeBadge, Text: fmt.Sprintf("%s %d", txt.stateDelivered, stats.Delivered), Tone: uischema.ToneSuccess},
							{Kind: uischema.NodeBadge, Text: fmt.Sprintf("%s %d", txt.stateReplied, stats.Replied), Tone: uischema.ToneSuccess},
							{Kind: uischema.NodeBadge, Text: fmt.Sprintf("%s %d", txt.stateRefused, stats.Refused), Tone: uischema.ToneDanger},
							{Kind: uischema.NodeBadge, Text: fmt.Sprintf("%s %d", txt.stateUndelivered, stats.Undelivered), Tone: uischema.ToneDanger},
						},
					},
				},
			},
			{Kind: uischema.NodeDivider, Label: txt.settingsVisibilityTitle},
			{
				Kind:     uischema.NodeStack,
				Gap:      6,
				Children: ruleNodes,
			},
			{Kind: uischema.NodeDivider, Label: txt.settingsLimitsTitle},
			{
				Kind:     uischema.NodeRow,
				Gap:      6,
				Align:    "center",
				Wrap:     true,
				Children: limitBadges,
			},
		},
	}
}
