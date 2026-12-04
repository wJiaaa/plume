// panel_preview_image_view.go 渲染对齐 Electron ImagePane 的交互式图片预览器：
// 14px 透明棋盘格底纹、裁剪直绘防超大离屏纹理、SVG 4096 上限安全回退、小图像素锐化及底部控制栏。
package preview

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	imageCheckerCell      = 7 // 7px 格 = 14px 周期（对齐 Electron .file-image-checker）
	imageCheckerTileSide  = imageCheckerCell * 40
	imageGlideDuration    = 120 * time.Millisecond
	imageSVGDirectMaxPhys = 2048.0 // MyGo drawSVG 硬上限 4096 物理像素；超 2048 或动画期改走缓存位图裁剪直绘
)

var (
	checkerTileOnce sync.Once
	checkerTileBmp  *ui.Bitmap
)

func getCheckerTileBitmap() *ui.Bitmap {
	checkerTileOnce.Do(func() {
		img := image.NewNRGBA(image.Rect(0, 0, imageCheckerTileSide, imageCheckerTileSide))
		white := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
		for y := range imageCheckerTileSide {
			rowOdd := (y / imageCheckerCell) & 1
			for x := range imageCheckerTileSide {
				if ((x/imageCheckerCell)+rowOdd)&1 == 0 {
					img.SetNRGBA(x, y, white)
				}
			}
		}
		checkerTileBmp = ui.NewBitmap(img).Pixelated()
	})
	return checkerTileBmp
}

func drawImageCheckerboard(painter *ui.Painter, r ui.Rect, tint ui.Color) {
	tile := getCheckerTileBitmap()
	if tile == nil || r.W <= 0 || r.H <= 0 || tint.A <= 0 {
		return
	}
	tileSide := float32(imageCheckerTileSide)
	endX, endY := r.X+r.W, r.Y+r.H
	opts := ui.ImageOptions{Tint: tint}
	for y := r.Y; y < endY; y += tileSide {
		h := min(tileSide, endY-y)
		for x := r.X; x < endX; x += tileSide {
			w := min(tileSide, endX-x)
			painter.ImageRegion(tile, ui.Rect{W: w, H: h}, ui.Rect{X: x, Y: y, W: w, H: h}, opts)
		}
	}
}

func (a *view) buildImagePreviewPane(c *ui.Context, tab *state.PanelTab, st *state.PreviewPanelState, p theme.Palette) {
	iv := &st.ImgView
	if st.Bitmap == nil && iv.SVG == nil {
		return
	}

	bounds := st.ImgViewportHandle.Bounds(c)
	viewW, viewH := bounds.W, bounds.H
	needsConverge := viewW <= 0 || viewH <= 0
	if needsConverge {
		// 首帧布局尚未落定前先估算尺寸，并请求下一帧立即按真实 Bounds 收敛。
		winW, winH := c.Size()
		viewW = max(float32(240), winW*0.45)
		viewH = max(float32(200), winH-110)
		c.AnimationFrame()
	}
	resized := math.Abs(float64(viewW-iv.LastViewW)) > 0.5 || math.Abs(float64(viewH-iv.LastViewH)) > 0.5
	iv.LastViewW, iv.LastViewH = viewW, viewH
	iv.FittedScale = computeImageFitScale(viewW, viewH, st.ImgW, st.ImgH)
	if resized {
		if !iv.HasCustomScale {
			// 面板拖宽拖窄时适应倍率即时跟随，不触发滞后滑行。
			iv.Gliding = false
		} else {
			clampImageOffset(iv, st.ImgW, st.ImgH)
		}
	}

	effective := effectiveImageScale(iv)
	if effective >= imagePixelatedMinScale && !st.ImgScaled && st.Bitmap != nil && iv.SVG == nil {
		a.maybeStartPixelatedDecode(st)
	}

	ui.Column(c.Key(fmt.Sprintf("prev-img-wrap-%d", tab.Id))).Grow(1).MinHeight(0).FillWidth().Children(func() {
		viewport := ui.Box(c.Key(fmt.Sprintf("prev-img-stage-%d-%d", tab.Id, st.ContentGen))).
			Grow(1).MinHeight(0).FillWidth().Clip().Bind(&st.ImgViewportHandle)

		switch {
		case iv.Dragging:
			viewport.Cursor(ui.CursorGrabbing)
		case canPanImage(iv, st.ImgW, st.ImgH):
			viewport.Cursor(ui.CursorGrab)
		default:
			viewport.Cursor(ui.CursorDefault)
		}

		// 平滑过渡（对齐 Electron 120ms linear）与减弱动效瞬切（严禁零值 ui.Animation{}）。
		var shownScale, shownOffX, shownOffY float32
		if iv.Gliding && !iv.Dragging && !a.ReduceMotion(c) {
			anim := ui.Animation{Duration: imageGlideDuration, Ease: ui.Linear}
			shownScale = viewport.AnimateTo("img-scale", effective, anim)
			shownOffX = viewport.AnimateTo("img-ox", iv.OffsetX, anim)
			shownOffY = viewport.AnimateTo("img-oy", iv.OffsetY, anim)
		} else {
			shownScale = viewport.Jump("img-scale", effective)
			shownOffX = viewport.Jump("img-ox", iv.OffsetX)
			shownOffY = viewport.Jump("img-oy", iv.OffsetY)
		}
		animatingScale := math.Abs(float64(shownScale-effective)) > 1e-4

		checkerTint := p.Ink.Alpha(0.06)
		activeBmp := st.Bitmap
		if shownScale >= imagePixelatedMinScale && iv.PixelatedBmp != nil {
			activeBmp = iv.PixelatedBmp
		}
		svgSrc := iv.SVG
		imgW, imgH := st.ImgW, st.ImgH
		hasCustom := iv.HasCustomScale
		lastW, lastH := iv.LastViewW, iv.LastViewH
		svc := c.Services()

		viewport.Draw(func(painter *ui.Painter, r ui.Rect) {
			drawImageCheckerboard(painter, r, checkerTint)
			drawScale := shownScale
			drawOffX, drawOffY := shownOffX, shownOffY
			// 首帧或窗口尺寸刚突变（如一键全屏、拖拽调高、独立窗缩放）时，按真实画布尺寸即时拟合，
			// 并通过 Services.Invalidate 触发下帧完整视图重建以同步底栏百分比与 LastViewW/H（严禁 painter.AnimationFrame 仅重绘旧树导致死循环）。
			if r.W > 0 && r.H > 0 && (math.Abs(float64(r.W-lastW)) > 0.5 || math.Abs(float64(r.H-lastH)) > 0.5) {
				svc.Invalidate()
				if !hasCustom {
					drawScale = computeImageFitScale(r.W, r.H, imgW, imgH)
					drawOffX, drawOffY = 0, 0
				}
			}
			if svgSrc != nil && imgW > 0 && imgH > 0 {
				drawW := float32(imgW) * drawScale
				drawH := float32(imgH) * drawScale
				physScale := max(float32(1), painter.Scale())
				useDirectSVG := !animatingScale && drawW*physScale <= imageSVGDirectMaxPhys && drawH*physScale <= imageSVGDirectMaxPhys
				if useDirectSVG || activeBmp == nil {
					dst := ui.Rect{
						X: r.X + r.W/2 + drawOffX - drawW/2,
						Y: r.Y + r.H/2 + drawOffY - drawH/2,
						W: drawW,
						H: drawH,
					}
					painter.Clip(r, 0, func() {
						painter.Image(svgSrc, dst, ui.Contain)
					})
					return
				}
			}
			if activeBmp != nil {
				bmpW, bmpH := activeBmp.Size()
				if src, dst, ok := computeVisibleImageDraw(r, imgW, imgH, bmpW, bmpH, drawScale, drawOffX, drawOffY); ok {
					painter.ImageRegion(activeBmp, src, dst, ui.ImageOptions{})
				}
			}
		})

		viewport.HandleInput(func(ev ui.InputEvent) bool {
			return handleImageViewportInput(iv, st.ImgW, st.ImgH, ev)
		})

		a.buildImageControlBar(c, tab, st, effective, p)
	})
}

func (a *view) buildImageControlBar(c *ui.Context, tab *state.PanelTab, st *state.PreviewPanelState, effective float32, p theme.Palette) {
	m := locales.In(c.Locale())
	iv := &st.ImgView
	pctText := fmt.Sprintf("%d%%", int(math.Round(float64(effective)*100)))

	ui.Row(c.Key(fmt.Sprintf("prev-img-bar-%d", tab.Id))).Shrink(0).FillWidth().Padding(6, 8).Gap(4).
		AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
		ctrlBtn := func(suffix string, ic *ui.SVG, label string, onClick func()) {
			kit.IconButton(c, p, kit.IconButtonSpec{
				Key:        fmt.Sprintf("prev-img-%s-%d", suffix, tab.Id),
				Icon:       ic,
				Label:      label,
				Tooltip:    label,
				Size:       20,
				IconSize:   12,
				Radius:     p.RSM,
				ShrinkZero: true,
				OnClick:    onClick,
			})
		}

		ctrlBtn("zoom-out", icons.Minus, m.LightboxZoomOutLabel(), func() {
			zoomImageAt(iv, 1.0/imageZoomStep, iv.LastViewW, iv.LastViewH, 0, 0, false, true, st.ImgW, st.ImgH)
		})
		ctrlBtn("zoom-in", icons.Plus, m.LightboxZoomInLabel(), func() {
			zoomImageAt(iv, imageZoomStep, iv.LastViewW, iv.LastViewH, 0, 0, false, true, st.ImgW, st.ImgH)
		})
		ctrlBtn("actual", icons.Maximize2, m.PreviewImageActualSize(), func() {
			from := effectiveImageScale(iv)
			zoomImageAt(iv, 1.0/from, iv.LastViewW, iv.LastViewH, 0, 0, false, true, st.ImgW, st.ImgH)
		})
		ctrlBtn("fit", icons.RotateCcw, m.LightboxZoomFitLabel(), func() {
			resetImageFit(iv)
		})

		ui.Text(c, pctText).FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum").Padding(0, 0, 0, 4).SingleLine().Shrink(0)
		ui.Spacer(c).MinWidth(8)

		if st.ImgW > 0 && st.ImgH > 0 {
			dimText := fmt.Sprintf("%d × %d", st.ImgW, st.ImgH)
			if st.ImgScaled {
				dimText = m.PreviewImageScaledMeta(st.ImgW, st.ImgH)
			}
			ui.Text(c, dimText).FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum").
				Tooltip(dimText).SingleLine().Shrink(1).MinWidth(0)
		}
	})
}
