// Package agentplan 提供零业务耦合的 L2 通用 Agent Plan / TodoList 极简卡片组件：
// Draft 原生可编辑审核态（指针拖拽重排、原地改名、Suggested 34ms 流式浮现与 1.8s 浅光洗入、
// + Add step 临界阻尼弹簧滑入、极简 Keep planning / Approve plan 操作底栏）
// → 同实例原地无缝变形 Running/Paused（180ms 错峰交叉淡变、执行态无冗余底栏、点击步骤原地展开/折叠子项）
// → Completed 全部完成后自动平滑退场消失不再常驻。
//
// plan_types.go 定义导出数据模型、文案注入结构、可插拔动效钩子、回调契约与选项配置。
package agentplan

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// DefaultCompactWidth 为宽/窄响应式布局切换断点（对齐 Arc Agent Plan 420px 规范）。
const DefaultCompactWidth float32 = 420

// StepState 枚举单个计划步骤的六种视觉与交互状态。
type StepState uint8

const (
	StepPending StepState = iota // 待执行
	StepActive                   // 进行中（运行）
	StepPaused                   // 暂停中
	StepDone                     // 已完成
	StepFailed                   // 失败态
	StepSkipped                  // 已跳过
)

// SubstepKind 枚举步骤子活动痕迹行的语义图标门类。
type SubstepKind uint8

const (
	SubstepOther  SubstepKind = iota // 通用工具
	SubstepRead                      // 读取文件
	SubstepCreate                    // 新建文件
	SubstepEdit                      // 编辑修改
	SubstepSearch                    // 搜索检索
	SubstepRun                       // 运行命令/构建
	SubstepTest                      // 运行测试/单测
	SubstepAgent                     // 派发子智能体/协作会话
	SubstepWeb                       // 浏览器操作/网页抓取
)

// SubstepState 枚举单条子活动明细行的实时执行状态。
type SubstepState uint8

const (
	SubstepDone    SubstepState = iota // 已完成
	SubstepRunning                     // 进行中
	SubstepFailed                      // 执行失败
)

// Substep 表示单条子活动明细行。
type Substep struct {
	ID    string
	Kind  SubstepKind
	Text  string
	State SubstepState
	Meta  string // 可选紧凑元信息（如耗时 12s）
}

// PlanStatus 枚举整张计划卡片的全局生命周期状态，驱动顶栏切换、Draft 操作栏与完成态自动隐藏。
type PlanStatus uint8

const (
	StatusIdle      PlanStatus = iota // 未开始 / 停滞
	StatusRunning                     // 运行中
	StatusPaused                      // 已暂停
	StatusFailed                      // 某步失败
	StatusCompleted                   // 全部完成
	StatusDraft                       // 计划草案审核与编辑态（Plan Mode）
)

// Step 描述单个步骤的纯视觉与交互渲染数据。
type Step struct {
	ID           string
	Title        string
	ActiveTitle  string
	State        StepState
	DurationSec  int
	AddedByAgent bool
	Suggested    bool // Draft 态由 Keep planning 建议新增的步骤：触发 34ms/chunk 流现与 1.8s 洗入动画
	HasDetail    bool // 该节点是否附带详细设计方案或执行档案（用于在行尾给出轻巧联动指示）
	Note         string
	Substeps     []Substep
	Error        string
	CanAct       bool
}

// Snapshot 描述某时刻整张 Agent Plan 卡片的响应式快照，供同实例增量更新零整卡重建。
type Snapshot struct {
	Goal           string
	Status         PlanStatus
	Steps          []Step
	TotalDoneSec   int
	ListMaxHeight  float32
	CompactHint    bool
	ModelName      string // Draft 态顶栏右侧展示的编写计划模型名（切入 Running 时与 X of N 交叉淡变）
	Reviewing      bool   // Draft 态 Keep planning AI 复核进行中标志
	SelectedStepID string // 可选高亮选中的步骤 ID
}

// Labels 注入本地化文案（零依赖业务语言包，未填字段自动回退干净英文默认）。
type Labels struct {
	PlanTitle       string
	StepCount       func(n int) string
	ProgressCount   func(done, total int) string
	AddedByAgent    string
	FailedBadge     string
	SkippedBadge    string
	Retry           string
	RetryTip        string
	Skip            string
	Pause           string
	PendingCount    func(n int) string
	SubstepCount    func(n int) string
	SubstepShowAll  func(n int) string
	SubstepShowLess string
	ToggleLabel     func(snap Snapshot, open bool) string

	// Draft 草案编辑与审核文案
	AddStep            string
	AddStepPlaceholder string
	CancelAddStep      string
	KeepPlanning       string
	ReviewingPlan      string
	ApprovePlan        string
	SuggestedBadge     string
	DragToReorder      string
	DeleteStep         string
	StepTitleLabel     string
	InspectStep        string
	DraftFooterHint    string
}

// Hooks 提供可插拔微动效与品牌标识插槽，便于上层无缝接入模型彩标、统一 DropdownChevron 与扫光标题。
type Hooks struct {
	// BrandMark 渲染顶栏 16×16 及新增标 12×12 品牌微标；nil 时默认渲染 icons.Sparkles。
	BrandMark func(size float32, active func() bool, hovered *ui.Signal[bool])
	// Chevron 渲染顶栏右侧折叠指示箭头；nil 时使用内置 action.DropdownChevron。
	Chevron func(open *ui.Signal[bool], size float32, col func() s.Color)
	// ActiveTitle 渲染进行中步骤的扫光标题；nil 时默认渲染加粗主色单行文本。
	ActiveTitle func(text func() string, fontSize float32, baseCol, litCol func() s.Color)
}

// Callbacks 汇总卡片交互回调（失败步骤内联控制、Draft 编辑审核与可选步骤选中）。
type Callbacks struct {
	OnToggleOpen func(open bool)
	OnRetryStep  func(stepID string)
	OnSkipStep   func(stepID string)

	// Draft 计划草案原地编辑、增删、重排、AI 复核与批准执行
	OnEditStep     func(stepID, newTitle string)
	OnReorderStep  func(fromIdx, toIdx int)
	OnAddStep      func(title string)
	OnDeleteStep   func(stepID string)
	OnKeepPlanning func()
	OnApprove      func()

	// 可选步骤选中回调（默认 nil：点击步骤仅在卡片内展开/折叠子项，不联动外部面板）
	OnSelectStep func(stepID string)
}

// Options 配置 Agent Plan 卡片实例。
type Options struct {
	Key          string
	Floating     bool             // true: p.LineFloat + 浮层投影；false: p.LineSoft 零浮影
	Open         *ui.Signal[bool] // 外部受控折叠态；nil 时默认展开
	ScrollState  *ui.ScrollState  // 外部受控滚动态；nil 时内部新建
	Snapshot     func() Snapshot  // 响应式快照读取器
	Labels       Labels
	LabelsFunc   func() Labels // 可选响应式本地化文案源（非空时优先于 Labels，语言切换原地刷新零重建）
	Hooks        Hooks
	Callbacks    Callbacks
	DraftMode    bool // 兼容标记：StatusIdle 且 DraftMode=true 时按草案态处理
	CompactWidth float32
}

// labelSource 统一静态 Labels（零 StaticEffects）与响应式 LabelsFunc（语言切换原地更新）两套文案读取路径。
type labelSource struct {
	static  Labels
	dynamic func() Labels
}

func newLabelSource(opts Options) labelSource {
	if opts.LabelsFunc != nil {
		fn := opts.LabelsFunc
		return labelSource{dynamic: func() Labels { return fn().withDefaults() }}
	}
	return labelSource{static: opts.Labels.withDefaults()}
}

func (ls labelSource) read() Labels {
	if ls.dynamic != nil {
		return ls.dynamic()
	}
	return ls.static
}

func (ls labelSource) text(pick func(Labels) string) ui.Element {
	if ls.dynamic != nil {
		return ui.Text(func() string { return pick(ls.dynamic()) })
	}
	return ui.Text(pick(ls.static))
}

func (ls labelSource) setLabel(el ui.Element, pick func(Labels) string) ui.Element {
	if ls.dynamic != nil {
		return el.Label(func() string { return pick(ls.dynamic()) })
	}
	return el.Label(pick(ls.static))
}

func (ls labelSource) setTooltip(el ui.Element, pick func(Labels) string) ui.Element {
	if ls.dynamic != nil {
		return el.Tooltip(func() string { return pick(ls.dynamic()) })
	}
	if tip := pick(ls.static); tip != "" {
		return el.Tooltip(tip)
	}
	return el
}

func (ls labelSource) setPlaceholder(el *ui.TextInputElement, pick func(Labels) string) *ui.TextInputElement {
	if ls.dynamic != nil {
		return el.Placeholder(func() string { return pick(ls.dynamic()) })
	}
	return el.Placeholder(pick(ls.static))
}
