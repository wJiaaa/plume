// Package spawnsession 实现 plume.spawn-session（开新会话 / 移交 / 归档）的 L3 原生 MyGo UI 插件。
// 本包严禁反向导入 plume/internal/app/shell，亦严禁直引 internal/plugin/host 或 pkg/pluginsdk。
// messages.go 提供本插件独立维护的中英双语界面文案（对齐 Electron packages/builtin/spawn-session/src/messages.ts）。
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
	cardWritingPrefix  string
	cardNotedPrefix    string
	cardWorktreeLabel  string
	worktreeOnTip      string
	worktreeOffTip     string
	cardModelLabel     string
	cardEffortLabel    string
	cardStartBtn       string
	cardStartingBtn    string
	cardStartTip       string
	cardDismissTip     string
	cardStartedPrefix  string
	cardOpenTip        string
	cardInheritedNote  string
	cardDismissedBadge string
	cardWithdrawnBadge string
	cardExpiredBadge   string
	handOffTitle       string
	offerHeadline      string
	offerWaiting       string
	offerNeverAskBtn   string
	offerNeverTip      string
	offerStayHereBtn   string
	offerOpenNewBtn    string
	offerNewTip        string
	offerOfferedPrefix string
	offerChoiceNew     string
	offerChoiceHere    string
	offerCollapseTip   string
	offerExpandTip     string
	envSectionTitle    string
	settingsOffersName string
	settingsOffersDesc string
	cmdViewLinkedTitle string
	cmdViewLinkedEmpty string
	cmdOpenLinkedSub   string
	statusRunning      string
	statusWaiting      string
	statusDone         string
	statusStopped      string
	statusFailed       string
	statusStarted      string
	statusArchived     string
	effortOff          string
	effortLow          string
	effortMedium       string
	effortHigh         string
	modelDefault       string
}

func currentUIContext() (c *ui.Context) {
	defer func() { _ = recover() }()
	return ui.Current()
}

func currentUILocale() string {
	if c := currentUIContext(); c != nil {
		return strings.TrimSpace(ui.Untrack(c.Locale))
	}
	return ""
}

func readLocalesForUI(c *ui.Context, m locales.Messages) func() locales.Messages {
	return func() locales.Messages {
		if c != nil {
			if loc := strings.TrimSpace(c.Locale()); loc != "" {
				return locales.In(loc)
			}
		}
		return m
	}
}

func readStringsForUI(c *ui.Context, m locales.Messages) func() uiStrings {
	readM := readLocalesForUI(c, m)
	return func() uiStrings {
		return stringsForMessages(readM())
	}
}

func isEnglishContext(m locales.Messages) bool {
	if loc := strings.ToLower(currentUILocale()); loc != "" {
		return strings.HasPrefix(loc, "en")
	}
	return strings.EqualFold(strings.TrimSpace(m.SettingsTitle()), "Settings")
}

func stringsFor(m locales.Messages) uiStrings {
	if isEnglishContext(m) {
		return enStrings
	}
	return zhStrings
}

func stringsForMessages(m locales.Messages) uiStrings {
	if strings.EqualFold(strings.TrimSpace(m.SettingsTitle()), "Settings") {
		return enStrings
	}
	return zhStrings
}

func (s uiStrings) envAttention(waiting int) string {
	if waiting <= 0 {
		return ""
	}
	if s.envSectionTitle == "Related chats" {
		if waiting == 1 {
			return "1 related chat waiting for approval"
		}
		return fmt.Sprintf("%d related chats waiting for approval", waiting)
	}
	return fmt.Sprintf("%d 个关联会话等待审批", waiting)
}

func (s uiStrings) cmdLinkedSubtitle(count int) string {
	if s.envSectionTitle == "Related chats" {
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
	cardWritingPrefix:  "建议新会话",
	cardNotedPrefix:    "建议了新会话",
	cardWorktreeLabel:  "工作树",
	worktreeOnTip:      "将在独立工作树里开始这个会话（点击关闭）",
	worktreeOffTip:     "在独立工作树里开始这个会话",
	cardModelLabel:     "模型",
	cardEffortLabel:    "思考档位",
	cardStartBtn:       "开始",
	cardStartingBtn:    "正在开启…",
	cardStartTip:       "在这个项目里另开一个会话去做，当前对话不动",
	cardDismissTip:     "收起这条建议",
	cardStartedPrefix:  "新会话",
	cardOpenTip:        "打开关联会话",
	cardInheritedNote:  "在原对话里提的",
	cardDismissedBadge: "已收起",
	cardWithdrawnBadge: "已撤回",
	cardExpiredBadge:   "已过期",
	handOffTitle:       "移交给新会话",
	offerHeadline:      "要另开一个会话吗？",
	offerWaiting:       "等你选要不要另开会话",
	offerNeverAskBtn:   "以后不再问",
	offerNeverTip:      "以后都在当前对话里做，不再弹这张卡",
	offerStayHereBtn:   "就在这里做",
	offerOpenNewBtn:    "开新会话",
	offerNewTip:        "另开一个会话去做这件事，这个对话接着做手上的事",
	offerOfferedPrefix: "问过要不要另开会话",
	offerChoiceNew:     "另开会话",
	offerChoiceHere:    "就在这里做",
	offerCollapseTip:   "收起卡片",
	offerExpandTip:     "展开卡片",
	envSectionTitle:    "关联会话",
	settingsOffersName: "另开会话前先问我",
	settingsOffersDesc: "你在对话里提了一件和手上的事无关的新任务时，先问你要另开一个会话，还是就在当前对话里做",
	cmdViewLinkedTitle: "查看关联会话",
	cmdViewLinkedEmpty: "当前会话暂无关联会话",
	cmdOpenLinkedSub:   "跳转到关联会话",
	statusRunning:      "进行中",
	statusWaiting:      "等待处理",
	statusDone:         "已完成",
	statusStopped:      "已停止",
	statusFailed:       "没跑完",
	statusStarted:      "已开始",
	statusArchived:     "已归档",
	effortOff:          "关闭",
	effortLow:          "低",
	effortMedium:       "中",
	effortHigh:         "高",
	modelDefault:       "默认模型",
}

var enStrings = uiStrings{
	pluginName:         "Spawn & Hand Off Sessions",
	pluginDesc:         "Propose or launch linked top-level sessions, hand off in-progress work, report summaries back, and archive on completion.",
	cardWritingPrefix:  "Suggesting a chat",
	cardNotedPrefix:    "Suggested a chat",
	cardWorktreeLabel:  "Worktree",
	worktreeOnTip:      "Starts in its own worktree (click to disable)",
	worktreeOffTip:     "Start in an isolated worktree",
	cardModelLabel:     "Model",
	cardEffortLabel:    "Thinking",
	cardStartBtn:       "Start",
	cardStartingBtn:    "Starting…",
	cardStartTip:       "Runs it as a separate chat in this project. You stay where you are.",
	cardDismissTip:     "Dismiss suggestion",
	cardStartedPrefix:  "New chat",
	cardOpenTip:        "Open linked session",
	cardInheritedNote:  "Made in the original chat",
	cardDismissedBadge: "Dismissed",
	cardWithdrawnBadge: "Withdrawn",
	cardExpiredBadge:   "Expired",
	handOffTitle:       "Handed off to a new chat",
	offerHeadline:      "Start a separate chat for this?",
	offerWaiting:       "Waiting for you to choose where to do it",
	offerNeverAskBtn:   "Don't ask again",
	offerNeverTip:      "Always do it in the current chat and stop showing this card",
	offerStayHereBtn:   "Do it here",
	offerOpenNewBtn:    "New chat",
	offerNewTip:        "Do it in a separate chat; this one keeps going with the current work",
	offerOfferedPrefix: "Asked about a separate chat",
	offerChoiceNew:     "Separate chat",
	offerChoiceHere:    "Done here",
	offerCollapseTip:   "Collapse card",
	offerExpandTip:     "Expand card",
	envSectionTitle:    "Related chats",
	settingsOffersName: "Ask before starting a separate chat",
	settingsOffersDesc: "When you bring up a task unrelated to the current work, ask whether to start a separate chat or do it in this one",
	cmdViewLinkedTitle: "View linked sessions",
	cmdViewLinkedEmpty: "No linked sessions for the current chat",
	cmdOpenLinkedSub:   "Jump to linked session",
	statusRunning:      "Running",
	statusWaiting:      "Waiting",
	statusDone:         "Done",
	statusStopped:      "Stopped",
	statusFailed:       "Stopped short",
	statusStarted:      "Started",
	statusArchived:     "Archived",
	effortOff:          "Off",
	effortLow:          "Low",
	effortMedium:       "Medium",
	effortHigh:         "High",
	modelDefault:       "Default model",
}
