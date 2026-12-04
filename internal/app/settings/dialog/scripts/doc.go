// doc.go 定义「设置 › 代码与版本控制 › 项目脚本」页面的宿主契约 Host、可注入图标表与本地化文案模型。
// 本包位于 internal/app/settings/dialog/scripts，严格遵守 ADR-0005，零横向依赖 panel/desktop/sidebar/chat。
package scripts

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	statediag "plume/internal/app/state/diagnostics"
	corescripts "plume/internal/core/workspace/project/scripts"
	"plume/internal/ui/tokens/icons"
)

// Icons 允许总装层注入扩展脚本图标；未提供时自动回退 internal/ui/tokens/icons 现有图标。
type Icons struct {
	Play      *ui.SVG
	Test      *ui.SVG // 建议替换：FlaskConical
	Lint      *ui.SVG // 建议替换：ListChecks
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

// Labels 定义项目脚本设置页、480px 编辑弹窗与工作树初始化等待条的全部文案。
type Labels struct {
	Title               string
	Subtitle            string
	ScopeLabel          string
	GlobalDefaults      string
	ProjectsGroup       string
	InheritingGlobal    string
	ProjectOverride     string
	ResetToGlobal       string
	ResetConfirmTitle   func(projectName string) string
	ResetConfirmDetail  string
	ResetConfirmAction  string
	AddScript           string
	EditScript          string
	DeleteScript        string
	DeleteConfirmTitle  func(name string) string
	DeleteConfirmDetail string
	DeleteConfirmAction string
	ImportFromRepoBtn   string
	RepoInvalidTitle    string
	RepoMissingNotice   string
	ImportedSummary     func(imported, skipped int) string
	ImportAllDuplicate  string
	RepoSectionTitle    string
	RepoSectionDetail   string
	ImportSingleAction  string
	EmptyGlobalTitle    string
	EmptyGlobalDetail   string
	EmptyProjectTitle   string
	EmptyProjectDetail  string
	MoveUp              string
	MoveDown            string
	EditNamed           func(name string) string
	DeleteNamed         func(name string) string

	NameLabel           string
	NamePlaceholder     string
	ChooseIcon          string
	CommandLabel        string
	CommandPlaceholder  string
	PreviewURLLabel     string
	PreviewURLHolder    string
	PreviewURLHint      string
	AutoOpenPreview     string
	RunOnWorktree       string
	RunOnWorktreeDetail string
	WaitForSetup        string
	WaitForSetupDetail  string
	StopOnArchive       string
	StopOnArchiveDetail string
	NameRequired        string
	CommandRequired     string
	Save                string
	Cancel              string

	BadgeInit          string
	BadgeWait          string
	BadgeStopOnArchive string
	BadgePreview       string
	BadgeDev           string

	SetupRunning func(name string) string
	ViewTerminal string

	IconNames map[corescripts.ScriptIcon]string
}

// DefaultLabels 返回对齐 Electron 原版中文规范的项目脚本设置页文案。
func DefaultLabels() Labels {
	return Labels{
		Title:               "项目脚本",
		Subtitle:            "配置常用命令，在会话环境卡片里一键运行，或在新建工作树时自动初始化。",
		ScopeLabel:          "配置范围",
		GlobalDefaults:      "全局默认",
		ProjectsGroup:       "项目",
		InheritingGlobal:    "当前继承全局默认脚本；编辑或添加后将为该项目保存独立配置。",
		ProjectOverride:     "当前使用该项目独立脚本配置。",
		ResetToGlobal:       "重置为全局默认",
		ResetConfirmTitle:   func(name string) string { return fmt.Sprintf("重置「%s」的脚本配置？", name) },
		ResetConfirmDetail:  "将移除该项目的独立脚本配置，恢复继承全局默认脚本。",
		ResetConfirmAction:  "重置",
		AddScript:           "添加脚本",
		EditScript:          "编辑脚本",
		DeleteScript:        "删除脚本",
		DeleteConfirmTitle:  func(name string) string { return fmt.Sprintf("删除脚本「%s」？", name) },
		DeleteConfirmDetail: "删除后无法撤销。",
		DeleteConfirmAction: "删除",
		ImportFromRepoBtn:   "从 .plume/scripts.json 导入",
		RepoInvalidTitle:    ".plume/scripts.json 解析失败",
		RepoMissingNotice:   "项目根目录下未找到 .plume/scripts.json。",
		ImportedSummary: func(imported, skipped int) string {
			if skipped > 0 {
				return fmt.Sprintf("已导入 %d 条脚本（跳过 %d 条重复项），未自动运行。", imported, skipped)
			}
			return fmt.Sprintf("已导入 %d 条脚本，未自动运行。", imported)
		},
		ImportAllDuplicate: "仓库脚本均已存在，未重复导入。",
		RepoSectionTitle:   "仓库脚本（.plume/scripts.json）",
		RepoSectionDetail:  "为安全起见不会自动执行仓库中的脚本；可按需显式导入到本项目配置。",
		ImportSingleAction: "导入",
		EmptyGlobalTitle:   "还没有全局默认脚本",
		EmptyGlobalDetail:  "在这里添加的脚本会自动供所有未单独配置的项目继承。",
		EmptyProjectTitle:  "这个项目还没有脚本",
		EmptyProjectDetail: "添加开发服务、测试、检查或工作树初始化脚本，方便随时一键运行。",
		MoveUp:             "上移",
		MoveDown:           "下移",
		EditNamed:          func(name string) string { return "编辑 " + name },
		DeleteNamed:        func(name string) string { return "删除 " + name },

		NameLabel:           "名称",
		NamePlaceholder:     "例如：启动开发服务、测试",
		ChooseIcon:          "选择图标",
		CommandLabel:        "命令",
		CommandPlaceholder:  "pnpm dev",
		PreviewURLLabel:     "预览地址（可选）",
		PreviewURLHolder:    "http://localhost:5173",
		PreviewURLHint:      "留空则不打开预览。",
		AutoOpenPreview:     "运行脚本时自动打开预览地址",
		RunOnWorktree:       "新建对话工作树时自动运行",
		RunOnWorktreeDetail: "同一配置内最多一条脚本作为工作树初始化脚本。",
		WaitForSetup:        "等待初始化完成后再启动对话",
		WaitForSetupDetail:  "开启后首轮对话会等待此脚本退出，期间可随时打开终端查看。",
		StopOnArchive:       "归档或删除会话时自动停止",
		StopOnArchiveDetail: "适合开发服务等长期运行的脚本，每次运行使用独立终端标签。",
		NameRequired:        "请填写脚本名称。",
		CommandRequired:     "请填写要执行的命令。",
		Save:                "保存",
		Cancel:              "取消",

		BadgeInit:          "工作树初始化",
		BadgeWait:          "等待完成",
		BadgeStopOnArchive: "归档时停止",
		BadgePreview:       "自动预览",
		BadgeDev:           "dev",

		SetupRunning: func(name string) string { return fmt.Sprintf("正在运行工作树初始化脚本「%s」…", name) },
		ViewTerminal: "查看终端",

		IconNames: map[corescripts.ScriptIcon]string{
			corescripts.IconPlay:      "运行",
			corescripts.IconTest:      "测试",
			corescripts.IconLint:      "检查",
			corescripts.IconConfigure: "配置",
			corescripts.IconBuild:     "构建",
			corescripts.IconDebug:     "调试",
		},
	}
}

// Resolve 补齐空文案与闭包字段。
func (l Labels) Resolve() Labels {
	d := DefaultLabels()
	if l.Title == "" {
		return d
	}
	if l.ResetConfirmTitle == nil {
		l.ResetConfirmTitle = d.ResetConfirmTitle
	}
	if l.DeleteConfirmTitle == nil {
		l.DeleteConfirmTitle = d.DeleteConfirmTitle
	}
	if l.ImportedSummary == nil {
		l.ImportedSummary = d.ImportedSummary
	}
	if l.EditNamed == nil {
		l.EditNamed = d.EditNamed
	}
	if l.DeleteNamed == nil {
		l.DeleteNamed = d.DeleteNamed
	}
	if l.SetupRunning == nil {
		l.SetupRunning = d.SetupRunning
	}
	if l.IconNames == nil {
		l.IconNames = d.IconNames
	}
	return l
}

// Host 向项目脚本设置页注入脚本存储、项目列表与可选变更通知回调（彻底解耦 *state.App）。
type Host struct {
	Store     *corescripts.Store
	Projects  []statediag.ProjectChoice
	Reduced   bool
	Labels    Labels
	Icons     Icons
	OnChanged func()
}
