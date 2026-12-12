package skinstudio

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
)

func TestSkinStudioQuickPopoverHoverSwitchAndClickModal(t *testing.T) {
	dir := t.TempDir()
	app := &state.App{
		DataDir: dir,
		Prefs: state.Preferences{
			Theme:        string(mygo.ThemeLight),
			ReduceMotion: "on",
		},
	}
	var appliedTheme mygo.ThemeSource
	h := &Host{
		HasModalBackdropOpen: func() bool { return HasSkinStudioDialog(app) },
		NotifyPopoutWindows:  func() {},
		ResolvedDarkTarget: func() bool {
			return app.Prefs.Theme == string(mygo.ThemeDark)
		},
		SetThemeSource: func(src mygo.ThemeSource) {
			app.Prefs.Theme = string(src)
			appliedTheme = src
		},
	}
	InitSkinStudio(app, h)

	tester := ui.NewTesterWith(func() {
		pal := NewThemeResolver(app, h)
		c := ui.Current()
		ui.Dynamic(func() {
			p := pal.Get()
			p.Reduced = true
			c.Root().Style(s.Background(p.WindowBg))
			m := locales.In(c.Locale())
			ui.Row().Key("test-root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
				ui.Column().Key("test-rail").Style(
					s.Width(48), s.NoShrink(true), s.Height(s.Fill),
					s.Align(s.Center), s.Justify(s.End), s.Padding(0, 0, 48, 0),
				).Children(func() {
					btn := action.IconButton(action.IconSpec{
						Key:       "rail-skin-studio",
						Icon:      icons.Palette,
						Label:     func() string { return m.SkinStudioTitle() },
						NoTooltip: true,
						Size:      32,
						IconSize:  17,
						Radius:    p.RBtn,
						Tone:      action.IconToneMuted,
						Active:    func() bool { return app.SkinStudio.DialogOpen || app.SkinStudio.QuickPopoverOpen },
						OnClick:   func() { OpenSkinStudio(app, h) },
					})
					BindQuickPopoverTrigger(app, btn)
				})
				ui.Column().Key("test-stage").Style(
					s.Grow(1), s.Height(s.Fill), s.Padding(24),
					s.Radius(p.RCard), s.Background(p.Shell), s.BorderWidth(1), s.BorderColor(p.LineFloat),
				).Children(func() {
					ui.Text("主对话舞台预览区").Style(s.FontSize(15), s.TextColor(p.Ink))
				})
			})
			BuildSkinStudioQuickPopover(app, h)
			BuildSkinStudioOverlay(app, h)
		})
	}, 900, 620, ui.TesterOptions{
		Preferences:  ui.Preferences{ReduceMotion: true},
		ReduceMotion: true,
	})
	tester.SetLocale("zh-Hans")
	tester.Frame()
	assertCleanSkinSignals(t, tester)

	railBtn, ok := tester.Find("换肤工坊")
	if !ok {
		t.Fatal("未找到左侧活动栏换肤工坊按钮")
	}
	bpt := ui.Point{X: railBtn.X + railBtn.W/2, Y: railBtn.Y + railBtn.H/2}

	// 1. 移入按钮：未满 120ms 不立即弹出；满 120ms 后弹出快捷切换 Popover。
	// MyGo 1.0 中 MoveTo/Advance/Click/Key 均自带结尾 Frame（推进 16ms）。
	tester.MoveTo(bpt)
	if app.SkinStudio.QuickPopoverOpen {
		t.Fatal("刚移入按钮 0ms 时不应立即弹出快捷浮层")
	}
	tester.Advance(60 * time.Millisecond)
	if app.SkinStudio.QuickPopoverOpen {
		t.Fatal("移入 ~76ms（未满 120ms）时不应弹出快捷浮层")
	}
	tester.Advance(60 * time.Millisecond)
	if !app.SkinStudio.QuickPopoverOpen {
		t.Fatal("移入满 120ms 后应自动弹出快捷切换浮层")
	}
	for _, want := range []string{"跟随系统", "浅色", "深色", "晴空", "Clawd 深色", "更多"} {
		if !tester.HasText(want) {
			t.Fatalf("快捷浮层缺少预期文本 %q，texts=%q", want, tester.Texts())
		}
	}

	if dumpDir := os.Getenv("PLUME_DUMP_VISUAL_DIR"); dumpDir != "" {
		tester.Advance(300 * time.Millisecond)
		dumpPopoverPNG(t, filepath.Join(dumpDir, "quick_popover_light.png"), tester.Image())
	}

	// 2. 经 8px 间隙移入 Popover 内部（<200ms），浮层保持打开并可快捷切换皮肤。
	skyRect, ok := tester.Find("应用「晴空」")
	if !ok {
		t.Fatal("未在快捷浮层中找到「应用「晴空」」按钮")
	}
	// 先模拟短暂停留于按钮与浮层之间的 8px 空隙
	tester.MoveTo(ui.Point{X: railBtn.X + railBtn.W + 4, Y: bpt.Y})
	tester.Advance(60 * time.Millisecond)
	if !app.SkinStudio.QuickPopoverOpen {
		t.Fatal("鼠标跨过 8px 间隙（<200ms）时快捷浮层不应提前关闭")
	}
	// 落入浮层内部并点击「晴空」
	tester.MoveTo(ui.Point{X: skyRect.X + skyRect.W/2, Y: skyRect.Y + skyRect.H/2})
	tester.Advance(250 * time.Millisecond)
	if !app.SkinStudio.QuickPopoverOpen {
		t.Fatal("鼠标停留在快捷浮层内部时不应自动关闭")
	}
	if err := tester.Click("应用「晴空」"); err != nil {
		t.Fatalf("快捷浮层点击「晴空」失败: %v", err)
	}
	active, ok := ActiveStudioSkin(app)
	if !ok || active.ID != "light-tone-sky" {
		t.Fatalf("点击「晴空」后应立即激活 light-tone-sky，got ok=%v id=%q", ok, active.ID)
	}
	if !app.SkinStudio.QuickPopoverOpen {
		t.Fatal("快捷浮层内切换皮肤后应保持浮层打开，方便继续对比预览")
	}
	if dumpDir := os.Getenv("PLUME_DUMP_VISUAL_DIR"); dumpDir != "" {
		tester.Advance(300 * time.Millisecond)
		dumpPopoverPNG(t, filepath.Join(dumpDir, "quick_popover_sky.png"), tester.Image())
	}

	// 3. 在浮层内点击「深色」：撤下工坊皮肤并切系统深色。
	if err := tester.Click("深色"); err != nil {
		t.Fatalf("快捷浮层点击「深色」失败: %v", err)
	}
	if _, stillActive := ActiveStudioSkin(app); stillActive {
		t.Fatal("快捷浮层点击「深色」后应撤下工坊皮肤")
	}
	if appliedTheme != mygo.ThemeDark || app.Prefs.Theme != string(mygo.ThemeDark) {
		t.Fatalf("快捷浮层点击「深色」应切换为深色主题，got=%q", app.Prefs.Theme)
	}
	if dumpDir := os.Getenv("PLUME_DUMP_VISUAL_DIR"); dumpDir != "" {
		tester.Advance(300 * time.Millisecond)
		dumpPopoverPNG(t, filepath.Join(dumpDir, "quick_popover_dark.png"), tester.Image())
	}

	// 4. 鼠标移出按钮与浮层超过 200ms 后自动收起。
	tester.MoveTo(ui.Point{X: 760, Y: 100})
	tester.Advance(100 * time.Millisecond)
	if !app.SkinStudio.QuickPopoverOpen {
		t.Fatal("移出仅 ~116ms 时应在 200ms 宽限期内保持打开")
	}
	tester.Advance(120 * time.Millisecond)
	if app.SkinStudio.QuickPopoverOpen {
		t.Fatal("移出超过 200ms 后快捷浮层应自动关闭")
	}
	if tester.HasText("跟随系统") {
		t.Fatal("移出超过 200ms 的定时器唤醒帧应直接跳过渲染浮层，避免静止光标下画面滞留")
	}

	// 5. 再次悬停打开后，按 Escape 关闭并在鼠标未离开按钮时不再自动复弹。
	tester.MoveTo(bpt)
	tester.Advance(140 * time.Millisecond)
	if !app.SkinStudio.QuickPopoverOpen {
		t.Fatal("再次移入满 120ms 后应重新弹出快捷浮层")
	}
	tester.Key(0, ui.KeyEscape)
	if app.SkinStudio.QuickPopoverOpen {
		t.Fatal("按 Escape 后快捷浮层应立即关闭")
	}
	tester.Advance(200 * time.Millisecond)
	if app.SkinStudio.QuickPopoverOpen {
		t.Fatal("Escape 关闭后鼠标未离开按钮前不应自动重新弹出")
	}

	// 6. 鼠标离开再移入打开浮层后，点击左侧栏按钮应关闭浮层并打开完整换肤工坊弹窗。
	tester.MoveTo(ui.Point{X: 760, Y: 100})
	tester.MoveTo(bpt)
	tester.Advance(140 * time.Millisecond)
	if !app.SkinStudio.QuickPopoverOpen {
		t.Fatal("重新移入后应再次打开快捷浮层")
	}
	tester.ClickAt(bpt)
	if !app.SkinStudio.DialogOpen || app.SkinStudio.QuickPopoverOpen {
		t.Fatalf("悬停浮层展开时点击左侧按钮应关闭浮层并打开完整弹窗：dialog=%v popover=%v", app.SkinStudio.DialogOpen, app.SkinStudio.QuickPopoverOpen)
	}

	// 7. 关闭弹窗后，从快捷浮层点击「打开换肤工坊」（更多）同样进入完整弹窗。
	app.SkinStudio.DialogOpen = false
	app.Signals.Notify(kit.DomainOverlays)
	tester.Frame()
	tester.MoveTo(ui.Point{X: 760, Y: 100})
	tester.MoveTo(bpt)
	tester.Advance(140 * time.Millisecond)
	if err := tester.Click("打开换肤工坊"); err != nil {
		t.Fatalf("点击快捷浮层「更多/打开换肤工坊」失败: %v", err)
	}
	if !app.SkinStudio.DialogOpen || app.SkinStudio.QuickPopoverOpen {
		t.Fatalf("点击快捷浮层「更多」应关闭浮层并打开完整弹窗：dialog=%v popover=%v", app.SkinStudio.DialogOpen, app.SkinStudio.QuickPopoverOpen)
	}
	assertCleanSkinSignals(t, tester)
}

func dumpPopoverPNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	if img == nil {
		return
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create %s: %v", path, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode %s: %v", path, err)
	}
}
