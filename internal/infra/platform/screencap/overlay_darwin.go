//go:build darwin && !ios

// overlay_darwin.go 基于 purego/objc 将 macOS 截屏覆盖窗与钉图窗调整为真正无边框的 NSPanel：
// 移除 MyGo 默认附加的 styleTitled（避免 AppKit 强加系统圆角并在上屏时被 constrainFrameRect:toScreen:
// 下推至菜单栏下方）、关闭系统默认的 orderFront/orderOut 缩放弹入动画，同时将截屏覆盖窗提权至
// NSScreenSaverWindowLevel 并保留 firstResponder。
package screencap

import (
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

const (
	nsWindowStyleMaskNonactivatingPanel uintptr = 1 << 7
	nsWindowAnimationBehaviorNone       uintptr = 2
	nsFloatingWindowLevel               int64   = 3
	nsScreenSaverWindowLevel            int64   = 1000
	nsUTF8StringEncoding                uintptr = 4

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
	symNSApp           uintptr

	clsNSThread objc.Class
	clsNSString objc.Class

	selIsMainThread                objc.SEL
	selWindows                     objc.SEL
	selCount                       objc.SEL
	selObjectAtIndex               objc.SEL
	selTitle                       objc.SEL
	selSetTitle                    objc.SEL
	selFirstResponder              objc.SEL
	selMakeFirstResponder          objc.SEL
	selSetStyleMask                objc.SEL
	selSetLevel                    objc.SEL
	selSetHasShadow                objc.SEL
	selSetOpaque                   objc.SEL
	selSetMovable                  objc.SEL
	selSetHidesOnDeactivate        objc.SEL
	selSetCollectionBehavior       objc.SEL
	selSetAnimationBehavior        objc.SEL
	selInvalidateShadow            objc.SEL
	selLengthOfBytesUsingEncoding  objc.SEL
	selGetCStringMaxLengthEncoding objc.SEL
	selAlloc                       objc.SEL
	selInitWithBytesLengthEncoding objc.SEL
	selRelease                     objc.SEL
)

func initMacOverlay() bool {
	macOverlayOnce.Do(func() {
		libAppKit, err1 := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		_, err2 := purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		libObjC, err3 := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		if err1 != nil || err2 != nil || err3 != nil {
			return
		}
		nsAppAddr, err := purego.Dlsym(libAppKit, "NSApp")
		if err != nil || nsAppAddr == 0 {
			return
		}
		symNSApp = nsAppAddr
		purego.RegisterLibFunc(&macOverlayPoolPush, libObjC, "objc_autoreleasePoolPush")
		purego.RegisterLibFunc(&macOverlayPoolPop, libObjC, "objc_autoreleasePoolPop")

		clsNSThread = objc.GetClass("NSThread")
		clsNSString = objc.GetClass("NSString")
		if clsNSThread == 0 || clsNSString == 0 {
			return
		}

		selIsMainThread = objc.RegisterName("isMainThread")
		selWindows = objc.RegisterName("windows")
		selCount = objc.RegisterName("count")
		selObjectAtIndex = objc.RegisterName("objectAtIndex:")
		selTitle = objc.RegisterName("title")
		selSetTitle = objc.RegisterName("setTitle:")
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
		selLengthOfBytesUsingEncoding = objc.RegisterName("lengthOfBytesUsingEncoding:")
		selGetCStringMaxLengthEncoding = objc.RegisterName("getCString:maxLength:encoding:")
		selAlloc = objc.RegisterName("alloc")
		selInitWithBytesLengthEncoding = objc.RegisterName("initWithBytes:length:encoding:")
		selRelease = objc.RegisterName("release")

		macOverlayOK = true
	})
	return macOverlayOK
}

// ElevateScreenOverlay 将指定标题的 macOS 截屏覆盖窗切换为无边框非激活面板并提权至
// NSScreenSaverWindowLevel，使其可 1:1 覆盖含刘海菜单栏与全屏空间在内的整块屏幕。
// 必须在主线程调用；若 NSApp 尚未初始化（如无头单测）或未找到目标窗口则返回 false。
func ElevateScreenOverlay(title string) bool {
	return configureMacPanelWindow(title, macPanelSpec{
		level:     nsScreenSaverWindowLevel,
		hasShadow: false,
		movable:   false,
		behavior:  nsCollectionCanJoinAllSpaces | nsCollectionTransient | nsCollectionStationary | nsCollectionIgnoresCycle | nsCollectionFullScreenAuxiliary,
	})
}

// ConfigurePinWindow 将指定标题的 macOS 钉图小窗切换为无边框非激活面板：
// 去除系统标题栏圆角、保持浮动置顶与阴影，并不侵入其他应用全屏空间。
func ConfigurePinWindow(title string) bool {
	return configureMacPanelWindow(title, macPanelSpec{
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

func configureMacPanelWindow(title string, spec macPanelSpec) bool {
	if title == "" || !initMacOverlay() {
		return false
	}
	if !objc.Send[bool](objc.ID(clsNSThread), selIsMainThread) {
		return false
	}
	app := currentNSApp()
	if app == 0 {
		return false
	}
	pool := macOverlayPoolPush()
	defer macOverlayPoolPop(pool)

	win := findNSWindowByTitle(app, title)
	if win == 0 {
		return false
	}
	// setStyleMask: 移除 styleTitled 后 AppKit 会重置 firstResponder 并可能清空标题，
	// 须先记录再恢复，否则覆盖窗内的键盘快捷键（Esc / ⌘C / Enter 等）将丢失焦点。
	prevFR := win.Send(selFirstResponder)
	win.Send(selSetStyleMask, nsWindowStyleMaskNonactivatingPanel)
	if nsTitle := newRetainedOverlayNSString(title); nsTitle != 0 {
		win.Send(selSetTitle, nsTitle)
		nsTitle.Send(selRelease)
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

func currentNSApp() objc.ID {
	p := symNSApp
	if p == 0 {
		return 0
	}
	return objc.ID(**(**uintptr)(unsafe.Pointer(&p)))
}

func findNSWindowByTitle(app objc.ID, title string) objc.ID {
	wins := app.Send(selWindows)
	if wins == 0 {
		return 0
	}
	count := objc.Send[uintptr](wins, selCount)
	// 逆序扫描以优先命中最新创建的窗口（如多张同名钉图窗）。
	for i := count; i > 0; i-- {
		w := wins.Send(selObjectAtIndex, i-1)
		if w == 0 {
			continue
		}
		if goOverlayNSString(w.Send(selTitle)) == title {
			return w
		}
	}
	return 0
}

func goOverlayNSString(nsStr objc.ID) string {
	if nsStr == 0 {
		return ""
	}
	n := objc.Send[uintptr](nsStr, selLengthOfBytesUsingEncoding, nsUTF8StringEncoding)
	if n == 0 {
		return ""
	}
	buf := make([]byte, n+1)
	ok := objc.Send[bool](nsStr, selGetCStringMaxLengthEncoding, unsafe.Pointer(&buf[0]), uintptr(len(buf)), nsUTF8StringEncoding)
	if !ok {
		return ""
	}
	return string(buf[:n])
}

func newRetainedOverlayNSString(s string) objc.ID {
	if clsNSString == 0 {
		return 0
	}
	var ptr uintptr
	if len(s) > 0 {
		ptr = uintptr(unsafe.Pointer(unsafe.StringData(s)))
	}
	str := objc.ID(clsNSString).Send(selAlloc).Send(
		selInitWithBytesLengthEncoding,
		ptr,
		uintptr(len(s)),
		nsUTF8StringEncoding,
	)
	runtime.KeepAlive(s)
	return str
}

func boolToUintptr(v bool) uintptr {
	if v {
		return 1
	}
	return 0
}
