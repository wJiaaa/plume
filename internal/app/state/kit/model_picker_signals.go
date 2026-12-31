// model_picker_signals.go 定义窗格模型菜单与共享模型选择器共用的纯响应式信号状态机 ModelPickerSignals（零 ui.Element，零业务依赖）。
package kit

import "github.com/egoist/mygo/ui"

const defaultModelPickerPick = "all"

// ModelPickerSignals 封装模型选择弹层的纯响应式信号状态（展开态、搜索词、左侧筛选轨、高亮下标、键盘导航标记、分组折叠修订与滚动状态）。
// 全部方法支持零值安全惰性初始化，仅在 UI 主线程访问，供 state.ModelMenuUIState 与 state/kit/modelpicker.State 共同匿名嵌入。
type ModelPickerSignals[P ~string] struct {
	Scroll *ui.ScrollState

	openSig       *ui.Signal[bool]
	querySig      *ui.Signal[string]
	pickSig       *ui.Signal[P]
	activeSig     *ui.Signal[int]
	keyedSig      *ui.Signal[bool]
	collapsed     map[string]bool
	collapseRev   *ui.Signal[uint64]
	onOpenChanged func()
}

// EnsureScroll 惰性初始化并返回模型选择弹层滚动状态，避免 1.0 零值 ScrollState。
func (s *ModelPickerSignals[P]) EnsureScroll() *ui.ScrollState {
	if s == nil {
		return nil
	}
	return EnsureScroll(&s.Scroll)
}

// EnsureSignals 惰性初始化全部底层 MyGo 1.0 信号，保证同一实例在生命周期内信号指针稳定。
func (s *ModelPickerSignals[P]) EnsureSignals() {
	if s == nil {
		return
	}
	if s.openSig == nil {
		s.openSig = ui.NewSignal(false)
	}
	if s.querySig == nil {
		s.querySig = ui.NewSignal("")
	}
	if s.pickSig == nil {
		s.pickSig = ui.NewSignal(P(defaultModelPickerPick))
	}
	if s.activeSig == nil {
		s.activeSig = ui.NewSignal(0)
	}
	if s.keyedSig == nil {
		s.keyedSig = ui.NewSignal(false)
	}
	if s.collapseRev == nil {
		s.collapseRev = ui.NewSignal(uint64(0))
	}
}

// SetOnOpenChanged 注册展开态实际发生翻转时的主线程联动回调（例如刷新所属窗口的聚合弹层状态）。
func (s *ModelPickerSignals[P]) SetOnOpenChanged(fn func()) {
	if s == nil {
		return
	}
	s.onOpenChanged = fn
}

// OpenSignal 惰性初始化并返回展开态信号，供触发按钮直接订阅或驱动下拉箭头旋转。
func (s *ModelPickerSignals[P]) OpenSignal() *ui.Signal[bool] {
	if s == nil {
		return nil
	}
	s.EnsureSignals()
	return s.openSig
}

// IsOpen 返回弹层当前是否处于展开态（非追踪读取，不建立响应式订阅）。
func (s *ModelPickerSignals[P]) IsOpen() bool {
	if s == nil || s.openSig == nil {
		return false
	}
	return s.openSig.Peek()
}

// WatchOpen 响应式订阅并返回弹层当前是否处于展开态。
func (s *ModelPickerSignals[P]) WatchOpen() bool {
	if s == nil {
		return false
	}
	s.EnsureSignals()
	return s.openSig.Get()
}

// SetOpen 切换弹层展开态；仅在值实际变化时写入信号并触发可选 onOpenChanged 回调。
func (s *ModelPickerSignals[P]) SetOpen(open bool) {
	if s == nil {
		return
	}
	s.EnsureSignals()
	if s.openSig.Peek() == open {
		return
	}
	s.openSig.Set(open)
	if s.onOpenChanged != nil {
		s.onOpenChanged()
	}
}

// Query 返回当前检索词（非追踪读取）。
func (s *ModelPickerSignals[P]) Query() string {
	if s == nil || s.querySig == nil {
		return ""
	}
	return s.querySig.Peek()
}

// WatchQuery 响应式订阅并返回当前检索词。
func (s *ModelPickerSignals[P]) WatchQuery() string {
	if s == nil {
		return ""
	}
	s.EnsureSignals()
	return s.querySig.Get()
}

// QuerySignal 惰性初始化并返回检索词信号，供搜索输入框双向绑定。
func (s *ModelPickerSignals[P]) QuerySignal() *ui.Signal[string] {
	if s == nil {
		return nil
	}
	s.EnsureSignals()
	return s.querySig
}

// SetQuery 更新检索词（值未变化时跳过写入）。
func (s *ModelPickerSignals[P]) SetQuery(query string) {
	if s == nil {
		return
	}
	s.EnsureSignals()
	if s.querySig.Peek() != query {
		s.querySig.Set(query)
	}
}

// Pick 返回当前左侧厂商筛选轨选项（非追踪读取，未初始化默认返回 "all"）。
func (s *ModelPickerSignals[P]) Pick() P {
	if s == nil || s.pickSig == nil {
		return P(defaultModelPickerPick)
	}
	return s.pickSig.Peek()
}

// WatchPick 响应式订阅并返回当前左侧厂商筛选轨选项。
func (s *ModelPickerSignals[P]) WatchPick() P {
	if s == nil {
		return P(defaultModelPickerPick)
	}
	s.EnsureSignals()
	return s.pickSig.Get()
}

// SetPick 更新左侧厂商筛选轨选项（空串归一为 "all"）。
func (s *ModelPickerSignals[P]) SetPick(pick P) {
	if s == nil {
		return
	}
	if pick == "" {
		pick = P(defaultModelPickerPick)
	}
	s.EnsureSignals()
	if s.pickSig.Peek() != pick {
		s.pickSig.Set(pick)
	}
}

// Active 返回当前高亮模型行下标（非追踪读取）。
func (s *ModelPickerSignals[P]) Active() int {
	if s == nil || s.activeSig == nil {
		return 0
	}
	return s.activeSig.Peek()
}

// WatchActive 响应式订阅并返回当前高亮模型行下标。
func (s *ModelPickerSignals[P]) WatchActive() int {
	if s == nil {
		return 0
	}
	s.EnsureSignals()
	return s.activeSig.Get()
}

// Keyed 报告当前高亮是否由键盘导航驱动（非追踪读取）。
func (s *ModelPickerSignals[P]) Keyed() bool {
	if s == nil || s.keyedSig == nil {
		return false
	}
	return s.keyedSig.Peek()
}

// WatchKeyed 响应式订阅并报告当前高亮是否由键盘导航驱动。
func (s *ModelPickerSignals[P]) WatchKeyed() bool {
	if s == nil {
		return false
	}
	s.EnsureSignals()
	return s.keyedSig.Get()
}

// SetActive 更新当前高亮项下标与键盘驱动标记。
func (s *ModelPickerSignals[P]) SetActive(active int, keyed bool) {
	if s == nil {
		return
	}
	s.EnsureSignals()
	if s.activeSig.Peek() != active {
		s.activeSig.Set(active)
	}
	if s.keyedSig.Peek() != keyed {
		s.keyedSig.Set(keyed)
	}
}

// IsCollapsed 报告指定供应商分组当前是否处于折叠态（非追踪读取）。
func (s *ModelPickerSignals[P]) IsCollapsed(key string) bool {
	return s != nil && s.collapsed != nil && s.collapsed[key]
}

// WatchCollapsed 响应式订阅并报告指定供应商分组当前是否处于折叠态。
func (s *ModelPickerSignals[P]) WatchCollapsed(key string) bool {
	if s == nil {
		return false
	}
	s.EnsureSignals()
	_ = s.collapseRev.Get()
	return s.IsCollapsed(key)
}

// WatchCollapseRev 响应式订阅供应商分组折叠修订号。
func (s *ModelPickerSignals[P]) WatchCollapseRev() uint64 {
	if s == nil {
		return 0
	}
	s.EnsureSignals()
	return s.collapseRev.Get()
}

// SetCollapsed 更新指定供应商分组的折叠状态并递增折叠修订号。
func (s *ModelPickerSignals[P]) SetCollapsed(key string, collapsed bool) {
	if s == nil {
		return
	}
	s.EnsureSignals()
	if s.collapsed == nil {
		s.collapsed = map[string]bool{}
	}
	if s.collapsed[key] == collapsed {
		return
	}
	s.collapsed[key] = collapsed
	s.collapseRev.Set(s.collapseRev.Peek() + 1)
}

// ResetTransient 原地清空搜索词、厂商筛选、高亮下标与键盘标记（不修改展开态与折叠分组，保持信号指针稳定）。
func (s *ModelPickerSignals[P]) ResetTransient() {
	if s == nil {
		return
	}
	if s.querySig != nil && s.querySig.Peek() != "" {
		s.querySig.Set("")
	}
	def := P(defaultModelPickerPick)
	if s.pickSig != nil && s.pickSig.Peek() != def {
		s.pickSig.Set(def)
	}
	if s.activeSig != nil && s.activeSig.Peek() != 0 {
		s.activeSig.Set(0)
	}
	if s.keyedSig != nil && s.keyedSig.Peek() {
		s.keyedSig.Set(false)
	}
}

// Close 原地关闭弹层、复位滚动位置并重置全部瞬态交互信号（保持底层信号指针稳定，严防结构体值覆写切断订阅）。
func (s *ModelPickerSignals[P]) Close() {
	if s == nil {
		return
	}
	if s.Scroll != nil {
		s.Scroll.ScrollTo(0, 0)
	}
	wasOpen := s.IsOpen()
	if s.openSig != nil && wasOpen {
		s.openSig.Set(false)
	}
	s.ResetTransient()
	if wasOpen && s.onOpenChanged != nil {
		s.onOpenChanged()
	}
}
