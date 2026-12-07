// Package screencap 提供跨平台零 cgo 的屏幕定格抓取、可见窗口矩形枚举、选区裁剪与像素取色能力。
// 属于 L0 平台基础设施（internal/infra/platform/screencap），严禁依赖 GUI 库与 import "C"。
package screencap

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
	"sync"
)

// ErrUnsupported 表示当前平台未提供原生桌面抓屏实现。
var ErrUnsupported = errors.New("screencap: platform unsupported")

// WindowRect 描述桌面上一个可见顶层窗口的屏幕矩形（按 Z 序从前到后排列）。
type WindowRect struct {
	ID     uint64
	Title  string
	Owner  string
	Bounds image.Rectangle
	Layer  int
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

// Capturer 定义可替换的屏幕抓取接口，便于全平台无头单测注入 Fake Capturer。
type Capturer interface {
	CaptureScreen(ctx context.Context) (*CaptureResult, error)
	ListWindows(ctx context.Context) ([]WindowRect, error)
}

var (
	capturerMu   sync.RWMutex
	testCapturer Capturer
)

// DefaultCapturer 返回当前激活的抓屏实现（若测试注入了 Fake Capturer 则优先返回）。
func DefaultCapturer() Capturer {
	capturerMu.RLock()
	c := testCapturer
	capturerMu.RUnlock()
	if c != nil {
		return c
	}
	return nativeCapturer()
}

// SetCapturerForTest 在测试期间替换默认抓屏实现，并返回还原函数。
func SetCapturerForTest(c Capturer) func() {
	capturerMu.Lock()
	prev := testCapturer
	testCapturer = c
	capturerMu.Unlock()
	return func() {
		capturerMu.Lock()
		testCapturer = prev
		capturerMu.Unlock()
	}
}

// CaptureScreen 使用当前默认抓屏器抓取屏幕图像及可见窗口矩形。
func CaptureScreen(ctx context.Context) (*CaptureResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	return DefaultCapturer().CaptureScreen(ctx)
}

// ListWindows 枚举当前可见顶层窗口矩形（供单击一键选窗）。
func ListWindows(ctx context.Context) ([]WindowRect, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	return DefaultCapturer().ListWindows(ctx)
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

// toNRGBA 将任意解码后的 image.Image 统一转换为原点归零的 *image.NRGBA。
func toNRGBA(src image.Image) *image.NRGBA {
	if src == nil {
		return nil
	}
	b := src.Bounds()
	if n, ok := src.(*image.NRGBA); ok && b.Min == (image.Point{}) {
		return n
	}
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

// computeDisplayScale 根据屏幕逻辑点尺寸与截图物理像素尺寸算出缩放因子（非法值安全回落 1.0）。
func computeDisplayScale(logicalW, logicalH, imgW, imgH int) float64 {
	scaleX, scaleY := 1.0, 1.0
	if logicalW > 0 && imgW > 0 {
		scaleX = float64(imgW) / float64(logicalW)
	}
	if logicalH > 0 && imgH > 0 {
		scaleY = float64(imgH) / float64(logicalH)
	}
	if scaleX <= 0 || math.IsNaN(scaleX) || math.IsInf(scaleX, 0) {
		scaleX = 1.0
	}
	if scaleY <= 0 || math.IsNaN(scaleY) || math.IsInf(scaleY, 0) {
		scaleY = 1.0
	}
	return (scaleX + scaleY) / 2.0
}

// scaleRectToLogical 将物理像素矩形按缩放因子换算回逻辑 DIP 坐标（用于 Windows 高 DPI 缩放对齐）。
func scaleRectToLogical(r image.Rectangle, scale float64) image.Rectangle {
	if scale <= 0 || math.IsNaN(scale) || math.IsInf(scale, 0) || scale == 1.0 {
		return r
	}
	return image.Rect(
		int(math.Round(float64(r.Min.X)/scale)),
		int(math.Round(float64(r.Min.Y)/scale)),
		int(math.Round(float64(r.Max.X)/scale)),
		int(math.Round(float64(r.Max.Y)/scale)),
	)
}

// scaleWindowsToLogical 将物理像素窗口矩形列表统一换算为逻辑 DIP 坐标，并过滤过小窗口。
func scaleWindowsToLogical(wins []WindowRect, scale float64) []WindowRect {
	if len(wins) == 0 {
		return nil
	}
	out := make([]WindowRect, 0, len(wins))
	for _, w := range wins {
		w.Bounds = scaleRectToLogical(w.Bounds, scale)
		if w.Bounds.Dx() < 16 || w.Bounds.Dy() < 16 {
			continue
		}
		out = append(out, w)
	}
	return out
}

// ScaleWindowsToPixels 按屏幕逻辑点尺寸与截图物理像素尺寸算出真实缩放比（如 Retina 2.0），
// 并将窗口逻辑矩形统一换算为图内物理像素坐标（裁剪到图像边界内）。
func ScaleWindowsToPixels(wins []WindowRect, logicalW, logicalH, imgW, imgH int) (float64, []WindowRect) {
	scaleX, scaleY := 1.0, 1.0
	if logicalW > 0 && imgW > 0 {
		scaleX = float64(imgW) / float64(logicalW)
	}
	if logicalH > 0 && imgH > 0 {
		scaleY = float64(imgH) / float64(logicalH)
	}
	if scaleX <= 0 || math.IsNaN(scaleX) || math.IsInf(scaleX, 0) {
		scaleX = 1.0
	}
	if scaleY <= 0 || math.IsNaN(scaleY) || math.IsInf(scaleY, 0) {
		scaleY = 1.0
	}
	scale := (scaleX + scaleY) / 2.0
	if len(wins) == 0 {
		return scale, nil
	}
	imgBounds := image.Rect(0, 0, max(0, imgW), max(0, imgH))
	out := make([]WindowRect, 0, len(wins))
	for _, w := range wins {
		scaled := image.Rect(
			int(math.Round(float64(w.Bounds.Min.X)*scaleX)),
			int(math.Round(float64(w.Bounds.Min.Y)*scaleY)),
			int(math.Round(float64(w.Bounds.Max.X)*scaleX)),
			int(math.Round(float64(w.Bounds.Max.Y)*scaleY)),
		)
		if imgW > 0 && imgH > 0 {
			scaled = scaled.Intersect(imgBounds)
		}
		if scaled.Dx() < 16 || scaled.Dy() < 16 {
			continue
		}
		w.Bounds = scaled
		out = append(out, w)
	}
	return scale, out
}

// isInternalOverlayTitle 判断窗口标题是否属于 Plume 自身截屏叠加层，
// 避免枚举桌面窗口时将全屏遮罩或提示浮层误识别为可点击选中的目标窗口。
func isInternalOverlayTitle(title string) bool {
	return title == "Plume Screen Capture" || title == "Plume Overlay Toast"
}
