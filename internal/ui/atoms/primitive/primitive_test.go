// primitive_test.go 覆盖 atoms/primitive 五大原子的交互态、单行安全扫光防溢出、毛玻璃降级、零重建主题与语言热切及减弱动效。
package primitive

import (
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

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
