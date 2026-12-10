// t3_fields_boundary_test.go 覆盖 layout 包全部 2 个单入口结构体（NativeScrollOptions、OverlayScrollbarSpec）的静态、热更新、nil、0 与 false 边界。
package layout

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestT3LayoutSpecsBoundaries(t *testing.T) {
	pal := theme.Compute(false, s.Hex("#339cff"), 0.5)
	fadeCol := ui.NewSignal(s.Hex("#ffffff"))
	viewH := ui.NewSignal(float32(120))
	overscroll := ui.NewSignal(float32(0))
	hostHov := ui.NewSignal(false)
	edgeHov := ui.NewSignal(false)

	st1 := ui.NewScrollState()
	st2 := ui.NewScrollState()
	barSt := ui.NewScrollState()
	barNilSt := ui.NewScrollState()

	tt := ui.NewTester(func() {
		theme.With(pal, func() {
			ui.Column().Style(s.Width(320), s.Height(360), s.Gap(8)).Children(func() {
				// 1. NativeScrollOptions: EdgeFadeColor 动态 + nil 边界
				ui.Box().Style(s.Width(s.Fill), s.Height(100)).Children(func() {
					NativeScroll("t3-ns-dyn", st1, NativeScrollOptions{
						EdgeFadeColor: fadeCol.Get,
					}, func() {
						ui.Box().Style(s.Width(s.Fill), s.Height(300))
					})
				})
				ui.Box().Style(s.Width(s.Fill), s.Height(80)).Children(func() {
					NativeScroll("t3-ns-nil", st2, NativeScrollOptions{}, func() {
						ui.Box().Style(s.Width(s.Fill), s.Height(200))
					})
				})
				// 2. OverlayScrollbarSpec: 4 组动态 + nil 边界
				ui.Box().Style(s.Width(s.Fill), s.Height(120)).Children(func() {
					OverlayScrollbar(OverlayScrollbarSpec{
						Key:         "t3-bar-dyn",
						State:       barSt,
						ViewHeight:  viewH.Get,
						Overscroll:  overscroll.Get,
						HostHovered: hostHov.Get,
						EdgeHovered: edgeHov.Get,
						ShowOnHover: true,
					})
					OverlayScrollbar(OverlayScrollbarSpec{
						Key:   "t3-bar-nil",
						State: barNilSt,
					})
				})
			})
		})
	}, 360, 400)
	defer tt.Close()
	tt.Frame()

	// 热更新全部字段：渐变色、视口高度、越界、悬停状态与 0/false 边界
	fadeCol.Set(s.Hex("#111214"))
	viewH.Set(140)
	overscroll.Set(18)
	hostHov.Set(true)
	edgeHov.Set(true)
	tt.Frame()

	fadeCol.Set(s.Color{})
	viewH.Set(0)
	overscroll.Set(0)
	hostHov.Set(false)
	edgeHov.Set(false)
	tt.Frame()

	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("Untracked: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("OwnedWrites: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("StaticEffects: %v", got)
	}
}
