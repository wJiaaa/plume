package overlays

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestQuitConfirmQuitsOnlyAfterTheUserInsists(t *testing.T) {
	a := &state.App{}
	win := a.MainWindow()
	quits := 0
	h := &Host{Deps: Deps{}}
	h.QuitApp = func() { quits++ }
	pal := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	tt := ui.NewTester(func() {
		theme.Bind(pal)
		v := newView(a, h)
		ui.Column().Children(func() {
			v.showByCond(func() { v.buildQuitConfirmDialog(win) }, win.Confirms.WatchQuit)
		})
	}, 900, 600)
	t.Cleanup(tt.Close)
	tt.SetLocale("zh-Hans")
	m := locales.In("zh-Hans")
	tt.Frame()
	if tt.HasText(m.QuitConfirmTitle()) {
		t.Fatal("没有关窗时不该弹出退出确认")
	}
	win.Confirms.SetQuit(true)
	tt.Frame()
	tt.Frame()
	if err := tt.Click(m.CommonCancel()); err != nil {
		t.Fatalf("点取消失败：%v，texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if quits != 0 || win.Confirms.WatchQuit() {
		t.Fatalf("取消后应留在应用里：quits=%d", quits)
	}
	win.Confirms.SetQuit(true)
	tt.Frame()
	tt.Frame()
	if err := tt.Click(m.QuitConfirmButton()); err != nil {
		t.Fatalf("点仍然退出失败：%v，texts=%q", err, tt.Texts())
	}
	if quits != 1 {
		t.Fatalf("确认后应退出一次，实际 %d", quits)
	}
}
