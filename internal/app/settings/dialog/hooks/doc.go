// Package hooks 实现「设置 › 钩子」管理页（P6-04）：支持全局/项目作用域切换、
// 项目待审核内容指纹计数提示、按 9 大生命周期事件分组展示与信任审核、新建/编辑钩子模态弹窗
// （项目作用域保存自动信任）以及运行记录入口。
// 本包位于 internal/app/settings/dialog/hooks，严格遵守 ADR-0005，零横向依赖 panel/desktop/sidebar/chat。
package hooks

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	corehooks "plume/internal/core/agent/runtime/hooks"
	"plume/internal/ui/tokens/icons"
)

// Scope 标识钩子设置页当前编辑的作用域（全局用户钩子或指定项目工作区钩子）。
type Scope uint8

const (
	ScopeGlobal Scope = iota
	ScopeProject
)

// ProjectChoice 描述可供钩子设置页切换的已打开项目工作区。
type ProjectChoice struct {
	ID       string
	Name     string
	RootPath string
}

// Icons 允许总装层覆写钩子管理页使用的图标；未指定时自动回退至 internal/ui/tokens/icons。
type Icons struct {
	Hook    *ui.SVG
	Global  *ui.SVG
	Project *ui.SVG
	Add     *ui.SVG
	Edit    *ui.SVG
	Delete  *ui.SVG
	History *ui.SVG
	Approve *ui.SVG
	Reject  *ui.SVG
	Alert   *ui.SVG
	Info    *ui.SVG
	Shield  *ui.SVG
	Refresh *ui.SVG
}

// Resolve 补齐默认图标，确保调用方传零值 Icons{} 即可安全渲染。
func (ic Icons) Resolve() Icons {
	pick := func(cur, fallback *ui.SVG) *ui.SVG {
		if cur != nil {
			return cur
		}
		return fallback
	}
	return Icons{
		Hook:    pick(ic.Hook, icons.Webhook),
		Global:  pick(ic.Global, icons.Monitor),
		Project: pick(ic.Project, icons.Folder),
		Add:     pick(ic.Add, icons.Plus),
		Edit:    pick(ic.Edit, icons.Pencil),
		Delete:  pick(ic.Delete, icons.Trash2),
		History: pick(ic.History, icons.History),
		Approve: pick(ic.Approve, icons.CheckCircle),
		Reject:  pick(ic.Reject, icons.XCircle),
		Alert:   pick(ic.Alert, icons.CircleAlert),
		Info:    pick(ic.Info, icons.Info),
		Shield:  pick(ic.Shield, icons.ShieldAlert),
		Refresh: pick(ic.Refresh, icons.RefreshCw),
	}
}

// Labels 定义「设置 › 钩子」主页面、编辑弹窗与确认弹窗的全部可本地化中文文案。
type Labels struct {
	Title              string
	Subtitle           string
	ScopeLabel         string
	ScopeGlobal        string
	ScopeProject       string
	ProjectsGroup      string
	NoProjectsHint     string
	ViewRecords        string
	AddHook            string
	EditHook           string
	DeleteHook         string
	Refresh            string
	ShowAllEvents      string
	ShowConfiguredOnly string

	BoundaryBannerTitle  string
	BoundaryBannerDetail string
	PendingBannerTitle   func(count int) string
	PendingBannerDetail  string
	LoadErrorTitle       string
	EmptyGlobalTitle     string
	EmptyGlobalDetail    string
	EmptyProjectTitle    string
	EmptyProjectDetail   string
	EmptyEventHint       string

	MatcherAll     string
	ModeShell      string
	ModeProcess    string
	AsyncBadge     string
	DisabledBadge  string
	TrustApproved  string
	TrustPending   string
	TrustRejected  string
	ApproveAction  string
	RejectAction   string
	EditAction     string
	DeleteAction   string
	ApproveNamed   func(name string) string
	RejectNamed    func(name string) string
	EditNamed      func(name string) string
	DeleteNamed    func(name string) string
	AddForEvent    func(ev corehooks.Event) string
	TimeoutSeconds func(sec int) string

	EventFieldLabel       string
	NameFieldLabel        string
	NamePlaceholder       string
	MatcherFieldLabel     string
	MatcherHintTool       string
	MatcherHintReason     string
	MatcherHintGeneral    string
	ModeFieldLabel        string
	CommandFieldLabel     string
	CommandPlaceholderSh  string
	CommandPlaceholderBin string
	ArgsFieldLabel        string
	ArgsPlaceholder       string
	ArgsHint              string
	TimeoutFieldLabel     string
	TimeoutPlaceholder    string
	AsyncFieldLabel       string
	AsyncFieldDetail      string
	EnabledFieldLabel     string
	EnabledFieldDetail    string
	AutoTrustNotice       string
	CommandRequired       string
	TimeoutInvalid        string
	ArgsInvalid           string
	StoreUnavailable      string
	Save                  string
	Cancel                string

	DeleteConfirmTitle  func(name string) string
	DeleteConfirmDetail string
	DeleteConfirmAction string

	EventDescriptions map[corehooks.Event]string
}

// DefaultLabels 返回钩子设置页默认中文文案。
func DefaultLabels() Labels {
	return Labels{
		Title:              "钩子",
		Subtitle:           "在会话与工具调用的 9 个生命周期节点执行自定义命令；项目级钩子按内容指纹逐条审核后才会生效。",
		ScopeLabel:         "作用域",
		ScopeGlobal:        "全局",
		ScopeProject:       "项目",
		ProjectsGroup:      "项目工作区",
		NoProjectsHint:     "当前没有可用项目工作区，请先添加或打开项目后再配置项目级钩子。",
		ViewRecords:        "查看运行记录（最近 500 条）",
		AddHook:            "新建钩子",
		EditHook:           "编辑钩子",
		DeleteHook:         "删除钩子",
		Refresh:            "刷新",
		ShowAllEvents:      "显示全部 9 个事件",
		ShowConfiguredOnly: "仅看已配置",

		BoundaryBannerTitle:  "内置引擎与外部引擎的钩子物理边界",
		BoundaryBannerDetail: "Plume 内置默认引擎全链路支持 6 大洋葱拦截钩子（prompt.submit、model.context、tool.approve、tool.execute、step.end、context.compact）与全部 9 类生命周期事件。使用外部智能体引擎（如 Codex、AGY 等 CLI）时，仅在宿主可控边界触发：发送前入口的 UserPromptSubmit（prompt.submit），以及外部引擎调用宿主经 mcpbridge 暴露工具时的 PreToolUse / PermissionRequest / PostToolUse / PostToolUseFailure（tool.approve / tool.execute）；外部 CLI 内部工具调用、上下文整理与压缩由外部引擎自行管理。",
		PendingBannerTitle: func(count int) string {
			return fmt.Sprintf("当前项目有 %d 条待审核钩子指纹", count)
		},
		PendingBannerDetail: "来自项目 .plume/config.json 的新增或改动钩子在点击「信任」前不会执行；不同 Git 工作树需分别审核。",
		LoadErrorTitle:      "项目钩子配置读取失败",
		EmptyGlobalTitle:    "还没有配置全局钩子",
		EmptyGlobalDetail:   "全局钩子保存在用户配置目录，对所有会话立即生效，适合通知提醒、审计日志或通用校验。",
		EmptyProjectTitle:   "该项目还没有配置钩子",
		EmptyProjectDetail:  "通过此处新建的项目钩子会写入 .plume/config.json 并自动加入当前工作区的信任列表。",
		EmptyEventHint:      "暂未配置钩子",

		MatcherAll:    "匹配全部 (*)",
		ModeShell:     "Shell",
		ModeProcess:   "进程",
		AsyncBadge:    "后台异步",
		DisabledBadge: "已停用",
		TrustApproved: "已信任",
		TrustPending:  "待审核",
		TrustRejected: "已拒绝",
		ApproveAction: "信任",
		RejectAction:  "拒绝",
		EditAction:    "编辑",
		DeleteAction:  "删除",
		ApproveNamed:  func(name string) string { return "信任 " + name },
		RejectNamed:   func(name string) string { return "拒绝 " + name },
		EditNamed:     func(name string) string { return "编辑 " + name },
		DeleteNamed:   func(name string) string { return "删除 " + name },
		AddForEvent:   func(ev corehooks.Event) string { return "在 " + string(ev) + " 下新建钩子" },
		TimeoutSeconds: func(sec int) string {
			return fmt.Sprintf("%ds", sec)
		},

		EventFieldLabel:       "生命周期事件",
		NameFieldLabel:        "名称（可选）",
		NamePlaceholder:       "例如：提交前格式化、危险命令拦截",
		MatcherFieldLabel:     "匹配词（留空或 * 表示匹配全部）",
		MatcherHintTool:       "例如：bash|write_file 或 *（按工具名匹配）",
		MatcherHintReason:     "例如：startup|resume 或 error|aborted（按原因匹配）",
		MatcherHintGeneral:    "留空或填 * 匹配该事件全部触发",
		ModeFieldLabel:        "执行模式",
		CommandFieldLabel:     "命令",
		CommandPlaceholderSh:  "例如：echo \"$PLUME_EVENT\" && ./scripts/check.sh",
		CommandPlaceholderBin: "例如：/usr/local/bin/my-hook 或 go",
		ArgsFieldLabel:        "参数列表（空格分隔，支持双引号）",
		ArgsPlaceholder:       "例如：run ./cmd/hook --strict",
		ArgsHint:              "进程模式直接启动可执行文件，不经过 Shell 解释，可降低命令注入风险。",
		TimeoutFieldLabel:     "超时时间（秒）",
		TimeoutPlaceholder:    "60",
		AsyncFieldLabel:       "后台异步执行",
		AsyncFieldDetail:      "开启后不阻塞对话主流程，无法阻断或注入上下文。",
		EnabledFieldLabel:     "启用此钩子",
		EnabledFieldDetail:    "仅启停开关变动不会重置项目钩子的内容信任指纹。",
		AutoTrustNotice:       "保存项目钩子将写入 .plume/config.json 并自动信任当前工作区指纹。",
		CommandRequired:       "请填写要执行的命令或可执行文件路径。",
		TimeoutInvalid:        "超时时间必须为正整数（单位：秒，默认 60）。",
		ArgsInvalid:           "参数列表引号未闭合，请检查后重试。",
		StoreUnavailable:      "钩子存储尚未初始化，无法执行保存操作。",
		Save:                  "保存",
		Cancel:                "取消",

		DeleteConfirmTitle:  func(name string) string { return fmt.Sprintf("删除钩子「%s」？", name) },
		DeleteConfirmDetail: "将从当前作用域配置中移除该钩子，操作无法撤销。",
		DeleteConfirmAction: "删除",

		EventDescriptions: map[corehooks.Event]string{
			corehooks.EventSessionStart:       "会话启动或恢复时触发（可注入前置上下文）",
			corehooks.EventUserPromptSubmit:   "用户发送消息前触发（可校验阻断或附加提示）",
			corehooks.EventPreToolUse:         "工具执行前触发（可审批决策或改写输入）",
			corehooks.EventPermissionRequest:  "工具请求用户审批时触发（无法绕过提权与写数据目录护栏）",
			corehooks.EventPostToolUse:        "工具执行成功后触发（可追加结果说明）",
			corehooks.EventPostToolUseFailure: "工具执行失败后触发（可诊断或补救提示）",
			corehooks.EventStop:               "模型准备结束本轮回复时触发（可要求继续执行）",
			corehooks.EventStopFailure:        "回合异常中止时通知（error / aborted / stalled 等）",
			corehooks.EventSessionEnd:         "会话删除、归档、移动或应用退出时通知",
		},
	}
}

// Resolve 补齐空字段与闭包，保证部分自定义 Labels 也能安全使用。
func (l Labels) Resolve() Labels {
	d := DefaultLabels()
	if l.Title == "" {
		return d
	}
	if l.BoundaryBannerTitle == "" {
		l.BoundaryBannerTitle = d.BoundaryBannerTitle
	}
	if l.BoundaryBannerDetail == "" {
		l.BoundaryBannerDetail = d.BoundaryBannerDetail
	}
	if l.PendingBannerTitle == nil {
		l.PendingBannerTitle = d.PendingBannerTitle
	}
	if l.ApproveNamed == nil {
		l.ApproveNamed = d.ApproveNamed
	}
	if l.RejectNamed == nil {
		l.RejectNamed = d.RejectNamed
	}
	if l.EditNamed == nil {
		l.EditNamed = d.EditNamed
	}
	if l.DeleteNamed == nil {
		l.DeleteNamed = d.DeleteNamed
	}
	if l.AddForEvent == nil {
		l.AddForEvent = d.AddForEvent
	}
	if l.TimeoutSeconds == nil {
		l.TimeoutSeconds = d.TimeoutSeconds
	}
	if l.DeleteConfirmTitle == nil {
		l.DeleteConfirmTitle = d.DeleteConfirmTitle
	}
	if l.EventDescriptions == nil {
		l.EventDescriptions = d.EventDescriptions
	}
	return l
}

// Host 由设置壳层注入的钩子存储、项目列表与外部动作回调（零 *state.App 耦合）。
type Host struct {
	Store              *corehooks.Store
	Projects           []ProjectChoice
	Reduced            bool
	RecentRecordsCount int
	Labels             Labels
	Icons              Icons
	OnViewRecords      func()
	OnChanged          func()
}
