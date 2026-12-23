// card_overlay_shield_test.go 验证悬浮模式（ModeOverlay）的环境卡片点击防护、外部关闭与逐层 Esc 门控。
package environment

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestEnvironmentCardOverlayDoesNotPenetrateUnderlyingButton(t *testing.T) {
	m := testMessages()
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	st := &State{}
	st.ResetForSession("sess-overlay-shield", "/repo/demo")
	st.OverlayOpen = true
	prefsSig := ui.NewSignalFunc(Prefs{Open: true}, nil)
	bgClicks := 0

	host := Host{
		ContextHost: ContextHost{
			SessionID: "sess-overlay-shield",
			CWD:       "/repo/demo",
			Reduced:   true,
			Mode:      ModeOverlay,
			Prefs:     prefsSig.Get,
			OnSavePrefs: func(next Prefs) {
				prefsSig.Set(next)
			},
		},
	}

	tester := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Box().Key("stage").Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
				// 底层铺满按钮，模拟卡片下方被遮住的对话区可点击元素。
				ui.ButtonBase().Key("underlying-btn").Style(
					s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
				).Label("底层按钮").OnClick(func() {
					bgClicks++
				})
				BuildCard(m, st, host, 640, nil)
			})
		})
	}, 640, 480)
	defer tester.Close()
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Advance(100 * time.Millisecond)
	tester.Frame()

	titleRect, ok := tester.Find("概览")
	if !ok {
		t.Fatalf("未找到悬浮环境卡片标题，texts=%v", tester.Texts())
	}

	// 点击环境卡片标题静态文字处：既不关闭卡片，也不穿透触发底层按钮。
	tester.ClickAt(ui.Point{X: titleRect.X + titleRect.W/2, Y: titleRect.Y + titleRect.H/2})
	tester.Frame()
	if !st.OverlayOpen || bgClicks != 0 {
		t.Fatalf("点击悬浮环境卡片空白区不应关闭卡片或穿透底层按钮：open=%v bgClicks=%d", st.OverlayOpen, bgClicks)
	}

	// 点击卡片左侧外部区域：应关闭环境卡片。
	tester.Press(ui.Point{X: 20, Y: 20}, 0)
	tester.Release(ui.Point{X: 20, Y: 20})
	tester.Frame()
	if st.OverlayOpen {
		t.Fatal("点击悬浮环境卡片外部应关闭环境卡片")
	}
	assertCleanTester(t, tester)
}

func TestOverlayCardEscapeLayerByLayerNeverSwallowsSubmenuOrGlobalEsc(t *testing.T) {
	m := testMessages()
	p := theme.Compute(false, theme.AccentBlue, 0.6)
	p.Reduced = true

	st := &State{ActiveSessionID: "sess-overlay-esc", ActiveCWD: "/work/plume", OverlayOpen: true}
	globalEsc := 0
	host := Host{
		ContextHost: ContextHost{
			SessionID: "sess-overlay-esc",
			CWD:       "/work/plume",
			Reduced:   true,
			Mode:      ModeOverlay,
			Prefs:     func() Prefs { return Prefs{Open: true} },
		},
		OpenTargetHost: OpenTargetHost{
			OpenTargets: []OpenTarget{
				{ID: "zed", Label: "Zed"},
				{ID: "vscode", Label: "VS Code"},
			},
			SelectedOpenID: "zed",
		},
	}

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.Shortcut(0, ui.KeyEscape, func() { globalEsc++ })
		sections := BuildSections(m, st, host)
		ui.Box().Key("stage").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildCard(m, st, host, 800, sections)
		})
		ui.Overlay(func() {})
		BuildOverlays(m, st, host, sections)
	}, 800, 560)
	tester.Frame()

	if !st.OverlayOpen {
		t.Fatalf("初始悬浮卡片应处于打开态")
	}

	// 打开子菜单（OpenInMenu），确保卡片层 Esc 彻底卸载，第一次 Esc 仅关闭子菜单。
	st.OpenInMenu = true
	st.Touch()
	tester.Frame()
	if !tester.HasText("VS Code") {
		t.Fatalf("OpenIn 子菜单应展示候选目标 VS Code，实际=%q", tester.Texts())
	}

	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if st.OpenInMenu {
		t.Fatalf("第一次按 Esc 应关闭 OpenIn 子菜单而非被外层卡片吞掉")
	}
	if !st.OverlayOpen {
		t.Fatalf("第一次按 Esc 仅关闭子菜单，环境卡片应仍保持打开")
	}
	if globalEsc != 0 {
		t.Fatalf("关闭子菜单时不应穿透触发全局 Esc，got=%d", globalEsc)
	}

	// 第二次 Esc 关闭环境卡片本身。
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if st.OverlayOpen {
		t.Fatalf("第二次按 Esc 应关闭环境卡片")
	}
	if globalEsc != 0 {
		t.Fatalf("关闭环境卡片时不应触发全局 Esc，got=%d", globalEsc)
	}

	// 第三次 Esc 在卡片关闭后必须正常落到全局处理器（不可残留吞键）。
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if globalEsc != 1 {
		t.Fatalf("卡片关闭后第三次按 Esc 应正常触发全局 Esc，got=%d", globalEsc)
	}
	assertCleanTester(t, tester)
}

func TestOverlayCardSwallowOutsideSubmenuKeepsParentCardOpen(t *testing.T) {
	m := testMessages()
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	st := &State{ActiveSessionID: "sess-overlay-swallow", ActiveCWD: "/work/plume", OverlayOpen: true}
	bgClicks := 0
	host := Host{
		ContextHost: ContextHost{
			SessionID: "sess-overlay-swallow",
			CWD:       "/work/plume",
			Reduced:   true,
			Mode:      ModeOverlay,
			Prefs:     func() Prefs { return Prefs{Open: true} },
		},
		OpenTargetHost: OpenTargetHost{
			OpenTargets: []OpenTarget{
				{ID: "zed", Label: "Zed"},
				{ID: "vscode", Label: "VS Code"},
			},
			SelectedOpenID: "zed",
		},
	}

	tester := ui.NewTester(func() {
		theme.With(p, func() {
			sections := BuildSections(m, st, host)
			ui.Box().Key("stage").Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
				ui.ButtonBase().Key("underlying-btn").Style(
					s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
				).Label("底层按钮").OnClick(func() {
					bgClicks++
				})
				BuildCard(m, st, host, 640, sections)
			})
			BuildOverlays(m, st, host, sections)
		})
	}, 640, 480)
	defer tester.Close()
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Advance(100 * time.Millisecond)
	tester.Frame()

	st.OpenInMenu = true
	st.Touch()
	tester.Frame()
	if !tester.HasText("VS Code") {
		t.Fatalf("OpenIn 子菜单应展示候选目标 VS Code，实际=%q", tester.Texts())
	}

	// 第一次点击卡片与子菜单之外的底层按钮：SwallowOutside 应仅关闭子菜单、吞掉底层点击，且保留父级环境卡片。
	tester.ClickAt(ui.Point{X: 24, Y: 24})
	tester.Frame()
	if st.OpenInMenu {
		t.Fatal("第一次点击外部后 OpenIn 子菜单应关闭")
	}
	if bgClicks != 0 {
		t.Fatalf("SwallowOutside 子菜单关闭时应吞掉底层按钮点击，bgClicks=%d", bgClicks)
	}
	if !st.OverlayOpen {
		t.Fatal("关闭 SwallowOutside 子菜单的同一次外部点击不应连带关闭父级环境卡片")
	}

	// 第二次点击卡片外部：此时已无打开子菜单，应正常关闭父级环境卡片。
	tester.ClickAt(ui.Point{X: 24, Y: 24})
	tester.Frame()
	if st.OverlayOpen {
		t.Fatal("子菜单已关闭后再次点击外部应关闭父级环境卡片")
	}
	assertCleanTester(t, tester)
}
