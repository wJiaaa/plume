// sidebar_resize_regression_test.go 验证 UI-11：常驻左侧边栏连续横向改宽期间 0 重建保留顶部导航句柄。
package rail

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
)

func TestUI11SidebarLiveZeroRebuildDuring60Resizes(t *testing.T) {
	a := &state.App{
		CurrentID:   "sess-ui11-side",
		SidebarOpen: true,
		Prefs:       state.Preferences{SidebarWidth: 260},
		Sessions:    []session.Summary{{ID: "sess-ui11-side", Title: "侧栏拖拽零重建"}},
	}
	h := &Host{}
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	sideWSig := ui.NewSignal(float32(260))
	tester := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildSidebarLive(a, h, p, SidebarLiveLayout{
				SidebarW:     sideWSig.Get,
				OpenProgress: func() float32 { return 1 },
				TopSpacerH:   36,
			})
			ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill))
		})
	}, 1200, 720)
	tester.SetLocale("zh-Hans")
	tester.Frame()
	tester.Frame()

	initialNav := a.SessionList.Shortcuts.TopNavAnchorHandle
	if !initialNav.Valid() {
		t.Fatalf("侧栏顶部胶囊导航锚点句柄应有效")
	}
	for i := 0; i < 60; i++ {
		sideWSig.Set(float32(228 + (i%16)*8))
		tester.Frame()
		if a.SessionList.Shortcuts.TopNavAnchorHandle != initialNav {
			t.Fatalf("第 %d 次横向调宽不应销毁重建侧栏顶导航栏", i)
		}
	}
}
