// Package memory 实现 Plume Phase 6 的「设置 › 个性化 › 记忆」管理页（P6-05）与可嵌入
// 「设置 › 命令」页的轻量只读诊断片段 BuildCommandDiagnosticsSection（P6-01）。
// 记忆页包含 3 个独立开关（用户记忆 / 项目记忆 / 空闲 5 分钟自动总结）、工作树归属主仓提示、
// 生效记忆文件列表（USER_MEMORY.md / learned.md / MEMORY.md）及最后进入提示词时间、只读查看弹窗
// 与清空/删除指定记忆文件的二次确认弹窗。
// 本包位于 internal/app/settings/dialog/memory，严格遵守 ADR-0005，零横向依赖 panel/desktop/sidebar/chat。
package memory

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	corememory "plume/internal/core/commands/memory"
	"plume/internal/core/commands/skills"
	"plume/internal/ui/tokens/icons"
)

// ProjectChoice 描述可供记忆管理页切换查看的项目工作区。
type ProjectChoice struct {
	ID       string
	Name     string
	RootPath string
}

// ModelChoice 描述可供后台记忆整理选择的可用模型选项。
type ModelChoice struct {
	ID       string
	ModelID  string
	Name     string
	Provider string
	Window   string
}

// ClearKind 标识等待二次确认的清空/删除记忆目标类型。
type ClearKind uint8

const (
	ClearKindNone ClearKind = iota
	ClearKindUserAll
	ClearKindLearned
	ClearKindSummary
	ClearKindProjectAll
)

// ClearTarget 描述待清空/删除指定记忆文件的确认载荷。
type ClearTarget struct {
	Kind        ClearKind
	Title       string
	Detail      string
	Workspace   string
	ConfirmText string
}

// PreviewFile 描述当前在只读查看弹窗中展示的记忆文件快照。
type PreviewFile struct {
	Kind           string // "user" | "learned" | "summary"
	Title          string
	Badge          string
	Path           string
	Content        string
	LastPromptedAt int64
}

// Icons 允许总装层覆写记忆管理页与命令诊断区块图标；未提供时自动回退 internal/ui/tokens/icons。
type Icons struct {
	Brain        *ui.SVG
	Book         *ui.SVG
	FileText     *ui.SVG
	Folder       *ui.SVG
	FolderOpen   *ui.SVG
	GitBranch    *ui.SVG
	Clock        *ui.SVG
	Eye          *ui.SVG
	Trash        *ui.SVG
	Plus         *ui.SVG
	Refresh      *ui.SVG
	Alert        *ui.SVG
	Info         *ui.SVG
	Terminal     *ui.SVG
	ExternalLink *ui.SVG
	Lock         *ui.SVG
	ChevronDown  *ui.SVG
}

// Resolve 补齐默认图标。
func (ic Icons) Resolve() Icons {
	pick := func(cur, fallback *ui.SVG) *ui.SVG {
		if cur != nil {
			return cur
		}
		return fallback
	}
	return Icons{
		Brain:        pick(ic.Brain, icons.Brain),
		Book:         pick(ic.Book, icons.BookOpen),
		FileText:     pick(ic.FileText, icons.FileText),
		Folder:       pick(ic.Folder, icons.Folder),
		FolderOpen:   pick(ic.FolderOpen, icons.FolderOpen),
		GitBranch:    pick(ic.GitBranch, icons.GitBranch),
		Clock:        pick(ic.Clock, icons.Clock),
		Eye:          pick(ic.Eye, icons.Eye),
		Trash:        pick(ic.Trash, icons.Trash2),
		Plus:         pick(ic.Plus, icons.Plus),
		Refresh:      pick(ic.Refresh, icons.RefreshCw),
		Alert:        pick(ic.Alert, icons.CircleAlert),
		Info:         pick(ic.Info, icons.Info),
		Terminal:     pick(ic.Terminal, icons.SquareTerminal),
		ExternalLink: pick(ic.ExternalLink, icons.ExternalLink),
		Lock:         pick(ic.Lock, icons.Lock),
		ChevronDown:  pick(ic.ChevronDown, icons.ChevronDown),
	}
}

// Labels 定义记忆管理页、只读查看弹窗、二次确认弹窗与命令诊断片段的全部默认中文文案。
type Labels struct {
	Title    string
	Subtitle string
	Refresh  string

	SwitchUserTitle             string
	SwitchUserDetail            string
	SwitchProjectTitle          string
	SwitchProjectDetail         string
	SwitchAutoSumTitle          string
	SwitchAutoSumDetail         string
	SummarizeModelTitle         string
	SummarizeModelDetail        string
	SummarizeModelFollowDefault string
	ProjectDisabledBanner       string
	ProjectDisabledDetail       string
	WorktreeMainRepoTitle       string
	WorktreeMainRepoDetail      func(canonicalPath string) string
	WorktreeGeneralHint         string
	WorktreeSharedBadge         string
	WorkspaceLabel              string
	NoWorkspaceHint             string
	StoreUnavailable            string

	FilesSectionTitle     string
	UserSectionTitle      string
	ProjectSectionTitle   string
	UserFileTitle         string
	UserFileBadge         string
	LearnedFileTitle      string
	LearnedFileBadge      string
	SummaryFileTitle      string
	SummaryFileBadge      string
	EntriesCount          func(n int) string
	SummaryPresent        string
	SummaryEmpty          string
	LastPromptedPrefix    string
	NeverPrompted         string
	LastSummarizedPrefix  string
	AddUserPlaceholder    string
	AddUserAction         string
	ViewFileAction        string
	ClearFileAction       string
	ClearAllProjectAction string
	ViewNamed             func(title string) string
	ClearNamed            func(title string) string

	PreviewEmptyContent string
	PreviewOpenFile     string
	Close               string
	Cancel              string
	ConfirmDelete       string

	ClearUserTitle     string
	ClearUserDetail    func(count int) string
	ClearLearnedTitle  string
	ClearLearnedDetail func(count int) string
	ClearSummaryTitle  string
	ClearSummaryDetail string
	ClearProjectTitle  string
	ClearProjectDetail func(learnedCount int, hasSummary bool) string

	// 命令增强诊断片段文案
	CmdDiagTitle       string
	CmdDiagSubtitle    string
	CmdSourcesTitle    string
	CmdShadowsTitle    string
	CmdShadowsEmpty    string
	CmdErrorsTitle     string
	CmdErrorsEmpty     string
	CmdBuiltinsTitle   string
	CmdReadOnlyBadge   string
	CmdDirExistsBadge  string
	CmdDirMissingBadge string
}

// DefaultLabels 返回记忆管理页与命令诊断片段默认中文文案。
func DefaultLabels() Labels {
	return Labels{
		Title:    "记忆",
		Subtitle: "管理随用户携带的个人记忆与按主仓归属的项目记忆；会话开启首轮冻结生效记忆，改动将在下一次请求生效。",
		Refresh:  "刷新",

		SwitchUserTitle:             "启用用户记忆",
		SwitchUserDetail:            "将个人长期偏好与约定注入所有项目的新会话系统提示词。",
		SwitchProjectTitle:          "启用项目记忆",
		SwitchProjectDetail:         "读取当前主仓项目的 learned.md 与 MEMORY.md，并允许模型使用 learn 工具记录项目教训。",
		SwitchAutoSumTitle:          "启用空闲 5 分钟自动总结",
		SwitchAutoSumDetail:         "项目空闲 5 分钟后自动整理 12 小时–30 天内已结束会话到 MEMORY.md（脱敏且剔除工具结果，每日每项目最多 1 次）。",
		SummarizeModelTitle:         "记忆整理模型",
		SummarizeModelDetail:        "后台自动总结项目记忆时使用的模型；选「跟随默认模型」则复用默认对话模型。",
		SummarizeModelFollowDefault: "跟随默认模型",
		ProjectDisabledBanner:       "项目记忆已关闭：将隐藏 learn 工具",
		ProjectDisabledDetail:       "关闭项目记忆后，Agent 工具列表不再暴露 learn 工具，且不会向提示词注入 learned.md 或 MEMORY.md。",
		WorktreeMainRepoTitle:       "Git 工作树记忆已自动归属主仓库",
		WorktreeMainRepoDetail: func(canonicalPath string) string {
			return fmt.Sprintf("当前工作目录属于 Git 工作树，所有项目记忆读写自动归属主仓：%s", canonicalPath)
		},
		WorktreeGeneralHint: "提示：在同一仓库的任意 Git 工作树下工作时，项目记忆均自动归属并共享至主仓库。",
		WorktreeSharedBadge: "主仓共享",
		WorkspaceLabel:      "项目工作区",
		NoWorkspaceHint:     "当前未选择项目工作区，仅展示用户全局记忆。",
		StoreUnavailable:    "记忆存储尚未初始化。",

		FilesSectionTitle:     "生效记忆文件",
		UserSectionTitle:      "用户记忆",
		ProjectSectionTitle:   "项目记忆",
		UserFileTitle:         "用户记忆（USER_MEMORY.md）",
		UserFileBadge:         "用户全局",
		LearnedFileTitle:      "项目学习教训（learned.md）",
		LearnedFileBadge:      "项目 · learn",
		SummaryFileTitle:      "项目自动总结（MEMORY.md）",
		SummaryFileBadge:      "项目 · 总结",
		EntriesCount:          func(n int) string { return fmt.Sprintf("%d 条记忆", n) },
		SummaryPresent:        "已生成总结",
		SummaryEmpty:          "暂无总结内容",
		LastPromptedPrefix:    "最后进入提示词：",
		NeverPrompted:         "尚未进入提示词",
		LastSummarizedPrefix:  "上次自动总结：",
		AddUserPlaceholder:    "添加一条全局用户记忆（自动脱敏防重）…",
		AddUserAction:         "添加",
		ViewFileAction:        "查看",
		ClearFileAction:       "清空",
		ClearAllProjectAction: "清空本项目全部记忆",
		ViewNamed:             func(title string) string { return "查看 " + title },
		ClearNamed:            func(title string) string { return "清空 " + title },

		PreviewEmptyContent: "当前记忆文件为空，暂无可展示内容。",
		PreviewOpenFile:     "打开文件",
		Close:               "关闭",
		Cancel:              "取消",
		ConfirmDelete:       "确认删除",

		ClearUserTitle: "清空用户记忆文件？",
		ClearUserDetail: func(count int) string {
			return fmt.Sprintf("将永久删除全部 %d 条用户全局记忆（USER_MEMORY.md），操作无法撤销。", count)
		},
		ClearLearnedTitle: "清空项目 learned.md？",
		ClearLearnedDetail: func(count int) string {
			return fmt.Sprintf("将删除本项目 learned.md 中的全部 %d 条学习教训（保留 MEMORY.md），操作无法撤销。", count)
		},
		ClearSummaryTitle:  "删除项目 MEMORY.md？",
		ClearSummaryDetail: "将删除后台自动总结生成的 MEMORY.md（保留 learned.md），下次满足空闲窗口时可重新生成。",
		ClearProjectTitle:  "清空本项目全部记忆？",
		ClearProjectDetail: func(learnedCount int, hasSummary bool) string {
			sumText := "不含 MEMORY.md"
			if hasSummary {
				sumText = "含 MEMORY.md 总结"
			}
			return fmt.Sprintf("将清空本项目全部记忆目录（共 %d 条 learned.md 教训，%s），操作无法撤销。", learnedCount, sumText)
		},

		CmdDiagTitle:       "命令目录与发现诊断",
		CmdDiagSubtitle:    "实时按 4 目录优先级扫描（兼读 .plume 与 .claude），同名命令由高优先级或内置只读命令胜出。",
		CmdSourcesTitle:    "扫描目录优先级（高 → 低）",
		CmdShadowsTitle:    "遮蔽来源",
		CmdShadowsEmpty:    "当前无被遮蔽的同名自定义命令。",
		CmdErrorsTitle:     "加载错与告警明细",
		CmdErrorsEmpty:     "所有命令文件均正常解析，无加载错误。",
		CmdBuiltinsTitle:   "内置只读命令",
		CmdReadOnlyBadge:   "只读",
		CmdDirExistsBadge:  "已扫描",
		CmdDirMissingBadge: "未创建",
	}
}

// Resolve 补齐空字段与闭包。
func (l Labels) Resolve() Labels {
	d := DefaultLabels()
	if l.Title == "" {
		return d
	}
	if l.WorktreeMainRepoDetail == nil {
		l.WorktreeMainRepoDetail = d.WorktreeMainRepoDetail
	}
	if l.EntriesCount == nil {
		l.EntriesCount = d.EntriesCount
	}
	if l.ViewNamed == nil {
		l.ViewNamed = d.ViewNamed
	}
	if l.ClearNamed == nil {
		l.ClearNamed = d.ClearNamed
	}
	if l.ClearUserDetail == nil {
		l.ClearUserDetail = d.ClearUserDetail
	}
	if l.ClearLearnedDetail == nil {
		l.ClearLearnedDetail = d.ClearLearnedDetail
	}
	if l.ClearProjectDetail == nil {
		l.ClearProjectDetail = d.ClearProjectDetail
	}
	if l.SummarizeModelTitle == "" {
		l.SummarizeModelTitle = d.SummarizeModelTitle
	}
	if l.SummarizeModelDetail == "" {
		l.SummarizeModelDetail = d.SummarizeModelDetail
	}
	if l.SummarizeModelFollowDefault == "" {
		l.SummarizeModelFollowDefault = d.SummarizeModelFollowDefault
	}
	if l.UserSectionTitle == "" {
		l.UserSectionTitle = d.UserSectionTitle
	}
	if l.ProjectSectionTitle == "" {
		l.ProjectSectionTitle = d.ProjectSectionTitle
	}
	if l.WorktreeSharedBadge == "" {
		l.WorktreeSharedBadge = d.WorktreeSharedBadge
	}
	return l
}

// Host 注入记忆存储、项目工作区、可用模型列表与外部动作回调（零 *state.App 耦合）。
type Host struct {
	Store             *corememory.Store
	WorkspaceDir      string
	Projects          []ProjectChoice
	Models            []ModelChoice
	Reduced           bool
	Labels            Labels
	Icons             Icons
	OnOpenPath        func(path string)
	OnSettingsChanged func(cfg corememory.Settings)
	OnChanged         func()
}

// CommandDiagnosticsHost 注入命令增强只读诊断片段所需的数据源、缓存 TTL 与可选目录打开回调。
type CommandDiagnosticsHost struct {
	Manager      *skills.CommandManager
	Result       *skills.CommandLoadResult
	AppDataDir   string
	WorkspaceDir string
	ClaudeHome   string
	CacheTTL     time.Duration
	Labels       Labels
	Icons        Icons
	OnOpenDir    func(dir string)
	OnScan       func()
}
