//go:build !darwin || ios

// font_smoothing_other.go 在非 macOS 平台提供字体平滑同步的空实现。
package platform

// ApplyMacFontSmoothing 在非 macOS 平台上为空操作。
func ApplyMacFontSmoothing(bool) {}
