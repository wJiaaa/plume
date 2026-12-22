// layout.go 定义桌面窗口壳层几何常量、平台快捷键文案、色板快捷入口与会话消息流回合窗口状态机。
package kit

import (
	"runtime"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// DrawFrostedSurface 委托给 internal/ui/tokens/theme 的统一毛玻璃着色器实现。
func DrawFrostedSurface(painter *ui.Painter, r ui.Rect, blur float32, tint, fallback s.Color, radius float32) {
	theme.DrawFrostedSurface(painter, r, blur, tint, fallback, radius)
}

// DrawFrostedSurfaceOpacity 以固定模糊半径配合整层不透明度绘制毛玻璃遮罩。
func DrawFrostedSurfaceOpacity(painter *ui.Painter, r ui.Rect, blur float32, tint, fallback s.Color, radius, opacity float32) {
	theme.DrawFrostedSurfaceOpacity(painter, r, blur, tint, fallback, radius, opacity)
}

// ShortcutLabel 按平台生成快捷键文案：macOS 用 ⌘，Windows/Linux 用 Ctrl+。
func ShortcutLabel(key string) string {
	if runtime.GOOS == "darwin" {
		return "⌘" + key
	}
	return "Ctrl+" + key
}

// CtrlShortcutLabel 按平台生成 Control 快捷键文案：macOS 用 ⌃，Windows/Linux 用 Ctrl+。
func CtrlShortcutLabel(key string) string {
	if runtime.GOOS == "darwin" {
		return "⌃" + key
	}
	return "Ctrl+" + key
}

// ShortcutKeycaps 按平台返回按钮内联键帽文本切片；show 为 false 时返回 nil。
func ShortcutKeycaps(show bool, kind string) []string {
	if !show {
		return nil
	}
	mac := runtime.GOOS == "darwin"
	switch kind {
	case "esc":
		return []string{"Esc"}
	case "enter":
		if mac {
			return []string{"↩\uFE0E"}
		}
		return []string{"Enter"}
	case "cmd-enter":
		if mac {
			return []string{"⌘", "↩\uFE0E"}
		}
		return []string{"Ctrl+Enter"}
	case "shift-cmd-enter":
		if mac {
			return []string{"⇧", "⌘", "↩\uFE0E"}
		}
		return []string{"Ctrl+Shift+Enter"}
	default:
		return nil
	}
}

// 窗口壳层几何参数。
const (
	// RailWidth 保留历史布局常量并置 0（左侧 48px 竖直图标活动栏已移除）。
	RailWidth           float32 = 0
	SidebarDefaultWidth float32 = 248
	SidebarMinWidth     float32 = 240
	SidebarMaxWidth     float32 = 420
	PanelDefaultWidth   float32 = 420
	PanelMinWidth       float32 = 300
	PanelToggleRoom     float32 = 42
	ContentMinWidth     float32 = 420
	CompactWindowWidth  float32 = 760
	MainToolbarHeight   float32 = 40
	NativeHeaderHeight  float32 = 32
	CardInset           float32 = theme.CardInset
	MainFrameBorder     float32 = 0.5
	ContentMaxWidth     float32 = 760
	ContentWideMaxWidth float32 = 960
	WelcomeMaxWidth     float32 = 720
)

const (
	CornerRadius               = theme.CornerRadius
	ThemeTransitionDuration    = theme.DarkDuration
	ThemeAccentDuration        = theme.AccentDuration
	ThemeContrastDuration      = theme.ContrastDuration
	ThemeTransitionSnapEpsilon = theme.SnapEpsilon
)

type (
	// ThemeResolver 与 ThemeTarget 透传 theme 的 1.0 响应式主题解析器类型。
	ThemeResolver = theme.Resolver
	ThemeTarget   = theme.Target
)

var (
	PlumePalette           = theme.Compute
	PlumePaletteWithColors = theme.ComputeWithColors
	LerpFloat32            = theme.Lerp
	QuantizedDarkMix       = theme.QuantizedDarkMix
	MixPalette             = theme.Mix
	NewThemeResolver       = theme.NewResolver
)

const (
	// DefaultTranscriptWindowTurns 控制会话消息流默认渲染的最多回合数以及单次展开/后翻的最大步进轮数。
	DefaultTranscriptWindowTurns = 10
	// DefaultTranscriptWindowMinTurns 保证即便单轮回复极长，窗口也至少展示最近 1 轮（不再强行叠加多轮长文）。
	DefaultTranscriptWindowMinTurns = 1
	// DefaultTranscriptWindowBudgetRunes 控制单窗默认加载与每次步进的有效字符预算；
	// 短对话可装满 10 轮，多轮万字长文自动收紧到 2–5 轮避免一打开就滚几十屏。
	DefaultTranscriptWindowBudgetRunes = 6000
)

// DefaultWindowSizeForWeights 按末尾回合有效字符权重计算默认窗口轮数（区间 [min(1,total), min(10,total)]）。
func DefaultWindowSizeForWeights(weights []int) int {
	total := len(weights)
	if total <= DefaultTranscriptWindowMinTurns {
		return total
	}
	return EarlierStepForWeights(weights, total)
}

// EarlierStepForWeights 计算从 start 向前展开一步应纳入的回合数（保底 1 轮、上限 10 轮、受字符预算约束）。
func EarlierStepForWeights(weights []int, start int) int {
	if start <= 0 || len(weights) == 0 {
		return 0
	}
	if start > len(weights) {
		start = len(weights)
	}
	limit := min(start, DefaultTranscriptWindowTurns)
	minTake := min(start, DefaultTranscriptWindowMinTurns)
	sum, taken := 0, 0
	for i := start - 1; i >= start-limit; i-- {
		w := max(0, weights[i])
		if taken >= minTake && sum+w > DefaultTranscriptWindowBudgetRunes {
			break
		}
		sum += w
		taken++
	}
	return max(minTake, taken)
}

// LaterStepForWeights 计算从 end 向后展开一步应纳入的回合数（保底 1 轮、上限 10 轮、受字符预算约束）。
func LaterStepForWeights(weights []int, end int) int {
	total := len(weights)
	if end >= total || total == 0 {
		return 0
	}
	if end < 0 {
		end = 0
	}
	rem := total - end
	limit := min(rem, DefaultTranscriptWindowTurns)
	minTake := min(rem, DefaultTranscriptWindowMinTurns)
	sum, taken := 0, 0
	for i := end; i < end+limit; i++ {
		w := max(0, weights[i])
		if taken >= minTake && sum+w > DefaultTranscriptWindowBudgetRunes {
			break
		}
		sum += w
		taken++
	}
	return max(minTake, taken)
}

// TranscriptWindow 维护单视口会话消息流的回合滑动窗口：
// 默认钉在末尾最近一窗（按轮数与字符预算双上限）；跨窗跳转旧轮时临时固定右边界 End。
type TranscriptWindow struct {
	// Size 为当前窗口包含的回合数；<= 0 时按默认规则计算。
	Size int
	// End 为窗口右边界（不含，0-based 回合索引）；<= 0 表示钉在末尾 total。
	End int
}

// Bounds 按总回合数 total 返回当前窗口覆盖的左闭右开回合区间 [start, end)。
func (w TranscriptWindow) Bounds(total int) (start, end int) {
	if total <= 0 {
		return 0, 0
	}
	size := max(DefaultTranscriptWindowTurns, w.Size)
	end = total
	if w.End > 0 && w.End < total {
		end = w.End
	}
	return max(0, end-size), end
}

// HiddenEarlier 返回当前窗口之前尚未挂载的更早回合数。
func (w TranscriptWindow) HiddenEarlier(total int) int {
	start, _ := w.Bounds(total)
	return start
}

// HiddenLater 返回当前窗口之后尚未挂载的较新回合数。
func (w TranscriptWindow) HiddenLater(total int) int {
	_, end := w.Bounds(total)
	return max(0, total-end)
}

// HasLater 报告当前窗口右侧是否还有更晚的回合未展示。
func (w TranscriptWindow) HasLater(total int) bool {
	return w.HiddenLater(total) > 0
}

// Earlier 向前再展开一个步进（10 轮）的更早回合；若已到第 0 轮则保持不变。
func (w *TranscriptWindow) Earlier(total int) {
	if w == nil {
		return
	}
	start, end := w.Bounds(total)
	if start <= 0 {
		return
	}
	w.Size = min(end, max(DefaultTranscriptWindowTurns, end-start)+DefaultTranscriptWindowTurns)
	if w.End >= total {
		w.End = 0
	}
}

// Later 向后再展开一个步进（10 轮）的较新回合；左边界保持原地，触达末尾后重新钉回 total。
func (w *TranscriptWindow) Later(total int) {
	if w == nil {
		return
	}
	start, end := w.Bounds(total)
	if end >= total {
		w.End = 0
		return
	}
	nextEnd := min(total, end+DefaultTranscriptWindowTurns)
	w.Size = max(DefaultTranscriptWindowTurns, nextEnd-start)
	if nextEnd >= total {
		w.End = 0
	} else {
		w.End = nextEnd
	}
}

// Latest 将窗口重新钉回末尾并保留不低于默认轮数的已展开容量，避免瞬间卸载导致视口高度骤降。
func (w *TranscriptWindow) Latest() {
	if w == nil {
		return
	}
	w.End = 0
	if w.Size < DefaultTranscriptWindowTurns {
		w.Size = DefaultTranscriptWindowTurns
	}
}

// BoundsForWeights 按各回合有效字符权重返回当前窗口覆盖的左闭右开区间 [start, end)。
func (w TranscriptWindow) BoundsForWeights(weights []int) (start, end int) {
	total := len(weights)
	if total <= 0 {
		return 0, 0
	}
	end = total
	if w.End > 0 && w.End < total {
		end = w.End
	}
	size := w.Size
	if size <= 0 {
		size = EarlierStepForWeights(weights, end)
	}
	size = max(min(total, DefaultTranscriptWindowMinTurns), size)
	return max(0, end-size), end
}

// EarlierWithStep 向前展开 step 轮（step <= 0 时按权重预算自动计算）；若已达第 0 轮保持不变。
func (w *TranscriptWindow) EarlierWithStep(weights []int, step int) {
	if w == nil {
		return
	}
	total := len(weights)
	start, end := w.BoundsForWeights(weights)
	if start <= 0 {
		return
	}
	if step <= 0 {
		step = EarlierStepForWeights(weights, start)
	}
	w.Size = min(end, (end-start)+step)
	if w.End >= total {
		w.End = 0
	}
}

// LaterWithStep 向后展开 step 轮（step <= 0 时按权重预算自动计算），左边界保持原地，触底后重新钉回 total。
func (w *TranscriptWindow) LaterWithStep(weights []int, step int) {
	if w == nil {
		return
	}
	total := len(weights)
	start, end := w.BoundsForWeights(weights)
	if end >= total {
		w.End = 0
		return
	}
	if step <= 0 {
		step = LaterStepForWeights(weights, end)
	}
	nextEnd := min(total, end+step)
	w.Size = max(min(total, DefaultTranscriptWindowMinTurns), nextEnd-start)
	if nextEnd >= total {
		w.End = 0
	} else {
		w.End = nextEnd
	}
}

// KeepLastWithMin 将窗口钉回末尾并收缩到至少包含最近 size 轮（下限为 minTurns，<=0 时回落默认 10 轮）。
func (w *TranscriptWindow) KeepLastWithMin(size, minTurns int) {
	if w == nil {
		return
	}
	if minTurns <= 0 {
		minTurns = DefaultTranscriptWindowTurns
	}
	w.End = 0
	w.Size = max(minTurns, size)
}

// KeepLast 将窗口钉回末尾并收缩到至少包含最近 size 轮（下限为默认 10 轮）。
func (w *TranscriptWindow) KeepLast(size int) {
	w.KeepLastWithMin(size, DefaultTranscriptWindowTurns)
}

// RevealForWeights 按字符权重将指定回合 roundIdx 移入窗口；已在窗内返回 false，否则重定位并返回 true。
func (w *TranscriptWindow) RevealForWeights(roundIdx int, weights []int) bool {
	total := len(weights)
	if w == nil || total <= 0 {
		return false
	}
	roundIdx = max(0, min(total-1, roundIdx))
	start, end := w.BoundsForWeights(weights)
	if roundIdx >= start && roundIdx < end {
		return false
	}
	step := LaterStepForWeights(weights, roundIdx)
	lead := min(roundIdx, min(2, max(0, step-1)))
	var nextEnd int
	if lead > 0 && step >= DefaultTranscriptWindowTurns {
		nextEnd = min(total, max(step, roundIdx+step-lead))
		w.Size = step
	} else {
		nextEnd = min(total, roundIdx+step)
		w.Size = max(min(total, DefaultTranscriptWindowMinTurns), nextEnd-max(0, roundIdx-lead))
	}
	if nextEnd >= total {
		w.End = 0
	} else {
		w.End = nextEnd
	}
	return true
}

// Reveal 将指定回合 roundIdx 移入窗口；若目标已在窗内则返回 false，否则重定位窗口并返回 true。
func (w *TranscriptWindow) Reveal(roundIdx, total int) bool {
	if w == nil || total <= 0 {
		return false
	}
	roundIdx = max(0, min(total-1, roundIdx))
	start, end := w.Bounds(total)
	if roundIdx >= start && roundIdx < end {
		return false
	}
	step := DefaultTranscriptWindowTurns
	nextEnd := min(total, max(step, roundIdx+step-2))
	w.Size = step
	if nextEnd >= total {
		w.End = 0
	} else {
		w.End = nextEnd
	}
	return true
}

// ComputeTranscriptColumnMetrics 计算对话流左右内边距与气泡最大宽度（扣除右侧浮坞宽度）。
func ComputeTranscriptColumnMetrics(listW, dockW, maxW float32, isChild bool) (padLeft, padRight, bubbleMaxW float32) {
	minColW := float32(240)
	if isChild {
		minColW = 200
	}
	availW := max(float32(0), listW-dockW)
	pl, pr := ChatColumnInsets(availW, maxW)
	return pl, pr + dockW, max(minColW, min(maxW, max(minColW, availW-pl-pr)))
}
