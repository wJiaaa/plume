//go:build windows

// vibrancy_windows.go 提供 Windows 系统版本（RtlGetVersion）与窗口 WS_EX_NOREDIRECTIONBITMAP 样式探测。
package bridge

import "golang.org/x/sys/windows"

const (
	winGWLExStyle              int32   = -20
	winWSExNoRedirectionBitmap uintptr = 0x00200000
)

var (
	winUser32DLL             = windows.NewLazySystemDLL("user32.dll")
	procWinGetWindowLongPtrW = winUser32DLL.NewProc("GetWindowLongPtrW")
	procWinGetWindowLongW    = winUser32DLL.NewProc("GetWindowLongW")
)

func currentWindowsVersion() (major, build uint32) {
	info := windows.RtlGetVersion()
	if info == nil {
		return 0, 0
	}
	return info.MajorVersion, info.BuildNumber
}

func hwndHasNoRedirectionBitmap(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	proc := procWinGetWindowLongPtrW
	if err := proc.Find(); err != nil {
		proc = procWinGetWindowLongW
		if err := proc.Find(); err != nil {
			return false
		}
	}
	idx := winGWLExStyle
	exStyle, _, _ := proc.Call(hwnd, uintptr(idx))
	return exStyle&winWSExNoRedirectionBitmap != 0
}
