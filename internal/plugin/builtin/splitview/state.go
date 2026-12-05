// Package splitview 提供 plume.split-view 双会话分屏插件的纯领域状态机、几何计算与操作结果定义。
// 本包属于 L1 纯领域层，仅依赖 Go 标准库，严禁导入任何 GUI、UI 或应用状态包。
// state.go 定义分屏常量、错误哨兵、左右侧枚举、布局结果与动作结果值类型。
package splitview

import (
	"errors"
	"math"
)

const (
	// PluginID 是双会话分屏内置插件在全局注册表中的唯一保留标识。
	PluginID = "plume.split-view"

	// MinPaneWidth 是单个分屏窗格的最小逻辑像素宽度。
	MinPaneWidth float32 = 420
	// CompactMaxWidth 是紧凑窄屏窗口阈值（小于该宽度时禁止新开分屏并将已开分屏临时退化为单屏）。
	CompactMaxWidth float32 = 760
	// DividerWidth 是左右分屏中间 1px 语义竖线宽度。
	DividerWidth float32 = 1
	// MinSplitStageWidth 是聊天主舞台能够同时渲染左右两屏与分割线的最小净宽（420 + 1 + 420 = 841）。
	MinSplitStageWidth float32 = MinPaneWidth*2 + DividerWidth

	// DefaultShare 是未配置或双击重置后的默认左屏占比。
	DefaultShare float32 = 0.5
	// MinShare 是允许持久化的最小左屏占比。
	MinShare float32 = 0.2
	// MaxShare 是允许持久化的最大左屏占比。
	MaxShare float32 = 0.8

	// DragHitWidth 是分割线拖拽热区总宽度（左 1px + 右 8px，避让左屏滚动条）。
	DragHitWidth float32 = 9
	// DragHitLeft 是分割线拖拽热区向左延伸的逻辑像素宽度。
	DragHitLeft float32 = 1
	// DragHitRight 是分割线拖拽热区向右延伸的逻辑像素宽度。
	DragHitRight float32 = 8

	// KeyboardStepPx 是分割线聚焦后方向键单步调整像素步长。
	KeyboardStepPx float32 = 16
	// KeyboardFastStepPx 是分割线聚焦后 Shift+方向键快速调整像素步长。
	KeyboardFastStepPx float32 = 64

	// PaneLeftID 是左侧分屏窗格的稳定领域标识。
	PaneLeftID = "left"
	// PaneRightID 是右侧分屏窗格的稳定领域标识。
	PaneRightID = "right"
)

var (
	// ErrTooNarrow 表示当前窗口宽度小于 CompactMaxWidth（760px），无法并排开启双屏。
	ErrTooNarrow = errors.New("splitview: window too narrow for split view")
	// ErrNoOtherSession 表示当前不存在可并排打开的其他会话。
	ErrNoOtherSession = errors.New("splitview: no other session available")
	// ErrEmptyTarget 表示请求分屏打开的目标会话 ID 为空。
	ErrEmptyTarget = errors.New("splitview: empty target session id")
)

// Side 标识双分屏的左侧或右侧位置。
type Side uint8

const (
	SideLeft Side = iota
	SideRight
)

// Opposite 返回与当前位置相对的另一侧。
func (s Side) Opposite() Side {
	if s == SideLeft {
		return SideRight
	}
	return SideLeft
}

// PaneID 返回该侧对应的稳定窗格领域标识（"left" 或 "right"）。
func (s Side) PaneID() string {
	if s == SideRight {
		return PaneRightID
	}
	return PaneLeftID
}

// String 返回可读的侧别名称。
func (s Side) String() string {
	return s.PaneID()
}

// ActionKind 枚举领域状态机执行操作后向宿主层发出的动作指令类型。
type ActionKind uint8

const (
	ActionNone ActionKind = iota
	ActionOpen
	ActionFocus
	ActionSwapFocus
	ActionSwitch
	ActionClose
	ActionCollapse
	ActionClearFocused
)

// String 返回动作指令的可读名称。
func (k ActionKind) String() string {
	switch k {
	case ActionOpen:
		return "open"
	case ActionFocus:
		return "focus"
	case ActionSwapFocus:
		return "swap_focus"
	case ActionSwitch:
		return "switch"
	case ActionClose:
		return "close"
	case ActionCollapse:
		return "collapse"
	case ActionClearFocused:
		return "clear_focused"
	default:
		return "none"
	}
}

// State 是双会话分屏的不可变值快照：
// Active 为 true 时，焦点会话由宿主 CurrentID 表达并位于 FocusedSide，非焦点会话为 OtherSessionID 并位于 OtherSide（恒等于 FocusedSide.Opposite()）。
type State struct {
	Active         bool
	OtherSessionID string
	OtherSide      Side
	Share          float32
	FocusedSide    Side
}

// PaneSlot 描述单帧布局计算产出的单个可见窗格槽位（含稳定 PaneID 与分配像素宽）。
type PaneSlot struct {
	PaneID    string
	Side      Side
	SessionID string
	Focused   bool
	Width     float32
}

// Layout 描述单帧舞台布局计算结果：仅当 SplitRendered 为 true 时绘制左右双屏与 1px 分割线；
// 若 Active 为 true 但窗口或舞台过窄，Degraded 为 true，保留内存分屏态并临时以单屏呈现焦点窗格。
type Layout struct {
	SplitRendered bool
	Degraded      bool
	Share         float32
	LeftWidth     float32
	RightWidth    float32
	DividerX      float32
	DividerWidth  float32
	Panes         []PaneSlot
	FocusedPaneID string
}

// OpenResult 描述 OpenSplit 执行后的状态变更与宿主执行指令。
type OpenResult struct {
	Action        ActionKind
	NextCurrentID string
	ReadSessionID string // 焦点停留在空白页时，需要宿主顺带清除未读标记的对侧会话 ID
	SplitActive   bool
	State         State
	Err           error
}

// SelectResult 描述 SelectSession 执行后的焦点切换、原地对调或空白页自动收起指令。
type SelectResult struct {
	Action        ActionKind
	NextCurrentID string
	SplitActive   bool
	State         State
}

// CloseResult 描述 CloseScreen 执行后关闭目标屏并回退单屏的指令。
type CloseResult struct {
	Action          ActionKind
	NextCurrentID   string
	ClosedFocused   bool
	SurvivingPaneID string
	SplitActive     bool
	State           State
}

// ToggleResult 描述 ToggleSplit 开关分屏的执行结果。
type ToggleResult struct {
	Action        ActionKind
	NextCurrentID string
	ReadSessionID string
	SplitActive   bool
	State         State
	Err           error
}

// FocusResult 描述 FocusOther 左右焦点互切的执行结果。
type FocusResult struct {
	Action        ActionKind
	NextCurrentID string
	SplitActive   bool
	State         State
}

// RemoveResult 描述 OnSessionRemoved 处理会话删除或归档后的分屏联动结果。
type RemoveResult struct {
	Action        ActionKind
	NextCurrentID string
	SplitActive   bool
	State         State
}

// NormalizeShare 将分屏比例归一化至 [MinShare, MaxShare]；非正数或 NaN/Inf 回退 DefaultShare。
func NormalizeShare(share float32) float32 {
	v := float64(share)
	if math.IsNaN(v) || math.IsInf(v, 0) || share <= 0 {
		return DefaultShare
	}
	if share < MinShare {
		return MinShare
	}
	if share > MaxShare {
		return MaxShare
	}
	return share
}

func clampFloat32(v, lo, hi float32) float32 {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
