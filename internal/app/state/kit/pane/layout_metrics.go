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

// EnsureApprovalFloatH 返回输入框上方浮动交互卡实时渲染高度的响应式信号（用于平滑抬高对话流底部留白）。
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

// IsApprovalExiting 以响应式方式报告当前窗格审批卡是否正处于受控退场窗口。
func (p *ChatPane) IsApprovalExiting() bool {
	if p == nil {
		return false
	}
	return p.EnsureApprovalExiting().Get()
}

// EnsureApprovalExpandFloor 返回浮动审批/提问卡从折叠态重新展开时的同帧同步预测高度底线信号，
// 消除卡片展开首帧先长高、colSize 滞后 1 帧回写导致的对话流短暂压盖。
func (p *ChatPane) EnsureApprovalExpandFloor() *ui.Signal[float32] {
	if p == nil {
		return nil
	}
	if p.ApprovalExpandFloorSig == nil {
		p.ApprovalExpandFloorSig = ui.NewSignal(float32(0))
	}
	return p.ApprovalExpandFloorSig
}

// SetApprovalExpandFloor 更新浮动审批/提问卡展开期同帧高度底线（0 表示未处于展开预推期）。
func (p *ChatPane) SetApprovalExpandFloor(h float32) {
	if p != nil {
		setMeasuredDim(p.EnsureApprovalExpandFloor(), h, true)
	}
}
