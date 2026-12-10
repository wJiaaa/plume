// reveal_prefix_guard_test.go 验证 markdown.StreamFrom 不可逆已展示前缀保护，杜绝重挂或收尾阶段整段从 At=0 归零白闪。
package markdown

import (
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func countNonWhitePixels(t *testing.T, tt *ui.Tester) int {
	t.Helper()
	img := tt.Image()
	b := img.Bounds()
	n := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			off := img.PixOffset(x, y)
			if img.Pix[off] < 240 || img.Pix[off+1] < 240 || img.Pix[off+2] < 240 {
				n++
			}
		}
	}
	return n
}

func TestStreamFromPreservesVisiblePrefixWithoutZeroFlash(t *testing.T) {
	opts := &Options{
		Theme: func() *Theme {
			return &Theme{
				FontSize: 15,
				Text:     style.RGB(20, 20, 20),
			}
		},
		Reveal: &Reveal{
			Unit:         ByCharacter,
			Fade:         400 * time.Millisecond,
			Phrase:       32 * time.Millisecond,
			Rush:         120 * time.Millisecond,
			Direct:       true,
			CompleteTail: true,
		},
	}
	prefix := "这是一段已经在屏幕上稳定显示很久的正文内容，重挂或收尾时绝不允许退回零透明度整段白闪。"
	full := prefix + "尾句。"
	src := ui.NewSignal(full)
	done := ui.NewSignal(false)

	var md *ViewElement
	tt := ui.NewTester(func() {
		ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.RGB(255, 255, 255)), style.Padding(12)).Children(func() {
			md = StreamFrom(src, done, len(prefix), opts)
		})
	}, 520, 140)
	tt.Frame()

	// 刚挂载首帧（0ms）：已稳定展示的前缀必须保持 100% 不透明（非白像素远大于 0），绝不归零白闪。
	inkFrame0 := countNonWhitePixels(t, tt)
	if inkFrame0 < 200 {
		t.Fatalf("StreamFrom 首帧已展示前缀出现白闪归零：inkFrame0=%d", inkFrame0)
	}
	if md.st.fade != nil {
		if a := md.st.fade(0); a < 0.99 {
			t.Fatalf("前缀首字节不应重淡，实际 alpha=%v", a)
		}
		if a := md.st.fade(len(prefix) - 1); a < 0.99 {
			t.Fatalf("前缀末字节不应重淡，实际 alpha=%v", a)
		}
		// 新增尾句仍按淡入起点平滑浮现。
		if a := md.st.fade(len(prefix)); a > 0.2 {
			t.Fatalf("新增尾句应从低透明度平滑淡入，实际 alpha=%v", a)
		}
	}

	// 推进流式结束并完成淡入。
	done.Set(true)
	tt.Frame()
	if inkDone := countNonWhitePixels(t, tt); inkDone < inkFrame0 {
		t.Fatalf("切到 done 首帧墨水像素不应回落白闪：before=%d after=%d", inkFrame0, inkDone)
	}
	tt.Advance(200 * time.Millisecond)
	if !md.Revealed().Peek() {
		t.Fatal("Rush 收尾推进 200ms 后应完全 Revealed")
	}
	assertCleanTester(t, tt)
}

func TestMarkVisibleNeverRegressesShownPrefix(t *testing.T) {
	var rs revealState
	r := &Reveal{Direct: true, CompleteTail: true, Fade: 400 * time.Millisecond}
	now := time.Unix(1000, 0)
	rs.SeedShown("已经展示的正文内容", len("已经展示的正文"))
	rs.MarkVisible(now, len("已经展示"), true, r)
	if len(rs.Marks) != 0 {
		t.Fatalf("visibleEnd 临时小于已展示前缀时不应打淡入标记，got=%+v", rs.Marks)
	}
	// 后续恢复到原长度时也不应把原前缀重新打标记。
	rs.MarkVisible(now.Add(16*time.Millisecond), len("已经展示的正文"), true, r)
	if len(rs.Marks) != 0 {
		t.Fatalf("恢复至原已展示前缀时不应重打淡入标记，got=%+v", rs.Marks)
	}
	// 仅真正超出高水位的新字节才打淡入标记。
	rs.MarkVisible(now.Add(32*time.Millisecond), len("已经展示的正文内容"), true, r)
	if len(rs.Marks) != 1 || rs.Marks[0].At != len("已经展示的正文") {
		t.Fatalf("仅新增尾段应打标记于原高水位，got=%+v wantAt=%d", rs.Marks, len("已经展示的正文"))
	}
}
