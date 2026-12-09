// Package status 提供零业务耦合的 L2 纯正 Agent Status 灵动岛组件（对齐 Arc UI Agent status 规范与 Plume AI Mascot）。
// 支持 5 态活体状态环、180ms 垂直错峰滚词与右缘纯 GPU 渐隐、胶囊宽临界阻尼弹簧自适应、
// 原地宽高同步弹簧变形展开 384px+ 多智能体详情卡片、键盘可达与 ReduceMotion 单帧瞬切。
//
// status_types.go 定义状态枚举、多智能体快照模型、内联快捷动作、本地化文案注入与增量等值比对工具。
package status

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/mascot"
)

const (
	// DefaultNarrowWidth 是内联快捷钮自动缩为图标钮且计时礼让的窄宽断点（< 400px）。
	DefaultNarrowWidth float32 = 400
	// DefaultExpandedMinWidth 是展开态灵动岛卡片的最小标杆宽度（384px+）。
	DefaultExpandedMinWidth float32 = 384
	// DefaultExpandedMaxWidth 是展开态灵动岛卡片的最大舒适宽度。
	DefaultExpandedMaxWidth float32 = 448
	// DefaultListMaxHeight 是展开卡片多智能体列表的默认滚动高度上限（精确对齐 5 整行，避免末行被硬裁）。
	DefaultListMaxHeight float32 = 268
	// PillHeight 是收起态灵动岛胶囊与展开态共享 Header 行的恒定高度（圆角 radius=18→16 连贯过渡）。
	PillHeight float32 = 36
	// agentRowHeight 是展开态列表中单只子智能体行的精确固定高度，用于整行容积计算零半行裁切。
	agentRowHeight float32 = 50
	// agentRowGap 是展开态列表相邻两行间距。
	agentRowGap float32 = 2
	// agentListPadY 是展开态列表上下内边距之和（top 4 + bottom 6）。
	agentListPadY float32 = 10
)

// State 表示灵动岛聚合态势或单只子智能体的 5 种活体状态。
type State uint8

const (
	StateWorking    State = iota // 运行中：活体环旋转细弧 + 滚词柔和扫光
	StatePaused                  // 已暂停/排队停滞：活体环定格双竖杠 + 零空转停钟
	StateNeedsInput              // 等待输入/审批：强调色实心点 + 单次轻柔 ping 波纹后停钟
	StateDone                    // 已完成：翠绿圆盘闭合 + 220ms 绘制对勾后停钟
	StateFailed                  // 失败/出错：危险红盘 + 叉号且严格停钟
)

// ActivityKind 表示展开列表中单只智能体实时活动短语前的语义动词图标门类。
type ActivityKind uint8

const (
	ActivityOther ActivityKind = iota
	ActivityRead
	ActivityEdit
	ActivitySearch
	ActivityRun
	ActivityWait
	ActivityDone
	ActivityFail
)

// QuickActionTone 表示胶囊或展开底栏快捷动作按钮的语义色调。
type QuickActionTone uint8

const (
	QuickToneNeutral QuickActionTone = iota
	QuickToneAccent
	QuickToneDanger
)

// QuickAction 描述胶囊右侧或展开底栏的单步快捷动作按钮。
type QuickAction struct {
	ID      string
	Label   string
	Tooltip string
	Icon    *ui.SVG
	Tone    QuickActionTone
}

// AgentItem 描述展开态列表中单只子智能体的纯视觉数据快照。
type AgentItem struct {
	ID           string
	Title        string
	Role         string
	Variant      string // Arc 四大家族形态标识（"pebble"/"ghost"/"cube"/"pixel"，亦兼容 16 种历史 AvatarShape 字符串）
	Avatar       display.Avatar
	MascotState  mascot.State
	State        State
	Activity     string
	ActivityKind ActivityKind
	StatusBadge  string
	Elapsed      string
	CallsText    string
	CanStop      bool
	Stopping     bool
	Selected     bool
	NeedsInput   bool
}

// Snapshot 描述某时刻整枚灵动岛胶囊与展开详情卡片的完整响应式快照。
type Snapshot struct {
	State         State
	Headline      string
	Activity      string
	HeaderSummary string
	Elapsed       string
	Progress      float32
	FooterText    string
	QuickAction   *QuickAction
	FooterAction  *QuickAction
	Items         []AgentItem
	MaxWidth      float32
	ListMaxHeight float32
}

// Labels 注入本地化辅助文案（零依赖业务词表，未填字段自动使用干净英文默认）。
type Labels struct {
	ExpandTip   string
	CollapseTip string
	StopTip     string
	InspectTip  string
	HeaderTitle string
}

// Callbacks 汇总灵动岛交互回调。
type Callbacks struct {
	OnToggleOpen   func(open bool)
	OnSelectAgent  func(id string)
	OnStopAgent    func(id string)
	OnQuickAction  func(actionID string)
	OnFooterAction func(actionID string)
}

// Options 配置 StatusIsland 实例的受控状态、响应式快照源、动效偏好与回调。
type Options struct {
	Key         string
	Open        *ui.Signal[bool]
	ScrollState *ui.ScrollState
	Snapshot    func() Snapshot
	Paused      bool
	NarrowWidth float32
	Labels      Labels
	LabelsFunc  func() Labels // 可选响应式本地化文案源（非空时优先于 Labels，语言切换原地刷新零重建）
	Callbacks   Callbacks
}

func (l Labels) withDefaults() Labels {
	if l.ExpandTip == "" {
		l.ExpandTip = "Expand agent status"
	}
	if l.CollapseTip == "" {
		l.CollapseTip = "Collapse agent status"
	}
	if l.StopTip == "" {
		l.StopTip = "Stop"
	}
	if l.InspectTip == "" {
		l.InspectTip = "Inspect in side panel"
	}
	if l.HeaderTitle == "" {
		l.HeaderTitle = "Agent status"
	}
	return l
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

func quickActionEqual(a, b *QuickAction) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.ID == b.ID && a.Label == b.Label && a.Tooltip == b.Tooltip && a.Icon == b.Icon && a.Tone == b.Tone
}

func agentItemEqual(a, b AgentItem) bool {
	return a.ID == b.ID &&
		a.Title == b.Title &&
		a.Role == b.Role &&
		a.Variant == b.Variant &&
		a.Avatar == b.Avatar &&
		a.MascotState == b.MascotState &&
		a.State == b.State &&
		a.Activity == b.Activity &&
		a.ActivityKind == b.ActivityKind &&
		a.StatusBadge == b.StatusBadge &&
		a.Elapsed == b.Elapsed &&
		a.CallsText == b.CallsText &&
		a.CanStop == b.CanStop &&
		a.Stopping == b.Stopping &&
		a.Selected == b.Selected &&
		a.NeedsInput == b.NeedsInput
}

func snapshotEqual(a, b Snapshot) bool {
	if a.State != b.State ||
		a.Headline != b.Headline ||
		a.Activity != b.Activity ||
		a.HeaderSummary != b.HeaderSummary ||
		a.Elapsed != b.Elapsed ||
		a.Progress != b.Progress ||
		a.FooterText != b.FooterText ||
		a.MaxWidth != b.MaxWidth ||
		a.ListMaxHeight != b.ListMaxHeight ||
		!quickActionEqual(a.QuickAction, b.QuickAction) ||
		!quickActionEqual(a.FooterAction, b.FooterAction) ||
		len(a.Items) != len(b.Items) {
		return false
	}
	for i := range a.Items {
		if !agentItemEqual(a.Items[i], b.Items[i]) {
			return false
		}
	}
	return true
}

// InferActivityKind 根据状态与活动短语推断展开列表中语义动词小图标门类。
func InferActivityKind(st State, activity string) ActivityKind {
	switch st {
	case StateNeedsInput:
		return ActivityWait
	case StateDone:
		return ActivityDone
	case StateFailed:
		return ActivityFail
	case StatePaused:
		return ActivityOther
	}
	low := strings.ToLower(strings.TrimSpace(activity))
	switch {
	case strings.Contains(low, "read") || strings.Contains(low, "读取") || strings.Contains(low, "查看"):
		return ActivityRead
	case strings.Contains(low, "edit") || strings.Contains(low, "write") || strings.Contains(low, "编辑") || strings.Contains(low, "写入") || strings.Contains(low, "修改"):
		return ActivityEdit
	case strings.Contains(low, "grep") || strings.Contains(low, "glob") || strings.Contains(low, "search") || strings.Contains(low, "扫描") || strings.Contains(low, "搜索") || strings.Contains(low, "查找"):
		return ActivitySearch
	case strings.Contains(low, "bash") || strings.Contains(low, "test") || strings.Contains(low, "run") || strings.Contains(low, "执行") || strings.Contains(low, "单测") || strings.Contains(low, "构建"):
		return ActivityRun
	default:
		return ActivityOther
	}
}

// composePillPhrase 将主标签与实时活动词拼合为收起态单行摘要。
func composePillPhrase(headline, activity string) string {
	switch {
	case headline != "" && activity != "":
		return headline + " · " + activity
	case headline != "":
		return headline
	default:
		return activity
	}
}

// estimateBodyHeight 依据摘要行、条目数与底栏存在性提供展开内容区的首帧精准估算高度，与实测误差 ≤2px。
func estimateBodyHeight(sn Snapshot) float32 {
	progressH := float32(16) // 1px 顶线 + 上下内边距 + 3px 分段进度条
	if sn.HeaderSummary != "" {
		progressH = 38 // 含紧凑单行汇总与 3px 分段进度条
	}
	listCap := sn.ListMaxHeight
	if listCap <= 0 {
		listCap = DefaultListMaxHeight
	}
	n := len(sn.Items)
	if n <= 0 {
		n = 1
	}
	rawListH := float32(n)*agentRowHeight + float32(max(0, n-1))*agentRowGap + agentListPadY
	listH := min(listCap, rawListH)
	total := progressH + listH
	if sn.FooterText != "" || sn.FooterAction != nil {
		total += 37
	}
	return max(float32(56), total)
}
