//go:build !darwin || ios

// display_other.go 为非 macOS 平台提供 ActiveDisplay 的空降级（由 screenhost 通过 mygo.Screen 解析显示器）。
package screencap

func activeDisplay() (DisplayTarget, bool) {
	return DisplayTarget{}, false
}
