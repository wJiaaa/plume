//go:build darwin && !ios

// overlay_darwin.go 基于 purego/objc 经原生 NSWindow 句柄将 macOS 截屏覆盖窗与钉图窗调整为真正无边框的 NSPanel：
// 移除 MyGo 默认附加的 styleTitled（避免 AppKit 强加系统圆角并在上屏时被 constrainFrameRect:toScreen:
// 下推至菜单栏下方）、关闭系统默认的 orderFront/orderOut 缩放弹入动画，同时将截屏覆盖窗提权至
// NSScreenSaverWindowLevel 并保留 firstResponder。
package screencap

import (
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

const (
	nsWindowStyleMaskNonactivatingPanel uintptr = 1 << 7
	nsWindowAnimationBehaviorNone       uintptr = 2
	nsFloatingWindowLevel               int64   = 3
	nsScreenSaverWindowLevel            int64   = 1000

	nsCollectionCanJoinAllSpaces    uintptr = 1 << 0
	nsCollectionTransient           uintptr = 1 << 3
	nsCollectionStationary          uintptr = 1 << 4
	nsCollectionIgnoresCycle        uintptr = 1 << 6
	nsCollectionFullScreenAuxiliary uintptr = 1 << 8
)

var (
	macOverlayOnce sync.Once
	macOverlayOK   bool

	macOverlayPoolPush func() uintptr
	macOverlayPoolPop  func(uintptr)

	clsNSThread objc.Class

	selIsMainThread          objc.SEL
	selTitle                 objc.SEL
	selSetTitle              objc.SEL
	selCopy                  objc.SEL
	selRelease               objc.SEL
	selFirstResponder        objc.SEL
	selMakeFirstResponder    objc.SEL
	selSetStyleMask          objc.SEL
	selSetLevel              objc.SEL
	selSetHasShadow          objc.SEL
	selSetOpaque             objc.SEL
	selSetMovable            objc.SEL
	selSetHidesOnDeactivate  objc.SEL
	selSetCollectionBehavior objc.SEL
	selSetAnimationBehavior  objc.SEL
	selInvalidateShadow      objc.SEL
)

func initMacOverlay() bool {
	macOverlayOnce.Do(func() {
		_, err1 := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		_, err2 := purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		libObjC, err3 := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		if err1 != nil || err2 != nil || err3 != nil {
			return
		}
		purego.RegisterLibFunc(&macOverlayPoolPush, libObjC, "objc_autoreleasePoolPush")
		purego.RegisterLibFunc(&macOverlayPoolPop, libObjC, "objc_autoreleasePoolPop")

		clsNSThread = objc.GetClass("NSThread")
		if clsNSThread == 0 {
			return
		}

		selIsMainThread = objc.RegisterName("isMainThread")
		selTitle = objc.RegisterName("title")
		selSetTitle = objc.RegisterName("setTitle:")
		selCopy = objc.RegisterName("copy")
		selRelease = objc.RegisterName("release")
		selFirstResponder = objc.RegisterName("firstResponder")
		selMakeFirstResponder = objc.RegisterName("makeFirstResponder:")
		selSetStyleMask = objc.RegisterName("setStyleMask:")
		selSetLevel = objc.RegisterName("setLevel:")
		selSetHasShadow = objc.RegisterName("setHasShadow:")
		selSetOpaque = objc.RegisterName("setOpaque:")
		selSetMovable = objc.RegisterName("setMovable:")
		selSetHidesOnDeactivate = objc.RegisterName("setHidesOnDeactivate:")
		selSetCollectionBehavior = objc.RegisterName("setCollectionBehavior:")
		selSetAnimationBehavior = objc.RegisterName("setAnimationBehavior:")
		selInvalidateShadow = objc.RegisterName("invalidateShadow")

		macOverlayOK = true
	})
	return macOverlayOK
}

// ElevateScreenOverlay 通过 MyGo Window.NativeHandle 返回的 NSWindow* 句柄，将 macOS 截屏覆盖窗
// 切换为无边框非激活面板并提权至 NSScreenSaverWindowLevel，以 1:1 覆盖含刘海菜单栏与全屏空间在内的整块屏幕。
// 必须在主线程调用；若句柄为空或非主线程则返回 false。
func ElevateScreenOverlay(nativeHandle uintptr) bool {
	return configureMacPanelWindow(nativeHandle, macPanelSpec{
		level:     nsScreenSaverWindowLevel,
		hasShadow: false,
		movable:   false,
		behavior:  nsCollectionCanJoinAllSpaces | nsCollectionTransient | nsCollectionStationary | nsCollectionIgnoresCycle | nsCollectionFullScreenAuxiliary,
	})
}

// ConfigurePinWindow 通过 MyGo Window.NativeHandle 返回的 NSWindow* 句柄，将 macOS 钉图小窗
// 切换为无边框非激活面板：去除系统标题栏圆角、保持浮动置顶与阴影，并不侵入其他应用全屏空间。
// 必须在主线程调用；若句柄为空或非主线程则返回 false。
func ConfigurePinWindow(nativeHandle uintptr) bool {
	return configureMacPanelWindow(nativeHandle, macPanelSpec{
		level:     nsFloatingWindowLevel,
		hasShadow: true,
		movable:   true,
		behavior:  nsCollectionCanJoinAllSpaces | nsCollectionTransient | nsCollectionIgnoresCycle,
	})
}

type macPanelSpec struct {
	level     int64
	hasShadow bool
	movable   bool
	behavior  uintptr
}

func configureMacPanelWindow(nativeHandle uintptr, spec macPanelSpec) bool {
	if nativeHandle == 0 || !initMacOverlay() {
		return false
	}
	if !objc.Send[bool](objc.ID(clsNSThread), selIsMainThread) {
		return false
	}
	pool := macOverlayPoolPush()
	defer macOverlayPoolPop(pool)

	win := objc.ID(nativeHandle)
	// setStyleMask: 移除 styleTitled 后 AppKit 会重置 firstResponder 并可能清空标题，
	// 先在原生侧拷贝保留 NSString 标题与 firstResponder 再恢复，避免经 Go 往返转码并保住窗口过滤与快捷键焦点。
	prevFR := win.Send(selFirstResponder)
	var prevTitle objc.ID
	if title := win.Send(selTitle); title != 0 {
		prevTitle = title.Send(selCopy)
	}
	win.Send(selSetStyleMask, nsWindowStyleMaskNonactivatingPanel)
	if prevTitle != 0 {
		win.Send(selSetTitle, prevTitle)
		prevTitle.Send(selRelease)
	}
	win.Send(selSetLevel, uintptr(spec.level))
	win.Send(selSetHasShadow, boolToUintptr(spec.hasShadow))
	win.Send(selSetOpaque, uintptr(0))
	win.Send(selSetMovable, boolToUintptr(spec.movable))
	win.Send(selSetHidesOnDeactivate, uintptr(0))
	win.Send(selSetCollectionBehavior, spec.behavior)
	// 因为全屏定格底图与原位钉图需与真桌面 1:1 瞬时重合，所以禁用 AppKit 对 NSPanel 默认施加的缩放弹入/退出动画。
	win.Send(selSetAnimationBehavior, nsWindowAnimationBehaviorNone)
	if prevFR != 0 {
		win.Send(selMakeFirstResponder, prevFR)
	}
	if spec.hasShadow {
		win.Send(selInvalidateShadow)
	}
	return true
}

func boolToUintptr(v bool) uintptr {
	if v {
		return 1
	}
	return 0
}
