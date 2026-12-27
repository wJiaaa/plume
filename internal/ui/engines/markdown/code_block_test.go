// code_block_test.go 覆盖 Markdown 代码块横向溢出渐隐、流式渐显与超长文本高亮上限降级。
package markdown

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestCodeBlockHorizontalOverflowFadeAndRightPadding(t *testing.T) {
	longLine := "const veryLongIdentifierNameForHorizontalScrollOverflowCheck = computeDeterministicPipelineBudget(alpha, beta, gamma, delta, epsilon, zeta)"
	src := "```go\n" + longLine + "\n```\n"

	for _, dark := range []bool{false, true} {
		makeTheme := func() *Theme {
			th := DefaultTheme(ui.Current().Theme())
			if dark {
				th.CodeBlockBackground = style.RGB(28, 30, 35)
				th.CodeBlockBorder = style.RGB(52, 56, 66)
				th.Text = style.RGB(235, 238, 244)
			} else {
				th.CodeBlockBackground = style.RGB(246, 247, 249)
				th.CodeBlockBorder = style.RGB(224, 227, 232)
				th.Text = style.RGB(24, 26, 30)
			}
			return th
		}

		// 1. 非折行窄视口（360px）：长代码行触发横向滚动，右缘不硬截断且支持平滑横滑，全流程零响应式污染。
		tt := ui.NewTester(func() {
			ui.Box().Style(style.Width(style.Fill), style.Padding(12)).Children(func() {
				View(src, &Options{Theme: makeTheme, WrapCode: false})
			})
		}, 360, 220)
		tt.Frame()
		tt.Frame()

		if !tt.HasText(longLine) {
			t.Fatalf("[dark=%v] 代码块应完整挂载长代码文本，texts=%q", dark, tt.Texts())
		}
		codeGrp, ok := tt.AccessByRole(ui.RoleGroup, "Code, go")
		if !ok {
			t.Fatalf("[dark=%v] 未找到代码块容器节点", dark)
		}
		if codeGrp.Bounds.W > 360 {
			t.Fatalf("[dark=%v] 代码块外框宽度不得撑破父视口（360px），实际=%+v", dark, codeGrp.Bounds)
		}
		// 模拟鼠标横向滚轮滚动，确认不崩溃且右侧边缘渐隐响应流畅、零脏读/脏写。
		tt.Wheel(ui.Point{X: codeGrp.Bounds.X + 80, Y: codeGrp.Bounds.Y + 48}, -240, 0, false, 0)
		tt.Frame()
		tt.Wheel(ui.Point{X: codeGrp.Bounds.X + 80, Y: codeGrp.Bounds.Y + 48}, 240, 0, false, 0)
		tt.Frame()
		assertCleanTester(t, tt)

		// 2. 开启 WrapCode=true 时正常折行，同样零响应式污染。
		ttWrap := ui.NewTester(func() {
			ui.Box().Style(style.Width(style.Fill), style.Padding(12)).Children(func() {
				View(src, &Options{Theme: makeTheme, WrapCode: true})
			})
		}, 360, 260)
		ttWrap.Frame()
		if !strings.Contains(strings.Join(ttWrap.Texts(), "\n"), "veryLongIdentifierNameForHorizontalScrollOverflowCheck") {
			t.Fatalf("[dark=%v] WrapCode=true 应正常展示折行代码，texts=%q", dark, ttWrap.Texts())
		}
		assertCleanTester(t, ttWrap)
	}
}

func TestCodeBlockStreamingFadeIn(t *testing.T) {
	const fade = 300 * time.Millisecond
	part1 := "```go\npackage main\nfunc a() {}\n"
	part2 := part1 + "func b() { return }\n```"

	text := ui.NewSignal(part1)
	done := ui.NewSignal(false)
	o := &Options{Reveal: &Reveal{
		Unit:    ByCharacter,
		CatchUp: time.Millisecond,
		Fade:    fade,
	}}
	var v *ViewElement
	tt := ui.NewTester(func() { v = Stream(text, done, o) }, 600, 400)

	for range 30 {
		tt.Advance(20 * time.Millisecond)
	}
	cs := firstCodeState(v.st)
	if cs == nil || len(cs.chunks) == 0 {
		t.Fatal("missing codeState for code block")
	}
	if cs.chunks[0].fading || !cs.chunks[0].ok {
		t.Fatalf("settled code chunk should be cached: fading=%v ok=%v", cs.chunks[0].fading, cs.chunks[0].ok)
	}

	text.Set(part2)
	done.Set(true)
	tt.Frame()
	tt.Advance(20 * time.Millisecond)

	ch := cs.chunks[0]
	if !ch.fading || ch.ok {
		t.Fatalf("streaming new code line should mark chunk fading: fading=%v ok=%v", ch.fading, ch.ok)
	}

	var settledSolid, newLineFading bool
	for _, sp := range ch.spans.Peek() {
		col := style.Resolve(sp.Style).TextColor()
		if strings.Contains(sp.Text, "package") && col.A == 255 {
			settledSolid = true
		}
		if strings.Contains(sp.Text, "return") && col.A > 0 && col.A < 200 {
			newLineFading = true
		}
	}
	if !settledSolid {
		t.Errorf("earlier settled code line should remain solid, spans=%+v", ch.spans.Peek())
	}
	if !newLineFading {
		t.Errorf("newly revealed code line should fade in per span, spans=%+v", ch.spans.Peek())
	}

	for range 30 {
		tt.Advance(20 * time.Millisecond)
	}
	if ch.fading || !ch.ok {
		t.Fatalf("after fade completes chunk should recover cache: fading=%v ok=%v", ch.fading, ch.ok)
	}
	for _, sp := range ch.spans.Peek() {
		if sp.Text != "\n" && sp.Text != " " && style.Resolve(sp.Style).TextColor().A != 255 {
			t.Errorf("after fade completes span %q still transparent: A=%d", sp.Text, style.Resolve(sp.Style).TextColor().A)
		}
	}
	if tt.Timers() > 0 {
		t.Errorf("still has %d timers after code fade completes", tt.Timers())
	}
	assertCleanTester(t, tt)

	// 多 chunk 代码块（>32 行）流式追加新行时，前面的已淡完 chunk 保持缓存不重算。
	var longBuf strings.Builder
	longBuf.WriteString("```go\n")
	for i := range chunkLines + 2 {
		longBuf.WriteString("var x")
		longBuf.WriteString(strconv.Itoa(i))
		longBuf.WriteString(" = 1\n")
	}
	longPart1 := longBuf.String()
	longPart2 := longPart1 + "var tail = 99\n```"
	longText := ui.NewSignal(longPart1)
	longDone := ui.NewSignal(false)
	var longV *ViewElement
	ttLong := ui.NewTester(func() { longV = Stream(longText, longDone, o) }, 600, 800)
	for range 40 {
		ttLong.Advance(20 * time.Millisecond)
	}
	longText.Set(longPart2)
	longDone.Set(true)
	ttLong.Frame()
	ttLong.Advance(20 * time.Millisecond)
	lcs := firstCodeState(longV.st)
	if lcs == nil || len(lcs.chunks) < 2 {
		t.Fatalf("expected >=2 code chunks, got %+v", lcs)
	}
	if !lcs.chunks[0].ok || lcs.chunks[0].fading {
		t.Errorf("first settled code chunk should stay cached: ok=%v fading=%v", lcs.chunks[0].ok, lcs.chunks[0].fading)
	}
	if lcs.chunks[1].ok || !lcs.chunks[1].fading {
		t.Errorf("last streaming code chunk should be fading: ok=%v fading=%v", lcs.chunks[1].ok, lcs.chunks[1].fading)
	}
	assertCleanTester(t, ttLong)
}

func TestCodeBlockHighlightLimitSkipsTokenize(t *testing.T) {
	line := "func main() { return 42 } // comment\n"
	smallCode := strings.Repeat(line, 4)
	largeCode := strings.Repeat(line, (codeHighlightLimit/len(line))+10)
	if len(largeCode) <= codeHighlightLimit {
		t.Fatalf("test setup error: largeCode len=%d <= %d", len(largeCode), codeHighlightLimit)
	}

	var smallV *ViewElement
	ui.NewTester(func() { smallV = View("```go\n"+smallCode+"```\n", nil) }, 600, 400)
	smallCS := firstCodeState(smallV.st)
	if smallCS == nil || smallCS.plain || len(smallCS.toks) == 0 {
		t.Fatalf("small code block should be highlighted: cs=%+v", smallCS)
	}

	var largeV *ViewElement
	tt := ui.NewTester(func() { largeV = View("```go\n"+largeCode+"```\n", nil) }, 600, 400)
	largeCS := firstCodeState(largeV.st)
	if largeCS == nil {
		t.Fatal("missing codeState for large code block")
	}
	if !largeCS.plain {
		t.Fatal("large code block (>60KB) should set plain=true")
	}
	if len(largeCS.toks) != 0 {
		t.Fatalf("large code block should skip tokenization, got %d token slices", len(largeCS.toks))
	}
	textColor := largeV.st.th.CodeColors.Text
	sawNewline := false
	for _, ch := range largeCS.chunks {
		for _, sp := range ch.spans.Peek() {
			if sp.Text == "\n" {
				sawNewline = true
				continue
			}
			rs := style.Resolve(sp.Style)
			if rs.TextColor() != textColor || rs.FontWeight() != 0 || rs.Italic() {
				t.Fatalf("plain large code span should use plain text style, got %+v (want color %+v)", sp, textColor)
			}
		}
	}
	if !sawNewline {
		t.Error("plain large code block should preserve line breaks")
	}
	if err := tt.Click("Copy code"); err != nil {
		t.Fatalf("clicking Copy on large code block failed: %v", err)
	}
	if got := tt.Clipboard(); got != largeCode {
		t.Errorf("copied large code len=%d, want %d", len(got), len(largeCode))
	}
	assertCleanTester(t, tt)

	src := ui.NewSignal("```go\n" + smallCode)
	var growV *ViewElement
	ttGrow := ui.NewTester(func() { growV = Stream(src, false, &Options{Reveal: &Reveal{Unit: AtOnce}}) }, 600, 400)
	if firstCodeState(growV.st).plain {
		t.Fatal("initially small streaming code block should be highlighted")
	}
	src.Set("```go\n" + largeCode)
	ttGrow.Frame()
	gcs := firstCodeState(growV.st)
	if !gcs.plain || len(gcs.toks) != 0 {
		t.Fatalf("streaming code block past 60KB should drop highlighting: plain=%v toks=%d", gcs.plain, len(gcs.toks))
	}
	assertCleanTester(t, ttGrow)
}
