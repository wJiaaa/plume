// Package agentplan 提供零业务耦合的 L2 通用 Agent Plan / TodoList 卡片组件，
// 完整实现 Arc Agent Plan 信息层级、6 态矢量图形编码、二合一弹簧进度底线、
// 全量多行执行细节轨迹流（含已完成步骤历史轨迹折叠展开）、420px 响应式适配与明暗双主题微动效。
//
// plan_types.go 定义导出数据模型、文案注入结构、可插拔动效钩子、回调契约与等值/耗时工具。
package agentplan

import (
	"fmt"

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

// PlanStatus 枚举整张计划卡片的全局执行状态，驱动进度条配色、Footer 动作钮与底部状态栏。
type PlanStatus uint8

const (
	StatusIdle      PlanStatus = iota // 未开始 / 停滞
	StatusRunning                     // 运行中
	StatusPaused                      // 已暂停
	StatusFailed                      // 某步失败
	StatusCompleted                   // 全部完成
)

// Step 描述单个步骤的纯视觉渲染数据。
type Step struct {
	ID           string
	Title        string
	ActiveTitle  string
	State        StepState
	DurationSec  int
	AddedByAgent bool
	Note         string
	Substeps     []Substep
	Error        string
	CanAct       bool
}

// Snapshot 描述某时刻整张 Agent Plan 卡片的响应式快照，供增量差量更新零整卡重建。
type Snapshot struct {
	Goal          string
	Status        PlanStatus
	Steps         []Step
	TotalDoneSec  int
	HasHeadAction bool
	ActiveStepNum int // 1-based 当前活跃/暂停/失败步骤序号；0 时按 Steps 自动定位
	ListMaxHeight float32
	CompactHint   bool
}

// Labels 注入本地化文案（零依赖业务语言包，未填字段自动回退干净英文默认）。
type Labels struct {
	PlanTitle        string
	StepCount        func(n int) string
	ProgressCount    func(done, total int) string
	AddedByAgent     string
	FailedBadge      string
	SkippedBadge     string
	Retry            string
	RetryTip         string
	Skip             string
	Pause            string
	Resume           string
	RunningStep      func(step int) string
	PausedAtStep     func(step int) string
	FailedAtStep     func(step int) string
	StalledAtStep    func(step int) string
	NotStarted       string
	CompletedSummary func(dur string) string
	CompletedPlain   string
	PendingCount     func(n int) string
	SubstepCount     func(n int) string
	SubstepShowAll   func(n int) string
	SubstepShowLess  string
	ToggleLabel      func(snap Snapshot, open bool) string
}

// Hooks 提供可插拔微动效与品牌标识插槽，便于上层无缝接入模型彩标、统一 DropdownChevron 与 PlumeSwapText。
type Hooks struct {
	// BrandMark 渲染顶栏 16×16 及新增标 12×12 品牌微标；nil 时默认渲染 icons.Sparkles。
	BrandMark func(size float32, active func() bool, hovered *ui.Signal[bool])
	// Chevron 渲染顶栏右侧折叠指示箭头；nil 时使用内置 action.DropdownChevron。
	Chevron func(open *ui.Signal[bool], size float32, col func() s.Color)
	// StatusText 渲染底部状态短语；nil 时使用内置零叠字稳定短语组件（可直接对接 #011 新版 PlumeSwapText）。
	StatusText func(key string, text func() string, fontSize float32, col func() s.Color)
	// ActiveTitle 渲染进行中步骤的扫光标题；nil 时默认渲染加粗主色单行文本。
	ActiveTitle func(text func() string, fontSize float32, baseCol, litCol func() s.Color)
}

// Callbacks 汇总卡片交互回调，并预留 Phase 2 计划草稿审批态回调接口。
type Callbacks struct {
	OnToggleOpen func(open bool)
	OnPause      func()
	OnResume     func()
	OnRetryStep  func(stepID string)
	OnSkipStep   func(stepID string)

	// Phase 2 预留：submit_plan 结构化草稿编辑、调序与批准。
	OnEditStep    func(stepID, newTitle string)
	OnReorderStep func(fromIdx, toIdx int)
	OnApprove     func()
}

// Options 配置 Agent Plan 卡片实例。
type Options struct {
	Key          string
	Floating     bool             // true: p.LineFloat + 浮层投影；false: p.LineSoft 零浮影
	Open         *ui.Signal[bool] // 外部受控折叠态；nil 时默认展开
	ScrollState  *ui.ScrollState  // 外部受控滚动态；nil 时内部新建
	Snapshot     func() Snapshot  // 响应式快照读取器
	Labels       Labels
	Hooks        Hooks
	Callbacks    Callbacks
	DraftMode    bool
	CompactWidth float32
}

func (l Labels) withDefaults() Labels {
	if l.PlanTitle == "" {
		l.PlanTitle = "Plan"
	}
	if l.StepCount == nil {
		l.StepCount = func(n int) string {
			if n == 1 {
				return "1 step"
			}
			return fmt.Sprintf("%d steps", n)
		}
	}
	if l.ProgressCount == nil {
		l.ProgressCount = func(done, total int) string {
			return fmt.Sprintf("%d of %d", done, total)
		}
	}
	if l.AddedByAgent == "" {
		l.AddedByAgent = "Added by agent"
	}
	if l.FailedBadge == "" {
		l.FailedBadge = "Failed"
	}
	if l.SkippedBadge == "" {
		l.SkippedBadge = "Skipped"
	}
	if l.Retry == "" {
		l.Retry = "Retry"
	}
	if l.RetryTip == "" {
		l.RetryTip = "Retry step"
	}
	if l.Skip == "" {
		l.Skip = "Skip"
	}
	if l.Pause == "" {
		l.Pause = "Pause"
	}
	if l.Resume == "" {
		l.Resume = "Resume"
	}
	if l.RunningStep == nil {
		l.RunningStep = func(step int) string { return fmt.Sprintf("Running step %d", step) }
	}
	if l.PausedAtStep == nil {
		l.PausedAtStep = func(step int) string { return fmt.Sprintf("Paused at step %d", step) }
	}
	if l.FailedAtStep == nil {
		l.FailedAtStep = func(step int) string { return fmt.Sprintf("Step %d failed", step) }
	}
	if l.StalledAtStep == nil {
		l.StalledAtStep = func(step int) string { return fmt.Sprintf("Stopped at step %d", step) }
	}
	if l.NotStarted == "" {
		l.NotStarted = "Not started"
	}
	if l.CompletedSummary == nil {
		l.CompletedSummary = func(dur string) string { return "Completed · " + dur }
	}
	if l.CompletedPlain == "" {
		l.CompletedPlain = "Completed"
	}
	if l.PendingCount == nil {
		l.PendingCount = func(n int) string { return fmt.Sprintf("%d to go", n) }
	}
	if l.SubstepCount == nil {
		l.SubstepCount = func(n int) string { return fmt.Sprintf("%d actions", n) }
	}
	if l.SubstepShowAll == nil {
		l.SubstepShowAll = func(n int) string { return fmt.Sprintf("Show all %d actions", n) }
	}
	if l.SubstepShowLess == "" {
		l.SubstepShowLess = "Show recent"
	}
	return l
}

// FormatDuration 将秒数格式化为紧凑等宽耗时文本（如 21s、1m 12s、1h 02m）。
func FormatDuration(sec int) string {
	if sec <= 0 {
		return ""
	}
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	mins := sec / 60
	remS := sec % 60
	if mins < 60 {
		if remS == 0 {
			return fmt.Sprintf("%dm", mins)
		}
		return fmt.Sprintf("%dm %ds", mins, remS)
	}
	hrs := mins / 60
	remM := mins % 60
	return fmt.Sprintf("%dh %02dm", hrs, remM)
}

type planMetrics struct {
	total          int
	done           int
	settled        int
	pending        int
	activeStepNum  int // 1-based
	activeStepID   string
	activeSubTotal int
	activeSubDone  int
	totalDoneSec   int
}

func computeMetrics(sn Snapshot) planMetrics {
	m := planMetrics{total: len(sn.Steps), totalDoneSec: sn.TotalDoneSec}
	var sumSec int
	var failIdx, activeIdx, pausedIdx int
	var failID, activeID, pausedID string
	for i, st := range sn.Steps {
		switch st.State {
		case StepDone:
			m.done++
			m.settled++
			if st.DurationSec > 0 {
				sumSec += st.DurationSec
			}
		case StepSkipped:
			m.settled++
		case StepFailed:
			if failIdx == 0 {
				failIdx, failID = i+1, st.ID
			}
		case StepActive:
			if activeIdx == 0 {
				activeIdx, activeID = i+1, st.ID
			}
		case StepPaused:
			if pausedIdx == 0 {
				pausedIdx, pausedID = i+1, st.ID
			}
		case StepPending:
			m.pending++
		}
	}
	switch {
	case sn.Status == StatusFailed && failIdx > 0:
		m.activeStepNum, m.activeStepID = failIdx, failID
	case sn.Status == StatusRunning && activeIdx > 0:
		m.activeStepNum, m.activeStepID = activeIdx, activeID
	case sn.Status == StatusPaused && pausedIdx > 0:
		m.activeStepNum, m.activeStepID = pausedIdx, pausedID
	case failIdx > 0:
		m.activeStepNum, m.activeStepID = failIdx, failID
	case activeIdx > 0:
		m.activeStepNum, m.activeStepID = activeIdx, activeID
	case pausedIdx > 0:
		m.activeStepNum, m.activeStepID = pausedIdx, pausedID
	}
	if m.activeStepID != "" {
		for _, st := range sn.Steps {
			if st.ID == m.activeStepID {
				m.activeSubTotal = len(st.Substeps)
				for _, sub := range st.Substeps {
					if sub.State != SubstepRunning {
						m.activeSubDone++
					}
				}
				break
			}
		}
	}
	if sn.ActiveStepNum > 0 {
		m.activeStepNum = sn.ActiveStepNum
	}
	if m.totalDoneSec <= 0 && sumSec > 0 {
		m.totalDoneSec = sumSec
	}
	return m
}

func stepEqual(a, b Step) bool {
	if a.ID != b.ID || a.Title != b.Title || a.ActiveTitle != b.ActiveTitle ||
		a.State != b.State || a.DurationSec != b.DurationSec ||
		a.AddedByAgent != b.AddedByAgent || a.Note != b.Note ||
		a.Error != b.Error || a.CanAct != b.CanAct || len(a.Substeps) != len(b.Substeps) {
		return false
	}
	for i := range a.Substeps {
		if a.Substeps[i] != b.Substeps[i] {
			return false
		}
	}
	return true
}

func snapshotEqual(a, b Snapshot) bool {
	if a.Goal != b.Goal || a.Status != b.Status || a.TotalDoneSec != b.TotalDoneSec ||
		a.HasHeadAction != b.HasHeadAction || a.ActiveStepNum != b.ActiveStepNum ||
		a.ListMaxHeight != b.ListMaxHeight || a.CompactHint != b.CompactHint ||
		len(a.Steps) != len(b.Steps) {
		return false
	}
	for i := range a.Steps {
		if !stepEqual(a.Steps[i], b.Steps[i]) {
			return false
		}
	}
	return true
}

func formatFooterStatusText(sn Snapshot, m planMetrics, labels Labels) string {
	stepNum := max(1, m.activeStepNum)
	switch sn.Status {
	case StatusRunning:
		return labels.RunningStep(stepNum)
	case StatusPaused:
		return labels.PausedAtStep(stepNum)
	case StatusFailed:
		return labels.FailedAtStep(stepNum)
	case StatusCompleted:
		if dur := FormatDuration(m.totalDoneSec); dur != "" {
			return labels.CompletedSummary(dur)
		}
		return labels.CompletedPlain
	default:
		if m.activeStepNum > 0 {
			return labels.StalledAtStep(m.activeStepNum)
		}
		return labels.NotStarted
	}
}
