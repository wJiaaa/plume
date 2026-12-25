//go:build darwin && !ios

// display_darwin.go 仅保留 macOS 未舍入 AppKit 鼠标坐标查询（NSEvent.mouseLocation），
// 规避 MyGo CursorScreenPoint 内部 math.Round 将双屏接缝亚像素（如 1439.75）不可逆舍入到右屏（1440）的缺陷。
// 显示器枚举由上层 screenhost 统一经 mygo.Screen.Displays() 完成。
package screencap

import (
	"errors"
	"structs"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

type cgPoint struct {
	_ structs.HostLayout
	X float64
	Y float64
}

var (
	macMouseOnce sync.Once
	macMouseErr  error

	clsNSEvent       objc.Class
	selMouseLocation objc.SEL
)

func initMacMouseLocation() error {
	macMouseOnce.Do(func() {
		if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_GLOBAL|purego.RTLD_NOW); err != nil {
			macMouseErr = err
			return
		}
		clsNSEvent = objc.GetClass("NSEvent")
		if clsNSEvent == 0 {
			macMouseErr = errors.New("NSEvent class unavailable")
			return
		}
		selMouseLocation = objc.RegisterName("mouseLocation")
	})
	return macMouseErr
}

// UnroundedMouseLocation 在 macOS 上返回未舍入的 AppKit 鼠标坐标（主屏左下原点），
// 规避 MyGo CursorScreenPoint 内部 math.Round 导致的双屏接缝亚像素误判；非 macOS 平台返回 false。
func UnroundedMouseLocation() (x, y float64, ok bool) {
	if err := initMacMouseLocation(); err != nil {
		return 0, 0, false
	}
	// NSEvent 仅只读查询当前指针位置，不创建或注入输入事件。
	point := objc.Send[cgPoint](objc.ID(clsNSEvent), selMouseLocation)
	return point.X, point.Y, true
}
