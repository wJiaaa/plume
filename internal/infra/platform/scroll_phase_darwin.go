//go:build darwin && !ios

// scroll_phase_darwin.go 基于 purego/objc 在 macOS 主线程安装只读 NSEventMaskScrollWheel 本地监听器，
// 零拦截读取每笔滚轮事件的真实 phase / momentumPhase / hasPreciseScrollingDeltas，
// 以对齐 AppKit NSScrollView 原生判定标准（仅触控板手势回弹，鼠标含平滑滚轮零回弹）。
package platform

import (
	"log"
	"runtime"
	"sync"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

const (
	// nsEventMaskScrollWheel 对应 AppKit NSEventMaskScrollWheel (1ULL << NSEventTypeScrollWheel(22))。
	nsEventMaskScrollWheel uintptr = 1 << 22
	// macDiscreteWheelScale 与 MyGo internal/darwin/surface.go:846 离散滚轮缩放一致（每行 40 DIP）。
	macDiscreteWheelScale = 40.0
)

var (
	macScrollOnce sync.Once
	macScrollOK   bool

	macScrollPoolPush func() uintptr
	macScrollPoolPop  func(uintptr)
	macScrollMsgFloat func(obj objc.ID, sel objc.SEL) float64

	clsNSEvent            objc.Class
	clsScrollNSThread     objc.Class
	selScrollIsMainThread objc.SEL
	selAddLocalMonitor    objc.SEL
	selRemoveMonitor      objc.SEL
	selHasPreciseDeltas   objc.SEL
	selEventPhase         objc.SEL
	selMomentumPhase      objc.SEL
	selScrollingDeltaX    objc.SEL
	selScrollingDeltaY    objc.SEL
	selScrollRetain       objc.SEL
	selScrollRelease      objc.SEL

	macScrollMonitorMu sync.Mutex
	macScrollMonitorID objc.ID
	macScrollBlock     objc.Block
)

func initMacScrollPhase() bool {
	macScrollOnce.Do(func() {
		if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_GLOBAL|purego.RTLD_NOW); err != nil {
			log.Printf("scroll phase: load AppKit failed: %v", err)
			return
		}
		if _, err := purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_GLOBAL|purego.RTLD_NOW); err != nil {
			log.Printf("scroll phase: load Foundation failed: %v", err)
			return
		}
		libObjC, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		if err != nil {
			log.Printf("scroll phase: load libobjc failed: %v", err)
			return
		}
		msgSendAddr, err := purego.Dlsym(libObjC, "objc_msgSend")
		if err != nil || msgSendAddr == 0 {
			log.Printf("scroll phase: resolve objc_msgSend failed: %v", err)
			return
		}
		purego.RegisterLibFunc(&macScrollPoolPush, libObjC, "objc_autoreleasePoolPush")
		purego.RegisterLibFunc(&macScrollPoolPop, libObjC, "objc_autoreleasePoolPop")
		purego.RegisterFunc(&macScrollMsgFloat, msgSendAddr)

		clsNSEvent = objc.GetClass("NSEvent")
		clsScrollNSThread = objc.GetClass("NSThread")
		if clsNSEvent == 0 || clsScrollNSThread == 0 {
			log.Printf("scroll phase: NSEvent or NSThread class unavailable")
			return
		}

		selScrollIsMainThread = objc.RegisterName("isMainThread")
		selAddLocalMonitor = objc.RegisterName("addLocalMonitorForEventsMatchingMask:handler:")
		selRemoveMonitor = objc.RegisterName("removeMonitor:")
		selHasPreciseDeltas = objc.RegisterName("hasPreciseScrollingDeltas")
		selEventPhase = objc.RegisterName("phase")
		selMomentumPhase = objc.RegisterName("momentumPhase")
		selScrollingDeltaX = objc.RegisterName("scrollingDeltaX")
		selScrollingDeltaY = objc.RegisterName("scrollingDeltaY")
		selScrollRetain = objc.RegisterName("retain")
		selScrollRelease = objc.RegisterName("release")

		macScrollOK = true
	})
	return macScrollOK
}

// extractMacScrollWheelMeta 从原生 macOS NSEvent 中提取手势阶段与归一化位移。
func extractMacScrollWheelMeta(ev objc.ID) ScrollWheelMeta {
	if ev == 0 || !initMacScrollPhase() {
		return ScrollWheelMeta{}
	}
	precise := byte(ev.Send(selHasPreciseDeltas)) != 0
	phase := ScrollPhase(ev.Send(selEventPhase))
	momentumPhase := ScrollPhase(ev.Send(selMomentumPhase))
	dx := macScrollMsgFloat(ev, selScrollingDeltaX)
	dy := macScrollMsgFloat(ev, selScrollingDeltaY)
	if !precise {
		dx *= macDiscreteWheelScale
		dy *= macDiscreteWheelScale
	}
	return ScrollWheelMeta{
		At:            time.Now(),
		DX:            float32(-dx),
		DY:            float32(-dy),
		Precise:       precise,
		Phase:         phase,
		MomentumPhase: momentumPhase,
		FromMonitor:   true,
	}
}

func recordMacScrollEvent(ev objc.ID) {
	if ev == 0 {
		return
	}
	globalScrollMeta.record(extractMacScrollWheelMeta(ev))
}

// InstallMacScrollPhaseMonitor 在 macOS 主线程幂等安装只读滚轮事件监听器，返回清理回调。
// 该监听器在 AppKit 派发 NSView.scrollWheel: 之前同步记录事件元数据并原样透传事件，零拦截。
func InstallMacScrollPhaseMonitor() func() {
	if !initMacScrollPhase() {
		return func() {}
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := macScrollPoolPush()
	defer macScrollPoolPop(pool)

	if byte(objc.ID(clsScrollNSThread).Send(selScrollIsMainThread)) == 0 {
		return func() {}
	}

	macScrollMonitorMu.Lock()
	if macScrollMonitorID != 0 {
		macScrollMonitorMu.Unlock()
		return removeMacScrollPhaseMonitor
	}
	blk := objc.NewBlock(func(_ objc.Block, ev objc.ID) objc.ID {
		recordMacScrollEvent(ev)
		return ev
	})
	mon := objc.ID(clsNSEvent).Send(selAddLocalMonitor, nsEventMaskScrollWheel, uintptr(blk))
	if mon == 0 {
		macScrollMonitorMu.Unlock()
		return func() {}
	}
	mon = mon.Send(selScrollRetain)
	macScrollBlock = blk
	macScrollMonitorID = mon
	macScrollMonitorMu.Unlock()
	return removeMacScrollPhaseMonitor
}

func removeMacScrollPhaseMonitor() {
	if !initMacScrollPhase() {
		return
	}
	macScrollMonitorMu.Lock()
	mon := macScrollMonitorID
	macScrollMonitorID = 0
	macScrollBlock = 0
	macScrollMonitorMu.Unlock()

	globalScrollMeta.reset()
	if mon == 0 {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := macScrollPoolPush()
	defer macScrollPoolPop(pool)

	objc.ID(clsNSEvent).Send(selRemoveMonitor, uintptr(mon))
	mon.Send(selScrollRelease)
}
