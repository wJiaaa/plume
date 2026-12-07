//go:build darwin && !ios

package platform

import (
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

var darwinTestMainCh = make(chan func())

func init() {
	runtime.LockOSThread()
}

func TestMain(m *testing.M) {
	codeCh := make(chan int, 1)
	go func() {
		codeCh <- m.Run()
	}()
	for {
		select {
		case fn := <-darwinTestMainCh:
			fn()
		case code := <-codeCh:
			os.Exit(code)
		}
	}
}

func runOnDarwinMain(fn func()) {
	done := make(chan struct{})
	darwinTestMainCh <- func() {
		defer close(done)
		fn()
	}
	<-done
}

func TestExtractMacScrollWheelMetaFromRealAppKitNSEvent(t *testing.T) {
	if !initMacScrollPhase() {
		t.Skip("AppKit unavailable")
	}
	libCG, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_GLOBAL|purego.RTLD_NOW)
	if err != nil {
		t.Fatalf("dlopen CoreGraphics failed: %v", err)
	}
	libCF, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_GLOBAL|purego.RTLD_NOW)
	if err != nil {
		t.Fatalf("dlopen CoreFoundation failed: %v", err)
	}

	var (
		cgCreateScroll   func(source uintptr, units uint32, wheelCount uint32, wheel1 int32) uintptr
		cgSetIntField    func(event uintptr, field uint32, value int64)
		cgSetDoubleField func(event uintptr, field uint32, value float64)
		cfRelease        func(cf uintptr)
	)
	purego.RegisterLibFunc(&cgCreateScroll, libCG, "CGEventCreateScrollWheelEvent")
	purego.RegisterLibFunc(&cgSetIntField, libCG, "CGEventSetIntegerValueField")
	purego.RegisterLibFunc(&cgSetDoubleField, libCG, "CGEventSetDoubleValueField")
	purego.RegisterLibFunc(&cfRelease, libCF, "CFRelease")

	const (
		kCGScrollEventUnitPixel          uint32 = 0
		kCGScrollEventUnitLine           uint32 = 1
		kCGScrollWheelEventDeltaAxis2    uint32 = 12
		kCGScrollWheelEventFixedPtAxis2  uint32 = 94
		kCGScrollWheelEventPointDeltaAx2 uint32 = 97
		kCGScrollWheelEventScrollPhase   uint32 = 99
		kCGScrollWheelEventMomentumPhase uint32 = 123

		// CoreGraphics CGScrollPhase / CGMomentumScrollPhase 枚举值（AppKit 会将其映射为 NSEventPhase 位掩码）。
		kCGScrollPhaseBegan         int64 = 1
		kCGScrollPhaseChanged       int64 = 2
		kCGScrollPhaseEnded         int64 = 4
		kCGScrollPhaseCancelled     int64 = 8
		kCGScrollPhaseMayBegin      int64 = 128
		kCGMomentumScrollPhaseBegin int64 = 1
		kCGMomentumScrollPhaseCont  int64 = 2
		kCGMomentumScrollPhaseEnd   int64 = 3
	)
	selEventWithCGEvent := objc.RegisterName("eventWithCGEvent:")

	makeNSEvent := func(units uint32, dy, dx int32, phase, mPhase int64) (objc.ID, func()) {
		// Apple arm64 下 CGEventCreateScrollWheelEvent 的 wheel2 属 C 可变参走栈，改用非可变参 SetField 写入 Axis2。
		cg := cgCreateScroll(0, units, 1, dy)
		if cg == 0 {
			t.Fatal("CGEventCreateScrollWheelEvent returned 0")
		}
		if dx != 0 {
			if units == kCGScrollEventUnitPixel {
				cgSetIntField(cg, kCGScrollWheelEventPointDeltaAx2, int64(dx))
				cgSetDoubleField(cg, kCGScrollWheelEventFixedPtAxis2, float64(dx))
			} else {
				cgSetIntField(cg, kCGScrollWheelEventDeltaAxis2, int64(dx))
			}
		}
		cgSetIntField(cg, kCGScrollWheelEventScrollPhase, phase)
		cgSetIntField(cg, kCGScrollWheelEventMomentumPhase, mPhase)
		ev := objc.ID(clsNSEvent).Send(selEventWithCGEvent, cg)
		if ev == 0 {
			cfRelease(cg)
			t.Fatal("NSEvent eventWithCGEvent: returned 0")
		}
		return ev, func() { cfRelease(cg) }
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := macScrollPoolPush()
	defer macScrollPoolPop(pool)

	// 1. 传统机械滚轮（Line 单位，无手势阶段）：Precise=false，DY 放大 40x 并取反。
	evWheel, freeWheel := makeNSEvent(kCGScrollEventUnitLine, -2, 0, 0, 0)
	defer freeWheel()
	metaWheel := extractMacScrollWheelMeta(evWheel)
	if metaWheel.Precise || metaWheel.Phase != ScrollPhaseNone || metaWheel.MomentumPhase != ScrollPhaseNone {
		t.Fatalf("传统滚轮元数据异常：%+v", metaWheel)
	}
	if metaWheel.DY <= 0 {
		t.Fatalf("传统滚轮向下滚动（CG dy=-2）归一化后 DY 应为正值，got=%+v", metaWheel)
	}

	// 2. 平滑滚轮鼠标（Logi Options+ / Mos / LinearMouse：Pixel 单位，但 phase=0, momentumPhase=0）。
	evSmooth, freeSmooth := makeNSEvent(kCGScrollEventUnitPixel, -18, 6, 0, 0)
	defer freeSmooth()
	metaSmooth := extractMacScrollWheelMeta(evSmooth)
	if !metaSmooth.Precise || metaSmooth.Phase != ScrollPhaseNone || metaSmooth.MomentumPhase != ScrollPhaseNone {
		t.Fatalf("平滑滚轮鼠标应识别为 Precise=true 且 Phase=None/MomentumPhase=None，got=%+v", metaSmooth)
	}
	if absFloat32(metaSmooth.DY-18) > 0.5 || absFloat32(metaSmooth.DX+6) > 0.5 {
		t.Fatalf("平滑滚轮鼠标浮点位移 ABI 读取异常：got DX=%.2f DY=%.2f", metaSmooth.DX, metaSmooth.DY)
	}

	// 3. 真触控板完整阶段映射（CGScrollPhase -> NSEventPhase 位掩码）：验证 Began/Changed/Ended/Cancelled/MayBegin。
	evTouch, freeTouch := makeNSEvent(kCGScrollEventUnitPixel, 14, -22, kCGScrollPhaseChanged, 0)
	defer freeTouch()
	metaTouch := extractMacScrollWheelMeta(evTouch)
	if !metaTouch.Precise || metaTouch.Phase != ScrollPhaseChanged || metaTouch.MomentumPhase != ScrollPhaseNone {
		t.Fatalf("触控板 Changed 事件读取异常：%+v", metaTouch)
	}
	if absFloat32(metaTouch.DY+14) > 0.5 || absFloat32(metaTouch.DX-22) > 0.5 {
		t.Fatalf("触控板浮点位移读取异常：got DX=%.2f DY=%.2f", metaTouch.DX, metaTouch.DY)
	}
	for _, tc := range []struct {
		name string
		cg   int64
		want ScrollPhase
	}{
		{"Began", kCGScrollPhaseBegan, ScrollPhaseBegan},
		{"Ended", kCGScrollPhaseEnded, ScrollPhaseEnded},
		{"Cancelled", kCGScrollPhaseCancelled, ScrollPhaseCancelled},
		{"MayBegin", kCGScrollPhaseMayBegin, ScrollPhaseMayBegin},
	} {
		evP, freeP := makeNSEvent(kCGScrollEventUnitPixel, 0, 0, tc.cg, 0)
		gotP := extractMacScrollWheelMeta(evP)
		freeP()
		if gotP.Phase != tc.want {
			t.Fatalf("NSEvent.phase %s 映射不匹配：got=%d want=%d", tc.name, gotP.Phase, tc.want)
		}
	}

	// 4. 真触控板惯性滑行（CGMomentumScrollPhase -> NSEvent.momentumPhase）：验证 Begin/Continue/End。
	for _, tc := range []struct {
		name string
		cg   int64
		want ScrollPhase
	}{
		{"MomentumBegin", kCGMomentumScrollPhaseBegin, ScrollPhaseBegan},
		{"MomentumContinue", kCGMomentumScrollPhaseCont, ScrollPhaseChanged},
		{"MomentumEnd", kCGMomentumScrollPhaseEnd, ScrollPhaseEnded},
	} {
		evMom, freeMom := makeNSEvent(kCGScrollEventUnitPixel, -9, 0, 0, tc.cg)
		metaMom := extractMacScrollWheelMeta(evMom)
		freeMom()
		if !metaMom.Precise || metaMom.Phase != ScrollPhaseNone || metaMom.MomentumPhase != tc.want {
			t.Fatalf("触控板惯性 %s 读取异常：got=%+v wantMomentum=%d", tc.name, metaMom, tc.want)
		}
	}
}

func TestInstallMacScrollPhaseMonitorReceivesLiveAppKitSendEvent(t *testing.T) {
	if !initMacScrollPhase() {
		t.Skip("AppKit unavailable")
	}
	libCG, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_GLOBAL|purego.RTLD_NOW)
	if err != nil {
		t.Fatalf("dlopen CoreGraphics failed: %v", err)
	}
	libCF, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_GLOBAL|purego.RTLD_NOW)
	if err != nil {
		t.Fatalf("dlopen CoreFoundation failed: %v", err)
	}
	var (
		cgCreateScroll   func(source uintptr, units uint32, wheelCount uint32, wheel1 int32) uintptr
		cgSetIntField    func(event uintptr, field uint32, value int64)
		cgSetDoubleField func(event uintptr, field uint32, value float64)
		cfRelease        func(cf uintptr)
	)
	purego.RegisterLibFunc(&cgCreateScroll, libCG, "CGEventCreateScrollWheelEvent")
	purego.RegisterLibFunc(&cgSetIntField, libCG, "CGEventSetIntegerValueField")
	purego.RegisterLibFunc(&cgSetDoubleField, libCG, "CGEventSetDoubleValueField")
	purego.RegisterLibFunc(&cfRelease, libCF, "CFRelease")

	const (
		kCGScrollEventUnitPixel          uint32 = 0
		kCGScrollWheelEventFixedPtAxis2  uint32 = 94
		kCGScrollWheelEventPointDeltaAx2 uint32 = 97
		kCGScrollWheelEventScrollPhase   uint32 = 99
		kCGScrollPhaseChanged            int64  = 2
	)
	selSharedApp := objc.RegisterName("sharedApplication")
	selSendEvent := objc.RegisterName("sendEvent:")
	selEventWithCGEvent := objc.RegisterName("eventWithCGEvent:")

	runOnDarwinMain(func() {
		pool := macScrollPoolPush()
		defer macScrollPoolPop(pool)

		clsNSApp := objc.GetClass("NSApplication")
		if clsNSApp == 0 {
			t.Fatal("NSApplication class unavailable")
		}
		nsApp := objc.ID(clsNSApp).Send(selSharedApp)
		if nsApp == 0 {
			t.Fatal("NSApplication sharedApplication returned 0")
		}

		cleanup := InstallMacScrollPhaseMonitor()
		defer cleanup()

		macScrollMonitorMu.Lock()
		monID := macScrollMonitorID
		macScrollMonitorMu.Unlock()
		if monID == 0 {
			t.Fatal("InstallMacScrollPhaseMonitor 未在 macOS 主线程成功注册 NSEvent local monitor")
		}

		// 1. 真实通过 [NSApp sendEvent:] 派发平滑滚轮鼠标事件（Precise=true, Phase=0）。
		cgMouse := cgCreateScroll(0, kCGScrollEventUnitPixel, 1, -24)
		evMouse := objc.ID(clsNSEvent).Send(selEventWithCGEvent, cgMouse)
		nsApp.Send(selSendEvent, uintptr(evMouse))
		cfRelease(cgMouse)

		gotMouse, ok := LookupMacScrollWheelMeta(time.Now(), 0, 24, true, false)
		if !ok {
			t.Fatal("AppKit local monitor 未捕获到 [NSApp sendEvent:] 派发的平滑鼠标滚轮事件")
		}
		if gotMouse.Phase != ScrollPhaseNone || gotMouse.RealTouchGesture {
			t.Fatalf("真实 AppKit 平滑鼠标事件不得识别为触控板手势：%+v", gotMouse)
		}

		// 2. 真实通过 [NSApp sendEvent:] 派发触控板横向滑动事件（Precise=true, Phase=Changed, DX=16）。
		cgPad := cgCreateScroll(0, kCGScrollEventUnitPixel, 1, 0)
		cgSetIntField(cgPad, kCGScrollWheelEventPointDeltaAx2, -16)
		cgSetDoubleField(cgPad, kCGScrollWheelEventFixedPtAxis2, -16)
		cgSetIntField(cgPad, kCGScrollWheelEventScrollPhase, kCGScrollPhaseChanged)
		evPad := objc.ID(clsNSEvent).Send(selEventWithCGEvent, cgPad)
		nsApp.Send(selSendEvent, uintptr(evPad))
		cfRelease(cgPad)

		gotPad, ok := LookupMacScrollWheelMeta(time.Now(), 16, 0, true, false)
		if !ok {
			t.Fatal("AppKit local monitor 未捕获到 [NSApp sendEvent:] 派发的触控板横滑事件")
		}
		if gotPad.Phase != ScrollPhaseChanged || !gotPad.RealTouchGesture {
			t.Fatalf("真实 AppKit 触控板事件应识别为 Phase=Changed 且 RealTouchGesture=true：%+v", gotPad)
		}
	})
}
