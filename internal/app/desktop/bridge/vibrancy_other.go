//go:build !windows

// vibrancy_other.go 为非 Windows 平台提供 Windows 版本与扩展样式探测的空实现。
package bridge

func currentWindowsVersion() (uint32, uint32) { return 0, 0 }

func hwndHasNoRedirectionBitmap(uintptr) bool { return false }
