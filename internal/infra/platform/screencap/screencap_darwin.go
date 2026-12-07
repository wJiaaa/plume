//go:build darwin && !ios

// screencap_darwin.go 基于 purego 调用 CoreGraphics/CoreFoundation 枚举可见窗口矩形，
// 并使用无声 screencapture 抓取全屏图像，全程零 cgo。
package screencap

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/png"
	"math"
	"os"
	"os/exec"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	cgWindowListOptionOnScreenOnly     uint32 = 1 << 0
	cgWindowListExcludeDesktopElements uint32 = 1 << 4
	cfStringEncodingUTF8               uint32 = 0x08000100
	cfNumberSInt64Type                 int64  = 4
)

type cgPoint struct {
	X float64
	Y float64
}

type cgSize struct {
	Width  float64
	Height float64
}

type cgRect struct {
	Origin cgPoint
	Size   cgSize
}

var (
	macCGOnce sync.Once
	macCGOK   bool

	fnCGMainDisplayID                        func() uint32
	fnCGDisplayPixelsWide                    func(display uint32) uintptr
	fnCGDisplayPixelsHigh                    func(display uint32) uintptr
	fnCGWindowListCopyWindowInfo             func(option uint32, relativeTo uint32) uintptr
	fnCGRectMakeWithDictionaryRepresentation func(dict uintptr, rect *cgRect) bool
	fnCFArrayGetCount                        func(arr uintptr) int64
	fnCFArrayGetValueAtIndex                 func(arr uintptr, idx int64) uintptr
	fnCFDictionaryGetValue                   func(dict uintptr, key uintptr) uintptr
	fnCFStringCreateWithCString              func(alloc uintptr, cstr *byte, encoding uint32) uintptr
	fnCFStringGetCString                     func(str uintptr, buf *byte, bufSize int64, encoding uint32) bool
	fnCFNumberGetValue                       func(num uintptr, typ int64, valuePtr unsafe.Pointer) bool
	fnCFRelease                              func(ref uintptr)
)

func initMacCoreGraphics() bool {
	macCGOnce.Do(func() {
		cg, err1 := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		cf, err2 := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		if err1 != nil || err2 != nil {
			return
		}
		purego.RegisterLibFunc(&fnCGMainDisplayID, cg, "CGMainDisplayID")
		purego.RegisterLibFunc(&fnCGDisplayPixelsWide, cg, "CGDisplayPixelsWide")
		purego.RegisterLibFunc(&fnCGDisplayPixelsHigh, cg, "CGDisplayPixelsHigh")
		purego.RegisterLibFunc(&fnCGWindowListCopyWindowInfo, cg, "CGWindowListCopyWindowInfo")
		purego.RegisterLibFunc(&fnCGRectMakeWithDictionaryRepresentation, cg, "CGRectMakeWithDictionaryRepresentation")
		purego.RegisterLibFunc(&fnCFArrayGetCount, cf, "CFArrayGetCount")
		purego.RegisterLibFunc(&fnCFArrayGetValueAtIndex, cf, "CFArrayGetValueAtIndex")
		purego.RegisterLibFunc(&fnCFDictionaryGetValue, cf, "CFDictionaryGetValue")
		purego.RegisterLibFunc(&fnCFStringCreateWithCString, cf, "CFStringCreateWithCString")
		purego.RegisterLibFunc(&fnCFStringGetCString, cf, "CFStringGetCString")
		purego.RegisterLibFunc(&fnCFNumberGetValue, cf, "CFNumberGetValue")
		purego.RegisterLibFunc(&fnCFRelease, cf, "CFRelease")
		macCGOK = true
	})
	return macCGOK
}

type darwinCapturer struct{}

func nativeCapturer() Capturer { return darwinCapturer{} }

func (darwinCapturer) ListWindows(_ context.Context) ([]WindowRect, error) {
	if !initMacCoreGraphics() {
		return nil, nil
	}
	arr := fnCGWindowListCopyWindowInfo(cgWindowListOptionOnScreenOnly|cgWindowListExcludeDesktopElements, 0)
	if arr == 0 {
		return nil, nil
	}
	defer fnCFRelease(arr)

	keyBounds := makeCFString("kCGWindowBounds")
	keyLayer := makeCFString("kCGWindowLayer")
	keyNumber := makeCFString("kCGWindowNumber")
	keyOwner := makeCFString("kCGWindowOwnerName")
	keyName := makeCFString("kCGWindowName")
	defer releaseCFStrings(keyBounds, keyLayer, keyNumber, keyOwner, keyName)

	count := fnCFArrayGetCount(arr)
	out := make([]WindowRect, 0, count)
	for i := range count {
		dict := fnCFArrayGetValueAtIndex(arr, i)
		if dict == 0 {
			continue
		}
		layer := readCFInt64(fnCFDictionaryGetValue(dict, keyLayer))
		if layer != 0 {
			// 仅采集常规应用窗口层（排除 Dock、状态栏及系统覆盖层）
			continue
		}
		boundsDict := fnCFDictionaryGetValue(dict, keyBounds)
		if boundsDict == 0 {
			continue
		}
		var r cgRect
		if !fnCGRectMakeWithDictionaryRepresentation(boundsDict, &r) {
			continue
		}
		if r.Size.Width < 60 || r.Size.Height < 60 {
			// 对齐旧版 windows.ts 过滤 1px/极小辅助窗，避免干扰单击整窗高亮
			continue
		}
		title := readCFString(fnCFDictionaryGetValue(dict, keyName))
		if isInternalOverlayTitle(title) {
			continue
		}
		x0 := int(math.Round(r.Origin.X))
		y0 := int(math.Round(r.Origin.Y))
		x1 := int(math.Round(r.Origin.X + r.Size.Width))
		y1 := int(math.Round(r.Origin.Y + r.Size.Height))
		out = append(out, WindowRect{
			ID:     uint64(max(int64(0), readCFInt64(fnCFDictionaryGetValue(dict, keyNumber)))),
			Title:  title,
			Owner:  readCFString(fnCFDictionaryGetValue(dict, keyOwner)),
			Bounds: image.Rect(x0, y0, x1, y1),
			Layer:  int(layer),
		})
	}
	return out, nil
}

func (d darwinCapturer) CaptureScreen(ctx context.Context) (*CaptureResult, error) {
	tmp, err := os.CreateTemp("", "plume-shot-*.png")
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	defer func() { _ = os.Remove(tmpPath) }()

	// -x 关闭快门声，-t png 输出无损原图，兼容 macOS 录屏权限体系且零 cgo。
	cmd := exec.CommandContext(ctx, "/usr/sbin/screencapture", "-x", "-t", "png", tmpPath)
	if out, runErr := cmd.CombinedOutput(); runErr != nil {
		return nil, fmt.Errorf("screencapture failed: %w (%s)", runErr, string(bytes.TrimSpace(out)))
	}
	raw, err := os.ReadFile(tmpPath)
	if err != nil {
		return nil, err
	}
	decoded, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	nrgba := toNRGBA(decoded)
	wins, _ := d.ListWindows(ctx)
	logW, logH := mainDisplayLogicalSize()
	return buildDarwinCaptureResult(nrgba, wins, logW, logH), nil
}

// buildDarwinCaptureResult 严格遵循 CaptureResult 逻辑坐标（DIPs）契约：
// Bounds 返回桌面逻辑范围（仅 logW/logH <= 0 时回落像素尺寸），Windows 保持原始逻辑坐标不提前乘缩放比。
func buildDarwinCaptureResult(nrgba *image.NRGBA, wins []WindowRect, logW, logH int) *CaptureResult {
	var imgBounds image.Rectangle
	if nrgba != nil {
		imgBounds = nrgba.Bounds()
	}
	bounds := imgBounds
	scale := 1.0
	if logW > 0 && logH > 0 {
		bounds = image.Rect(0, 0, logW, logH)
		scale = computeDisplayScale(logW, logH, imgBounds.Dx(), imgBounds.Dy())
	}
	return &CaptureResult{
		Image:   nrgba,
		Bounds:  bounds,
		Scale:   scale,
		Windows: wins,
	}
}

func mainDisplayLogicalSize() (int, int) {
	if !initMacCoreGraphics() {
		return 0, 0
	}
	disp := fnCGMainDisplayID()
	if disp == 0 {
		return 0, 0
	}
	return int(fnCGDisplayPixelsWide(disp)), int(fnCGDisplayPixelsHigh(disp))
}

func makeCFString(s string) uintptr {
	b := append([]byte(s), 0)
	return fnCFStringCreateWithCString(0, &b[0], cfStringEncodingUTF8)
}

func releaseCFStrings(refs ...uintptr) {
	for _, ref := range refs {
		if ref != 0 {
			fnCFRelease(ref)
		}
	}
}

func readCFInt64(numRef uintptr) int64 {
	if numRef == 0 {
		return 0
	}
	var val int64
	if !fnCFNumberGetValue(numRef, cfNumberSInt64Type, unsafe.Pointer(&val)) {
		return 0
	}
	return val
}

func readCFString(strRef uintptr) string {
	if strRef == 0 {
		return ""
	}
	var buf [256]byte
	if !fnCFStringGetCString(strRef, &buf[0], int64(len(buf)), cfStringEncodingUTF8) {
		return ""
	}
	n := bytes.IndexByte(buf[:], 0)
	if n < 0 {
		n = len(buf)
	}
	return string(buf[:n])
}
