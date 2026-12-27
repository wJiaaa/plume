//go:build e2e && !darwin

// intro_capture_other_e2e.go 为非 macOS 平台提供 e2e 自有窗口抓取桩实现。
package platform

import "image"

// NativeOwnWindowInfo 记录本进程单个原生窗口的实时只读属性。
type NativeOwnWindowInfo struct {
	Valid        bool
	Opaque       bool
	IgnoreMouse  bool
	KeyWindow    bool
	Visible      bool
	Level        int
	WindowNumber uint32
	OriginX      int
	OriginY      int
	Width        int
	Height       int
}

// InspectOwnNativeWindow 在非 macOS 平台返回空信息。
func InspectOwnNativeWindow(uintptr) NativeOwnWindowInfo {
	return NativeOwnWindowInfo{}
}

// CaptureOwnWindowImage 在非 macOS 平台返回 nil。
func CaptureOwnWindowImage(uint32) *image.RGBA {
	return nil
}

// TriggerAppReopenForE2E 在非 macOS 平台返回 false。
func TriggerAppReopenForE2E(bool) bool {
	return false
}

// PostScreenParametersChangedForE2E 在非 macOS 平台为空操作。
func PostScreenParametersChangedForE2E() {}
