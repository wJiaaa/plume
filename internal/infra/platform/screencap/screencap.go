// Package screencap 提供零 GUI、零 cgo 的屏幕采集几何与像素辅助原语：
// 跨平台纯 Go 指针选屏与边缘钳制、macOS 未舍入鼠标坐标读取、可见窗口矩形命中、选区裁剪、
// 像素取色、PNG 编码及 macOS 覆盖/钉图面板提权。
// 显示器枚举与实际抓屏统一由 L3 screenhost 直连 mygo.Screen 与官方 plugins/screencapture 完成。
package screencap

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
)

// WindowRect 描述桌面上一个可见顶层窗口的屏幕矩形（按 Z 序从前到后排列，逻辑 DIP 坐标）。
type WindowRect struct {
	ID     uint64
	Title  string
	Owner  string
	Bounds image.Rectangle
	Layer  int
}

// DisplayDesc 描述一块已连接显示器的标识、桌面逻辑范围（主屏左上原点 DIP）、缩放因子与主屏标记。
type DisplayDesc struct {
	ID          int64
	Bounds      image.Rectangle
	ScaleFactor float64
	Primary     bool
}

// DisplayTarget 描述经指针命中的活跃显示器及其同一时刻经边界钳制后的全局逻辑光标坐标快照。
type DisplayTarget struct {
	DisplayID   int64
	Bounds      image.Rectangle
	ScaleFactor float64
	Cursor      image.Point
	HasCursor   bool
}

// CaptureResult 封装一次整屏定格抓拍的像素位图、逻辑范围、缩放因子、窗口矩形列表与可选光标坐标。
type CaptureResult struct {
	Image     *image.NRGBA
	Bounds    image.Rectangle // 桌面逻辑坐标范围
	Scale     float64         // 像素/逻辑点缩放比（如 Retina 2.0）
	Windows   []WindowRect    // 可见顶层窗口矩形（逻辑坐标）
	Cursor    image.Point     // 抓屏时的光标全局逻辑坐标（HasCursor 为 true 时有效）
	HasCursor bool
}

// UnroundedMouseLocation 在 macOS 上返回未舍入的 AppKit 鼠标坐标（主屏左下原点），
// 规避 MyGo CursorScreenPoint 内部 math.Round 导致的双屏接缝亚像素误判；非 macOS 平台返回 false。
func UnroundedMouseLocation() (x, y float64, ok bool) {
	return unroundedMouseLocation()
}

// AppKitMouseToTopLeft 将 macOS AppKit 未舍入鼠标坐标（主屏左下原点）经 math.Floor 转换为
// 桌面逻辑坐标（主屏左上原点），保住双屏接缝亚像素归属（如 1439.75 -> 1439，不误判到右屏 1440）。
func AppKitMouseToTopLeft(x, y, primaryHeight float64) image.Point {
	return image.Pt(int(math.Floor(x)), int(math.Floor(primaryHeight-y)))
}

// ResolveDisplayAt 按半开区间 [Min, Max) 优先、闭边界 [Min, Max] 贴边回落的统一规则，
// 从显示器列表中定位包含逻辑指针坐标 pointer 的目标显示器，并将光标钳制至有效像素范围 [Min, Max-1]。
// macOS 与 Windows 共用本纯 Go 逻辑，不回落到最近显示器；指针位于多屏间隙时返回 false。
func ResolveDisplayAt(displays []DisplayDesc, pointer image.Point) (DisplayTarget, bool) {
	display, ok := selectDisplay(displays, pointer)
	if !ok {
		return DisplayTarget{}, false
	}
	return DisplayTarget{
		DisplayID:   display.ID,
		Bounds:      display.Bounds,
		ScaleFactor: display.ScaleFactor,
		Cursor:      clampPointToBounds(pointer, display.Bounds),
		HasCursor:   true,
	}, true
}

func selectDisplay(displays []DisplayDesc, pointer image.Point) (DisplayDesc, bool) {
	for _, display := range displays {
		if !display.Bounds.Empty() && pointer.In(display.Bounds) {
			return display, true
		}
	}
	// 因为指针紧贴屏幕底边或右边时（含 macOS AppKit 翻转坐标与 Windows 高分屏取整边界），
	// 逻辑坐标会精确落到半开区间上界 Max.X/Max.Y，所以第二轮按闭边界回落，
	// 既保留第一轮对相邻屏接缝的无歧义归属，也避免贴边截屏误报越界。
	for _, display := range displays {
		b := display.Bounds
		if b.Empty() {
			continue
		}
		if pointer.X >= b.Min.X && pointer.X <= b.Max.X && pointer.Y >= b.Min.Y && pointer.Y <= b.Max.Y {
			return display, true
		}
	}
	return DisplayDesc{}, false
}

func clampPointToBounds(pt image.Point, bounds image.Rectangle) image.Point {
	if bounds.Empty() {
		return pt
	}
	x := min(bounds.Max.X-1, max(bounds.Min.X, pt.X))
	y := min(bounds.Max.Y-1, max(bounds.Min.Y, pt.Y))
	return image.Pt(x, y)
}

// PickWindowAt 按 Z 序优先返回包含逻辑点 (x, y) 的最前可见窗口。
func PickWindowAt(windows []WindowRect, x, y int) (WindowRect, bool) {
	pt := image.Pt(x, y)
	for _, w := range windows {
		if w.Bounds.Dx() < 16 || w.Bounds.Dy() < 16 {
			continue
		}
		if pt.In(w.Bounds) {
			return w, true
		}
	}
	return WindowRect{}, false
}

// CropImage 按像素矩形裁剪源位图，返回新分配的原点归零 *image.NRGBA。
func CropImage(src *image.NRGBA, rect image.Rectangle) *image.NRGBA {
	if src == nil {
		return nil
	}
	clipped := rect.Canon().Intersect(src.Bounds())
	if clipped.Empty() {
		return nil
	}
	dst := image.NewNRGBA(image.Rect(0, 0, clipped.Dx(), clipped.Dy()))
	draw.Draw(dst, dst.Bounds(), src, clipped.Min, draw.Src)
	return dst
}

// SampleColor 读取像素坐标 (x, y) 的 RGB 值及大写 #RRGGBB 色码（供放大镜取色与 ⌘C 复制）。
func SampleColor(src *image.NRGBA, x, y int) (r, g, b uint8, hex string, ok bool) {
	if src == nil || !image.Pt(x, y).In(src.Bounds()) {
		return 0, 0, 0, "", false
	}
	c := src.NRGBAAt(x, y)
	return c.R, c.G, c.B, fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B), true
}

// EncodePNG 将任意 image.Image 编码为标准 PNG 字节流。
func EncodePNG(img image.Image) ([]byte, error) {
	if img == nil {
		return nil, image.ErrFormat
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
