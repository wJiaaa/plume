//go:build windows

// codepage_windows.go 实现 Windows 控制台 OEM/ACP 代码页探测、DBCS 首字节判断与 MultiByteToWideChar UTF-8 转码。
package sandbox

import (
	"sync"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

var (
	winCodepageOnce sync.Once
	winCodepageVal  uint32
	winKernel32CP   = windows.NewLazySystemDLL("kernel32.dll")
	procGetOEMCP    = winKernel32CP.NewProc("GetOEMCP")
	procDBCSLead    = winKernel32CP.NewProc("IsDBCSLeadByteEx")
)

func defaultCodepageCodec() codepageCodec {
	return codepageCodec{
		codePage:   windowsConsoleCodePage(),
		isLeadByte: isWindowsDBCSLeadByte,
		decode:     decodeWindowsCodePage,
	}
}

func windowsConsoleCodePage() uint32 {
	winCodepageOnce.Do(func() {
		var cp uint32
		if procGetOEMCP.Find() == nil {
			r, _, _ := procGetOEMCP.Call()
			cp = uint32(r)
		}
		if cp == 0 {
			cp = windows.GetACP()
		}
		if cp != 0 && cp != 65001 {
			winCodepageVal = cp
		}
	})
	return winCodepageVal
}

func isWindowsDBCSLeadByte(cp uint32, b byte) bool {
	if procDBCSLead.Find() != nil {
		return false
	}
	r, _, _ := procDBCSLead.Call(uintptr(cp), uintptr(b))
	return r != 0
}

func decodeWindowsCodePage(cp uint32, raw []byte) (string, bool) {
	if cp == 0 || len(raw) == 0 {
		return "", false
	}
	// MB_ERR_INVALID_CHARS：既非 UTF-8 亦非法系统代码页的字节由上层 OutputDecoder 统一替换为 U+FFFD，不强行误译为乱码。
	const mbErrInvalidChars = 0x8
	n, err := windows.MultiByteToWideChar(cp, mbErrInvalidChars, &raw[0], int32(len(raw)), nil, 0)
	if err != nil || n <= 0 {
		return "", false
	}
	wide := make([]uint16, n)
	n, err = windows.MultiByteToWideChar(cp, mbErrInvalidChars, &raw[0], int32(len(raw)), &wide[0], n)
	if err != nil || n <= 0 {
		return "", false
	}
	return string(utf16.Decode(wide[:n])), true
}
