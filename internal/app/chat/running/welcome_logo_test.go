package running

import (
	"bytes"
	"image"
	"image/png"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/pane"
	"plume/internal/infra/assets"
	"plume/internal/ui/tokens/theme"
)

func TestWelcomeLogoDualBladeSegmentation(t *testing.T) {
	src, err := png.Decode(bytes.NewReader(assets.BrandLogoPNG()))
	if err != nil {
		t.Fatalf("解码内嵌 BrandLogoPNG 失败: %v", err)
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	alpha8 := make([]uint8, w*h)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		row := (y - b.Min.Y) * w
		for x := b.Min.X; x < b.Max.X; x++ {
			_, _, _, a := src.At(x, y).RGBA()
			alpha8[row+(x-b.Min.X)] = uint8(a >> 8)
		}
	}

	labels := segmentFeatherBlades(alpha8, w, h)
	var upperCnt, lowerCnt int
	var upperSumY, lowerSumY float64
	for i, lbl := range labels {
		y := i / w
		switch lbl {
		case 1:
			upperCnt++
			upperSumY += float64(y)
		case 2:
			lowerCnt++
			lowerSumY += float64(y)
		}
	}
	if upperCnt < 10000 || lowerCnt < 10000 {
		t.Fatalf("双瓣拆分像素异常：upper=%d lower=%d", upperCnt, lowerCnt)
	}
	if upperSumY/float64(upperCnt) >= lowerSumY/float64(lowerCnt) {
		t.Fatalf("上瓣质心应高于下瓣：upperY=%.1f lowerY=%.1f", upperSumY/float64(upperCnt), lowerSumY/float64(lowerCnt))
	}

	blades := welcomeLogoBitmaps()
	for name, bmp := range map[string]*ui.Bitmap{
		"upper.light": blades.upper.light,
		"upper.dark":  blades.upper.dark,
		"upper.color": blades.upper.color,
		"lower.light": blades.lower.light,
		"lower.dark":  blades.lower.dark,
		"lower.color": blades.lower.color,
	} {
		if bmp == nil {
			t.Fatalf("羽瓣位图 %s 不应为 nil", name)
		}
		bw, bh := bmp.Size()
		if bw != w/2 || bh != h/2 {
			t.Fatalf("羽瓣位图 %s 应为 2x 下采样尺寸 %dx%d，实际 %dx%d", name, w/2, h/2, bw, bh)
		}
	}
}

func TestWelcomeLogoMotionEntranceSettlesToIdle(t *testing.T) {
	t0 := time.Unix(1_000_000, 0)
	mot := newWelcomeLogoMotion(welcomeLogoInitSpec{
		Now:          t0,
		PlayEntrance: true,
		Reduced:      false,
	})

	f0, active0 := mot.step(t0, 70, false)
	if !active0 {
		t.Fatal("入场首帧应处于动画活跃状态")
	}
	if f0.upper.rotRad == 0 || f0.lower.rotRad == 0 || f0.upper.rotRad*f0.lower.rotRad >= 0 {
		t.Fatalf("入场首帧上下瓣应带相反初始夹角差：upper=%.4f lower=%.4f", f0.upper.rotRad, f0.lower.rotRad)
	}

	var sawSheen bool
	var settled bool
	var lastFrame welcomeLogoFrame
	for step := 1; step <= 180; step++ {
		now := t0.Add(time.Duration(step) * 16 * time.Millisecond)
		frame, active := mot.step(now, 70, false)
		lastFrame = frame
		if frame.sheenAlpha > 0.15 {
			sawSheen = true
		}
		if !active {
			settled = true
			break
		}
	}
	if !sawSheen {
		t.Fatal("入场过程应触发斜向掠光包络")
	}
	if !settled {
		t.Fatal("入场动画应在合理窗口内收敛并停帧回 0fps")
	}
	if lastFrame.upper.rotRad != 0 || lastFrame.lower.rotRad != 0 ||
		lastFrame.lusterAlpha != 0 || lastFrame.sheenAlpha != 0 ||
		lastFrame.upper.alpha != 1 || lastFrame.lower.alpha != 1 {
		t.Fatalf("收敛后应精确归零静态：%+v", lastFrame)
	}
}

func TestWelcomeLogoMotionHoverClickAndReduced(t *testing.T) {
	t0 := time.Unix(1_000_000, 0)
	mot := newWelcomeLogoMotion(welcomeLogoInitSpec{
		Now:          t0,
		PlayEntrance: false,
		Reduced:      false,
	})

	if _, active := mot.step(t0, 70, false); active {
		t.Fatal("未开启入场且未悬停时首帧应直接 0fps 静息")
	}

	if !mot.setHovered(true, false) {
		t.Fatal("进入悬停应唤醒动画循环")
	}
	mot.setPointer(56, 18, 70, 70, false)

	now := t0
	var hoverFrame welcomeLogoFrame
	for range 45 {
		now = now.Add(16 * time.Millisecond)
		hoverFrame, _ = mot.step(now, 70, false)
	}
	if hoverFrame.lusterAlpha < welcomeLusterPeak*0.8 {
		t.Fatalf("悬停稳态应展现偏光珠光：got=%.4f want>=%.4f", hoverFrame.lusterAlpha, welcomeLusterPeak*0.8)
	}
	if hoverFrame.hoverGlow < 0.05 {
		t.Fatalf("悬停稳态应带微弱明度抬升：got=%.4f", hoverFrame.hoverGlow)
	}
	if math.Abs(float64(hoverFrame.upper.rotRad-hoverFrame.lower.rotRad)) < 0.015 {
		t.Fatalf("悬停时上下瓣应以羽根为支点产生轻微分叉偏转：upper=%.4f lower=%.4f", hoverFrame.upper.rotRad, hoverFrame.lower.rotRad)
	}

	if !mot.triggerClickFlick(now, false) {
		t.Fatal("点击轻弹应唤醒动画循环")
	}
	flickFrame, flickActive := mot.step(now.Add(48*time.Millisecond), 70, false)
	if !flickActive || flickFrame.sheenAlpha <= 0.1 {
		t.Fatalf("点击轻弹应触发瞬时掠光与弹性摆动：active=%v sheen=%.4f", flickActive, flickFrame.sheenAlpha)
	}

	// 离开悬停后平滑归静并回到 0fps。
	mot.setHovered(false, false)
	var returned bool
	for range 180 {
		now = now.Add(16 * time.Millisecond)
		if _, active := mot.step(now, 70, false); !active {
			returned = true
			break
		}
	}
	if !returned {
		t.Fatal("离开悬停后应在合理时长内归零停帧回 0fps")
	}

	// 减弱动态效果开启时所有触发均不产生位移或珠光，直接静息。
	motRed := newWelcomeLogoMotion(welcomeLogoInitSpec{
		Now:          t0,
		PlayEntrance: true,
		Reduced:      true,
	})
	if motRed.setHovered(true, true) {
		t.Fatal("减弱动效开启时悬停不应启动帧循环")
	}
	if motRed.triggerClickFlick(t0, true) {
		t.Fatal("减弱动效开启时点击不应启动帧循环")
	}
	redFrame, redActive := motRed.step(t0, 70, true)
	if redActive || redFrame.upper.rotRad != 0 || redFrame.lusterAlpha != 0 || redFrame.sheenAlpha != 0 {
		t.Fatalf("减弱动效下应严格静态归位：active=%v frame=%+v", redActive, redFrame)
	}
}

func TestWelcomeLogoHeadlessRenderAndInteractions(t *testing.T) {
	dark := theme.Compute(true, s.Hex("#339cff"), 0)
	cp := pane.NewChatPane(pane.PrimaryID, pane.ModeFull)

	tester := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(dark))
		ui.Box().Style(
			s.Width(s.Fill), s.Height(s.Fill),
			s.Background(dark.Shell),
			s.Align(s.Center), s.Justify(s.Center),
		).Children(func() {
			buildWelcomeBrandMark(welcomeBrandMarkSpec{
				Pane:         cp,
				Size:         func() s.Length { return s.Px(70) },
				PlayEntrance: true,
			})
		})
	}, 240, 240)
	defer tester.Close()

	// 推进时钟让落羽入场完成，采样静息态哑光像素基线。
	tester.Advance(1400 * time.Millisecond)
	tester.Frame()

	logoR, ok := tester.Find("Plume Logo")
	if !ok {
		t.Fatal("未找到 Plume Logo 元素")
	}
	if math.Abs(float64(logoR.W-70)) > 1 || math.Abs(float64(logoR.H-70)) > 1 {
		t.Fatalf("Plume Logo 布局尺寸应严格保持 70x70，实际 %+v", logoR)
	}
	restNonBg, restBlueBias := measureLogoPixels(tester.Image(), logoR)
	if restNonBg < 400 {
		t.Fatalf("静息态双瓣着色器应渲染可见羽毛像素，实际非背景像素数=%d", restNonBg)
	}

	// 验证悬停偏光珠光与点击轻弹：悬停后羽毛区域应出现克制的蓝紫偏光增量且无异常溢出。
	cx, cy := logoR.X+logoR.W*0.5, logoR.Y+logoR.H*0.5
	tester.MoveTo(ui.Point{X: cx + 6, Y: cy + 8})
	tester.Advance(360 * time.Millisecond)
	hoverNonBg, hoverBlueBias := measureLogoPixels(tester.Image(), logoR)
	if hoverNonBg < 400 {
		t.Fatalf("悬停态双瓣着色器应渲染可见羽毛像素，实际非背景像素数=%d", hoverNonBg)
	}
	if hoverBlueBias <= restBlueBias+1.0 {
		t.Fatalf("悬停暗纹偏光应较静息哑光灰呈现轻微蓝紫偏色增量：restBlueBias=%.2f hoverBlueBias=%.2f", restBlueBias, hoverBlueBias)
	}

	tester.ClickAt(ui.Point{X: cx, Y: cy})
	tester.Advance(120 * time.Millisecond)

	// 移出悬停并等待彻底回静。
	tester.MoveTo(ui.Point{X: 2, Y: 2})
	tester.Advance(1500 * time.Millisecond)
	tester.Frame()

	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("untracked signal reads: %v", u)
	}
	if st := tester.StaticEffects(); len(st) > 0 {
		t.Fatalf("static effects: %v", st)
	}
	if ow := tester.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("owned writes: %v", ow)
	}
}

func TestWelcomeLogoLightThemeRendersVisibleBlades(t *testing.T) {
	light := theme.Compute(false, s.Hex("#007aff"), 0)
	cp := pane.NewChatPane(pane.PrimaryID, pane.ModeFull)

	tester := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(light))
		ui.Box().Style(
			s.Width(s.Fill), s.Height(s.Fill),
			s.Background(light.Shell),
			s.Align(s.Center), s.Justify(s.Center),
		).Children(func() {
			buildWelcomeBrandMark(welcomeBrandMarkSpec{
				Pane:         cp,
				Size:         func() s.Length { return s.Px(70) },
				PlayEntrance: false,
			})
		})
	}, 240, 240)
	defer tester.Close()
	tester.Frame()

	logoR, ok := tester.Find("Plume Logo")
	if !ok {
		t.Fatal("浅色模式下未找到 Plume Logo")
	}
	nonBg, _ := measureLogoPixels(tester.Image(), logoR)
	if nonBg < 400 {
		t.Fatalf("浅色模式应渲染可见哑光羽毛像素，实际非背景像素数=%d", nonBg)
	}
}

func measureLogoPixels(img *image.RGBA, logoR ui.Rect) (nonBg int, avgBlueMinusRed float64) {
	bg := img.RGBAAt(4, 4)
	var sumBR float64
	for y := int(logoR.Y); y < int(logoR.Y+logoR.H); y++ {
		for x := int(logoR.X); x < int(logoR.X+logoR.W); x++ {
			px := img.RGBAAt(x, y)
			if absInt(int(px.R)-int(bg.R))+absInt(int(px.G)-int(bg.G))+absInt(int(px.B)-int(bg.B)) > 24 {
				nonBg++
				sumBR += float64(px.B) - float64(px.R)
			}
		}
	}
	if nonBg > 0 {
		avgBlueMinusRed = sumBR / float64(nonBg)
	}
	return nonBg, avgBlueMinusRed
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
