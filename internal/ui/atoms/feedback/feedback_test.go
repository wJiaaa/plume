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
				Banner(BannerSpec{
					Key:    "banner-warn",
					Tone:   BannerWarning,
					Title:  func() string { return "网络已断开" },
					Detail: func() string { return "请检查本地网关服务状态" },
				})
				EmptyState(EmptySpec{
					Key:      "empty-list",
					Title:    func() string { return "暂无会话" },
					Subtitle: func() string { return "点击左上角新建会话开始对话" },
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

func TestFeedbackReactiveTextFuncsUpdateInPlace(t *testing.T) {
	lang := ui.NewSignal("zh")
	runs := 0
	tester := ui.NewTester(func() {
		runs++
		ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(8)).Children(func() {
			Banner(BannerSpec{
				Key:  "banner-dyn",
				Tone: BannerInfo,
				Title: func() string {
					if lang.Get() == "en" {
						return "Disconnected"
					}
					return "网络已断开"
				},
			})
			EmptyState(EmptySpec{
				Key: "empty-dyn",
				Title: func() string {
					if lang.Get() == "en" {
						return "No step"
					}
					return "未选步骤"
				},
				Subtitle: func() string {
					if lang.Get() == "en" {
						return "Loading..."
					}
					return "加载中..."
				},
			})
		})
	}, 420, 260)
	tester.Frame()
	if !tester.HasText("网络已断开") || !tester.HasText("未选步骤") || !tester.HasText("加载中...") {
		t.Fatalf("初始中文文案缺失：%q", tester.Texts())
	}
	before := runs
	lang.Set("en")
	tester.Frame()
	if runs != before {
		t.Fatalf("响应式文案切换不应重建视图：%d -> %d", before, runs)
	}
	for _, want := range []string{"Disconnected", "No step", "Loading..."} {
		if !tester.HasText(want) {
			t.Fatalf("切换后缺少原地更新文案 %q，实际=%q", want, tester.Texts())
		}
	}
	assertCleanReactive(t, tester)
}

func TestFeedbackSpecsBoundaries(t *testing.T) {
	pal := theme.Compute(false, s.Hex("#339cff"), 0.5)
	emptyTitle := ui.NewSignal("暂无会话")
	emptySub := ui.NewSignal("点击新建开始对话")
	bannerTitle := ui.NewSignal("网络受限")
	bannerDetail := ui.NewSignal("当前仅本地缓存可用")

	tt := ui.NewTester(func() {
		theme.With(pal, func() {
			ui.Column().Style(s.Width(360), s.Gap(8)).Children(func() {
				EmptyState(EmptySpec{
					Key:      "empty-spec-dyn",
					Title:    emptyTitle.Get,
					Subtitle: emptySub.Get,
				})
				EmptyState(EmptySpec{Key: "empty-spec-nil"})
				Banner(BannerSpec{
					Key:    "banner-spec-dyn",
					Tone:   BannerWarning,
					Title:  bannerTitle.Get,
					Detail: bannerDetail.Get,
				})
				Banner(BannerSpec{Key: "banner-spec-nil", Tone: BannerInfo})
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
	assertCleanReactive(t, tt)
}
