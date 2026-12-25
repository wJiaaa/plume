// theme_preview_and_locale_test.go 验证外观页 ThemedBox 主题缩略图、ColorPicker 打开期调色零重建、阅读排版入口与双语切换。
package appearance

import (
	"bytes"
	"image"
	"testing"
	"unicode"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func regionPixels(img *image.RGBA, rect image.Rectangle) []byte {
	b := rect.Intersect(img.Bounds())
	if b.Empty() {
		return nil
	}
	out := make([]byte, 0, b.Dx()*b.Dy()*4)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			out = append(out, c.R, c.G, c.B, c.A)
		}
	}
	return out
}

func avgLuminance(img *image.RGBA, rect image.Rectangle) float64 {
	b := rect.Intersect(img.Bounds())
	if b.Empty() {
		return 0
	}
	var sum float64
	count := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			sum += (0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)) / 255.0
			count++
		}
	}
	return sum / float64(count)
}

func TestAppearanceThemedBoxColorPickerNoRebuildAndReadingEntry(t *testing.T) {
	darkMode := false
	a, host, _ := newAppearanceTestApp(&darkMode)
	a.Prefs.ReduceMotion = "on"
	m := locales.In("zh-Hans")

	rootBuilds := 0
	tester := ui.NewTester(func() {
		rootBuilds++
		c := ui.Current()
		palRes := theme.NewResolver(func() theme.Target {
			_ = a.Appearance.SkinRev()
			_ = a.Signals.Watch(kit.DomainSettings)
			return theme.Target{
				Dark:     darkMode,
				Accent:   a.Prefs.ResolvedAccentColorFor(darkMode),
				Contrast: 0.5,
				Reduced:  true,
			}
		})
		theme.Bind(palRes)
		c.Root().Style(s.Background(theme.ColorOf(palRes, func(cur theme.Palette) s.Color { return cur.Shell })))
		ui.ScrollView().Key("appearance-scroll").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(16)).Children(func() {
				BuildAppearancePage(a, host, m)
			})
		})
	}, 960, 2200)
	tester.Frame()

	// 1. 验证浅色与深色主题缩略图卡经 theme.ThemedBox 隔离渲染：浅色卡明亮、深色卡深邃，且切换全局深色主题时原地换肤零根重建。
	findCardCanvas := func(label string) image.Rectangle {
		t.Helper()
		for _, info := range tester.AccessAll() {
			if info.Role == ui.RoleButton && info.Name == label {
				return image.Rect(int(info.Bounds.X)+12, int(info.Bounds.Y)+12, int(info.Bounds.X+info.Bounds.W)-12, int(info.Bounds.Y)+68)
			}
		}
		t.Fatalf("找不到主题缩略图卡 %q", label)
		return image.Rectangle{}
	}
	lightCardRect := findCardCanvas(m.SettingsThemeLight())
	darkCardRect := findCardCanvas(m.SettingsThemeDark())
	lightLum := avgLuminance(tester.Image(), lightCardRect)
	darkLum := avgLuminance(tester.Image(), darkCardRect)
	if lightLum <= 0.70 || darkLum >= 0.35 {
		t.Fatalf("浅/深主题缩略图卡亮度隔离异常：lightLum=%.2f darkLum=%.2f", lightLum, darkLum)
	}

	// 1b. 验证「跟随系统」双主题缩略图卡经纯矢量几何半平面裁剪绘制（零 ClipPath）：
	// 左上浅色三角区明亮、右下深色三角区深邃，且切换全局深色主题时两半区保持独立亮暗对比。
	sysCardRect := findCardCanvas(m.SettingsThemeSystem())
	sysTopLeft := image.Rect(sysCardRect.Min.X+4, sysCardRect.Min.Y+4, sysCardRect.Min.X+sysCardRect.Dx()/3, sysCardRect.Min.Y+sysCardRect.Dy()/3)
	sysBotRight := image.Rect(sysCardRect.Max.X-sysCardRect.Dx()/3, sysCardRect.Max.Y-sysCardRect.Dy()/3, sysCardRect.Max.X-4, sysCardRect.Max.Y-4)
	if tl, br := avgLuminance(tester.Image(), sysTopLeft), avgLuminance(tester.Image(), sysBotRight); tl <= 0.70 || br >= 0.35 {
		t.Fatalf("跟随系统双主题缩略图卡对角分区亮度异常：topLeft=%.2f botRight=%.2f", tl, br)
	}

	bgLight := regionPixels(tester.Image(), image.Rect(2, 2, 12, 12))
	darkMode = true
	a.Appearance.BumpSkin()
	tester.Frame()
	if tl, br := avgLuminance(tester.Image(), sysTopLeft), avgLuminance(tester.Image(), sysBotRight); tl <= 0.70 || br >= 0.35 {
		t.Fatalf("切至深色主题后跟随系统双主题缩略图卡对角分区应仍保持左上浅/右下深：topLeft=%.2f botRight=%.2f", tl, br)
	}
	bgDark := regionPixels(tester.Image(), image.Rect(2, 2, 12, 12))
	if bytes.Equal(bgLight, bgDark) {
		t.Fatal("切换主题后页面背景色应原地响应更新")
	}
	if rootBuilds != 1 {
		t.Fatalf("原地换肤不应触发根视图重建，rootBuilds=%d", rootBuilds)
	}
	// 切回浅色并确认缩略图卡仍各自保持隔离亮度。
	darkMode = false
	a.Appearance.BumpSkin()
	tester.Frame()
	if avgLuminance(tester.Image(), lightCardRect) <= 0.70 || avgLuminance(tester.Image(), darkCardRect) >= 0.35 {
		t.Fatal("切回浅色后浅/深缩略图卡应继续保持独立亮暗主题")
	}

	// 2. 打开强调色 ColorPicker 弹层，连续更新强调色模拟拖拽，弹层与色块预设不得重建关闭。
	a.Settings.ColorPickerKey = "set-color-accent"
	a.Signals.Notify(kit.DomainSettings)
	tester.Frame()
	if a.Settings.ColorPickerKey != "set-color-accent" {
		t.Fatal("ColorPicker 应处于打开态")
	}
	for _, hex := range []string{"#FF3366", "#22AA88", "#6644EE"} {
		a.Prefs.LightAccentColor = hex
		a.SyncSettingsSignals()
		a.Signals.Notify(kit.DomainSettings)
		tester.Frame()
		if a.Settings.ColorPickerKey != "set-color-accent" {
			t.Fatalf("调色 %s 期间 ColorPicker 弹层被异常关闭", hex)
		}
	}
	if rootBuilds != 1 {
		t.Fatalf("调色期间不应触发根视图重建，rootBuilds=%d", rootBuilds)
	}
	a.Settings.ColorPickerKey = ""
	a.Signals.Notify(kit.DomainSettings)
	tester.Frame()

	// 3. 行内代码样式已收口至「阅读排版」，外观页应展示跳转入口且不再残留旧描边开关。
	if !tester.HasText(m.SettingsAppearanceReadingEntryTitle()) || !tester.HasText(m.SettingsAppearanceReadingEntryAction()) {
		t.Fatalf("外观页应展示阅读排版跳转入口，texts=%q", tester.Texts())
	}
	if tester.HasText(m.SettingsInlineCodeBorderTitle()) {
		t.Fatalf("外观页不应再残留已迁出的行内代码描边开关")
	}

	assertCleanSignals(t, tester)
}

func TestSystemThemePreviewDiagonalVectorClipExactness(t *testing.T) {
	lightPal := theme.Compute(false, theme.AccentBlue, 0.5)
	darkPal := theme.Compute(true, theme.AccentBlue, 0.5)

	// 1. 验证跟随系统双生圆润缩略图：左半为浅色窗（高亮度），右半为深色窗（低亮度），且四角均被 10px 圆角平滑裁净不露直角。
	tt := ui.NewTester(func() {
		canvas := ui.Box().Key("sys-preview-direct").Style(s.Width(180), s.Height(86))
		canvas.Draw(func(painter *ui.Painter, rect ui.Rect) {
			drawThemePreviewMini(painter, rect, mygo.ThemeSystem, lightPal, darkPal, lightPal, theme.AccentBlue)
		})
	}, 180, 86)
	defer tt.Close()
	tt.Frame()

	img := tt.Image()
	lumLeft := avgLuminance(img, image.Rect(16, 18, 72, 68))
	lumRight := avgLuminance(img, image.Rect(108, 18, 164, 68))
	if lumLeft <= 0.72 || lumRight >= 0.30 {
		t.Fatalf("跟随系统左右双生缩略图明暗对比异常：left=%.2f right=%.2f", lumLeft, lumRight)
	}
	// 四只最外顶点像素必须完整透出纯白底色（RGB >= 250），证明外框 10px 圆角已丝滑裁净、零直角壁纸溢出。
	for _, pt := range [][2]int{{0, 0}, {179, 0}, {0, 85}, {179, 85}} {
		c := img.RGBAAt(pt[0], pt[1])
		if c.R < 250 || c.G < 250 || c.B < 250 {
			t.Fatalf("缩略图外角 (%d,%d) 未被圆角裁净、疑似漏出直角壁纸：rgba=%+v", pt[0], pt[1], c)
		}
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("Untracked: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("OwnedWrites: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("StaticEffects: %v", se)
	}
}

func TestAppearanceMigratedStringsLocaleRoundTrip(t *testing.T) {
	darkMode := false
	a, host, _ := newAppearanceTestApp(&darkMode)
	a.Prefs.ReduceMotion = "on"
	zh := locales.In("zh-Hans")
	en := locales.In("en")

	tester := ui.NewTester(func() {
		c := ui.Current()
		pal := theme.Compute(false, theme.AccentBlue, 0.5)
		pal.Reduced = true
		theme.Bind(theme.StaticReader(pal))
		ui.DynamicOn(c.Locale, func(loc string) {
			ui.ScrollView().Key("app-locale-scroll").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(16)).Children(func() {
					BuildAppearancePage(a, host, locales.In(loc))
				})
			})
		})
	}, 960, 2400)
	defer tester.SetLocale("")

	zhWanted := []string{
		zh.SettingsPointerCursorTitle(), zh.SettingsPointerCursorDetail(),
		zh.SettingsAppearanceReadingEntryTitle(), zh.SettingsAppearanceReadingEntryAction(),
		zh.SettingsCodeLetterSpacingTitle(), zh.SettingsCodeLetterSpacingDetail(),
	}
	enWanted := []string{
		en.SettingsPointerCursorTitle(), en.SettingsPointerCursorDetail(),
		en.SettingsAppearanceReadingEntryTitle(), en.SettingsAppearanceReadingEntryAction(),
		en.SettingsCodeLetterSpacingTitle(), en.SettingsCodeLetterSpacingDetail(),
	}

	tester.SetLocale("zh-Hans")
	tester.Frame()
	for _, want := range zhWanted {
		if !tester.HasText(want) {
			t.Fatalf("中文态外观页缺少词条 %q", want)
		}
	}

	tester.SetLocale("en")
	tester.Frame()
	for _, want := range enWanted {
		if !tester.HasText(want) {
			t.Fatalf("英文态外观页缺少词条 %q，texts=%v", want, tester.Texts())
		}
		for _, r := range want {
			if unicode.Is(unicode.Han, r) {
				t.Fatalf("英文词条不得包含中文字符: %q", want)
			}
		}
	}
	for _, stale := range zhWanted {
		if tester.HasText(stale) {
			t.Fatalf("英文态外观页残留中文词条 %q", stale)
		}
	}

	tester.SetLocale("zh-Hans")
	tester.Frame()
	for _, want := range zhWanted {
		if !tester.HasText(want) {
			t.Fatalf("切回中文后外观页未恢复词条 %q", want)
		}
	}
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("Untracked: %v", u)
	}
	if w := tester.OwnedWrites(); len(w) > 0 {
		t.Fatalf("OwnedWrites: %v", w)
	}
	if se := tester.StaticEffects(); len(se) > 0 {
		t.Fatalf("StaticEffects: %v", se)
	}
}

func TestContrastPreviewBumpsOnlyContrastPreviewRev(t *testing.T) {
	darkMode := false
	a, host, _ := newAppearanceTestApp(&darkMode)
	a.Prefs.ReduceMotion = "on"
	m := locales.In("zh-Hans")
	ss := a.SettingsSignals()

	resolverRuns := 0
	var lastContrast float64
	tester := ui.NewTester(func() {
		palRes := theme.NewResolver(func() theme.Target {
			resolverRuns++
			_ = a.Appearance.SkinRev()
			_ = a.Appearance.ContrastPreviewRev()
			_ = ss.Theme.Get()
			_ = ss.ModeColors.Get()
			_ = ss.ModePrefs.Get()
			lastContrast = a.Prefs.ContrastValueFor(darkMode)
			return theme.Target{
				Dark:     darkMode,
				Accent:   a.Prefs.ResolvedAccentColorFor(darkMode),
				Contrast: lastContrast,
				Reduced:  true,
			}
		})
		theme.Bind(palRes)
		ui.ScrollView().Key("contrast-preview-scroll").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(16)).Children(func() {
				BuildAppearancePage(a, host, m)
			})
		})
	}, 960, 2200)
	defer tester.Close()
	tester.Frame()

	var sliderRect ui.Rect
	foundSlider := false
	for _, info := range tester.AccessAll() {
		if info.Role == ui.RoleSlider && info.Name == m.SettingsContrastTitle() {
			sliderRect = info.Bounds
			foundSlider = true
			break
		}
	}
	if !foundSlider {
		t.Fatalf("未找到对比度滑块 %q", m.SettingsContrastTitle())
	}

	previewBefore := ui.Untrack(a.Appearance.ContrastPreviewRev)
	appRevBefore := ss.AppearanceRev.Peek()
	genRevBefore := ss.GeneralRev.Peek()
	modePrefsBefore := ss.ModePrefs.Peek()
	runsBefore := resolverRuns

	// 拖动中仅触发 OnPreview：必须递增 ContrastPreviewRev 并刷新主题解析器，严禁触发 SyncSettingsSignals。
	startPt := ui.Point{X: sliderRect.X + sliderRect.W*0.30, Y: sliderRect.Y + sliderRect.H/2}
	dragPt := ui.Point{X: sliderRect.X + sliderRect.W*0.85, Y: sliderRect.Y + sliderRect.H/2}
	tester.Press(startPt, 0)
	tester.MoveTo(dragPt)
	tester.Frame()

	if ui.Untrack(a.Appearance.ContrastPreviewRev) <= previewBefore {
		t.Fatalf("对比度滑块 OnPreview 未递增 ContrastPreviewRev：%d -> %d", previewBefore, ui.Untrack(a.Appearance.ContrastPreviewRev))
	}
	if resolverRuns <= runsBefore || lastContrast <= 0.6 {
		t.Fatalf("对比度 OnPreview 应驱动主题解析器实时生效：runs=%d->%d contrast=%.2f", runsBefore, resolverRuns, lastContrast)
	}
	if ss.AppearanceRev.Peek() != appRevBefore || ss.GeneralRev.Peek() != genRevBefore || ss.ModePrefs.Peek() != modePrefsBefore {
		t.Fatalf("对比度 OnPreview 严禁调用 SyncSettingsSignals：appRev=%d->%d genRev=%d->%d",
			appRevBefore, ss.AppearanceRev.Peek(), genRevBefore, ss.GeneralRev.Peek())
	}

	// 松手触发 OnCommit 后才同步设置信号。
	tester.Release(dragPt)
	tester.Frame()
	if ss.ModePrefs.Peek() == modePrefsBefore {
		t.Fatalf("对比度滑块 OnCommit 后应同步 ModePrefs 快照：got=%+v", ss.ModePrefs.Peek())
	}
	assertCleanSignals(t, tester)
}
