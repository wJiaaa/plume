// dialog_backdrop.go 提供常驻模态窗遮罩的模糊半径同步、退场/折返重绘唤醒与非阻塞模态门控原语。
package theme

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// DialogBackdropBlur 按弹窗开关进度 [0, 1] 同步缩放毛玻璃模糊半径，
// 让退场尾帧的模糊度与不透明度一致柔和收敛，避免低透明残雾在末帧卸载时产生锐度突跳。
func DialogBackdropBlur(maxBlur, progress float32) float32 {
	if maxBlur <= 0 || progress <= dialogEffectEpsilon {
		return 0
	}
	if progress >= 1-dialogEffectEpsilon {
		return maxBlur
	}
	return maxBlur * progress
}

// BindDialogBackdropRepaint 监听常驻模态遮罩的开关与动画态变化，
// 在进入退场、半途折返或动画落定时唤醒 backdrop.Repaint()，稳态与减弱动效期间零空转。
func BindDialogBackdropRepaint(backdrop ui.Element, open func() bool, animating ui.Reader[bool]) {
	if !backdrop.Valid() || (open == nil && animating == nil) {
		return
	}
	type watchState struct{ open, animating bool }
	ui.Watch(func() watchState {
		var st watchState
		if open != nil {
			st.open = open()
		}
		if animating != nil {
			st.animating = animating.Get()
		}
		return st
	}, func(_, _ watchState) {
		if backdrop.Valid() {
			backdrop.Repaint()
		}
	})
}

// BindDialogModalGate 托管常驻模态 Overlay 的模态锁：
// 打开期保持 layerModal 拦截底层交互，进入退场（leaving=true）瞬间释放 layerModal 让底层界面立即可点；
// 仅在键盘触发关闭时借零尺寸焦点锚点保留卸载后的焦点归还，避免指针点击关闭污染 focusVisible。
func BindDialogModalGate(leaving func() bool, surfaces ...ui.Element) {
	c := ui.Current()
	ui.Box().Style(s.Position(s.Absolute), s.Width(0), s.Height(0)).
		Hidden(leaving).PassThrough(true).IgnoreInput(true).AccessHidden(true).Modal()
	anchor := ui.Box().Style(s.Position(s.Absolute), s.Width(0), s.Height(0)).
		Hidden(func() bool { return !leaving() }).PassThrough(true).AccessHidden(true).Focusable().FocusRing(false)
	pointerClose := false
	for _, el := range surfaces {
		if !el.Valid() {
			continue
		}
		el.ObserveInput(func(ev ui.InputEvent) {
			switch ev.Kind {
			case ui.InputPointerDown:
				pointerClose = true
			case ui.InputKeyDown:
				pointerClose = false
			}
		})
	}
	ui.Watch(leaving, func(isLeaving, prev bool) {
		if !isLeaving {
			pointerClose = false
			return
		}
		if !prev && !pointerClose {
			c.Post(func() {
				if anchor.Valid() && ui.Untrack(leaving) {
					anchor.Focus()
				}
			})
		}
	})
}
