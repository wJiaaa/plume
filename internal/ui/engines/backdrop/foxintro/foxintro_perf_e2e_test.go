//go:build e2e

package foxintro

import (
	"context"
	"encoding/json"
	"image"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/render"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	perfPlayCanvasW = 1102
	perfPlayCanvasH = 692
	perfFullCanvasW = 1470
	perfFullCanvasH = 923
	perfWarmupCount = 6
	perfFrameCount  = 120
	perfMedianLimit = 8.0
)

type perfMeasureResult struct {
	wallMs   []float64
	gpuMs    []float64
	totalCBs int
	nonZero  int
}

type perfTargetSpec struct {
	label  string
	w, h   int
	scale  float32
	assert bool
}

func TestFoxGPUPerformance(t *testing.T) {
	keys := []string{"05.0", "08.7", "10.3"}
	paramsByKey, err := loadPerfParams(keys)
	if err != nil {
		t.Skipf("无法读取性能测试参数，跳过：%v", err)
	}

	hasGPUTimer := initGPUHardwareTimer()
	utilBefore := sampleGPUUtilization()

	// 先量测主播放分辨率空画布的帧基线耗时，确认非空帧耗时来自真实着色器执行。
	baseRes, rendererName, err := measureEmptyFramesGPU(perfPlayCanvasW, perfPlayCanvasH, 24, hasGPUTimer)
	if err != nil {
		t.Skipf("当前环境无可用 GPU，自动跳过性能测试：%v", err)
	}
	t.Logf("性能测试后端：%s，GPU硬件时间戳=%v，测前显卡占用=[%s]",
		rendererName, hasGPUTimer, utilBefore)
	t.Logf("空帧基线（%dx%d, 24帧）：gpuMedian=%.3fms gpuFast20Median=%.3fms wallMedian=%.3fms",
		perfPlayCanvasW, perfPlayCanvasH,
		percentileFloat(baseRes.gpuMs, 0.50), fastestFractionMedian(baseRes.gpuMs, 0.20),
		percentileFloat(baseRes.wallMs, 0.50))

	targets := []perfTargetSpec{
		{label: "1102x692", w: perfPlayCanvasW, h: perfPlayCanvasH, scale: float32(perfPlayCanvasW) / 2940.0, assert: true},
		{label: "1470x923", w: perfFullCanvasW, h: perfFullCanvasH, scale: 0.5, assert: false},
	}

	for _, target := range targets {
		for _, k := range keys {
			p := paramsByKey[k].Scale(target.scale)
			p.CanvasW = target.w
			p.CanvasH = target.h
			utilStart := sampleGPUUtilization()
			res, err := measureFoxFramesGPU(p, perfWarmupCount, perfFrameCount, hasGPUTimer)
			utilEnd := sampleGPUUtilization()
			if err != nil {
				t.Fatalf("%s 时刻 %s 性能测试失败：%v", target.label, k, err)
			}
			if res.nonZero < 1000 {
				t.Fatalf("%s 时刻 %s 渲染像素异常偏少（%d），疑似未真实绘制狐狸", target.label, k, res.nonZero)
			}

			rect := p.BoxRect()
			wallP50 := percentileFloat(res.wallMs, 0.50)
			wallP95 := percentileFloat(res.wallMs, 0.95)
			if hasGPUTimer && len(res.gpuMs) == perfFrameCount {
				gpuP50 := percentileFloat(res.gpuMs, 0.50)
				gpuP95 := percentileFloat(res.gpuMs, 0.95)
				gpuFast20P50 := fastestFractionMedian(res.gpuMs, 0.20)
				gpuMin := percentileFloat(res.gpuMs, 0.0)
				t.Logf("[PERF %s] t=%s box=%.0fx%.0f nonZeroPx=%d cbs=%d gpuFast20Median=%.3fms gpuMin=%.3fms gpuMedian=%.3fms gpuP95=%.3fms wallMedian=%.3fms wallP95=%.3fms gpuUtil=[%s -> %s]",
					target.label, k, rect.W, rect.H, res.nonZero, res.totalCBs,
					gpuFast20P50, gpuMin, gpuP50, gpuP95, wallP50, wallP95,
					utilStart, utilEnd)
				if target.assert && gpuFast20P50 > perfMedianLimit {
					t.Errorf("[PERF %s] t=%s GPU硬件最快20%%中位耗时 %.3fms 超过上限 %.1fms", target.label, k, gpuFast20P50, perfMedianLimit)
				}
				continue
			}

			t.Logf("[PERF %s] t=%s box=%.0fx%.0f nonZeroPx=%d wallMedian=%.3fms wallP95=%.3fms",
				target.label, k, rect.W, rect.H, res.nonZero, wallP50, wallP95)
			if target.assert && wallP50 > perfMedianLimit {
				t.Errorf("[PERF %s] t=%s 中位耗时 %.3fms 超过上限 %.1fms", target.label, k, wallP50, perfMedianLimit)
			}
		}
	}
}

func loadPerfParams(keys []string) (map[string]Params, error) {
	out := make(map[string]Params, len(keys))
	if refDir := strings.TrimSpace(os.Getenv("PLUME_FOX_REF")); refDir != "" {
		recs, err := loadRecordsByKey(filepath.Join(refDir, "uniforms.jsonl"))
		if err != nil {
			return nil, err
		}
		for _, k := range keys {
			if rec, ok := recs[k]; ok && rec.HasFox {
				out[k] = rec.Fox
			}
		}
		if len(out) == len(keys) {
			return out, nil
		}
	}
	data, err := os.ReadFile(filepath.Join("testdata", "samples.json"))
	if err != nil {
		return nil, err
	}
	var manifest sampleManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, err
	}
	for _, s := range manifest.Samples {
		out[s.Key] = s.Fox
	}
	return out, nil
}

func measureEmptyFramesGPU(w, h, count int, hasGPUTimer bool) (perfMeasureResult, string, error) {
	var rendererName string
	res := perfMeasureResult{
		wallMs: make([]float64, 0, count),
		gpuMs:  make([]float64, 0, count),
	}
	if hasGPUTimer {
		setGPUHardwareTimerEnabled(true)
		defer setGPUHardwareTimerEnabled(false)
	}
	last := time.Now()
	comp := render.Composition{
		Width:      w,
		Height:     h,
		Scale:      1,
		Frames:     count + 2,
		Background: style.Transparent,
		View: func(f render.Frame) {
			var el ui.Element
			el = ui.Box().Style(style.Dynamic(func() style.Attr {
				_ = f.Index()
				el.Repaint()
				return style.Of(style.Width(float32(w)), style.Height(float32(h)))
			})).Draw(func(_ *ui.Painter, _ ui.Rect) {
				_ = f.Index()
			})
		},
	}
	err := render.Frames(context.Background(), comp, render.Options{
		Renderer: render.GPU,
		Workers:  1,
		Progress: func(pr render.Progress) { rendererName = pr.Renderer },
	}, func(idx int, _ *image.RGBA) error {
		now := time.Now()
		var gpuMs float64
		var cbs int
		if hasGPUTimer {
			gpuMs, cbs = drainFrameGPUHardwareMs()
		}
		if idx >= 2 {
			res.wallMs = append(res.wallMs, float64(now.Sub(last))/float64(time.Millisecond))
			if hasGPUTimer && cbs > 0 {
				res.gpuMs = append(res.gpuMs, gpuMs)
				res.totalCBs += cbs
			}
		}
		last = now
		return nil
	})
	return res, rendererName, err
}

func measureFoxFramesGPU(p Params, warmup, count int, hasGPUTimer bool) (perfMeasureResult, error) {
	total := warmup + count
	vals := FoxShader().NewValues()
	res := perfMeasureResult{
		wallMs: make([]float64, 0, count),
		gpuMs:  make([]float64, 0, count),
	}
	if hasGPUTimer {
		setGPUHardwareTimerEnabled(true)
		defer setGPUHardwareTimerEnabled(false)
	}
	last := time.Now()

	comp := render.Composition{
		Width:      p.CanvasW,
		Height:     p.CanvasH,
		Scale:      1,
		Frames:     total,
		Background: style.Transparent,
		View: func(f render.Frame) {
			var el ui.Element
			el = ui.Box().Style(style.Dynamic(func() style.Attr {
				_ = f.Index()
				el.Repaint()
				return style.Of(style.Width(float32(p.CanvasW)), style.Height(float32(p.CanvasH)))
			})).Draw(func(painter *ui.Painter, _ ui.Rect) {
				idx := f.Index()
				cur := p
				// 每帧递增 T 使 scene.Differ 判定帧有更新，确保 GPU 逐帧真实执行着色器。
				cur.T = float32(idx + 1)
				DrawWithValues(painter, cur, vals)
			})
		},
	}

	err := render.Frames(context.Background(), comp, render.Options{
		Renderer: render.GPU,
		Workers:  1,
	}, func(idx int, img *image.RGBA) error {
		now := time.Now()
		var gpuMs float64
		var cbs int
		if hasGPUTimer {
			gpuMs, cbs = drainFrameGPUHardwareMs()
		}
		if idx >= warmup {
			res.wallMs = append(res.wallMs, float64(now.Sub(last))/float64(time.Millisecond))
			if hasGPUTimer && cbs > 0 {
				res.gpuMs = append(res.gpuMs, gpuMs)
				res.totalCBs += cbs
			}
		}
		if idx == total-1 {
			res.nonZero = countNonTransparent(img)
		}
		last = now
		return nil
	})
	return res, err
}

func percentileFloat(vals []float64, p float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	cp := make([]float64, len(vals))
	copy(cp, vals)
	sort.Float64s(cp)
	idx := int(float64(len(cp)-1) * p)
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cp) {
		idx = len(cp) - 1
	}
	return cp[idx]
}

// fastestFractionMedian 取最快的 frac 比例样本的中位数，消除本机共享 GPU 外部占用的长尾干扰。
func fastestFractionMedian(vals []float64, frac float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	cp := make([]float64, len(vals))
	copy(cp, vals)
	sort.Float64s(cp)
	n := int(float64(len(cp)) * frac)
	if n < 1 {
		n = 1
	}
	if n > len(cp) {
		n = len(cp)
	}
	return percentileFloat(cp[:n], 0.50)
}

// TestPipelineStageBreakdownGPU 分遍量测正式配置（2940×1846, foxScale=0.5）下各关键时刻的 Metal GPU 硬件耗时。
func TestPipelineStageBreakdownGPU(t *testing.T) {
	hasGPUTimer := initGPUHardwareTimer()
	if !hasGPUTimer {
		t.Skip("无 Metal GPU 硬件时间戳")
	}

	const (
		w, h     = 2940, 1846
		foxScale = 0.50
		warmup   = 4
		frames   = 16
	)
	cfg := SceneConfig{
		CanvasW:       w,
		CanvasH:       h,
		Scale:         2,
		Ground:        0,
		TargetWindow:  [4]float64{115 * 2, 81 * 2, 1240 * 2, 760 * 2},
		FoxScale:      foxScale,
		LandingCellPx: 3.0,
		BlankColor:    DefaultLightBlankColor(),
		WindowVisual:  DefaultWindowVisualConfig(true, 1240, 760),
		Radius:        10,
	}
	sc := NewScene(cfg)
	times := []float64{5.0, 8.7, 10.3, 11.35, 12.2}
	snaps := make([]struct {
		t   float64
		fp  FramePasses
		pts []Particle
	}, 0, len(times))
	for _, targetT := range times {
		for sc.Time()+1e-6 < targetT {
			sc.Step(1.0 / 60.0)
		}
		pts := append([]Particle(nil), sc.Particles()...)
		snaps = append(snaps, struct {
			t   float64
			fp  FramePasses
			pts []Particle
		}{t: sc.Time(), fp: sc.Frame(), pts: pts})
	}

	uiImg := buildTestTrafficLightUI()
	pl := NewPipeline(w, h, foxScale)
	pl.ForcePx = true
	defer pl.Close()

	measureStage := func(label string, drawFn func(p *ui.Painter, idx int)) (p50, p95 float64) {
		setGPUHardwareTimerEnabled(true)
		defer setGPUHardwareTimerEnabled(false)
		gpuMs := make([]float64, 0, frames)
		comp := render.Composition{
			Width:      w,
			Height:     h,
			Scale:      1,
			Frames:     warmup + frames,
			Background: style.Transparent,
			View: func(f render.Frame) {
				var el ui.Element
				el = ui.Box().Style(style.Dynamic(func() style.Attr {
					_ = f.Index()
					el.Repaint()
					return style.Of(style.Width(float32(w)), style.Height(float32(h)))
				})).Draw(func(painter *ui.Painter, _ ui.Rect) {
					drawFn(painter, f.Index())
				})
			},
		}
		err := render.Frames(context.Background(), comp, render.Options{
			Renderer: render.GPU,
			Workers:  1,
		}, func(idx int, _ *image.RGBA) error {
			ms, cbs := drainFrameGPUHardwareMs()
			if idx >= warmup && cbs > 0 {
				gpuMs = append(gpuMs, ms)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("stage %s 失败: %v", label, err)
		}
		return percentileFloat(gpuMs, 0.50), percentileFloat(gpuMs, 0.95)
	}

	dst := ui.Rect{W: w, H: h}
	for _, sn := range snaps {
		fp := sn.fp
		pts := sn.pts
		foxBox := fp.Fox.BoxRect()
		pxBox := fp.Px.BoxRect()

		fullP50, fullP95 := measureStage("full", func(p *ui.Painter, idx int) {
			f := fp
			f.Fox.T = float32(idx + 1)
			f.Px.T = float32(idx + 1)
			f.CompSc.Time = float32(idx + 1)
			f.Fin.Time = float32(idx + 1)
			pl.Render(p, dst, f, pts, uiImg)
		})
		foxP50, _ := measureStage("fox", func(p *ui.Painter, idx int) {
			f := fp
			f.Fox.T = float32(idx + 1)
			pl.fox.Draw(p, func(cp *ui.Painter) {
				if f.HasFox {
					DrawWithValues(cp, f.Fox, nil)
				}
			})
			p.Image(pl.fox.Bitmap(), ui.Rect{W: 1, H: 1}, ui.Contain)
		})
		pxP50, _ := measureStage("px", func(p *ui.Painter, idx int) {
			f := fp
			f.Px.T = float32(idx + 1)
			pl.px.Draw(p, func(cp *ui.Painter) {
				if f.HasPx {
					DrawWithValues(cp, f.Px, nil)
				}
			})
			p.Image(pl.px.Bitmap(), ui.Rect{W: 1, H: 1}, ui.Contain)
		})
		bgP50, _ := measureStage("bgGl", func(p *ui.Painter, idx int) {
			f := fp
			f.CompBg.Time = float32(idx + 1)
			f.CompGl.Time = float32(idx + 1)
			pl.renderBgGlPass(p, f)
			p.Image(pl.bgGl.Bitmap(), ui.Rect{W: 1, H: 1}, ui.Contain)
		})
		scP50, _ := measureStage("compSc", func(p *ui.Painter, idx int) {
			f := fp
			f.CompSc.Time = float32(idx + 1)
			pl.renderCompScPass(p, f, uiImg)
			p.Image(pl.sc.Bitmap(), ui.Rect{W: 1, H: 1}, ui.Contain)
		})
		blP50, _ := measureStage("bloom", func(p *ui.Painter, idx int) {
			pl.renderBloomPasses(p, len(pts) > 0)
			p.Image(pl.bloomSum.Bitmap(), ui.Rect{W: 1, H: 1}, ui.Contain)
		})
		finP50, _ := measureStage("fin", func(p *ui.Painter, idx int) {
			f := fp
			f.Fin.Time = float32(idx + 1)
			pl.renderFinPass(p, dst, f, len(pts) > 0, uiImg)
		})
		t.Logf("[STAGE t=%5.2fs] FULL p50=%5.2fms p95=%5.2fms | fox=%5.2fms(has=%v box=%.0fx%.0f body=%.0f) px=%5.2fms(has=%v box=%.0fx%.0f) bgGl=%4.2fms compSc=%4.2fms bloom=%4.2fms fin=%4.2fms",
			sn.t, fullP50, fullP95,
			foxP50, fp.HasFox, foxBox.W, foxBox.H, fp.Fox.Body,
			pxP50, fp.HasPx, pxBox.W, pxBox.H,
			bgP50, scP50, blP50, finP50)
	}
}
