// t3_fields_boundary_test.go 覆盖 feedback 包全部 2 个单入口结构体（EmptySpec、BannerSpec）的静态、热更新、nil 与空串边界。
package feedback

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestT3FeedbackSpecsBoundaries(t *testing.T) {
	pal := theme.Compute(false, s.Hex("#339cff"), 0.5)
	emptyTitle := ui.NewSignal("暂无会话")
	emptySub := ui.NewSignal("点击新建开始对话")
	bannerTitle := ui.NewSignal("网络受限")
	bannerDetail := ui.NewSignal("当前仅本地缓存可用")

	tt := ui.NewTester(func() {
		theme.With(pal, func() {
			ui.Column().Style(s.Width(360), s.Gap(8)).Children(func() {
				EmptyState(EmptySpec{
					Key:      "t3-empty-dyn",
					Title:    emptyTitle.Get,
					Subtitle: emptySub.Get,
				})
				EmptyState(EmptySpec{Key: "t3-empty-nil"})
				Banner(BannerSpec{
					Key:    "t3-banner-dyn",
					Tone:   BannerWarning,
					Title:  bannerTitle.Get,
					Detail: bannerDetail.Get,
				})
				Banner(BannerSpec{Key: "t3-banner-nil", Tone: BannerInfo})
			})
		})
	}, 400, 320)
	defer tt.Close()
	tt.Frame()

	for _, want := range []string{"暂无会话", "点击新建开始对话", "网络受限", "当前仅本地缓存可用"} {
		if !tt.HasText(want) {
			t.Fatalf("初始文案缺失 %q: %v", want, tt.Texts())
		}
	}

	emptyTitle.Set("No sessions")
	emptySub.Set("")
	bannerTitle.Set("Offline")
	bannerDetail.Set("")
	tt.Frame()
	if !tt.HasText("No sessions") || !tt.HasText("Offline") {
		t.Fatalf("热更新后标题未刷新: %v", tt.Texts())
	}
	if tt.HasText("点击新建开始对话") || tt.HasText("当前仅本地缓存可用") {
		t.Fatalf("置空副标题/详情后旧文案不应残留: %v", tt.Texts())
	}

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
