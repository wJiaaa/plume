// dialog_host_test.go 验证生产常驻模态宿主的窗口隔离、挂载和计时器清理。
package overlay

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestDialogHostIsolatesWindowsAndCancelsTimers(t *testing.T) {
	mainOpen := ui.NewSignal(false)
	popoutOpen := ui.NewSignal(false)
	mainPresent := ui.NewSignal(true)
	popoutPresent := ui.NewSignal(true)
	var mainHost, popoutHost *DialogHost
	build := func(open, present *ui.Signal[bool], ref **DialogHost) func() {
		return func() {
			ui.Show(present.Get, func() {
				dialog := BindDialogHost(nil, open.Get, func() bool { return false })
				*ref = dialog
				ui.Show(dialog.Mounted.Get, func() {
					dialog.Build(DialogHostSpec{BackdropKey: "backdrop", HostKey: "host"}, func() {
						card := ui.Box().Key("card").Style(s.Width(100), s.Height(80), s.Background(s.RGB(240, 240, 240)))
						dialog.BindCard(card)
					})
				})
			})
		}
	}
	main := ui.NewTester(build(mainOpen, mainPresent, &mainHost), 300, 200)
	defer main.Close()
	popout := ui.NewTester(build(popoutOpen, popoutPresent, &popoutHost), 300, 200)
	defer popout.Close()
	mainOpen.Set(true)
	main.Frame()
	popout.Frame()
	if !mainHost.Mounted.Peek() || popoutHost.Mounted.Peek() || mainHost.Track == popoutHost.Track {
		t.Fatal("各窗口应使用独立动效轨迹和挂载状态")
	}
	if main.Timers() == 0 || popout.Timers() != 0 {
		t.Fatalf("仅打开窗口注册动效定时器，main=%d popout=%d", main.Timers(), popout.Timers())
	}
	popoutOpen.Set(true)
	popout.Frame()
	mainPresent.Set(false)
	main.Frame()
	if main.Timers() != 0 || !popoutHost.Mounted.Peek() {
		t.Fatalf("关闭一个宿主应清理自身定时器，main=%d popoutMounted=%v", main.Timers(), popoutHost.Mounted.Peek())
	}
	popout.Advance(260 * time.Millisecond)
	popoutOpen.Set(false)
	popout.Advance(220 * time.Millisecond)
	if popoutHost.Mounted.Peek() || popout.Timers() != 0 || popout.FrameRequested() {
		t.Fatalf("退场结束应卸载并停钟，mounted=%v timers=%d frame=%v", popoutHost.Mounted.Peek(), popout.Timers(), popout.FrameRequested())
	}
	for _, tester := range []*ui.Tester{main, popout} {
		if len(tester.Untracked()) != 0 || len(tester.StaticEffects()) != 0 || len(tester.OwnedWrites()) != 0 {
			t.Fatalf("模态宿主信号异常，untracked=%v static=%v writes=%v", tester.Untracked(), tester.StaticEffects(), tester.OwnedWrites())
		}
	}
}
