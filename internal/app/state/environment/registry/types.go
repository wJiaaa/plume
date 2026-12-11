// types.go 定义注册制「环境卡片」引擎的分区 ID、URLOpener 分流接口、可注入图标表与本地化聚合辅助。
package registry

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/environment"
	"plume/internal/core/workspace/project/scripts"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

// 环境卡片内建分节标识（与 environment 既有 5 分节并列注册）。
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

// URLOpener 抽象链接打开能力，用于内置浏览器与系统默认浏览器分流。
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
	Test        *ui.SVG
	Lint        *ui.SVG
	Configure   *ui.SVG
	Build       *ui.SVG
	Debug       *ui.SVG
	Terminal    *ui.SVG
	Monitor     *ui.SVG
	Wakeup      *ui.SVG
	Loop        *ui.SVG
	Compactions *ui.SVG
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

// untrackedSay 在父视图构建期延迟生成带 i18n.Say 印记的文案，避免跨 ui.DynamicOn 子域边界时
// 触发父体 langInBody 重建，同时保留 ui.Text(sec.Label) 认领印记并原位热切换语言的能力。
func untrackedSay(fn func() string) string {
	return ui.Untrack(fn)
}

func jobsAttentionText(m locales.Messages, monitors int) string {
	if monitors <= 0 {
		return ""
	}
	return m.EnvRegJobsAttention(monitors)
}

func wakeupsAttentionText(m locales.Messages, checkIns, prompts, loops int) string {
	var parts []string
	if checkIns > 0 {
		parts = append(parts, m.EnvRegWakeupsCheckInCount(checkIns))
	}
	if prompts > 0 {
		parts = append(parts, m.EnvRegWakeupsPromptCount(prompts))
	}
	if loops > 0 {
		parts = append(parts, m.EnvRegWakeupsLoopCount(loops))
	}
	if len(parts) == 0 {
		return ""
	}
	return m.EnvRegWakeupsAttention(strings.Join(parts, m.EnvRegWakeupsSep()))
}
