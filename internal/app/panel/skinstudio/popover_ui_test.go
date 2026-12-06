package skinstudio

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

func TestSkinStudioQuickPopoverHoverSwitchAndClickModal(t *testing.T) {
	dir := t.TempDir()
	app := &state.App{
		DataDir: dir,
		Prefs:   state.Preferences{Theme: string(mygo.ThemeLight)},
	}
	var appliedTheme mygo.ThemeSource
	h := &Host{
		HasModalBackdropOpen: func() bool { return HasSkinStudioDialog(app) },
		NotifyPopoutWindows:  func() {},
		ResolvedDarkTarget: func(c *ui.Context) bool {
			return app.Prefs.Theme == string(mygo.ThemeDark)
		},
		SetThemeSource: func(src mygo.ThemeSource) {
			app.Prefs.Theme = string(src)
			appliedTheme = src
		},
	}
	InitSkinStudio(app, h)

	tester := ui.NewTester(func(c *ui.Context) {
		p := ResolvedThemePalette(app, h, c)
		p.Reduced = true
		c.Root().Background(p.WindowBg)
		m := locales.In(c.Locale())
		ui.Row(c.Key("test-root")).Fill().AlignItems(ui.Stretch).Children(func() {
			ui.Column(c.Key("test-rail")).Width(kit.RailWidth).Shrink(0).FillHeight().
				AlignItems(ui.Center).Justify(ui.End).Padding(0, 0, 48, 0).Children(func() {
				btn := kit.IconButton(c, p, kit.IconButtonSpec{
					Key:       "rail-skin-studio",
					Icon:      icons.Palette,
					Label:     m.SkinStudioTitle(),
					NoTooltip: true,
					Size:      32,
					IconSize:  17,
					Radius:    p.RBtn,
					Tone:      kit.IconToneMuted,
					Active:    app.SkinStudio.DialogOpen || app.SkinStudio.QuickPopoverOpen,
					OnClick:   func() { OpenSkinStudio(app, h, c) },
				})
				btn.Bind(&app.SkinStudio.RailBtnHandle)
				app.SkinStudio.RailHovered = btn.Hovered() && !btn.Pressed()
			})
			ui.Column(c.Key("test-stage")).Grow(1).FillHeight().Padding(24).
				Radius(p.RCard).Background(p.Shell).Border(1, p.LineFloat).Children(func() {
				ui.Text(c, "主对话舞台预览区").FontSize(15).TextColor(p.Ink)
			})
		})
		BuildSkinStudioQuickPopover(app, h, c, p)
		BuildSkinStudioOverlay(app, h, c, p)
	}, 900, 620)
	tester.SetLocale("zh-Hans")
	tester.SetPreferences(ui.Preferences{ReduceMotion: true})
	tester.Frame()

	railBtn, ok := tester.Find("换肤工坊")
	if !ok {
		t.Fatal("未找到左侧活动栏换肤工坊按钮")
	}
	bx, by := railBtn.X+railBtn.W/2, railBtn.Y+railBtn.H/2

	// 1. 移入按钮：未满 120ms 不立即弹出；满 120ms 后弹出快捷切换 Popover。
	tester.Move(bx, by)
	tester.Frame()
	if app.SkinStudio.QuickPopoverOpen {
		t.Fatal("刚移入按钮 0ms 时不应立即弹出快捷浮层")
	}
	tester.Advance(60 * time.Millisecond)
	tester.Frame()
	if app.SkinStudio.QuickPopoverOpen {
		t.Fatal("移入 60ms（未满 120ms）时不应弹出快捷浮层")
	}
	tester.Advance(80 * time.Millisecond)
	tester.Frame()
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
		tester.Frame()
		dumpPopoverPNG(t, filepath.Join(dumpDir, "quick_popover_light.png"), tester.Image())
	}

	// 2. 经 8px 间隙移入 Popover 内部（<200ms），浮层保持打开并可快捷切换皮肤。
	skyRect, ok := tester.Find("应用「晴空」")
	if !ok {
		t.Fatal("未在快捷浮层中找到「应用「晴空」」按钮")
	}
	// 先模拟短暂停留于按钮与浮层之间的 8px 空隙
	tester.Move(railBtn.X+railBtn.W+4, by)
	tester.Frame()
	tester.Advance(60 * time.Millisecond)
	tester.Frame()
	if !app.SkinStudio.QuickPopoverOpen {
		t.Fatal("鼠标跨过 8px 间隙（60ms < 200ms）时快捷浮层不应提前关闭")
	}
	// 落入浮层内部并点击「晴空」
	tester.Move(skyRect.X+skyRect.W/2, skyRect.Y+skyRect.H/2)
	tester.Frame()
	tester.Advance(250 * time.Millisecond)
	tester.Frame()
	if !app.SkinStudio.QuickPopoverOpen {
		t.Fatal("鼠标停留在快捷浮层内部时不应自动关闭")
	}
	if err := tester.Click("应用「晴空」"); err != nil {
		t.Fatalf("快捷浮层点击「晴空」失败: %v", err)
	}
	tester.Frame()
	active, ok := ActiveStudioSkin(app)
	if !ok || active.ID != "light-tone-sky" {
		t.Fatalf("点击「晴空」后应立即激活 light-tone-sky，got ok=%v id=%q", ok, active.ID)
	}
	if !app.SkinStudio.QuickPopoverOpen {
		t.Fatal("快捷浮层内切换皮肤后应保持浮层打开，方便继续对比预览")
	}
	if dumpDir := os.Getenv("PLUME_DUMP_VISUAL_DIR"); dumpDir != "" {
		tester.Advance(300 * time.Millisecond)
		tester.Frame()
		dumpPopoverPNG(t, filepath.Join(dumpDir, "quick_popover_sky.png"), tester.Image())
	}

	// 3. 在浮层内点击「深色」：撤下工坊皮肤并切系统深色。
	if err := tester.Click("深色"); err != nil {
		t.Fatalf("快捷浮层点击「深色」失败: %v", err)
	}
	tester.Frame()
	if _, stillActive := ActiveStudioSkin(app); stillActive {
		t.Fatal("快捷浮层点击「深色」后应撤下工坊皮肤")
	}
	if appliedTheme != mygo.ThemeDark || app.Prefs.Theme != string(mygo.ThemeDark) {
		t.Fatalf("快捷浮层点击「深色」应切换为深色主题，got=%q", app.Prefs.Theme)
	}
	if dumpDir := os.Getenv("PLUME_DUMP_VISUAL_DIR"); dumpDir != "" {
		tester.Advance(300 * time.Millisecond)
		tester.Frame()
		dumpPopoverPNG(t, filepath.Join(dumpDir, "quick_popover_dark.png"), tester.Image())
	}

	// 4. 鼠标移出按钮与浮层超过 200ms 后自动收起。
	tester.Move(760, 100)
	tester.Frame()
	tester.Advance(100 * time.Millisecond)
	tester.Frame()
	if !app.SkinStudio.QuickPopoverOpen {
		t.Fatal("移出仅 100ms 时应在宽限期内保持打开")
	}
	tester.Advance(130 * time.Millisecond)
	if app.SkinStudio.QuickPopoverOpen {
		t.Fatal("移出超过 200ms 后快捷浮层应自动关闭")
	}
	if tester.HasText("跟随系统") {
		t.Fatal("移出超过 200ms 的定时器唤醒帧应直接跳过渲染浮层，避免静止光标下画面滞留")
	}

	// 5. 再次悬停打开后，按 Escape 关闭并在鼠标未离开按钮时不再自动复弹。
	tester.Move(bx, by)
	tester.Frame()
	tester.Advance(140 * time.Millisecond)
	tester.Frame()
	if !app.SkinStudio.QuickPopoverOpen {
		t.Fatal("再次移入满 120ms 后应重新弹出快捷浮层")
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if app.SkinStudio.QuickPopoverOpen {
		t.Fatal("按 Escape 后快捷浮层应立即关闭")
	}
	tester.Advance(200 * time.Millisecond)
	tester.Frame()
	if app.SkinStudio.QuickPopoverOpen {
		t.Fatal("Escape 关闭后鼠标未离开按钮前不应自动重新弹出")
	}

	// 6. 鼠标离开再移入打开浮层后，点击左侧栏按钮应关闭浮层并打开完整换肤工坊弹窗。
	tester.Move(760, 100)
	tester.Frame()
	tester.Move(bx, by)
	tester.Frame()
	tester.Advance(140 * time.Millisecond)
	tester.Frame()
	if !app.SkinStudio.QuickPopoverOpen {
		t.Fatal("重新移入后应再次打开快捷浮层")
	}
	tester.ClickAt(bx, by)
	tester.Frame()
	if !app.SkinStudio.DialogOpen || app.SkinStudio.QuickPopoverOpen {
		t.Fatalf("悬停浮层展开时点击左侧按钮应关闭浮层并打开完整弹窗：dialog=%v popover=%v", app.SkinStudio.DialogOpen, app.SkinStudio.QuickPopoverOpen)
	}

	// 7. 关闭弹窗后，从快捷浮层点击「打开换肤工坊」（更多）同样进入完整弹窗。
	app.SkinStudio.DialogOpen = false
	tester.Move(760, 100)
	tester.Frame()
	tester.Move(bx, by)
	tester.Frame()
	tester.Advance(140 * time.Millisecond)
	tester.Frame()
	if err := tester.Click("打开换肤工坊"); err != nil {
		t.Fatalf("点击快捷浮层「更多/打开换肤工坊」失败: %v", err)
	}
	tester.Frame()
	if !app.SkinStudio.DialogOpen || app.SkinStudio.QuickPopoverOpen {
		t.Fatalf("点击快捷浮层「更多」应关闭浮层并打开完整弹窗：dialog=%v popover=%v", app.SkinStudio.DialogOpen, app.SkinStudio.QuickPopoverOpen)
	}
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
