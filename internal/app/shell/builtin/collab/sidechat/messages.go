// Package sidechat 实现 plume.side-chat 侧边聊天内置插件的 L3 原生 MyGo UI、面板多标签、交办卡、快捷键与设置表单。
// messages.go 提供本插件自包含的中英双语文案，不修改仓库公共 locales 目录。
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

func msgFor(c *ui.Context, m locales.Messages) sideMessages {
	if c != nil {
		if loc := strings.TrimSpace(c.Locale()); loc != "" {
			return sideMessages{en: strings.HasPrefix(strings.ToLower(loc), "en")}
		}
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

func (t sideMessages) PluginName() string { return t.pick("侧边聊天", "Side Chat") }
func (t sideMessages) PluginDesc() string {
	return t.pick(
		"在右侧面板围绕当前主会话开启旁路多标签子会话，不污染主转录、支持增量上下文同步与跨会话交办。",
		"Run multi-tab side conversations alongside the main chat without polluting the main transcript, with incremental context sync and task dispatch.",
	)
}

func (t sideMessages) PanelTitle() string { return t.pick("侧边聊天", "Side Chat") }
func (t sideMessages) PanelDesc() string {
	return t.pick("围绕当前主会话的旁路对话", "Side conversation alongside the main chat")
}

func (t sideMessages) TabDefaultTitle(index int) string {
	if t.en {
		return fmt.Sprintf("Side %d", index)
	}
	return fmt.Sprintf("侧边 %d", index)
}

func (t sideMessages) NewTabTooltip() string {
	return t.pick("新建侧边聊天标签", "New side chat tab")
}
func (t sideMessages) CloseTabTooltip() string {
	return t.pick("关闭侧边聊天标签", "Close side chat tab")
}
func (t sideMessages) UnreadDotLabel() string { return t.pick("有新回复", "Unread reply") }
func (t sideMessages) NoMainSessionHint() string {
	return t.pick("先打开或开始一个主会话，再使用侧边聊天。", "Open or start a main session before using Side Chat.")
}
func (t sideMessages) ParentReadOnlyBadge() string {
	return t.pick("主会话处于计划模式，侧边聊天已同步只读", "Main chat is in Plan Mode — Side Chat synced to read-only")
}

func (t sideMessages) CloseConfirmTitle() string {
	return t.pick("关闭这个侧边聊天？", "Close this side chat?")
}
func (t sideMessages) CloseConfirmDetail(title string) string {
	if t.en {
		return fmt.Sprintf("Closing %q permanently deletes this side-chat sub-session and its messages.", title)
	}
	return fmt.Sprintf("关闭「%s」将永久删除该侧边聊天子会话及其全部记录。", title)
}
func (t sideMessages) CloseConfirmDontAsk() string {
	return t.pick("以后不再询问", "Don't ask again")
}
func (t sideMessages) Cancel() string         { return t.pick("取消", "Cancel") }
func (t sideMessages) CloseAndDelete() string { return t.pick("关闭并删除", "Close & Delete") }

func (t sideMessages) TaskStripHeader(n int) string {
	if t.en {
		return fmt.Sprintf("Main Chat Tasks (%d)", n)
	}
	return fmt.Sprintf("交办给主会话 (%d)", n)
}
func (t sideMessages) TaskStatusQueued() string    { return t.pick("排队中", "Queued") }
func (t sideMessages) TaskStatusRunning() string   { return t.pick("运行中", "Running") }
func (t sideMessages) TaskStatusDone() string      { return t.pick("已完成", "Done") }
func (t sideMessages) TaskStatusFailed() string    { return t.pick("失败", "Failed") }
func (t sideMessages) TaskStatusCancelled() string { return t.pick("已取消", "Cancelled") }
func (t sideMessages) CancelTaskTooltip() string {
	return t.pick("取消交办任务", "Cancel dispatched task")
}

func (t sideMessages) DispatchCardBadge() string { return t.pick("任务交办", "Task Dispatch") }
func (t sideMessages) DispatchPending() string {
	return t.pick("待选择去处", "Choose destination")
}
func (t sideMessages) DispatchDoneMain() string {
	return t.pick("已交给主会话", "Sent to main chat")
}
func (t sideMessages) DispatchDoneExisting() string {
	return t.pick("已交给会话", "Sent to session")
}
func (t sideMessages) DispatchDoneNew() string {
	return t.pick("已开新会话", "Started new session")
}
func (t sideMessages) DispatchDoneHere() string { return t.pick("在此处继续", "Continuing here") }
func (t sideMessages) DispatchToMain() string   { return t.pick("交给主会话", "Send to Main") }
func (t sideMessages) DispatchToExisting() string {
	return t.pick("交给已开会话接着做", "Send to Open Session")
}
func (t sideMessages) DispatchToNew() string  { return t.pick("开新会话", "Start New Session") }
func (t sideMessages) DispatchDoHere() string { return t.pick("在这里做", "Do It Here") }
func (t sideMessages) DispatchReportBack() string {
	return t.pick("做完送回", "Report back when done")
}
func (t sideMessages) DispatchModelLabel() string { return t.pick("模型", "Model") }
func (t sideMessages) DispatchModelInherit() string {
	return t.pick("跟随当前模型", "Follow current model")
}
func (t sideMessages) DispatchNoVisiblePeers() string {
	return t.pick("暂无同项目或同仓库的已开会话", "No open sessions in the same project or repo")
}
func (t sideMessages) DispatchOpenSessionTip() string {
	return t.pick("打开目标会话", "Open session")
}
func (t sideMessages) DispatchPickSessionHint() string {
	return t.pick("选择目标会话：", "Choose target session:")
}

func (t sideMessages) CmdToggleTitle() string {
	return t.pick("打开或收起侧边聊天", "Toggle Side Chat")
}
func (t sideMessages) CmdNewTabTitle() string {
	return t.pick("新建侧边聊天标签", "New Side Chat Tab")
}
func (t sideMessages) SlashBtwDesc() string {
	return t.pick("在侧边聊天中顺便提问（不打断主会话）", "Ask a side question in Side Chat without interrupting the main chat")
}
func (t sideMessages) SlashBtwArgHint() string { return t.pick("[问题]", "[question]") }
func (t sideMessages) SelectionAskLabel() string {
	return t.pick("在侧边聊天中提问", "Ask in Side Chat")
}
func (t sideMessages) QueueOpenLabel() string {
	return t.pick("在侧边聊天中打开", "Open in Side Chat")
}

func (t sideMessages) SettingsModelLabel() string {
	return t.pick("侧边聊天默认模型", "Default Side Chat Model")
}
func (t sideMessages) SettingsModelHint() string {
	return t.pick("新建侧边聊天标签时使用的模型，留空则跟随主会话。", "Model used for new side-chat tabs; follows the main session when unset.")
}
func (t sideMessages) SettingsModelFollowMain() string {
	return t.pick("跟随主会话", "Follow main session")
}
func (t sideMessages) SettingsConfirmCloseLabel() string {
	return t.pick("关闭标签前确认", "Confirm before closing tab")
}
func (t sideMessages) SettingsConfirmCloseHint() string {
	return t.pick("关闭侧边聊天标签会永久删除该子会话，开启后关闭前弹出确认框。", "Closing a side-chat tab permanently deletes its sub-session. Show a confirmation dialog first.")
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
