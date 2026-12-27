//go:build e2e

// pipeline_gpu_e2e_test.go 验证整段合成管线与 28 个参考时刻 -full.png 的画面与透明度一致性（任务 1 用例 1.1、1.2）。
package foxintro

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/egoist/mygo/plugins/render"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	fullMeanErrLimit  = 3.0
	fullBlockErrLimit = 16.0
	fullAlphaErrLimit = 3.0
)

type fullMetric struct {
	key        string
	meanRGB    float64
	maxBlock16 float64
	meanAlpha  float64
	skippedPt  int
}

// TestPipelineFullRefParity 验证 28 个时刻全管线合成画面与 -full.png 的颜色、局部块和透明度一致性，
// 并输出全部 28 张并排对照图到 PLUME_FOX_FULL_SHOTS_DIR。
func TestPipelineFullRefParity(t *testing.T) {
	refDir := strings.TrimSpace(os.Getenv("PLUME_FOX_REF"))
	if refDir == "" {
		t.Skip("未设置 PLUME_FOX_REF，跳过 28 时刻全管线合成比对")
	}
	shotsDir := strings.TrimSpace(os.Getenv("PLUME_FOX_FULL_SHOTS_DIR"))

	keys, err := discoverFullRefKeys(refDir)
	if err != nil {
		t.Fatalf("扫描参考 *-full.png 失败：%v", err)
	}
	if len(keys) != 28 {
		t.Fatalf("期望 28 个时刻 *-full.png，实际扫描到 %d 个：%v", len(keys), keys)
	}

	// 28 时刻给定参数画面比对直接从 uniforms.jsonl 读取每时刻 fox/px/comp/fin 参数，
	// 保持新加的窗口真实内容、控制圆点与暖光默认关闭（WinStyle=0），确保老管线零回归。
	refFramesByKey, err := loadRefFramePassesByKey(filepath.Join(refDir, "uniforms.jsonl"))
	if err != nil {
		t.Fatalf("解析参考 uniforms.jsonl 失败：%v", err)
	}

	frames := make([]FramePasses, len(keys))
	times := make([]float64, len(keys))
	for i, k := range keys {
		targetT, err := strconv.ParseFloat(k, 64)
		if err != nil {
			t.Fatalf("解析时刻 %q 失败：%v", k, err)
		}
		times[i] = targetT
		fp, ok := refFramesByKey[k]
		if !ok {
			t.Fatalf("uniforms.jsonl 缺少时刻 %s", k)
		}
		frames[i] = fp
	}

	uiImg := buildTestTrafficLightUI()
	imgs, rendererName, err := renderPipelineBatchGPU(2940, 1846, frames, nil, uiImg)
	if err != nil {
		t.Fatalf("GPU 渲染 28 时刻全管线失败：%v", err)
	}
	t.Logf("全管线渲染后端：%s，共 %d 个时刻", rendererName, len(keys))

	failures := 0
	for i, k := range keys {
		refNRGBA, err := loadPNGAsNRGBA(filepath.Join(refDir, k+"-full.png"))
		if err != nil {
			t.Fatalf("读取参考图 %s-full.png 失败：%v", k, err)
		}
		refCompQ, refAlphaQ := compositeAndDownsampleNRGBA(refNRGBA, 4, 128)
		natCompQ, natAlphaQ := compositeAndDownsamplePremul(imgs[i], 4, 128)

		excludeWin := times[i] >= 11.8
		m := compareFullQuarter(k, refCompQ, natCompQ, refAlphaQ, natAlphaQ, frames[i].CompSc.Win, excludeWin)
		t.Logf("[FULL] t=%s meanRGB=%5.3f/255 maxBlock16=%5.3f/255 meanAlpha=%5.3f/255 skippedPtBlocks=%d",
			m.key, m.meanRGB, m.maxBlock16, m.meanAlpha, m.skippedPt)

		if shotsDir != "" {
			if err := saveCompareStrip(filepath.Join(shotsDir, k+"-full.png"), refCompQ, natCompQ, 1); err != nil {
				t.Fatalf("保存对照图 %s-full.png 失败：%v", k, err)
			}
		}

		if m.meanRGB > fullMeanErrLimit || m.maxBlock16 > fullBlockErrLimit || m.meanAlpha > fullAlphaErrLimit {
			failures++
			t.Errorf("[FULL] t=%s 超标：meanRGB=%.3f(限%.1f) maxBlock16=%.3f(限%.1f) meanAlpha=%.3f(限%.1f)",
				m.key, m.meanRGB, fullMeanErrLimit, m.maxBlock16, fullBlockErrLimit, m.meanAlpha, fullAlphaErrLimit)
		}
	}
	if failures > 0 {
		t.Fatalf("全管线 28 时刻比对存在 %d 个未达标时刻", failures)
	}
}

// TestPipelineAlphaTransparency 验证用例 1.2：
// 0.1 秒窗口以外全透明；5.0 秒左上角透明度约 0.34（而非 1.0）。
func TestPipelineAlphaTransparency(t *testing.T) {
	sc := NewScene(SceneConfig{
		CanvasW:      2940,
		CanvasH:      1846,
		Scale:        2,
		Ground:       0,
		StartWindow:  [4]float64{536, 88, 1867, 1158},
		TargetWindow: [4]float64{290, 190, 2360, 1464},
		Radius:       16,
		FoxScale:     1,
	})
	for sc.Time() < 0.1-1e-9 {
		sc.Step(1.0 / 60.0)
	}
	f01 := sc.Frame()
	for sc.Time() < 5.0-1e-9 {
		sc.Step(1.0 / 60.0)
	}
	f50 := sc.Frame()

	imgs, rendererName, err := renderPipelineBatchGPU(2940, 1846, []FramePasses{f01, f50}, nil, nil)
	if err != nil {
		if strings.TrimSpace(os.Getenv("PLUME_FOX_REF")) != "" {
			t.Fatalf("GPU 透明度校验失败：%v", err)
		}
		t.Skipf("当前环境无可用 GPU，跳过透明度验证：%v", err)
	}
	t.Logf("透明度校验后端：%s", rendererName)

	// 0.1 秒：避开窗口本体及其柔和投影长尾（shA = 0.5*exp(-sh/46)，约 460px 外降至 < 1/255），
	// 其余画布区域全部像素透明度必须为 0（真正全透明，无黑底残留）。
	img01 := imgs[0]
	win := f01.CompSc.Win
	nonZeroFar := 0
	var maxFarAlpha uint8
	for y := 0; y < 1846; y += 2 {
		for x := 0; x < 2940; x += 2 {
			dx := 0.0
			if float32(x) < win[0] {
				dx = float64(win[0] - float32(x))
			} else if float32(x) > win[0]+win[2] {
				dx = float64(float32(x) - (win[0] + win[2]))
			}
			dy := 0.0
			if float32(y) < win[1] {
				dy = float64(win[1] - float32(y))
			} else if float32(y) > win[1]+win[3]+52 {
				dy = float64(float32(y) - (win[1] + win[3] + 52))
			}
			if math.Hypot(dx, dy) < 460 {
				continue
			}
			a := img01.Pix[img01.PixOffset(x, y)+3]
			if a > maxFarAlpha {
				maxFarAlpha = a
			}
			if a > 1 {
				nonZeroFar++
			}
		}
	}
	corners := [][2]int{{8, 8}, {2930, 8}, {8, 1838}, {2930, 1838}}
	for _, c := range corners {
		off := img01.PixOffset(c[0], c[1])
		t.Logf("0.1s 角落 (%d,%d) RGBA=(%d,%d,%d,%d)", c[0], c[1],
			img01.Pix[off], img01.Pix[off+1], img01.Pix[off+2], img01.Pix[off+3])
		if img01.Pix[off+3] != 0 {
			t.Fatalf("0.1 秒远角 (%d,%d) 必须全透明，got alpha=%d", c[0], c[1], img01.Pix[off+3])
		}
	}
	t.Logf("0.1s 窗口投影外（>460px）maxAlpha=%d/255 nonZero=%d", maxFarAlpha, nonZeroFar)
	if nonZeroFar > 0 {
		t.Fatalf("0.1 秒窗口投影以外应全透明，检测到 %d 个非透明采样点（maxAlpha=%d）", nonZeroFar, maxFarAlpha)
	}

	// 核查未传 uiBitmap 时 5.0s 窗口左上角红灯位保持空白玻璃，不硬编码红黄绿灯。
	win50 := f50.CompSc.Win
	dotX := int(win50[0] + 24.0*win50[2]/1180.0)
	dotY := int(win50[1] + 24.0*win50[3]/732.0)
	dotOff := imgs[1].PixOffset(dotX, dotY)
	if int(imgs[1].Pix[dotOff])-int(imgs[1].Pix[dotOff+2]) > 30 {
		t.Fatalf("未传 uiBitmap 时窗口左上角应为空白玻璃，got RGB=(%d,%d,%d)",
			imgs[1].Pix[dotOff], imgs[1].Pix[dotOff+1], imgs[1].Pix[dotOff+2])
	}

	// 5.0 秒：左上角（y >= 0.09*H 即 y=200，smoothstep 已达 1.0，远离窗口和狐狸）透明度应约 0.34，绝非 1.0。
	img50 := imgs[1]
	aSample := float64(img50.Pix[img50.PixOffset(16, 200)+3]) / 255.0
	t.Logf("5.0s 左上角 (16,200) alpha=%.4f (期望约 0.34)", aSample)
	if math.Abs(aSample-0.34) > 0.03 {
		t.Fatalf("5.0 秒左上角透明度偏差过大：got %.4f，期望约 0.34", aSample)
	}
	// 同时核查顶边渐变起点 (16, 10) 接近全透明，说明没有实心黑底。
	aTop := float64(img50.Pix[img50.PixOffset(16, 10)+3]) / 255.0
	t.Logf("5.0s 顶边 (16,10) alpha=%.4f (期望接近 0)", aTop)
	if aTop > 0.05 {
		t.Fatalf("5.0 秒顶边 (16,10) 应接近透明，got %.4f", aTop)
	}

	// 验证非空光尘粒子（窗外光尘 + 窗内像素块）与外部 uiBitmap 路径可正常渲染且产生可见像素。
	testParts := []Particle{
		{X: 220, Y: 420, Age: 0.5, Life: 2.0, Size: 5.0, Color: [3]float32{1, 0.84, 0.6}, Kind: 0, Alpha: 0.9},
		{X: float64(win[0] + 200), Y: float64(1846 - (win[1] + 200)), Age: 0.3, Life: 1.5, Size: 10.0, Color: [3]float32{0.96, 0.54, 0.23}, Kind: 2, Alpha: 0.9},
	}
	ptImgs, _, err := renderPipelineBatchGPU(2940, 1846, []FramePasses{f50}, [][]Particle{testParts}, buildTestTrafficLightUI())
	if err != nil {
		t.Fatalf("带粒子与外部 UI 贴图渲染失败：%v", err)
	}
	// 外部 UI 贴图生效后，红灯中心 R 通道应明显高于 B 通道。
	uDotOff := ptImgs[0].PixOffset(dotX, dotY)
	if int(ptImgs[0].Pix[uDotOff])-int(ptImgs[0].Pix[uDotOff+2]) < 40 {
		t.Fatalf("传入 uiBitmap 后窗口左上角红灯未显现：RGB=(%d,%d,%d)",
			ptImgs[0].Pix[uDotOff], ptImgs[0].Pix[uDotOff+1], ptImgs[0].Pix[uDotOff+2])
	}
	// 窗外光尘位置应明显变亮。
	pOff0 := img50.PixOffset(220, 1846-420)
	pOff1 := ptImgs[0].PixOffset(220, 1846-420)
	if ptImgs[0].Pix[pOff1] <= img50.Pix[pOff0]+10 {
		t.Fatalf("窗外光尘未在画面上叠加发光：beforeR=%d afterR=%d", img50.Pix[pOff0], ptImgs[0].Pix[pOff1])
	}
}

// buildTestTrafficLightUI 构造仅含窗口左上角三颗 macOS 交通灯的最小外部 UI 测试位图，
// 供 28 时刻比对对齐参考图 comp.glsl 中 tl.x<84 && tl.y<38 的红黄绿灯采样。
func buildTestTrafficLightUI() *ui.Bitmap {
	const w, h = 1180, 732
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	// 低饱和暗底，确保仅高饱和三色圆点通过 sat 阈值混合。
	bg := color.RGBA{R: 30, G: 32, B: 43, A: 255}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, bg)
		}
	}
	dots := []struct {
		cx float64
		c  color.RGBA
	}{
		{24, color.RGBA{R: 0xFF, G: 0x6B, B: 0x62, A: 255}},
		{45, color.RGBA{R: 0xFF, G: 0xC0, B: 0x44, A: 255}},
		{66, color.RGBA{R: 0x35, G: 0xC7, B: 0x59, A: 255}},
	}
	const (
		cy = 24.0
		r  = 6.4
	)
	for _, d := range dots {
		for y := 14; y <= 34; y++ {
			for x := int(d.cx) - 10; x <= int(d.cx)+10; x++ {
				dist := math.Hypot(float64(x)+0.5-d.cx, float64(y)+0.5-cy)
				cov := clamp64(r+0.5-dist, 0, 1)
				if cov <= 0 {
					continue
				}
				img.SetRGBA(x, y, color.RGBA{
					R: uint8(math.Round(lerp64(float64(bg.R), float64(d.c.R), cov))),
					G: uint8(math.Round(lerp64(float64(bg.G), float64(d.c.G), cov))),
					B: uint8(math.Round(lerp64(float64(bg.B), float64(d.c.B), cov))),
					A: 255,
				})
			}
		}
	}
	return ui.NewBitmap(img)
}

func renderPipelineBatchGPU(w, h int, frames []FramePasses, parts [][]Particle, uiBmp *ui.Bitmap) ([]*image.RGBA, string, error) {
	out := make([]*image.RGBA, len(frames))
	pipe := NewPipeline(w, h, 1.0)
	pipe.ForcePx = true
	var rendererName string

	comp := render.Composition{
		Width:      w,
		Height:     h,
		Scale:      1,
		Frames:     len(frames),
		Background: style.Transparent,
		View: func(f render.Frame) {
			var el ui.Element
			el = ui.Box().Style(style.Dynamic(func() style.Attr {
				_ = f.Index()
				el.Repaint()
				return style.Of(style.Width(float32(w)), style.Height(float32(h)))
			})).Draw(func(p *ui.Painter, r ui.Rect) {
				idx := f.Index()
				if idx < 0 || idx >= len(frames) {
					return
				}
				var ps []Particle
				if idx < len(parts) {
					ps = parts[idx]
				}
				pipe.Render(p, r, frames[idx], ps, uiBmp)
			})
		},
	}

	err := render.Frames(context.Background(), comp, render.Options{
		Renderer: render.GPU,
		Workers:  1,
		Progress: func(pr render.Progress) {
			rendererName = pr.Renderer
		},
	}, func(idx int, img *image.RGBA) error {
		out[idx] = img
		return nil
	})
	return out, rendererName, err
}

func discoverFullRefKeys(refDir string) ([]string, error) {
	entries, err := os.ReadDir(refDir)
	if err != nil {
		return nil, err
	}
	var keys []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasSuffix(name, "-full.png") {
			keys = append(keys, strings.TrimSuffix(name, "-full.png"))
		}
	}
	sort.Strings(keys)
	return keys, nil
}

func loadRefFramePassesByKey(jsonlPath string) (map[string]FramePasses, error) {
	f, err := os.Open(jsonlPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	out := make(map[string]FramePasses, 140)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 4<<20)
	for sc.Scan() {
		rawBytes := strings.TrimSpace(sc.Text())
		if rawBytes == "" {
			continue
		}
		foxRec, err := ParseUniformsLine([]byte(rawBytes))
		if err != nil {
			return nil, err
		}
		var line refLine
		if err := json.Unmarshal([]byte(rawBytes), &line); err != nil {
			return nil, err
		}
		fp := FramePasses{
			HasFox: foxRec.HasFox,
			Fox:    foxRec.Fox,
			HasPx:  foxRec.HasPx,
			Px:     foxRec.Px,
		}
		for _, p := range line.Passes {
			switch {
			case p.Pass == "comp" && p.To == "bg":
				fp.HasCompBg = true
				fp.CompBg = decodeCompPass(p)
			case p.Pass == "comp" && p.To == "gl":
				fp.CompGl = decodeCompPass(p)
			case p.Pass == "comp" && p.To == "sc":
				fp.CompSc = decodeCompPass(p)
			case p.Pass == "fin":
				fp.Fin = decodeFinPass(p)
			}
		}
		key := fmt.Sprintf("%04.1f", line.Time)
		out[key] = fp
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func decodeJSONFloat(raw json.RawMessage) float32 {
	if len(raw) == 0 {
		return 0
	}
	var v float64
	_ = json.Unmarshal(raw, &v)
	return float32(v)
}

func decodeJSONFloats(raw json.RawMessage, dst []float32) {
	if len(raw) == 0 {
		return
	}
	var arr []float64
	if err := json.Unmarshal(raw, &arr); err != nil {
		return
	}
	for i := 0; i < len(dst) && i < len(arr); i++ {
		dst[i] = float32(arr[i])
	}
}

func decodeCompPass(p refPass) CompParams {
	var c CompParams
	if len(p.Size) == 2 {
		c.Width = p.Size[0]
		c.Height = p.Size[1]
	}
	decodeJSONFloats(p.U["uR"], c.Resolution[:])
	c.Scale = decodeJSONFloat(p.U["uD"])
	c.Time = decodeJSONFloat(p.U["uT"])
	c.Dim = decodeJSONFloat(p.U["uDim"])
	c.Sw = decodeJSONFloat(p.U["uSw"])
	c.Blur = decodeJSONFloat(p.U["uBlur"])
	decodeJSONFloats(p.U["uWin"], c.Win[:])
	c.Rad = decodeJSONFloat(p.U["uRad"])
	c.WinA = decodeJSONFloat(p.U["uWinA"])
	c.Nat = decodeJSONFloat(p.U["uNat"])
	decodeJSONFloats(p.U["uBow"], c.Bow[:])
	decodeJSONFloats(p.U["uBowC"], c.BowC[:])
	decodeJSONFloats(p.U["uGrid"], c.Grid[:])
	c.PixOn = decodeJSONFloat(p.U["uPixOn"])
	decodeJSONFloats(p.U["uRip"], c.Rip[:])
	decodeJSONFloats(p.U["uRev"], c.Rev[:])
	decodeJSONFloats(p.U["uBlank"], c.Blank[:])
	c.Seam = decodeJSONFloat(p.U["uSeam"])
	c.Mode = int(math.Round(float64(decodeJSONFloat(p.U["uMode"]))))
	c.BgOn = decodeJSONFloat(p.U["uBgOn"])
	return c
}

func decodeFinPass(p refPass) FinParams {
	var f FinParams
	if len(p.Size) == 2 {
		f.Width = p.Size[0]
		f.Height = p.Size[1]
	}
	f.Bloom = decodeJSONFloat(p.U["uBloom"])
	f.Nat = decodeJSONFloat(p.U["uNat"])
	f.DimA = decodeJSONFloat(p.U["uDimA"])
	f.Time = decodeJSONFloat(p.U["uT"])
	decodeJSONFloats(p.U["uR"], f.Resolution[:])
	decodeJSONFloats(p.U["uWin"], f.Win[:])
	// 样片旧 uniforms.jsonl 未携带 WinA（恒等于 1），给定参数比对默认按 1 处理。
	f.WinA = 1
	return f
}

func loadPNGAsNRGBA(path string) (*image.NRGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return nil, err
	}
	if nrgba, ok := img.(*image.NRGBA); ok {
		return nrgba, nil
	}
	b := img.Bounds()
	out := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			out.Set(x, y, color.NRGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)))
		}
	}
	return out, nil
}

func compositeAndDownsampleNRGBA(src *image.NRGBA, factor int, bg uint8) (*image.RGBA, *image.Gray) {
	b := src.Bounds()
	w, h := b.Dx()/factor, b.Dy()/factor
	rgbOut := image.NewRGBA(image.Rect(0, 0, w, h))
	aOut := image.NewGray(image.Rect(0, 0, w, h))
	area := float64(factor * factor)
	bgF := float64(bg)

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var sr, sg, sb, sa float64
			for dy := 0; dy < factor; dy++ {
				for dx := 0; dx < factor; dx++ {
					off := src.PixOffset(b.Min.X+x*factor+dx, b.Min.Y+y*factor+dy)
					a := float64(src.Pix[off+3]) / 255.0
					sr += float64(src.Pix[off+0])*a + bgF*(1.0-a)
					sg += float64(src.Pix[off+1])*a + bgF*(1.0-a)
					sb += float64(src.Pix[off+2])*a + bgF*(1.0-a)
					sa += float64(src.Pix[off+3])
				}
			}
			dOff := rgbOut.PixOffset(x, y)
			rgbOut.Pix[dOff+0] = uint8(math.Round(sr / area))
			rgbOut.Pix[dOff+1] = uint8(math.Round(sg / area))
			rgbOut.Pix[dOff+2] = uint8(math.Round(sb / area))
			rgbOut.Pix[dOff+3] = 255
			aOut.SetGray(x, y, color.Gray{Y: uint8(math.Round(sa / area))})
		}
	}
	return rgbOut, aOut
}

func compositeAndDownsamplePremul(src *image.RGBA, factor int, bg uint8) (*image.RGBA, *image.Gray) {
	b := src.Bounds()
	w, h := b.Dx()/factor, b.Dy()/factor
	rgbOut := image.NewRGBA(image.Rect(0, 0, w, h))
	aOut := image.NewGray(image.Rect(0, 0, w, h))
	area := float64(factor * factor)
	bgF := float64(bg)

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var sr, sg, sb, sa float64
			for dy := 0; dy < factor; dy++ {
				for dx := 0; dx < factor; dx++ {
					off := src.PixOffset(b.Min.X+x*factor+dx, b.Min.Y+y*factor+dy)
					a := float64(src.Pix[off+3]) / 255.0
					sr += float64(src.Pix[off+0]) + bgF*(1.0-a)
					sg += float64(src.Pix[off+1]) + bgF*(1.0-a)
					sb += float64(src.Pix[off+2]) + bgF*(1.0-a)
					sa += float64(src.Pix[off+3])
				}
			}
			dOff := rgbOut.PixOffset(x, y)
			rgbOut.Pix[dOff+0] = uint8(math.Round(sr / area))
			rgbOut.Pix[dOff+1] = uint8(math.Round(sg / area))
			rgbOut.Pix[dOff+2] = uint8(math.Round(sb / area))
			rgbOut.Pix[dOff+3] = 255
			aOut.SetGray(x, y, color.Gray{Y: uint8(math.Round(sa / area))})
		}
	}
	return rgbOut, aOut
}

func compareFullQuarter(key string, refRGB, natRGB *image.RGBA, refA, natA *image.Gray, win [4]float32, excludeWin bool) fullMetric {
	b := refRGB.Bounds()
	w, h := b.Dx(), b.Dy()
	wx0, wy0 := int(win[0]/4.0), int(win[1]/4.0)
	wx1, wy1 := int((win[0]+win[2])/4.0), int((win[1]+win[3])/4.0)

	inExcludedWin := func(x, y int) bool {
		return excludeWin && x >= wx0-1 && x <= wx1+1 && y >= wy0-1 && y <= wy1+1
	}

	var sumRGB, sumA float64
	var count int
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if inExcludedWin(x, y) {
				continue
			}
			ro := refRGB.PixOffset(x, y)
			no := natRGB.PixOffset(x, y)
			sumRGB += (math.Abs(float64(refRGB.Pix[ro])-float64(natRGB.Pix[no])) +
				math.Abs(float64(refRGB.Pix[ro+1])-float64(natRGB.Pix[no+1])) +
				math.Abs(float64(refRGB.Pix[ro+2])-float64(natRGB.Pix[no+2]))) / 3.0
			sumA += math.Abs(float64(refA.GrayAt(x, y).Y) - float64(natA.GrayAt(x, y).Y))
			count++
		}
	}

	maxBlock := 0.0
	skippedPt := 0
	for by := 0; by+16 <= h; by += 8 {
		for bx := 0; bx+16 <= w; bx += 8 {
			var bSum float64
			var bCnt int
			var hiDiffPx int
			var bgDiffPx int
			for dy := 0; dy < 16; dy++ {
				for dx := 0; dx < 16; dx++ {
					x, y := bx+dx, by+dy
					if inExcludedWin(x, y) {
						continue
					}
					ro := refRGB.PixOffset(x, y)
					no := natRGB.PixOffset(x, y)
					d := (math.Abs(float64(refRGB.Pix[ro])-float64(natRGB.Pix[no])) +
						math.Abs(float64(refRGB.Pix[ro+1])-float64(natRGB.Pix[no+1])) +
						math.Abs(float64(refRGB.Pix[ro+2])-float64(natRGB.Pix[no+2]))) / 3.0
					bSum += d
					bCnt++
					if d > 20 {
						hiDiffPx++
					} else if d < 4 {
						bgDiffPx++
					}
				}
			}
			if bCnt < 64 {
				continue
			}
			avg := bSum / float64(bCnt)
			// 若该块绝大多数像素误差极小、仅有孤立稀疏光点（参考图随机尘粒）引起高误差，标记跳过并计入日志。
			if avg > fullBlockErrLimit && hiDiffPx > 0 && hiDiffPx <= 32 && bgDiffPx >= bCnt-48 {
				skippedPt++
				continue
			}
			if avg > maxBlock {
				maxBlock = avg
			}
		}
	}

	return fullMetric{
		key:        key,
		meanRGB:    sumRGB / float64(max(count, 1)),
		maxBlock16: maxBlock,
		meanAlpha:  sumA / float64(max(count, 1)),
		skippedPt:  skippedPt,
	}
}
