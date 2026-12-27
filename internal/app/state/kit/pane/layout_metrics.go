// layout_metrics.go 维护 ChatPane 主对话列宽、底部输入框占高与浮动审批卡实时渲染高度的响应式信号。
package pane

import "github.com/egoist/mygo/ui"

func setMeasuredDim(sig *ui.Signal[float32], v float32, allowZero bool) {
	if sig == nil {
		return
	}
	if v <= 0 {
		if !allowZero {
			return
		}
		v = 0
	}
	cur := sig.Peek()
	if (v == 0 && cur != 0) || cur-v > 0.5 || v-cur > 0.5 {
		sig.Set(v)
	}
}

// EnsureMainColWidth 返回主对话列的响应式宽度信号（供消息流与输入框共用的单一列宽事实源）。
func (p *ChatPane) EnsureMainColWidth() *ui.Signal[float32] {
	if p == nil {
		return nil
	}
	if p.MainColWidthSig == nil {
		initW := p.StageW
		if initW <= 0 {
			initW = p.PaneRect.W
		}
		p.MainColWidthSig = ui.NewSignal(initW)
	}
	return p.MainColWidthSig
}

// SetMainColWidth 更新主对话列实时宽度（阈值 0.5px 防抖，仅在 Watch 回调中调用）。
func (p *ChatPane) SetMainColWidth(w float32) {
	if p != nil {
		setMeasuredDim(p.EnsureMainColWidth(), w, false)
	}
}

// MainColWidthReader 返回响应式主对话列宽读取器，未测量首帧时自动回退 fallback。
func (p *ChatPane) MainColWidthReader(fallback func() float32) func() float32 {
	sig := p.EnsureMainColWidth()
	return func() float32 {
		if sig != nil {
			if w := sig.Get(); w > 0 {
				return w
			}
		}
		if fallback != nil {
			if w := fallback(); w > 0 {
				return w
			}
		}
		if p != nil && p.StageW > 0 {
			return p.StageW
		}
		return 0
	}
}

// EnsureComposerDockH 返回底部输入区总高度的响应式信号（供审批浮动覆盖层精准锚定在输入区正上方）。
func (p *ChatPane) EnsureComposerDockH() *ui.Signal[float32] {
	if p == nil {
		return nil
	}
	if p.ComposerDockHSig == nil {
		p.ComposerDockHSig = ui.NewSignal(float32(0))
	}
	return p.ComposerDockHSig
}

// SetComposerDockH 更新底部输入区实时高度（忽略未测量零值，阈值 0.5px 防抖）。
func (p *ChatPane) SetComposerDockH(h float32) {
	if p != nil {
		setMeasuredDim(p.EnsureComposerDockH(), h, false)
	}
}

// EnsureComposerCardH 返回纯输入卡片本身（不含 aboveBox 内联审批/问答卡）的实时高度信号，
// 供嵌入式子会话（!WatchFloatingApprovalHost()）计算审批/问答卡滚动上限时斩断「卡片高度 ↔ ComposerDockH」自反馈环。
func (p *ChatPane) EnsureComposerCardH() *ui.Signal[float32] {
	if p == nil {
		return nil
	}
	if p.ComposerCardHSig == nil {
		p.ComposerCardHSig = ui.NewSignal(float32(0))
	}
	return p.ComposerCardHSig
}

// SetComposerCardH 更新纯输入卡片实时高度（忽略未测量零值，阈值 0.5px 防抖）。
func (p *ChatPane) SetComposerCardH(h float32) {
	if p != nil {
		setMeasuredDim(p.EnsureComposerCardH(), h, false)
	}
}

// EnsureApprovalFloatH 返回输入框上方浮动交互卡实时渲染高度的响应式信号（用于退场冻结槽高与跟随判断）。
func (p *ChatPane) EnsureApprovalFloatH() *ui.Signal[float32] {
	if p == nil {
		return nil
	}
	if p.ApprovalFloatHSig == nil {
		p.ApprovalFloatHSig = ui.NewSignal(float32(0))
	}
	return p.ApprovalFloatHSig
}

// SetApprovalFloatH 更新浮动交互卡实时高度（允许关闭时归零，阈值 0.5px 防抖）。
func (p *ChatPane) SetApprovalFloatH(h float32) {
	if p != nil {
		setMeasuredDim(p.EnsureApprovalFloatH(), h, true)
	}
}

// ApprovalHostState 描述窗格审批浮卡与消息流内联请求卡的当前宿主归属模式，由 ChatPane 舞台态派生驱动。
type ApprovalHostState struct {
	Floating bool
	Inline   bool
}

// EnsureApprovalHost 返回窗格审批/内联请求宿主归属的响应式信号（唯一真源，惰性初始化为零值）。
func (p *ChatPane) EnsureApprovalHost() *ui.Signal[ApprovalHostState] {
	if p == nil {
		return nil
	}
	if p.ApprovalHostSig == nil {
		p.ApprovalHostSig = ui.NewSignal(ApprovalHostState{})
	}
	return p.ApprovalHostSig
}

// PeekApprovalHost 无订阅只读获取当前窗格审批/内联请求宿主归属，供非响应式回调与测试断言使用。
func (p *ChatPane) PeekApprovalHost() ApprovalHostState {
	if p == nil || p.ApprovalHostSig == nil {
		return ApprovalHostState{}
	}
	return p.ApprovalHostSig.Peek()
}

// InitApprovalHost 在窗格主容器首次挂载时同步落盘审批宿主初值并分配新信号，避免重挂载路径触发 OwnedWrites。
func (p *ChatPane) InitApprovalHost(floating, inline bool) {
	if p == nil {
		return
	}
	p.ApprovalHostSig = ui.NewSignal(ApprovalHostState{
		Floating: floating,
		Inline:   inline,
	})
}

// SetApprovalHost 在舞台模式切换的 Watch 回调中原子更新审批宿主归属信号。
func (p *ChatPane) SetApprovalHost(floating, inline bool) {
	if p == nil {
		return
	}
	sig := p.EnsureApprovalHost()
	next := ApprovalHostState{Floating: floating, Inline: inline}
	if sig.Peek() != next {
		sig.Set(next)
	}
}

// ResetApprovalHost 在窗格主容器卸载清理期释放旧审批宿主信号引用。
func (p *ChatPane) ResetApprovalHost() {
	if p == nil {
		return
	}
	p.ApprovalHostSig = nil
}

// WatchFloatingApprovalHost 响应式读取当前窗格是否由对话舞台独立悬浮槽承接审批横幅。
func (p *ChatPane) WatchFloatingApprovalHost() bool {
	if p == nil {
		return false
	}
	return p.EnsureApprovalHost().Get().Floating
}

// WatchInlineRequestHost 响应式读取当前窗格是否由消息流底端内联槽承接本会话待处理请求卡。
func (p *ChatPane) WatchInlineRequestHost() bool {
	if p == nil {
		return false
	}
	return p.EnsureApprovalHost().Get().Inline
}

// EnsureApprovalExiting 返回浮动审批/问答卡是否正处于受控退场窗口的响应式信号，
// 供浮动宿主冻结 Bottom 基准值，并供内联待办/Agent Plan 卡片延迟承接防同帧抢位叠印。
func (p *ChatPane) EnsureApprovalExiting() *ui.Signal[bool] {
	if p == nil {
		return nil
	}
	if p.ApprovalExitingSig == nil {
		p.ApprovalExitingSig = ui.NewSignal(false)
	}
	return p.ApprovalExitingSig
}

// SetApprovalExiting 更新当前窗格审批卡受控退场状态（仅在状态变化时写入）。
func (p *ChatPane) SetApprovalExiting(exiting bool) {
	if p == nil {
		return
	}
	sig := p.EnsureApprovalExiting()
	if sig.Peek() != exiting {
		sig.Set(exiting)
	}
}

// EnsureStageW 返回窗格实时总宽度（未扣除右侧停靠栏）的响应式信号，供首帧同步对齐舞台宽度。
func (p *ChatPane) EnsureStageW() *ui.Signal[float32] {
	if p == nil {
		return nil
	}
	if p.StageWSig == nil {
		initW := p.StageW
		if initW <= 0 {
			initW = p.PaneRect.W
		}
		p.StageWSig = ui.NewSignal(initW)
	}
	return p.StageWSig
}

// PanelHandoverState 描述主窗口右侧面板的终态舞台宽与实时滑行占用几何，
// 供对话窗格与右侧停靠栏协同完成严格单调、零双栏碰撞的开关交接。
type PanelHandoverState struct {
	TargetStageW  float32
	CurPanelW     float32
	TargetPanelW  float32
	PanelProgress float32
	PanelOpen     bool
	Active        bool
}

// EnsurePanelHandover 返回右侧面板交接几何信号（零值默认未接管，供分屏/弹出窗自然回退）。
func (p *ChatPane) EnsurePanelHandover() *ui.Signal[PanelHandoverState] {
	if p == nil {
		return nil
	}
	if p.PanelHandoverSig == nil {
		p.PanelHandoverSig = ui.NewSignal(PanelHandoverState{})
	}
	return p.PanelHandoverSig
}

// SetPanelHandover 原子更新右侧面板终态目标与滑行占用快照（0.5px / 0.001 精度防抖）。
func (p *ChatPane) SetPanelHandover(next PanelHandoverState) {
	if p == nil {
		return
	}
	sig := p.EnsurePanelHandover()
	cur := sig.Peek()
	if cur.Active == next.Active &&
		cur.PanelOpen == next.PanelOpen &&
		absDiff32(cur.TargetStageW, next.TargetStageW) <= 0.5 &&
		absDiff32(cur.CurPanelW, next.CurPanelW) <= 0.5 &&
		absDiff32(cur.TargetPanelW, next.TargetPanelW) <= 0.5 &&
		absDiff32(cur.PanelProgress, next.PanelProgress) <= 0.001 {
		return
	}
	sig.Set(next)
}

func absDiff32(a, b float32) float32 {
	if a > b {
		return a - b
	}
	return b - a
}

// WatchStageW 响应式读取窗格实时总宽度（未扣除右侧停靠栏），供欢迎页与下游布局订阅宽度变化。
func (p *ChatPane) WatchStageW() float32 {
	if p == nil {
		return 0
	}
	w := p.EnsureStageW().Get()
	if p.StageW > 0 {
		return p.StageW
	}
	return w
}

// SetStageW 同步更新窗格总宽度与响应式信号（阈值 0.5px 防抖）。
func (p *ChatPane) SetStageW(w float32) {
	if p == nil || w <= 0 {
		return
	}
	p.StageW = w
	setMeasuredDim(p.EnsureStageW(), w, false)
}

// EnsureStageH 返回窗格实时总高度的响应式信号，精准驱动消息流高度布局。
func (p *ChatPane) EnsureStageH() *ui.Signal[float32] {
	if p == nil {
		return nil
	}
	if p.StageHSig == nil {
		initH := p.StageH
		if initH <= 0 {
			initH = p.PaneRect.H
		}
		p.StageHSig = ui.NewSignal(initH)
	}
	return p.StageHSig
}

// SetStageH 同步更新窗格总高度与响应式信号（阈值 0.5px 防抖）。
func (p *ChatPane) SetStageH(h float32) {
	if p == nil || h <= 0 {
		return
	}
	p.StageH = h
	setMeasuredDim(p.EnsureStageH(), h, false)
}

// EnsureEffDockH 返回当前窗格底部输入区占高平滑结果（effDockH）的响应式观测信号。
func (p *ChatPane) EnsureEffDockH() *ui.Signal[float32] {
	if p == nil {
		return nil
	}
	if p.EffDockHSig == nil {
		p.EffDockHSig = ui.NewSignal(float32(0))
	}
	return p.EffDockHSig
}

// SetEffDockH 记录当前窗格底部输入区占高平滑值（允许归零，阈值 0.5px 防抖）。
func (p *ChatPane) SetEffDockH(h float32) {
	if p != nil {
		setMeasuredDim(p.EnsureEffDockH(), h, true)
	}
}

// EnsureSessionEpoch 返回窗格会话切换世代信号，用于驱动跨会话底部占高与停靠动画首帧瞬切。
func (p *ChatPane) EnsureSessionEpoch() *ui.Signal[uint64] {
	if p == nil {
		return nil
	}
	if p.SessionEpochSig == nil {
		p.SessionEpochSig = ui.NewSignal(uint64(0))
	}
	return p.SessionEpochSig
}

// EnsureDockSnapDone 返回会话切换后首帧底部输入区测量完成信号，供底栏平滑高度机结束瞬切窗口。
func (p *ChatPane) EnsureDockSnapDone() *ui.Signal[uint64] {
	if p == nil {
		return nil
	}
	if p.DockSnapDoneSig == nil {
		p.DockSnapDoneSig = ui.NewSignal(uint64(0))
	}
	return p.DockSnapDoneSig
}

// CompleteDockSnap 在切会话首帧 DrawOver 后由 c.Post 调用，落地最新 dockH 并关闭瞬切窗口。
func (p *ChatPane) CompleteDockSnap(h float32) {
	if p == nil {
		return
	}
	if h > 0 {
		p.SetComposerDockH(h)
	}
	sig := p.EnsureDockSnapDone()
	sig.Set(sig.Peek() + 1)
}

// BumpSessionEpoch 递增窗格跨会话测量世代，并立即清零旧会话的审批退场态。
func (p *ChatPane) BumpSessionEpoch() {
	if p == nil {
		return
	}
	p.SetApprovalExiting(false)
	p.DockSnapPending = true
	sig := p.EnsureSessionEpoch()
	sig.Set(sig.Peek() + 1)
}

// PlanCardState 维护单个 ChatPane 独占的右侧/底部计划卡互斥停靠与挂载存活态，
// 避免双分屏共享窗口级 WindowScope.EnvCard 时一侧计划卡误抑制另一侧计划卡。
type PlanCardState struct {
	rightPlanDockedSig *ui.Signal[bool]
	rightPlanDockedFn  func() bool
	rightPlanDockGen   uint64
	composerPlanAlive  *ui.Signal[bool]
	rightPlanAlive     *ui.Signal[bool]
}

// RightPlanDockedSignal 返回当前窗格右侧独立栏是否承接计划卡的原子响应式信号。
func (s *PlanCardState) RightPlanDockedSignal() *ui.Signal[bool] {
	if s == nil {
		return nil
	}
	if s.rightPlanDockedSig == nil {
		s.rightPlanDockedSig = ui.NewSignal(false)
	}
	return s.rightPlanDockedSig
}

// InitRightPlanDocked 在窗格视图首次挂载期静默对齐停靠初值，避免构建体同步写既有信号触发 OwnedWrites。
func (s *PlanCardState) InitRightPlanDocked(v bool) {
	if s == nil {
		return
	}
	if s.rightPlanDockedSig == nil {
		s.rightPlanDockedSig = ui.NewSignal(v)
	}
}

// BindRightPlanDocked 将窗格自身 planDockedShownMemo 绑定为实时停靠真源，并返回用于卸载校验的代际号。
func (s *PlanCardState) BindRightPlanDocked(fn func() bool) uint64 {
	if s == nil {
		return 0
	}
	s.rightPlanDockGen++
	s.rightPlanDockedFn = fn
	return s.rightPlanDockGen
}

// UnbindRightPlanDocked 在窗格卸载期按代际号安全解绑停靠真源，防止旧实例晚卸载覆写新挂载窗格。
func (s *PlanCardState) UnbindRightPlanDocked(gen uint64) {
	if s == nil || s.rightPlanDockGen != gen {
		return
	}
	s.rightPlanDockedFn = nil
	s.SetRightPlanDocked(false)
}

// IsRightPlanDocked 纯只读响应式读取当前窗格右侧独立栏是否正在承接执行态计划卡（零写回副作用）。
func (s *PlanCardState) IsRightPlanDocked() bool {
	if s == nil {
		return false
	}
	if s.rightPlanDockedFn != nil {
		return s.rightPlanDockedFn()
	}
	return readPlanBoolSig(&s.rightPlanDockedSig)
}

// PeekRightPlanDocked 非追踪只读读取当前窗格右侧独立栏是否正在承接执行态计划卡。
func (s *PlanCardState) PeekRightPlanDocked() bool {
	if s == nil {
		return false
	}
	if s.rightPlanDockedFn != nil {
		return ui.Untrack(s.rightPlanDockedFn)
	}
	if s.rightPlanDockedSig == nil {
		return false
	}
	return s.rightPlanDockedSig.Peek()
}

// SetRightPlanDocked 当帧立即推送当前窗格右侧计划卡停靠信号。
func (s *PlanCardState) SetRightPlanDocked(v bool) {
	if s != nil {
		setPlanBoolSig(&s.rightPlanDockedSig, v)
	}
}

func readPlanBoolSig(sig **ui.Signal[bool]) bool {
	if *sig == nil {
		*sig = ui.NewSignal(false)
	}
	return (*sig).Get()
}

func setPlanBoolSig(sig **ui.Signal[bool], v bool) {
	if *sig == nil {
		if !v {
			return
		}
		*sig = ui.NewSignal(true)
		return
	}
	if (*sig).Peek() != v {
		(*sig).Set(v)
	}
}

// IsComposerPlanAlive 响应式报告当前窗格底部输入框上方计划卡是否处于挂载或平滑退场中。
func (s *PlanCardState) IsComposerPlanAlive() bool {
	if s == nil {
		return false
	}
	return readPlanBoolSig(&s.composerPlanAlive)
}

// PeekComposerPlanAlive 非追踪读取当前窗格底部计划卡实时挂载/退场态。
func (s *PlanCardState) PeekComposerPlanAlive() bool {
	if s == nil || s.composerPlanAlive == nil {
		return false
	}
	return s.composerPlanAlive.Peek()
}

// SetComposerPlanAlive 更新当前窗格底部计划卡实时挂载/退场态。
func (s *PlanCardState) SetComposerPlanAlive(alive bool) {
	if s != nil {
		setPlanBoolSig(&s.composerPlanAlive, alive)
	}
}

// IsRightPlanAlive 响应式报告当前窗格右侧停靠栏计划卡是否处于挂载或淡出中。
func (s *PlanCardState) IsRightPlanAlive() bool {
	if s == nil {
		return false
	}
	return readPlanBoolSig(&s.rightPlanAlive)
}

// PeekRightPlanAlive 非追踪读取当前窗格右侧计划卡实时挂载/淡出态。
func (s *PlanCardState) PeekRightPlanAlive() bool {
	if s == nil || s.rightPlanAlive == nil {
		return false
	}
	return s.rightPlanAlive.Peek()
}

// SetRightPlanAlive 更新当前窗格右侧计划卡实时挂载/淡出态。
func (s *PlanCardState) SetRightPlanAlive(alive bool) {
	if s != nil {
		setPlanBoolSig(&s.rightPlanAlive, alive)
	}
}
