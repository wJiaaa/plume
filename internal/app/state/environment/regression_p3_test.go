// regression_p3_test.go 覆盖 P3 环境卡片 ModeOverlay 逐层 Esc 门控与 Popover 锚点宽度响应式追踪回归。
package environment

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestP3OverlayCardEscapeLayerByLayerNeverSwallowsSubmenuOrGlobalEsc(t *testing.T) {
	m := testMessages()
	p := theme.Compute(false, theme.AccentBlue, 0.6)
	p.Reduced = true

	st := &State{ActiveSessionID: "sess-p3-esc", ActiveCWD: "/work/plume", OverlayOpen: true}
	globalEsc := 0
	host := Host{
		ContextHost: ContextHost{
			SessionID: "sess-p3-esc",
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
