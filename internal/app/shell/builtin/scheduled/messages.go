// messages.go 提供 plume.scheduled 插件自包含的中英双语文案与时间格式化辅助（逐项对齐旧版 Electron）。
package scheduled

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/scheduled"
)

type uiText struct {
	PluginName          string
	PluginDesc          string
	Title               string
	Intro               string
	NewBtn              string
	NewTaskName         string
	SamplePrompt        string
	Empty               string
	EmptyHint           string
	Paused              string
	RunNow              string
	DeleteDetail        string
	DeleteBtn           string
	CancelBtn           string
	PromptLabel         string
	Daily               string
	Every               string
	DailyTime           string
	IntervalMinutes     string
	Minutes             string
	NoWorkspace         string
	Never               string
	OpenLast            string
	Running             string
	Waiting             string
	LookBtn             string
	DismissFailures     string
	NameAriaLabel       string
	EnabledAriaLabel    string
	NotifyFailedStatus  string
	CmdKGroupFallback   string
	CmdKOpenTitle       string
	CmdKCheckNowTitle   string
	CmdKCheckNowSub     string
	PageSubtitleEmpty   string
	SettingsTotalLabel  string
	SettingsEnabledLbl  string
	SettingsUnseenLbl   string
	SettingsPolicyTitle string
	SettingsPolicyDesc  string
	SettingsOpenPageBtn string
	ToastAlreadyRunning string
	ToastRunFailed      string
	ToastNoDueTasks     string
	English             bool
}

var zhText = uiText{
	PluginName:          "定时任务",
	PluginDesc:          "定时自动发起新会话执行提示词。",
	Title:               "定时任务",
	Intro:               "定时自动发起新会话执行提示词。",
	NewBtn:              "新建",
	NewTaskName:         "新任务",
	SamplePrompt:        "检查一下未提交的改动，指出其中的问题。",
	Empty:               "还没有安排任务。",
	EmptyHint:           "常见用途：每天早上审一遍未提交改动、每小时跑一次测试并报告失败。",
	Paused:              "已停用",
	RunNow:              "立即运行一次",
	DeleteDetail:        "这条定时任务不会再运行，它的提示和时间设置一起删掉。已经跑出来的会话留着。",
	DeleteBtn:           "删除",
	CancelBtn:           "取消",
	PromptLabel:         "提示",
	Daily:               "每天",
	Every:               "每隔",
	DailyTime:           "每天运行时间",
	IntervalMinutes:     "间隔分钟数",
	Minutes:             "分钟",
	NoWorkspace:         "（未设置工作区）",
	Never:               "从未",
	OpenLast:            "打开上次会话",
	Running:             "正在执行",
	Waiting:             "等待你处理",
	LookBtn:             "查看",
	DismissFailures:     "知道了",
	NameAriaLabel:       "任务名称",
	EnabledAriaLabel:    "启用定时任务",
	NotifyFailedStatus:  "定时任务失败",
	CmdKGroupFallback:   "操作",
	CmdKOpenTitle:       "定时任务",
	CmdKCheckNowTitle:   "立即检查定时任务",
	CmdKCheckNowSub:     "扫描并触发已到期的启用任务",
	PageSubtitleEmpty:   "暂无定时任务",
	SettingsTotalLabel:  "任务总数",
	SettingsEnabledLbl:  "已启用",
	SettingsUnseenLbl:   "未看失败",
	SettingsPolicyTitle: "调度与补跑策略",
	SettingsPolicyDesc:  "应用启动 5 秒后检查一次，对关闭期间错过周期的启用任务仅补跑一次；若上次触发的会话仍在运行则跳过本轮不叠跑；空闲等待时不占用系统防休眠。",
	SettingsOpenPageBtn: "打开定时任务页",
	ToastAlreadyRunning: "上次触发的会话仍在运行，已跳过重叠执行。",
	ToastRunFailed:      "定时任务启动失败：",
	ToastNoDueTasks:     "当前没有到期的定时任务。",
	English:             false,
}

var enText = uiText{
	PluginName:          "Scheduled",
	PluginDesc:          "Start a conversation on a schedule and run a prompt in it.",
	Title:               "Scheduled",
	Intro:               "Start a conversation on a schedule and run a prompt in it.",
	NewBtn:              "New",
	NewTaskName:         "New task",
	SamplePrompt:        "Look over the uncommitted changes and tell me what is wrong with them.",
	Empty:               "Nothing scheduled yet.",
	EmptyHint:           "Common uses: review the uncommitted changes each morning, or run the tests hourly and report what failed.",
	Paused:              "Paused",
	RunNow:              "Run it now",
	DeleteDetail:        "It will not run again, and its prompt and timing go with it. The conversations it already produced stay.",
	DeleteBtn:           "Delete",
	CancelBtn:           "Cancel",
	PromptLabel:         "Prompt",
	Daily:               "Daily",
	Every:               "Every",
	DailyTime:           "Time of day",
	IntervalMinutes:     "Interval in minutes",
	Minutes:             "minutes",
	NoWorkspace:         "(no workspace set)",
	Never:               "Never",
	OpenLast:            "Open the last conversation",
	Running:             "Working",
	Waiting:             "Waiting on you",
	LookBtn:             "Look",
	DismissFailures:     "Got it",
	NameAriaLabel:       "Task name",
	EnabledAriaLabel:    "Enable scheduled task",
	NotifyFailedStatus:  "Scheduled task failed",
	CmdKGroupFallback:   "Actions",
	CmdKOpenTitle:       "Scheduled Tasks",
	CmdKCheckNowTitle:   "Check Scheduled Tasks Now",
	CmdKCheckNowSub:     "Scan and trigger any enabled due tasks",
	PageSubtitleEmpty:   "No scheduled tasks",
	SettingsTotalLabel:  "Total tasks",
	SettingsEnabledLbl:  "Enabled",
	SettingsUnseenLbl:   "Unseen failures",
	SettingsPolicyTitle: "Scheduling & Catch-up Policy",
	SettingsPolicyDesc:  "Checks 5 seconds after launch and catches up missed enabled tasks once (no burst). Skips overlapping runs while the previous session is still active, and never holds keep-awake while idle.",
	SettingsOpenPageBtn: "Open Scheduled Tasks",
	ToastAlreadyRunning: "Previous run is still active; overlapping execution skipped.",
	ToastRunFailed:      "Failed to start scheduled task: ",
	ToastNoDueTasks:     "No scheduled tasks are currently due.",
	English:             true,
}

func isEnglishLocaleTag(tag string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(tag)), "en")
}

func isEnglishMessages(m locales.Messages) bool {
	return strings.EqualFold(strings.TrimSpace(m.MenuFile()), "file")
}

func textForMessages(m locales.Messages) uiText {
	if isEnglishMessages(m) {
		return enText
	}
	return zhText
}

func safeCurrentUI() (c *ui.Context) {
	defer func() { _ = recover() }()
	return ui.Current()
}

func textReaderForUI(m locales.Messages) func() uiText {
	c := safeCurrentUI()
	fallback := textForMessages(m)
	if c == nil {
		return func() uiText { return fallback }
	}
	return func() uiText {
		if loc := strings.TrimSpace(c.Locale()); loc != "" {
			if isEnglishLocaleTag(loc) {
				return enText
			}
			return zhText
		}
		return fallback
	}
}

func textForUI(m locales.Messages) uiText {
	if c := safeCurrentUI(); c != nil {
		if loc := strings.TrimSpace(ui.Untrack(c.Locale)); loc != "" {
			if isEnglishLocaleTag(loc) {
				return enText
			}
			return zhText
		}
	}
	return textForMessages(m)
}

func textForApp(a *state.App) uiText {
	if a != nil && a.Host.ChosenLocale != nil {
		if loc := strings.TrimSpace(a.Host.ChosenLocale()); loc != "" {
			if isEnglishLocaleTag(loc) {
				return enText
			}
			return zhText
		}
	}
	if isEnglishLocaleTag(i18n.Locale()) {
		return enText
	}
	return zhText
}

func (t uiText) deleteOne(name string) string {
	if t.English {
		return fmt.Sprintf("Delete the scheduled task “%s”", name)
	}
	return fmt.Sprintf("删除定时任务「%s」", name)
}

func (t uiText) deleteConfirm(name string) string {
	if t.English {
		return fmt.Sprintf("Delete “%s”?", name)
	}
	return fmt.Sprintf("删除「%s」？", name)
}

func (t uiText) hoursAriaLabel() string {
	if t.English {
		return fmt.Sprintf("%s: hours", t.DailyTime)
	}
	return fmt.Sprintf("%s：小时", t.DailyTime)
}

func (t uiText) minutesAriaLabel() string {
	if t.English {
		return fmt.Sprintf("%s: minutes", t.DailyTime)
	}
	return fmt.Sprintf("%s：分钟", t.DailyTime)
}

func (t uiText) lastRunText(when string) string {
	if t.English {
		return fmt.Sprintf("Last run: %s", when)
	}
	return fmt.Sprintf("上次运行：%s", when)
}

func (t uiText) nextRunText(when string) string {
	if t.English {
		return fmt.Sprintf("Next run: %s", when)
	}
	return fmt.Sprintf("下次运行：%s", when)
}

func (t uiText) failedBecause(reason string) string {
	if t.English {
		return fmt.Sprintf("Failed: %s", reason)
	}
	return fmt.Sprintf("失败：%s", reason)
}

func (t uiText) otherFailures(n int) string {
	if t.English {
		return fmt.Sprintf("+%d more", n)
	}
	return fmt.Sprintf("另有 %d 个", n)
}

func (t uiText) failureLine(task domain.Task) string {
	reason := strings.TrimSpace(task.LastError)
	if reason == "" {
		if t.English {
			reason = "unknown error"
		} else {
			reason = "未知错误"
		}
	}
	if strings.TrimSpace(task.LastSessionID) == "" {
		if t.English {
			return fmt.Sprintf("Scheduled task “%s” could not start: %s", task.Name, reason)
		}
		return fmt.Sprintf("定时任务「%s」无法启动：%s", task.Name, reason)
	}
	if t.English {
		return fmt.Sprintf("Scheduled task “%s” failed: %s", task.Name, reason)
	}
	return fmt.Sprintf("定时任务「%s」失败：%s", task.Name, reason)
}

func formatPageSummary(t uiText, total, enabled int) string {
	if total == 0 {
		return t.PageSubtitleEmpty
	}
	if t.English {
		return fmt.Sprintf("%d enabled · %d total", enabled, total)
	}
	return fmt.Sprintf("已启用 %d / 共 %d 项", enabled, total)
}

func formatCheckResultToast(t uiText, triggered int) string {
	if triggered <= 0 {
		return t.ToastNoDueTasks
	}
	if t.English {
		if triggered == 1 {
			return "Triggered 1 due scheduled task."
		}
		return fmt.Sprintf("Triggered %d due scheduled tasks.", triggered)
	}
	return fmt.Sprintf("已触发 %d 个到期定时任务。", triggered)
}

func formatLocaleTime(ts time.Time, t uiText) string {
	if ts.IsZero() {
		return ""
	}
	if t.English {
		return ts.Format("1/2/2006, 3:04:05 PM")
	}
	return ts.Format("2006/1/2 15:04:05")
}

func formatTimestampLocale(ms int64, now time.Time, t uiText) string {
	if ms <= 0 {
		return t.Never
	}
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	return formatLocaleTime(time.UnixMilli(ms).In(loc), t)
}

func describeNextRun(task domain.Task, now time.Time, t uiText) (string, bool) {
	if !task.Enabled {
		return t.Paused, true
	}
	next, ok := domain.ScheduledNextRunAt(task, now)
	if !ok || next.IsZero() {
		return "", false
	}
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	return formatLocaleTime(next.In(loc), t), true
}
