// native_scroll_driver.go 将纯物理状态机桥接到 MyGo 1.0 Retained Mode 生命周期：
// 按需启动 ui.OnFrame 弹簧循环与 c.After 抬手超时，通过 ui.Watch 感知外部程序化滚动中断，并在卸载时自动清理。
package layout

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// onMountScrollPhysicsHook 仅用于包内回归测试观察挂载后的物理驱动器，生产环境恒为 nil。
var onMountScrollPhysicsHook func(key string, drv *scrollPhysicsDriver)

func verticalScrollAxis(sc ui.Element, st *ui.ScrollState) scrollAxis {
	return scrollAxis{
		pos:       func() float32 { return ui.Untrack(st.Y) },
		maxPos:    func() float32 { return ui.Untrack(st.MaxY) },
		scrolling: func() bool { return ui.Untrack(st.Scrolling) },
		setPos: func(v float32) {
			curX := ui.Untrack(st.X)
			if sc.Valid() {
				sc.ScrollTo(curX, v)
			}
			st.ScrollTo(curX, v)
		},
	}
}

func horizontalScrollAxis(sc ui.Element, st *ui.ScrollState) scrollAxis {
	return scrollAxis{
		pos:       func() float32 { return ui.Untrack(st.X) },
		maxPos:    func() float32 { return ui.Untrack(st.MaxX) },
		scrolling: func() bool { return ui.Untrack(st.Scrolling) },
		setPos: func(v float32) {
			curY := ui.Untrack(st.Y)
			if sc.Valid() {
				sc.ScrollTo(v, curY)
			}
			st.ScrollTo(v, curY)
		},
	}
}

type scrollPhysicsDriver struct {
	c          *ui.Context
	ph         *nativeScrollPhysics
	overSig    *ui.Signal[float32]
	axis       scrollAxis
	reduced    bool
	horizontal bool
	loop       *ui.FrameLoop
	cancelIdle func()
	disposed   bool
}

func mountScrollPhysics(key string, sc ui.Element, st *ui.ScrollState, horizontal, reduced bool) *scrollPhysicsDriver {
	axis := verticalScrollAxis(sc, st)
	if horizontal {
		axis = horizontalScrollAxis(sc, st)
	}
	ph := &nativeScrollPhysics{
		lastY:    axis.pos(),
		hasLastY: true,
	}
	drv := &scrollPhysicsDriver{
		c:          ui.Current(),
		ph:         ph,
		overSig:    ui.NewSignal(float32(0)),
		axis:       axis,
		reduced:    reduced,
		horizontal: horizontal,
	}
	drv.loop = ui.OnFrame(func(f ui.Frame) bool {
		return drv.step(f.Now)
	})
	drv.loop.Stop()
	ui.OnCleanup(drv.dispose)

	// 监听外部滚动（滚轮滑行、ScrollTo、拖拽滚动块）：若偏移变化超过 1px 或启动动画则中止残余回弹并同步 lastY。
	type axisSample struct {
		pos       float32
		maxPos    float32
		scrolling bool
	}
	ui.Watch(func() axisSample {
		if horizontal {
			return axisSample{pos: st.X(), maxPos: st.MaxX(), scrolling: st.Scrolling()}
		}
		return axisSample{pos: st.Y(), maxPos: st.MaxY(), scrolling: st.Scrolling()}
	}, func(cur, _ axisSample) {
		drv.syncFromState(cur.pos, cur.maxPos, cur.scrolling)
	})

	if onMountScrollPhysicsHook != nil {
		onMountScrollPhysicsHook(key, drv)
	}
	return drv
}

func (d *scrollPhysicsDriver) syncFromState(pos, maxPos float32, scrolling bool) {
	if d.disposed {
		return
	}
	if d.reduced {
		d.ph.lastY, d.ph.hasLastY = pos, true
		return
	}
	if !d.ph.hasLastY {
		d.ph.lastY, d.ph.hasLastY = pos, true
		return
	}
	moved := abs32(pos-d.ph.lastY) > 1
	if scrolling || moved {
		d.ph.stopBounce()
		d.clearIdleTimer()
		d.stopLoop()
		d.overSig.Set(0)
		if scrolling || (pos > 1 && pos < maxPos-1) {
			d.ph.momentumBouncedDir = 0
		}
	}
	d.ph.lastY = pos
}

// afterScroll 在 OnScroll 消费事件后同步视觉越界位移，按需拉起弹簧帧循环或抬手超时计时器。
func (d *scrollPhysicsDriver) afterScroll(now time.Time) {
	if d.disposed {
		return
	}
	if d.reduced {
		d.cancel()
		return
	}
	d.overSig.Set(quantizeOverscroll(d.ph.overVisual))
	if d.ph.bouncing {
		d.clearIdleTimer()
		d.startLoop()
		return
	}
	if abs32(d.ph.overVisual) > 0 || abs32(d.ph.overRaw) > 0 {
		idle := now.Sub(d.ph.lastTouchAt)
		wait := touchReleaseIdleWindow - idle
		if wait <= 0 {
			if d.step(now) {
				d.startLoop()
			}
			return
		}
		d.scheduleIdle(wait)
		return
	}
	d.clearIdleTimer()
	d.stopLoop()
}

func (d *scrollPhysicsDriver) step(now time.Time) bool {
	if d.disposed {
		return false
	}
	// 帧首 OnFrame 早于帧末 ScrollState.sync 运行，不能用尚未刷新的陈旧 ScrollState 偏移误杀刚启动的回弹；
	// 外部滚动位移与 ScrollTo 动画由 ui.Watch -> syncFromState 在 sync 后权威同步，此处沿用 d.ph.lastY 推进弹簧。
	over, animating, idleWait := d.ph.stepAxisPhysics(now, d.ph.lastY, d.axis.maxPos(), d.axis.scrolling(), d.reduced)
	d.overSig.Set(over)
	if idleWait > 0 {
		d.scheduleIdle(idleWait)
	} else {
		d.clearIdleTimer()
	}
	return animating
}

func (d *scrollPhysicsDriver) startLoop() {
	if d.disposed || d.loop == nil {
		return
	}
	d.loop.Start()
}

func (d *scrollPhysicsDriver) stopLoop() {
	if d.loop != nil {
		d.loop.Stop()
	}
}

func (d *scrollPhysicsDriver) scheduleIdle(wait time.Duration) {
	if d.disposed || wait <= 0 {
		return
	}
	d.clearIdleTimer()
	d.cancelIdle = d.c.After(wait, func() {
		d.cancelIdle = nil
		if d.disposed {
			return
		}
		if d.step(d.c.Now()) {
			d.startLoop()
		}
	})
}

func (d *scrollPhysicsDriver) clearIdleTimer() {
	if d.cancelIdle != nil {
		d.cancelIdle()
		d.cancelIdle = nil
	}
}

func (d *scrollPhysicsDriver) cancel() {
	d.ph.cancelBounce()
	d.clearIdleTimer()
	d.stopLoop()
	d.overSig.Set(0)
}

func (d *scrollPhysicsDriver) dispose() {
	d.disposed = true
	d.clearIdleTimer()
	d.stopLoop()
}
