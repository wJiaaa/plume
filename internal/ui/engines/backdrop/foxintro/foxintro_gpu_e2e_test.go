//go:build e2e

package foxintro

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/plugins/render"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	foxMeanErrLimit  = 3.0
	foxBlockErrLimit = 14.0
	pxDiffRatioLimit = 0.02
	pxDiffChanThresh = 3

	sampleCanvasW = 2940
	sampleCanvasH = 1846
)

type foxMetric struct {
	key        string
	covPx      int
	meanErr    float64
	maxBlock16 float64
}

type pxMetric struct {
	key          string
	totalCells   int
	mismatchGt2  int
	mismatchGt3  int
	mismatchRate float64
	meanErr      float64
}

type sampleManifest struct {
	Samples []sampleEntry `json:"samples"`
}

type sampleEntry struct {
	Key string `json:"key"`
	Fox Params `json:"fox"`
	Px  Params `json:"px"`
}

// sampleTimes 是标准图覆盖的 6 个时刻：第一个是毛绒正脸，其余落在毛绒与像素同时在画的扒窗段落里。
var sampleTimes = []float64{5.0, 7.5, 8.2, 8.8, 9.5, 10.3}

// updateFoxSamples 用正式开场的当前画面重写 testdata 里的参数与标准图。
func updateFoxSamples(t *testing.T) {
	t.Helper()
	sc := NewScene(armTestSceneConfig(armTestScreens[0]))
	var manifest sampleManifest
	var fox, px []Params
	var hasFox, hasPx []bool
	for _, at := range sampleTimes {
		for sc.Time() < at-1e-9 {
			sc.Step(1.0 / 60.0)
		}
		fr := sc.Frame()
		if !fr.HasFox {
			t.Fatalf("%.1f 秒缺少毛绒画面", at)
		}
		fr.Fox = fr.Fox.Scale(float32(sampleCanvasW) / float32(fr.Fox.CanvasW))
		fr.Fox.CanvasW, fr.Fox.CanvasH = sampleCanvasW, sampleCanvasH
		manifest.Samples = append(manifest.Samples, sampleEntry{Key: fmt.Sprintf("%04.1f", at), Fox: fr.Fox, Px: fr.Px})
		fox, px = append(fox, fr.Fox), append(px, fr.Px)
		hasFox, hasPx = append(hasFox, true), append(hasPx, fr.HasPx)
	}
	foxImgs, _, err := renderBatchGPU(sampleCanvasW, sampleCanvasH, fox, hasFox)
	if err != nil {
		t.Fatalf("渲染毛绒标准图失败：%v", err)
	}
	pxImgs, _, err := renderBatchGPU(128, 128, px, hasPx)
	if err != nil {
		t.Fatalf("渲染像素标准图失败：%v", err)
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("编码样本参数失败：%v", err)
	}
	if err := os.WriteFile(filepath.Join("testdata", "samples.json"), append(data, '\n'), 0o644); err != nil {
		t.Fatalf("写入样本参数失败：%v", err)
	}
	for i, s := range manifest.Samples {
		savePNGFile(t, filepath.Join("testdata", s.Key+"-fox-q8.png"), downsampleBox(decodeAndToneMapImage(foxImgs[i]), 8))
		if hasPx[i] {
			savePNGFile(t, filepath.Join("testdata", s.Key+"-px-128.png"), decodeAndToneMapImage(pxImgs[i]))
		}
	}
}

// TestFoxSampleGPU 用仓库内 6 个时刻的参数与标准图校验狐狸着色器，防止改着色器时样子悄悄走样；
// 无显卡环境自动跳过。有意改样子后设 PLUME_FOX_UPDATE_SAMPLES=1 重写标准图。
func TestFoxSampleGPU(t *testing.T) {
	if os.Getenv("PLUME_FOX_UPDATE_SAMPLES") == "1" {
		updateFoxSamples(t)
	}
	manifestPath := filepath.Join("testdata", "samples.json")
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Skipf("未找到小样本清单 %s，跳过：%v", manifestPath, err)
	}
	var manifest sampleManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatalf("解析小样本清单失败：%v", err)
	}
	if len(manifest.Samples) == 0 {
		t.Fatalf("小样本清单为空")
	}

	foxParams := make([]Params, len(manifest.Samples))
	foxHas := make([]bool, len(manifest.Samples))
	pxParams := make([]Params, len(manifest.Samples))
	pxHas := make([]bool, len(manifest.Samples))
	for i, s := range manifest.Samples {
		foxParams[i] = s.Fox
		foxHas[i] = true
		pxParams[i] = s.Px
		pxHas[i] = s.Px.CanvasW > 0
	}

	foxImgs, rendererName, err := renderBatchGPU(sampleCanvasW, sampleCanvasH, foxParams, foxHas)
	if err != nil {
		t.Skipf("当前环境无可用 GPU，自动跳过小样本显卡校验：%v", err)
	}
	t.Logf("小样本校验渲染后端：%s", rendererName)
	for i, s := range manifest.Samples {
		refDown, err := loadPNGAsRGBA(filepath.Join("testdata", s.Key+"-fox-q8.png"))
		if err != nil {
			t.Fatalf("读取小样本图 %s-fox-q8.png 失败：%v", s.Key, err)
		}
		natDown := downsampleBox(decodeAndToneMapImage(foxImgs[i]), 8)
		m := compareFoxQuarter(s.Key, refDown, natDown)
		t.Logf("[SAMPLE FOX] t=%s covPx=%6d meanErr=%5.3f/255 maxBlock16=%5.3f/255", m.key, m.covPx, m.meanErr, m.maxBlock16)
		if m.meanErr > foxMeanErrLimit || m.maxBlock16 > foxBlockErrLimit {
			t.Errorf("[SAMPLE FOX] t=%s 超标：meanErr=%.3f, maxBlock16=%.3f", m.key, m.meanErr, m.maxBlock16)
		}
	}

	pxImgs, _, err := renderBatchGPU(128, 128, pxParams, pxHas)
	if err != nil {
		t.Fatalf("GPU 渲染小样本 px 失败：%v", err)
	}
	for i, s := range manifest.Samples {
		if !pxHas[i] {
			continue
		}
		ref128, err := loadPNGAsRGBA(filepath.Join("testdata", s.Key+"-px-128.png"))
		if err != nil {
			t.Fatalf("读取小样本图 %s-px-128.png 失败：%v", s.Key, err)
		}
		nat128 := decodeAndToneMapImage(pxImgs[i])
		m := comparePx128(s.Key, ref128, nat128)
		t.Logf("[SAMPLE PX ] t=%s meanErr=%5.3f/255 mismatch(>3)=%4d/%d (%.3f%%)",
			m.key, m.meanErr, m.mismatchGt3, m.totalCells, m.mismatchRate*100)
		if m.mismatchRate > pxDiffRatioLimit {
			t.Errorf("[SAMPLE PX ] t=%s 超标：不一致格子比例 %.3f%%", m.key, m.mismatchRate*100)
		}
	}
}

func renderBatchGPU(w, h int, params []Params, enabled []bool) ([]*image.RGBA, string, error) {
	out := make([]*image.RGBA, len(params))
	vals := FoxShader().NewValues()
	var rendererName string

	comp := render.Composition{
		Width:      w,
		Height:     h,
		Scale:      1,
		Frames:     len(params),
		Background: style.Transparent,
		View: func(f render.Frame) {
			var el ui.Element
			el = ui.Box().Style(style.Dynamic(func() style.Attr {
				_ = f.Index()
				el.Repaint()
				return style.Of(style.Width(float32(w)), style.Height(float32(h)))
			})).Draw(func(p *ui.Painter, _ ui.Rect) {
				idx := f.Index()
				if idx < 0 || idx >= len(params) || !enabled[idx] {
					return
				}
				cur := params[idx]
				cur.CanvasW = w
				cur.CanvasH = h
				cur.T = float32(idx + 1)
				DrawWithValues(p, cur, vals)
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

func loadPNGAsRGBA(path string) (*image.RGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return nil, err
	}
	if rgba, ok := img.(*image.RGBA); ok {
		return rgba, nil
	}
	b := img.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			out.Set(x, y, img.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return out, nil
}

func decodeAndToneMapImage(src *image.RGBA) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			off := src.PixOffset(b.Min.X+x, b.Min.Y+y)
			rgb := ToneMapSRGB(src.Pix[off], src.Pix[off+1], src.Pix[off+2])
			dOff := out.PixOffset(x, y)
			out.Pix[dOff+0] = rgb[0]
			out.Pix[dOff+1] = rgb[1]
			out.Pix[dOff+2] = rgb[2]
			out.Pix[dOff+3] = 255
		}
	}
	return out
}

func downsampleBox(src *image.RGBA, factor int) *image.RGBA {
	b := src.Bounds()
	w := b.Dx() / factor
	h := b.Dy() / factor
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	area := float64(factor * factor)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var sr, sg, sb float64
			for dy := 0; dy < factor; dy++ {
				for dx := 0; dx < factor; dx++ {
					off := src.PixOffset(b.Min.X+x*factor+dx, b.Min.Y+y*factor+dy)
					sr += float64(src.Pix[off+0])
					sg += float64(src.Pix[off+1])
					sb += float64(src.Pix[off+2])
				}
			}
			dOff := out.PixOffset(x, y)
			out.Pix[dOff+0] = uint8(math.Round(sr / area))
			out.Pix[dOff+1] = uint8(math.Round(sg / area))
			out.Pix[dOff+2] = uint8(math.Round(sb / area))
			out.Pix[dOff+3] = 255
		}
	}
	return out
}

func compareFoxQuarter(key string, refImg, natImg *image.RGBA) foxMetric {
	b := refImg.Bounds()
	w, h := b.Dx(), b.Dy()
	var covSum float64
	var covPx int
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			ro := refImg.PixOffset(x, y)
			no := natImg.PixOffset(x, y)
			rr, rg, rb := refImg.Pix[ro], refImg.Pix[ro+1], refImg.Pix[ro+2]
			nr, ng, nb := natImg.Pix[no], natImg.Pix[no+1], natImg.Pix[no+2]
			if rr > 0 || rg > 0 || rb > 0 || nr > 0 || ng > 0 || nb > 0 {
				covPx++
				covSum += (math.Abs(float64(rr)-float64(nr)) +
					math.Abs(float64(rg)-float64(ng)) +
					math.Abs(float64(rb)-float64(nb))) / 3.0
			}
		}
	}

	maxBlock := 0.0
	for by := 0; by+16 <= h; by += 8 {
		for bx := 0; bx+16 <= w; bx += 8 {
			var sum float64
			for dy := 0; dy < 16; dy++ {
				for dx := 0; dx < 16; dx++ {
					ro := refImg.PixOffset(bx+dx, by+dy)
					no := natImg.PixOffset(bx+dx, by+dy)
					sum += (math.Abs(float64(refImg.Pix[ro])-float64(natImg.Pix[no])) +
						math.Abs(float64(refImg.Pix[ro+1])-float64(natImg.Pix[no+1])) +
						math.Abs(float64(refImg.Pix[ro+2])-float64(natImg.Pix[no+2]))) / 3.0
				}
			}
			avg := sum / 256.0
			if avg > maxBlock {
				maxBlock = avg
			}
		}
	}

	meanErr := 0.0
	if covPx > 0 {
		meanErr = covSum / float64(covPx)
	}
	return foxMetric{
		key:        key,
		covPx:      covPx,
		meanErr:    meanErr,
		maxBlock16: maxBlock,
	}
}

func comparePx128(key string, refImg, natImg *image.RGBA) pxMetric {
	const total = 128 * 128
	var sum float64
	var gt2, gt3 int
	for y := 0; y < 128; y++ {
		for x := 0; x < 128; x++ {
			ro := refImg.PixOffset(x, y)
			no := natImg.PixOffset(x, y)
			dr := math.Abs(float64(refImg.Pix[ro]) - float64(natImg.Pix[no]))
			dg := math.Abs(float64(refImg.Pix[ro+1]) - float64(natImg.Pix[no+1]))
			db := math.Abs(float64(refImg.Pix[ro+2]) - float64(natImg.Pix[no+2]))
			sum += (dr + dg + db) / 3.0
			maxCh := max(dr, max(dg, db))
			if maxCh > 2 {
				gt2++
			}
			if maxCh > pxDiffChanThresh {
				gt3++
			}
		}
	}
	return pxMetric{
		key:          key,
		totalCells:   total,
		mismatchGt2:  gt2,
		mismatchGt3:  gt3,
		mismatchRate: float64(gt3) / float64(total),
		meanErr:      sum / float64(total),
	}
}
