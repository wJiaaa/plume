// grain.go 预烘焙无偏色单色微噪点磨砂纹理瓦片，并在外圈与对话区按连续 darkMix 平铺叠绘。
// 磨砂质感与首页背景图完全解耦，可独立开关。
package backdrop

import (
	"image"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const grainTileSize = 128

var (
	grainOnce sync.Once
	grainImg  *image.NRGBA
	grainBmp  *ui.Bitmap
)

// GrainTileImage 返回 128x128 确定性无偏色单色微噪点图像（所有像素严格满足 R==G==B）。
func GrainTileImage() *image.NRGBA {
	grainOnce.Do(func() {
		grainImg = buildGrainImage(grainTileSize)
		grainBmp = ui.NewBitmap(grainImg)
	})
	return grainImg
}

// GrainTileBitmap 返回用于 GPU 复用的磨砂微噪点位图。
func GrainTileBitmap() *ui.Bitmap {
	_ = GrainTileImage()
	return grainBmp
}

// buildGrainImage 使用固定种子 SplitMix64 生成高均匀度零偏色单色颗粒（仅黑/白透明微粒）。
func buildGrainImage(size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	var state uint64 = 0x9e3779b97f4a7c15
	next := func() uint64 {
		state += 0x9e3779b97f4a7c15
		z := state
		z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
		z = (z ^ (z >> 27)) * 0x94d049bb133111eb
		return z ^ (z >> 31)
	}
	for y := range size {
		row := y * img.Stride
		for x := range size {
			v := next()
			// 三分位低密度微粒：暗粒(0)与亮粒(255)对称分布，严格保持 R==G==B，绝不引入冷暖色偏。
			var shade, alpha uint8
			switch v & 7 {
			case 0:
				shade = 0
				alpha = uint8(16 + (v>>8)%20)
			case 1:
				shade = 255
				alpha = uint8(16 + (v>>16)%20)
			default:
				shade = 128
				alpha = 0
			}
			i := row + x*4
			img.Pix[i] = shade
			img.Pix[i+1] = shade
			img.Pix[i+2] = shade
			img.Pix[i+3] = alpha
		}
	}
	return img
}

// DrawGrain 在给定矩形内以无偏色单色微噪点平铺叠绘磨砂层；darkMix 在明暗切换期间连续插值。
func DrawGrain(painter *ui.Painter, r ui.Rect, darkMix float32) {
	if painter == nil || r.W <= 0 || r.H <= 0 {
		return
	}
	bmp := GrainTileBitmap()
	if bmp == nil {
		return
	}
	// 浅色微低、深色微增，保证双主题细腻无脏感且明暗过渡平滑。
	alpha := 0.28 + (0.38-0.28)*clamp01f(darkMix)
	tint := style.RGBA(255, 255, 255, alpha)
	tile := float32(grainTileSize)
	painter.Clip(r, 0, func() {
		for y := r.Y; y < r.Y+r.H; y += tile {
			for x := r.X; x < r.X+r.W; x += tile {
				painter.ImageRegion(bmp, ui.Rect{W: tile, H: tile}, ui.Rect{X: x, Y: y, W: tile, H: tile}, ui.ImageOptions{Tint: tint})
			}
		}
	})
}

// DrawEffectOverlay 在原图/动图之上叠绘 scanlines 或 grid 纹理（不重采样原图以完整保留 GIF 动效）。
func DrawEffectOverlay(painter *ui.Painter, r ui.Rect, eff Effect, strength float32, darkMix float32) {
	if painter == nil || r.W <= 0 || r.H <= 0 {
		return
	}
	s := clamp01f(strength)
	// 线条在浅色模式偏暗、深色模式偏亮，由 darkMix 连续插值。
	shade := uint8(24 + (232-24)*clamp01f(darkMix) + 0.5)
	switch eff {
	case EffectScanlines:
		lineCol := style.RGBA(shade, shade, shade, 0.10+0.14*s)
		painter.Clip(r, 0, func() {
			for y := r.Y; y < r.Y+r.H; y += 4 {
				painter.Fill(ui.Rect{X: r.X, Y: y, W: r.W, H: 1}, lineCol, 0)
			}
		})
	case EffectGrid:
		lineCol := style.RGBA(shade, shade, shade, 0.08+0.12*s)
		const step float32 = 24
		painter.Clip(r, 0, func() {
			for x := r.X; x < r.X+r.W; x += step {
				painter.Fill(ui.Rect{X: x, Y: r.Y, W: 1, H: r.H}, lineCol, 0)
			}
			for y := r.Y; y < r.Y+r.H; y += step {
				painter.Fill(ui.Rect{X: r.X, Y: y, W: r.W, H: 1}, lineCol, 0)
			}
		})
	}
}

func clamp01f(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
