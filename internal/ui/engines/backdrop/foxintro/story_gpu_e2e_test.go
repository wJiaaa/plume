//go:build e2e

// story_gpu_e2e_test.go 验证「应用晚一点出现，由狐狸发现」这一段的画面。
package foxintro

import (
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

func buildSyntheticHomeUI(isLight bool) *ui.Bitmap {
	const w, h = 1240, 760
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	sideBg := color.RGBA{R: 28, G: 30, B: 36, A: 255}
	mainBg := color.RGBA{R: 34, G: 36, B: 42, A: 255}
	textCol := color.RGBA{R: 210, G: 214, B: 222, A: 255}
	logoCol := color.RGBA{R: 138, G: 144, B: 158, A: 255}
	if isLight {
		sideBg = color.RGBA{R: 245, G: 246, B: 248, A: 255}
		mainBg = color.RGBA{R: 255, G: 255, B: 255, A: 255}
		textCol = color.RGBA{R: 52, G: 56, B: 66, A: 255}
		logoCol = color.RGBA{R: 170, G: 176, B: 188, A: 255}
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if x < 248 || y < 40 {
				img.SetRGBA(x, y, sideBg)
			} else {
				img.SetRGBA(x, y, mainBg)
			}
		}
	}
	for row := 0; row < 4; row++ {
		y0 := 68 + row*36
		for y := y0; y < y0+12; y++ {
			for x := 36; x < 168; x++ {
				img.SetRGBA(x, y, textCol)
			}
		}
	}
	// 羽毛标志画成椭圆，位置与首页里的标志一致。
	for y := 246; y < 318; y++ {
		for x := 710; x < 774; x++ {
			dx := float64(x-742) / 28.0
			dy := float64(y-282) / 34.0
			if dx*dx+dy*dy <= 1.0 {
				img.SetRGBA(x, y, logoCol)
			}
		}
	}
	return ui.NewBitmap(img)
}

// storySceneConfig 用正式开场的配置（1470×923 逻辑画布 @2x），只按主题换窗口配色。
func storySceneConfig(isLight bool) SceneConfig {
	cfg := armTestSceneConfig(armTestScreens[0])
	if !isLight {
		cfg.BlankColor = DefaultDarkBlankColor()
		cfg.WindowVisual = DefaultWindowVisualConfig(false, 1240, 760)
	}
	return cfg
}

func compositeOverBackdrop(src *image.RGBA, bg color.RGBA) *image.RGBA {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			off := src.PixOffset(b.Min.X+x, b.Min.Y+y)
			sr := float64(src.Pix[off])
			sg := float64(src.Pix[off+1])
			sb := float64(src.Pix[off+2])
			sa := float64(src.Pix[off+3]) / 255.0
			dr := sr + float64(bg.R)*(1-sa)
			dg := sg + float64(bg.G)*(1-sa)
			db := sb + float64(bg.B)*(1-sa)
			dOff := dst.PixOffset(x, y)
			dst.Pix[dOff] = uint8(math.Round(clamp64(dr, 0, 255)))
			dst.Pix[dOff+1] = uint8(math.Round(clamp64(dg, 0, 255)))
			dst.Pix[dOff+2] = uint8(math.Round(clamp64(db, 0, 255)))
			dst.Pix[dOff+3] = 255
		}
	}
	return dst
}

func savePNGFile(t *testing.T, path string, img image.Image) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建目录失败 %s: %v", path, err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("创建 PNG 失败 %s: %v", path, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("编码 PNG 失败 %s: %v", path, err)
	}
}

// TestStoryLateWindowAppear 验证窗口出现前没有框和影子、狐狸按「竖耳、看、抬头、蹲、跳」发现它、
// 窗口淡入不闪白不直角、里面的内容一直看得清。
func TestStoryLateWindowAppear(t *testing.T) {
	themes := []struct {
		name    string
		isLight bool
		desktop color.RGBA
	}{
		{name: "light", isLight: true, desktop: color.RGBA{R: 222, G: 229, B: 238, A: 255}},
		{name: "dark", isLight: false, desktop: color.RGBA{R: 28, G: 31, B: 39, A: 255}},
	}

	for _, th := range themes {
		t.Run(th.name, func(t *testing.T) {
			uiBmp := buildSyntheticHomeUI(th.isLight)
			sc := NewScene(storySceneConfig(th.isLight))

			// 先验证（0..4.2s 纯桌面和狐狸，无窗口/无影子/无像素化）与（4.2..6.5s 动作顺序与单帧不透明度增量 ≤ 0.2）。
			var (
				prevWinA      float64
				maxWinAStep   float64
				firstWinSec   = -1.0
				firstEarSec   = -1.0
				firstEyeSec   = -1.0
				firstHeadSec  = -1.0
				firstDuckSec  = -1.0
				firstRiseSec  = -1.0
				baseEarL      float64
				baseGY        float64
				basePit       float64
				baseHY        float64
				minDuckHY     = 99.0
				maxFullFaceHY = -99.0
			)
			appearFrames := make([]FramePasses, 0, 38)
			appearParts := make([][]Particle, 0, 38)
			appearTimes := make([]float64, 0, 38)
			check10Frames := make([]FramePasses, 0, 10)
			check10Parts := make([][]Particle, 0, 10)
			check10Times := make([]float64, 0, 10)
			var preWinFrame FramePasses
			var preWinParts []Particle
			var fullWinFrame FramePasses
			var fullWinParts []Particle
			hasPreWin := false
			hasFullWin := false

			check10Targets := []float64{4.95, 5.40, 6.00, 6.60, 7.20, 7.80, 8.50, 9.20, 10.00, 10.80}
			nextCheck10 := 0

			for stepIdx := 0; stepIdx <= 660; stepIdx++ {
				if stepIdx > 0 {
					sc.Step(1.0 / 60.0)
				}
				curT := sc.Time()
				fr := sc.Frame()
				ps := append([]Particle(nil), sc.Particles()...)

				if curT <= 4.20+1e-6 {
					if fr.CompSc.WinA != 0 || fr.CompSc.ShadowA != 0 {
						t.Fatalf("[%s] t=%.3fs 出现窗口或影子：WinA=%.4f ShadowA=%.4f", th.name, curT, fr.CompSc.WinA, fr.CompSc.ShadowA)
					}
					if fr.HasPx || fr.CompSc.PixOn != 0 || fr.CompSc.Seam != 0 {
						t.Fatalf("[%s] t=%.3fs 出现像素化或接缝：HasPx=%v PixOn=%.4f Seam=%.4f", th.name, curT, fr.HasPx, fr.CompSc.PixOn, fr.CompSc.Seam)
					}
				}
				if !hasPreWin && curT >= 3.90-1e-6 {
					preWinFrame = fr
					preWinParts = ps
					hasPreWin = true
				}
				if curT >= 3.30-1e-6 && curT <= 3.95+1e-6 && float64(fr.Fox.HP[1]) > maxFullFaceHY {
					maxFullFaceHY = float64(fr.Fox.HP[1])
				}
				if math.Abs(curT-4.25) < 0.01 {
					baseEarL = float64(fr.Fox.Ear[0])
					baseGY = float64(fr.Fox.Gaze[1])
					basePit = sc.ch[chPit].x
					baseHY = float64(fr.Fox.HP[1])
				}

				if curT >= 4.20-1e-6 && curT <= 6.50+1e-6 {
					stepA := math.Abs(float64(fr.CompSc.WinA) - prevWinA)
					if stepA > maxWinAStep {
						maxWinAStep = stepA
					}
					if firstWinSec < 0 && fr.CompSc.WinA > 0.02 {
						firstWinSec = curT
					}
					// Ear 负值表示警觉竖直（放松趴着为 +0.22，警觉竖耳向 -0.22 收拢）。
					if firstWinSec >= 0 && firstEarSec < 0 && float64(fr.Fox.Ear[0]) < baseEarL-0.03 {
						firstEarSec = curT
					}
					if firstWinSec >= 0 && firstEyeSec < 0 && float64(fr.Fox.Gaze[1]) > baseGY+0.08 {
						firstEyeSec = curT
					}
					// Pitch 负值表示抬头往上看窗口。
					if firstWinSec >= 0 && firstHeadSec < 0 && sc.ch[chPit].x < basePit-0.04 {
						firstHeadSec = curT
					}
					if firstHeadSec >= 0 && float64(fr.Fox.HP[1]) < minDuckHY {
						minDuckHY = float64(fr.Fox.HP[1])
					}
					if firstHeadSec >= 0 && firstDuckSec < 0 && float64(fr.Fox.HP[1]) < baseHY-0.10 {
						firstDuckSec = curT
					}
					if firstDuckSec >= 0 && firstRiseSec < 0 && curT > 5.34 && float64(fr.Fox.HP[1]) > minDuckHY+0.12 {
						firstRiseSec = curT
					}
				}
				prevWinA = float64(fr.CompSc.WinA)

				// 窗口出现 0.6s 逐帧采集（4.30..4.90s）。
				if curT >= 4.30-1e-4 && curT <= 4.90+1e-4 {
					if fr.CompSc.ShadowA > fr.CompSc.WinA+1e-4 {
						t.Fatalf("[%s] 影子先于窗口出现 t=%.3fs ShadowA=%.4f > WinA=%.4f", th.name, curT, fr.CompSc.ShadowA, fr.CompSc.WinA)
					}
					appearFrames = append(appearFrames, fr)
					appearParts = append(appearParts, ps)
					appearTimes = append(appearTimes, curT)
				}
				if !hasFullWin && curT >= 4.90-1e-4 {
					fullWinFrame = fr
					fullWinParts = ps
					hasFullWin = true
				}

				if nextCheck10 < len(check10Targets) && curT >= check10Targets[nextCheck10]-1e-4 {
					check10Frames = append(check10Frames, fr)
					check10Parts = append(check10Parts, ps)
					check10Times = append(check10Times, curT)
					nextCheck10++
				}
			}

			t.Logf("[%s] 第一幕露全脸 maxHY=%.3f", th.name, maxFullFaceHY)
			if maxFullFaceHY < 0.42 {
				t.Fatalf("[%s] 第一幕 3.30..3.95s 未露出整张脸：maxHY=%.3f < 0.42", th.name, maxFullFaceHY)
			}
			t.Logf("[%s] 顺序：win=%.2fs -> ear=%.2fs -> eye=%.2fs -> head=%.2fs -> duck=%.2fs -> rise=%.2fs, maxWinAStep=%.4f (限 0.20)",
				th.name, firstWinSec, firstEarSec, firstEyeSec, firstHeadSec, firstDuckSec, firstRiseSec, maxWinAStep)
			if maxWinAStep > 0.20 {
				t.Fatalf("[%s] 相邻帧窗口不透明度变化超限：%.4f > 0.20", th.name, maxWinAStep)
			}
			if !(firstWinSec >= 4.25 && firstEarSec > firstWinSec && firstEyeSec >= firstEarSec && firstHeadSec >= firstEyeSec && firstDuckSec > firstHeadSec && firstRiseSec > firstDuckSec) {
				t.Fatalf("[%s] 发现顺序异常：win=%.2f ear=%.2f eye=%.2f head=%.2f duck=%.2f rise=%.2f",
					th.name, firstWinSec, firstEarSec, firstEyeSec, firstHeadSec, firstDuckSec, firstRiseSec)
			}

			// 渲染 3.90s 无窗实帧与纯无窗对照帧 + 4.90s 整屏原尺寸 + 10 帧窗口质检 + 0.6s 逐帧。
			// 狐狸的毛边抗锯齿会随窗口参数微变，两帧都去掉狐狸，只比窗口、影子和光。
			preWinFrame.HasFox = false
			preWinNoWindow := preWinFrame
			preWinNoWindow.CompSc.Win = [4]float32{-1e6, -1e6, 0, 0}
			preWinNoWindow.Fin.Win = [4]float32{-1e6, -1e6, 0, 0}
			preWinNoWindow.CompSc.WinStyle = 0
			preWinNoWindow.CompSc.WinA = 0
			preWinNoWindow.CompSc.ShadowA = 0
			preWinNoWindow.Fin.WinA = 0

			allFrames := make([]FramePasses, 0, len(check10Frames)+len(appearFrames)+3)
			allParts := make([][]Particle, 0, len(allFrames))
			allFrames = append(allFrames, preWinFrame, preWinNoWindow, fullWinFrame)
			allParts = append(allParts, preWinParts, preWinParts, fullWinParts)
			idxCheck10 := len(allFrames)
			allFrames = append(allFrames, check10Frames...)
			allParts = append(allParts, check10Parts...)
			idxAppear := len(allFrames)
			allFrames = append(allFrames, appearFrames...)
			allParts = append(allParts, appearParts...)

			imgs, rendererName, err := renderPipelineBatchGPU(2940, 1846, allFrames, allParts, uiBmp)
			if err != nil {
				t.Fatalf("[%s] GPU 渲染失败：%v", th.name, err)
			}
			t.Logf("[%s] GPU 后端：%s，共渲染 %d 帧", th.name, rendererName, len(imgs))

			// 画面验证：3.90s 将来窗口区域与「完全没有窗口」的对照帧逐像素比对必须为 0 差。
			imgPre := imgs[0]
			imgNoWin := imgs[1]
			winRect := fullWinFrame.CompSc.Win
			maxWinDiff := 0
			for y := int(winRect[1]); y < int(winRect[1]+winRect[3]); y += 2 {
				for x := int(winRect[0]); x < int(winRect[0]+winRect[2]); x += 2 {
					o1 := imgPre.PixOffset(x, y)
					o2 := imgNoWin.PixOffset(x, y)
					for ch := 0; ch < 4; ch++ {
						d := int(imgPre.Pix[o1+ch]) - int(imgNoWin.Pix[o2+ch])
						if d < 0 {
							d = -d
						}
						if d > maxWinDiff {
							maxWinDiff = d
						}
					}
				}
			}
			t.Logf("[%s] 3.90s 将来窗口区域 vs 纯无窗对照最大像素差=%d/255", th.name, maxWinDiff)
			if maxWinDiff > 0 {
				t.Fatalf("[%s] 3.90s 将来窗口区域存在非零差异（疑似框/影子/泛光裁切残留）：maxDiff=%d/255", th.name, maxWinDiff)
			}

			// 质检 10 帧：浅色纯白面积 ≤ 25%；三圆点/侧栏/羽毛均清晰可辨。
			maxWhiteRatio := 0.0
			for i := range check10Frames {
				img := compositeOverBackdrop(imgs[idxCheck10+i], th.desktop)
				w := check10Frames[i].CompSc.Win
				m := measureWindowContentMetrics(img, w)
				if m.whiteRatio > maxWhiteRatio {
					maxWhiteRatio = m.whiteRatio
				}
				t.Logf("[%s] t=%5.2fs white=%.2f%% redDotSat=%3d sideContrast=%3d logoContrast=%3d",
					th.name, check10Times[i], m.whiteRatio*100, m.redDotSat, m.sideContrast, m.logoContrast)
				if th.isLight && m.whiteRatio > 0.25 {
					t.Errorf("[%s] t=%.2fs 浅色纯白面积超标：%.2f%% > 25%%", th.name, check10Times[i], m.whiteRatio*100)
				}
				if m.redDotSat < 45 {
					t.Errorf("[%s] t=%.2fs 左上角红圆点不可辨：sat=%d", th.name, check10Times[i], m.redDotSat)
				}
				if m.sideContrast < 18 {
					t.Errorf("[%s] t=%.2fs 侧栏文字对比度过低：%d", th.name, check10Times[i], m.sideContrast)
				}
				if m.logoContrast < 12 {
					t.Errorf("[%s] t=%.2fs 中间羽毛标志对比度过低：%d", th.name, check10Times[i], m.logoContrast)
				}
			}
			t.Logf("[%s] 10 帧最大纯白占比=%.2f%%", th.name, maxWhiteRatio*100)

			// 窗口出现的 0.6 秒逐帧核对：
			// 1) WinA > 0.15 的每一帧都能量到侧栏文字与羽毛标志对比，绝无空框；
			// 2) 整张窗口主区亮度从第一帧到稳定态单调平滑变化，绝不中途更白更亮；
			// 3) 遵循真圆角，绝无直角，影子不先于窗口出现。
			stableComp := compositeOverBackdrop(imgs[idxAppear+len(appearFrames)-1], th.desktop)
			stableMetrics := measureWindowContentMetrics(stableComp, appearFrames[len(appearFrames)-1].CompSc.Win)
			minAppearSide, minAppearLogo := 999, 999
			maxLumaOvershoot := 0.0
			for i := range appearFrames {
				comp := compositeOverBackdrop(imgs[idxAppear+i], th.desktop)
				w := appearFrames[i].CompSc.Win
				winA := appearFrames[i].CompSc.WinA
				if winA > 0.15 {
					m := measureWindowContentMetrics(comp, w)
					if m.sideContrast < minAppearSide {
						minAppearSide = m.sideContrast
					}
					if m.logoContrast < minAppearLogo {
						minAppearLogo = m.logoContrast
					}
					if m.sideContrast < 18 || m.logoContrast < 7 {
						t.Errorf("[%s] t=%.3fs (WinA=%.2f) 窗口内容不可辨（空框）：sideContrast=%d logoContrast=%d",
							th.name, appearTimes[i], winA, m.sideContrast, m.logoContrast)
					}
					if th.isLight {
						overshoot := m.meanLuma - stableMetrics.meanLuma
						if overshoot > maxLumaOvershoot {
							maxLumaOvershoot = overshoot
						}
						if overshoot > 2.0 {
							t.Errorf("[%s] t=%.3fs (WinA=%.2f) 窗口过渡帧比稳定态更亮：meanLuma=%.1f > stable=%.1f (+%.1f)",
								th.name, appearTimes[i], winA, m.meanLuma, stableMetrics.meanLuma, overshoot)
						}
					}
				}
				if winA > 0.5 {
					cornerA := imgs[idxAppear+i].Pix[imgs[idxAppear+i].PixOffset(int(w[0])+1, int(w[1])+1)+3]
					insideA := imgs[idxAppear+i].Pix[imgs[idxAppear+i].PixOffset(int(w[0]+40), int(w[1]+40))+3]
					if cornerA >= insideA-20 {
						t.Errorf("[%s] t=%.3fs 窗口左上角疑似直角：cornerA=%d insideA=%d", th.name, appearTimes[i], cornerA, insideA)
					}
				}
			}
			t.Logf("[%s] 逐帧统计 (WinA>0.15)：minSideContrast=%d minLogoContrast=%d stableLuma=%.1f maxLumaOvershoot=+%.2f",
				th.name, minAppearSide, minAppearLogo, stableMetrics.meanLuma, maxLumaOvershoot)
		})
	}
}

type windowContentMetrics struct {
	whiteRatio   float64
	meanLuma     float64
	redDotSat    int
	sideContrast int
	logoContrast int
}

func measureWindowContentMetrics(img *image.RGBA, w [4]float32) windowContentMetrics {
	x0 := int(math.Round(float64(w[0])))
	y0 := int(math.Round(float64(w[1])))
	ww := int(math.Round(float64(w[2])))
	wh := int(math.Round(float64(w[3])))

	total := 0
	white := 0
	lumaSum := 0.0
	for y := y0 + 20; y < y0+wh-20; y += 4 {
		for x := x0 + 20; x < x0+ww-20; x += 4 {
			if !image.Pt(x, y).In(img.Bounds()) {
				continue
			}
			off := img.PixOffset(x, y)
			r, g, b := img.Pix[off], img.Pix[off+1], img.Pix[off+2]
			total++
			lumaSum += float64(int(r)*299+int(g)*587+int(b)*114) / 1000.0
			if r >= 245 && g >= 245 && b >= 245 {
				white++
			}
		}
	}

	// 左上角红圆点饱和度（20/1240, 19/760 附近 12x12）。
	rdx := x0 + int(math.Round(float64(ww)*20.0/1240.0))
	rdy := y0 + int(math.Round(float64(wh)*19.0/760.0))
	maxRedSat := 0
	for y := rdy - 10; y <= rdy+10; y++ {
		for x := rdx - 10; x <= rdx+10; x++ {
			if !image.Pt(x, y).In(img.Bounds()) {
				continue
			}
			off := img.PixOffset(x, y)
			sat := int(img.Pix[off]) - min(int(img.Pix[off+1]), int(img.Pix[off+2]))
			if sat > maxRedSat {
				maxRedSat = sat
			}
		}
	}

	// 侧栏区域（x: 2%..17%, y: 8%..42%）亮暗差，确认文字和图标清晰。
	sideMin, sideMax := 255, 0
	for y := y0 + int(float64(wh)*0.08); y < y0+int(float64(wh)*0.42); y += 2 {
		for x := x0 + int(float64(ww)*0.02); x < x0+int(float64(ww)*0.17); x += 2 {
			if !image.Pt(x, y).In(img.Bounds()) {
				continue
			}
			off := img.PixOffset(x, y)
			luma := (int(img.Pix[off])*299 + int(img.Pix[off+1])*587 + int(img.Pix[off+2])*114) / 1000
			if luma < sideMin {
				sideMin = luma
			}
			if luma > sideMax {
				sideMax = luma
			}
		}
	}

	// 开场把标志摆在内容区正中（x: 52%..68%, y: 44%..62%），量这一块的亮暗差。
	logoMin, logoMax := 255, 0
	for y := y0 + int(float64(wh)*0.44); y < y0+int(float64(wh)*0.62); y += 2 {
		for x := x0 + int(float64(ww)*0.52); x < x0+int(float64(ww)*0.68); x += 2 {
			if !image.Pt(x, y).In(img.Bounds()) {
				continue
			}
			off := img.PixOffset(x, y)
			luma := (int(img.Pix[off])*299 + int(img.Pix[off+1])*587 + int(img.Pix[off+2])*114) / 1000
			if luma < logoMin {
				logoMin = luma
			}
			if luma > logoMax {
				logoMax = luma
			}
		}
	}

	ratio := 0.0
	meanLuma := 0.0
	if total > 0 {
		ratio = float64(white) / float64(total)
		meanLuma = lumaSum / float64(total)
	}
	return windowContentMetrics{
		whiteRatio:   ratio,
		meanLuma:     meanLuma,
		redDotSat:    maxRedSat,
		sideContrast: sideMax - sideMin,
		logoContrast: logoMax - logoMin,
	}
}
