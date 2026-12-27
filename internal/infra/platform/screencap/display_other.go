//go:build !darwin || ios

// display_other.go 为非 macOS 平台提供未舍入 AppKit 鼠标坐标查询的空实现
// （Windows 等平台由 screenhost 通过 mygo.Screen.CursorScreenPoint 获取已向下取整的逻辑光标坐标）。
package screencap

// UnroundedMouseLocation 在非 macOS 平台上返回零值与 false。
func UnroundedMouseLocation() (x, y float64, ok bool) {
	return 0, 0, false
}
