// ime_lifecycle_test.go 验证富文本输入框在 IME 组合态中收起子树、关窗、同状态重开及迟到清理回调不破坏新一代状态。
package richinput

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestRichInputFocusLossClearsIMEPreedit(t *testing.T) {
	var st State
	var events []string
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(theme.Compute(false, theme.AccentBlue, 0.5)))
		ui.Column().Children(func() {
			View(&st, ui.NewSignal(""), theme.Reader(), Options{
				AutoFocus:       true,
				OnComposeChange: func(text string) { events = append(events, text) },
			})
			ui.Button("其他控件")
		})
	}, 360, 140)
	defer tt.Close()
	tt.Compose("ni", 2)
	tt.Frame()
	if !st.Composing() || st.PreeditText() != "ni" {
		t.Fatal("输入框未进入预编辑态")
	}
	if err := tt.Focus("其他控件"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if st.Composing() || st.PreeditText() != "" || len(events) != 2 || events[1] != "" {
		t.Fatalf("失焦应只清空一次预编辑文本，收到 %q", events)
	}
	assertCleanReactive(t, tt)
}

func TestRichInputIMECollapseCloseReopenAndLateDetachSafety(t *testing.T) {
	pal := theme.Compute(false, s.Hex("#339cff"), 0.5)
	palSig := ui.NewSignal(pal)

	// 场景 1：IME 组合态中收起子树，不 panic 且下一帧自动退出残留组合态。
	t.Run("collapse_subtree_during_ime_clears_safely", func(t *testing.T) {
		st := &State{}
		val := ui.NewSignal("")
		show := ui.NewSignal(true)
		var events []string

		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(pal))
			ui.Show(show.Get, func() {
				View(st, val, palSig, Options{
					Key:             "t3-ime-collapse",
					OnComposeChange: func(p string) { events = append(events, p) },
				})
			})
		}, 360, 140)
		defer tt.Close()
		tt.Frame()

		st.setIMEPreedit("nihao")
		tt.Frame()
		if !st.Composing() || st.PreeditText() != "nihao" {
			t.Fatalf("预期进入组合态 nihao，got composing=%v preedit=%q", st.Composing(), st.PreeditText())
		}

		show.Set(false)
		tt.Frame()
		tt.Frame() // 冲刷 detachView 排队的异步清理
		if st.Composing() || st.PreeditText() != "" {
			t.Fatalf("收起子树后组合态应已安全清空，got composing=%v preedit=%q", st.Composing(), st.PreeditText())
		}
		if st.Editor().Valid() {
			t.Fatal("收起子树后 Editor 句柄应已解绑")
		}
	})

	// 场景 2：IME 组合态直接关窗（旧窗 Post 不再执行）后，同 *State 在新窗口重开应自动清掉旧脏组合态，且不影响新输入。
	t.Run("close_window_during_ime_then_reopen_same_state", func(t *testing.T) {
		st := &State{}
		val := ui.NewSignal("hello")

		tt1 := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(pal))
			View(st, val, palSig, Options{Key: "t3-ime-win1"})
		}, 360, 140)
		tt1.Frame()

		st.setIMEPreedit("zhongwen")
		tt1.Frame()
		if !st.Composing() {
			t.Fatal("窗口 1 应处于组合态")
		}
		// 直接关闭窗口 1：绝不可 panic。
		tt1.Close()

		// 同一 *State 在新窗口重开。
		var gen2Events []string
		tt2 := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(pal))
			View(st, val, palSig, Options{
				Key:             "t3-ime-win2",
				OnComposeChange: func(p string) { gen2Events = append(gen2Events, p) },
			})
		}, 360, 140)
		defer tt2.Close()
		tt2.Frame()
		tt2.Frame()

		if st.Composing() || st.PreeditText() != "" {
			t.Fatalf("关窗重开同状态后残留脏 IME 组合态应已清零，got composing=%v preedit=%q", st.Composing(), st.PreeditText())
		}
		if !st.Editor().Valid() {
			t.Fatal("新窗口重开后 Editor 应有效挂载")
		}

		// 新窗口正常开启新一轮 IME 组合并被 gen2 回调感知。
		st.setIMEPreedit("xin")
		tt2.Frame()
		if !st.Composing() || st.PreeditText() != "xin" {
			t.Fatalf("新窗口组合态异常，got composing=%v preedit=%q", st.Composing(), st.PreeditText())
		}
		if len(gen2Events) == 0 || gen2Events[len(gen2Events)-1] != "xin" {
			t.Fatalf("新窗口 OnComposeChange 未收到最新组合态: %v", gen2Events)
		}
	})

	// 场景 3：同 *State 交错重开，旧视图的迟到 detachView 与旧窗口排队的 Post 绝不得清掉新一代编辑器、回调或 IME 组合态。
	t.Run("late_detach_and_post_never_clobber_new_generation", func(t *testing.T) {
		st := &State{}
		val := ui.NewSignal("")
		showOld := ui.NewSignal(true)
		showNew := ui.NewSignal(false)

		var gen2Events []string
		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(pal))
			ui.Show(showOld.Get, func() {
				View(st, val, palSig, Options{Key: "t3-ime-old"})
			})
			ui.Show(showNew.Get, func() {
				View(st, val, palSig, Options{
					Key:             "t3-ime-new",
					OnComposeChange: func(p string) { gen2Events = append(gen2Events, p) },
				})
			})
		}, 360, 200)
		defer tt.Close()
		tt.Frame()

		// 1) 旧视图进入组合态，然后在同一事务内先挂载新视图再卸载旧视图（模拟旧 OnCleanup 迟到于新挂载之后）。
		st.setIMEPreedit("jiu")
		tt.Frame()
		showNew.Set(true)
		tt.Frame() // 新视图已接管 st

		st.setIMEPreedit("xindai") // 新一代开始组合输入
		tt.Frame()

		// 旧视图迟到卸载！
		showOld.Set(false)
		tt.Frame()
		tt.Frame() // 冲刷可能排队的迟到 Post 回调

		if !st.Editor().Valid() {
			t.Fatal("旧视图迟到卸载清掉了新一代 st.Editor()")
		}
		if !st.Composing() || st.PreeditText() != "xindai" {
			t.Fatalf("旧视图迟到卸载破坏了新一代 IME 组合态: composing=%v preedit=%q", st.Composing(), st.PreeditText())
		}
		// 验证新一代 onComposeChange 未被旧视图清空。
		st.setIMEPreedit("xindai2")
		tt.Frame()
		if len(gen2Events) == 0 || gen2Events[len(gen2Events)-1] != "xindai2" {
			t.Fatalf("旧视图迟到卸载清掉了新一代 onComposeChange: events=%v", gen2Events)
		}

		// 2) 再验证：先卸载旧视图（排队 c.Post），在同一帧 Post 执行前立即重开新视图并输入，迟到的旧 Post 不得清掉新一代输入。
		showNew.Set(false)
		showOld.Set(true)
		tt.Frame()
		st.setIMEPreedit("old-pending")
		tt.Frame()
		showOld.Set(false) // 触发旧 detachView，向 c.Post 排队清理
		showNew.Set(true)  // 同批立刻重开新视图
		tt.Frame()
		st.setIMEPreedit("fresh-gen")
		tt.Frame() // 若旧 Post 未检查代次会在此冲掉 fresh-gen
		if !st.Composing() || st.PreeditText() != "fresh-gen" {
			t.Fatalf("旧 detachView 迟到 Post 清掉了新一代组合态: composing=%v preedit=%q", st.Composing(), st.PreeditText())
		}
	})
}
