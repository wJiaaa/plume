// types.go 定义斜杠命令领域模型、诊断枚举、菜单条目与哨兵错误。
package commands

import "errors"

// Scope 标识命令所属的作用域（项目工作区或用户个人）。
type Scope string

const (
	// ScopeWorkspace 表示随项目仓库存放的工作区命令。
	ScopeWorkspace Scope = "workspace"
	// ScopeUser 表示当前用户所有项目共用的个人命令。
	ScopeUser Scope = "user"
)

// Origin 标识命令目录的来源规范（Plume 自有目录或 Claude 兼容目录）。
type Origin string

const (
	// OriginPlume 表示位于 .plume/commands 或 Plume 数据目录下的命令。
	OriginPlume Origin = "plume"
	// OriginClaude 表示位于 .claude/commands 或 CLAUDE_CONFIG_DIR 下的兼容命令。
	OriginClaude Origin = "claude"
)

// Delivery 标识会话运行中触发命令时的消息投递策略。
type Delivery string

const (
	// DeliveryDefault 表示默认投递方式（对应省略或 frontmatter 的 prompt）。
	DeliveryDefault Delivery = ""
	// DeliverySteer 表示插入当前正在执行的对话轮次中纠偏。
	DeliverySteer Delivery = "steer"
	// DeliveryFollowUp 表示排队到当前执行轮次完成后发送。
	DeliveryFollowUp Delivery = "followUp"
)

// ProblemKind 标识扫描与解析命令文件时发现的诊断问题类型。
type ProblemKind string

const (
	// ProblemUnclosed 表示 frontmatter 开头的 `---` 未闭合，整文件按正文处理。
	ProblemUnclosed ProblemKind = "unclosed"
	// ProblemBadName 表示命令名不符合命名规范，已跳过该文件。
	ProblemBadName ProblemKind = "badName"
	// ProblemShadowed 表示同名命令已被更高优先级文件定义，当前文件被遮蔽。
	ProblemShadowed ProblemKind = "shadowed"
	// ProblemUnreadable 表示文件读取失败。
	ProblemUnreadable ProblemKind = "unreadable"
	// ProblemBadDeliver 表示 deliver/delivery 字段值无效，已退回默认投递。
	ProblemBadDeliver ProblemKind = "badDeliver"
)

// Source 描述一个待扫描的命令根目录及其作用域和来源属性。
type Source struct {
	Dir    string
	Scope  Scope
	Origin Origin
}

// DiskCommand 表示从磁盘成功加载的一条 Markdown 斜杠命令。
type DiskCommand struct {
	Name         string
	Description  string
	Content      string
	Path         string
	Scope        Scope
	Origin       Origin
	ArgumentHint string
	Deliver      Delivery
}

// Diagnostic 记录加载命令文件时产生的单条告警或错误诊断。
type Diagnostic struct {
	Path    string
	Problem ProblemKind
	Detail  string
}

// LoadResult 汇总一次命令目录扫描得到的全部有效命令与诊断记录。
type LoadResult struct {
	Commands    []DiskCommand
	Diagnostics []Diagnostic
}

// BuiltinAction 标识内置斜杠命令触发的产品级动作。
type BuiltinAction uint8

const (
	// ActionNone 表示普通磁盘命令，发送前按模板展开为提示词。
	ActionNone BuiltinAction = iota
	// ActionClear 表示 `/clear`，开启新对话。
	ActionClear
	// ActionManage 表示 `/commands`，打开设置中的命令管理页。
	ActionManage
	// ActionCompact 表示 `/compact`，立即压缩当前会话较早的上下文并保留摘要。
	ActionCompact
	// ActionPlan 表示 `/plan`，切换当前会话的只读计划模式或直接以计划模式发送任务。
	ActionPlan
)

// Entry 表示命令菜单或解析列表中统一呈现的一条候选命令。
type Entry struct {
	Name         string
	Description  string
	ArgumentHint string
	Source       string
	Action       BuiltinAction
	Disk         *DiskCommand
}

// Invocation 表示从输入文本行首解析出的一次斜杠命令或技能调用。
type Invocation struct {
	Trigger byte
	Name    string
	Rest    string
}

// FrontmatterResult 保存 Markdown 文件 frontmatter 与正文的拆分结果。
type FrontmatterResult struct {
	Frontmatter map[string]string
	Body        string
	Unclosed    bool
}

var (
	// ErrInvalidName 表示待新建的命令名不合法。
	ErrInvalidName = errors.New("commands: invalid command name")
	// ErrAlreadyExists 表示目标命令文件已存在。
	ErrAlreadyExists = errors.New("commands: command already exists")
	// ErrScopeNeedsProject 表示操作项目作用域命令但未提供有效绝对路径。
	ErrScopeNeedsProject = errors.New("commands: workspace scope requires an absolute project path")
	// ErrNotLoaded 表示目标路径不在当前已加载的命令或诊断清单中。
	ErrNotLoaded = errors.New("commands: path is not a loaded command file")
)
