//go:build darwin && !ios

// swipe_nav_darwin.go 读取 macOS 系统触控板「在页面之间轻扫」设置，供主窗口双指历史导航手势遵守系统偏好。
package platform

import (
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

var (
	macSwipePrefOnce sync.Once
	macSwipePrefOK   bool
	macNSEventClass  objc.Class
	selSwipeFromEv   objc.SEL
)

func initMacSwipePref() bool {
	macSwipePrefOnce.Do(func() {
		if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_GLOBAL|purego.RTLD_NOW); err != nil {
			return
		}
		macNSEventClass = objc.GetClass("NSEvent")
		selSwipeFromEv = objc.RegisterName("isSwipeTrackingFromScrollEventsEnabled")
		macSwipePrefOK = macNSEventClass != 0 && selSwipeFromEv != 0
	})
	return macSwipePrefOK
}

// TrackpadSwipeNavigationEnabled 报告系统触控板是否开启双指水平轻扫历史导航。
// 若 AppKit 符号不可用则默认返回 true，避免测试或精简环境误禁用手势。
func TrackpadSwipeNavigationEnabled() bool {
	if !initMacSwipePref() {
		return true
	}
	return objc.ID(macNSEventClass).Send(selSwipeFromEv)&0xff != 0
}
