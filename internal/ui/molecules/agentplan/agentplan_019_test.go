// agentplan_019_test.go 回归验证 Issue #019（任务 1 & 任务 3）：
// 1. Agent Plan 卡片使用 p.RCard 克制圆角（绝不误用 p.RDialog），底部 2px 进度条在收起态无圆角裁切；
// 2. 计划卡片 Header 在单行/双行、收起/展开、Draft/Running 态下左右全部元素 2x Retina 垂直中轴偏差 ≤ 1px；
// 3. 进行中步骤左侧渲染 3×2 横向六点顺时针波浪呼吸脉冲点阵（无转圈 spinner、多相位顺时针轮动、ReduceMotion/收起停钟）。
package agentplan

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func colorDiffL1(px, bg color.RGBA) int {
	dr := int(px.R) - int(bg.R)
	if dr < 0 {
		dr = -dr
	}
	dg := int(px.G) - int(bg.G)
	if dg < 0 {
		dg = -dg
	}
	db := int(px.B) - int(bg.B)
	if db < 0 {
		db = -db
	}
	return dr + dg + db
}

func asRGBA(c s.Color) color.RGBA {
	return color.RGBA{R: c.R, G: c.G, B: c.B, A: c.A}
}

// scanVerticalBounds2x 扫描 2x PNG 区域内所有与底色差异超过 tol 的像素垂直边界与光学中线。
func scanVerticalBounds2x(img *image.RGBA, x0, y0, x1, y1 int, bg s.Color, tol int) (minY, maxY int, midY float64, count int) {
	b := img.Bounds()
	x0, y0 = max(b.Min.X, x0), max(b.Min.Y, y0)
	x1, y1 = min(b.Max.X, x1), min(b.Max.Y, y1)
	bgRGBA := asRGBA(bg)
	minY, maxY = y1, y0-1
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if colorDiffL1(img.RGBAAt(x, y), bgRGBA) > tol {
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
				count++
			}
		}
	}
	if count == 0 {
		return 0, 0, 0, 0
	}
	return minY, maxY, float64(minY+maxY) * 0.5, count
}

func TestAgentPlan019HeaderVerticalCenterRadiusAndBottomProgressNoClip(t *testing.T) {
	// 1. 显式区分 p.RCard(13) 与 p.RDialog(22)，从 2x 真实像素验证卡片圆角严格使用 p.RCard 而非 p.RDialog。
	t.Run("uses_RCard_not_RDialog", func(t *testing.T) {
		p := theme.Compute(false, theme.AccentBlue, 0.5)
		p.RCard = 13
		p.RDialog = 22
		p.Reduced = true
		openSig := ui.NewSignal(false)
		snap := Snapshot{
			Goal:   "Tighten global card radii",
			Status: StatusRunning,
			Steps: []Step{
				{ID: "1", Title: "Step one", State: StepDone},
				{ID: "2", Title: "Step two", State: StepActive},
			},
		}
		const pad = 20
		tt := ui.NewTester(func() {
			theme.With(p, func() {
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(pad)).Children(func() {
					Card(Options{
						Key:      "radius-check",
						Open:     openSig,
						Snapshot: func() Snapshot { return snap },
					})
				})
			})
		}, 480, 160)
		tt.SetScale(2)
		tt.Frame()
		tt.Frame()

		img := tt.Image()
		topY := pad * 2
		leftX := pad * 2
		firstNonBg := -1
		for x := leftX; x < leftX+60; x++ {
			if colorDiffL1(img.RGBAAt(x, topY), asRGBA(p.Shell)) > 10 {
				firstNonBg = x - leftX
				break
			}
		}
		if firstNonBg < 0 {
			t.Fatalf("未检测到卡片顶边像素")
		}
		t.Logf("RCard=13(RDialog=22) 顶行左切点缩进=%dpx (2x)", firstNonBg)
		if firstNonBg > 32 || firstNonBg < 12 {
			t.Fatalf("卡片圆角未匹配 p.RCard=13（疑似仍用 p.RDialog=22）：topEdgeIndent2x=%dpx", firstNonBg)
		}

		// 检查收起态底部 2px 进度条：按进度条前景色（p.Ink）精确识别进度条像素，确认左起点落于平直底边段（避开圆角弯弧）且厚度完整。
		headBtn, ok := tt.AccessByRole(ui.RoleButton, "Plan · 2 steps 1 of 2")
		if !ok {
			t.Fatalf("未找到收起态卡片头按钮，texts=%q", tt.Texts())
		}
		barTopY := int(math.Round(float64(headBtn.Bounds.Y+headBtn.Bounds.H)*2)) - 1
		barBotY := barTopY + 5
		barFirstX := -1
		inkRGBA := asRGBA(p.Ink)
		for x := leftX; x < leftX+120; x++ {
			if colorDiffL1(img.RGBAAt(x, barTopY+2), inkRGBA) < 60 {
				barFirstX = x - leftX
				break
			}
		}
		t.Logf("收起态底部 2px 进度条左起点相对卡左缘=%dpx (2x), RCard*2=%.0fpx", barFirstX, p.RCard*2)
		if barFirstX < int(p.RCard*2)-2 {
			t.Fatalf("收起态底部进度条闯入圆角弯弧区域将被裁切：barFirstX=%dpx < RCard*2=%dpx", barFirstX, int(p.RCard*2))
		}
		midBarX := leftX + barFirstX + 16
		filledRows := 0
		for y := barTopY; y <= barBotY; y++ {
			if colorDiffL1(img.RGBAAt(midBarX, y), inkRGBA) < 90 {
				filledRows++
			}
		}
		if filledRows < 3 {
			t.Fatalf("收起态底部 2px 进度条在平直段中段被裁切或未完整绘制：filledRows=%d (want ≥ 3 at 2x)", filledRows)
		}
		assertCleanReactive(t, tt)
	})

	// 2. 全场景 2x Retina Header 垂直居中逐像素审计（单行/双行、收起/展开、Draft/Running、浅/深双主题）。
	scenarios := []struct {
		name      string
		dark      bool
		open      bool
		draftMode bool
		goal      string
		modelName string
		status    PlanStatus
	}{
		{name: "light_collapsed_two_line", dark: false, open: false, goal: "Add distributed rate limiting to public API", status: StatusRunning},
		{name: "dark_collapsed_two_line", dark: true, open: false, goal: "Add distributed rate limiting to public API", status: StatusRunning},
		{name: "light_expanded_two_line", dark: false, open: true, goal: "Add distributed rate limiting to public API", status: StatusRunning},
		{name: "dark_expanded_two_line", dark: true, open: true, goal: "Add distributed rate limiting to public API", status: StatusRunning},
		{name: "light_collapsed_single_line", dark: false, open: false, goal: "", status: StatusRunning},
		{name: "light_draft_model_two_line", dark: false, open: true, draftMode: true, goal: "Review steps before execution", modelName: "Claude Sonnet 4", status: StatusDraft},
	}

	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			p := theme.Compute(sc.dark, theme.AccentBlue, 0.5)
			p.RCard = 14
			p.Reduced = true
			openSig := ui.NewSignal(sc.open)
			snap := Snapshot{
				Goal:      sc.goal,
				ModelName: sc.modelName,
				Status:    sc.status,
				Steps: []Step{
					{ID: "1", Title: "Inspect routes and rate limits", State: StepDone, DurationSec: 12},
					{ID: "2", Title: "Implement sliding window store", State: StepActive, CanAct: true},
					{ID: "3", Title: "Run race and snapshot checks", State: StepPending},
					{ID: "4", Title: "Ship verified changes", State: StepPending},
				},
			}

			const pad = 20
			tt := ui.NewTester(func() {
				theme.With(p, func() {
					ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(pad)).Children(func() {
						Card(Options{
							Key:       "hdr-align-" + sc.name,
							Open:      openSig,
							DraftMode: sc.draftMode,
							Snapshot:  func() Snapshot { return snap },
						})
					})
				})
			}, 540, 320)
			tt.SetScale(2)
			tt.Frame()
			tt.Frame()

			if outDir := strings.TrimSpace(os.Getenv("PLUME_019_VISUAL_DIR")); outDir != "" {
				if err := os.MkdirAll(outDir, 0o755); err == nil {
					savePNG(filepath.Join(outDir, "plan_"+sc.name+"_2x.png"), tt.Image())
				}
			}

			var headRect ui.Rect
			foundHead := false
			for _, nd := range tt.AccessAll() {
				if nd.Role == ui.RoleButton && strings.HasPrefix(nd.Name, "Plan") {
					headRect = nd.Bounds
					foundHead = true
					break
				}
			}
			if !foundHead {
				t.Fatalf("[%s] 未找到 Header 按钮，nodes=%+v", sc.name, tt.AccessAll())
			}

			img := tt.Image()
			hx0 := int(math.Round(float64(headRect.X * 2)))
			hy0 := int(math.Round(float64(headRect.Y * 2)))
			hx1 := int(math.Round(float64((headRect.X + headRect.W) * 2)))
			hy1 := int(math.Round(float64((headRect.Y + headRect.H) * 2)))
			headerCenterY := float64(hy0+hy1-1) * 0.5

			brandMin, brandMax, brandMid, brandN := scanVerticalBounds2x(img, hx0+28, hy0+2, hx0+68, hy1-2, p.Float, 18)
			textMin, textMax, textMid, textN := scanVerticalBounds2x(img, hx0+76, hy0+2, hx1-240, hy1-2, p.Float, 18)
			countMin, countMax, countMid, countN := scanVerticalBounds2x(img, hx1-230, hy0+2, hx1-66, hy1-2, p.Float, 18)
			chevMin, chevMax, chevMid, chevN := scanVerticalBounds2x(img, hx1-64, hy0+2, hx1-24, hy1-2, p.Float, 18)

			t.Logf("[%s] headerY=[%d..%d] center=%.2f | brand=[%d..%d] mid=%.2f (d=%.2f,n=%d) | text=[%d..%d] mid=%.2f (d=%.2f,n=%d) | count=[%d..%d] mid=%.2f (d=%.2f,n=%d) | chev=[%d..%d] mid=%.2f (d=%.2f,n=%d)",
				sc.name, hy0, hy1-1, headerCenterY,
				brandMin, brandMax, brandMid, brandMid-headerCenterY, brandN,
				textMin, textMax, textMid, textMid-headerCenterY, textN,
				countMin, countMax, countMid, countMid-headerCenterY, countN,
				chevMin, chevMax, chevMid, chevMid-headerCenterY, chevN,
			)

			if brandN == 0 || textN == 0 || countN == 0 || chevN == 0 {
				t.Fatalf("[%s] 扫描缺失元素像素：brand=%d text=%d count=%d chev=%d", sc.name, brandN, textN, countN, chevN)
			}
			if d := math.Abs(brandMid - headerCenterY); d > 1.0 {
				t.Errorf("[%s] 左侧品牌徽标未垂直居中：delta=%.2fpx > 1.0px", sc.name, d)
			}
			if d := math.Abs(chevMid - headerCenterY); d > 1.0 {
				t.Errorf("[%s] 右侧折叠箭头未垂直居中：delta=%.2fpx > 1.0px", sc.name, d)
			}
			if d := math.Abs(brandMid - chevMid); d > 1.0 {
				t.Errorf("[%s] 左右元素中轴偏差超限：|brand-chev|=%.2fpx > 1.0px", sc.name, d)
			}
			if d := math.Abs(countMid - headerCenterY); d > 1.0 {
				t.Errorf("[%s] 右侧计数/模型名未垂直居中：delta=%.2fpx > 1.0px", sc.name, d)
			}
			assertCleanReactive(t, tt)
		})
	}
}

func TestAgentPlan019ActivePulseMatrixTopologyClockwiseWaveAndClockStop(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{name: "light", dark: false},
		{name: "dark", dark: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := theme.Compute(tc.dark, theme.AccentBlue, 0.5)
			stateSig := ui.NewSignal(StepActive)
			openSig := ui.NewSignal(true)
			reducedSig := ui.NewSignal(false)

			const canvas = 40
			tt := ui.NewTester(func() {
				theme.With(p, func() {
					pal := theme.Reader()
					ui.Box().Style(
						s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Float),
						s.Align(s.Center), s.Justify(s.Center),
					).Children(func() {
						buildStepGlyph("pulse-test", pal, stateSig.Get, openSig.Get, reducedSig.Get, newLabelSource(Options{}))
					})
				})
			}, canvas, canvas)
			tt.SetScale(2)
			tt.Frame()
			tt.Frame()

			cx, cy := float64(canvas), float64(canvas)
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
						sum += float64(colorDiffL1(img.RGBAAt(x, y), asRGBA(p.Float)))
						n++
					}
				}
				return sum / float64(n)
			}

			frames := make([]*image.RGBA, 0, 10)
			var waveOrder []int
			for f := 0; f < 10; f++ {
				if f > 0 {
					tt.Advance(120 * time.Millisecond)
				}
				tt.Frame()
				img := tt.Image()
				cp := image.NewRGBA(img.Bounds())
				draw.Draw(cp, img.Bounds(), img, img.Bounds().Min, draw.Src)
				frames = append(frames, cp)

				for _, emptyPt := range [][2]float64{{0, 0}, {0, -6.1}, {0, 6.1}, {-6.5, 0}, {6.5, 0}} {
					ex := int(math.Round(cx + emptyPt[0]*2))
					ey := int(math.Round(cy + emptyPt[1]*2))
					if d := colorDiffL1(cp.RGBAAt(ex, ey), asRGBA(p.Float)); d > 12 {
						t.Fatalf("[%s] frame %d 空区 (%.1f,%.1f) 检出残留像素 diff=%d",
							tc.name, f, emptyPt[0], emptyPt[1], d)
					}
				}

				bestI, bestV, minV := 0, -1.0, 1e9
				var vals [6]float64
				for i, pt := range pts {
					v := samplePatchDiff(cp, pt[0], pt[1])
					vals[i] = v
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
				t.Logf("[%s] phase#%d dots=[%.0f, %.0f, %.0f, %.0f, %.0f, %.0f] brightest=%d",
					tc.name, f, vals[0], vals[1], vals[2], vals[3], vals[4], vals[5], bestI)
				if minV < 80 {
					t.Fatalf("[%s] phase#%d 最暗点仍应保持清晰可见（alpha≥0.42），实际 diff=%.1f", tc.name, f, minV)
				}
				if bestV-minV < 60 {
					t.Fatalf("[%s] phase#%d 六点应有清晰波浪明暗层次，max=%.1f min=%.1f", tc.name, f, bestV, minV)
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

			if outDir := strings.TrimSpace(os.Getenv("PLUME_019_VISUAL_DIR")); outDir != "" {
				if err := os.MkdirAll(outDir, 0o755); err == nil {
					w, h := frames[0].Bounds().Dx(), frames[0].Bounds().Dy()
					strip := image.NewRGBA(image.Rect(0, 0, w*4, h))
					for i, fi := range []int{0, 2, 4, 6} {
						draw.Draw(strip, image.Rect(i*w, 0, (i+1)*w, h), frames[fi], frames[fi].Bounds().Min, draw.Src)
					}
					savePNG(filepath.Join(outDir, fmt.Sprintf("pulse_matrix_4phases_%s_2x.png", tc.name)), strip)
				}
			}

			reducedSig.Set(true)
			tt.Frame()
			r0 := sampleRegionHash(tt.Image(), ui.Rect{X: 0, Y: 0, W: float32(canvas * 2), H: float32(canvas * 2)})
			tt.Advance(350 * time.Millisecond)
			tt.Frame()
			r1 := sampleRegionHash(tt.Image(), ui.Rect{X: 0, Y: 0, W: float32(canvas * 2), H: float32(canvas * 2)})
			if avgDiff(r0, r1) > 0.01 {
				t.Fatalf("[%s] ReduceMotion=true 时六点脉冲必须严格停钟，diff=%.4f", tc.name, avgDiff(r0, r1))
			}

			reducedSig.Set(false)
			openSig.Set(false)
			tt.Frame()
			c0 := sampleRegionHash(tt.Image(), ui.Rect{X: 0, Y: 0, W: float32(canvas * 2), H: float32(canvas * 2)})
			tt.Advance(350 * time.Millisecond)
			tt.Frame()
			c1 := sampleRegionHash(tt.Image(), ui.Rect{X: 0, Y: 0, W: float32(canvas * 2), H: float32(canvas * 2)})
			if avgDiff(c0, c1) > 0.01 {
				t.Fatalf("[%s] 卡片收起态（open=false）六点脉冲必须严格停钟，diff=%.4f", tc.name, avgDiff(c0, c1))
			}
			assertCleanReactive(t, tt)
		})
	}
}
