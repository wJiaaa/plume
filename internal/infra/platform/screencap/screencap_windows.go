//go:build windows

// screencap_windows.go 使用纯 Go + golang.org/x/sys/windows LazyDLL(user32/gdi32)
// 实现 GetDC/BitBlt/GetDIBits 整屏抓取与 EnumWindows 窗口枚举，零 cgo，100% 支持交叉编译。
package screencap

import (
	"context"
	"errors"
	"image"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCXVirtualScreen = 78
	smCYVirtualScreen = 79
	srccopy           = 0x00CC0020
	captureblt        = 0x40000000
	biRGB             = 0
	dibRGBColors      = 0
	logPixelsX        = 88
)

var (
	modUser32 = windows.NewLazySystemDLL("user32.dll")
	modGdi32  = windows.NewLazySystemDLL("gdi32.dll")

	procGetSystemMetrics       = modUser32.NewProc("GetSystemMetrics")
	procGetDC                  = modUser32.NewProc("GetDC")
	procReleaseDC              = modUser32.NewProc("ReleaseDC")
	procEnumWindows            = modUser32.NewProc("EnumWindows")
	procIsWindowVisible        = modUser32.NewProc("IsWindowVisible")
	procGetWindowRect          = modUser32.NewProc("GetWindowRect")
	procGetWindowTextW         = modUser32.NewProc("GetWindowTextW")
	procGetDpiForSystem        = modUser32.NewProc("GetDpiForSystem")
	procGetDeviceCaps          = modGdi32.NewProc("GetDeviceCaps")
	procCreateCompatibleDC     = modGdi32.NewProc("CreateCompatibleDC")
	procDeleteDC               = modGdi32.NewProc("DeleteDC")
	procCreateCompatibleBitmap = modGdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = modGdi32.NewProc("SelectObject")
	procDeleteObject           = modGdi32.NewProc("DeleteObject")
	procBitBlt                 = modGdi32.NewProc("BitBlt")
	procGetDIBits              = modGdi32.NewProc("GetDIBits")
)

type winRect struct {
	Left, Top, Right, Bottom int32
}

type bitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type bitmapInfo struct {
	BmiHeader bitmapInfoHeader
	BmiColors [1]uint32
}

type windowsCapturer struct{}

func nativeCapturer() Capturer { return windowsCapturer{} }

// Windows syscall.NewCallback 槽位上限为 2000 且永不释放，必须通过 sync.Once 仅注册 1 个静态回调复用。
var (
	enumWindowsOnce sync.Once
	enumWindowsCB   uintptr
	enumWindowsMu   sync.Mutex
	enumWindowsOut  *[]WindowRect
)

func initEnumWindowsCallback() uintptr {
	enumWindowsOnce.Do(func() {
		enumWindowsCB = syscall.NewCallback(enumWindowsCallback)
	})
	return enumWindowsCB
}

func enumWindowsCallback(hwnd uintptr, _ uintptr) uintptr {
	out := enumWindowsOut
	if out == nil {
		return 1
	}
	vis, _, _ := procIsWindowVisible.Call(hwnd)
	if vis == 0 {
		return 1
	}
	var wr winRect
	ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr)))
	if ok == 0 {
		return 1
	}
	w := int(wr.Right - wr.Left)
	h := int(wr.Bottom - wr.Top)
	if w < 16 || h < 16 {
		return 1
	}
	var titleBuf [256]uint16
	n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&titleBuf[0])), uintptr(len(titleBuf)))
	title := ""
	if n > 0 {
		title = windows.UTF16ToString(titleBuf[:n])
	}
	if isInternalOverlayTitle(title) {
		return 1
	}
	*out = append(*out, WindowRect{
		ID:     uint64(hwnd),
		Title:  title,
		Bounds: image.Rect(int(wr.Left), int(wr.Top), int(wr.Right), int(wr.Bottom)),
	})
	return 1
}

func (windowsCapturer) listWindowsPhysical() []WindowRect {
	cb := initEnumWindowsCallback()
	var out []WindowRect
	enumWindowsMu.Lock()
	enumWindowsOut = &out
	defer func() {
		enumWindowsOut = nil
		enumWindowsMu.Unlock()
	}()
	_, _, _ = procEnumWindows.Call(cb, 0)
	return out
}

func (w windowsCapturer) ListWindows(_ context.Context) ([]WindowRect, error) {
	scale := windowsSystemScale(0)
	return scaleWindowsToLogical(w.listWindowsPhysical(), scale), nil
}

func (w windowsCapturer) CaptureScreen(ctx context.Context) (*CaptureResult, error) {
	vx := getSystemMetric(smXVirtualScreen)
	vy := getSystemMetric(smYVirtualScreen)
	vw := getSystemMetric(smCXVirtualScreen)
	vh := getSystemMetric(smCYVirtualScreen)
	if vw <= 0 || vh <= 0 {
		return nil, errors.New("screencap: empty virtual screen metrics")
	}

	hdcScreen, _, _ := procGetDC.Call(0)
	if hdcScreen == 0 {
		return nil, errors.New("screencap: GetDC failed")
	}
	defer procReleaseDC.Call(0, hdcScreen)

	hdcMem, _, _ := procCreateCompatibleDC.Call(hdcScreen)
	if hdcMem == 0 {
		return nil, errors.New("screencap: CreateCompatibleDC failed")
	}
	defer procDeleteDC.Call(hdcMem)

	hBitmap, _, _ := procCreateCompatibleBitmap.Call(hdcScreen, uintptr(vw), uintptr(vh))
	if hBitmap == 0 {
		return nil, errors.New("screencap: CreateCompatibleBitmap failed")
	}
	defer procDeleteObject.Call(hBitmap)

	oldObj, _, _ := procSelectObject.Call(hdcMem, hBitmap)
	defer procSelectObject.Call(hdcMem, oldObj)

	bltOK, _, _ := procBitBlt.Call(
		hdcMem, 0, 0, uintptr(vw), uintptr(vh),
		hdcScreen, uintptr(int32(vx)), uintptr(int32(vy)),
		uintptr(srccopy|captureblt),
	)
	if bltOK == 0 {
		return nil, errors.New("screencap: BitBlt failed")
	}

	var bi bitmapInfo
	bi.BmiHeader = bitmapInfoHeader{
		BiSize:        uint32(unsafe.Sizeof(bi.BmiHeader)),
		BiWidth:       int32(vw),
		BiHeight:      -int32(vh), // 负高度表示自顶向下扫描行
		BiPlanes:      1,
		BiBitCount:    32,
		BiCompression: biRGB,
	}
	buf := make([]byte, vw*vh*4)
	lines, _, _ := procGetDIBits.Call(
		hdcMem, hBitmap, 0, uintptr(vh),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&bi)),
		dibRGBColors,
	)
	if lines == 0 {
		return nil, errors.New("screencap: GetDIBits failed")
	}

	img := image.NewNRGBA(image.Rect(0, 0, vw, vh))
	for i := 0; i < len(buf); i += 4 {
		// Windows 32bpp DIB 像素序为 BGRA -> NRGBA（桌面抓取 alpha 置 255）
		img.Pix[i] = buf[i+2]
		img.Pix[i+1] = buf[i+1]
		img.Pix[i+2] = buf[i]
		img.Pix[i+3] = 255
	}
	scale := windowsSystemScale(hdcScreen)
	wins := scaleWindowsToLogical(w.listWindowsPhysical(), scale)
	return &CaptureResult{
		Image:   img,
		Bounds:  scaleRectToLogical(image.Rect(vx, vy, vx+vw, vy+vh), scale),
		Scale:   scale,
		Windows: wins,
	}, nil
}

// windowsSystemScale 读取 Windows 系统 DPI 缩放比（优先 GetDpiForSystem，回落 GetDeviceCaps(LOGPIXELSX)/96.0）。
func windowsSystemScale(hdc uintptr) float64 {
	if procGetDpiForSystem.Find() == nil {
		if dpi, _, _ := procGetDpiForSystem.Call(); dpi > 0 {
			return float64(dpi) / 96.0
		}
	}
	if hdc == 0 {
		hdc, _, _ = procGetDC.Call(0)
		if hdc == 0 {
			return 1.0
		}
		defer procReleaseDC.Call(0, hdc)
	}
	if dpi, _, _ := procGetDeviceCaps.Call(hdc, logPixelsX); dpi > 0 {
		return float64(dpi) / 96.0
	}
	return 1.0
}

func getSystemMetric(idx int) int {
	v, _, _ := procGetSystemMetrics.Call(uintptr(idx))
	return int(int32(v))
}
