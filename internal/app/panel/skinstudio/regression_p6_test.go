// regression_p6_test.go 回归测试 Phase P6 换肤工坊改造：退场淡出期立刻卸掉 .Modal() 放行底层交互，且侧栏悬停仅写局部 RailHoverSig 不广播 DomainOverlays。
package skinstudio

import (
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
	"plume/internal/ui/tokens/theme"
)

func assertP6ReactiveClean(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("发现未追踪信号读取 Untracked: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("发现视图/绑定内非法写信号 OwnedWrites: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("发现静态无依赖副作用 StaticEffects: %v", se)
	}
}

func TestSkinStudioP6ExitFadeUnmountsModalAndRailHoverAvoidsGlobalBroadcast(t *testing.T) {
	dir := t.TempDir()
	app := &state.App{
		DataDir: dir,
		Prefs: state.Preferences{
			Theme:        string(mygo.ThemeLight),
			ReduceMotion: "off",
		},
	}
	h := &Host{
		HasModalBackdropOpen: func() bool { return HasSkinStudioDialog(app) },
		NotifyPopoutWindows:  func() {},
		ResolvedDarkTarget:   func() bool { return app.Prefs.Theme == string(mygo.ThemeDark) },
		SetThemeSource:       func(src mygo.ThemeSource) { app.Prefs.Theme = string(src) },
	}
	InitSkinStudio(app, h)

	underClicks := 0
	lightPal := theme.Compute(false, theme.AccentBlue, 0.5)
	var palSig *ui.Signal[theme.Palette]

	tt := ui.NewTesterWith(func() {
		palSig = ui.NewSignal(lightPal)
		theme.Bind(palSig)
		c := ui.Current()
		c.Root().Style(s.Background(theme.ColorOf(palSig, func(cur theme.Palette) s.Color { return cur.WindowBg })))
		m := locales.In(c.Locale())

		ui.Row().Key("p6-skin-root").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Key("p6-skin-rail").Style(s.Width(56), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.End), s.Padding(0, 0, 48, 0)).Children(func() {
				btn := action.IconButton(action.IconSpec{
					Key:       "p6-rail-skin",
					Icon:      icons.Palette,
					Label:     func() string { return m.SkinStudioTitle() },
					NoTooltip: true,
					Size:      32,
					IconSize:  17,
					Radius:    lightPal.RBtn,
					OnClick:   func() { OpenSkinStudio(app, h) },
				})
				BindQuickPopoverTrigger(app, btn)
			})
			ui.Column().Key("p6-skin-stage").Style(s.Grow(1), s.Height(s.Fill), s.Padding(24)).Children(func() {
				underBtn := ui.ButtonBase().Key("p6-under-btn").Label("底层交互按钮").Style(
					s.Width(140), s.Height(36), s.Align(s.Center), s.Justify(s.Center),
					s.Background(theme.ColorOf(palSig, func(cur theme.Palette) s.Color { return cur.Card })),
				)
				underBtn.Children(func() {
					ui.Text("底层交互按钮").Style(s.FontSize(13), s.TextColor(theme.ColorOf(palSig, func(cur theme.Palette) s.Color { return cur.Ink })))
				})
				underBtn.OnClick(func() { underClicks++ })
			})
		})
		BuildSkinStudioQuickPopover(app, h)
		BuildSkinStudioOverlay(app, h)
	}, 900, 620, ui.TesterOptions{
		Preferences:  ui.Preferences{ReduceMotion: false},
		ReduceMotion: false,
	})
	tt.SetLocale("zh-Hans")
	tt.Frame()

	// 1. 侧栏图标 OnHover 仅更新局部 RailHoverSig，不向全局广播 DomainOverlays。
	railRect, ok := tt.Find("换肤工坊")
	if !ok {
		t.Fatal("未找到侧栏换肤工坊按钮")
	}
	overlayRevBefore := app.Signals.Signal(kit.DomainOverlays).Peek()
	tt.MoveTo(ui.Point{X: railRect.X + railRect.W/2, Y: railRect.Y + railRect.H/2})
	if app.SkinStudio.RailHoverSig == nil || !app.SkinStudio.RailHoverSig.Peek() {
		t.Fatal("移入侧栏按钮后 RailHoverSig 应置为 true")
	}
	if got := app.Signals.Signal(kit.DomainOverlays).Peek(); got != overlayRevBefore {
		t.Fatalf("悬停触发前不应广播 DomainOverlays：before=%d after=%d", overlayRevBefore, got)
	}
	tt.MoveTo(ui.Point{X: 300, Y: 300})
	if app.SkinStudio.RailHoverSig.Peek() {
		t.Fatal("移出侧栏按钮后 RailHoverSig 应置为 false")
	}
	if got := app.Signals.Signal(kit.DomainOverlays).Peek(); got != overlayRevBefore {
		t.Fatalf("移出侧栏按钮不应广播 DomainOverlays：before=%d after=%d", overlayRevBefore, got)
	}

	// 2. 打开换肤工坊模态窗前先验证底层按钮可点击；打开后底层按钮应被 .Modal() 拦住。
	underRect, ok := tt.Find("底层交互按钮")
	if !ok {
		t.Fatal("未找到底层交互按钮")
	}
	underPt := ui.Point{X: underRect.X + underRect.W/2, Y: underRect.Y + underRect.H/2}
	tt.ClickAt(underPt)
	tt.Frame()
	if underClicks != 1 {
		t.Fatalf("弹窗未打开时底层按钮应可点击，got=%d", underClicks)
	}

	OpenSkinStudio(app, h)
	tt.Advance(240 * time.Millisecond)
	if !app.SkinStudio.DialogOpen {
		t.Fatal("换肤工坊应已打开")
	}
	tt.ClickAt(underPt)
	tt.Frame()
	if underClicks != 1 {
		t.Fatalf("弹窗打开期点击底层按钮位置不应穿透，got=%d", underClicks)
	}

	// 3. 重新确认处于打开态，关闭换肤工坊进入 120ms 退场淡出中途（仅推进 32ms）：.Modal() 应已清除，底层按钮立即可点。
	tt.Advance(200 * time.Millisecond)
	OpenSkinStudio(app, h)
	tt.Advance(240 * time.Millisecond)
	app.SkinStudio.DialogOpen = false
	app.Signals.Notify(kit.DomainOverlays)
	tt.Advance(32 * time.Millisecond)
	tt.ClickAt(underPt)
	tt.Frame()
	if underClicks != 2 {
		t.Fatalf("退场淡出期应已卸载 .Modal() 使底层按钮立即可点击，want=2 got=%d", underClicks)
	}

	// 等退场完全结束并核验零响应式违规。
	tt.Advance(200 * time.Millisecond)
	assertP6ReactiveClean(t, tt)
}
