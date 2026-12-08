package feedback

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func assertCleanReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("存在未追踪信号读取：%v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("存在静态无效 Effect/Watch：%v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("存在视图/绑定内非法信号写：%v", ow)
	}
}

func TestFeedbackComponentsRender(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.Compute(dark, s.Hex("#339cff"), 0.5)
		tester := ui.NewTester(func() {
			c := ui.Current()
			c.Root().Style(s.Background(p.Shell))
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Gap(12)).Children(func() {
				StatusDot(8, p.Ok, false)
				StatusDot(8, p.Warning, true)
				Banner(p, BannerSpec{
					Key:    "banner-warn",
					Tone:   BannerWarning,
					Title:  "网络已断开",
					Detail: "请检查本地网关服务状态",
				})
				EmptyState(p, EmptySpec{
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
		assertCleanReactive(t, tester)
	}
}
