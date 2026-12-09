// edge_fade_test.go 验证纯 GPU ColorEffect 与软件切片真 Alpha 边缘渐隐的一致性、
// 彩色毛玻璃底零色差透出、TopClear 挖空防漏字、点击穿透与响应式离屏层生命周期。
package edgefade

import (
	"image/color"
	"math"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func absDiff8(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

func maxChannelDiff(a, b color.RGBA) int {
	return max(absDiff8(a.R, b.R), max(absDiff8(a.G, b.G), absDiff8(a.B, b.B)))
}

// TestEdgeFadeTrueAlphaVerticalAndHorizontal 验证在彩色毛玻璃底上：
// 1) 边缘像素平滑融合至真实彩色底（零白块/黑块色差）；
// 2) 中间安全区保持 100% 原始前景色；
// 3) TopClear 区域完全清空透出底层彩色背景；
// 4) 软件高速切片路径与 Kage ColorEffect 着色器逐像素误差 <= 2。
func TestEdgeFadeTrueAlphaVerticalAndHorizontal(t *testing.T) {
	backdrop := s.RGB(48, 126, 214) // 高对比鲜蓝背景，若叠盖中性白/灰补丁将立即暴露色差
	fg := s.RGB(240, 88, 60)        // 高对比暖红前景，便于逐像素核验平滑过渡曲线
	backdropRGBA := color.RGBA{R: 48, G: 126, B: 214, A: 255}
	fgRGBA := color.RGBA{R: 240, G: 88, B: 60, A: 255}

	t.Run("vertical_with_top_clear_and_shader_parity", func(t *testing.T) {
		sp := Spec{TopClear: 18, TopFade: 16, BottomFade: 20}
		render := func(forceShader bool) *ui.Tester {
			fx := newEffect(sp)
			var effect ui.ElementEffect = fx
			if forceShader {
				effect = shaderOnlyEffect{fx: fx}
			}
			tt := ui.NewTester(func() {
				ui.Box().Style(s.Width(120), s.Height(120), s.Background(backdrop)).Children(func() {
					ui.Box().Style(s.Width(120), s.Height(120), s.Background(fg)).Effect(effect)
				})
			}, 120, 120)
			tt.Frame()
			return tt
		}

		ttSoft := render(false)
		ttShader := render(true)
		imgSoft := ttSoft.Image()
		imgShader := ttShader.Image()

		// 1. 软件切片路径与 Kage ColorEffect 逐像素一致（容差 <= 2/255 舍入）。
		for y := 0; y < 120; y++ {
			gotS := imgSoft.RGBAAt(60, y)
			gotG := imgShader.RGBAAt(60, y)
			if d := maxChannelDiff(gotS, gotG); d > 2 {
				t.Fatalf("y=%d 软件切片与 ColorEffect 着色器存在像素偏差(%d): soft=%v shader=%v", y, d, gotS, gotG)
			}
		}

		// 2. TopClear [0, 18) 必须完全透出底层蓝色背景，零漏色。
		for y := 0; y < 17; y++ {
			if d := maxChannelDiff(imgSoft.RGBAAt(60, y), backdropRGBA); d > 1 {
				t.Fatalf("TopClear 区 y=%d 未完全清空: got=%v want=%v", y, imgSoft.RGBAAt(60, y), backdropRGBA)
			}
		}

		// 3. 顶缘渐隐 [18, 34) 必须从接近底层蓝单调平滑过渡到前景红。
		topStartR := imgSoft.RGBAAt(60, 18).R
		topMidR := imgSoft.RGBAAt(60, 26).R
		topEndR := imgSoft.RGBAAt(60, 35).R
		if !(topStartR < 75 && topMidR > 115 && topMidR < 185 && topEndR > 235) {
			t.Fatalf("顶缘渐隐曲线异常: start=%v mid=%v end=%v", imgSoft.RGBAAt(60, 18), imgSoft.RGBAAt(60, 26), imgSoft.RGBAAt(60, 35))
		}

		// 4. 中间安全区 100% 原始前景无损。
		if d := maxChannelDiff(imgSoft.RGBAAt(60, 60), fgRGBA); d > 1 {
			t.Fatalf("中间安全区颜色受损: got=%v want=%v", imgSoft.RGBAAt(60, 60), fgRGBA)
		}

		// 5. 底缘渐隐 [100, 120) 单调平滑过渡回底层蓝色背景。
		botMidR := imgSoft.RGBAAt(60, 110).R
		botEnd := imgSoft.RGBAAt(60, 119)
		if !(botMidR > 115 && botMidR < 185 && maxChannelDiff(botEnd, backdropRGBA) <= 8) {
			t.Fatalf("底缘渐隐曲线异常: mid=%v end=%v backdrop=%v", imgSoft.RGBAAt(60, 110), botEnd, backdropRGBA)
		}
	})

	t.Run("horizontal_with_shader_parity", func(t *testing.T) {
		sp := Spec{LeftFade: 18, RightFade: 18}
		render := func(forceShader bool) *ui.Tester {
			fx := newEffect(sp)
			var effect ui.ElementEffect = fx
			if forceShader {
				effect = shaderOnlyEffect{fx: fx}
			}
			tt := ui.NewTester(func() {
				ui.Box().Style(s.Width(140), s.Height(30), s.Background(backdrop)).Children(func() {
					ui.Box().Style(s.Width(140), s.Height(30), s.Background(fg)).Effect(effect)
				})
			}, 140, 30)
			tt.Frame()
			return tt
		}

		imgSoft := render(false).Image()
		imgShader := render(true).Image()
		for x := 0; x < 140; x++ {
			if d := maxChannelDiff(imgSoft.RGBAAt(x, 15), imgShader.RGBAAt(x, 15)); d > 2 {
				t.Fatalf("x=%d 横向软件切片与 ColorEffect 存在像素偏差(%d): soft=%v shader=%v", x, d, imgSoft.RGBAAt(x, 15), imgShader.RGBAAt(x, 15))
			}
		}
		if d := maxChannelDiff(imgSoft.RGBAAt(0, 15), backdropRGBA); d > 8 {
			t.Fatalf("最左像素未融合至底层蓝: got=%v want=%v", imgSoft.RGBAAt(0, 15), backdropRGBA)
		}
		if midR := imgSoft.RGBAAt(9, 15).R; midR < 115 || midR > 185 {
			t.Fatalf("左渐隐中点未呈平滑中间态: got=%v", imgSoft.RGBAAt(9, 15))
		}
		if d := maxChannelDiff(imgSoft.RGBAAt(70, 15), fgRGBA); d > 1 {
			t.Fatalf("横向中间安全区受损: got=%v want=%v", imgSoft.RGBAAt(70, 15), fgRGBA)
		}
		if d := maxChannelDiff(imgSoft.RGBAAt(139, 15), backdropRGBA); d > 8 {
			t.Fatalf("最右像素未融合至底层蓝: got=%v want=%v", imgSoft.RGBAAt(139, 15), backdropRGBA)
		}
	})
}

// TestEdgeFadeAttachLifecycleAndInputPassthrough 验证：
// 1) Attach 在零渐隐时自动卸除离屏层，非零时无缝启用，零信号泄漏；
// 2) 边缘渐隐区按钮点击与悬停事件 100% 穿透无阻断；
// 3) 窄容器渐隐重叠与 Retina 2x 缩放下安全渲染无异常。
func TestEdgeFadeAttachLifecycleAndInputPassthrough(t *testing.T) {
	fadeSig := ui.NewSignal[float32](0)
	clicked := false
	hovered := false

	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(160), s.Height(32), s.Background(s.RGB(30, 60, 110))).Children(func() {
			row := ui.Row().Style(s.Width(160), s.Height(32), s.Align(s.Center))
			Attach(row, func() Spec {
				w := fadeSig.Get()
				return Spec{LeftFade: w, RightFade: w}
			})
			row.Children(func() {
				btn := ui.ButtonBase().Label("边缘按钮").Style(s.Width(60), s.Height(28), s.Background(s.RGB(230, 230, 230)))
				btn.OnHover(func(in bool) { hovered = in })
				btn.OnClick(func() { clicked = true })
			})
		})
	}, 160, 32)
	tt.Frame()

	// 初始 fade=0：最左端应为纯按钮灰（未渐隐）。
	if got := tt.Image().RGBAAt(2, 16); maxChannelDiff(got, color.RGBA{R: 230, G: 230, B: 230, A: 255}) > 2 {
		t.Fatalf("fade=0 时不应衰减边缘像素: got=%v", got)
	}

	// 开启左右 24px 渐隐：最左端应衰减透出蓝底，但位于渐隐区内的 (6, 16) 仍可正常 Hover 与 Click！
	fadeSig.Set(24)
	tt.Frame()
	if got := tt.Image().RGBAAt(1, 16); got.B <= got.R {
		t.Fatalf("fade=24 开启后左缘未透出底层蓝色: got=%v", got)
	}
	tt.MoveTo(ui.Point{X: 6, Y: 16})
	tt.Frame()
	if !hovered {
		t.Fatal("边缘渐隐区内的悬停事件被阻断")
	}
	tt.ClickAt(ui.Point{X: 6, Y: 16})
	tt.Frame()
	if !clicked {
		t.Fatal("边缘渐隐区内的点击事件被阻断")
	}

	// 关闭渐隐（回到 0）：自动卸除离屏层，像素恢复原始不透明前景。
	fadeSig.Set(0)
	tt.Frame()
	if got := tt.Image().RGBAAt(2, 16); maxChannelDiff(got, color.RGBA{R: 230, G: 230, B: 230, A: 255}) > 2 {
		t.Fatalf("fade 归零后未恢复原始不透明像素: got=%v", got)
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("存在 Untracked 信号读: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("存在 OwnedWrites: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("存在 StaticEffects: %v", se)
	}

	// 极窄容器渐隐区重叠 + Retina 2x 缩放防回归。
	ttSmall := ui.NewTester(func() {
		ui.Box().Style(s.Width(20), s.Height(20), s.Background(s.RGB(40, 80, 120))).Children(func() {
			ui.Box().Style(s.Width(20), s.Height(20), s.Background(s.RGB(240, 200, 120))).
				Effect(New(Spec{TopFade: 18, BottomFade: 18}))
		})
	}, 20, 20)
	ttSmall.SetScale(2)
	ttSmall.Frame()
	img2x := ttSmall.Image()
	if img2x.Bounds().Dx() != 40 || img2x.Bounds().Dy() != 40 {
		t.Fatalf("2x 缩放渲染尺寸异常: %+v", img2x.Bounds())
	}
	topPx := img2x.RGBAAt(20, 1)
	midPx := img2x.RGBAAt(20, 20)
	if math.Abs(float64(int(topPx.R)-int(midPx.R))) < 40 {
		t.Fatalf("2x 缩放重叠渐隐未产生平滑衰减: top=%v mid=%v", topPx, midPx)
	}
}

// TestAttachVerticalScrollTopMidBottomAndShortList 验证竖向滚动便捷绑定在顶/中/底三态及短列表下准确切换渐隐。
func TestAttachVerticalScrollTopMidBottomAndShortList(t *testing.T) {
	backdrop := s.RGB(44, 118, 208)
	fg := s.RGB(242, 92, 64)
	backdropRGBA := color.RGBA{R: 44, G: 118, B: 208, A: 255}
	fgRGBA := color.RGBA{R: 242, G: 92, B: 64, A: 255}

	st := ui.NewScrollState()
	contentH := ui.NewSignal[float32](300)
	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(100), s.Height(100), s.Background(backdrop)).Children(func() {
			sc := ui.ScrollView().TrackScroll(st).Scrollbars(false).Style(s.Width(100), s.Height(100), s.Overflow(s.Scroll))
			AttachVerticalScroll(sc, st, 16, 20)
			sc.Children(func() {
				ui.Box().Style(s.Width(100), s.Height(func() s.Length { return s.Px(contentH.Get()) }), s.Background(fg))
			})
		})
	}, 100, 100)
	tt.Frame()
	tt.Frame()

	// 1. 顶部态：顶缘无渐隐（纯前景红），底缘有渐隐（最底像素融合至底层蓝）。
	imgTop := tt.Image()
	if d := maxChannelDiff(imgTop.RGBAAt(50, 1), fgRGBA); d > 2 {
		t.Fatalf("顶态顶缘不应渐隐: got=%v want=%v", imgTop.RGBAAt(50, 1), fgRGBA)
	}
	if d := maxChannelDiff(imgTop.RGBAAt(50, 99), backdropRGBA); d > 10 {
		t.Fatalf("顶态底缘未融合至底层蓝: got=%v want=%v", imgTop.RGBAAt(50, 99), backdropRGBA)
	}

	// 2. 中段态：上下缘均平滑渐隐，中段保持原前景。
	st.ScrollTo(0, 100)
	tt.Frame()
	tt.Frame()
	imgMid := tt.Image()
	if d := maxChannelDiff(imgMid.RGBAAt(50, 0), backdropRGBA); d > 10 {
		t.Fatalf("中段顶缘未融合至底层蓝: got=%v want=%v", imgMid.RGBAAt(50, 0), backdropRGBA)
	}
	if d := maxChannelDiff(imgMid.RGBAAt(50, 50), fgRGBA); d > 2 {
		t.Fatalf("中段安全区前景受损: got=%v want=%v", imgMid.RGBAAt(50, 50), fgRGBA)
	}
	if d := maxChannelDiff(imgMid.RGBAAt(50, 99), backdropRGBA); d > 10 {
		t.Fatalf("中段底缘未融合至底层蓝: got=%v want=%v", imgMid.RGBAAt(50, 99), backdropRGBA)
	}

	// 3. 最底态：顶缘有渐隐，底缘自动收起为纯前景红。
	st.ScrollTo(0, ui.Untrack(st.MaxY))
	tt.Frame()
	tt.Frame()
	imgBot := tt.Image()
	if d := maxChannelDiff(imgBot.RGBAAt(50, 0), backdropRGBA); d > 10 {
		t.Fatalf("底态顶缘未融合至底层蓝: got=%v want=%v", imgBot.RGBAAt(50, 0), backdropRGBA)
	}
	if d := maxChannelDiff(imgBot.RGBAAt(50, 98), fgRGBA); d > 2 {
		t.Fatalf("底态底缘不应残余渐隐: got=%v want=%v", imgBot.RGBAAt(50, 98), fgRGBA)
	}

	// 4. 短列表态：卸载离屏层，上下边缘均 100% 原始前景。
	st.ScrollTo(0, 0)
	contentH.Set(80)
	tt.Frame()
	tt.Frame()
	imgShort := tt.Image()
	if d := maxChannelDiff(imgShort.RGBAAt(50, 1), fgRGBA); d > 2 {
		t.Fatalf("短列表顶缘不应渐隐: got=%v want=%v", imgShort.RGBAAt(50, 1), fgRGBA)
	}
	if d := maxChannelDiff(imgShort.RGBAAt(50, 78), fgRGBA); d > 2 {
		t.Fatalf("短列表底缘不应渐隐: got=%v want=%v", imgShort.RGBAAt(50, 78), fgRGBA)
	}
}

type shaderOnlyEffect struct{ fx *edgeFadeEffect }

func (s shaderOnlyEffect) EffectMargin() ui.Point { return ui.Point{} }

func (s shaderOnlyEffect) PaintEffect(p *ui.Painter, box ui.Rect, content *ui.Bitmap, inset ui.Point) {
	s.fx.paintShader(p, box, content, inset, s.fx.spec)
}
