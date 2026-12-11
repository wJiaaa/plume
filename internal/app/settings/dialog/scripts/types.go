// types.go 定义「设置 › 代码与版本控制 › 项目脚本」页面的宿主契约 Host、可注入图标表与本地化格式化辅助。
package scripts

import (
	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	corescripts "plume/internal/core/workspace/project/scripts"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

// Icons 允许总装层注入扩展脚本图标；未提供时自动回退 internal/ui/tokens/icons 现有图标。
type Icons struct {
	Play      *ui.SVG
	Test      *ui.SVG
	Lint      *ui.SVG
	Configure *ui.SVG
	Build     *ui.SVG
	Debug     *ui.SVG
	Global    *ui.SVG
	Project   *ui.SVG
	Add       *ui.SVG
	Import    *ui.SVG
	Reset     *ui.SVG
	Edit      *ui.SVG
	Delete    *ui.SVG
	MoveUp    *ui.SVG
	MoveDown  *ui.SVG
	Alert     *ui.SVG
	Terminal  *ui.SVG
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
		Play:      pick(ic.Play, icons.Play),
		Test:      pick(ic.Test, icons.FlaskConical),
		Lint:      pick(ic.Lint, icons.ListChecks),
		Configure: pick(ic.Configure, icons.Wrench),
		Build:     pick(ic.Build, icons.Hammer),
		Debug:     pick(ic.Debug, icons.Bug),
		Global:    pick(ic.Global, icons.Monitor),
		Project:   pick(ic.Project, icons.Folder),
		Add:       pick(ic.Add, icons.Plus),
		Import:    pick(ic.Import, icons.Download),
		Reset:     pick(ic.Reset, icons.RotateCcw),
		Edit:      pick(ic.Edit, icons.Pencil),
		Delete:    pick(ic.Delete, icons.Trash2),
		MoveUp:    pick(ic.MoveUp, icons.ChevronUp),
		MoveDown:  pick(ic.MoveDown, icons.ChevronDown),
		Alert:     pick(ic.Alert, icons.CircleAlert),
		Terminal:  pick(ic.Terminal, icons.SquareTerminal),
	}
}

// ForScript 返回脚本 6 枚举对应的图标。
func (ic Icons) ForScript(kind corescripts.ScriptIcon) *ui.SVG {
	r := ic.Resolve()
	switch kind {
	case corescripts.IconTest:
		return r.Test
	case corescripts.IconLint:
		return r.Lint
	case corescripts.IconConfigure:
		return r.Configure
	case corescripts.IconBuild:
		return r.Build
	case corescripts.IconDebug:
		return r.Debug
	default:
		return r.Play
	}
}

// Host 向项目脚本设置页注入脚本存储、项目列表与可选变更通知回调（彻底解耦 *state.App）。
type Host struct {
	Store     *corescripts.Store
	Projects  []statediag.ProjectChoice
	Reduced   bool
	Icons     Icons
	OnChanged func()
}

func scriptIconName(kind corescripts.ScriptIcon) string {
	switch kind {
	case corescripts.IconTest:
		return locales.ScriptsIconTest()
	case corescripts.IconLint:
		return locales.ScriptsIconLint()
	case corescripts.IconConfigure:
		return locales.ScriptsIconConfigure()
	case corescripts.IconBuild:
		return locales.ScriptsIconBuild()
	case corescripts.IconDebug:
		return locales.ScriptsIconDebug()
	default:
		return locales.ScriptsIconPlay()
	}
}

func scriptsImportedSummary(imported, skipped int) string {
	if skipped > 0 {
		return locales.ScriptsImportedSummarySkipped(imported, skipped)
	}
	return locales.ScriptsImportedSummary(imported)
}
