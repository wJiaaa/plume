// motion_title_reveal_test.go 验证会话标题两段式模糊聚焦动效的字素拆分、逐帧模糊渲染、0fps 停钟、减弱动效瞬切与打断接力。
package anim

import (
	"image"
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestSplitTitleRevealUnits(t *testing.T) {
	if got := splitTitleRevealUnits("排查动画"); !slices.Equal(got, []string{"排", "查", "动", "画"}) {
		t.Fatalf("中文标题应按单字切分，实际=%q", got)
	}
	if got := splitTitleRevealUnits("A👨‍👩‍👧‍👦e\u0301🇨🇳"); !slices.Equal(got, []string{"A", "👨‍👩‍👧‍👦", "e\u0301", "🇨🇳"}) {
		t.Fatalf("ZWJ/组合音标/国旗 Emoji 不应被拆断，实际=%q", got)
	}
	if got := splitTitleRevealUnits("مرحبا بالعالم"); !slices.Equal(got, []string{"مرحبا", " ", "بالعالم"}) {
		t.Fatalf("RTL 连写脚本应按词块切分避免断连字，实际=%q", got)
	}
	long := "一二三四五六七八九十一二三四五六七八九十一二三四五六七八九十一二三四五六七八九十一二三四五六七八九十"
	if got := splitTitleRevealUnits(long); len(got) != titleRevealMaxUnits {
		t.Fatalf("超长标题拆分数应受限于 %d，实际=%d", titleRevealMaxUnits, len(got))
	}
}

func TestTitleRevealTwoPhaseBlurAndZeroIdle(t *testing.T) {
	rawSig := ui.NewSignal("旧标题")
	displaySig := ui.NewSignal("旧标题")
	reducedSig := ui.NewSignal(false)
	darkSig := ui.NewSignal(false)

	tt := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: darkSig.Get(), Accent: s.Hex("#339cff"), Contrast: 0.6, Reduced: false}
		})
		theme.Bind(res)
		ink := theme.ColorOf(res, func(cur theme.Palette) s.Color { return cur.Ink })
		ui.Row().Style(
			s.Width(s.Fill), s.Height(40), s.Padding(0, 16), s.Align(s.Center),
			s.Background(theme.ColorOf(res, func(cur theme.Palette) s.Color { return cur.Shell })),
		).Children(func() {
			TitleRevealText(TitleRevealSpec{
				Key:      "probe-title",
				Text:     displaySig.Get,
				RawTitle: rawSig.Get,
				Reduced:  reducedSig.Get,
				Weight:   theme.WeightRegular,
				Color:    ink,
			})
		})
	}, 360, 48)
	tt.Frame()

	if tt.Animating() {
		t.Fatal("首帧挂载不应启动动画")
	}
	if !tt.HasText("旧标题") {
		t.Fatalf("首帧应显示旧标题，texts=%q", tt.Texts())
	}

	// 1. 触发真实标题变化：进入 200ms 整体模糊退场阶段。
	rawSig.Set("新标题效果")
	displaySig.Set("新标题效果")
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("标题变化后应启动退场动画")
	}

	// 推进到退场中段（100ms）：应产生离屏模糊层且仍在旧标题退场。
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("退场中段（100ms）应保持动画运行")
	}
	if !tt.HasText("旧标题") {
		t.Fatalf("退场中段仍应渲染旧标题淡出，texts=%q", tt.Texts())
	}

	// 2. 跨过 200ms 退场边界进入逐字聚焦入场阶段。
	tt.Advance(120 * time.Millisecond)
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("进入逐字入场阶段后应继续动画")
	}
	if !tt.HasText("新标题效果") {
		t.Fatalf("入场阶段 RichText 应暴露完整新标题文本，texts=%q", tt.Texts())
	}

	// 推进到逐字显影波峰中段（50ms），核验真实像素发生模糊扩散（产生离屏层）。
	layersBefore := tt.Stats().Layers
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	if tt.Stats().Layers == layersBefore {
		t.Fatal("逐字聚焦中段应渲染至少一个瞬态模糊层")
	}
	midImg := cloneRGBA(tt.Image())

	// 3. 推进至完整入场结束，核验收敛至稳态且严格 0fps 停钟。
	for range 20 {
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
	}
	if tt.Animating() {
		t.Fatal("动画结束后应严格 0fps 停钟")
	}
	if !tt.HasText("新标题效果") {
		t.Fatalf("收敛后应保留新标题，texts=%q", tt.Texts())
	}
	endImg := tt.Image()
	if imagesEqual(midImg, endImg) {
		t.Fatal("逐字显影中段帧与清晰终态帧像素不应完全相同")
	}

	// 4. 仅展示占位变更（RawTitle 仍为同一值，如语言切换空标题）：不应触发改名动画。
	rawSig.Set("")
	displaySig.Set("新对话")
	tt.Frame()
	for range 25 {
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
	}
	if tt.Animating() {
		t.Fatal("切到空标题收尾后应 0fps 停钟")
	}
	displaySig.Set("New chat")
	tt.Frame()
	if tt.Animating() {
		t.Fatal("RawTitle 未变仅占位语言变化时不应触发改名动画")
	}
	if !tt.HasText("New chat") {
		t.Fatalf("占位文案应立即更新为 New chat，texts=%q", tt.Texts())
	}

	// 5. 动画中途热切 ReduceMotion：应立即中止并落定最新标题。
	rawSig.Set("再次更新")
	displaySig.Set("再次更新")
	tt.Frame()
	if !tt.Animating() {
		t.Fatal("再次变更真实标题应重新触发动画")
	}
	reducedSig.Set(true)
	tt.Frame()
	if tt.Animating() {
		t.Fatal("开启 ReduceMotion 后应立即停止动画")
	}
	if !tt.HasText("再次更新") {
		t.Fatalf("开启 ReduceMotion 后应立即落定新标题，texts=%q", tt.Texts())
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected Untracked reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("unexpected OwnedWrites: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected StaticEffects: %v", se)
	}
}

func TestTitleRevealMidFlightInterruptConveysLatest(t *testing.T) {
	rawSig := ui.NewSignal("标题甲")
	displaySig := ui.NewSignal("标题甲")

	tt := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: true, Accent: s.Hex("#339cff"), Contrast: 0.6, Reduced: false}
		})
		theme.Bind(res)
		ink := theme.ColorOf(res, func(cur theme.Palette) s.Color { return cur.Ink })
		ui.Row().Style(s.Width(s.Fill), s.Height(40), s.Align(s.Center)).Children(func() {
			TitleRevealText(TitleRevealSpec{
				Key:      "interrupt-title",
				Text:     displaySig.Get,
				RawTitle: rawSig.Get,
				Weight:   theme.WeightRegular,
				Color:    ink,
			})
		})
	}, 320, 48)
	tt.Frame()

	// 第一次改名进入退场中段时立刻第二次改名，再在入场中段第三次改名。
	rawSig.Set("标题乙")
	displaySig.Set("标题乙")
	tt.Frame()
	tt.Advance(80 * time.Millisecond)
	tt.Frame()

	rawSig.Set("标题丙")
	displaySig.Set("标题丙")
	tt.Frame()
	tt.Advance(160 * time.Millisecond)
	tt.Frame()

	rawSig.Set("最终标题丁")
	displaySig.Set("最终标题丁")
	tt.Frame()

	for range 40 {
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
	}
	if tt.Animating() {
		t.Fatal("连续打断后的最终标题动画结束后应 0fps 停钟")
	}
	if !tt.HasText("最终标题丁") {
		t.Fatalf("连续打断后应准确落定最终标题，texts=%q", tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected Untracked reads: %v", u)
	}
}

func cloneRGBA(src *image.RGBA) *image.RGBA {
	cp := image.NewRGBA(src.Bounds())
	copy(cp.Pix, src.Pix)
	return cp
}

func imagesEqual(a, b *image.RGBA) bool {
	if a.Bounds() != b.Bounds() {
		return false
	}
	return slices.Equal(a.Pix, b.Pix)
}
