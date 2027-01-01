// welcome_fox_watch.go 负责监听会影响狐狸的状态变化：显隐、外观、帽子、鼠标和打字。
package composer

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/mascot/pixelfox"
	"plume/internal/ui/tokens/theme"
)

// watchChange 监听 read 的变化，忽略建立监听时的第一次回调。
func watchChange[T comparable](read func() T, on func(cur, prev T)) {
	first := true
	ui.Watch(read, func(cur, prev T) {
		if first {
			first = false
			return
		}
		on(cur, prev)
	})
}

// watchVisibility 监听活动窗格、上方内容让位、窄屏宽距阻挡、3D 开场抑制与设置开关变化，任意解除都能从停钟态自动唤醒。
func (f *homeFox) watchVisibility() {
	watchChange(func() [5]bool {
		return [5]bool{f.active.Get(), f.aboveBlocked.Get(), f.narrow.Get(), f.introHidden.Get(), f.enabled.Get()}
	}, func(cur, prev [5]bool) {
		introToggled, prefToggled := cur[3] != prev[3], cur[4] != prev[4]
		if prefToggled && cur[4] {
			// 设置重新开启时直接稳坐原位，不重放 3D 开场。
			f.ctrl.ResetToRestSeat()
		}
		if !ui.Untrack(f.readRed) && !introToggled && !prefToggled {
			f.syncHitbox(false)
			f.startLoop()
			return
		}
		f.setAlpha(f.targetAlpha())
		f.repaint()
		recordWelcomeFoxTrace(f.ctrl, f.alpha)
		if f.alpha == 0 {
			f.stopAll()
		} else if !f.paused() {
			f.lastTick = f.c.Now()
			f.resume()
		}
	})
}

// watchAppearance 监听明暗主题、屏幕缩放、减弱动态效果、侧栏悬停卡与是否露在窗口里的热切换。
func (f *homeFox) watchAppearance() {
	theme.RepaintOn(f.el, f.pal)
	if f.scaleSrc != nil {
		watchChange(f.scaleSrc.Get, func(cur, _ float32) {
			if cur > 0 {
				f.scale = float64(cur)
			}
			if f.el.Valid() {
				f.syncLayout(f.el.Bounds(), float64(cur), false)
				f.el.Repaint()
			}
		})
	}
	watchChange(func() [2]bool { return [2]bool{f.reduced.Get(), f.hoverCard.Get() || !f.inView.Get()} }, func(cur, _ [2]bool) {
		reduced, covered := cur[0], cur[1]
		f.ctrl.SetReducedMotion(reduced)
		if !reduced {
			cancelFoxTimer(&f.cancelRestore)
		}
		if reduced || covered {
			f.stopLoop()
			if reduced {
				f.setAlpha(f.targetAlpha())
				f.repaint()
				recordWelcomeFoxTrace(f.ctrl, f.alpha)
			}
			return
		}
		// 被盖住期间显隐可能已经变过，露出来时要接着淡入或淡出，否则会一直停在旧样子。
		if !f.paused() && (!f.suppressed() || f.alpha > 0.001) {
			f.lastTick = f.c.Now()
			f.resume()
		}
	})
}

// watchWindowState 监听宿主窗口隐藏与失焦态：隐藏时立即停帧并取消兜底定时，失焦超时后进入休眠态，
// 避免窗口后台空转阻断 MyGo 触发空闲与遮挡显存回收。
func (f *homeFox) watchWindowState() {
	ui.Watch(func() [2]bool {
		return [2]bool{f.hidden.Get(), f.focused.Get()}
	}, func(cur, _ [2]bool) {
		f.syncWindowState(cur[0], cur[1])
	})
}

func (f *homeFox) syncWindowState(hidden, focused bool) {
	cancelFoxTimer(&f.cancelInactive)
	if hidden {
		f.resting = false
		f.stopLoop()
		return
	}
	if !focused {
		if !f.resting {
			f.armInactivePause()
		}
	} else {
		f.resting = false
	}
	if f.mounted && !f.paused() && !f.frameLoop.Running() && f.cancelWake == nil && (!f.suppressed() || f.alpha > 0.001) {
		f.lastTick = f.c.Now()
		f.resume()
	}
}

func (f *homeFox) armInactivePause() {
	cancelFoxTimer(&f.cancelInactive)
	f.cancelInactive = f.c.After(welcomeFoxInactivePause, func() {
		f.cancelInactive = nil
		if f.focused.Peek() || f.hidden.Peek() {
			return
		}
		f.resting = true
		f.stopLoop()
	})
}

// wakeFromInteraction 在窗口失焦休眠期间收到真实交互时解除休眠并重新计时，不唤醒已隐藏窗口。
func (f *homeFox) wakeFromInteraction() {
	if !f.resting {
		return
	}
	f.resting = false
	if !f.focused.Peek() && !f.hidden.Peek() {
		f.armInactivePause()
	}
}

// watchHat 给狐狸换上或摘下插件指定的小帽；首次启动开场期间不戴，等它在首页坐稳再从头顶落下来。
func (f *homeFox) watchHat() {
	if f.a.host.MascotHat == nil {
		return
	}
	hat := ui.NewMemo(func() *pixelfox.Hat {
		ps := f.a.app.PluginsSignals()
		_, _ = ps.WatchLightSlots(), ps.WatchCatalog()
		if f.a.app.PluginSurfaces != nil {
			_ = f.a.app.PluginSurfaces.Rev()
		}
		if f.introHidden.Get() {
			return nil
		}
		return f.a.host.MascotHat()
	})
	f.ctrl.WearHat(ui.Untrack(hat.Get))
	watchChange(hat.Get, func(cur, _ *pixelfox.Hat) {
		f.ctrl.WearHat(cur)
		f.repaint()
		if !f.suppressed() && !f.paused() {
			f.lastTick = f.c.Now()
			f.resume()
		}
	})
}

// watchPointer 监听本窗口指针移动以驱动眼睛先动、头慢半拍跟随（减弱动态效果下仅静态换姿，零连续帧），返回注销函数。
func (f *homeFox) watchPointer() func() {
	if f.win == nil {
		return func() {}
	}
	return f.win.RegisterPointerMoveObserver(func(x, y float32) {
		if f.suppressed() || f.hidden.Peek() {
			return
		}
		f.wakeFromInteraction()
		f.ctrl.SetMouse(float64(x), float64(y))
		if f.reduced.Peek() {
			f.showNow()
			return
		}
		recordWelcomeFoxTrace(f.ctrl, f.alpha)
		f.startLoop()
	})
}

// watchTyping 监听输入框打字与输入法预编辑变化，低头看向光标附近（减弱动态效果下静态换姿并在停打后归位）。
func (f *homeFox) watchTyping() {
	pc, anchors := f.pc, f.anchors
	if pc.cp.Child.ComposerDisabled {
		return
	}
	watchChange(func() [2]string {
		return [2]string{anchors.input.Get(), pc.draft.ComposerField.WatchPreedit()}
	}, func(cur, prev [2]string) {
		if cur == prev || f.suppressed() || f.hidden.Peek() {
			return
		}
		if cur[0] == "" && cur[1] == "" {
			f.ctrl.SetTyping(false, 0)
			if f.reduced.Peek() {
				cancelFoxTimer(&f.cancelRestore)
				f.showNow()
			}
			return
		}
		if !anchors.focused.Peek() && (pc.inputEl == nil || !pc.inputEl.Valid() || !pc.inputEl.Focused()) {
			return
		}
		f.wakeFromInteraction()
		f.ctrl.SetTyping(true, resolveTypingCaretWidth(pc, f.card))
		if f.reduced.Peek() {
			f.showNow()
			f.restoreReducedLater(welcomeFoxReducedTypingIdleDur)
			return
		}
		recordWelcomeFoxTrace(f.ctrl, f.alpha)
		f.startLoop()
	})
}
