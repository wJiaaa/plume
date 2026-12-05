package theme

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"
)

func TestStripColorLagNeverFallsBackToAllProperties(t *testing.T) {
	presets := []struct {
		name string
		tr   ui.ElementTransition
	}{
		{"Dialog", motion.Dialog()},
		{"CmdK", motion.CmdK()},
		{"Popover", motion.Popover()},
		{"Drawer", motion.Drawer(false)},
		{"BackdropFade", motion.BackdropFade()},
		{"SmallFade", motion.SmallFade()},
		{"Collapse", motion.Collapse()},
		{"TagPop", motion.TagPop()},
		{"Toast", motion.Toast()},
		{"HoverColors", motion.HoverColors()},
		{"Empty", ui.ElementTransition{}},
	}
	for _, tc := range presets {
		got := StripColorLag(tc.tr)
		if got.Colors || got.Shadows {
			t.Fatalf("%s: StripColorLag 必须关闭 Colors 与 Shadows: %+v", tc.name, got)
		}
		if !got.Position && !got.Size && !got.Width && !got.Height {
			t.Fatalf("%s: StripColorLag 后所有属性开关全为 false，会触发 mygo 回退开启全部属性（含 Colors）: %+v", tc.name, got)
		}
	}
}

func TestSanitizeMotionStripsFadeScaleWithoutMutatingInput(t *testing.T) {
	for _, tc := range []struct {
		name string
		tr   ui.ElementTransition
	}{
		{"Popover", motion.Popover()},
		{"Dialog", motion.Dialog()},
		{"CmdK", motion.CmdK()},
		{"Toast", motion.Toast()},
		{"TagPop", motion.TagPop()},
	} {
		origEnterScale := tc.tr.Enter.Scale
		origExitScale := tc.tr.Exit.Scale
		got := SanitizeMotion(tc.tr)
		if got.Enter == nil || got.Enter.Scale != 0 {
			t.Fatalf("%s: SanitizeMotion 应清除 Enter.Scale（Opacity<1），got=%+v", tc.name, got.Enter)
		}
		if got.Exit == nil || got.Exit.Scale != 0 {
			t.Fatalf("%s: SanitizeMotion 应清除 Exit.Scale（Opacity<1），got=%+v", tc.name, got.Exit)
		}
		if tc.tr.Enter.Scale != origEnterScale || tc.tr.Exit.Scale != origExitScale {
			t.Fatalf("%s: SanitizeMotion 不得原地修改入参 Motion", tc.name)
		}
	}

	// 不透明（Opacity >= 1）的纯缩放过渡应保持不变。
	opaque := ui.ElementTransition{Enter: &ui.Motion{Scale: 0.9, Opacity: 1}}
	got := SanitizeMotion(opaque)
	if got.Enter == nil || got.Enter.Scale != 0.9 {
		t.Fatalf("Opacity==1 的过渡不应清除 Scale，got=%+v", got.Enter)
	}
}

func TestScaleFadeEffectSymmetryOpacityAndSteadyParity(t *testing.T) {
	margin := ui.Point{X: 20, Y: 20}
	if got := ScaleFadeEffect(0.98, 0.5, margin).EffectMargin(); got != margin {
		t.Fatalf("EffectMargin = %+v, want %+v", got, margin)
	}

	var curScale, curOpacity float32
	var useEffect bool
	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(ui.RGB(0, 0, 0))
		card := ui.Box(c.Key("card")).Absolute().Left(50).Top(50).Size(200, 200).
			Background(ui.RGB(200, 200, 200)).Cache()
		if useEffect {
			card.Effect(ScaleFadeEffect(curScale, curOpacity, margin))
		}
	}, 300, 300)

	// 1. Opacity=0：整块卡片完全不可见。
	useEffect, curScale, curOpacity = true, 0.98, 0
	tester.Frame()
	if px := tester.Image().RGBAAt(150, 150); px.R != 0 || px.G != 0 || px.B != 0 {
		t.Fatalf("Opacity=0 时中心像素应为黑底，got=%v", px)
	}

	// 2. Scale=0.90, Opacity=0.5：围绕中心 (150, 150) 严格对称缩放（上下边距各缩 10px，零纵向位移）并按 50% 混合。
	useEffect, curScale, curOpacity = true, 0.90, 0.5
	tester.Frame()
	imgMid := tester.Image()
	center := imgMid.RGBAAt(150, 150)
	if center.R < 85 || center.R > 115 {
		t.Fatalf("Opacity=0.5 中心像素亮度应在 ~100 左右，got=%v", center)
	}
	// 上缘 y=54 与下缘 y=245 位于 0.90 缩放盒 [60, 240] 之外，应对称保持纯黑；盒内 y=65 与 y=234 对称亮起。
	if topOut, botOut := imgMid.RGBAAt(150, 54).R, imgMid.RGBAAt(150, 245).R; topOut != 0 || botOut != 0 {
		t.Fatalf("Scale=0.90 缩放盒外上下缘应对称为黑：top=%d bot=%d", topOut, botOut)
	}
	if topIn, botIn := imgMid.RGBAAt(150, 65).R, imgMid.RGBAAt(150, 234).R; topIn != botIn || topIn < 85 {
		t.Fatalf("Scale=0.90 缩放盒内上下缘应对称点亮（零 Y 位移）：top=%d bot=%d", topIn, botIn)
	}

	// 3. Scale=1, Opacity=1 与关闭 Effect 的稳态渲染结果一致。
	useEffect, curScale, curOpacity = true, 1, 1
	tester.Frame()
	atOne := tester.Image().RGBAAt(150, 150)
	useEffect = false
	tester.Frame()
	steady := tester.Image().RGBAAt(150, 150)
	if atOne != steady || steady.R != 200 {
		t.Fatalf("Scale=1,Opacity=1 应与稳态完全一致：atOne=%v steady=%v", atOne, steady)
	}
}

func TestMixAndWindowOuterColorAndQuantize(t *testing.T) {
	light := Compute(false, ui.Hex("#339cff"), 0.6)
	dark := Compute(true, ui.Hex("#339cff"), 0.6)

	if got := Mix(light, dark, 0); got != light {
		t.Fatalf("Mix(0) != light: %+v", got)
	}
	if got := Mix(light, dark, 1); got != dark {
		t.Fatalf("Mix(1) != dark: %+v", got)
	}
	mid := Mix(light, dark, 0.5)
	if mid.Shell.R <= dark.Shell.R || mid.Shell.R >= light.Shell.R {
		t.Fatalf("Mix(0.5) Shell 应在浅深之间: light=%+v mid=%+v dark=%+v", light.Shell, mid.Shell, dark.Shell)
	}
	if got := light.WindowOuterColor(true); got != light.WindowTint {
		t.Fatalf("浅色稳态毛玻璃应返回 WindowTint: got=%+v want=%+v", got, light.WindowTint)
	}
	if got := dark.WindowOuterColor(true); got != dark.WindowTint {
		t.Fatalf("深色稳态毛玻璃应返回 WindowTint: got=%+v want=%+v", got, dark.WindowTint)
	}
	if midOuter := mid.WindowOuterColor(true); midOuter.A <= mid.WindowTint.A {
		t.Fatalf("过渡中点毛玻璃应柔和抬高透明度缓冲系统材质切换: got=%d <= %d", midOuter.A, mid.WindowTint.A)
	}
	if QuantizedDarkMix(0) != 0 || QuantizedDarkMix(1) != 1 || QuantizedDarkMix(0.3) != 0.25 || QuantizedDarkMix(0.74) != 0.75 {
		t.Fatalf("QuantizedDarkMix 异常: 0.3->%v 0.74->%v", QuantizedDarkMix(0.3), QuantizedDarkMix(0.74))
	}
}

func TestResolveSmoothTransitionAndZeroLagHover(t *testing.T) {
	targetDark := false
	var lastPal Palette
	tester := ui.NewTester(func(c *ui.Context) {
		p := Resolve(c, targetDark, ui.Hex("#339cff"), 0.6, false)
		ApplyContext(c, p)
		lastPal = p
		c.Root().Background(p.Shell)
		// 模拟挂了 p.Hover 的卡片与挂了 p.Motion(Dialog) 的浮层，验证过渡中像素与背景同步无滞后。
		ui.Row(c.Key("root")).Fill().Children(func() {
			p.Hover(ui.Box(c.Key("card")).Size(200, 200).Background(p.Float))
			p.Motion(ui.Box(c.Key("dlg")).Size(200, 200).Background(p.Shell), motion.Dialog())
		})
	}, 440, 220)

	tester.Frame()
	if lastPal.Animating || lastPal.DarkMix != 0 {
		t.Fatalf("首帧应直接稳态浅色无动画: %+v", lastPal)
	}

	targetDark = true
	tester.Frame()
	tester.Advance(45 * time.Millisecond)
	tester.Frame()
	if !lastPal.Animating || lastPal.DarkMix <= 0.3 || lastPal.DarkMix >= 0.95 {
		t.Fatalf("45ms 应迅速推进且仍在平滑过渡中: darkMix=%.3f animating=%v", lastPal.DarkMix, lastPal.Animating)
	}
	img := tester.Image()
	// card 使用 p.Float，dlg 使用 p.Shell，均不应停留在纯白 255。
	if cardR := img.RGBAAt(50, 50).R; cardR >= 240 {
		t.Fatalf("过渡中 p.Hover(card) 不应滞留在纯白: R=%d darkMix=%.3f", cardR, lastPal.DarkMix)
	}
	if dlgR := img.RGBAAt(250, 50).R; dlgR >= 240 {
		t.Fatalf("过渡中 p.Motion(dlg) 不应滞留在纯白: R=%d darkMix=%.3f", dlgR, lastPal.DarkMix)
	}

	tester.Advance(220 * time.Millisecond)
	tester.Frame()
	if lastPal.Animating || lastPal.DarkMix != 1 {
		t.Fatalf("265ms 后应完全落定深色且停止请求帧: darkMix=%.3f animating=%v", lastPal.DarkMix, lastPal.Animating)
	}
}

func TestAnimateColorEpochAndZeroLag(t *testing.T) {
	targetDark := false
	reduced := false
	hovered := false
	var lastPal Palette
	var shown ui.Color

	tester := ui.NewTester(func(c *ui.Context) {
		p := Resolve(c, targetDark, ui.Hex("#339cff"), 0.6, reduced)
		lastPal = p
		btn := ui.Box(c.Key("btn")).Size(80, 32)
		want := p.InkFaint
		if hovered {
			want = p.Ink
		}
		shown = p.AnimateColor(btn, "fg", want, ui.Animation{Duration: 120 * time.Millisecond, Ease: motion.EaseOut, Oklab: true})
	}, 160, 80)

	tester.Frame()
	if lastPal.Animating || lastPal.Epoch != 0 {
		t.Fatalf("初始稳态异常: animating=%v epoch=%d", lastPal.Animating, lastPal.Epoch)
	}

	// 1. 浅色稳态下触发悬停，应平滑过渡（非瞬跳）。
	hovered = true
	tester.Frame()
	tester.Advance(40 * time.Millisecond)
	tester.Frame()
	if shown == lastPal.Ink || shown == lastPal.InkFaint {
		t.Fatalf("稳态悬停下 AnimateColor 应处于平滑中间色: shown=%+v faint=%+v ink=%+v", shown, lastPal.InkFaint, lastPal.Ink)
	}

	// 2. 切换深色第 0 帧即进入 Animating=true，AnimateColor 必须零滞后直出目标色。
	hovered = false
	targetDark = true
	tester.Frame()
	if !lastPal.Animating {
		t.Fatalf("切换主题第 0 帧即应标记 Animating=true，确保立即阻断所有局部颜色滞后")
	}
	if shown != lastPal.InkFaint {
		t.Fatalf("主题切换第 0 帧 AnimateColor 必须零滞后直出目标色: got=%+v want=%+v", shown, lastPal.InkFaint)
	}

	// 3. 过渡中点严格零滞后跟随色板。
	tester.Advance(50 * time.Millisecond)
	tester.Frame()
	if !lastPal.Animating || shown != lastPal.InkFaint {
		t.Fatalf("过渡中点 AnimateColor 必须严格等于当前色板目标色: animating=%v got=%+v want=%+v", lastPal.Animating, shown, lastPal.InkFaint)
	}

	// 4. 收敛进入深色稳态第一帧：Epoch 递增且绝不从旧浅色回闪。
	tester.Advance(220 * time.Millisecond)
	tester.Frame()
	if lastPal.Animating || lastPal.Epoch != 1 {
		t.Fatalf("收敛进入深色稳态后 Epoch 应递增至 1: animating=%v epoch=%d", lastPal.Animating, lastPal.Epoch)
	}
	if shown != lastPal.InkFaint {
		t.Fatalf("进入深色稳态首帧发生旧色回闪: got=%+v want=%+v", shown, lastPal.InkFaint)
	}

	// 5. 开启减少动态效果瞬间切回浅色：Epoch 再次递增，单帧无回闪落定浅色目标。
	reduced = true
	targetDark = false
	tester.Frame()
	if lastPal.Animating || lastPal.Epoch != 2 || shown != lastPal.InkFaint {
		t.Fatalf("ReduceMotion 瞬切浅色后 Epoch/颜色异常: animating=%v epoch=%d got=%+v want=%+v", lastPal.Animating, lastPal.Epoch, shown, lastPal.InkFaint)
	}
}

func TestResolveWithSkinSmoothTransitionAndBackdrop(t *testing.T) {
	var activeSkin *SkinOverride
	var lastPal Palette

	tester := ui.NewTester(func(c *ui.Context) {
		p := ResolveWithSkin(c, false, ui.Hex("#339cff"), 0.6, activeSkin, false)
		ApplyContext(c, p)
		lastPal = p
		c.Root().Background(p.WindowOuterColor(false)).Draw(func(painter *ui.Painter, r ui.Rect) {
			p.DrawWindowBackdrop(painter, r)
		})
	}, 200, 120)

	tester.Frame()
	if lastPal.HasSkin || lastPal.BackdropAlpha != 0 || lastPal.Dark {
		t.Fatalf("初始应为默认浅色: %+v", lastPal)
	}

	// 切到带外圈渐变的浅色皮肤：DarkMix 应始终保持 0，BackdropAlpha 平滑过渡至 1。
	activeSkin = &SkinOverride{
		Key:          "light-tone-sky",
		Dark:         false,
		HasBackdrop:  true,
		BackdropFrom: ui.Hex("#C5D6F2"),
		BackdropTo:   ui.Hex("#B8CCE8"),
		WindowBg:     ui.Hex("#C0D2EE"),
		Shell:        ui.Hex("#FAFCFF"),
		Sidebar:      ui.Hex("#DFE9F7"),
		Accent:       ui.Hex("#2F65C5"),
		Ink:          ui.Hex("#1A2840"),
	}
	tester.Frame()
	tester.Advance(50 * time.Millisecond)
	tester.Frame()
	if !lastPal.Animating || lastPal.DarkMix != 0 || lastPal.BackdropAlpha <= 0 || lastPal.BackdropAlpha >= 1 {
		t.Fatalf("浅色皮肤过渡中状态异常: anim=%v darkMix=%.3f bdAlpha=%.3f", lastPal.Animating, lastPal.DarkMix, lastPal.BackdropAlpha)
	}

	tester.Advance(220 * time.Millisecond)
	tester.Frame()
	if lastPal.Animating || !lastPal.HasSkin || lastPal.BackdropAlpha != 1 || lastPal.Shell != ui.Hex("#FAFCFF") {
		t.Fatalf("浅色皮肤应完全落定: anim=%v hasSkin=%v bdAlpha=%.3f shell=%+v", lastPal.Animating, lastPal.HasSkin, lastPal.BackdropAlpha, lastPal.Shell)
	}

	// 撤下皮肤，恢复默认浅色。
	activeSkin = nil
	tester.Frame()
	tester.Advance(240 * time.Millisecond)
	tester.Frame()
	if lastPal.Animating || lastPal.HasSkin || lastPal.BackdropAlpha != 0 || lastPal.Shell != ui.Hex("#ffffff") {
		t.Fatalf("撤下皮肤后应回到默认浅色: anim=%v hasSkin=%v bdAlpha=%.3f shell=%+v", lastPal.Animating, lastPal.HasSkin, lastPal.BackdropAlpha, lastPal.Shell)
	}
}

func TestDialogMotionTrackEnterInterruptAndReduced(t *testing.T) {
	var tr DialogMotionTrack
	t0 := time.Unix(1000, 0)

	// 初始关闭：静止在 0。
	if p, moving, rem := tr.Sync(t0, false, false); p != 0 || moving || rem != 0 {
		t.Fatalf("初始关闭状态异常: p=%v moving=%v rem=%v", p, moving, rem)
	}

	// 打开：0ms 起步为 0，入场起点定在首个可见帧；其后 40ms 处于入场中段，中途关闭应从当前进度平滑回退。
	p0, moving, rem := tr.Sync(t0, true, false)
	if p0 != 0 || !moving || rem != DialogEnterDuration {
		t.Fatalf("打开首帧异常: p=%v moving=%v rem=%v", p0, moving, rem)
	}
	start := t0.Add(16 * time.Millisecond)
	tr.Sample(start)
	pMid, moving, _ := tr.Sample(start.Add(40 * time.Millisecond))
	if !moving || pMid <= 0.1 || pMid >= 0.9 {
		t.Fatalf("入场 40ms 进度应在中间段: p=%v moving=%v", pMid, moving)
	}
	pInt, moving, rem := tr.Sync(start.Add(40*time.Millisecond), false, false)
	if !moving || pInt != pMid || rem != DialogExitDuration {
		t.Fatalf("中途关闭应从当前进度起退: p=%v want=%v moving=%v rem=%v", pInt, pMid, moving, rem)
	}
	pBack, moving, _ := tr.Sample(start.Add(64 * time.Millisecond))
	if !moving || pBack >= pMid {
		t.Fatalf("中途回退后进度应严格下降: before=%v after=%v moving=%v", pMid, pBack, moving)
	}
	if pEnd, moving, _ := tr.Sample(start.Add(200 * time.Millisecond)); pEnd != 0 || moving {
		t.Fatalf("退场结束后应收敛到 0: p=%v moving=%v", pEnd, moving)
	}

	// ReduceMotion 瞬切。
	if p, moving, rem := tr.Sync(t0.Add(300*time.Millisecond), true, true); p != 1 || moving || rem != 0 {
		t.Fatalf("ReduceMotion 打开应瞬切为 1: p=%v moving=%v rem=%v", p, moving, rem)
	}
}

// 打开那一帧耗时较长（首次构建并光栅化整页内容）时，入场仍须从首个可见帧开始走完整曲线，
// 不得因计时从打开帧起算而让首个可见帧已接近不透明。
func TestDialogMotionTrackDefersStartPastSlowOpenFrame(t *testing.T) {
	var tr DialogMotionTrack
	t0 := time.Unix(3000, 0)
	tr.Sync(t0, false, false)

	if p, moving, _ := tr.Sync(t0, true, false); p != 0 || !moving {
		t.Fatalf("打开帧应停在 0 并处于入场中: p=%v moving=%v", p, moving)
	}
	if p, moving, _ := tr.Sample(t0); p != 0 || !moving {
		t.Fatalf("打开帧内的绘制采样应仍为 0: p=%v moving=%v", p, moving)
	}
	firstVisible := t0.Add(40 * time.Millisecond)
	if p, moving, rem := tr.Sample(firstVisible); p != 0 || !moving || rem != DialogEnterDuration {
		t.Fatalf("耗时 40ms 的打开帧之后，首个可见帧应从 0 起步并剩余完整入场时长: p=%v moving=%v rem=%v", p, moving, rem)
	}
	if p, _, _ := tr.Sample(firstVisible.Add(16 * time.Millisecond)); p <= 0 || p >= 0.4 {
		t.Fatalf("起步后 16ms 应处于入场前段: p=%v", p)
	}
	if p, moving, _ := tr.Sample(firstVisible.Add(DialogEnterDuration)); p != 1 || moving {
		t.Fatalf("从首个可见帧起 200ms 后应落定为 1: p=%v moving=%v", p, moving)
	}

	// 首次初始化即为打开态时同样推迟起点。
	var initial DialogMotionTrack
	initial.Sync(t0, true, false)
	if p, _, _ := initial.Sample(firstVisible); p != 0 {
		t.Fatalf("初始化即打开时首个可见帧应从 0 起步: p=%v", p)
	}

	// 退场途中折返：内容仍在屏上，立即开始计时，不额外停一帧。
	tr.Sync(t0.Add(time.Second), false, false)
	midExit := t0.Add(time.Second + 40*time.Millisecond)
	pExit, _, _ := tr.Sample(midExit)
	tr.Sync(midExit, true, false)
	if p, _, _ := tr.Sample(midExit.Add(16 * time.Millisecond)); p <= pExit {
		t.Fatalf("退场途中折返应立即回升: exit=%v after=%v", pExit, p)
	}
}

func TestDrawFrostedSurfaceOpacity(t *testing.T) {
	renderAt := func(opacity float32) uint8 {
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Box(c).Size(32, 32).Background(ui.RGB(0, 0, 0)).Children(func() {
				ui.Box(c).Fill().Draw(func(p *ui.Painter, r ui.Rect) {
					tint := ui.RGBA(255, 255, 255, 0.60)
					DrawFrostedSurfaceOpacity(p, r, 4, tint, tint, 0, opacity)
				})
			})
		}, 32, 32)
		tt.Frame()
		return tt.Image().RGBAAt(16, 16).R
	}

	r0 := renderAt(0)
	rMid := renderAt(0.5)
	rFull := renderAt(1)
	if r0 != 0 {
		t.Fatalf("opacity=0 不应绘制遮罩，got R=%d", r0)
	}
	if rMid == 0 || rMid >= rFull {
		t.Fatalf("opacity=0.5 应位于 0 与 1 之间：r0=%d rMid=%d rFull=%d", r0, rMid, rFull)
	}
	if rFull < 140 || rFull > 165 {
		t.Fatalf("opacity=1 时 0.60 白色覆盖黑底应接近 153，got R=%d", rFull)
	}

	// 验证正圆角半径下四角保持底色而不绘成硬直角。
	rt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Size(32, 32).Background(ui.RGB(0, 0, 0)).Children(func() {
			ui.Box(c).Fill().Draw(func(p *ui.Painter, r ui.Rect) {
				tint := ui.RGBA(255, 255, 255, 1)
				DrawFrostedSurfaceOpacity(p, r, 4, tint, tint, 12, 1)
			})
		})
	}, 32, 32)
	rt.Frame()
	if cornerR, centerR := rt.Image().RGBAAt(0, 0).R, rt.Image().RGBAAt(16, 16).R; cornerR >= 16 || centerR < 240 {
		t.Fatalf("带 radius=12 的毛玻璃填充四角应保持圆角透明：cornerR=%d centerR=%d", cornerR, centerR)
	}
}

func TestDialogMotionTrackCustomDurationAndReduced(t *testing.T) {
	var tr DialogMotionTrack
	t0 := time.Unix(2000, 0)

	// 初始开启且非减弱动效：按 CardEnterDuration (150ms) 启动。
	p0, moving, rem := tr.SyncWithDuration(t0, true, false, CardEnterDuration, CardExitDuration)
	if p0 != 0 || !moving || rem != CardEnterDuration {
		t.Fatalf("自定义时长首帧开启异常: p=%v moving=%v rem=%v", p0, moving, rem)
	}
	// 入场起点定在首个可见帧。
	start := t0.Add(16 * time.Millisecond)
	tr.Sample(start)
	pMid, moving, remMid := tr.Sample(start.Add(75 * time.Millisecond))
	if !moving || pMid <= 0.4 || pMid >= 1 || remMid != 75*time.Millisecond {
		t.Fatalf("自定义入场中段异常: p=%v moving=%v rem=%v", pMid, moving, remMid)
	}
	if pEnd, moving, remEnd := tr.Sample(start.Add(CardEnterDuration)); pEnd != 1 || moving || remEnd != 0 {
		t.Fatalf("入场 150ms 后应收敛到 1: p=%v moving=%v rem=%v", pEnd, moving, remEnd)
	}

	// 关闭时按 CardExitDuration (120ms) 退场。
	pClose, moving, remClose := tr.SyncWithDuration(t0.Add(200*time.Millisecond), false, false, CardEnterDuration, CardExitDuration)
	if pClose != 1 || !moving || remClose != CardExitDuration {
		t.Fatalf("自定义时长关闭首帧异常: p=%v moving=%v rem=%v", pClose, moving, remClose)
	}
	if pClosed, moving, _ := tr.Sample(t0.Add(200*time.Millisecond + CardExitDuration)); pClosed != 0 || moving {
		t.Fatalf("退场 120ms 后应收敛到 0: p=%v moving=%v", pClosed, moving)
	}

	// 减弱动效立即瞬切。
	if p, moving, rem := tr.SyncWithDuration(t0.Add(400*time.Millisecond), true, true, CardEnterDuration, CardExitDuration); p != 1 || moving || rem != 0 {
		t.Fatalf("减弱动效打开应瞬切为 1: p=%v moving=%v rem=%v", p, moving, rem)
	}
	if p, moving, rem := tr.SyncWithDuration(t0.Add(410*time.Millisecond), false, true, CardEnterDuration, CardExitDuration); p != 0 || moving || rem != 0 {
		t.Fatalf("减弱动效关闭应瞬切为 0: p=%v moving=%v rem=%v", p, moving, rem)
	}
}

func TestDialogScaleFadeEffectAtOrigins(t *testing.T) {
	margin := ui.Point{X: 16, Y: 16}
	for _, tc := range []struct {
		name    string
		originX float32
		originY float32
	}{
		{name: "top-right", originX: 1, originY: 0},
		{name: "center", originX: 0.5, originY: 0.5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var tr DialogMotionTrack
			open := false
			tester := ui.NewTester(func(c *ui.Context) {
				tr.SyncWithDuration(c.Now(), open, false, CardEnterDuration, CardExitDuration)
				c.Root().Background(ui.RGB(0, 0, 0))
				ui.Box(c.Key("env-card")).Absolute().Left(40).Top(40).Size(200, 200).
					Background(ui.RGB(220, 220, 220)).Cache().
					Effect(DialogScaleFadeEffectAt(&tr, tc.originX, tc.originY, margin))
			}, 300, 300)

			// 初始关闭态：完全透明不可见。
			tester.Frame()
			if px := tester.Image().RGBAAt(140, 140); px.R != 0 {
				t.Fatalf("关闭态不应绘制像素: got=%v", px)
			}

			// 开启后先出首个可见帧定下入场起点，再推进极短时间（~15ms，scale 约 0.985），验证无 panic 且锚点像素符合几何预期。
			open = true
			tester.Frame()
			tester.Advance(16 * time.Millisecond)
			tester.Frame()
			tester.Advance(15 * time.Millisecond)
			tester.Frame()
			imgMid := tester.Image()
			if mid := imgMid.RGBAAt(140, 140); mid.R == 0 || mid.R >= 220 {
				t.Fatalf("%s 中段中心亮度应在 (0, 220): got=%v", tc.name, mid)
			}
			if tc.originX == 1 && tc.originY == 0 {
				// 右上角锚点 (240, 40) 保持贴边：右上角内侧 (239, 41) 应点亮，而左下角最外缘 (40, 239) 已向右上收缩为黑底。
				if trPx := imgMid.RGBAAt(239, 41); trPx.R == 0 {
					t.Fatalf("右上角锚点缩放时右上缘 (239,41) 应保持贴边点亮，got=%v", trPx)
				}
				if blPx := imgMid.RGBAAt(40, 239); blPx.R != 0 {
					t.Fatalf("右上角锚点缩放时左下最外缘 (40,239) 应收缩回黑底，got=%v", blPx)
				}
			}

			// 推进到落定：全卡片恢复满亮 220。
			tester.Advance(CardEnterDuration)
			tester.Frame()
			if steady := tester.Image().RGBAAt(140, 140); steady.R != 220 {
				t.Fatalf("%s 落定后中心应恢复 220，got=%v", tc.name, steady)
			}
		})
	}
}
