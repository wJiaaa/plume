//go:build darwin && !ios

// font_smoothing_darwin.go 通过 macOS 应用域 NSUserDefaults 的 AppleFontSmoothing 同步字体平滑偏好。
package platform

import (
	"log"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

const (
	appleFontSmoothingKey = "AppleFontSmoothing"
	nsUTF8StringEncoding  = 4
)

var (
	macFontDefaultsOnce sync.Once
	macFontDefaultsOK   bool
	macPoolPush         func() uintptr
	macPoolPop          func(uintptr)

	selStandardUserDefaults        objc.SEL
	selAlloc                       objc.SEL
	selInitWithBytesLengthEncoding objc.SEL
	selRelease                     objc.SEL
	selSetIntegerForKey            objc.SEL
	selRemoveObjectForKey          objc.SEL
	selObjectForKey                objc.SEL
	selIntegerForKey               objc.SEL
)

func initMacFontDefaults() bool {
	macFontDefaultsOnce.Do(func() {
		if _, err := purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_GLOBAL|purego.RTLD_NOW); err != nil {
			log.Printf("font smoothing: load Foundation failed: %v", err)
			return
		}
		libObjC, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		if err != nil {
			log.Printf("font smoothing: load libobjc failed: %v", err)
			return
		}
		purego.RegisterLibFunc(&macPoolPush, libObjC, "objc_autoreleasePoolPush")
		purego.RegisterLibFunc(&macPoolPop, libObjC, "objc_autoreleasePoolPop")

		selStandardUserDefaults = objc.RegisterName("standardUserDefaults")
		selAlloc = objc.RegisterName("alloc")
		selInitWithBytesLengthEncoding = objc.RegisterName("initWithBytes:length:encoding:")
		selRelease = objc.RegisterName("release")
		selSetIntegerForKey = objc.RegisterName("setInteger:forKey:")
		selRemoveObjectForKey = objc.RegisterName("removeObjectForKey:")
		selObjectForKey = objc.RegisterName("objectForKey:")
		selIntegerForKey = objc.RegisterName("integerForKey:")

		macFontDefaultsOK = objc.GetClass("NSUserDefaults") != 0 && objc.GetClass("NSString") != 0
		if !macFontDefaultsOK {
			log.Printf("font smoothing: NSUserDefaults or NSString class unavailable")
		}
	})
	return macFontDefaultsOK
}

// ApplyMacFontSmoothing 将 Plume 的字体平滑偏好同步到当前应用域的 NSUserDefaults。
// on 为 true 时写入 AppleFontSmoothing=0，使 mygo CoreText 引擎关闭笔画加粗、改用纯灰度抗锯齿（重启后生效）；
// on 为 false 时移除应用域覆写，恢复 macOS 原生字体平滑行为（重启后生效）。
func ApplyMacFontSmoothing(on bool) {
	syncMacUserDefaultFontSmoothing(appleFontSmoothingKey, on)
}

func syncMacUserDefaultFontSmoothing(key string, on bool) {
	if key == "" || !initMacFontDefaults() {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := macPoolPush()
	defer macPoolPop(pool)

	defaults := objc.ID(objc.GetClass("NSUserDefaults")).Send(selStandardUserDefaults)
	if defaults == 0 {
		return
	}
	nsKey := newRetainedNSString(key)
	if nsKey == 0 {
		return
	}
	defer nsKey.Send(selRelease)

	if on {
		defaults.Send(selSetIntegerForKey, 0, nsKey)
		return
	}
	defaults.Send(selRemoveObjectForKey, nsKey)
}

func readMacUserDefaultInt(key string) (val int, exists bool) {
	if key == "" || !initMacFontDefaults() {
		return 0, false
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := macPoolPush()
	defer macPoolPop(pool)

	defaults := objc.ID(objc.GetClass("NSUserDefaults")).Send(selStandardUserDefaults)
	if defaults == 0 {
		return 0, false
	}
	nsKey := newRetainedNSString(key)
	if nsKey == 0 {
		return 0, false
	}
	defer nsKey.Send(selRelease)

	if defaults.Send(selObjectForKey, nsKey) == 0 {
		return 0, false
	}
	return objc.Send[int](defaults, selIntegerForKey, nsKey), true
}

func newRetainedNSString(s string) objc.ID {
	cls := objc.GetClass("NSString")
	if cls == 0 {
		return 0
	}
	var ptr uintptr
	if len(s) > 0 {
		ptr = uintptr(unsafe.Pointer(unsafe.StringData(s)))
	}
	str := objc.ID(cls).Send(selAlloc).Send(
		selInitWithBytesLengthEncoding,
		ptr,
		uintptr(len(s)),
		uintptr(nsUTF8StringEncoding),
	)
	runtime.KeepAlive(s)
	return str
}
