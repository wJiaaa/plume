// Package sidechat 实现 plume.side-chat 侧边聊天内置插件的 L3 原生 MyGo UI、顶层多标签面板、交办卡、快捷键与设置表单。
// messages.go 提供对齐旧版 Electron side-chat 的自包含中英双语文案，不修改仓库公共 locales 目录。
package sidechat

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
)

type sideMessages struct {
	en bool
}

func currentUIContext() (ctx *ui.Context) {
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

func readSideMessages(c *ui.Context, m locales.Messages) func() sideMessages {
	readM := readLocalesForUI(c, m)
	return func() sideMessages {
		return msgFromLocale(readM())
	}
}

func msgFor(m locales.Messages) sideMessages {
	if loc := currentUILocale(); loc != "" {
		return sideMessages{en: strings.HasPrefix(strings.ToLower(loc), "en")}
	}
	return msgFromLocale(m)
}

func msgFromLocale(m locales.Messages) sideMessages {
	return sideMessages{en: strings.HasPrefix(m.MenuAboutApp(), "About")}
}

func (t sideMessages) pick(zh, en string) string {
	if t.en {
		return en
	}
	return zh
}

func (t sideMessages) PluginName() string { return t.pick("侧边聊天", "Side chat") }
func (t sideMessages) PluginDesc() string {
	return t.pick(
		"在右侧面板围绕当前主会话开启旁路多标签子会话，不污染主转录、支持增量上下文同步与跨会话交办。",
		"Run multi-tab side conversations alongside the main chat without polluting the main transcript, with incremental context sync and task dispatch.",
	)
}

func (t sideMessages) PanelTitle() string { return t.pick("侧边聊天", "Side chat") }
func (t sideMessages) PanelDesc() string {
	return t.pick("围绕当前对话聊一聊，不进这个对话", "Talk about this conversation without adding to it")
}
func (t sideMessages) EmptySubtitle() string {
	return t.pick("围绕当前对话聊一聊", "Talk about the current conversation")
}
func (t sideMessages) ComposerPlaceholder() string {
	return t.pick("问点关于这个会话的事", "Ask something about this session")
}

func (t sideMessages) CloseConfirmTitle() string {
	return t.pick("关闭侧边聊天？", "Close the side chat?")
}
func (t sideMessages) CloseConfirmDetail() string {
	return t.pick("这个侧边聊天将被删除，且无法恢复。", "This side chat will be deleted and can't be restored.")
}
func (t sideMessages) CloseConfirmDontAsk() string {
	return t.pick("不再询问", "Don't ask again")
}
func (t sideMessages) Cancel() string         { return t.pick("取消", "Cancel") }
func (t sideMessages) CloseAndDelete() string { return t.pick("关闭侧边聊天", "Close side chat") }

func (t sideMessages) TaskStatusQueued() string { return t.pick("排队中", "Queued") }
func (t sideMessages) TaskStatusRunning() string {
	return t.pick("主会话执行中", "The main conversation is busy")
}
func (t sideMessages) TaskStatusDone() string      { return t.pick("已完成", "Done") }
func (t sideMessages) TaskStatusFailed() string    { return t.pick("失败", "Failed") }
func (t sideMessages) TaskStatusCancelled() string { return t.pick("已中断", "Interrupted") }
func (t sideMessages) CancelTaskTooltip() string {
	return t.pick("撤回这个任务", "Withdraw this task")
}
func (t sideMessages) RunNowTaskTooltip() string {
	return t.pick("立即执行", "Run now")
}
func (t sideMessages) RetryTaskTooltip() string {
	return t.pick("重试或继续", "Retry or continue")
}
func (t sideMessages) RemoveTaskTooltip() string {
	return t.pick("从列表移除", "Remove from list")
}

func (t sideMessages) DispatchCardBadge() string { return t.pick("任务交办", "Task dispatch") }
func (t sideMessages) DispatchDoneMain() string {
	return t.pick("已交给主会话", "Sent to main session")
}
func (t sideMessages) DispatchDoneExisting(title string) string {
	if t.en {
		return fmt.Sprintf("Sent to “%s”", title)
	}
	return fmt.Sprintf("已交给「%s」", title)
}
func (t sideMessages) DispatchDoneNew() string  { return t.pick("新会话", "New chat") }
func (t sideMessages) DispatchDoneHere() string { return t.pick("在这里做", "Do it here") }
func (t sideMessages) DispatchToMain() string   { return t.pick("交给主会话", "Main session") }
func (t sideMessages) DispatchToMainTip() string {
	return t.pick("排进主会话的队列，它做完手上的活再做", "Queue it on the main session, after what it is doing now")
}
func (t sideMessages) DispatchContinue(title string) string {
	if t.en {
		return fmt.Sprintf("Continue in “%s”", title)
	}
	return fmt.Sprintf("交给「%s」接着做", title)
}
func (t sideMessages) DispatchContinueTip() string {
	return t.pick("把要改的发给这个会话，在它已有的改动上接着做", "Send the changes to this session and let it carry on from its earlier work")
}
func (t sideMessages) DispatchToNew() string { return t.pick("开新会话", "New session") }
func (t sideMessages) DispatchToNewTip() string {
	return t.pick("在这个项目里另开一个会话去做，主会话不动", "Do it in a separate conversation in this project; the main session is left alone")
}
func (t sideMessages) DispatchDoHere() string { return t.pick("在这里做", "Do it here") }
func (t sideMessages) DispatchDoHereTip() string {
	return t.pick("就在这个侧边聊天里做", "Do it in this side chat")
}
func (t sideMessages) DispatchReportBack() string {
	return t.pick("做完送回", "Report back")
}
func (t sideMessages) DispatchReportBackOnTip() string {
	return t.pick("做完送回：它每做完一轮，结果交回这个侧边聊天（点了关掉）", "Report back: each time it finishes a turn, the result comes back to this side chat (click to turn off)")
}
func (t sideMessages) DispatchReportBackOffTip() string {
	return t.pick("做完不送回：结果只留在那个会话里（点了打开）", "No report back: the result stays in that session (click to turn on)")
}
func (t sideMessages) DispatchModelLabel() string { return t.pick("模型", "Model") }
func (t sideMessages) DispatchModelInherit() string {
	return t.pick("默认模型", "Default model")
}
func (t sideMessages) DispatchEffortLabel() string {
	return t.pick("思考档位", "Thinking effort")
}
func (t sideMessages) DispatchEffortInherit() string {
	return t.pick("默认档位", "Default effort")
}
func (t sideMessages) DispatchStatusFailed() string {
	return t.pick("没跑完", "Stopped short")
}
func (t sideMessages) DispatchSendToSessionPrompt(title, targetID, instruction string) string {
	if t.en {
		return fmt.Sprintf("Please call send_to_session to continue this task in session %q (ID: %s):\n\n%s", title, targetID, instruction)
	}
	return fmt.Sprintf("请调用 send_to_session 工具把以下任务发给会话「%s」（ID: %s）接着做：\n\n%s", title, targetID, instruction)
}
func (t sideMessages) DispatchOpenSessionTip() string {
	return t.pick("打开目标会话", "Open session")
}

func (t sideMessages) CmdToggleTitle() string {
	return t.pick("打开或收起侧边聊天", "Toggle side chat")
}
func (t sideMessages) CmdNewTabTitle() string {
	return t.pick("新建侧边聊天标签", "New side chat tab")
}
func (t sideMessages) SlashBtwDesc() string {
	return t.pick("另开一个侧边聊天问这句话，不进这个对话", "Ask this in a new side chat, without adding it to this conversation")
}
func (t sideMessages) SlashBtwArgHint() string { return t.pick("要问的话", "question") }
func (t sideMessages) SelectionAskLabel() string {
	return t.pick("在侧边聊天中提问", "Ask in side chat")
}
func (t sideMessages) QueueOpenLabel() string {
	return t.pick("在侧边聊天中打开", "Open in side chat")
}

func (t sideMessages) SettingsConfirmCloseLabel() string {
	return t.pick("关闭标签前确认", "Confirm before closing tab")
}
func (t sideMessages) SettingsConfirmCloseHint() string {
	return t.pick("关闭已有消息的侧边聊天会删除该子会话，开启后关闭前弹出确认框。", "Closing a side chat with messages deletes its sub-session. Show a confirmation dialog first.")
}
func (t sideMessages) SettingsShortcutsLabel() string { return t.pick("快捷入口", "Shortcuts") }
func (t sideMessages) SettingsShortcutPanel() string  { return t.pick("开关面板", "Toggle panel") }
func (t sideMessages) SettingsShortcutBtw() string    { return t.pick("主框提问", "Quick ask") }

func sideChatShortcutLabel() string {
	if runtime.GOOS == "darwin" {
		return "⌥⌘S"
	}
	return "Ctrl+Alt+S"
}
