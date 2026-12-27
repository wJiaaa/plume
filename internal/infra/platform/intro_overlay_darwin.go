//go:build darwin && !ios

// intro_overlay_darwin.go 基于 purego/objc（零 cgo）将 macOS 开场透明浮层设为真正无边框的透明穿透窗口，
// 并在显示前显式重设完整目标屏幕区域，避免台前调度对带标题栏样式窗口施加左侧避让与圆角裁切。
package platform

import (
	"runtime"
	"structs"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

const (
	introNSWindowStyleMaskBorderless         uintptr = 0
	introNSWindowStyleMaskNonactivatingPanel uintptr = 1 << 7
	introNSWindowAnimationBehaviorNone       uintptr = 2
	introNSCollectionCanJoinAllSpaces        uintptr = 1 << 0
	introNSCollectionTransient               uintptr = 1 << 3
	introNSCollectionIgnoresCycle            uintptr = 1 << 6
	introNSCollectionFullScreenAuxiliary     uintptr = 1 << 8
)

type introNSPoint struct {
	_ structs.HostLayout
	X float64
	Y float64
}

type introNSSize struct {
	_      structs.HostLayout
	Width  float64
	Height float64
}

type introNSRect struct {
	_      structs.HostLayout
	Origin introNSPoint
	Size   introNSSize
}

var (
	macIntroOverlayOnce sync.Once
	macIntroOverlayOK   bool

	macIntroPoolPush      func() uintptr
	macIntroPoolPop       func(uintptr)
	macIntroMsgRect       func(obj objc.ID, sel objc.SEL) introNSRect
	macIntroConvertRect   func(obj objc.ID, sel objc.SEL, r introNSRect, toView objc.ID) introNSRect
	macIntroSetFrame      func(obj objc.ID, sel objc.SEL, r introNSRect, display bool)
	macIntroSetOrigin     func(obj objc.ID, sel objc.SEL, pt introNSPoint)
	macIntroConstrainRect func(obj objc.ID, sel objc.SEL, r introNSRect, scr objc.ID) introNSRect

	introClsNSThread objc.Class
	introClsNSPanel  objc.Class
	introClsNSColor  objc.Class
	introClsNSScreen objc.Class

	introSelIsMainThread         objc.SEL
	introSelIsKindOfClass        objc.SEL
	introSelSetStyleMask         objc.SEL
	introSelSetOpaque            objc.SEL
	introSelClearColor           objc.SEL
	introSelSetBackgroundColor   objc.SEL
	introSelSetHasShadow         objc.SEL
	introSelSetIgnoresMouse      objc.SEL
	introSelSetHidesOnDeactivate objc.SEL
	introSelSetCollection        objc.SEL
	introSelSetAnimationBehavior objc.SEL
	introSelScreens              objc.SEL
	introSelMainScreen           objc.SEL
	introSelScreen               objc.SEL
	introSelCount                objc.SEL
	introSelObjectAtIndex        objc.SEL
	introSelFrame                objc.SEL
	introSelBounds               objc.SEL
	introSelConvertRectToView    objc.SEL
	introSelStandardWindowButton objc.SEL
	introSelSetFrameDisplay      objc.SEL
	introSelSetFrameOrigin       objc.SEL
	introSelConstrainFrameRect   objc.SEL
)

func initMacIntroOverlay() bool {
	macIntroOverlayOnce.Do(func() {
		if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_GLOBAL|purego.RTLD_NOW); err != nil {
			return
		}
		if _, err := purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_GLOBAL|purego.RTLD_NOW); err != nil {
			return
		}
		libObjC, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		if err != nil {
			return
		}
		msgSendAddr, err := purego.Dlsym(libObjC, "objc_msgSend")
		if err != nil {
			return
		}
		stretAddr := msgSendAddr
		if runtime.GOARCH == "amd64" {
			// amd64 ABI 下返回超过 16 字节的 NSRect 必须走 objc_msgSend_stret。
			stretAddr, err = purego.Dlsym(libObjC, "objc_msgSend_stret")
			if err != nil {
				return
			}
		}
		purego.RegisterLibFunc(&macIntroPoolPush, libObjC, "objc_autoreleasePoolPush")
		purego.RegisterLibFunc(&macIntroPoolPop, libObjC, "objc_autoreleasePoolPop")
		purego.RegisterFunc(&macIntroMsgRect, stretAddr)
		purego.RegisterFunc(&macIntroConvertRect, stretAddr)
		purego.RegisterFunc(&macIntroSetFrame, msgSendAddr)
		purego.RegisterFunc(&macIntroSetOrigin, msgSendAddr)
		purego.RegisterFunc(&macIntroConstrainRect, stretAddr)

		introClsNSThread = objc.GetClass("NSThread")
		introClsNSPanel = objc.GetClass("NSPanel")
		introClsNSColor = objc.GetClass("NSColor")
		introClsNSScreen = objc.GetClass("NSScreen")
		if introClsNSThread == 0 || introClsNSColor == 0 || introClsNSScreen == 0 {
			return
		}

		introSelIsMainThread = objc.RegisterName("isMainThread")
		introSelIsKindOfClass = objc.RegisterName("isKindOfClass:")
		introSelSetStyleMask = objc.RegisterName("setStyleMask:")
		introSelSetOpaque = objc.RegisterName("setOpaque:")
		introSelClearColor = objc.RegisterName("clearColor")
		introSelSetBackgroundColor = objc.RegisterName("setBackgroundColor:")
		introSelSetHasShadow = objc.RegisterName("setHasShadow:")
		introSelSetIgnoresMouse = objc.RegisterName("setIgnoresMouseEvents:")
		introSelSetHidesOnDeactivate = objc.RegisterName("setHidesOnDeactivate:")
		introSelSetCollection = objc.RegisterName("setCollectionBehavior:")
		introSelSetAnimationBehavior = objc.RegisterName("setAnimationBehavior:")
		introSelScreens = objc.RegisterName("screens")
		introSelMainScreen = objc.RegisterName("mainScreen")
		introSelScreen = objc.RegisterName("screen")
		introSelCount = objc.RegisterName("count")
		introSelObjectAtIndex = objc.RegisterName("objectAtIndex:")
		introSelFrame = objc.RegisterName("frame")
		introSelBounds = objc.RegisterName("bounds")
		introSelConvertRectToView = objc.RegisterName("convertRect:toView:")
		introSelStandardWindowButton = objc.RegisterName("standardWindowButton:")
		introSelSetFrameDisplay = objc.RegisterName("setFrame:display:")
		introSelSetFrameOrigin = objc.RegisterName("setFrameOrigin:")
		introSelConstrainFrameRect = objc.RegisterName("constrainFrameRect:toScreen:")

		macIntroOverlayOK = true
	})
	return macIntroOverlayOK
}

// topLeftToAppKitFrame 将以主屏左上角为原点的屏幕矩形转换为 AppKit 主屏左下角原点坐标系。
func topLeftToAppKitFrame(x, y, w, h int, primaryHeight float64) introNSRect {
	return introNSRect{
		Origin: introNSPoint{
			X: float64(x),
			Y: primaryHeight - float64(y) - float64(h),
		},
		Size: introNSSize{
			Width:  float64(w),
			Height: float64(h),
		},
	}
}

// ConfigureBorderlessOverlayWindow 在主线程将本进程自有开场浮层窗口设为纯无边框透明穿透样式，
// 并在显示前将其 frame 设为完整目标区域 (x, y, w, h)（左上原点逻辑坐标）。
// 该操作仅作用于传入的本进程窗口句柄，不读取也不修改任何系统或台前调度设置。
func ConfigureBorderlessOverlayWindow(handle uintptr, x, y, w, h int) bool {
	if handle == 0 || w <= 0 || h <= 0 || !initMacIntroOverlay() {
		return false
	}
	// AppKit 窗口样式与 frame 修改只能在主线程执行。
	if !objc.Send[bool](objc.ID(introClsNSThread), introSelIsMainThread) {
		return false
	}
	pool := macIntroPoolPush()
	defer macIntroPoolPop(pool)

	win := objc.ID(handle)
	mask := introNSWindowStyleMaskBorderless
	if introClsNSPanel != 0 && objc.Send[bool](win, introSelIsKindOfClass, uintptr(introClsNSPanel)) {
		mask |= introNSWindowStyleMaskNonactivatingPanel
	}
	win.Send(introSelSetStyleMask, mask)
	win.Send(introSelSetOpaque, uintptr(0))
	if clearColor := objc.ID(introClsNSColor).Send(introSelClearColor); clearColor != 0 {
		win.Send(introSelSetBackgroundColor, clearColor)
	}
	win.Send(introSelSetHasShadow, uintptr(0))
	win.Send(introSelSetIgnoresMouse, uintptr(1))
	win.Send(introSelSetHidesOnDeactivate, uintptr(0))
	win.Send(introSelSetAnimationBehavior, introNSWindowAnimationBehaviorNone)
	win.Send(introSelSetCollection,
		introNSCollectionCanJoinAllSpaces|
			introNSCollectionFullScreenAuxiliary|
			introNSCollectionIgnoresCycle|
			introNSCollectionTransient,
	)

	screens := objc.ID(introClsNSScreen).Send(introSelScreens)
	if screens != 0 && objc.Send[uintptr](screens, introSelCount) > 0 {
		primary := screens.Send(introSelObjectAtIndex, uintptr(0))
		if primary != 0 {
			primaryH := macIntroMsgRect(primary, introSelFrame).Size.Height
			target := topLeftToAppKitFrame(x, y, w, h, primaryH)
			macIntroSetFrame(win, introSelSetFrameDisplay, target, false)
		}
	}
	return true
}

// ResolveConstrainedWindowRect 通过 AppKit 标准只读接口 constrainFrameRect:toScreen:
// 预测指定本进程窗口在系统窗口布局约束（含台前调度左侧避让与菜单栏约束）下显示后的实际屏幕矩形，
// 返回主屏左上角原点逻辑坐标 (x, y, w, h)。不显示窗口、不修改系统或台前调度设置。
func ResolveConstrainedWindowRect(handle uintptr) (x, y, w, h int, ok bool) {
	if handle == 0 || !initMacIntroOverlay() {
		return 0, 0, 0, 0, false
	}
	if !objc.Send[bool](objc.ID(introClsNSThread), introSelIsMainThread) {
		return 0, 0, 0, 0, false
	}
	pool := macIntroPoolPush()
	defer macIntroPoolPop(pool)

	screens := objc.ID(introClsNSScreen).Send(introSelScreens)
	if screens == 0 || objc.Send[uintptr](screens, introSelCount) == 0 {
		return 0, 0, 0, 0, false
	}
	primary := screens.Send(introSelObjectAtIndex, uintptr(0))
	if primary == 0 {
		return 0, 0, 0, 0, false
	}
	primaryH := macIntroMsgRect(primary, introSelFrame).Size.Height
	win := objc.ID(handle)
	scr := win.Send(introSelScreen)
	if scr == 0 {
		scr = objc.ID(introClsNSScreen).Send(introSelMainScreen)
	}
	if scr == 0 {
		scr = primary
	}
	cur := macIntroMsgRect(win, introSelFrame)
	if cur.Size.Width <= 0 || cur.Size.Height <= 0 {
		return 0, 0, 0, 0, false
	}
	constrained := macIntroConstrainRect(win, introSelConstrainFrameRect, cur, scr)
	if constrained.Size.Width <= 0 || constrained.Size.Height <= 0 {
		return 0, 0, 0, 0, false
	}
	roundInt := func(v float64) int {
		if v >= 0 {
			return int(v + 0.5)
		}
		return int(v - 0.5)
	}
	rx := roundInt(constrained.Origin.X)
	rw := roundInt(constrained.Size.Width)
	rh := roundInt(constrained.Size.Height)
	ry := roundInt(primaryH - constrained.Origin.Y - constrained.Size.Height)
	return rx, ry, rw, rh, true
}

// QueryWindowTrafficLights 读取本进程 macOS 窗口左上角三枚原生标准窗口按钮在窗口左上角逻辑坐标系中的中心与圆点半径。
// 该操作仅读取 AppKit 视图几何，不修改窗口状态、不激活窗口。
func QueryWindowTrafficLights(handle uintptr) (TrafficLightsGeometry, bool) {
	if handle == 0 || !initMacIntroOverlay() {
		return TrafficLightsGeometry{}, false
	}
	if !objc.Send[bool](objc.ID(introClsNSThread), introSelIsMainThread) {
		return TrafficLightsGeometry{}, false
	}
	pool := macIntroPoolPush()
	defer macIntroPoolPop(pool)

	win := objc.ID(handle)
	winFrame := macIntroMsgRect(win, introSelFrame)
	if winFrame.Size.Width <= 0 || winFrame.Size.Height <= 0 {
		return TrafficLightsGeometry{}, false
	}

	var out TrafficLightsGeometry
	var sumY float64
	for i := 0; i < 3; i++ {
		btn := win.Send(introSelStandardWindowButton, uintptr(i))
		if btn == 0 {
			return TrafficLightsGeometry{}, false
		}
		b := macIntroMsgRect(btn, introSelBounds)
		wr := macIntroConvertRect(btn, introSelConvertRectToView, b, 0)
		if wr.Size.Width <= 0 || wr.Size.Height <= 0 {
			return TrafficLightsGeometry{}, false
		}
		out.CenterX[i] = wr.Origin.X + wr.Size.Width*0.5
		sumY += winFrame.Size.Height - (wr.Origin.Y + wr.Size.Height*0.5)
	}
	out.CenterY = sumY / 3.0
	// macOS 标准红绿灯可见圆盘直径恒为 12pt（半径 6pt），其按钮点击热区为 14×16pt 并与圆盘同心。
	out.Radius = 6.0
	out.Valid = true
	return out, true
}

// SetWindowOriginUnconstrained 在主线程通过 AppKit 的 setFrameOrigin: 精确设置本进程窗口的左上角逻辑坐标 (x, y)，
// 绕过 setFrame:display: 触发的 constrainFrameRect:toScreen:（避免台前调度左侧条带把居中窗口往右推偏）。
// 仅应在窗口显示前对已按显示器工作区校验过的新建窗口调用，不修改系统或台前调度设置。
func SetWindowOriginUnconstrained(handle uintptr, x, y int) bool {
	if handle == 0 || !initMacIntroOverlay() {
		return false
	}
	if !objc.Send[bool](objc.ID(introClsNSThread), introSelIsMainThread) {
		return false
	}
	pool := macIntroPoolPush()
	defer macIntroPoolPop(pool)

	screens := objc.ID(introClsNSScreen).Send(introSelScreens)
	if screens == 0 || objc.Send[uintptr](screens, introSelCount) == 0 {
		return false
	}
	primary := screens.Send(introSelObjectAtIndex, uintptr(0))
	if primary == 0 {
		return false
	}
	primaryH := macIntroMsgRect(primary, introSelFrame).Size.Height
	win := objc.ID(handle)
	cur := macIntroMsgRect(win, introSelFrame)
	if cur.Size.Height <= 0 {
		return false
	}
	origin := introNSPoint{
		X: float64(x),
		Y: primaryH - float64(y) - cur.Size.Height,
	}
	macIntroSetOrigin(win, introSelSetFrameOrigin, origin)
	return true
}
