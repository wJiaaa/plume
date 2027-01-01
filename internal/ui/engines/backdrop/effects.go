// Package backdrop 提供零业务依赖的首页背景图 7 滤镜离屏烘焙引擎与无偏色微噪点磨砂纹理渲染。
// 属于 L2 UI 引擎层（internal/ui/engines/backdrop），仅依赖标准库、x/image 与 MyGo ui。
// effects.go 实现 dither、ascii、halftone、haze 的纯 Go 离屏位图烘焙，以及 scanlines/grid 保动效判定。
package backdrop

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// Fit 控制背景图的铺放方式（与领域层取值保持一致，零跨层依赖）。
type Fit string

const (
	FitCover Fit = "cover"
	FitTile  Fit = "tile"
)

// Effect 枚举 7 种背景滤镜模式。
type Effect string

const (
	EffectNone      Effect = "none"
	EffectDither    Effect = "dither"
	EffectASCII     Effect = "ascii"
	EffectHalftone  Effect = "halftone"
	EffectScanlines Effect = "scanlines"
	EffectGrid      Effect = "grid"
	EffectHaze      Effect = "haze"
)

const (
	maxBakeSide          = 1280
	maxStaticImagePixels = 64 << 20 // 与 mygo ui.DecodeBitmap 的 64Mi 像素上限保持一致（256MiB RGBA）。
)

// PreservesAnimation 报告该滤镜是否保持原图/GIF 不重采样（通过上层叠加纹理实现滤镜）。
func PreservesAnimation(eff Effect) bool {
	switch eff {
	case EffectNone, EffectScanlines, EffectGrid:
		return true
	default:
		return false
	}
}

// DecodeStaticImage 将 PNG/JPEG/GIF/WebP 字节解码为标准 image.Image，
// 并与 mygo ui.DecodeBitmap 对齐执行 64Mi 像素上限、WebP 未压缩 ALPH 截断头校验与有损 WebP 色度平面拉宽（widenPlanes）。
func DecodeStaticImage(raw []byte) (image.Image, string, error) {
	if cfg, format, err := image.DecodeConfig(bytes.NewReader(raw)); err == nil {
		if cfg.Width <= 0 || cfg.Height <= 0 ||
			uint64(cfg.Width) > maxStaticImagePixels ||
			uint64(cfg.Height) > maxStaticImagePixels ||
			uint64(cfg.Width)*uint64(cfg.Height) > maxStaticImagePixels {
			return nil, format, fmt.Errorf("backdrop: %dx%d pixels exceeds limit", cfg.Width, cfg.Height)
		}
		if format == "webp" && webpTooShort(raw, cfg.Width, cfg.Height) {
			return nil, format, io.ErrUnexpectedEOF
		}
	}
	img, format, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, format, err
	}
	if format == "webp" {
		switch m := img.(type) {
		case *image.YCbCr:
			widenPlanes(m)
		case *image.NYCbCrA:
			widenPlanes(&m.YCbCr)
		}
	}
	return img, format, nil
}

// webpTooShort 拦截声明大画布但未压缩 ALPH 块实际字节不足的截断 WebP，避免 x/image/webp 预先分配巨额内存。
func webpTooShort(data []byte, w, h int) bool {
	if len(data) < 12 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return false
	}
	for i := 12; i+8 <= len(data); {
		id := string(data[i : i+4])
		n := uint64(binary.LittleEndian.Uint32(data[i+4 : i+8]))
		start := i + 8
		if id == "ALPH" {
			if start >= len(data) || data[start]&0x03 != 0 {
				return false
			}
			return uint64(len(data)-(start+1)) < uint64(w)*uint64(h)
		}
		step := n + (n & 1)
		if step > uint64(len(data)-start) {
			return false
		}
		i = start + int(step)
	}
	return false
}

// widenPlanes 将 golang.org/x/image/webp 输出的视频范围 YCbCr（16–235 / 16–240）拉伸回全范围 0–255，
// 修复有损 WebP 纯白发灰问题（golang/go#40173）。
func widenPlanes(m *image.YCbCr) {
	var luma, chroma [256]byte
	for i := range 256 {
		luma[i] = byte(max(0, min(math.Round(float64(i-16)*255/219), 255)))
		chroma[i] = byte(max(0, min(math.Round(128+float64(i-128)*255/224), 255)))
	}
	for i, v := range m.Y {
		m.Y[i] = luma[v]
	}
	for i, v := range m.Cb {
		m.Cb[i] = chroma[v]
	}
	for i, v := range m.Cr {
		m.Cr[i] = chroma[v]
	}
}

// BakeEffect 对输入图像执行纯 Go 离屏滤镜烘焙，返回新分配的 *image.NRGBA。
// 对于 PreservesAnimation(eff)==true 的模式仅返回规范化副本，不会破坏原图结构。
func BakeEffect(src image.Image, eff Effect) *image.NRGBA {
	if src == nil {
		return nil
	}
	base := normalizeForBake(src, maxBakeSide)
	switch eff {
	case EffectDither:
		return bakeDither(base)
	case EffectASCII:
		return bakeASCII(base)
	case EffectHalftone:
		return bakeHalftone(base)
	case EffectHaze:
		return bakeHaze(base, 10)
	default:
		return base
	}
}

func normalizeForBake(src image.Image, maxSide int) *image.NRGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return image.NewNRGBA(image.Rect(0, 0, 1, 1))
	}
	dstW, dstH := w, h
	if maxSide > 0 && (w > maxSide || h > maxSide) {
		if w >= h {
			dstW = maxSide
			dstH = max(1, h*maxSide/w)
		} else {
			dstH = maxSide
			dstW = max(1, w*maxSide/h)
		}
	}
	out := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	if dstW == w && dstH == h {
		draw.Draw(out, out.Bounds(), src, b.Min, draw.Src)
		return out
	}
	draw.BiLinear.Scale(out, out.Bounds(), src, b, draw.Src, nil)
	return out
}

func luma(r, g, b uint8) float64 {
	return (0.299*float64(r) + 0.587*float64(g) + 0.114*float64(b)) / 255.0
}

// 4x4 Bayer 有序抖动阈值矩阵（值域 [0, 1)）。
var bayer4 = [4][4]float64{
	{0.0 / 16.0, 8.0 / 16.0, 2.0 / 16.0, 10.0 / 16.0},
	{12.0 / 16.0, 4.0 / 16.0, 14.0 / 16.0, 6.0 / 16.0},
	{3.0 / 16.0, 11.0 / 16.0, 1.0 / 16.0, 9.0 / 16.0},
	{15.0 / 16.0, 7.0 / 16.0, 13.0 / 16.0, 5.0 / 16.0},
}

// bakeDither 以 4x4 Bayer 有序抖动生成克制的颗粒质感单色阶位图。
func bakeDither(src *image.NRGBA) *image.NRGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	const levels = 3.0 // 4 阶柔和单色抖动，保留层次又不刺眼
	for y := range h {
		sRow := y * src.Stride
		dRow := y * out.Stride
		for x := range w {
			si := sRow + x*4
			a := src.Pix[si+3]
			lum := luma(src.Pix[si], src.Pix[si+1], src.Pix[si+2])
			th := bayer4[y&3][x&3] - 0.5
			q := math.Floor(clamp01(lum+th/levels)*levels+0.5) / levels
			// 将原色与抖动灰度做 35%/65% 融合，既体现像素抖动又保氛围色调
			r := uint8(clamp01(float64(src.Pix[si])/255.0*0.35+q*0.65)*255 + 0.5)
			g := uint8(clamp01(float64(src.Pix[si+1])/255.0*0.35+q*0.65)*255 + 0.5)
			bl := uint8(clamp01(float64(src.Pix[si+2])/255.0*0.35+q*0.65)*255 + 0.5)
			di := dRow + x*4
			out.Pix[di], out.Pix[di+1], out.Pix[di+2], out.Pix[di+3] = r, g, bl, a
		}
	}
	return out
}

// 5x7 极简 ASCII 亮度阶梯点阵（从稀疏到密集共 8 阶）。
var asciiGlyphs = [8][7]uint8{
	{0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}, // ' '
	{0x00, 0x00, 0x00, 0x00, 0x00, 0x04, 0x00}, // '.'
	{0x00, 0x04, 0x00, 0x00, 0x00, 0x04, 0x00}, // ':'
	{0x00, 0x00, 0x00, 0x0E, 0x00, 0x00, 0x00}, // '-'
	{0x00, 0x04, 0x04, 0x1F, 0x04, 0x04, 0x00}, // '+'
	{0x00, 0x15, 0x0E, 0x1F, 0x0E, 0x15, 0x00}, // '*'
	{0x0A, 0x1F, 0x0A, 0x0A, 0x1F, 0x0A, 0x00}, // '#'
	{0x0E, 0x11, 0x17, 0x15, 0x17, 0x10, 0x0E}, // '@'
}

// bakeASCII 将图像按 6x8 单元格采样并绘制点阵 ASCII 字符密度图。
func bakeASCII(src *image.NRGBA) *image.NRGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	const cellW, cellH = 6, 8
	for cy := 0; cy < h; cy += cellH {
		for cx := 0; cx < w; cx += cellW {
			var sumR, sumG, sumB, sumA float64
			count := 0
			yEnd := min(h, cy+cellH)
			xEnd := min(w, cx+cellW)
			for y := cy; y < yEnd; y++ {
				row := y * src.Stride
				for x := cx; x < xEnd; x++ {
					i := row + x*4
					sumR += float64(src.Pix[i])
					sumG += float64(src.Pix[i+1])
					sumB += float64(src.Pix[i+2])
					sumA += float64(src.Pix[i+3])
					count++
				}
			}
			if count == 0 {
				continue
			}
			avgR := uint8(sumR / float64(count))
			avgG := uint8(sumG / float64(count))
			avgB := uint8(sumB / float64(count))
			avgA := uint8(sumA / float64(count))
			lum := luma(avgR, avgG, avgB)
			// 暗部用更密字符或按反差阶梯映射，保留画面明暗轮廓
			idx := int(math.Floor((1.0-lum)*float64(len(asciiGlyphs)-1) + 0.5))
			idx = min(len(asciiGlyphs)-1, max(0, idx))
			glyph := asciiGlyphs[idx]

			bgCol := color.NRGBA{R: avgR / 4, G: avgG / 4, B: avgB / 4, A: avgA / 3}
			fgCol := color.NRGBA{R: avgR, G: avgG, B: avgB, A: avgA}
			for gy := range cellH {
				py := cy + gy
				if py >= h {
					break
				}
				var rowMask uint8
				if gy < len(glyph) {
					rowMask = glyph[gy]
				}
				dRow := py * out.Stride
				for gx := range cellW {
					px := cx + gx
					if px >= w {
						break
					}
					bit := gx < 5 && (rowMask&(1<<uint(4-gx))) != 0
					c := bgCol
					if bit {
						c = fgCol
					}
					di := dRow + px*4
					out.Pix[di], out.Pix[di+1], out.Pix[di+2], out.Pix[di+3] = c.R, c.G, c.B, c.A
				}
			}
		}
	}
	return out
}

// bakeHalftone 按 6x6 网格烘焙印刷圆形网点半调位图。
func bakeHalftone(src *image.NRGBA) *image.NRGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	const cell = 6
	maxR := float64(cell) * 0.48
	for cy := 0; cy < h; cy += cell {
		for cx := 0; cx < w; cx += cell {
			var sumR, sumG, sumB, sumA float64
			count := 0
			yEnd := min(h, cy+cell)
			xEnd := min(w, cx+cell)
			for y := cy; y < yEnd; y++ {
				row := y * src.Stride
				for x := cx; x < xEnd; x++ {
					i := row + x*4
					sumR += float64(src.Pix[i])
					sumG += float64(src.Pix[i+1])
					sumB += float64(src.Pix[i+2])
					sumA += float64(src.Pix[i+3])
					count++
				}
			}
			if count == 0 {
				continue
			}
			avgR := uint8(sumR / float64(count))
			avgG := uint8(sumG / float64(count))
			avgB := uint8(sumB / float64(count))
			avgA := uint8(sumA / float64(count))
			lum := luma(avgR, avgG, avgB)
			radius := maxR * math.Sqrt(clamp01(0.15+0.85*(1.0-lum)))
			centerX := float64(cx) + float64(cell)/2.0 - 0.5
			centerY := float64(cy) + float64(cell)/2.0 - 0.5
			for y := cy; y < yEnd; y++ {
				dRow := y * out.Stride
				dy := float64(y) - centerY
				for x := cx; x < xEnd; x++ {
					dx := float64(x) - centerX
					dist := math.Hypot(dx, dy)
					cov := clamp01(radius - dist + 0.5)
					di := dRow + x*4
					out.Pix[di] = avgR
					out.Pix[di+1] = avgG
					out.Pix[di+2] = avgB
					out.Pix[di+3] = uint8(float64(avgA)*cov + 0.5)
				}
			}
		}
	}
	return out
}

// bakeHaze 通过双遍可分离盒式模糊近似高斯柔雾，兼顾高分辨率速度与无明显条纹。
func bakeHaze(src *image.NRGBA, radius int) *image.NRGBA {
	if radius < 1 {
		radius = 1
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	cur := image.NewNRGBA(image.Rect(0, 0, w, h))
	copy(cur.Pix, src.Pix)
	tmp := image.NewNRGBA(image.Rect(0, 0, w, h))
	for range 2 {
		boxBlurH(cur, tmp, radius)
		boxBlurV(tmp, cur, radius)
	}
	return cur
}

func boxBlurH(src, dst *image.NRGBA, radius int) {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	span := 2*radius + 1
	for y := range h {
		sRow := y * src.Stride
		dRow := y * dst.Stride
		var sumR, sumG, sumB, sumA int
		for k := -radius; k <= radius; k++ {
			sx := clampInt(k, 0, w-1)
			i := sRow + sx*4
			sumR += int(src.Pix[i])
			sumG += int(src.Pix[i+1])
			sumB += int(src.Pix[i+2])
			sumA += int(src.Pix[i+3])
		}
		for x := range w {
			di := dRow + x*4
			dst.Pix[di] = uint8(sumR / span)
			dst.Pix[di+1] = uint8(sumG / span)
			dst.Pix[di+2] = uint8(sumB / span)
			dst.Pix[di+3] = uint8(sumA / span)

			addX := clampInt(x+radius+1, 0, w-1)
			subX := clampInt(x-radius, 0, w-1)
			ai := sRow + addX*4
			si := sRow + subX*4
			sumR += int(src.Pix[ai]) - int(src.Pix[si])
			sumG += int(src.Pix[ai+1]) - int(src.Pix[si+1])
			sumB += int(src.Pix[ai+2]) - int(src.Pix[si+2])
			sumA += int(src.Pix[ai+3]) - int(src.Pix[si+3])
		}
	}
}

func boxBlurV(src, dst *image.NRGBA, radius int) {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	span := 2*radius + 1
	for x := range w {
		var sumR, sumG, sumB, sumA int
		for k := -radius; k <= radius; k++ {
			sy := clampInt(k, 0, h-1)
			i := sy*src.Stride + x*4
			sumR += int(src.Pix[i])
			sumG += int(src.Pix[i+1])
			sumB += int(src.Pix[i+2])
			sumA += int(src.Pix[i+3])
		}
		for y := range h {
			di := y*dst.Stride + x*4
			dst.Pix[di] = uint8(sumR / span)
			dst.Pix[di+1] = uint8(sumG / span)
			dst.Pix[di+2] = uint8(sumB / span)
			dst.Pix[di+3] = uint8(sumA / span)

			addY := clampInt(y+radius+1, 0, h-1)
			subY := clampInt(y-radius, 0, h-1)
			ai := addY*src.Stride + x*4
			si := subY*src.Stride + x*4
			sumR += int(src.Pix[ai]) - int(src.Pix[si])
			sumG += int(src.Pix[ai+1]) - int(src.Pix[si+1])
			sumB += int(src.Pix[ai+2]) - int(src.Pix[si+2])
			sumA += int(src.Pix[ai+3]) - int(src.Pix[si+3])
		}
	}
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
