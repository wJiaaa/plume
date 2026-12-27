//go:build e2e

// scene_gpu_e2e_test.go 用纯 Go 开场编排产出的参数驱动毛绒狐狸着色器，渲染关键时刻并与样片并排比对。
package foxintro

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSceneFoxShots(t *testing.T) {
	refDir := resolveRefDir()
	if refDir == "" {
		t.Skip("未设置 PLUME_FOX_REF 且本地无参考目录，跳过开场编排渲染比对")
	}
	shotsDir := strings.TrimSpace(os.Getenv("PLUME_FOX_SHOTS_DIR"))

	cfg := defaultRefSceneConfig(t, refDir)
	scene := NewScene(cfg)

	targets := []float64{5.0, 8.7, 11.5}
	foxParams := make([]Params, len(targets))
	foxHas := make([]bool, len(targets))
	keys := make([]string, len(targets))

	for i, targetT := range targets {
		for scene.Time() < targetT-1e-6 {
			scene.Step(1.0 / 60.0)
		}
		frame := scene.Frame()
		foxHas[i] = frame.HasFox
		foxParams[i] = frame.Fox
		keys[i] = fmt.Sprintf("%04.1f", targetT)
		if !frame.HasFox {
			t.Fatalf("t=%.1f 期望存在 fox 渲染参数", targetT)
		}
	}

	imgs, rendererName, err := renderBatchGPU(cfg.CanvasW, cfg.CanvasH, foxParams, foxHas)
	if err != nil {
		t.Fatalf("GPU 批量渲染开场狐狸画面失败：%v", err)
	}
	t.Logf("渲染后端：%s，时刻：%v", rendererName, keys)

	for i, key := range keys {
		refImg, err := loadPNGAsRGBA(filepath.Join(refDir, key+"-fox.png"))
		if err != nil {
			t.Fatalf("读取参考图 %s-fox.png 失败：%v", key, err)
		}
		nativeSRGB := decodeAndToneMapImage(imgs[i])
		refQuarter := downsampleBox(refImg, 4)
		natQuarter := downsampleBox(nativeSRGB, 4)
		m := compareFoxQuarter(key, refQuarter, natQuarter)
		t.Logf("[SCENE-FOX] t=%s covPx=%6d meanErr=%5.3f/255 maxBlock16=%5.3f/255",
			m.key, m.covPx, m.meanErr, m.maxBlock16)

		if shotsDir != "" {
			outPath := filepath.Join(shotsDir, key+"-fox.png")
			if err := saveCompareStrip(outPath, refQuarter, natQuarter, 1); err != nil {
				t.Fatalf("保存并排对照图 %s 失败：%v", outPath, err)
			}
		}
		if m.meanErr > foxMeanErrLimit || m.maxBlock16 > foxBlockErrLimit {
			t.Errorf("[SCENE-FOX] t=%s 超标：meanErr=%.3f/255 (限 %.1f), maxBlock16=%.3f/255 (限 %.1f)",
				m.key, m.meanErr, foxMeanErrLimit, m.maxBlock16, foxBlockErrLimit)
		}
	}
}
