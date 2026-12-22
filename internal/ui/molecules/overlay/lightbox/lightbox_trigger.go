// lightbox_trigger.go 提供灯箱源图可见区采集原语（复用 motion.ComputeSeenPart 复刻 Satin seenPart）、
// 1× 自然像素防暴拉居中尺寸与锚定缩放几何计算，以及通用源图点击触发器 Trigger。
package lightbox

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/motion"
)

// CaptureOrigin 从目标缩略图元素与可选祖先滚动视口矩形采集真实可见的源图 Origin。
// 若缩略图已完全滚出 clipViewport，返回空 Origin（灯箱关闭时自动降级原地轻缩淡出，不飞向屏幕外）。
func CaptureOrigin(el ui.Element, clipViewport ui.Rect, radius float32) Origin {
	if !el.Valid() {
		return Origin{}
	}
	return OriginFromRect(el.Bounds(), clipViewport, radius)
}

// OriginFromRect 根据窗口坐标系下的完整矩形与可选滚动容器视口矩形计算带 seenPart 四边裁切的 Origin。
func OriginFromRect(rect, clipViewport ui.Rect, radius float32) Origin {
	if rect.W <= 0 || rect.H <= 0 {
		return Origin{}
	}
	if clipViewport.W <= 0 || clipViewport.H <= 0 {
		return Origin{Rect: rect, Radius: radius}
	}
	_, clip, visible := motion.ComputeSeenPart(toFlightRect(rect), toFlightRect(clipViewport))
	if !visible {
		return Origin{}
	}
	return Origin{
		Rect:   rect,
		Clip:   clip,
		Radius: radius,
	}
}

// ComputeDisplaySize 按自然逻辑尺寸计算灯箱初始展示尺寸与真实适配比例：
// 大图等比缩进视口，小图默认 1:1 清晰居中绝不暴拉发糊（极小图标 < 64px 温和放大至 64px 可读下限）。
func ComputeDisplaySize(pxW, pxH float32, isVector bool, dpr, maxW, maxH float32) (dispW, dispH, fitScale float32) {
	if pxW <= 0 || pxH <= 0 || maxW <= 0 || maxH <= 0 {
		return 0, 0, 1
	}
	natW, natH := pxW, pxH
	if !isVector {
		if dpr < 1 {
			dpr = 1
		}
		natW, natH = pxW/dpr, pxH/dpr
	}
	fitScale = min(float32(1), min(maxW/natW, maxH/natH))
	dispW, dispH = natW*fitScale, natH*fitScale
	const minLongSide float32 = 64
	if longSide := max(dispW, dispH); longSide > 0 && longSide < minLongSide {
		if up := min(minLongSide/longSide, min(maxW/dispW, maxH/dispH)); up > 1 {
			dispW, dispH, fitScale = dispW*up, dispH*up, fitScale*up
		}
	}
	if math.IsNaN(float64(fitScale)) || fitScale <= 0 {
		fitScale = 1
	}
	return dispW, dispH, fitScale
}

func centeredRestRect(winW, winH, dispW, dispH float32) ui.Rect {
	if winW <= 0 || winH <= 0 || dispW <= 0 || dispH <= 0 {
		return ui.Rect{}
	}
	return ui.Rect{
		X: (winW - dispW) * 0.5,
		Y: (winH - dispH) * 0.5,
		W: dispW,
		H: dispH,
	}
}

// scrollZoomFactor 将滚轮/触控板滚动事件转换为单帧缩放比例；
// 忽略触控板松手后的惯性滚动（Momentum）与横向主导的双指划动，避免失控缩放。
func scrollZoomFactor(ev ui.ScrollEvent) (float32, bool) {
	if ev.Momentum || ev.DY == 0 {
		return 1, false
	}
	if ev.Precise && math.Abs(float64(ev.DX)) > math.Abs(float64(ev.DY)) {
		return 1, false
	}
	// 指数映射按 delta 比例缩放：macOS 滚轮一格 DY≈40 DIP → 每格 ≈1.09×；
	// 触控板精确小 DY 高频事件平滑累积无跳档。单事件 factor 夹在 [0.5, 2] 防御异常大 delta。
	factor := float32(math.Exp(float64(-ev.DY) * 0.0022))
	return min(float32(2), max(float32(0.5), factor)), true
}

// anchoredZoomOffset 计算以窗口坐标 (anchorX, anchorY) 为焦点从 oldScale 缩放到 newScale 时的新平移偏移。
// 焦点先钳位到当前图片可见边界内，结果偏移亦钳位在放大后图片溢出范围内，防止在暗幕角落缩放时把图甩出视口。
func anchoredZoomOffset(rest ui.Rect, oldScale, newScale, oldOffX, oldOffY, anchorX, anchorY float32) (float32, float32) {
	if newScale <= 1.01 || oldScale <= 0 || rest.W <= 0 || rest.H <= 0 {
		return 0, 0
	}
	cx0, cy0 := rest.X+rest.W*0.5, rest.Y+rest.H*0.5
	halfW, halfH := rest.W*oldScale*0.5, rest.H*oldScale*0.5
	px := min(oldOffX+halfW, max(oldOffX-halfW, anchorX-cx0))
	py := min(oldOffY+halfH, max(oldOffY-halfH, anchorY-cy0))
	ratio := newScale / oldScale
	newOffX := px - (px-oldOffX)*ratio
	newOffY := py - (py-oldOffY)*ratio
	maxOffX := rest.W * (newScale - 1) * 0.5
	maxOffY := rest.H * (newScale - 1) * 0.5
	return min(maxOffX, max(-maxOffX, newOffX)), min(maxOffY, max(-maxOffY, newOffY))
}

func syncResolvedMediaCache(spec ViewSpec, src ui.ImageSource, rest ui.Rect) {
	if spec.LastSource != nil {
		*spec.LastSource = src
	}
	if spec.LastRest != nil {
		*spec.LastRest = rest
	}
	if spec.Slide != nil && rest.W > 0 && rest.H > 0 {
		spec.Slide.EnsureEntering(rest)
	}
}

// SourceIntrinsicSize 读取 ImageSource 的物理像素或矢量逻辑尺寸并判断是否矢量源。
func SourceIntrinsicSize(src ui.ImageSource) (w, h float32, isVector bool) {
	switch v := src.(type) {
	case *ui.Bitmap:
		if v != nil {
			bw, bh := v.Size()
			return float32(bw), float32(bh), false
		}
	case *ui.SVG:
		if v != nil {
			sw, sh := v.Size()
			return sw, sh, true
		}
	case interface{ Size() (int, int) }:
		bw, bh := v.Size()
		return float32(bw), float32(bh), false
	case interface{ Size() (float32, float32) }:
		sw, sh := v.Size()
		return sw, sh, true
	}
	return 0, 0, false
}

// TriggerSpec 描述通用缩略图点击触发器配置，用于自动采集源图可见矩形并在灯箱视觉接管期间隐藏原图防双影。
type TriggerSpec struct {
	Key          string
	Label        func() string
	Radius       float32
	ClipViewport func() ui.Rect      // 可选祖先滚动视口查询，用于精确计算 seenPart 裁切
	Hidden       func() bool         // 当灯箱视觉接管该缩略图时返回 true，以 Opacity(0) 占位防抖动防双影
	OnOpen       func(origin Origin) // 点击回调，传入精确采集的 Origin
	Children     func()
}

// Trigger 包装缩略图交互区：自动采集 Element.Bounds() 与 seenPart 可见裁切区，并支持灯箱飞行期同帧隐藏防双影。
func Trigger(spec TriggerSpec) ui.Element {
	var el ui.Element
	var extra []s.Attr
	if spec.Hidden != nil {
		extra = append(extra, s.Opacity(func() float32 {
			if spec.Hidden() {
				return 0
			}
			return 1
		}))
	}
	var onClick func()
	if spec.OnOpen != nil {
		onClick = func() {
			var clip ui.Rect
			if spec.ClipViewport != nil {
				clip = spec.ClipViewport()
			}
			spec.OnOpen(CaptureOrigin(el, clip, spec.Radius))
		}
	}
	var children func(primitive.InteractiveState)
	if spec.Children != nil {
		children = func(primitive.InteractiveState) { spec.Children() }
	}
	return primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:          spec.Key,
		Label:        spec.Label,
		Tone:         primitive.ToneBare,
		CustomRadius: spec.Radius,
		ExtraStyle:   extra,
		Ref:          &el,
		OnClick:      onClick,
		Children:     children,
	})
}
