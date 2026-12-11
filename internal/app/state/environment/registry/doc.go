// doc.go 定义注册制「环境卡片」引擎的分区 ID、URLOpener 分流接口、可注入图标表与本地化文案模型。
// 本包位于 internal/app/state/environment/registry，向下依赖 environment/bgjobs/wakeups/scripts 与 UI 原语，零横向依赖其他 L3 业务域。
package registry

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/environment"
	"plume/internal/core/workspace/project/scripts"
	"plume/internal/ui/tokens/icons"
)

// Phase 5 及概览重构新增的环境卡片内建分节标识（与 environment 既有 5 分节并列注册）。
const (
	SectionQuickPanels   environment.SectionID = "quickPanels"
	SectionScripts       environment.SectionID = "scripts"
	SectionSubagents     environment.SectionID = "subagents"
	SectionSideQuestions environment.SectionID = "sideQuestions"
	SectionJobs          environment.SectionID = "jobs"
	SectionWakeups       environment.SectionID = "wakeups"
	SectionSkills        environment.SectionID = "skills"
	SectionCompactions   environment.SectionID = "compactions"
)

// URLOpener 抽象链接打开能力，预留给 P9 内置浏览器与系统默认浏览器分流。
type URLOpener interface {
	// OpenURL 优先在应用内置浏览器（若已安装/启用）打开，否则由宿主回退至系统浏览器。
	OpenURL(rawURL, sessionID string) error
	// OpenExternal 强制交给操作系统默认浏览器打开。
	OpenExternal(rawURL string) error
}

// URLOpenerFunc 用两个闭包快速构造 URLOpener 实现，方便总装与测试注入。
type URLOpenerFunc struct {
	Open           func(rawURL, sessionID string) error
	OpenExternalFn func(rawURL string) error
}

// OpenURL 调用 Open；未配置时回退 OpenExternalFn。
func (f URLOpenerFunc) OpenURL(rawURL, sessionID string) error {
	if f.Open != nil {
		return f.Open(rawURL, sessionID)
	}
	if f.OpenExternalFn != nil {
		return f.OpenExternalFn(rawURL)
	}
	return nil
}

// OpenExternal 调用 OpenExternalFn；未配置时回退 Open。
func (f URLOpenerFunc) OpenExternal(rawURL string) error {
	if f.OpenExternalFn != nil {
		return f.OpenExternalFn(rawURL)
	}
	if f.Open != nil {
		return f.Open(rawURL, "")
	}
	return nil
}

// Icons 允许总装层注入扩展图标；零值字段自动回退 internal/ui/tokens/icons 现有图标。
type Icons struct {
	Play        *ui.SVG
	Test        *ui.SVG // 建议替换：FlaskConical
	Lint        *ui.SVG // 建议替换：ListChecks
	Configure   *ui.SVG
	Build       *ui.SVG
	Debug       *ui.SVG
	Terminal    *ui.SVG
	Monitor     *ui.SVG
	Wakeup      *ui.SVG // 建议替换：AlarmClock
	Loop        *ui.SVG
	Compactions *ui.SVG // 建议替换：History
	Add         *ui.SVG
	Import      *ui.SVG
	Edit        *ui.SVG
}

// Resolve 返回补全默认图标后的 Icons 副本。
func (ic Icons) Resolve() Icons {
	pick := func(cur, fallback *ui.SVG) *ui.SVG {
		if cur != nil {
			return cur
		}
		return fallback
	}
	return Icons{
		Play:        pick(ic.Play, icons.Play),
		Test:        pick(ic.Test, icons.FlaskConical),
		Lint:        pick(ic.Lint, icons.ListChecks),
		Configure:   pick(ic.Configure, icons.Wrench),
		Build:       pick(ic.Build, icons.Hammer),
		Debug:       pick(ic.Debug, icons.Bug),
		Terminal:    pick(ic.Terminal, icons.SquareTerminal),
		Monitor:     pick(ic.Monitor, icons.Eye),
		Wakeup:      pick(ic.Wakeup, icons.AlarmClock),
		Loop:        pick(ic.Loop, icons.Repeat),
		Compactions: pick(ic.Compactions, icons.History),
		Add:         pick(ic.Add, icons.Plus),
		Import:      pick(ic.Import, icons.Download),
		Edit:        pick(ic.Edit, icons.Settings),
	}
}

// ScriptIcon 返回项目脚本 6 枚举对应的图标。
func (ic Icons) ScriptIcon(kind scripts.ScriptIcon) *ui.SVG {
	r := ic.Resolve()
	switch kind {
	case scripts.IconTest:
		return r.Test
	case scripts.IconLint:
		return r.Lint
	case scripts.IconConfigure:
		return r.Configure
	case scripts.IconBuild:
		return r.Build
	case scripts.IconDebug:
		return r.Debug
	default:
		return r.Play
	}
}

// Labels 定义注册制环境卡片新增分节的中英文可注入文案（不硬编码未知 locales key）。
type Labels struct {
	SectionQuickPanels   string
	SectionScripts       string
	SectionSubagents     string
	SectionSideQuestions string
	SectionJobs          string
	SectionWakeups       string
	SectionSkills        string
	SectionCompactions   string

	QuickReview   string
	QuickFiles    string
	QuickTerminal string
	QuickPlugins  string
	PluginsMarket string
	PluginsEmpty  string
	OpenAction    string
	ViewAllAction string

	AddProjectScript string
	AddScript        string
	ScriptActions    string
	FromRepoFile     string
	RunScriptTip     func(name string) string
	EditScriptLabel  func(name string) string
	ImportLabel      func(name string) string
	OpenPortTip      func(url string) string

	MonitorBadge     string
	MonitorTip       string
	StopAction       string
	CancelAction     string
	PlanCheckIn      string
	PlanPrompt       string
	PlanLoop         string
	NextAt           func(when string) string
	ExpiresAt        func(when string) string
	CompactionCount  func(count int) string
	JobsAttention    func(monitors int) string
	WakeupsAttention func(checkIns, prompts, loops int) string
}

// DefaultLabels 返回对齐中文规范的默认环境卡片文案。
func DefaultLabels() Labels {
	return Labels{
		SectionQuickPanels:   "快捷入口",
		SectionScripts:       "项目脚本",
		SectionSubagents:     "子代理",
		SectionSideQuestions: "侧边提问",
		SectionJobs:          "后台任务",
		SectionWakeups:       "定时任务",
		SectionSkills:        "已用技能",
		SectionCompactions:   "压缩记录",
		QuickReview:          "审查",
		QuickFiles:           "文件",
		QuickTerminal:        "终端",
		QuickPlugins:         "插件",
		PluginsMarket:        "插件市场",
		PluginsEmpty:         "暂无已安装插件面板",
		OpenAction:           "打开",
		ViewAllAction:        "查看全部",
		AddProjectScript:     "添加项目脚本",
		AddScript:            "添加脚本",
		ScriptActions:        "脚本菜单",
		FromRepoFile:         "来自 .plume/scripts.json",
		RunScriptTip:         func(name string) string { return "运行 " + name },
		EditScriptLabel:      func(name string) string { return "编辑 " + name },
		ImportLabel:          func(name string) string { return "导入 " + name },
		OpenPortTip:          func(u string) string { return "打开 " + u },
		MonitorBadge:         "监视",
		MonitorTip:           "有新输出就会叫醒 agent，每送一批就是一轮",
		StopAction:           "停止",
		CancelAction:         "取消",
		PlanCheckIn:          "检查",
		PlanPrompt:           "定时任务",
		PlanLoop:             "轮询",
		NextAt:               func(when string) string { return "下次 " + when },
		ExpiresAt:            func(when string) string { return when + " 到期" },
		CompactionCount:      func(count int) string { return fmt.Sprintf("压缩过 %d 次", count) },
		JobsAttention: func(monitors int) string {
			if monitors <= 0 {
				return ""
			}
			return fmt.Sprintf("%d 个监视在跑", monitors)
		},
		WakeupsAttention: func(checkIns, prompts, loops int) string {
			var parts []string
			if checkIns > 0 {
				parts = append(parts, fmt.Sprintf("%d 个检查", checkIns))
			}
			if prompts > 0 {
				parts = append(parts, fmt.Sprintf("%d 个定时任务", prompts))
			}
			if loops > 0 {
				parts = append(parts, fmt.Sprintf("%d 个轮询", loops))
			}
			if len(parts) == 0 {
				return ""
			}
			return strings.Join(parts, "、") + "待触发"
		},
	}
}

// LabelsForLocale 按语言代码返回中/英双语标签集合。
func LabelsForLocale(loc string) Labels {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(loc)), "zh") || strings.TrimSpace(loc) == "" {
		return DefaultLabels()
	}
	d := DefaultLabels()
	d.SectionQuickPanels = "Shortcuts"
	d.SectionScripts = "Scripts"
	d.SectionSubagents = "Subagents"
	d.SectionSideQuestions = "Side Questions"
	d.SectionJobs = "Background Tasks"
	d.SectionWakeups = "Scheduled"
	d.SectionSkills = "Skills Used"
	d.SectionCompactions = "Compactions"
	d.QuickReview = "Review"
	d.QuickFiles = "Files"
	d.QuickTerminal = "Terminal"
	d.QuickPlugins = "Plugins"
	d.PluginsMarket = "Plugin Marketplace"
	d.PluginsEmpty = "No plugin panels available"
	d.OpenAction = "Open"
	d.ViewAllAction = "View all"
	d.AddProjectScript = "Add project script"
	d.AddScript = "Add script"
	d.ScriptActions = "Script actions"
	d.FromRepoFile = "From .plume/scripts.json"
	d.RunScriptTip = func(name string) string { return "Run " + name }
	d.EditScriptLabel = func(name string) string { return "Edit " + name }
	d.ImportLabel = func(name string) string { return "Import " + name }
	d.OpenPortTip = func(u string) string { return "Open " + u }
	d.MonitorBadge = "Monitor"
	d.StopAction = "Stop"
	d.CancelAction = "Cancel"
	d.CompactionCount = func(count int) string { return fmt.Sprintf("Compacted %d times", count) }
	return d
}

// Resolve 补齐空字段，保证所有闭包与文案非空可安全调用。
func (l Labels) Resolve() Labels {
	d := DefaultLabels()
	if l.SectionQuickPanels == "" {
		l.SectionQuickPanels = d.SectionQuickPanels
	}
	if l.SectionScripts == "" {
		l.SectionScripts = d.SectionScripts
	}
	if l.SectionSubagents == "" {
		l.SectionSubagents = d.SectionSubagents
	}
	if l.SectionSideQuestions == "" {
		l.SectionSideQuestions = d.SectionSideQuestions
	}
	if l.SectionJobs == "" {
		l.SectionJobs = d.SectionJobs
	}
	if l.SectionWakeups == "" {
		l.SectionWakeups = d.SectionWakeups
	}
	if l.SectionSkills == "" {
		l.SectionSkills = d.SectionSkills
	}
	if l.SectionCompactions == "" {
		l.SectionCompactions = d.SectionCompactions
	}
	if l.QuickReview == "" {
		l.QuickReview = d.QuickReview
	}
	if l.QuickFiles == "" {
		l.QuickFiles = d.QuickFiles
	}
	if l.QuickTerminal == "" {
		l.QuickTerminal = d.QuickTerminal
	}
	if l.QuickPlugins == "" {
		l.QuickPlugins = d.QuickPlugins
	}
	if l.PluginsMarket == "" {
		l.PluginsMarket = d.PluginsMarket
	}
	if l.PluginsEmpty == "" {
		l.PluginsEmpty = d.PluginsEmpty
	}
	if l.OpenAction == "" {
		l.OpenAction = d.OpenAction
	}
	if l.ViewAllAction == "" {
		l.ViewAllAction = d.ViewAllAction
	}
	if l.AddProjectScript == "" {
		l.AddProjectScript = d.AddProjectScript
	}
	if l.AddScript == "" {
		l.AddScript = d.AddScript
	}
	if l.ScriptActions == "" {
		l.ScriptActions = d.ScriptActions
	}
	if l.FromRepoFile == "" {
		l.FromRepoFile = d.FromRepoFile
	}
	if l.RunScriptTip == nil {
		l.RunScriptTip = d.RunScriptTip
	}
	if l.EditScriptLabel == nil {
		l.EditScriptLabel = d.EditScriptLabel
	}
	if l.ImportLabel == nil {
		l.ImportLabel = d.ImportLabel
	}
	if l.OpenPortTip == nil {
		l.OpenPortTip = d.OpenPortTip
	}
	if l.MonitorBadge == "" {
		l.MonitorBadge = d.MonitorBadge
	}
	if l.MonitorTip == "" {
		l.MonitorTip = d.MonitorTip
	}
	if l.StopAction == "" {
		l.StopAction = d.StopAction
	}
	if l.CancelAction == "" {
		l.CancelAction = d.CancelAction
	}
	if l.PlanCheckIn == "" {
		l.PlanCheckIn = d.PlanCheckIn
	}
	if l.PlanPrompt == "" {
		l.PlanPrompt = d.PlanPrompt
	}
	if l.PlanLoop == "" {
		l.PlanLoop = d.PlanLoop
	}
	if l.NextAt == nil {
		l.NextAt = d.NextAt
	}
	if l.ExpiresAt == nil {
		l.ExpiresAt = d.ExpiresAt
	}
	if l.CompactionCount == nil {
		l.CompactionCount = d.CompactionCount
	}
	if l.JobsAttention == nil {
		l.JobsAttention = d.JobsAttention
	}
	if l.WakeupsAttention == nil {
		l.WakeupsAttention = d.WakeupsAttention
	}
	return l
}
