// status_026_test.go 先红后绿回归验证 P0 #026：
// 1. 彻底消除 StatusIsland 运行态（StateWorking）蓝色旋转转圈环；
// 2. 统一渲染 3×2 横向六点顺时针波浪呼吸脉冲点阵（无蓝圈、无圆轨残留像素、6 点顺时针轮动）；
// 3. ReduceMotion=true 与 Paused=true 严格零帧率停钟且保持清晰 6 点静帧。
package status

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestIssue026StatusIslandWorkingPulseMatrixNoBlueSpinnerAndClockStop(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{name: "light", dark: false},
		{name: "dark", dark: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := theme.Compute(tc.dark, theme.AccentBlue, 0.5)
			stateSig := ui.NewSignal(StateWorking)
			reducedSig := ui.NewSignal(false)
			const canvas = 40

			tt := ui.NewTester(func() {
				res := theme.NewResolver(func() theme.Target {
					return theme.Target{Dark: tc.dark, Accent: theme.AccentBlue, Contrast: 0.5, Reduced: reducedSig.Get()}
				})
				theme.Bind(res)
				pal := theme.Reader()
				readRed := theme.ReducedOf(pal)
				ui.Box().Style(
					s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Float),
					s.Align(s.Center), s.Justify(s.Center),
				).Children(func() {
					buildLiveRing("pulse-026-"+tc.name, pal, stateSig.Get, readRed, false)
				})
			}, canvas, canvas)
			tt.SetScale(2)
			tt.Frame()
			tt.Frame()

			cx, cy := float64(canvas), float64(canvas)
			bgRGBA := color.RGBA{R: p.Float.R, G: p.Float.G, B: p.Float.B, A: p.Float.A}
			const dx, dy = 4.2, 4.2
			pts := [6][2]float64{
				{-dx, -dy / 2}, {0, -dy / 2}, {dx, -dy / 2},
				{dx, dy / 2}, {0, dy / 2}, {-dx, dy / 2},
			}
			samplePatchDiff := func(img *image.RGBA, ox, oy float64) float64 {
				px0 := int(math.Round(cx + ox*2))
				py0 := int(math.Round(cy + oy*2))
				var sum float64
				n := 0
				for y := py0 - 1; y <= py0+1; y++ {
					for x := px0 - 1; x <= px0+1; x++ {
						sum += float64(statusColorDiffL1(img.RGBAAt(x, y), bgRGBA))
						n++
					}
				}
				return sum / float64(n)
			}

			var waveOrder []int
			for f := 0; f < 10; f++ {
				if f > 0 {
					tt.Advance(120 * time.Millisecond)
				}
				tt.Frame()
				img := tt.Image()
				cp := image.NewRGBA(img.Bounds())
				draw.Draw(cp, img.Bounds(), img, img.Bounds().Min, draw.Src)

				// 1. 强断言：指示器 16×16 区域内绝无高饱和蓝色转圈像素（B-R > 45 且 B > G+15）。
				bluePixels := 0
				for y := int(cy - 16); y < int(cy+16); y++ {
					for x := int(cx - 16); x < int(cx+16); x++ {
						px := cp.RGBAAt(x, y)
						if int(px.B)-int(px.R) > 45 && int(px.B) > int(px.G)+15 {
							bluePixels++
						}
					}
				}
				if bluePixels > 0 {
					t.Fatalf("[%s] frame %d 检出 %d 个蓝色像素（严禁残留蓝色旋转转圈环）", tc.name, f, bluePixels)
				}

				// 2. 强断言：中心空区与旧圆轨外沿（±6.2px）不得有任何圆环残留像素。
				for _, emptyPt := range [][2]float64{{0, 0}, {0, -6.2}, {0, 6.2}, {-6.5, 0}, {6.5, 0}} {
					ex := int(math.Round(cx + emptyPt[0]*2))
					ey := int(math.Round(cy + emptyPt[1]*2))
					if d := statusColorDiffL1(cp.RGBAAt(ex, ey), bgRGBA); d > 12 {
						t.Fatalf("[%s] frame %d 空区/旧圆轨 (%.1f,%.1f) 检出残留像素 diff=%d",
							tc.name, f, emptyPt[0], emptyPt[1], d)
					}
				}

				// 3. 强断言：6 颗点位全部清晰可见且呈现顺时针波浪明暗层次。
				bestI, bestV, minV := 0, -1.0, 1e9
				for i, pt := range pts {
					v := samplePatchDiff(cp, pt[0], pt[1])
					if v > bestV {
						bestV, bestI = v, i
					}
					if v < minV {
						minV = v
					}
				}
				if len(waveOrder) == 0 || waveOrder[len(waveOrder)-1] != bestI {
					waveOrder = append(waveOrder, bestI)
				}
				if minV < 80 {
					t.Fatalf("[%s] frame %d 最暗点仍应清晰可见（alpha≥0.42），实际 diff=%.1f", tc.name, f, minV)
				}
				if bestV-minV < 60 {
					t.Fatalf("[%s] frame %d 六点应有清晰波浪明暗层次，max=%.1f min=%.1f", tc.name, f, bestV, minV)
				}
			}

			if len(waveOrder) < 6 {
				t.Fatalf("[%s] 完整周期内顺时针最亮点覆盖不足 6 颗：waveOrder=%v", tc.name, waveOrder)
			}
			for i := 1; i < len(waveOrder); i++ {
				want := (waveOrder[i-1] + 1) % 6
				if waveOrder[i] != want {
					t.Fatalf("[%s] 六点呼吸脉冲未按顺时针波浪轮动：waveOrder=%v（第 %d 步期望 %d，实际 %d）",
						tc.name, waveOrder, i, want, waveOrder[i])
				}
			}

			// 4. ReduceMotion=true 时严格停钟且保持清晰 6 点静帧。
			reducedSig.Set(true)
			tt.Frame()
			fullRect := ui.Rect{X: 0, Y: 0, W: float32(canvas * 2), H: float32(canvas * 2)}
			r0 := samplePixels(tt.Image(), fullRect)
			tt.Advance(350 * time.Millisecond)
			tt.Frame()
			r1 := samplePixels(tt.Image(), fullRect)
			if meanPixelDiff(r0, r1) > 0.01 {
				t.Fatalf("[%s] ReduceMotion=true 时六点脉冲必须严格停钟，diff=%.4f", tc.name, meanPixelDiff(r0, r1))
			}
			for i, pt := range pts {
				if v := samplePatchDiff(tt.Image(), pt[0], pt[1]); v < 100 {
					t.Fatalf("[%s] ReduceMotion=true 静帧第 %d 颗点不清晰：diff=%.1f", tc.name, i, v)
				}
			}
			assertCleanReactive(t, tt)

			// 5. Paused=true 时同样严格停钟零空转，且无蓝色旋转像素。
			pausedStateSig := ui.NewSignal(StateWorking)
			ttPaused := ui.NewTester(func() {
				theme.With(p, func() {
					pal := theme.Reader()
					ui.Box().Style(
						s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Float),
						s.Align(s.Center), s.Justify(s.Center),
					).Children(func() {
						buildLiveRing("pulse-026-paused-"+tc.name, pal, pausedStateSig.Get, func() bool { return false }, true)
					})
				})
			}, canvas, canvas)
			ttPaused.SetScale(2)
			ttPaused.Frame()
			ttPaused.Frame()
			p0 := samplePixels(ttPaused.Image(), fullRect)
			ttPaused.Advance(350 * time.Millisecond)
			ttPaused.Frame()
			p1 := samplePixels(ttPaused.Image(), fullRect)
			if meanPixelDiff(p0, p1) > 0.01 {
				t.Fatalf("[%s] Paused=true 时六点脉冲必须严格停钟，diff=%.4f", tc.name, meanPixelDiff(p0, p1))
			}
			assertCleanReactive(t, ttPaused)

			// 6. 通过完整 StatusIsland 公开组件验证 StateWorking 胶囊左侧指示器 0 蓝色像素且呈现 6 点静/动点阵。
			openSig := ui.NewSignal(false)
			snapSig := ui.NewSignal(&Snapshot{
				State:    StateWorking,
				Headline: "2 个子智能体运行中",
				Activity: "扫描源码",
				Elapsed:  "08s",
			})
			ttIsland := ui.NewTester(func() {
				theme.With(p, func() {
					ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(16)).Children(func() {
						StatusIsland(Options{
							Key:      "island-026-" + tc.name,
							Open:     openSig,
							Snapshot: func() Snapshot { return *snapSig.Get() },
						})
					})
				})
			}, 480, 100)
			ttIsland.SetScale(2)
			ttIsland.Frame()
			ttIsland.Advance(160 * time.Millisecond)
			ttIsland.Frame()
			trig, ok := ttIsland.AccessByRole(ui.RoleButton, "2 个子智能体运行中 · 扫描源码")
			if !ok {
				t.Fatalf("[%s] StatusIsland 未渲染工作态胶囊，texts=%q", tc.name, ttIsland.Texts())
			}
			islandImg := ttIsland.Image()
			ix0 := int(math.Round(float64((trig.Bounds.X + 10) * 2)))
			ix1 := int(math.Round(float64((trig.Bounds.X + 10 + liveRingSize) * 2)))
			iy0 := int(math.Round(float64((trig.Bounds.Y + 4) * 2)))
			iy1 := int(math.Round(float64((trig.Bounds.Y + trig.Bounds.H - 4) * 2)))
			blueInIsland := 0
			inkInIsland := 0
			for y := iy0; y < iy1; y++ {
				for x := ix0; x < ix1; x++ {
					px := islandImg.RGBAAt(x, y)
					if int(px.B)-int(px.R) > 45 && int(px.B) > int(px.G)+15 {
						blueInIsland++
					}
					if statusColorDiffL1(px, bgRGBA) > 40 {
						inkInIsland++
					}
				}
			}
			if blueInIsland > 0 {
				t.Fatalf("[%s] StatusIsland StateWorking 左侧指示器仍残留 %d 个蓝色转圈像素", tc.name, blueInIsland)
			}
			if inkInIsland < 60 {
				t.Fatalf("[%s] StatusIsland StateWorking 左侧 3×2 六点点阵有效前景像素过少：%d", tc.name, inkInIsland)
			}
			assertCleanReactive(t, ttIsland)
		})
	}
}
