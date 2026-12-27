package foxintro

import (
	"image"
	"math"

	"github.com/egoist/mygo/ui"
)

const (
	// NoiseSize 是原始 3D 噪声体每条边的体素边长（与样片 gl.js 中 noise(64) 一致）。
	NoiseSize = 64
	// NoiseTilePad 是每个 64×64 二维切片四周的 1 像素 GL_REPEAT 环绕边宽度。
	NoiseTilePad = 1
	// NoiseTileSize 是带环绕边后的单切片边长（64 + 2 = 66 像素），供 GPU 硬件双线性采样直接复现 GL_REPEAT。
	NoiseTileSize = NoiseSize + NoiseTilePad*2
	// NoiseZStepPerTile 是每个二维切片在 Z 方向推进的原始层数（RGBA 4 通道存 z..z+3，重叠 1 层实现零断层 Z 插值）。
	NoiseZStepPerTile = 3
	// NoiseTileCount 是覆盖全部 64 层 Z 所需的切片数（ceil(64 / 3) = 22 片）。
	NoiseTileCount = (NoiseSize + NoiseZStepPerTile - 1) / NoiseZStepPerTile
	// NoiseAtlasCols 是 22 片 66×66 切片平铺时的列数（8×3 网格）。
	NoiseAtlasCols = 8
	// NoiseAtlasRows 是 22 片 66×66 切片平铺时的行数。
	NoiseAtlasRows = 3
	// NoiseAtlasWidth 是最终二维噪声图集宽度（8 * 66 = 528 像素，约 418KB，常驻 GPU 纹理缓存）。
	NoiseAtlasWidth = NoiseAtlasCols * NoiseTileSize
	// NoiseAtlasHeight 是最终二维噪声图集高度（3 * 66 = 198 像素）。
	NoiseAtlasHeight = NoiseAtlasRows * NoiseTileSize
)

// BuildNoiseVolume 按样片 gl.js 相同的线性同余发生器种子与顺序生成 64³ 噪声体。
func BuildNoiseVolume() []uint8 {
	const total = NoiseSize * NoiseSize * NoiseSize
	vol := make([]uint8, total)
	var state uint64 = 7
	for i := 0; i < total; i++ {
		// JS Number 按 IEEE-754 float64 运算且不做 FMA：乘积超 2^53 先舍入再加 12345；
		// 显式 float64(...) 按 Go 规范禁止 ARM64 FMADD 融合，确保 64³ 噪声与 gl.js 逐字节一致。
		prod := float64(state) * 1103515245.0
		state = uint64(float64(prod)+12345.0) & 0x7fffffff
		vol[i] = uint8((state >> 16) & 0xff)
	}
	return vol
}

// BuildNoiseAtlasRGBA 将 64³ 噪声体按每 3 层重叠打包 4 个相邻原始 Z 层到 RGBA
// （R=3g, G=3g+1, B=3g+2, A=(3g+3)%64），每片四周附带 1 像素 GL_REPEAT 环绕边（66×66），
// 平铺为 8×3 的 528×198 图集（仅 418KB），使着色器仅需 1 次硬件双线性 image0Sample 即可精确复现 WebGL 3D 三线性纹理。
func BuildNoiseAtlasRGBA() *image.RGBA {
	vol := BuildNoiseVolume()
	img := image.NewRGBA(image.Rect(0, 0, NoiseAtlasWidth, NoiseAtlasHeight))

	const sliceStride = NoiseSize * NoiseSize
	for g := 0; g < NoiseTileCount; g++ {
		tx := (g % NoiseAtlasCols) * NoiseTileSize
		ty := (g / NoiseAtlasCols) * NoiseTileSize
		zBase := g * NoiseZStepPerTile
		var zOff [4]int
		for ch := 0; ch < 4; ch++ {
			zOff[ch] = ((zBase + ch) % NoiseSize) * sliceStride
		}
		for py := 0; py < NoiseTileSize; py++ {
			sy := ((py - NoiseTilePad + NoiseSize) % NoiseSize) * NoiseSize
			rowOff := img.PixOffset(tx, ty+py)
			for px := 0; px < NoiseTileSize; px++ {
				sx := (px - NoiseTilePad + NoiseSize) % NoiseSize
				off := rowOff + px*4
				for ch := 0; ch < 4; ch++ {
					img.Pix[off+ch] = vol[zOff[ch]+sy+sx]
				}
			}
		}
	}
	return img
}

// NoiseBitmap 返回按需懒初始化缓存的 528×198 三维噪声二维图集位图（供 image0Sample 单次硬件双线性采样）；
// 可通过 ReleaseCachedResources 释放其像素内存并在下次需要时自动重建。
func NoiseBitmap() *ui.Bitmap {
	resourceMu.Lock()
	defer resourceMu.Unlock()
	if noiseBitmapInst == nil {
		noiseBitmapInst = ui.NewBitmap(BuildNoiseAtlasRGBA())
	}
	return noiseBitmapInst
}

// SampleNoise3DRef 按 WebGL GL_REPEAT + GL_LINEAR 语义在 64³ 噪声体上做三线性插值，
// 返回 [0, 1] 归一化值，用于核对着色器图集采样公式的等价性。
func SampleNoise3DRef(vol []uint8, x, y, z float64) float64 {
	frac := func(v float64) float64 { return v - math.Floor(v) }
	wrapIdx := func(i int) int {
		m := i % NoiseSize
		if m < 0 {
			m += NoiseSize
		}
		return m
	}

	fx := frac(x)*NoiseSize - 0.5
	fy := frac(y)*NoiseSize - 0.5
	fz := frac(z)*NoiseSize - 0.5

	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	z0 := int(math.Floor(fz))
	wx := fx - float64(x0)
	wy := fy - float64(y0)
	wz := fz - float64(z0)

	at := func(ix, iy, iz int) float64 {
		i := wrapIdx(ix) + wrapIdx(iy)*NoiseSize + wrapIdx(iz)*NoiseSize*NoiseSize
		return float64(vol[i]) / 255.0
	}
	lerp := func(a, b, t float64) float64 { return a + (b-a)*t }

	c000 := at(x0, y0, z0)
	c100 := at(x0+1, y0, z0)
	c010 := at(x0, y0+1, z0)
	c110 := at(x0+1, y0+1, z0)
	c001 := at(x0, y0, z0+1)
	c101 := at(x0+1, y0, z0+1)
	c011 := at(x0, y0+1, z0+1)
	c111 := at(x0+1, y0+1, z0+1)

	c00 := lerp(c000, c100, wx)
	c10 := lerp(c010, c110, wx)
	c01 := lerp(c001, c101, wx)
	c11 := lerp(c011, c111, wx)
	c0 := lerp(c00, c10, wy)
	c1 := lerp(c01, c11, wy)
	return lerp(c0, c1, wz)
}
