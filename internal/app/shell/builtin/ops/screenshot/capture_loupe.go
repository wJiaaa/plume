// capture_loupe.go 实现对齐旧版 ScreenshotLoupe.tsx 与 screenshot.css 的视觉组件：
// 17×17 像素放大镜（132×132 镜片 + Accent 十字准线与中心格 + 三行读数）、
// 选区外四块挖空压暗、悬停窗口尺寸胶囊与屏幕居中 144×144 毛玻璃确认 Toast。
package screenshot

import (
	"fmt"
	"image"
	"math"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/infra/platform/screencap"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	loupeSpan     = 17
	loupeGlassPx  = float32(132)
	loupeReadoutH = float32(56)
	loupeOffsetPx = float32(18)
)

type overlayToast struct {
	text   string
	detail string
	failed bool
}

// drawCutoutDim 用四块矩形精确挖空 hole 区域并对外部施加半透压暗，保留 hole 内部 100% 原始清晰度。
func drawCutoutDim(painter *ui.Painter, full, hole ui.Rect, dimColor ui.Color) {
	if hole.W <= 0 || hole.H <= 0 {
		painter.Fill(full, dimColor, 0)
		return
	}
	topH := max(float32(0), hole.Y-full.Y)
	if topH > 0 {
		painter.Fill(ui.Rect{X: full.X, Y: full.Y, W: full.W, H: topH}, dimColor, 0)
	}
	bottomY := hole.Y + hole.H
	bottomH := max(float32(0), full.Y+full.H-bottomY)
	if bottomH > 0 {
		painter.Fill(ui.Rect{X: full.X, Y: bottomY, W: full.W, H: bottomH}, dimColor, 0)
	}
	leftW := max(float32(0), hole.X-full.X)
	if leftW > 0 {
		painter.Fill(ui.Rect{X: full.X, Y: hole.Y, W: leftW, H: hole.H}, dimColor, 0)
	}
	rightX := hole.X + hole.W
	rightW := max(float32(0), full.X+full.W-rightX)
	if rightW > 0 {
		painter.Fill(ui.Rect{X: rightX, Y: hole.Y, W: rightW, H: hole.H}, dimColor, 0)
	}
}

// drawWindowSizePill 在悬停窗口顶部居中绘制深色毛玻璃尺寸胶囊（W × H），贴近屏幕上沿时自动落入框内防裁切。
func drawWindowSizePill(painter *ui.Painter, full, winRect ui.Rect) {
	label := fmt.Sprintf("%d × %d", int(math.Round(float64(winRect.W))), int(math.Round(float64(winRect.H))))
	const fs float32 = 11.5
	textW := float32(len([]rune(label))) * 6.5
	pillW := textW + 16
	pillH := float32(22)
	px := winRect.X + (winRect.W-pillW)/2
	px = min(full.X+full.W-pillW-6, max(full.X+6, px))
	py := winRect.Y - 28
	if py < full.Y+6 {
		py = winRect.Y + 6
	}
	pill := ui.Rect{X: px, Y: py, W: pillW, H: pillH}
	painter.Fill(pill, ui.RGBA(0, 0, 0, 0.70), 6)
	painter.Text(px+(pillW-textW)/2, py+4, label, fs, ui.RGB(255, 255, 255))
}

// drawColorLoupe 绘制对齐旧版 ScreenshotLoupe.tsx 的 17×17 像素放大镜与三行读数卡片。
func drawColorLoupe(painter *ui.Painter, bounds ui.Rect, src *image.NRGBA, px, py int, pal theme.Palette, m locales.Messages, copied bool) {
	if painter == nil || src == nil {
		return
	}
	r, g, b, hex, ok := screencap.SampleColor(src, px, py)
	if !ok {
		return
	}
	imgB := src.Bounds()
	ptrX := bounds.X + float32(px)*bounds.W/max(float32(1), float32(imgB.Dx()))
	ptrY := bounds.Y + float32(py)*bounds.H/max(float32(1), float32(imgB.Dy()))

	boxW := loupeGlassPx
	boxH := loupeGlassPx + loupeReadoutH
	lx := ptrX + loupeOffsetPx
	if lx+boxW > bounds.X+bounds.W-8 {
		lx = ptrX - loupeOffsetPx - boxW
	}
	ly := ptrY + loupeOffsetPx
	if ly+boxH > bounds.Y+bounds.H-8 {
		ly = ptrY - loupeOffsetPx - boxH
	}
	lx = max(bounds.X+8, lx)
	ly = max(bounds.Y+8, ly)

	outer := ui.Rect{X: lx, Y: ly, W: boxW, H: boxH}
	painter.Shadow(outer, 8, 0, 8, 28, 0, ui.RGBA(0, 0, 0, 0.45))
	painter.Fill(outer, ui.RGBA(0, 0, 0, 0.80), 8)

	// 17×17 放大镜片区：用外框圆角裁切再以镜片矩形裁切，确保顶部圆角贴合外框、底边与读数区平直无缝。
	glassRect := ui.Rect{X: lx, Y: ly, W: boxW, H: loupeGlassPx}
	cellPx := boxW / float32(loupeSpan)
	half := loupeSpan / 2
	painter.Clip(outer, 8, func() {
		painter.Clip(glassRect, 0, func() {
			painter.Fill(glassRect, ui.RGB(12, 12, 14), 0)
			for dy := -half; dy <= half; dy++ {
				for dx := -half; dx <= half; dx++ {
					cr, cg, cb, _, valid := screencap.SampleColor(src, px+dx, py+dy)
					if !valid {
						continue
					}
					painter.Fill(ui.Rect{
						X: lx + float32(dx+half)*cellPx,
						Y: ly + float32(dy+half)*cellPx,
						W: cellPx + 0.5,
						H: cellPx + 0.5,
					}, ui.RGB(cr, cg, cb), 0)
				}
			}
			// 十字准线与中心像素高亮框
			crossCol := pal.Accent.Alpha(0.90)
			midY := ly + loupeGlassPx/2
			midX := lx + boxW/2
			painter.Fill(ui.Rect{X: lx, Y: midY - 0.5, W: boxW, H: 1}, crossCol, 0)
			painter.Fill(ui.Rect{X: midX - 0.5, Y: ly, W: 1, H: loupeGlassPx}, crossCol, 0)
			center := ui.Rect{
				X: lx + float32(half)*cellPx,
				Y: ly + float32(half)*cellPx,
				W: cellPx, H: cellPx,
			}
			painter.Stroke(center, pal.Accent, 0, 1.2)
		})
	})
	painter.Fill(ui.Rect{X: lx, Y: ly + loupeGlassPx, W: boxW, H: 1}, ui.RGBA(255, 255, 255, 0.12), 0)

	// 底部三行读数：坐标 / 色值 + 10px 色块 / 复制快捷键提示
	ry := ly + loupeGlassPx + 5
	keyCol := ui.RGBA(255, 255, 255, 0.50)
	valCol := ui.RGBA(255, 255, 255, 0.88)
	hintCol := ui.RGBA(255, 255, 255, 0.48)

	coordVal := fmt.Sprintf("%d, %d", px, py)
	painter.Text(lx+8, ry, m.ShotLoupeCoord(), 10.5, keyCol)
	painter.Text(lx+boxW-8-float32(len(coordVal))*5.8, ry, coordVal, 10.5, valCol)

	ry2 := ry + 16
	painter.Text(lx+8, ry2, m.ShotLoupeColor(), 10.5, keyCol)
	hexW := float32(len(hex)) * 6.0
	swatchX := lx + boxW - 8 - hexW - 14
	swatch := ui.Rect{X: swatchX, Y: ry2 + 2, W: 10, H: 10}
	painter.Fill(swatch, ui.RGB(r, g, b), 1.5)
	painter.Stroke(swatch, ui.RGBA(255, 255, 255, 0.30), 1.5, 1)
	painter.Text(swatchX+14, ry2, hex, 10.5, valCol)

	ry3 := ry2 + 17
	hint := copyColorHintText(m, copied)
	hintW := float32(len([]rune(hint))) * 6.2
	painter.Text(lx+max(float32(6), (boxW-hintW)/2), ry3, hint, 10, hintCol)

	painter.Stroke(outer, ui.RGBA(255, 255, 255, 0.25), 8, 1)
}

func copyColorHintText(m locales.Messages, copied bool) string {
	if copied {
		return m.ShotLoupeCopied()
	}
	hint := m.ShotLoupeCopyHint()
	if runtime.GOOS != "darwin" {
		hint = strings.ReplaceAll(hint, "⌘", "Ctrl+")
	}
	return hint
}

// buildPickOverlayLayer 渲染独立于底图的压暗、窗口蓝框/尺寸胶囊与 17×17 放大镜层，
// 对齐旧版 .shot-layer：隐身首帧保持 0 透明度，上屏后按 150ms ease-out 平滑淡入（减少动效时瞬切）。
func buildPickOverlayLayer(c *ui.Context, sess *captureSession, imgB, hoverWinImg image.Rectangle, pal theme.Palette, m locales.Messages, reduced bool) {
	pickLayer := ui.Box(c.Key("shot-pick-layer")).Absolute().Fill().IgnoreInput(true)
	enterAlpha := float32(1)
	if sess.animateEnter && !reduced {
		if !sess.revealed.Load() {
			pickLayer.Jump("shot-enter", 0)
			enterAlpha = 0
		} else {
			enterAlpha = theme.AnimateToOrJump(
				pickLayer,
				"shot-enter",
				1,
				ui.Animation{Duration: 150 * time.Millisecond, Ease: theme.EasePlumeOut},
				false,
			)
		}
	}
	if enterAlpha < 0.999 {
		pickLayer.Opacity(enterAlpha)
	}
	pickLayer.Draw(func(painter *ui.Painter, r ui.Rect) {
		if enterAlpha <= 0.001 {
			return
		}
		drawPickOverlayLayer(painter, r, sess, imgB, hoverWinImg, pal, m)
	})
}

// drawPickOverlayLayer 在独立遮罩层绘制选区/悬停窗口压暗、强调色边框、尺寸胶囊与 17×17 放大镜，
// 供选区进入阶段与底图解耦做 150ms 平滑淡入。
func drawPickOverlayLayer(painter *ui.Painter, r ui.Rect, sess *captureSession, imgB, hoverWinImg image.Rectangle, pal theme.Palette, m locales.Messages) {
	switch {
	case sess.dragging && !sess.selection.Empty():
		selR := imgRectToOverlay(sess.selection, imgB, r)
		drawCutoutDim(painter, r, selR, ui.RGBA(0, 0, 0, 0.30))
		painter.Stroke(ui.Rect{X: selR.X - 1, Y: selR.Y - 1, W: selR.W + 2, H: selR.H + 2}, ui.RGBA(0, 0, 0, 0.35), 0, 1)
		painter.Stroke(selR, pal.Accent, 0, 1)
	case !hoverWinImg.Empty():
		winR := imgRectToOverlay(hoverWinImg, imgB, r)
		drawCutoutDim(painter, r, winR, ui.RGBA(0, 0, 0, 0.30))
		painter.Stroke(winR, pal.Accent, 0, 2)
		drawWindowSizePill(painter, r, winR)
	default:
		painter.Fill(r, ui.RGBA(0, 0, 0, 0.25), 0)
	}
	if !sess.dragging && sess.hasHover {
		drawColorLoupe(painter, r, sess.res.Image, int(sess.hoverX), int(sess.hoverY), pal, m, sess.loupeCopied)
	}
}

// buildOverlayToastCard 在屏幕正中绘制旧版 144×144 深色毛玻璃确认卡（成功为 44px 对勾，失败为自适应警告卡）。
func buildOverlayToastCard(c *ui.Context, toast *overlayToast) {
	if toast == nil {
		return
	}
	ui.Box(c.Key("shot-toast-host")).Absolute().Fill().Center().IgnoreInput(true).Children(func() {
		card := ui.Column(c.Key("shot-toast-card")).Center().Gap(8).Radius(14).
			Background(ui.RGBA(0, 0, 0, 0.75)).Border(1, ui.RGBA(255, 255, 255, 0.14)).
			Shadow(0, 8, 32, 0, ui.RGBA(0, 0, 0, 0.45))
		if toast.failed {
			card.Padding(24, 32).MaxWidth(560)
		} else {
			card.Size(144, 144).Padding(16, 16)
		}
		card.Children(func() {
			ic := icons.Check
			if toast.failed {
				ic = icons.TriangleAlert
			}
			ui.Icon(c, ic).Size(44, 44).TextColor(ui.RGB(255, 255, 255))
			ui.Text(c, toast.text).FontSize(theme.FontBody).FontWeight(theme.WeightMedium).
				TextColor(ui.RGB(255, 255, 255)).TextAlign(ui.Center)
			if strings.TrimSpace(toast.detail) != "" {
				ui.Text(c, toast.detail).FontSize(theme.FontCaption).
					TextColor(ui.RGBA(255, 255, 255, 0.78)).TextAlign(ui.Center)
			}
		})
	})
}
