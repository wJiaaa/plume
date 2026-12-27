//go:build e2e

package foxintro

import (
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
	"strings"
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
)

var shotTimeKeys = map[string]bool{
	"05.0": true,
	"07.5": true,
	"08.7": true,
	"09.6": true,
	"10.3": true,
	"11.5": true,
}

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

func TestFoxRefParity(t *testing.T) {
	refDir := strings.TrimSpace(os.Getenv("PLUME_FOX_REF"))
	if refDir == "" {
		t.Skip("未设置 PLUME_FOX_REF，跳过 28 时刻参考图显卡比对")
	}
	shotsDir := strings.TrimSpace(os.Getenv("PLUME_FOX_SHOTS_DIR"))

	records, err := loadRecordsByKey(filepath.Join(refDir, "uniforms.jsonl"))
	if err != nil {
		t.Fatalf("读取参考 uniforms.jsonl 失败：%v", err)
	}
	keys, err := discoverRefTimeKeys(refDir)
	if err != nil {
		t.Fatalf("扫描参考 PNG 时刻失败：%v", err)
	}
	if len(keys) != 28 {
		t.Fatalf("参考目录应有 28 个时刻 PNG，实际扫描到 %d 个：%v", len(keys), keys)
	}

	foxParams := make([]Params, len(keys))
	foxHas := make([]bool, len(keys))
	var pxKeys []string
	var pxParams []Params
	for i, k := range keys {
		rec, ok := records[k]
		if !ok {
			t.Fatalf("uniforms.jsonl 缺少时刻 %s", k)
		}
		foxHas[i] = rec.HasFox
		foxParams[i] = rec.Fox
		if rec.HasPx {
			pxKeys = append(pxKeys, k)
			pxParams = append(pxParams, rec.Px)
		}
	}

	// 批量渲染 28 帧大图（2940×1846）并做色调映射与伽马转换。
	foxImgs, rendererName, err := renderBatchGPU(2940, 1846, foxParams, foxHas)
	if err != nil {
		t.Fatalf("GPU 批量渲染 fox 画面失败：%v", err)
	}
	t.Logf("fox 渲染后端：%s，总计 %d 时刻", rendererName, len(keys))
	if !strings.Contains(strings.ToLower(rendererName), "metal") && !strings.Contains(strings.ToLower(rendererName), "d3d") && !strings.Contains(strings.ToLower(rendererName), "vulkan") && !strings.Contains(strings.ToLower(rendererName), "opengl") {
		t.Fatalf("期望使用真实 GPU 渲染，实际为 %q", rendererName)
	}

	foxFailures := 0
	for i, k := range keys {
		refImg, err := loadPNGAsRGBA(filepath.Join(refDir, k+"-fox.png"))
		if err != nil {
			t.Fatalf("读取参考图 %s-fox.png 失败：%v", k, err)
		}
		nativeSRGB := decodeAndToneMapImage(foxImgs[i])
		refQuarter := downsampleBox(refImg, 4)
		natQuarter := downsampleBox(nativeSRGB, 4)
		m := compareFoxQuarter(k, refQuarter, natQuarter)
		t.Logf("[FOX] t=%s covPx=%6d meanErr=%5.3f/255 maxBlock16=%5.3f/255", m.key, m.covPx, m.meanErr, m.maxBlock16)

		if shotsDir != "" && shotTimeKeys[k] {
			if err := saveCompareStrip(filepath.Join(shotsDir, k+"-fox.png"), refQuarter, natQuarter, 1); err != nil {
				t.Fatalf("保存对照图 %s-fox.png 失败：%v", k, err)
			}
		}
		if m.meanErr > foxMeanErrLimit || m.maxBlock16 > foxBlockErrLimit {
			foxFailures++
			t.Errorf("[FOX] t=%s 超标：meanErr=%.3f/255 (限 %.1f), maxBlock16=%.3f/255 (限 %.1f)",
				m.key, m.meanErr, foxMeanErrLimit, m.maxBlock16, foxBlockErrLimit)
		}
	}

	// 批量渲染全部有内容的 px 帧（128×128）。
	pxHas := make([]bool, len(pxParams))
	for i := range pxHas {
		pxHas[i] = true
	}
	pxImgs, pxRenderer, err := renderBatchGPU(128, 128, pxParams, pxHas)
	if err != nil {
		t.Fatalf("GPU 批量渲染 px 画面失败：%v", err)
	}
	t.Logf("px 渲染后端：%s，总计 %d 个有效时刻", pxRenderer, len(pxKeys))

	pxFailures := 0
	for i, k := range pxKeys {
		refFull, err := loadPNGAsRGBA(filepath.Join(refDir, k+"-px.png"))
		if err != nil {
			t.Fatalf("读取参考图 %s-px.png 失败：%v", k, err)
		}
		ref128 := extractRefPx128(refFull)
		nat128 := decodeAndToneMapImage(pxImgs[i])
		m := comparePx128(k, ref128, nat128)
		t.Logf("[PX ] t=%s meanErr=%5.3f/255 mismatch(>3)=%4d/%d (%.3f%%) mismatch(>2)=%4d",
			m.key, m.meanErr, m.mismatchGt3, m.totalCells, m.mismatchRate*100, m.mismatchGt2)

		if shotsDir != "" && shotTimeKeys[k] {
			if err := saveCompareStrip(filepath.Join(shotsDir, k+"-px.png"), ref128, nat128, 4); err != nil {
				t.Fatalf("保存对照图 %s-px.png 失败：%v", k, err)
			}
		}
		if m.mismatchRate > pxDiffRatioLimit {
			pxFailures++
			t.Errorf("[PX ] t=%s 超标：不一致格子比例 %.3f%% (限 %.1f%%)", m.key, m.mismatchRate*100, pxDiffRatioLimit*100)
		}
	}

	if foxFailures > 0 || pxFailures > 0 {
		t.Fatalf("参考比对存在未达标时刻：foxFailures=%d, pxFailures=%d", foxFailures, pxFailures)
	}
}

type sampleManifest struct {
	Samples []sampleEntry `json:"samples"`
}

type sampleEntry struct {
	Key string `json:"key"`
	Fox Params `json:"fox"`
	Px  Params `json:"px"`
}

// TestFoxSampleGPU 使用仓库内嵌的 6 时刻精简参数与缩小参考图做独立显卡校验，
// 无显卡环境自动跳过。
func TestFoxSampleGPU(t *testing.T) {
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
		pxHas[i] = true
	}

	foxImgs, rendererName, err := renderBatchGPU(2940, 1846, foxParams, foxHas)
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

func loadRecordsByKey(jsonlPath string) (map[string]FrameRecord, error) {
	f, err := os.Open(jsonlPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	recs, err := LoadUniformsJSONL(f)
	if err != nil {
		return nil, err
	}
	m := make(map[string]FrameRecord, len(recs))
	for _, r := range recs {
		m[fmt.Sprintf("%04.1f", r.Time)] = r
	}
	return m, nil
}

func discoverRefTimeKeys(refDir string) ([]string, error) {
	entries, err := os.ReadDir(refDir)
	if err != nil {
		return nil, err
	}
	var keys []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasSuffix(name, "-fox.png") {
			keys = append(keys, strings.TrimSuffix(name, "-fox.png"))
		}
	}
	sort.Strings(keys)
	return keys, nil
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

// extractRefPx128 从 2940×1846 的参考 *-px.png 左下角 [0..1279, 566..1845] 提取 128×128 像素网格。
// 每个网格单元覆盖 10×10 像素，取均值以消除 fin.glsl 的 ±0.5/255 抖动。
func extractRefPx128(src *image.RGBA) *image.RGBA {
	b := src.Bounds()
	yStart := b.Dy() - 1280
	out := image.NewRGBA(image.Rect(0, 0, 128, 128))
	for gy := 0; gy < 128; gy++ {
		for gx := 0; gx < 128; gx++ {
			var sr, sg, sb float64
			for dy := 0; dy < 10; dy++ {
				for dx := 0; dx < 10; dx++ {
					off := src.PixOffset(b.Min.X+gx*10+dx, b.Min.Y+yStart+gy*10+dy)
					sr += float64(src.Pix[off+0])
					sg += float64(src.Pix[off+1])
					sb += float64(src.Pix[off+2])
				}
			}
			dOff := out.PixOffset(gx, gy)
			out.Pix[dOff+0] = uint8(math.Round(sr / 100.0))
			out.Pix[dOff+1] = uint8(math.Round(sg / 100.0))
			out.Pix[dOff+2] = uint8(math.Round(sb / 100.0))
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

// saveCompareStrip 输出左样片、中差异放大 4 倍、右原生的并排对照图。
func saveCompareStrip(outPath string, refImg, natImg *image.RGBA, upscale int) error {
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	b := refImg.Bounds()
	w, h := b.Dx(), b.Dy()
	pw, ph := w*upscale, h*upscale
	out := image.NewRGBA(image.Rect(0, 0, pw*3, ph))

	fill := func(panelIdx, sx, sy int, c color.RGBA) {
		bx := panelIdx*pw + sx*upscale
		by := sy * upscale
		for dy := 0; dy < upscale; dy++ {
			for dx := 0; dx < upscale; dx++ {
				out.SetRGBA(bx+dx, by+dy, c)
			}
		}
	}

	clampByte := func(v float64) uint8 {
		if v <= 0 {
			return 0
		}
		if v >= 255 {
			return 255
		}
		return uint8(math.Round(v))
	}

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			ro := refImg.PixOffset(x, y)
			no := natImg.PixOffset(x, y)
			rr, rg, rb := refImg.Pix[ro], refImg.Pix[ro+1], refImg.Pix[ro+2]
			nr, ng, nb := natImg.Pix[no], natImg.Pix[no+1], natImg.Pix[no+2]
			dr := math.Abs(float64(rr)-float64(nr)) * 4.0
			dg := math.Abs(float64(rg)-float64(ng)) * 4.0
			db := math.Abs(float64(rb)-float64(nb)) * 4.0

			fill(0, x, y, color.RGBA{R: rr, G: rg, B: rb, A: 255})
			fill(1, x, y, color.RGBA{R: clampByte(dr), G: clampByte(dg), B: clampByte(db), A: 255})
			fill(2, x, y, color.RGBA{R: nr, G: ng, B: nb, A: 255})
		}
	}

	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, out)
}
