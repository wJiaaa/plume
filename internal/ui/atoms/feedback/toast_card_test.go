package feedback

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestToastCardRendersCountAndActions(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.Compute(dark, theme.AccentBlue, 0.5)
		acted := false
		tester := ui.NewTester(func(c *ui.Context) {
			c.Root().Background(p.Shell)
			ui.Box(c).Fill().Padding(16).Children(func() {
				ToastCard(c, p, ToastCardSpec{
					Key:    "toast-1",
					Tone:   BannerDanger,
					Title:  "请求失败",
					Detail: "连接网关超时",
					Count:  3,
					Actions: []ToastActionSpec{
						{
							Key:     "toast-act",
							Label:   "排查",
							Accent:  true,
							OnClick: func() { acted = true },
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
		if err := tester.Click("排查"); err != nil {
			t.Fatalf("dark=%v 无法点击 ToastCard 动作按钮：%v", dark, err)
		}
		tester.Frame()
		if !acted {
			t.Fatalf("dark=%v ToastCard 动作回调未触发", dark)
		}
	}
}
