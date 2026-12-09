// regression_p7_test.go 验证 P7 外观页：ThemedBox 主题缩略图、ColorPicker 打开期调色零重建、行内代码前景副标题响应式与原地换肤。
package appearance

import (
	"bytes"
	"image"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/codetheme"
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

func TestP7AppearanceThemedBoxColorPickerNoRebuildAndInlineCodeFgSubtitle(t *testing.T) {
	darkMode := false
	a, host, _ := newAppearanceTestApp(&darkMode)
	a.Prefs.ReduceMotion = "on"
	m := locales.In("zh-Hans")

	rootBuilds := 0
	tester := ui.NewTester(func() {
		rootBuilds++
		c := ui.Current()
		palRes := theme.NewResolver(func() theme.Target {
			_ = a.Signals.Watch(kit.DomainTheme)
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
		ui.ScrollView().Key("p7-app-scroll").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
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

	bgLight := regionPixels(tester.Image(), image.Rect(2, 2, 12, 12))
	darkMode = true
	a.Signals.Notify(kit.DomainTheme)
	tester.Frame()
	bgDark := regionPixels(tester.Image(), image.Rect(2, 2, 12, 12))
	if bytes.Equal(bgLight, bgDark) {
		t.Fatal("切换主题后页面背景色应原地响应更新")
	}
	if rootBuilds != 1 {
		t.Fatalf("原地换肤不应触发根视图重建，rootBuilds=%d", rootBuilds)
	}
	// 切回浅色并确认缩略图卡仍各自保持隔离亮度。
	darkMode = false
	a.Signals.Notify(kit.DomainTheme)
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
		a.Signals.Notify(kit.DomainSettings, kit.DomainTheme)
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

	// 3. 行内代码自定义前景色副标题应实时响应自动/自定义切换。
	a.Prefs.InlineCodeMode = codetheme.InlineModeCustom
	a.Prefs.InlineCodeLightBg = "#EFEFEF"
	a.Prefs.InlineCodeLightFg = ""
	a.Signals.Notify(kit.DomainSettings)
	tester.Frame()
	if !tester.HasText(m.SettingsInlineCodeFollowsBg()) {
		t.Fatalf("自动前景色时应展示副标题 %q，texts=%q", m.SettingsInlineCodeFollowsBg(), tester.Texts())
	}

	// 手动指定非自动前景色后副标题应立即消失。
	a.Prefs.InlineCodeLightFg = "#FF00AA"
	a.Signals.Notify(kit.DomainSettings)
	tester.Frame()
	if tester.HasText(m.SettingsInlineCodeFollowsBg()) {
		t.Fatalf("指定自定义前景色后副标题 %q 应立即隐藏", m.SettingsInlineCodeFollowsBg())
	}

	// 清空自定义前景色恢复自动后副标题应立即恢复。
	a.Prefs.InlineCodeLightFg = ""
	a.Signals.Notify(kit.DomainSettings)
	tester.Frame()
	if !tester.HasText(m.SettingsInlineCodeFollowsBg()) {
		t.Fatalf("恢复自动前景色后副标题 %q 应立即重新显示", m.SettingsInlineCodeFollowsBg())
	}

	assertCleanSignals(t, tester)
}
