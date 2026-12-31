// primitive_test.go 覆盖 atoms/primitive 五大原子的交互态、单行安全扫光防溢出、毛玻璃降级、零重建主题与语言热切及减弱动效。
package primitive

import (
	"bytes"
	"math"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"plume/internal/ui/tokens/theme"
)

func assertCleanDiagnostics(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("检测到 Untracked 信号读取: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("检测到 OwnedWrites 反应体写信号: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("检测到 StaticEffects 静态无依赖 Effect: %v", got)
	}
}

func TestClickableBoxFiveStatesTooltipSuppressionAndZeroRebuild(t *testing.T) {
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	labelSig := ui.NewSignal("打开详情")
	tipSig := ui.NewSignal("")
	activeSig := ui.NewSignal(false)
	selectedSig := ui.NewSignal(false)
	disabledSig := ui.NewSignal(false)
	clicks := 0
	rootBuilds := 0

	tt := ui.NewTester(func() {
		rootBuilds++
		theme.Bind(palSig)
		ui.Column().Style(s.Padding(16), s.Gap(8)).Children(func() {
			ClickableBox(ClickableBoxSpec{
				Key:        "prim-btn",
				Label:      labelSig.Get,
				Tooltip:    tipSig.Get,
				Tone:       ToneGhost,
				Radius:     RadiusBtn,
				Height:     theme.HeightMD,
				Padding:    s.Padding(0, 10),
				PressScale: 0.97,
				Active:     activeSig.Get,
				Selected:   selectedSig.Get,
				Disabled:   disabledSig.Get,
				OnClick:    func() { clicks++ },
				Children: func(st InteractiveState) {
					Text(TextSpec{
						Value:      labelSig.Get,
						Size:       SizeControl,
						Color:      st.Fg,
						SingleLine: true,
					})
				},
			})
		})
	}, 320, 160)
	defer tt.Close()
	tt.Frame()

	if rootBuilds != 1 {
		t.Fatalf("期望 rootBuilds == 1, got %d", rootBuilds)
	}
	if err := tt.Click("打开详情"); err != nil || clicks != 1 {
		t.Fatalf("正常态点击应触发回调: err=%v clicks=%d", err, clicks)
	}

	// Tooltip 显式传空串时绝不回退显示 Label。
	btnRect, ok := tt.Find("打开详情")
	if !ok {
		t.Fatalf("找不到按钮")
	}
	tt.MoveTo(ui.Point{X: btnRect.X + btnRect.W/2, Y: btnRect.Y + btnRect.H/2})
	tt.Advance(700 * time.Millisecond)
	tt.Frame()
	labelCount := 0
	for _, txt := range tt.Texts() {
		if txt == "打开详情" {
			labelCount++
		}
	}
	if labelCount > 2 {
		t.Fatalf("Tooltip 显式返回空串时不应回退显示重复 Tooltip，texts=%v", tt.Texts())
	}

	// 热切语言、激活/选中态与深色主题，零根重建。
	labelSig.Set("Open Details")
	activeSig.Set(true)
	selectedSig.Set(true)
	palSig.Set(theme.Compute(true, theme.AccentBlue, 0.5))
	tt.Frame()
	if rootBuilds != 1 {
		t.Fatalf("切换主题/语言/激活态不应触发根重建, rootBuilds=%d", rootBuilds)
	}
	if !tt.HasText("Open Details") {
		t.Fatalf("热切文案未更新, texts=%v", tt.Texts())
	}

	// 禁用态阻断点击。
	disabledSig.Set(true)
	tt.Frame()
	_ = tt.Click("Open Details")
	if clicks != 1 {
		t.Fatalf("禁用态不应再次触发点击, clicks=%d", clicks)
	}
	assertCleanDiagnostics(t, tt)
}

func TestClickableBoxHostHoverOrderAndTooltipAfterRemount(t *testing.T) {
	mounted := ui.NewSignal(false)
	var button ui.Element
	var hostCalls, changes, callerCalls int
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(theme.Compute(false, theme.AccentBlue, 0.5)))
		ui.Show(mounted, func() {
			var hovered func() bool
			button = ClickableBox(ClickableBoxSpec{
				Width:                96,
				Height:               32,
				Label:                func() string { return "查看详情" },
				TooltipFallbackLabel: true,
				HostElement: func() ui.Element {
					return ui.ButtonBase().OnHover(func(in bool) {
						hostCalls++
						if ui.Untrack(hovered) == in {
							t.Errorf("宿主回调应先于子项悬停状态更新，in=%v", in)
						}
					})
				},
				Children: func(st InteractiveState) {
					hovered = st.Hovered
					ui.Watch(hovered, func(in, prev bool) {
						if in != prev {
							changes++
						}
					})
				},
				OnHover: func(in bool) {
					callerCalls++
					if ui.Untrack(hovered) != in {
						t.Errorf("调用方回调应读到最新子项悬停状态，in=%v", in)
					}
				},
			})
		})
	}, 240, 120)
	defer tt.Close()

	assertCalls := func(want int) {
		t.Helper()
		if hostCalls != want || changes != want || callerCalls != want {
			t.Fatalf("进入和离开应各触发一次，宿主=%d 子项=%d 调用方=%d，期望各 %d 次", hostCalls, changes, callerCalls, want)
		}
	}
	for i := range 2 {
		mounted.Set(true)
		tt.Frame()
		tt.MoveTo(button.Bounds().Center())
		tt.Advance(800 * time.Millisecond)
		if _, ok := tt.AccessByRole(ui.RoleTooltip, "查看详情"); !ok {
			t.Fatalf("悬停应显示回退到 Label 的 Tooltip，得到 %v", tt.AccessAll())
		}
		assertCalls(2*i + 1)
		tt.MoveTo(ui.Point{X: 220, Y: 100})
		tt.Frame()
		if _, ok := tt.AccessByRole(ui.RoleTooltip, ""); ok {
			t.Fatal("移出应关闭 Tooltip")
		}
		tt.Key(0, ui.KeyTab)
		if _, ok := tt.AccessByRole(ui.RoleTooltip, "查看详情"); !ok || !button.Focused() {
			t.Fatal("键盘聚焦应显示同一 Tooltip")
		}
		mounted.Set(false)
		tt.Frame()
		if _, ok := tt.AccessByRole(ui.RoleTooltip, ""); ok || button.Valid() {
			t.Fatal("卸载按钮应同时移除 Tooltip")
		}
		assertCalls(2*i + 2)
	}
	assertCleanDiagnostics(t, tt)
}

func TestFitSingleLineEllipsisBoundaries(t *testing.T) {
	measure := func(str string) float32 {
		return float32(len([]rune(str))) * 10
	}
	if got := FitSingleLineEllipsis("短标题", 100, measure); got != "短标题" {
		t.Fatalf("未超宽应原样返回, got=%q", got)
	}
	got := FitSingleLineEllipsis("正在全面重构统一交互动效封装与原子化基础组件库", 80, measure)
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("超宽文本应以省略号结尾, got=%q", got)
	}
	if measure(got) > 80 {
		t.Fatalf("截断后宽度不应超过上限 80: got=%q width=%.1f", got, measure(got))
	}
	if got := FitSingleLineEllipsis("abc", 5, measure); got != "" {
		t.Fatalf("可用宽度小于省略号时应返回空串, got=%q", got)
	}
}

func TestGlideTextNeverOverflowsAdjacentTimer(t *testing.T) {
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	longTitle := "这是一段非常非常长的计划步骤标题用于验证单行扫光严格裁切绝不覆盖右侧计时器"
	glidingSig := ui.NewSignal(true)

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Row().Style(s.Width(260), s.Padding(8), s.Gap(12), s.Align(s.Center)).Children(func() {
			Text(TextSpec{
				Key:        "plan-step-glide",
				Value:      func() string { return longTitle },
				Size:       SizeControl,
				Tone:       TextInk,
				SingleLine: true,
				Grow:       true,
				Glide:      glidingSig.Get,
			})
			Text(TextSpec{
				Key:         "plan-step-timer",
				Value:       func() string { return "5m 18s" },
				Size:        SizeCaption,
				Tone:        TextFaint,
				TabularNums: true,
				ExtraStyle:  []s.Attr{s.NoShrink(true)},
			})
		})
	}, 280, 64)
	defer tt.Close()
	tt.Frame()

	titleRect, okTitle := tt.Find(longTitle)
	timerRect, okTimer := tt.Find("5m 18s")
	if !okTitle || !okTimer {
		t.Fatalf("应同时找到扫光标题与计时器: okTitle=%v okTimer=%v texts=%v", okTitle, okTimer, tt.Texts())
	}
	if titleRect.X+titleRect.W > timerRect.X-11 {
		t.Fatalf("扫光标题右缘侵入计时器（应至少留 12px 间距）: title=%+v timer=%+v", titleRect, timerRect)
	}
	if timerRect.X+timerRect.W > 260.5 {
		t.Fatalf("计时器被扫光标题顶出父容器 260px: timer=%+v", timerRect)
	}

	// 推进扫光帧并切到减弱动效与关闭扫光，确认零崩溃与零诊断异常。
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	p := theme.Compute(true, theme.AccentBlue, 0.5)
	p.Reduced = true
	palSig.Set(p)
	glidingSig.Set(false)
	tt.Frame()
	assertCleanDiagnostics(t, tt)
}

func TestSurfaceAndBackdropBlurSoftwareFallbackAndThemeSync(t *testing.T) {
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Column().Style(s.Padding(12), s.Gap(8)).Children(func() {
			Surface(SurfaceSpec{
				Key:       "card-surface",
				Tone:      SurfaceCard,
				Radius:    RadiusCard,
				Border:    BorderLine,
				Padding:   s.Padding(10),
				FillWidth: true,
				Children: func() {
					Text(TextSpec{Value: func() string { return "卡片内容" }, Size: SizeBody})
				},
			})
			Surface(SurfaceSpec{
				Key:       "glass-surface",
				Tone:      SurfaceGlass,
				Radius:    RadiusCard,
				Blur:      BlurMedium,
				Border:    BorderFloat,
				Shadow:    ShadowPopover,
				Padding:   s.Padding(10),
				FillWidth: true,
				Children: func() {
					Text(TextSpec{Value: func() string { return "毛玻璃浮层" }, Size: SizeBody})
				},
			})
		})
	}, 300, 180)
	defer tt.Close()
	tt.Frame()
	lightPx := tt.Image().RGBAAt(20, 20)

	if BlurRadius(BlurNone) != 0 || BlurRadius(BlurSubtle) != 8 || BlurRadius(BlurMedium) != 16 || BlurRadius(BlurStrong) != 24 {
		t.Fatalf("毛玻璃档位半径定义异常")
	}
	palSig.Set(theme.Compute(true, theme.AccentBlue, 0.5))
	tt.Frame()
	darkPx := tt.Image().RGBAAt(20, 20)
	if lightPx == darkPx {
		t.Fatalf("切深色主题后 Surface 像素应平滑变化: light=%v dark=%v", lightPx, darkPx)
	}
	assertCleanDiagnostics(t, tt)
}

func TestGlideShaderGeometryAndScopedReactiveRepaint(t *testing.T) {
	baseCol := s.RGBA(110, 110, 110, 255)
	litCol := s.RGBA(250, 250, 250, 255)

	sampleShader := func(w, h int, phase float32) func(x, y int) uint8 {
		tt := ui.NewTester(func() {
			ui.Box().Style(s.Width(float32(w)), s.Height(float32(h))).Draw(func(p *ui.Painter, r ui.Rect) {
				GlideShader.Draw(p, r, shader.Options{
					Uniforms: map[string]any{
						"BaseColor": baseCol,
						"LitColor":  litCol,
						"Phase":     phase,
						"SpanWidth": r.W,
					},
				})
			})
		}, float32(w), float32(h))
		defer tt.Close()
		img := tt.Image()
		assertCleanDiagnostics(t, tt)
		return func(x, y int) uint8 { return img.Pix[img.PixOffset(x, y)] }
	}

	near := func(got, want uint8, tol int) bool {
		d := int(got) - int(want)
		if d < 0 {
			d = -d
		}
		return d <= tol
	}
	if !near(sampleShader(240, 20, 0.25)(120, 10), baseCol.R, 2) {
		t.Fatal("安静相位应回落至底色")
	}
	mid := sampleShader(240, 20, 0)
	if !near(mid(120, 10), litCol.R, 4) || !near(mid(10, 10), baseCol.R, 2) {
		t.Fatal("峰值相位应点亮中心且两端回到底色")
	}

	// 验证静态主题作用域下响应式文本与扫光开关也能触发重绘且零 StaticEffects。
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	txtSig := ui.NewSignal("查看 3 个文件，搜索 1 次")
	glideSig := ui.NewSignal(true)
	var c *ui.Context
	tt := ui.NewTester(func() {
		c = ui.Current()
		theme.Bind(theme.StaticReader(p))
		ui.Row().Style(s.Width(320), s.Height(32), s.Background(p.Shell), s.Align(s.Center)).Children(func() {
			Text(TextSpec{
				Key:           "scoped-glide",
				Value:         txtSig.Get,
				FontSize:      13,
				Color:         func() s.Color { return p.InkFaint },
				GlideLitColor: func() s.Color { return p.Ink },
				TabularNums:   true,
				SingleLine:    true,
				Glide:         glideSig.Get,
			})
		})
	}, 320, 32)
	defer tt.Close()
	tt.Frame()

	advancePhase := func(target float64) []byte {
		delta := target*GlidePeriodMs - math.Mod(float64(c.Now().UnixMilli()), GlidePeriodMs)
		if delta <= 0 {
			delta += GlidePeriodMs
		}
		tt.Advance(time.Duration(math.Round(delta)) * time.Millisecond)
		return append([]byte(nil), tt.Image().Pix...)
	}
	quietStartPix := advancePhase(GlideQuietCycleFrac)
	quietEndPix := advancePhase(0.95)
	peakPix := advancePhase(GlidePeakCycleFrac)
	if !bytes.Equal(quietStartPix, quietEndPix) {
		t.Fatal("2.5s 扫光周期的首尾 15% 停顿区应保持一致的安静底色")
	}
	if bytes.Equal(quietStartPix, peakPix) {
		t.Fatal("theme.With 作用域下扫光文本应在安静停顿相位与峰值相位呈现明显差异")
	}
	txtSig.Set("查看 12 个文件，修改 4 个文件")
	glideSig.Set(false)
	tt.Frame()
	if !tt.HasText("查看 12 个文件，修改 4 个文件") {
		t.Fatalf("theme.With 作用域下响应式文案未更新: %v", tt.Texts())
	}
	stoppedBefore := append([]byte(nil), tt.Image().Pix...)
	tt.Advance(450 * time.Millisecond)
	if !bytes.Equal(stoppedBefore, tt.Image().Pix) {
		t.Fatal("关闭 Glide 后像素必须静止停钟")
	}
	assertCleanDiagnostics(t, tt)
}

func TestGlideSweepPhaseBreathCurve(t *testing.T) {
	if GlidePeriodMs != 2500.0 {
		t.Fatalf("期望扫光呼吸周期为 2500ms，实际 %.1f", GlidePeriodMs)
	}
	for _, quiet := range []float64{0, 0.05, 0.149, 0.851, 0.95} {
		if got := GlideSweepPhase(quiet); got != glideQuietPhase {
			t.Fatalf("停顿区 cycle=%.3f 应保持安静相位 %.2f，实际 %.4f", quiet, glideQuietPhase, got)
		}
	}
	prev := GlideSweepPhase(0.16)
	for _, f := range []float64{0.25, 0.35, GlidePeakCycleFrac, 0.65, 0.84} {
		cur := GlideSweepPhase(f)
		if cur <= prev {
			t.Fatalf("扫光中段应单调推进：cycle=%.2f got=%.4f <= prev=%.4f", f, cur, prev)
		}
		prev = cur
	}
	if peak := GlideSweepPhase(GlidePeakCycleFrac); math.Abs(float64(peak-0.5)) > 0.03 {
		t.Fatalf("峰值采样相位应接近文字正中 0.50，实际 %.4f", peak)
	}
}

func TestClickableBoxUnifiedThemeFocusRingAndDisableOption(t *testing.T) {
	palSig := ui.NewSignal(theme.Compute(false, theme.AccentRose, 0.5))
	var defaultBtn, noRingBtn ui.Element

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Gap(24), s.Background(s.Palette.Background)).Children(func() {
			defaultBtn = ClickableBox(ClickableBoxSpec{
				Key:    "ring-default",
				Label:  func() string { return "默认焦点环" },
				Tone:   ToneGhost,
				Radius: RadiusBtn,
				Width:  80,
				Height: 28,
				Ref:    &defaultBtn,
			})
			noRingBtn = ClickableBox(ClickableBoxSpec{
				Key:              "ring-disabled",
				Label:            func() string { return "无焦点环" },
				Tone:             ToneGhost,
				Radius:           RadiusBtn,
				Width:            80,
				Height:           28,
				DisableFocusRing: true,
				Ref:              &noRingBtn,
			})
		})
	}, 260, 80)
	defer tt.Close()
	tt.Frame()
	idlePix := append([]byte(nil), tt.Image().Pix...)

	// Tab 聚焦默认按钮：应由 theme.BuildUITheme 统一绘制可见焦点环（像素相对无焦点状态发生变化）。
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if !defaultBtn.Focused() {
		t.Fatal("第一次 Tab 应聚焦默认焦点环按钮")
	}
	if bytes.Equal(idlePix, tt.Image().Pix) {
		t.Fatal("默认 ClickableBox 键盘聚焦时应绘制窗口 ui.Theme 统一焦点环")
	}

	// Tab 切到 DisableFocusRing=true 的按钮：不绘制焦点环（像素应与无焦点基准完全一致）。
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if !noRingBtn.Focused() {
		t.Fatal("第二次 Tab 应聚焦无焦点环按钮")
	}
	if !bytes.Equal(idlePix, tt.Image().Pix) {
		t.Fatal("DisableFocusRing=true 时键盘聚焦不应绘制焦点环")
	}
	assertCleanDiagnostics(t, tt)
}

// TestShaderFillMaskedGlyphCPURenderCleanBounds 在无头 CPU 光栅化路径下验证 Shader.Fill 遮罩字形的
// 绘制覆盖与行间空白带洁净度；GPU 顶点着色器 kind=2 外扩修复由 scripts/build/test_mygo_locale.py 补丁实效测试守护。
func TestShaderFillMaskedGlyphCPURenderCleanBounds(t *testing.T) {
	bg := s.RGB(20, 22, 28)
	baseCol := s.RGB(60, 210, 255)
	litCol := s.RGB(255, 240, 120)
	lines := []string{
		"██████ ▓▓▓▓▓▓ MMMMMM",
		"正在核验遮罩字形边界 Agjpqy",
		"ShaderFill 0123456789 国回图",
	}
	lineYs := []float32{24, 72, 120}
	textStyle := s.FontSize(16)

	for _, scale := range []float32{1, 2} {
		var boxes [3]ui.Rect
		tt := ui.NewTester(func() {
			vals := GlideShader.NewValues()
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(bg)).Draw(func(p *ui.Painter, _ ui.Rect) {
				for i, line := range lines {
					layout := p.ShapeText(line, textStyle, 0)
					box := ui.Rect{X: 24, Y: lineYs[i], W: max(layout.Width, 1), H: max(layout.Height, 1)}
					boxes[i] = box
					vals.Color(safeGlideBaseVar, baseCol).Color(safeGlideLitVar, litCol).
						Float(safeGlidePhase, 0).Float(safeGlideSpanW, box.W)
					GlideShader.Fill(p, box, shader.Options{Values: vals}, func() {
						p.Text(layout, box.X, box.Y, baseCol)
					})
				}
			})
		}, 340, 168)
		tt.SetScale(scale)
		tt.Frame()

		img := tt.Image()
		b := img.Bounds()
		isBg := func(x, y int) bool {
			c := img.RGBAAt(x, y)
			return c.R == bg.R && c.G == bg.G && c.B == bg.B
		}

		// 1. 每一行遮罩字形区域内必须真实绘制出着色器填充像素。
		for i, box := range boxes {
			inkCount := 0
			x0 := max(b.Min.X, int(math.Floor(float64(box.X*scale))))
			x1 := min(b.Max.X, int(math.Ceil(float64((box.X+box.W)*scale))))
			y0 := max(b.Min.Y, int(math.Floor(float64(box.Y*scale))))
			y1 := min(b.Max.Y, int(math.Ceil(float64((box.Y+box.H)*scale))))
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					if !isBg(x, y) {
						inkCount++
					}
				}
			}
			if inkCount == 0 {
				t.Fatalf("scale=%.0f 第 %d 行 Shader.Fill 未绘制任何字形像素: box=%+v", scale, i, box)
			}
		}

		// 2. 行间空白带与外围留白带严禁出现图集邻行渗色残留噪点。
		pad := float32(3)
		checkCleanBand := func(name string, x0, y0, x1, y1 int) {
			t.Helper()
			x0, x1 = max(b.Min.X, x0), min(b.Max.X, x1)
			y0, y1 = max(b.Min.Y, y0), min(b.Max.Y, y1)
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					if !isBg(x, y) {
						t.Fatalf("scale=%.0f 区域 %s 坐标 (%d,%d) 检测到图集渗色噪点: got=%v want=%v",
							scale, name, x, y, img.RGBAAt(x, y), bg)
					}
				}
			}
		}
		pxFloor := func(v float32) int { return int(math.Floor(float64(v * scale))) }
		pxCeil := func(v float32) int { return int(math.Ceil(float64(v * scale))) }

		checkCleanBand("top-margin", 0, 0, b.Max.X, pxFloor(boxes[0].Y-pad))
		checkCleanBand("gap-0-1", 0, pxCeil(boxes[0].Y+boxes[0].H+pad), b.Max.X, pxFloor(boxes[1].Y-pad))
		checkCleanBand("gap-1-2", 0, pxCeil(boxes[1].Y+boxes[1].H+pad), b.Max.X, pxFloor(boxes[2].Y-pad))
		checkCleanBand("bottom-margin", 0, pxCeil(boxes[2].Y+boxes[2].H+pad), b.Max.X, b.Max.Y)
		checkCleanBand("left-margin", 0, 0, pxFloor(boxes[0].X-pad), b.Max.Y)

		assertCleanDiagnostics(t, tt)
		tt.Close()
	}
}

func TestDrawWhiteKnobAndCirclePathFromTop(t *testing.T) {
	bg := s.RGB(24, 24, 28)
	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(bg)).Draw(func(p *ui.Painter, _ ui.Rect) {
			DrawWhiteKnob(p, ui.Rect{X: 10, Y: 10, W: 16, H: 16}, 8, 0.5)
			p.StrokePath(CirclePathFromTop(52, 18, 10).Cap(ui.RoundCap).Trim(0, 0.5), 2.5, s.RGB(40, 140, 255))
		})
	}, 80, 36)
	defer tt.Close()
	tt.Frame()

	img := tt.Image()
	center := img.RGBAAt(18, 18)
	if center.R < 240 || center.G < 240 || center.B < 240 {
		t.Fatalf("DrawWhiteKnob 中心应为白色，got=%v", center)
	}
	// 12 点钟方向顺时针半圆（Trim 0..0.5）应绘制右半弧（x=62, y=18），左半弧（x=42, y=18）保持背景色。
	rightArc := img.RGBAAt(62, 18)
	if rightArc.B <= bg.B+40 {
		t.Fatalf("CirclePathFromTop 右半弧未绘制，got=%v bg=%v", rightArc, bg)
	}
	leftArc := img.RGBAAt(42, 18)
	if leftArc.R != bg.R || leftArc.G != bg.G || leftArc.B != bg.B {
		t.Fatalf("CirclePathFromTop Trim(0,0.5) 不应绘制左半弧，got=%v bg=%v", leftArc, bg)
	}
	assertCleanDiagnostics(t, tt)
}
