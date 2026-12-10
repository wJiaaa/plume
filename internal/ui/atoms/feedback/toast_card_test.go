package feedback

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func TestToastCardRendersCountAndActions(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.Compute(dark, theme.AccentBlue, 0.5)
		acted := false
		iconActed := false
		dismissed := false
		hovered := false
		var cardEl ui.Element
		tester := ui.NewTester(func() {
			c := ui.Current()
			c.Root().Style(s.Background(p.Shell))
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16)).Children(func() {
				cardEl = ToastCard(ToastCardSpec{
					Key:        "toast-1",
					Tone:       BannerDanger,
					Icon:       icons.CircleAlert,
					CloseIcon:  icons.Close,
					CloseLabel: func() string { return "关闭提示" },
					Title:      "请求失败",
					Detail:     "连接网关超时",
					Count:      3,
					OnHover:    func(in bool) { hovered = in },
					OnDismiss:  func() { dismissed = true },
					Actions: []ToastActionSpec{
						{
							Key:     "toast-act",
							Label:   "排查",
							Accent:  true,
							OnClick: func() { acted = true },
						},
						{
							Key:     "toast-ico-act",
							Label:   "重试",
							Icon:    icons.RefreshCw,
							Accent:  true,
							OnClick: func() { iconActed = true },
						},
					},
				})
			})
		}, 480, 180)
		tester.SetDark(dark)
		tester.Frame()

		for _, want := range []string{"请求失败", "连接网关超时", "×3", "排查"} {
			if !tester.HasText(want) {
				t.Fatalf("dark=%v ToastCard 缺少文本 %q", dark, want)
			}
		}
		b := cardEl.Bounds()
		tester.MoveTo(ui.Point{X: b.X + 8, Y: b.Y + b.H/2})
		if !hovered {
			t.Fatalf("dark=%v ToastCard OnHover 未触发", dark)
		}
		if err := tester.Click("排查"); err != nil {
			t.Fatalf("dark=%v 无法点击 ToastCard 文本动作按钮：%v", dark, err)
		}
		if err := tester.Click("重试"); err != nil {
			t.Fatalf("dark=%v 无法点击 ToastCard 图标动作按钮：%v", dark, err)
		}
		if err := tester.Click("关闭提示"); err != nil {
			t.Fatalf("dark=%v 无法点击 ToastCard 关闭按钮：%v", dark, err)
		}
		tester.Frame()
		if !acted || !iconActed || !dismissed {
			t.Fatalf("dark=%v ToastCard 回调异常：acted=%v iconActed=%v dismissed=%v", dark, acted, iconActed, dismissed)
		}
		assertCleanReactive(t, tester)
	}
}

func TestToastCardCloseLabelReactiveUpdate(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	closeLbl := ui.NewSignal("关闭提示")
	dismissed := false
	tester := ui.NewTester(func() {
		theme.With(p, func() {
			ToastCard(ToastCardSpec{
				Key:        "toast-live-close",
				Tone:       BannerInfo,
				CloseIcon:  icons.Close,
				CloseLabel: closeLbl.Get,
				Title:      "Saved",
				OnDismiss:  func() { dismissed = true },
			})
		})
	}, 360, 100)
	defer tester.Close()
	tester.Frame()

	if _, ok := tester.Find("关闭提示"); !ok {
		t.Fatal("初始关闭按钮标签应为「关闭提示」")
	}
	closeLbl.Set("Dismiss")
	tester.Frame()
	if err := tester.Click("Dismiss"); err != nil {
		t.Fatalf("热更新后应能按新标签点击关闭按钮：%v", err)
	}
	if !dismissed {
		t.Fatal("点击更新后的关闭按钮应触发 OnDismiss")
	}
	assertCleanReactive(t, tester)
}
