// dialog_backdrop.go 提供常驻模态窗的开关动效生命周期绑定、遮罩重绘唤醒与非阻塞模态门控原语。
// 注意：Metal 模糊通道会将模糊半径截断为整数像素 int32(radius)，毛玻璃遮罩过渡必须保持恒定模糊半径
// 配合 DrawFrostedSurfaceOpacity 的连续整层 Opacity(cur) 淡入淡出，严禁随进度缩放模糊半径造成离散跳档。
package theme

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// BindDialogMotion 将常驻模态浮层的持久化 DialogMotionTrack 绑定到当前作用域，
// 每次开关边沿实时读取 reduced，并在主题重挂载时延续原轨迹进度避免已开弹窗闪隐；
// 定时器仅做非破坏性 Status 查询，首帧绘制锚定起点后自动顺延，绝不提前腰斩 animating。
func BindDialogMotion(track *DialogMotionTrack, open, reduced func() bool) (mounted ui.Reader[bool], animating ui.Reader[bool]) {
	if track == nil {
		track = &DialogMotionTrack{}
	}
	c := ui.Current()
	readReduced := func() bool { return reduced != nil && reduced() }
	initOpen := ui.Untrack(open)
	prog, moving, rem := track.Sync(c.Now(), initOpen, ui.Untrack(readReduced))
	initMounted := initOpen || moving || prog > dialogEffectEpsilon
	mountedSig := ui.NewSignal(initMounted)
	animatingSig := ui.NewSignal(initMounted && (moving || prog < 1-dialogEffectEpsilon))
	curOpen := initOpen
	var cancel func()
	stopTimer := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	ui.OnCleanup(stopTimer)
	var scheduleTimer func(d time.Duration)
	scheduleTimer = func(d time.Duration) {
		stopTimer()
		if d <= 0 {
			d = 16 * time.Millisecond
		}
		cancel = c.After(d, func() {
			cancel = nil
			now := c.Now()
			pNow, stillMoving, nextRem, pending := track.Status(now)
			if pending {
				if track.pendingAge(now) < track.maxPendingDefer() {
					scheduleTimer(32 * time.Millisecond)
					return
				}
				pNow, stillMoving, nextRem = track.Sample(now)
			}
			if stillMoving {
				scheduleTimer(nextRem)
				return
			}
			animatingSig.Set(curOpen && pNow < 1-dialogEffectEpsilon)
			if !curOpen && pNow <= dialogEffectEpsilon {
				mountedSig.Set(false)
			}
		})
	}
	if moving {
		scheduleTimer(rem)
	}
	ui.Watch(open, func(nextOpen, _ bool) {
		curOpen = nextOpen
		stopTimer()
		pNow, isMoving, nextRem := track.Sync(c.Now(), nextOpen, ui.Untrack(readReduced))
		if !nextOpen && !isMoving && pNow <= dialogEffectEpsilon {
			mountedSig.Set(false)
			animatingSig.Set(false)
			return
		}
		mountedSig.Set(true)
		animatingSig.Set(isMoving || pNow < 1-dialogEffectEpsilon)
		if isMoving {
			scheduleTimer(nextRem)
		}
	})
	return mountedSig, animatingSig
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
