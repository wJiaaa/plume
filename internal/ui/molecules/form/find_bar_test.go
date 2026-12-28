package form

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestFindBarRenderAndKeyboardNavigation(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	query := ui.NewSignal("plume")
	curSig := ui.NewSignal(1)
	totalSig := ui.NewSignal(3)
	prevCount, nextCount, closeCount := 0, 0, 0
	var inputEl ui.Element

	tt := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		ui.Box().Style(s.Width(340), s.Padding(12)).Children(func() {
			FindBar(FindBarSpec{
				BarKey:      "test-find-bar",
				InputKey:    "test-find-input",
				PrevKey:     "test-find-prev",
				NextKey:     "test-find-next",
				CloseKey:    "test-find-close",
				Query:       query,
				Ref:         &inputEl,
				Placeholder: func() string { return "在当前会话中查找…" },
				PrevLabel:   func() string { return "上一个匹配" },
				NextLabel:   func() string { return "下一个匹配" },
				CloseLabel:  func() string { return "关闭查找" },
				AutoFocus:   true,
				Count: func() (int, int) {
					return curSig.Get(), totalSig.Get()
				},
				OnPrev:  func() { prevCount++ },
				OnNext:  func() { nextCount++ },
				OnClose: func() { closeCount++ },
			})
		})
	}, 420, 120)
	tt.Frame()
	assertNoReactiveIssues(t, tt)

	if !tt.HasText("1 / 3") {
		t.Fatalf("查找条应展示当前计数 1 / 3，texts=%q", tt.Texts())
	}

	tt.Key(0, ui.KeyEnter)
	tt.Key(ui.Shift, ui.KeyEnter)
	tt.Key(ui.Cmd, ui.KeyG)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyG)
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	if nextCount != 2 || prevCount != 2 || closeCount != 1 {
		t.Fatalf("键盘导航回调计数异常：next=%d prev=%d close=%d", nextCount, prevCount, closeCount)
	}

	// 零命中时应显示 0 / 0 且按钮保持渲染无报错。
	curSig.Set(0)
	totalSig.Set(0)
	tt.Frame()
	if !tt.HasText("0 / 0") {
		t.Fatalf("零命中时应展示 0 / 0，texts=%q", tt.Texts())
	}
	assertNoReactiveIssues(t, tt)
}
