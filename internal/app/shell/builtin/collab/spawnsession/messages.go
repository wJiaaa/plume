// Package spawnsession 实现 plume.spawn-session（开新会话 / 移交 / 归档）的 L3 原生 MyGo UI 插件。
// 本包严禁反向导入 plume/internal/app/shell，亦严禁直引 internal/plugin/host 或 pkg/pluginsdk。
// messages.go 提供本插件独立维护的中英双语界面文案，不改动核心 locales 目录。
package spawnsession

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
)

type uiStrings struct {
	pluginName         string
	pluginDesc         string
	cardBadgeProposal  string
	cardContextFresh   string
	cardContextFork    string
	cardWorktreeLabel  string
	cardModelLabel     string
	cardEffortLabel    string
	cardStartBtn       string
	cardStartingBtn    string
	cardDismissBtn     string
	cardCollapseBtn    string
	cardExpandBtn      string
	cardStartedPrefix  string
	cardOpenTip        string
	cardInheritedNote  string
	cardDismissedBadge string
	cardExpiredBadge   string
	handOffTitle       string
	offerHeadline      string
	offerNeverAskBtn   string
	offerStayHereBtn   string
	offerOpenNewBtn    string
	envSectionTitle    string
	settingsOffersName string
	settingsOffersDesc string
	cmdViewLinkedTitle string
	cmdViewLinkedEmpty string
	cmdOpenLinkedSub   string
	statusRunning      string
	statusWaiting      string
	statusDone         string
	statusFailed       string
	statusArchived     string
	statusIdle         string
	effortOff          string
	effortLow          string
	effortMedium       string
	effortHigh         string
	modelDefault       string
}

func isEnglishContext(c *ui.Context, m locales.Messages) bool {
	if c != nil {
		loc := strings.ToLower(strings.TrimSpace(c.Locale()))
		if loc != "" {
			return strings.HasPrefix(loc, "en")
		}
	}
	return strings.EqualFold(strings.TrimSpace(m.SettingsTitle()), "Settings")
}

func stringsFor(c *ui.Context, m locales.Messages) uiStrings {
	if isEnglishContext(c, m) {
		return enStrings
	}
	return zhStrings
}

func stringsForMessages(m locales.Messages) uiStrings {
	return stringsFor(nil, m)
}

func (s uiStrings) envAttention(waiting int) string {
	if waiting <= 0 {
		return ""
	}
	if s.envSectionTitle == "Linked sessions" {
		if waiting == 1 {
			return "1 linked session waiting for approval"
		}
		return fmt.Sprintf("%d linked sessions waiting for approval", waiting)
	}
	return fmt.Sprintf("%d 个关联会话等待审批", waiting)
}

func (s uiStrings) cmdLinkedSubtitle(count int) string {
	if s.envSectionTitle == "Linked sessions" {
		return fmt.Sprintf("%d linked", count)
	}
	return fmt.Sprintf("%d 个关联会话", count)
}

func (s uiStrings) effortLabel(effort string) string {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "", "off":
		return s.effortOff
	case "low":
		return s.effortLow
	case "medium":
		return s.effortMedium
	case "high":
		return s.effortHigh
	default:
		return strings.TrimSpace(effort)
	}
}

var zhStrings = uiStrings{
	pluginName:         "开新会话与移交",
	pluginDesc:         "允许助手按需建议或开启新顶层会话、移交进行中任务、自动回传阶段汇报并在完成后归档。",
	cardBadgeProposal:  "建议新会话",
	cardContextFresh:   "独立上下文",
	cardContextFork:    "分叉上下文",
	cardWorktreeLabel:  "Git Worktree 隔离",
	cardModelLabel:     "模型",
	cardEffortLabel:    "思考档位",
	cardStartBtn:       "开始",
	cardStartingBtn:    "正在开启…",
	cardDismissBtn:     "忽略",
	cardCollapseBtn:    "收起",
	cardExpandBtn:      "展开",
	cardStartedPrefix:  "已开启新会话",
	cardOpenTip:        "打开关联会话",
	cardInheritedNote:  "在原对话里提的",
	cardDismissedBadge: "已忽略",
	cardExpiredBadge:   "已过期",
	handOffTitle:       "已移交至新会话",
	offerHeadline:      "要另开一个会话吗？",
	offerNeverAskBtn:   "以后不再问",
	offerStayHereBtn:   "就在这里做",
	offerOpenNewBtn:    "开新会话",
	envSectionTitle:    "关联会话",
	settingsOffersName: "另开会话前先问我",
	settingsOffersDesc: "当助手判断某项任务适合另开独立会话处理时，先在输入框上方征求你的同意；关闭后将直接在当前会话继续。",
	cmdViewLinkedTitle: "查看关联会话",
	cmdViewLinkedEmpty: "当前会话暂无关联会话",
	cmdOpenLinkedSub:   "跳转到关联会话",
	statusRunning:      "运行中",
	statusWaiting:      "等待审批",
	statusDone:         "已完成",
	statusFailed:       "失败",
	statusArchived:     "已归档",
	statusIdle:         "空闲",
	effortOff:          "关闭",
	effortLow:          "低",
	effortMedium:       "中",
	effortHigh:         "高",
	modelDefault:       "默认模型",
}

var enStrings = uiStrings{
	pluginName:         "Spawn & Hand Off Sessions",
	pluginDesc:         "Propose or launch linked top-level sessions, hand off in-progress work, report summaries back, and archive on completion.",
	cardBadgeProposal:  "Suggested session",
	cardContextFresh:   "Fresh context",
	cardContextFork:    "Forked context",
	cardWorktreeLabel:  "Git Worktree",
	cardModelLabel:     "Model",
	cardEffortLabel:    "Thinking",
	cardStartBtn:       "Start",
	cardStartingBtn:    "Starting…",
	cardDismissBtn:     "Dismiss",
	cardCollapseBtn:    "Collapse",
	cardExpandBtn:      "Expand",
	cardStartedPrefix:  "Opened session",
	cardOpenTip:        "Open linked session",
	cardInheritedNote:  "Proposed in original chat",
	cardDismissedBadge: "Dismissed",
	cardExpiredBadge:   "Expired",
	handOffTitle:       "Handed off to session",
	offerHeadline:      "Open a new session?",
	offerNeverAskBtn:   "Don't ask again",
	offerStayHereBtn:   "Stay here",
	offerOpenNewBtn:    "Open new session",
	envSectionTitle:    "Linked sessions",
	settingsOffersName: "Ask before opening a new session",
	settingsOffersDesc: "Ask above the composer before opening a separate session for a task. When turned off, the assistant continues in the current session.",
	cmdViewLinkedTitle: "View linked sessions",
	cmdViewLinkedEmpty: "No linked sessions for the current chat",
	cmdOpenLinkedSub:   "Jump to linked session",
	statusRunning:      "Running",
	statusWaiting:      "Waiting for approval",
	statusDone:         "Done",
	statusFailed:       "Failed",
	statusArchived:     "Archived",
	statusIdle:         "Idle",
	effortOff:          "Off",
	effortLow:          "Low",
	effortMedium:       "Medium",
	effortHigh:         "High",
	modelDefault:       "Default model",
}
