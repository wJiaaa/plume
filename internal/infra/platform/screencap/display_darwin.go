//go:build darwin && !ios

// display_darwin.go 基于只读指针位置与 CoreGraphics 几何查询选择 macOS 活跃显示器（零 cgo、零抓屏），
// 并统一 AppKit（主屏左下原点）与 CoreGraphics（主屏左上原点）坐标方向，供官方 screencapture.DisplaySource 定位目标屏。
package screencap

import (
	"errors"
	"fmt"
	"image"
	"math"
	"structs"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

type cgPoint struct {
	_ structs.HostLayout
	X float64
	Y float64
}

type cgSize struct {
	_      structs.HostLayout
	Width  float64
	Height float64
}

type cgRect struct {
	_      structs.HostLayout
	Origin cgPoint
	Size   cgSize
}

type darwinDisplay struct {
	id     uint32
	bounds image.Rectangle
	cursor image.Point
}

var (
	macDisplayOnce sync.Once
	macDisplayErr  error

	fnCGMainDisplayID        func() uint32
	fnCGDisplayBounds        func(display uint32) cgRect
	fnCGGetActiveDisplayList func(maxDisplays uint32, displays *uint32, count *uint32) int32

	clsNSEvent       objc.Class
	selMouseLocation objc.SEL
)

func initMacDisplayQuery() error {
	macDisplayOnce.Do(func() {
		cg, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		if err != nil {
			macDisplayErr = err
			return
		}
		if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_GLOBAL|purego.RTLD_NOW); err != nil {
			macDisplayErr = err
			return
		}
		purego.RegisterLibFunc(&fnCGMainDisplayID, cg, "CGMainDisplayID")
		purego.RegisterLibFunc(&fnCGDisplayBounds, cg, "CGDisplayBounds")
		purego.RegisterLibFunc(&fnCGGetActiveDisplayList, cg, "CGGetActiveDisplayList")

		clsNSEvent = objc.GetClass("NSEvent")
		if clsNSEvent == 0 {
			macDisplayErr = errors.New("NSEvent class unavailable")
			return
		}
		selMouseLocation = objc.RegisterName("mouseLocation")
	})
	return macDisplayErr
}

func activeDisplay() (DisplayTarget, bool) {
	display, err := pointerDarwinDisplay()
	if err != nil || display.bounds.Empty() {
		return DisplayTarget{}, false
	}
	return DisplayTarget{
		DisplayID: display.id,
		Bounds:    display.bounds,
		Cursor:    display.cursor,
		HasCursor: true,
	}, true
}

func pointerDarwinDisplay() (darwinDisplay, error) {
	if err := initMacDisplayQuery(); err != nil {
		return darwinDisplay{}, err
	}
	var count uint32
	if code := fnCGGetActiveDisplayList(0, nil, &count); code != 0 || count == 0 {
		return darwinDisplay{}, fmt.Errorf("enumerate displays failed: %d", code)
	}
	ids := make([]uint32, count)
	if code := fnCGGetActiveDisplayList(count, &ids[0], &count); code != 0 || count == 0 {
		return darwinDisplay{}, fmt.Errorf("enumerate displays failed: %d", code)
	}
	displays := make([]darwinDisplay, 0, count)
	for _, id := range ids[:count] {
		rect := fnCGDisplayBounds(id)
		bounds := image.Rect(
			int(math.Round(rect.Origin.X)), int(math.Round(rect.Origin.Y)),
			int(math.Round(rect.Origin.X+rect.Size.Width)), int(math.Round(rect.Origin.Y+rect.Size.Height)),
		)
		if bounds.Empty() {
			continue
		}
		displays = append(displays, darwinDisplay{id: id, bounds: bounds})
	}
	if len(displays) == 0 {
		return darwinDisplay{}, errors.New("no active display with non-empty bounds")
	}
	// NSEvent 仅查询位置，不创建或注入输入事件。AppKit 以主屏左下为原点，CoreGraphics 以主屏左上为原点。
	point := objc.Send[cgPoint](objc.ID(clsNSEvent), selMouseLocation)
	primary := fnCGDisplayBounds(fnCGMainDisplayID())
	primaryHeight := primary.Size.Height
	if primaryHeight <= 0 {
		primaryHeight = float64(displays[0].bounds.Dy())
	}
	return resolveDarwinDisplayAt(displays, point, primaryHeight)
}

func appKitMouseToCGPoint(point cgPoint, primaryHeight float64) image.Point {
	return image.Pt(int(math.Floor(point.X)), int(math.Floor(primaryHeight-point.Y)))
}

func resolveDarwinDisplayAt(displays []darwinDisplay, mouse cgPoint, primaryHeight float64) (darwinDisplay, error) {
	pointer := appKitMouseToCGPoint(mouse, primaryHeight)
	display, err := selectDarwinDisplay(displays, pointer)
	if err != nil {
		return darwinDisplay{}, err
	}
	display.cursor = clampPointToBounds(pointer, display.bounds)
	return display, nil
}

func selectDarwinDisplay(displays []darwinDisplay, pointer image.Point) (darwinDisplay, error) {
	for _, display := range displays {
		if !display.bounds.Empty() && pointer.In(display.bounds) {
			return display, nil
		}
	}
	// 因为 AppKit mouseLocation 在指针紧贴屏幕底边（Y == primaryHeight - Max.Y）或右边时，
	// 翻转到 CoreGraphics 坐标后会精确落到开区间上界 Max.X/Max.Y，所以第二轮按闭边界回落，
	// 既保留第一轮对相邻屏接缝的无歧义归属，也避免贴边截屏误报越界。
	for _, display := range displays {
		b := display.bounds
		if b.Empty() {
			continue
		}
		if pointer.X >= b.Min.X && pointer.X <= b.Max.X && pointer.Y >= b.Min.Y && pointer.Y <= b.Max.Y {
			return display, nil
		}
	}
	return darwinDisplay{}, fmt.Errorf("pointer is outside active display bounds: %v", pointer)
}

func clampPointToBounds(pt image.Point, bounds image.Rectangle) image.Point {
	if bounds.Empty() {
		return pt
	}
	x := min(bounds.Max.X-1, max(bounds.Min.X, pt.X))
	y := min(bounds.Max.Y-1, max(bounds.Min.Y, pt.Y))
	return image.Pt(x, y)
}
