package feedback

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestFeedbackComponentsRender(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.Compute(dark, ui.Hex("#339cff"), 0.5)
		tester := ui.NewTester(func(c *ui.Context) {
			c.Root().Background(p.Shell)
			ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
				StatusDot(c, 8, p.Ok, false)
				StatusDot(c, 8, p.Warning, true)
				Banner(c, p, BannerSpec{
					Key:    "banner-warn",
					Tone:   BannerWarning,
					Title:  "网络已断开",
					Detail: "请检查本地网关服务状态",
				})
				EmptyState(c, p, EmptySpec{
					Key:      "empty-list",
					Title:    "暂无会话",
					Subtitle: "点击左上角新建会话开始对话",
				})
			})
		}, 480, 360)
		tester.SetDark(dark)
		tester.Frame()

		for _, want := range []string{"网络已断开", "请检查本地网关服务状态", "暂无会话", "点击左上角新建会话开始对话"} {
			if !tester.HasText(want) {
				t.Fatalf("dark=%v 反馈组件缺少文本 %q", dark, want)
			}
		}
	}
}
