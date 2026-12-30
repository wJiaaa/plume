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
	var bar *FindBarElement

	tt := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		ui.Box().Style(s.Width(340), s.Padding(12)).Children(func() {
			bar = FindBar(FindBarSpec{
				BarKey:      "test-find-bar",
				InputKey:    "test-find-input",
				PrevKey:     "test-find-prev",
				NextKey:     "test-find-next",
				CloseKey:    "test-find-close",
				Query:       query,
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
	defer tt.Close()
	tt.Frame()
	assertNoReactiveIssues(t, tt)

	if !bar.InputFocused() {
		t.Fatal("AutoFocus 查找条挂载后输入框应持有焦点")
	}
	if start, end := bar.input.TextSelection(); start != 0 || end != 5 {
		t.Fatalf("AutoFocus 查找条挂载后应全选初始查询词 [0,5]，实际 [%d,%d]", start, end)
	}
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

	// 同批更新查询词后调用 bar.Focus()，应在刷新后重新聚焦并全选新查询词。
	query.Set("mygo19")
	bar.Focus()
	tt.Frame()
	if !bar.InputFocused() {
		t.Fatal("bar.Focus() 后查找输入框应持有焦点")
	}
	if start, end := bar.input.TextSelection(); start != 0 || end != 6 {
		t.Fatalf("bar.Focus() 后应全选新查询词 [0,6]，实际 [%d,%d]", start, end)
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

func TestFindBarDockedVariantFocusAndRefocus(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	query := ui.NewSignal("err")
	var bar *FindBarElement
	var other ui.Element

	tt := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		ui.Column().Style(s.Width(360)).Children(func() {
			bar = FindBar(FindBarSpec{
				Variant:     FindBarDocked,
				BarKey:      "dock-find-bar",
				InputKey:    "dock-find-input",
				PrevKey:     "dock-find-prev",
				NextKey:     "dock-find-next",
				CloseKey:    "dock-find-close",
				Query:       query,
				Placeholder: func() string { return "在终端中查找…" },
				PrevLabel:   func() string { return "上一个匹配" },
				NextLabel:   func() string { return "下一个匹配" },
				CloseLabel:  func() string { return "关闭查找" },
				AutoFocus:   true,
				Count:       func() (int, int) { return 2, 4 },
			})
			other = ui.Box().Focusable().Label("other").Style(s.Width(40), s.Height(20))
		})
	}, 400, 120)
	defer tt.Close()
	tt.Frame()

	if !bar.InputFocused() || !tt.HasText("2 / 4") {
		t.Fatalf("嵌入式查找条挂载后应聚焦并显示计数：focused=%v texts=%q", bar.InputFocused(), tt.Texts())
	}
	other.Focus()
	tt.Frame()
	if bar.InputFocused() {
		t.Fatal("焦点切离后 InputFocused 应为 false")
	}

	bar.Focus()
	tt.Frame()
	if !bar.InputFocused() {
		t.Fatal("调用 bar.Focus() 后应重新获焦")
	}
	if start, end := bar.input.TextSelection(); start != 0 || end != 3 {
		t.Fatalf("重聚焦后应全选已有查询词 [0,3]，实际 [%d,%d]", start, end)
	}
	assertNoReactiveIssues(t, tt)
}
