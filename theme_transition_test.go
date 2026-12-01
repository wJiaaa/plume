package main

import (
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

func pixelLuma(c color.RGBA) float64 {
	return 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
}

func TestThemeSmoothOklabTransitionAndReversal(t *testing.T) {
	h := newHarness(t)
	h.tester.SetDark(false)
	h.settle()

	lightPal := plumePalette(false, accentPresets[0].color, h.app.prefs.contrastValue())
	darkPal := plumePalette(true, accentPresets[0].color, h.app.prefs.contrastValue())

	chatX, chatY := int(railWidth+sidebarDefaultWidth)+60, 140
	sideX, sideY := int(railWidth)+40, 300

	startImg := h.tester.Image()
	startChat := startImg.RGBAAt(chatX, chatY)
	startSide := startImg.RGBAAt(sideX, sideY)
	if startChat.R != lightPal.shell.R || startChat.G != lightPal.shell.G || startChat.B != lightPal.shell.B {
		t.Fatalf("初始浅色对话底色 = %v, want %+v", startChat, lightPal.shell)
	}

	// 1. 切换到深色后，在不同时间采样，确认像素按 Oklab 单调柔和变暗而非一帧硬切。
	h.tester.SetDark(true)
	h.tester.Advance(90 * time.Millisecond)
	h.tester.Frame()
	mid1Img := h.tester.Image()
	mid1Chat := mid1Img.RGBAAt(chatX, chatY)
	mid1Side := mid1Img.RGBAAt(sideX, sideY)

	h.tester.Advance(90 * time.Millisecond)
	h.tester.Frame()
	mid2Img := h.tester.Image()
	mid2Chat := mid2Img.RGBAAt(chatX, chatY)
	mid2Side := mid2Img.RGBAAt(sideX, sideY)

	lStart, lMid1, lMid2, lDark := pixelLuma(startChat), pixelLuma(mid1Chat), pixelLuma(mid2Chat), pixelLuma(color.RGBA{R: darkPal.shell.R, G: darkPal.shell.G, B: darkPal.shell.B, A: 255})
	if !(lStart > lMid1+8 && lMid1 > lMid2+8 && lMid2 > lDark+4) {
		t.Fatalf("浅→深过渡期间对话底色应严格单调柔和变暗，实际亮度 start=%.1f -> 90ms=%.1f -> 180ms=%.1f -> dark=%.1f",
			lStart, lMid1, lMid2, lDark)
	}
	if !(pixelLuma(startSide) > pixelLuma(mid1Side)+5 && pixelLuma(mid1Side) > pixelLuma(mid2Side)+5) {
		t.Fatalf("浅→深过渡期间侧栏应与主区域同步平滑变暗，实际 start=%v -> 90ms=%v -> 180ms=%v",
			startSide, mid1Side, mid2Side)
	}

	// 2. 过渡中途反向切回浅色：应从当前中间亮度顺滑回升，不得先瞬跳深色或瞬跳纯白。
	h.tester.SetDark(false)
	h.tester.Advance(80 * time.Millisecond)
	h.tester.Frame()
	revMid := h.tester.Image().RGBAAt(chatX, chatY)
	lRevMid := pixelLuma(revMid)
	if !(lRevMid > lMid2+4 && lRevMid < lStart-4) {
		t.Fatalf("中途反向切回浅色应从中间色顺滑回升：mid2=%.1f -> rev80ms=%.1f -> light=%.1f", lMid2, lRevMid, lStart)
	}

	h.tester.Advance(500 * time.Millisecond)
	h.tester.Frame()
	settledLight := h.tester.Image().RGBAAt(chatX, chatY)
	if settledLight.R != lightPal.shell.R || settledLight.G != lightPal.shell.G || settledLight.B != lightPal.shell.B {
		t.Fatalf("过渡完成后应精准落定浅色底色：%v, want %+v", settledLight, lightPal.shell)
	}

	// 3. 打开设置弹窗后切深色：验证弹窗卡片外框（shell）与内部卡片（card）同步变暗，无滞后撕裂，且完成后精准落定。
	h.app.settingsOpen = true
	h.app.settingsSection = secAppearance
	h.settle()
	h.tester.SetDark(true)
	h.tester.Advance(140 * time.Millisecond)
	h.tester.Frame()
	midSetImg := h.tester.Image()
	headerPx := midSetImg.RGBAAt(620, 81)
	cardPx := midSetImg.RGBAAt(620, 380)
	if lHdr := pixelLuma(headerPx); !(lHdr < lStart-10 && lHdr > lDark+10) {
		t.Fatalf("设置弹窗顶栏在明暗过渡中应平滑同步变色，140ms 亮度=%.1f (light=%.1f dark=%.1f)", lHdr, lStart, lDark)
	}
	if lCard := pixelLuma(cardPx); !(lCard < lStart-10 && lCard > lDark+10) {
		t.Fatalf("设置弹窗内容卡片在明暗过渡中应平滑同步变色，140ms 亮度=%.1f (light=%.1f dark=%.1f)", lCard, lStart, lDark)
	}
	h.tester.Advance(500 * time.Millisecond)
	h.tester.Frame()
	settledSetImg := h.tester.Image()
	settledHdrPx := settledSetImg.RGBAAt(620, 81)
	if settledHdrPx.R != darkPal.shell.R || settledHdrPx.G != darkPal.shell.G || settledHdrPx.B != darkPal.shell.B {
		t.Fatalf("设置弹窗顶栏落定深色异常：got=%v want=%+v", settledHdrPx, darkPal.shell)
	}
	settledCardPx := settledSetImg.RGBAAt(620, 380)
	if settledCardPx.R != darkPal.card.R || settledCardPx.G != darkPal.card.G || settledCardPx.B != darkPal.card.B {
		t.Fatalf("设置弹窗卡片落定深色异常：got=%v want=%+v", settledCardPx, darkPal.card)
	}
}

func TestThemeReduceMotionInstantSnap(t *testing.T) {
	h := newHarness(t)
	h.app.prefs.ReduceMotion = "on"
	h.tester.SetDark(false)
	h.settle()

	darkPal := plumePalette(true, accentPresets[0].color, h.app.prefs.contrastValue())
	chatX, chatY := int(railWidth+sidebarDefaultWidth)+60, 140

	h.tester.SetDark(true)
	h.tester.Frame()
	px := h.tester.Image().RGBAAt(chatX, chatY)
	if px.R != darkPal.shell.R || px.G != darkPal.shell.G || px.B != darkPal.shell.B {
		t.Fatalf("开启减少动态效果后切深色应单帧瞬间到位：got=%v want=%+v", px, darkPal.shell)
	}
}

func TestWindowVibrancySmoothOuterEnvelope(t *testing.T) {
	lightPal := plumePalette(false, accentPresets[0].color, 0.6)
	darkPal := plumePalette(true, accentPresets[0].color, 0.6)
	if got := lightPal.windowOuterColor(true); got != lightPal.windowTint {
		t.Fatalf("浅色稳态毛玻璃底色应保持 windowTint：got=%+v want=%+v", got, lightPal.windowTint)
	}
	if got := darkPal.windowOuterColor(true); got != darkPal.windowTint {
		t.Fatalf("深色稳态毛玻璃底色应保持 windowTint：got=%+v want=%+v", got, darkPal.windowTint)
	}
	mid := mixPalette(lightPal, darkPal, 0.5)
	midOuter := mid.windowOuterColor(true)
	if midOuter.A <= mid.windowTint.A {
		t.Fatalf("过渡中点毛玻璃外圈应柔和抬高不透明度缓冲系统底层切换：midOuter.A=%d <= midTint.A=%d", midOuter.A, mid.windowTint.A)
	}
}

func TestRailThemeQuickToggleButton(t *testing.T) {
	h := newHarness(t)
	h.tester.SetDark(false)
	h.settle()

	lightPal := plumePalette(false, accentPresets[0].color, h.app.prefs.contrastValue())
	darkPal := plumePalette(true, accentPresets[0].color, h.app.prefs.contrastValue())
	chatX, chatY := int(railWidth+sidebarDefaultWidth)+60, 140

	if err := h.tester.Click("切换明暗主题"); err != nil {
		t.Fatalf("找不到或无法点击活动栏明暗主题切换按钮：%v", err)
	}
	if h.app.prefs.Theme != string(mygo.ThemeDark) {
		t.Fatalf("浅色下点击活动栏明暗切换应切为深色，实际 %q", h.app.prefs.Theme)
	}
	// 点击后 120ms 应处于平滑过渡中，500ms 后精准落定深色。
	h.tester.Advance(120 * time.Millisecond)
	h.tester.Frame()
	midLuma := pixelLuma(h.tester.Image().RGBAAt(chatX, chatY))
	if !(midLuma < float64(lightPal.shell.R)-10 && midLuma > float64(darkPal.shell.R)+10) {
		t.Fatalf("点击活动栏明暗切换后应播放平滑过渡，120ms 亮度=%.1f", midLuma)
	}
	h.tester.Advance(500 * time.Millisecond)
	h.tester.Frame()
	if got := h.tester.Image().RGBAAt(chatX, chatY); got.R != darkPal.shell.R {
		t.Fatalf("点击切换深色后应落定深色底色：got=%v want=%+v", got, darkPal.shell)
	}

	if err := h.tester.Click("切换明暗主题"); err != nil {
		t.Fatalf("深色下再次点击活动栏明暗切换失败：%v", err)
	}
	if h.app.prefs.Theme != string(mygo.ThemeLight) {
		t.Fatalf("深色下点击活动栏明暗切换应切为浅色，实际 %q", h.app.prefs.Theme)
	}
	h.tester.Advance(500 * time.Millisecond)
	h.tester.Frame()
	if got := h.tester.Image().RGBAAt(chatX, chatY); got.R != lightPal.shell.R {
		t.Fatalf("再次点击切换浅色后应落定浅色底色：got=%v want=%+v", got, lightPal.shell)
	}
}
