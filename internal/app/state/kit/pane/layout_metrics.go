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
