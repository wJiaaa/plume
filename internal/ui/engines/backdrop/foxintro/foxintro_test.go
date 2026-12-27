package foxintro

import (
	"image"
	"math"
	"strings"
	"testing"

	"github.com/egoist/mygo/plugins/render"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// sampleFoxLine 截取自样片第 5.0 秒的真实狐狸参数，用于无外置依赖的常规单测（用例 1.1）。
const sampleFoxLine = `{"t":5.0,"passes":[{"pass":"fox","to":"fox","size":[2940,1846],"box":[1014.3,167.2,1925.7,1255.1],"u":{"uC":[1470,631.9],"uS":353.3,"uFur":1,"uPix":0,"uHP":[0,0.031,0],"uHR":[0.996,-0.007,0.088,0.009,1,-0.025,-0.088,0.025,0.996],"uGaze":[0.064,0.024],"uLid":[1,1,0,0],"uEar":[0.06,0.04,0.06,0.04],"uMouth":[0.06,1,0,0.22],"uSnif":0,"uPP":[-0.78,-0.92,0.52,0.78,-0.92,0.52],"uPR":[0.951,0.309,0,-0.309,0.951,0,0,0,1,0.951,-0.309,0,0.309,0.951,0,0,0,1],"uSh":[-0.45,-1.05,0.1,0.45,-1.05,0.1],"uEl":[-0.65,-1.05,0.3,0.65,-1.05,0.3],"uToe":[0,0,0,0,0,0],"uUpA":[0,0],"uKeyD":[-0.514,0.685,0.514],"uKeyC":[1.3,1.15,1],"uRimC":[1.05,0.68,0.36],"uRimL":[0.5,0.7,1],"uAmbU":[0.4,0.44,0.56],"uAmbD":[0.3,0.2,0.16],"uUpC":[1,0.58,0.28],"uUp":0.25,"uBody":0,"uBP":[0,-1.18,-0.25],"uBR":[1,0,0,0,1,0,0,0,1],"uTail":[0,0,0],"uLeg":[0,0,0,0]}},{"pass":"fox","to":"px","size":[128,128],"box":[18,6,110,118],"u":{"uC":[64,54],"uS":34,"uFur":1,"uPix":1,"uHP":[0,0.031,0],"uHR":[0.996,-0.007,0.088,0.009,1,-0.025,-0.088,0.025,0.996],"uGaze":[0.064,0.024],"uLid":[1,1,0,0],"uEar":[0.06,0.04,0.06,0.04],"uMouth":[0.06,1,0,0.22],"uSnif":0,"uPP":[-0.78,-0.92,0.52,0.78,-0.92,0.52],"uPR":[0.951,0.309,0,-0.309,0.951,0,0,0,1,0.951,-0.309,0,0.309,0.951,0,0,0,1],"uSh":[-0.45,-1.05,0.1,0.45,-1.05,0.1],"uEl":[-0.65,-1.05,0.3,0.65,-1.05,0.3],"uToe":[0,0,0,0,0,0],"uUpA":[0,0],"uKeyD":[-0.514,0.685,0.514],"uKeyC":[1.3,1.15,1],"uRimC":[1.05,0.68,0.36],"uRimL":[0.5,0.7,1],"uAmbU":[0.4,0.44,0.56],"uAmbD":[0.3,0.2,0.16],"uUpC":[1,0.58,0.28],"uUp":0.25,"uBody":0,"uBP":[0,-1.18,-0.25],"uBR":[1,0,0,0,1,0,0,0,1],"uTail":[0,0,0],"uLeg":[0,0,0,0]}}]}`

func TestNoiseAtlasTrilinearParity(t *testing.T) {
	vol := BuildNoiseVolume()
	var sum uint64
	for _, b := range vol {
		sum += uint64(b)
	}
	if sum != 33204846 || vol[0] != 108 || vol[2] != 105 || vol[len(vol)-1] != 224 {
		t.Fatalf("64³ 噪声体与 gl.js float64 LCG 不一致：sum=%d, head=%v, last=%d", sum, vol[:4], vol[len(vol)-1])
	}
	atlas := BuildNoiseAtlasRGBA()
	if b := atlas.Bounds(); b.Dx() != NoiseAtlasWidth || b.Dy() != NoiseAtlasHeight {
		t.Fatalf("图集尺寸错误：got %dx%d, want %dx%d", b.Dx(), b.Dy(), NoiseAtlasWidth, NoiseAtlasHeight)
	}

	// 复刻着色器 1 次硬件双线性 image0Sample 采样 528×198（66×66 含 1px 环绕边）图集的公式，
	// 核对与 64³ 三线性参考噪声的一致性。
	sampleBilinear := func(sx, sy float64) [4]float64 {
		fx := sx - 0.5
		fy := sy - 0.5
		x0 := int(math.Floor(fx))
		y0 := int(math.Floor(fy))
		wx := fx - float64(x0)
		wy := fy - float64(y0)
		readAt := func(ix, iy int) [4]float64 {
			if ix < 0 || ix >= NoiseAtlasWidth || iy < 0 || iy >= NoiseAtlasHeight {
				t.Fatalf("噪声图集采样越界：(%d,%d)", ix, iy)
			}
			off := atlas.PixOffset(ix, iy)
			return [4]float64{
				float64(atlas.Pix[off+0]) / 255.0,
				float64(atlas.Pix[off+1]) / 255.0,
				float64(atlas.Pix[off+2]) / 255.0,
				float64(atlas.Pix[off+3]) / 255.0,
			}
		}
		c00 := readAt(x0, y0)
		c10 := readAt(x0+1, y0)
		c01 := readAt(x0, y0+1)
		c11 := readAt(x0+1, y0+1)
		var out [4]float64
		for ch := 0; ch < 4; ch++ {
			r0 := c00[ch] + (c10[ch]-c00[ch])*wx
			r1 := c01[ch] + (c11[ch]-c01[ch])*wx
			out[ch] = r0 + (r1-r0)*wy
		}
		return out
	}

	shaderNz3 := func(px, py, pz float64) float64 {
		frac := func(v float64) float64 { return v - math.Floor(v) }
		zf := frac(pz)*64.0 - 0.5
		z0 := math.Floor(zf)
		wz := zf - z0
		zWrap := z0 - 64.0*math.Floor(z0/64.0)
		g := int(math.Floor((zWrap + 0.5) / 3.0))
		tx := g % 8
		ty := g / 8
		s := sampleBilinear(float64(tx*NoiseTileSize)+1.0+frac(px)*64.0, float64(ty*NoiseTileSize)+1.0+frac(py)*64.0)
		c := int(zWrap) - g*3
		switch c {
		case 0:
			return s[0] + (s[1]-s[0])*wz
		case 1:
			return s[1] + (s[2]-s[1])*wz
		default:
			return s[2] + (s[3]-s[2])*wz
		}
	}

	// 核对任意 XY（含 0/1 环绕边界）配合任意 Z（含跨 63→0 环绕边界与每片重叠尾层）与 64³ 三线性参考逐点等价。
	xyCoords := []float64{-0.004, 0.0, 0.5 / 64.0, 1.3 / 64.0, 23.7 / 64.0, 63.5 / 64.0, 63.99 / 64.0, 1.0 + 3.5/256.0}
	zCoords := []float64{-1.23, -0.004, 0.0, 0.5 / 64.0, 2.7 / 64.0, 3.2 / 64.0, 62.8 / 64.0, 63.5 / 64.0, 63.99 / 64.0}
	maxCenterDiff := 0.0
	for _, x := range xyCoords {
		for _, y := range xyCoords {
			for _, z := range zCoords {
				got := shaderNz3(x, y, z)
				want := SampleNoise3DRef(vol, x, y, z)
				if diff := math.Abs(got - want); diff > maxCenterDiff {
					maxCenterDiff = diff
				}
			}
		}
	}
	if maxCenterDiff > 0.005 {
		t.Fatalf("256×256×64 重叠图集任意 Z 采样与 64³ 三线性参考偏差过大：maxCenterDiff=%g", maxCenterDiff)
	}
}

func TestBoxRectAndHDRToneMap(t *testing.T) {
	p := Params{
		CanvasW: 200,
		CanvasH: 100,
		Box:     [4]float32{20, 10, 80, 70},
	}
	r := p.BoxRect()
	if r.X != 20 || r.Y != 30 || r.W != 60 || r.H != 60 {
		t.Fatalf("BoxRect 坐标换算错误：got=%+v, want={20 30 60 60}", r)
	}

	// 编码 0 -> 0，编码 255 -> 4.0；128 -> 约 1.0078。
	if v := DecodeHDRChannel(0); v != 0 {
		t.Fatalf("DecodeHDRChannel(0) = %v, want 0", v)
	}
	if v := DecodeHDRChannel(255); math.Abs(float64(v-4.0)) > 1e-5 {
		t.Fatalf("DecodeHDRChannel(255) = %v, want 4.0", v)
	}
	tmLow := ToneMap([3]float32{0.5, 0.2, 0.1})
	if tmLow != [3]float32{0.5, 0.2, 0.1} {
		t.Fatalf("低于肩点 0.76 时 ToneMap 不应改变颜色：got=%v", tmLow)
	}
	tmHi := ToneMap([3]float32{3.0, 1.0, 0.5})
	if tmHi[0] <= 0.76 || tmHi[0] >= 1.0 {
		t.Fatalf("高于肩点 0.76 时 ToneMap 应压缩到 (0.76, 1)：got=%v", tmHi)
	}
}

func TestDrawValidParamsAndZeroParams(t *testing.T) {
	records, err := LoadUniformsJSONL(strings.NewReader(sampleFoxLine))
	if err != nil {
		t.Fatalf("解析样本 uniforms 行失败：%v", err)
	}
	if len(records) != 1 || !records[0].HasFox || !records[0].HasPx {
		t.Fatalf("样本行应同时包含 fox 与 px 参数：got=%+v", records)
	}

	// 用例 1.2：参数全零（含空画布、nil painter/canvas）不得 panic。
	Draw(nil, Params{})
	DrawToCanvas(nil, nil, Params{})
	zeroComp := render.Composition{
		Width:      32,
		Height:     32,
		Scale:      1,
		Frames:     1,
		Background: style.Transparent,
		View: func(_ render.Frame) {
			ui.Box().Style(style.Width(32), style.Height(32)).Draw(func(p *ui.Painter, _ ui.Rect) {
				Draw(p, Params{})
				cv := ui.NewCanvas(32, 32)
				DrawToCanvas(p, cv, Params{})
			})
		},
	}
	zeroImg, err := render.Still(zeroComp, 0, render.Options{Renderer: render.CPU, Workers: 1})
	if err != nil {
		t.Fatalf("全零参数渲染失败：%v", err)
	}
	if countNonTransparent(zeroImg) != 0 {
		t.Fatalf("全零参数不应绘制任何可见像素")
	}

	// 用例 1.1：使用 uniforms.jsonl 中的真实参数（等比缩放到 32×32）调用 DrawToCanvas 画出狐狸，不报错不 panic。
	p32 := records[0].Px.Scale(0.25)
	cv := ui.NewCanvas(p32.CanvasW, p32.CanvasH)
	foxComp := render.Composition{
		Width:      p32.CanvasW,
		Height:     p32.CanvasH,
		Scale:      1,
		Frames:     1,
		Background: style.Transparent,
		View: func(_ render.Frame) {
			ui.Box().Style(style.Width(float32(p32.CanvasW)), style.Height(float32(p32.CanvasH))).Draw(func(p *ui.Painter, box ui.Rect) {
				DrawToCanvas(p, cv, p32)
				p.Image(cv.Bitmap(), box, ui.Contain)
			})
		},
	}
	foxImg, err := render.Still(foxComp, 0, render.Options{Renderer: render.CPU, Workers: 1})
	if err != nil {
		t.Fatalf("真实参数渲染狐狸失败：%v", err)
	}
	nonZero := countNonTransparent(foxImg)
	if nonZero < 40 {
		t.Fatalf("真实参数应画出可见狐狸像素，实际非透明像素仅 %d", nonZero)
	}
}

func countNonTransparent(img *image.RGBA) int {
	b := img.Bounds()
	n := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			off := img.PixOffset(x, y)
			if img.Pix[off+3] > 0 {
				n++
			}
		}
	}
	return n
}
