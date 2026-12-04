// doc.go 定义右侧「后台任务（⌘J）」与「调用轨迹（⌘L）」面板的共享文案模型、可注入图标槽位与耗时/时间格式化辅助。
// 本包位于 internal/app/panel/frame/diagnostics，严格遵循 ADR-0005，零横向依赖 settings/desktop/sidebar/chat。
package diagnostics

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	corediag "plume/internal/core/agent/runtime/diagnostics"
	"plume/internal/ui/tokens/icons"
)

// Icons 允许总装层注入扩展图标；未注入字段自动回退 internal/ui/tokens/icons 现有图标。
type Icons struct {
	Tasks       *ui.SVG // 建议替换：ListTodo
	Trace       *ui.SVG // 建议替换：History
	Filter      *ui.SVG
	Refresh     *ui.SVG
	CollapseAll *ui.SVG
	ExpandAll   *ui.SVG
	Follow      *ui.SVG
	Export      *ui.SVG
	Stop        *ui.SVG
	ForceKill   *ui.SVG
	OpenBuiltin *ui.SVG
	OpenSystem  *ui.SVG
	Copy        *ui.SVG
	Back        *ui.SVG
	Prev        *ui.SVG
	Next        *ui.SVG
	Terminal    *ui.SVG
	Tokens      *ui.SVG
	Alert       *ui.SVG
	Chevron     *ui.SVG
	LinkJump    *ui.SVG
}

// Resolve 返回补齐默认图标后的 Icons 副本。
func (ic Icons) Resolve() Icons {
	pick := func(cur, fallback *ui.SVG) *ui.SVG {
		if cur != nil {
			return cur
		}
		return fallback
	}
	return Icons{
		Tasks:       pick(ic.Tasks, icons.ListTodo),
		Trace:       pick(ic.Trace, icons.History),
		Filter:      pick(ic.Filter, icons.ListFilter),
		Refresh:     pick(ic.Refresh, icons.RefreshCw),
		CollapseAll: pick(ic.CollapseAll, icons.ChevronsDownUp),
		ExpandAll:   pick(ic.ExpandAll, icons.ChevronsUpDown),
		Follow:      pick(ic.Follow, icons.ArrowDownToLine),
		Export:      pick(ic.Export, icons.Download),
		Stop:        pick(ic.Stop, icons.Stop),
		ForceKill:   pick(ic.ForceKill, icons.Close),
		OpenBuiltin: pick(ic.OpenBuiltin, icons.Globe),
		OpenSystem:  pick(ic.OpenSystem, icons.ExternalLink),
		Copy:        pick(ic.Copy, icons.Copy),
		Back:        pick(ic.Back, icons.ArrowLeft),
		Prev:        pick(ic.Prev, icons.ChevronLeft),
		Next:        pick(ic.Next, icons.Chevron),
		Terminal:    pick(ic.Terminal, icons.SquareTerminal),
		Tokens:      pick(ic.Tokens, icons.Zap),
		Alert:       pick(ic.Alert, icons.CircleAlert),
		Chevron:     pick(ic.Chevron, icons.Chevron),
		LinkJump:    pick(ic.LinkJump, icons.ArrowUpRight),
	}
}

// Labels 汇总后台任务与调用轨迹面板的全部界面文案（不依赖未落盘的 locales key）。
type Labels struct {
	TasksTitle       string
	TaskEmpty        string
	FilterAll        string
	JobRunning       string
	JobEnded         string
	JobStopped       string
	JobDone          string
	JobFailed        string
	JobStopping      string
	ExitCode         string
	Queued           string
	Subagent         string
	MonitorBadge     string
	Stop             string
	ForceKill        string
	KillConfirmTitle string
	Cancel           string
	Output           string
	Input            string
	NoOutput         string
	Loading          string
	TailNotice       string
	FullOutput       string
	FullLogTitle     string
	FullLogTruncated string
	OutputGone       string
	PortFailed       func(reason string) string
	OpenBuiltin      string
	OpenSystem       string
	CopyURL          string
	Copy             string
	Copied           string

	TraceTitle    string
	TraceSearch   string
	ClearSearch   string
	Filter        string
	Refresh       string
	CollapseAll   string
	ExpandAll     string
	FollowLatest  string
	Export        string
	ExportJSON    string
	ExportMD      string
	ExportedOK    func(format string, count int) string
	TimelineLabel string
	ClearRange    string
	TraceEmpty    string
	TraceNoMatch  string
	TurnLabel     func(turn int) string
	ToolsLabel    string
	TokensLabel   string
	Details       string
	ResizeDetail  string
	CloseDetail   string
	Previous      string
	Next          string
	TabContent    string
	TabInfo       string
	TabRaw        string
	Related       string
	StatusLabel   string
	ProviderLabel string
	ModelLabel    string
	CallIDLabel   string
	RequestID     string
	StartedLabel  string
	EndedLabel    string
	ElapsedLabel  string
	HooksTitle    string
	HookNext      string
	HookAnswered  string
	HookFailed    string
	HookChgIn     string
	HookChgOut    string
	HookRan       string
	HookStopped   string
	HookUnreached string
	HookAsked     string
	HookNotAsked  string
	StartedTurn   string
	EndedTurn     string

	SourceLabels map[corediag.Source]string
	StatusLabels map[corediag.Status]string
}

// DefaultLabels 返回对齐 Electron 原版中文规范的默认面板文案。
func DefaultLabels() Labels {
	return Labels{
		TasksTitle:       "后台任务",
		TaskEmpty:        "还没有后台任务或子 Agent",
		FilterAll:        "全部",
		JobRunning:       "运行中",
		JobEnded:         "已结束",
		JobStopped:       "已停止",
		JobDone:          "完成",
		JobFailed:        "失败",
		JobStopping:      "停止中",
		ExitCode:         "退出码",
		Queued:           "排队中",
		Subagent:         "子 Agent",
		MonitorBadge:     "监视",
		Stop:             "停止",
		ForceKill:        "强制结束",
		KillConfirmTitle: "强制结束这个任务？",
		Cancel:           "取消",
		Output:           "输出",
		Input:            "输入",
		NoOutput:         "没有输出",
		Loading:          "正在读取…",
		TailNotice:       "这里只显示最后 256 KiB，完整输出可在文件中查看。",
		FullOutput:       "查看完整日志",
		FullLogTitle:     "完整日志（最多 2 MiB）",
		FullLogTruncated: "日志超过 2 MiB，仅展示开头 2 MiB 内容。",
		OutputGone:       "没有找到这次运行的任务输出",
		PortFailed:       func(reason string) string { return "端口查询失败：" + reason },
		OpenBuiltin:      "打开",
		OpenSystem:       "在系统浏览器打开",
		CopyURL:          "复制服务地址",
		Copy:             "复制",
		Copied:           "已复制",

		TraceTitle:    "调用轨迹",
		TraceSearch:   "搜索轨迹…",
		ClearSearch:   "清除搜索",
		Filter:        "筛选",
		Refresh:       "刷新",
		CollapseAll:   "收起所有轮次",
		ExpandAll:     "展开所有轮次",
		FollowLatest:  "跟随最新",
		Export:        "导出",
		ExportJSON:    "导出 JSON",
		ExportMD:      "导出 Markdown",
		ExportedOK:    func(format string, count int) string { return fmt.Sprintf("已导出 %s（%d 条）", format, count) },
		TimelineLabel: "调用时间线",
		ClearRange:    "清除时间筛选",
		TraceEmpty:    "还没有运行记录",
		TraceNoMatch:  "没有匹配的记录",
		TurnLabel:     func(turn int) string { return fmt.Sprintf("第 %d 轮", turn) },
		ToolsLabel:    "工具调用",
		TokensLabel:   "Token",
		Details:       "详情",
		ResizeDetail:  "调整记录详情宽度",
		CloseDetail:   "返回",
		Previous:      "上一条",
		Next:          "下一条",
		TabContent:    "内容",
		TabInfo:       "信息",
		TabRaw:        "原始记录",
		Related:       "关联记录",
		StatusLabel:   "状态",
		ProviderLabel: "供应商",
		ModelLabel:    "模型",
		CallIDLabel:   "调用 ID",
		RequestID:     "请求 ID",
		StartedLabel:  "开始",
		EndedLabel:    "结束",
		ElapsedLabel:  "耗时",
		HooksTitle:    "经过的钩子",
		HookNext:      "往里交",
		HookAnswered:  "自己给了结果，没往里交",
		HookFailed:    "出错",
		HookChgIn:     "改了参数",
		HookChgOut:    "改了结果",
		HookRan:       "本体执行",
		HookStopped:   "本体按外层的设定停下，没有执行",
		HookUnreached: "没走到本体",
		HookAsked:     "弹卡问人",
		HookNotAsked:  "没问人",
		StartedTurn:   "开始运行",
		EndedTurn:     "运行结束",

		SourceLabels: map[corediag.Source]string{
			corediag.SourceSystem:     "系统提示词",
			corediag.SourceContext:    "上下文注入",
			corediag.SourceUser:       "用户消息",
			corediag.SourceThinking:   "思维链",
			corediag.SourceAssistant:  "模型回复",
			corediag.SourceToolCall:   "工具调用",
			corediag.SourceToolResult: "工具结果",
			corediag.SourceSubagent:   "后台送达",
			corediag.SourceCompaction: "上下文压缩",
			corediag.SourceRequest:    "模型请求",
			corediag.SourceLifecycle:  "执行状态",
			corediag.SourceNotice:     "诊断与重试",
			corediag.SourceApproval:   "审批",
			corediag.SourceHook:       "钩子",
		},
		StatusLabels: map[corediag.Status]string{
			corediag.StatusRunning:     "进行中",
			corediag.StatusDone:        "完成",
			corediag.StatusError:       "失败",
			corediag.StatusCancelled:   "已取消",
			corediag.StatusInterrupted: "未记录完成",
		},
	}
}

// Resolve 补齐空文案字段与枚举标签映射。
func (l Labels) Resolve() Labels {
	d := DefaultLabels()
	if l.TasksTitle == "" {
		return d
	}
	if l.PortFailed == nil {
		l.PortFailed = d.PortFailed
	}
	if l.ExportedOK == nil {
		l.ExportedOK = d.ExportedOK
	}
	if l.TurnLabel == nil {
		l.TurnLabel = d.TurnLabel
	}
	if l.SourceLabels == nil {
		l.SourceLabels = d.SourceLabels
	}
	if l.StatusLabels == nil {
		l.StatusLabels = d.StatusLabels
	}
	return l
}

// SourceText 返回轨迹来源的本地化展示名。
func (l Labels) SourceText(src corediag.Source) string {
	if s, ok := l.SourceLabels[src]; ok && s != "" {
		return s
	}
	return string(src)
}

// StatusText 返回轨迹状态的本地化展示名。
func (l Labels) StatusText(st corediag.Status) string {
	if s, ok := l.StatusLabels[st]; ok && s != "" {
		return s
	}
	return string(st)
}

// FormatElapsedSec 按整秒格式化运行时长（0s / 1m05s / 1h02m）。
func FormatElapsedSec(from, now time.Time) string {
	if from.IsZero() {
		return "0s"
	}
	sec := int(now.Sub(from) / time.Second)
	if sec < 0 {
		sec = 0
	}
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	if sec < 3600 {
		return fmt.Sprintf("%dm%02ds", sec/60, sec%60)
	}
	return fmt.Sprintf("%dh%02dm", sec/3600, (sec/60)%60)
}

// FormatDurationMs 格式化毫秒耗时（<1000ms 展示 N ms，其余展示整秒/分秒）。
func FormatDurationMs(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	if ms < 1000 {
		return fmt.Sprintf("%d ms", ms)
	}
	sec := (ms + 500) / 1000
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	return fmt.Sprintf("%dm%02ds", sec/60, sec%60)
}

// FormatMillisClock 格式化 Unix 毫秒时间戳为本地时分秒。
func FormatMillisClock(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).Local().Format("15:04:05")
}

// FormatMillisDateTime 格式化 Unix 毫秒时间戳为本地完整日期时间。
func FormatMillisDateTime(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).Local().Format("2006-01-02 15:04:05")
}
