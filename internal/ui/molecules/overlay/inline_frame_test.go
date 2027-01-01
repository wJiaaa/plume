// inline_frame_test.go 校验嵌入式容器：按钮只在悬停或键盘聚焦时出现、不顶动内容、任何底色下都看得清。
package overlay

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func inlineFrameTester(t *testing.T, spec InlineFrameSpec) *ui.Tester {
	t.Helper()
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.6)
	spec.Key, spec.MoreLabel = "block", func() string { return "更多" }
	spec.Body = func() { ui.Text("正文内容").Style(s.Height(120)) }
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(20), s.Background(pal.Shell)).Children(func() {
			ui.Text("上一段")
			InlineFrame(spec)
		})
	}, 600, 420)
	t.Cleanup(tt.Close)
	tt.Frame()
	return tt
}

func TestInlineFrameToolbarFollowsHover(t *testing.T) {
	ran := 0
	tt := inlineFrameTester(t, InlineFrameSpec{
		Actions: []InlineAction{{Key: "copy", Icon: icons.Copy, Label: func() string { return "复制图片" },
			DoneLabel: func() string { return "已复制" }, Run: func(done func(bool)) { ran++; done(true) }}},
	})
	body, ok := tt.Find("正文内容")
	if !ok {
		t.Fatal("未找到内容")
	}
	rest := tt.Image()
	btn, ok := tt.Find("复制图片")
	if !ok || btn.X < 500 || btn.Y+btn.H > body.Y {
		t.Fatalf("按钮应在内容上方的右端且不压住内容：btn=%+v body=%+v", btn, body)
	}
	differs := func(a, b string) bool { return a != b }
	corner := func() string {
		img := tt.Image()
		out := ""
		for y := int(btn.Y); y < int(btn.Y+btn.H); y += 3 {
			for x := int(btn.X); x < int(btn.X+btn.W); x += 3 {
				px := img.RGBAAt(x, y)
				out += string([]byte{px.R, px.G, px.B})
			}
		}
		return out
	}
	idle := corner()

	tt.MoveTo(ui.Point{X: body.X + 10, Y: body.Y + 10})
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if !differs(idle, corner()) {
		t.Fatal("指针移到内容上后应出现按钮")
	}
	if moved, _ := tt.Find("正文内容"); moved != body {
		t.Fatalf("按钮出现时内容不应移动：%+v -> %+v", body, moved)
	}

	tt.MoveTo(ui.Point{X: 5, Y: 400})
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if !differs(idle, corner()) {
		t.Fatal("刚离开时应稍等再收起，方便把指针移到按钮上")
	}
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	if string(rest.Pix) != string(tt.Image().Pix) {
		t.Fatal("离开后应完全恢复成没有按钮的样子")
	}

	if err := tt.Click("复制图片"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.Find("已复制"); ran != 1 || !ok {
		t.Fatalf("点击后应执行一次并给出完成反馈：ran=%d", ran)
	}
	tt.Advance(2 * time.Second)
	tt.Frame()
	if _, ok := tt.Find("复制图片"); !ok {
		t.Fatal("完成反馈应在片刻后恢复")
	}
}

func TestInlineFrameHidesToolbarUntilReady(t *testing.T) {
	ready := ui.NewSignal(false)
	tt := inlineFrameTester(t, InlineFrameSpec{
		Ready: ready.Get,
		More: []InlineMenuItem{
			{Key: "text", Title: func() string { return "复制文字" }, Run: func() {}},
			{Key: "reset", Title: func() string { return "重新开始" }, Shown: func() bool { return false }, Run: func() {}},
		},
	})
	if _, ok := tt.Find("更多"); ok {
		t.Fatal("内容写完前不应出现按钮")
	}
	before, _ := tt.Find("正文内容")
	ready.Set(true)
	tt.Frame()
	if after, _ := tt.Find("正文内容"); after != before {
		t.Fatalf("写完时内容不应跳动：%+v -> %+v", before, after)
	}
	if err := tt.Click("更多"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("复制文字") || tt.HasText("重新开始") {
		t.Fatalf("菜单只应列出当前可用的操作：%q", tt.Texts())
	}
}

func TestInlineToolbarStaysReadableOnAnySurface(t *testing.T) {
	surfaces := []s.Color{
		s.RGB(255, 255, 255), s.RGB(246, 241, 228), s.RGB(150, 150, 150), s.RGB(70, 98, 160), s.RGB(24, 24, 24), s.RGB(0, 0, 0),
	}
	for _, dark := range []bool{false, true} {
		for _, surface := range surfaces {
			cur := theme.Compute(dark, s.RGB(51, 156, 255), 0.6)
			cur.Shell, cur.Card = surface, surface.Alpha(0.4)
			cur.Ink, cur.Line = surface, surface
			bg, ink, edge := InlineToolbarColors(cur)
			if bg.A != 255 {
				t.Errorf("dark=%v 底色 %+v：工具条底色必须不透明", dark, surface)
			}
			if r := theme.ContrastRatio(ink, bg); r < 4.4 {
				t.Errorf("dark=%v 底色 %+v：图标对比度只有 %.2f", dark, surface, r)
			}
			if r := theme.ContrastRatio(edge, surface); r < 1.55 {
				t.Errorf("dark=%v 底色 %+v：描边对比度只有 %.2f", dark, surface, r)
			}
		}
	}
}

func TestInlineFrameActionSecondClickResetsTimerAndCleanupStopsTimers(t *testing.T) {
	mounted := ui.NewSignal(true)
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.6)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Show(mounted, func() {
			InlineFrame(InlineFrameSpec{
				Key:       "clean-block",
				MoreLabel: func() string { return "更多" },
				Actions: []InlineAction{{
					Key:       "copy",
					Icon:      icons.Copy,
					Label:     func() string { return "复制" },
					DoneLabel: func() string { return "已复制" },
					Run:       func(done func(bool)) { done(true) },
				}},
				Body: func() { ui.Text("内容").Style(s.Height(80)) },
			})
		})
	}, 400, 240)
	defer tt.Close()
	tt.Frame()

	body, ok := tt.Find("内容")
	if !ok {
		t.Fatal("未找到内容")
	}
	tt.MoveTo(ui.Point{X: body.X + 8, Y: body.Y + 8})
	tt.Frame()
	if err := tt.Click("复制"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(1000 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("已复制"); err != nil {
		t.Fatal(err)
	}
	// 第二次点击后仅过 600ms（第一次点击已过 1600ms），旧定时器必须已被取消，仍应保持「已复制」。
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("已复制"); !ok {
		t.Fatal("二次点击应取消前次定时器，避免提前清零完成反馈")
	}
	// 离开触发收起延迟定时器后立即卸载，所有定时器须被 OnCleanup 回收。
	tt.MoveTo(ui.Point{X: 1, Y: 1})
	tt.Frame()
	mounted.Set(false)
	tt.Frame()
	if n := tt.Timers(); n != 0 {
		t.Fatalf("InlineFrame 卸载后应清理全部定时器，实际 Timers=%d", n)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("Untracked=%v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("StaticEffects=%v", se)
	}
}
