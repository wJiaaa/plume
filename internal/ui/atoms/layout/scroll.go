// scroll.go 提供全站统一滚动条样式、兼容委托竖向滑块入口以及滚动区上下/横向边缘渐隐原语。
package layout

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

var easeOut = ui.CubicBezier(0.22, 1, 0.36, 1)

// ScrollbarStyle 返回标准 4px 细滚动条样式（轨道 8px，悬停/拖动时清晰显出）。
func ScrollbarStyle(p theme.Palette) ui.ScrollbarStyle {
	return ui.ScrollbarStyle{
		TrackWidth: 8,
		ThumbWidth: 4,
		MinLength:  28,
		Thumb:      p.InkFaint.Alpha(0.5),
		Hover:      p.InkFaint.Alpha(0.85),
		Active:     p.InkFaint.Alpha(0.85),
	}
}

// SubtleScrollbarStyle 返回更克制的细滚动条样式，供浮层列表、侧栏与横向滚动区域复用。
func SubtleScrollbarStyle(p theme.Palette, trackWidth float32) ui.ScrollbarStyle {
	if trackWidth <= 0 {
		trackWidth = 8
	}
	return ui.ScrollbarStyle{
		TrackWidth: trackWidth,
		ThumbWidth: 4,
		MinLength:  24,
		Thumb:      p.Ink.Alpha(0.18),
		Hover:      p.Ink.Alpha(0.36),
		Active:     p.Ink.Alpha(0.50),
	}
}

// VerticalScrollThumb 委托独立 OverlayScrollbar 组件绘制 4px→6px 悬停加宽、滚时淡入淡出的统一竖向滑块。
func VerticalScrollThumb[V motion.Float32Value, H ui.BoolValue](key string, st *ui.ScrollState, viewH V, hostHovered H) {
	readVH, _, _ := motion.Float32ValueReader(viewH)
	readHov, _, _ := motion.BoolValueReader(hostHovered)
	OverlayScrollbar(OverlayScrollbarSpec{
		Key:         key,
		State:       st,
		ViewHeight:  readVH,
		HostHovered: readHov,
	})
}

// EdgeFadeGradient 返回 8 段 ease-out 边缘渐隐梯度（angle=180 顶缘向下、0 底缘向上、90 左缘向右、270 右缘向左）。
func EdgeFadeGradient(base s.Color, angle float32) ui.LinearGradient {
	return ui.LinearGradient{
		Angle: angle,
		Stops: []ui.GradientStop{
			{Color: base.Alpha(1.00), At: 0.00},
			{Color: base.Alpha(0.94), At: 0.12},
			{Color: base.Alpha(0.81), At: 0.26},
			{Color: base.Alpha(0.62), At: 0.41},
			{Color: base.Alpha(0.40), At: 0.57},
			{Color: base.Alpha(0.20), At: 0.72},
			{Color: base.Alpha(0.06), At: 0.86},
			{Color: base.Alpha(0.00), At: 1.00},
		},
	}
}

func renderEdgeFadeStrip[V ui.BoolValue, H motion.Float32Value](key string, bgFn func() s.Color, angle float32, fadeH H, show V, atTop bool, reducedFn func() bool) {
	readShow, staticShow, isStatic := motion.BoolValueReader(show)
	readH, staticH, hStatic := motion.Float32ValueReader(fadeH)
	posAttr := s.Bottom(0)
	if atTop {
		posAttr = s.Top(0)
	}
	heightAttr := func() s.Attr {
		if hStatic {
			h := staticH
			if h <= 0 {
				h = 26
			}
			return s.Height(h)
		}
		return s.Height(func() s.Length {
			h := readH()
			if h <= 0 {
				h = 26
			}
			return s.Px(h)
		})
	}()
	paintFade := func(el ui.Element) {
		el.Draw(func(painter *ui.Painter, r ui.Rect) {
			col := ui.Untrack(bgFn)
			if col.IsSet() && col.A > 0 {
				painter.FillGradient(r, EdgeFadeGradient(col, angle), 0)
			}
		})
		theme.RepaintOnTheme(el)
	}
	if isStatic {
		if !staticShow {
			return
		}
		el := ui.Box().Key(key).Style(
			s.Position(s.Absolute), posAttr, s.Left(0), s.Right(0), heightAttr, s.ZIndex(20),
		).IgnoreInput(true)
		paintFade(el)
		return
	}
	fadeAnim := ui.Animation{Duration: 140 * time.Millisecond, Ease: easeOut, NonMotion: true}
	alpha := theme.AnimateToOrJump(func() float32 {
		if readShow() {
			return 1
		}
		return 0
	}, fadeAnim, reducedFn)
	ui.Show(func() bool { return alpha.Get() > 0.004 }, func() {
		el := ui.Box().Key(key).Style(
			s.Position(s.Absolute), posAttr, s.Left(0), s.Right(0), heightAttr, s.ZIndex(20),
			ui.LiveOpacity(alpha),
		).IgnoreInput(true)
		paintFade(el)
	})
}

// VerticalEdgeFade 在滚动容器上下边界绘制纯 GPU 8 段 ease-out 虚化渐隐遮罩，
// 通过 140ms 平滑淡入淡出避免刚滚动 1px 时突兀闪现，全程 IgnoreInput(true) 零输入拦截。
func VerticalEdgeFade[T, B ui.BoolValue](key string, bg s.Color, fadeH float32, showTop T, showBottom B) {
	if !bg.IsSet() || bg.A == 0 {
		return
	}
	VerticalEdgeFadeDynamic(key, func() s.Color { return bg }, fadeH, showTop, showBottom)
}

// VerticalEdgeFadeDynamic 支持响应式渐隐底色、动态高度与动态减弱动效判定，避免首帧高度或主题色冻结。
func VerticalEdgeFadeDynamic[T, B ui.BoolValue, H motion.Float32Value](key string, bgFn func() s.Color, fadeH H, showTop T, showBottom B) {
	if bgFn == nil {
		return
	}
	reducedFn := theme.Reduced()
	renderEdgeFadeStrip(key+"-fade-top", bgFn, 180, fadeH, showTop, true, reducedFn)
	renderEdgeFadeStrip(key+"-fade-bot", bgFn, 0, fadeH, showBottom, false, reducedFn)
}

// BottomEdgeFadeMode 选择滚动区底部边缘渐隐的高度算法档位。
type BottomEdgeFadeMode uint8

const (
	// BottomEdgeFadeCompact 使用紧凑档位：min(26, 距底)。
	BottomEdgeFadeCompact BottomEdgeFadeMode = iota
	// BottomEdgeFadeDeep 使用主对话浮动输入框档位：min(72, 24 + 距底*0.75)。
	BottomEdgeFadeDeep
)

// ScrollEdgeFadeInput 描述单帧计算上下边缘渐隐高度所需的滚动几何与模式参数。
type ScrollEdgeFadeInput struct {
	ScrollOffset   float32
	ContentBelow   float32
	AtEnd          bool
	SuppressBottom bool
	Mode           BottomEdgeFadeMode
	// DockHeight > 24 时在底部渐隐下方补 DockHeight-6 实底（仅主对话浮动输入框使用）。
	DockHeight float32
}

// ScrollEdgeFadeMetrics 是单帧计算出的滚动区上下边缘渐隐与底部实底高度（px）。
type ScrollEdgeFadeMetrics struct {
	Top         float32
	BottomFade  float32
	BottomSolid float32
}

// Bottom 返回底部渐隐与实底相加的总占位高度（px）。
func (m ScrollEdgeFadeMetrics) Bottom() float32 {
	return m.BottomFade + m.BottomSolid
}

// ComputeScrollEdgeFade 计算滚动区上下边缘渐隐与底部实底高度（对齐主对话既有算法）。
func ComputeScrollEdgeFade(in ScrollEdgeFadeInput) ScrollEdgeFadeMetrics {
	var out ScrollEdgeFadeMetrics
	if in.ScrollOffset > 0.5 {
		out.Top = float32(math.Round(float64(min(20, in.ScrollOffset))))
	}
	distance := max(0, in.ContentBelow)
	away := !in.AtEnd && distance > 1 && !in.SuppressBottom
	if in.DockHeight > 24 {
		out.BottomSolid = float32(math.Round(float64(in.DockHeight - 6)))
	}
	if away {
		if in.Mode == BottomEdgeFadeDeep {
			out.BottomFade = float32(math.Round(float64(min(72, 24+distance*0.75))))
		} else {
			out.BottomFade = float32(math.Round(float64(min(26, distance))))
		}
	}
	return out
}

// ScrollEdgeFadeSpec 描述滚动区上下 GPU 边缘渐隐层的绑定参数。
// 调用方通过回调注入自身特有的距底估算、到端判定、临时抑制与底栏高度；未填回调取安全默认值。
type ScrollEdgeFadeSpec struct {
	// Key 是两层渐隐节点的键前缀，节点键分别为 <Key>-edge-fade-top 和 <Key>-edge-fade-bot。
	Key string
	// ScrollOffset 返回顶部已滚出视口的距离（px）。
	ScrollOffset func() float32
	// ContentBelow 返回视口底边以下剩余内容的距离（px）。
	ContentBelow func() float32
	// AtEnd 报告是否已停在最底端；为 nil 时仅按 ContentBelow 与 SuppressBottom 判定。
	AtEnd func() bool
	// SuppressBottom 报告是否临时抑制底部渐隐（例如锚点滑行期间）；可为 nil。
	SuppressBottom func() bool
	// BottomMode 返回底部渐隐高度档位；为 nil 时默认 BottomEdgeFadeCompact。
	BottomMode func() BottomEdgeFadeMode
	// DockHeight 返回浮动底栏高度；为 nil 或 <= 24 时不补实底。
	DockHeight func() float32
	// BaseColor 返回渐隐目标底色；为 nil 时默认使用 theme.Reader().Peek().Shell。
	BaseColor func() s.Color
}

// BuildScrollEdgeFades 在滚动区父容器的上下边界绘制 GPU 渐变边缘渐隐（ZIndex=10、IgnoreInput）。
// 必须挂载在与滚动区同尺寸且作为其兄弟节点的定位容器内，避免渐隐盖住顶栏或拦截鼠标事件。
func BuildScrollEdgeFades(spec ScrollEdgeFadeSpec) {
	pal := theme.Reader()
	readBase := spec.BaseColor
	if readBase == nil {
		readBase = func() s.Color { return pal.Peek().Shell }
	}
	topHeight := ui.NewMemo(func() float32 {
		var offset float32
		if spec.ScrollOffset != nil {
			offset = spec.ScrollOffset()
		}
		return ComputeScrollEdgeFade(ScrollEdgeFadeInput{ScrollOffset: offset}).Top
	})
	ui.Show(func() bool { return topHeight.Get() > 0.5 }, func() {
		topBox := ui.Box().Key(spec.Key+"-edge-fade-top").Style(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.ZIndex(10),
			s.Height(func() s.Length { return s.Px(topHeight.Get()) }),
		).IgnoreInput(true)
		topBox.Draw(func(painter *ui.Painter, rect ui.Rect) {
			painter.FillGradient(rect, EdgeFadeGradient(ui.Untrack(readBase), 180), 0)
		})
		theme.RepaintOn(topBox, pal)
	})

	bottom := ui.NewMemo(func() ScrollEdgeFadeMetrics {
		in := ScrollEdgeFadeInput{}
		if spec.ContentBelow != nil {
			in.ContentBelow = spec.ContentBelow()
		}
		if spec.SuppressBottom != nil {
			in.SuppressBottom = spec.SuppressBottom()
		}
		if spec.AtEnd != nil {
			in.AtEnd = spec.AtEnd()
		}
		if spec.BottomMode != nil {
			in.Mode = spec.BottomMode()
		}
		if spec.DockHeight != nil {
			in.DockHeight = spec.DockHeight()
		}
		return ComputeScrollEdgeFade(in)
	})
	bottomHeight := func() float32 { return bottom.Get().Bottom() }
	ui.Show(func() bool { return bottomHeight() > 0.5 }, func() {
		bottomBox := ui.Box().Key(spec.Key+"-edge-fade-bot").Style(
			s.Position(s.Absolute), s.Bottom(0), s.Left(0), s.Right(0), s.ZIndex(10),
			s.Height(func() s.Length { return s.Px(bottomHeight()) }),
		).IgnoreInput(true)
		bottomBox.Draw(func(painter *ui.Painter, rect ui.Rect) {
			base := ui.Untrack(readBase)
			fadeHeight := min(rect.H, bottom.Peek().BottomFade)
			if fadeHeight > 0.5 {
				painter.FillGradient(ui.Rect{X: rect.X, Y: rect.Y, W: rect.W, H: fadeHeight}, EdgeFadeGradient(base, 0), 0)
			}
			if solidHeight := rect.H - fadeHeight; solidHeight > 0.5 {
				painter.Fill(ui.Rect{X: rect.X, Y: rect.Y + fadeHeight, W: rect.W, H: solidHeight}, base, 0)
			}
		})
		ui.Watch(bottom.Get, func(_, _ ScrollEdgeFadeMetrics) { bottomBox.Repaint() })
		theme.RepaintOn(bottomBox, pal)
	})
}

// HorizontalEdgeFade 在不透明背景横向滚动容器左右边界绘制纯 GPU 8 段 ease-out 渐隐条，
// 零 Element.Mask（杜绝 CPU ClipMask 与 Metal waitLast() 停顿），全程 IgnoreInput(true)。
func HorizontalEdgeFade[L, R motion.Float32Value](key string, bg s.Color, leftW L, rightW R) {
	if !bg.IsSet() || bg.A == 0 {
		return
	}
	readL, staticL, lStatic := motion.Float32ValueReader(leftW)
	readR, staticR, rStatic := motion.Float32ValueReader(rightW)
	paintSide := func(sideKey string, angle float32, atLeft bool, read func() float32, staticV float32, isStatic bool) {
		grad := EdgeFadeGradient(bg, angle)
		posAttr := s.Right(0)
		if atLeft {
			posAttr = s.Left(0)
		}
		if isStatic {
			if staticV <= 0.5 {
				return
			}
			ui.Box().Key(sideKey).Style(
				s.Position(s.Absolute), posAttr, s.Top(0), s.Bottom(0), s.Width(staticV), s.ZIndex(10),
			).IgnoreInput(true).Draw(func(painter *ui.Painter, r ui.Rect) {
				painter.FillGradient(r, grad, 0)
			})
			return
		}
		ui.Show(func() bool { return read() > 0.5 }, func() {
			ui.Box().Key(sideKey).Style(
				s.Position(s.Absolute), posAttr, s.Top(0), s.Bottom(0),
				s.Width(func() s.Length { return s.Px(max(float32(0), read())) }), s.ZIndex(10),
			).IgnoreInput(true).Draw(func(painter *ui.Painter, r ui.Rect) {
				painter.FillGradient(r, grad, 0)
			})
		})
	}
	paintSide(key+"-fade-left", 90, true, readL, staticL, lStatic)
	paintSide(key+"-fade-right", 270, false, readR, staticR, rStatic)
}

type overlayBarMetrics struct {
	viewH    float32
	trackH   float32
	thumbTop float32
	thumbH   float32
	travel   float32
	grabTop  float32
	grabH    float32
	downTop  float32
	downH    float32
	hasUp    bool
	hasDown  bool
}

func computeOverlayBarMetrics(viewH, topInset, bottomInset, scrollY, maxY, overscroll float32) overlayBarMetrics {
	trackH := max(float32(0), viewH-topInset-bottomInset)
	if trackH <= overlayBarMinSquish+4 || maxY <= 1 {
		return overlayBarMetrics{viewH: viewH, trackH: trackH}
	}
	baseThumbH := max(overlayBarMinThumb, trackH*(viewH/(maxY+viewH)))
	if baseThumbH > trackH {
		baseThumbH = trackH
	}
	thumbH := baseThumbH
	overAbs := abs32(overscroll)
	if overAbs > 0.5 {
		shrink := float32(1) / (1 + (overAbs-0.5)/(max(viewH, 120)*0.45))
		thumbH = max(overlayBarMinSquish, baseThumbH*shrink)
	}
	travel := max(float32(0), trackH-thumbH)
	var thumbTop float32
	switch {
	case overscroll <= -0.5:
		thumbTop = 0
	case overscroll >= 0.5:
		thumbTop = travel
	case maxY > 0:
		thumbTop = travel * min(float32(1), max(float32(0), scrollY/maxY))
	}
	thumbTop = float32(math.Round(float64(thumbTop)*2) / 2)
	thumbH = float32(math.Round(float64(thumbH)*2) / 2)

	grabTop := max(float32(0), thumbTop-4)
	grabH := min(trackH-grabTop, thumbH+8)
	downTop := grabTop + grabH
	downH := trackH - downTop
	return overlayBarMetrics{
		viewH: viewH, trackH: trackH, thumbTop: thumbTop, thumbH: thumbH, travel: travel,
		grabTop: grabTop, grabH: grabH, downTop: downTop, downH: downH,
		hasUp: grabTop >= 8, hasDown: downH >= 8,
	}
}

func computeDraggedBarMetrics(viewH, topInset, bottomInset, thumbTop, thumbH, travel float32) overlayBarMetrics {
	trackH := max(float32(0), viewH-topInset-bottomInset)
	return buildOverlayBarMetrics(viewH, trackH, min(travel, max(float32(0), thumbTop)), min(trackH, max(float32(0), thumbH)), travel)
}

func buildOverlayBarMetrics(viewH, trackH, thumbTop, thumbH, travel float32) overlayBarMetrics {
	top := float32(math.Round(float64(min(travel, max(float32(0), thumbTop)))*2) / 2)
	h := float32(math.Round(float64(min(trackH, max(float32(0), thumbH)))*2) / 2)
	grabTop := max(float32(0), top-4)
	grabH := min(trackH-grabTop, h+8)
	downTop := grabTop + grabH
	downH := trackH - downTop
	return overlayBarMetrics{
		viewH: viewH, trackH: trackH, thumbTop: top, thumbH: h, travel: travel,
		grabTop: grabTop, grabH: grabH, downTop: downTop, downH: downH,
		hasUp: grabTop >= 8, hasDown: downH >= 8,
	}
}
