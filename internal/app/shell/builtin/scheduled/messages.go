// messages.go 提供 plume.scheduled 插件自包含的中英双语文案与时间/错误格式化辅助，避免改动全局 locales 生成文件。
package scheduled

import (
	"errors"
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
	PluginName            string
	PluginDesc            string
	PageTitle             string
	PageSubtitleEmpty     string
	NewTaskBtn            string
	EmptyTitle            string
	EmptySubtitle         string
	NewCardTitle          string
	CreateBtn             string
	CancelBtn             string
	SaveBtn               string
	ResetBtn              string
	RunNowBtn             string
	DeleteTip             string
	NamePlaceholder       string
	PromptLabel           string
	PromptPlaceholder     string
	ProjectLabel          string
	ProjectNone           string
	ScheduleDaily         string
	ScheduleInterval      string
	DailyTimeLabel        string
	IntervalUnit          string
	EnabledLabel          string
	StatusIdle            string
	StatusRunning         string
	StatusWaitingApproval string
	StatusDone            string
	StatusFailed          string
	LastRunNever          string
	LastRunPrefix         string
	NextRunPrefix         string
	OpenLastSessionBtn    string
	AlertViewBtn          string
	AlertDismissBtn       string
	NotifyFailedStatus    string
	CmdKGroupFallback     string
	CmdKOpenTitle         string
	CmdKCheckNowTitle     string
	CmdKCheckNowSub       string
	SettingsTotalLabel    string
	SettingsEnabledLbl    string
	SettingsUnseenLbl     string
	SettingsPolicyTitle   string
	SettingsPolicyDesc    string
	SettingsOpenPageBtn   string
	ToastAlreadyRunning   string
	ToastRunStarted       string
	ToastRunFailed        string
	ToastNoDueTasks       string
	ErrEmptyName          string
	ErrEmptyPrompt        string
	ErrInvalidDailyTime   string
	ErrInvalidInterval    string
	ErrGeneric            string
	English               bool
}

var zhText = uiText{
	PluginName:            "定时任务",
	PluginDesc:            "按每日固定时刻或分钟间隔自动在绑定项目下开启新顶层会话执行提示词，支持不叠跑守卫、启动补跑与失败提醒。",
	PageTitle:             "定时任务",
	PageSubtitleEmpty:     "暂无定时任务",
	NewTaskBtn:            "新建定时任务",
	EmptyTitle:            "还没有定时任务",
	EmptySubtitle:         "创建后会在设定时间自动开启新顶层会话执行提示词；应用关闭期间错过的任务会在下次启动 5 秒后补跑一次。",
	NewCardTitle:          "新建定时任务",
	CreateBtn:             "创建任务",
	CancelBtn:             "取消",
	SaveBtn:               "保存",
	ResetBtn:              "撤销",
	RunNowBtn:             "立即运行一次",
	DeleteTip:             "删除定时任务",
	NamePlaceholder:       "任务名称，例如：每日代码巡检",
	PromptLabel:           "执行提示词",
	PromptPlaceholder:     "输入到点后要发给新会话的提示词…",
	ProjectLabel:          "绑定项目",
	ProjectNone:           "未绑定项目（通用对话）",
	ScheduleDaily:         "每天",
	ScheduleInterval:      "每隔 N 分钟",
	DailyTimeLabel:        "HH:MM",
	IntervalUnit:          "分钟",
	EnabledLabel:          "启用定时任务",
	StatusIdle:            "待运行",
	StatusRunning:         "运行中",
	StatusWaitingApproval: "等待你的批准",
	StatusDone:            "已完成",
	StatusFailed:          "运行失败",
	LastRunNever:          "从未运行",
	LastRunPrefix:         "上次运行：",
	NextRunPrefix:         "下次计划：",
	OpenLastSessionBtn:    "查看上次会话",
	AlertViewBtn:          "查看",
	AlertDismissBtn:       "忽略",
	NotifyFailedStatus:    "定时任务失败",
	CmdKGroupFallback:     "操作",
	CmdKOpenTitle:         "定时任务",
	CmdKCheckNowTitle:     "立即检查定时任务",
	CmdKCheckNowSub:       "扫描并触发已到期的启用任务",
	SettingsTotalLabel:    "任务总数",
	SettingsEnabledLbl:    "已启用",
	SettingsUnseenLbl:     "未看失败",
	SettingsPolicyTitle:   "调度与补跑策略",
	SettingsPolicyDesc:    "应用启动 5 秒后检查一次，对关闭期间错过周期的启用任务仅补跑一次；若上次触发的会话仍在运行则跳过本轮不叠跑；空闲等待时不占用系统防休眠。",
	SettingsOpenPageBtn:   "打开定时任务页",
	ToastAlreadyRunning:   "上次触发的会话仍在运行，已跳过重叠执行。",
	ToastRunStarted:       "已启动定时任务：",
	ToastRunFailed:        "定时任务启动失败：",
	ToastNoDueTasks:       "当前没有到期的定时任务。",
	ErrEmptyName:          "请填写任务名称。",
	ErrEmptyPrompt:        "请填写执行提示词。",
	ErrInvalidDailyTime:   "每日时刻格式须为 24 小时制 HH:MM（00:00..23:59）。",
	ErrInvalidInterval:    "间隔分钟数须为 ≥ 1 的整数。",
	ErrGeneric:            "保存定时任务失败：",
	English:               false,
}

var enText = uiText{
	PluginName:            "Scheduled Tasks",
	PluginDesc:            "Runs prompts in new top-level sessions daily or on minute intervals with overlap guard, startup catch-up, and failure alerts.",
	PageTitle:             "Scheduled",
	PageSubtitleEmpty:     "No scheduled tasks",
	NewTaskBtn:            "New Scheduled Task",
	EmptyTitle:            "No scheduled tasks yet",
	EmptySubtitle:         "Tasks start a fresh top-level session on schedule. Missed runs while the app was closed catch up once 5s after launch.",
	NewCardTitle:          "New Scheduled Task",
	CreateBtn:             "Create",
	CancelBtn:             "Cancel",
	SaveBtn:               "Save",
	ResetBtn:              "Reset",
	RunNowBtn:             "Run now",
	DeleteTip:             "Delete scheduled task",
	NamePlaceholder:       "Task name, e.g. Daily repo check",
	PromptLabel:           "Prompt",
	PromptPlaceholder:     "Enter the prompt sent to the new session…",
	ProjectLabel:          "Project",
	ProjectNone:           "No project (general chat)",
	ScheduleDaily:         "Daily",
	ScheduleInterval:      "Every N min",
	DailyTimeLabel:        "HH:MM",
	IntervalUnit:          "min",
	EnabledLabel:          "Enable scheduled task",
	StatusIdle:            "Idle",
	StatusRunning:         "Running",
	StatusWaitingApproval: "Waiting for your approval",
	StatusDone:            "Done",
	StatusFailed:          "Failed",
	LastRunNever:          "Never run",
	LastRunPrefix:         "Last run: ",
	NextRunPrefix:         "Next: ",
	OpenLastSessionBtn:    "Open last session",
	AlertViewBtn:          "View",
	AlertDismissBtn:       "Dismiss",
	NotifyFailedStatus:    "Scheduled task failed",
	CmdKGroupFallback:     "Actions",
	CmdKOpenTitle:         "Scheduled Tasks",
	CmdKCheckNowTitle:     "Check Scheduled Tasks Now",
	CmdKCheckNowSub:       "Scan and trigger any enabled due tasks",
	SettingsTotalLabel:    "Total tasks",
	SettingsEnabledLbl:    "Enabled",
	SettingsUnseenLbl:     "Unseen failures",
	SettingsPolicyTitle:   "Scheduling & Catch-up Policy",
	SettingsPolicyDesc:    "Checks 5 seconds after launch and catches up missed enabled tasks once (no burst). Skips overlapping runs while the previous session is still active, and never holds keep-awake while idle.",
	SettingsOpenPageBtn:   "Open Scheduled Tasks",
	ToastAlreadyRunning:   "Previous run is still active; overlapping execution skipped.",
	ToastRunStarted:       "Started scheduled task: ",
	ToastRunFailed:        "Failed to start scheduled task: ",
	ToastNoDueTasks:       "No scheduled tasks are currently due.",
	ErrEmptyName:          "Task name is required.",
	ErrEmptyPrompt:        "Prompt is required.",
	ErrInvalidDailyTime:   "Daily time must use 24-hour HH:MM format (00:00..23:59).",
	ErrInvalidInterval:    "Interval must be at least 1 minute.",
	ErrGeneric:            "Failed to save task: ",
	English:               true,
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

func textForUI(c *ui.Context, m locales.Messages) uiText {
	if c != nil {
		if loc := strings.TrimSpace(c.Locale()); loc != "" {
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

func statusLabel(t uiText, st domain.RunStatus) string {
	switch st {
	case domain.StatusRunning:
		return t.StatusRunning
	case domain.StatusDone:
		return t.StatusDone
	case domain.StatusFailed:
		return t.StatusFailed
	default:
		return t.StatusIdle
	}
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

func formatAlertTitle(t uiText, unseen []domain.Task) string {
	if len(unseen) == 0 {
		return ""
	}
	first := unseen[0].Name
	if len(unseen) == 1 {
		if t.English {
			return fmt.Sprintf("Scheduled task failed: %s", first)
		}
		return fmt.Sprintf("定时任务运行失败：%s", first)
	}
	if t.English {
		return fmt.Sprintf("Scheduled tasks failed: %s (+%d more)", first, len(unseen)-1)
	}
	return fmt.Sprintf("定时任务运行失败：%s 等 %d 项", first, len(unseen))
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

func formatTimestampShort(ms int64, now time.Time) string {
	if ms <= 0 {
		return ""
	}
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	ts := time.UnixMilli(ms).In(loc)
	if ts.Year() == now.Year() && ts.YearDay() == now.YearDay() {
		return ts.Format("15:04")
	}
	return ts.Format("01-02 15:04")
}

func formatNextRunShort(t uiText, next time.Time, now time.Time) string {
	if next.IsZero() {
		return ""
	}
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	n := next.In(loc)
	if n.Year() == now.Year() && n.YearDay() == now.YearDay() {
		return n.Format("15:04")
	}
	tomorrow := now.AddDate(0, 0, 1)
	if n.Year() == tomorrow.Year() && n.YearDay() == tomorrow.YearDay() {
		if t.English {
			return "Tomorrow " + n.Format("15:04")
		}
		return "明天 " + n.Format("15:04")
	}
	return n.Format("01-02 15:04")
}

func validationErrorText(t uiText, err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, domain.ErrEmptyName):
		return t.ErrEmptyName
	case errors.Is(err, domain.ErrEmptyPrompt):
		return t.ErrEmptyPrompt
	case errors.Is(err, domain.ErrInvalidDailyTime):
		return t.ErrInvalidDailyTime
	case errors.Is(err, domain.ErrInvalidInterval):
		return t.ErrInvalidInterval
	default:
		return t.ErrGeneric + err.Error()
	}
}

func clipRunes(s string, maxRunes int) string {
	trimmed := strings.TrimSpace(s)
	r := []rune(trimmed)
	if len(r) <= maxRunes {
		return trimmed
	}
	return strings.TrimSpace(string(r[:maxRunes])) + "…"
}
