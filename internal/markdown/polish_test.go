package markdown

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestRevealPhraseMergesWithinWindow(t *testing.T) {
	t.Run("merges inside phrase window and splits past it", func(t *testing.T) {
		m := &revealChat{
			text: "abc",
			o: &Options{Reveal: &Reveal{
				Unit:    ByCharacter,
				CatchUp: time.Millisecond,
				Fade:    400 * time.Millisecond,
				Phrase:  100 * time.Millisecond,
			}},
		}
		tt := ui.NewTester(m.view, 600, 300)
		if got := len(m.st.reveal.marks); got != 1 {
			t.Fatalf("first burst marks = %d, want 1", got)
		}

		// 40ms < Phrase(100ms)：合并进同一个 mark，前后字节共享同一透明度。
		tt.Advance(40 * time.Millisecond)
		m.text = "abcdef"
		tt.Frame()
		if got := len(m.st.reveal.marks); got != 1 {
			t.Fatalf("within phrase window marks = %d, want 1", got)
		}
		if m.st.fade == nil {
			t.Fatal("fade func is nil while fading")
		}
		if a0, a3 := m.st.fade(0), m.st.fade(3); a0 != a3 {
			t.Fatalf("same phrase bytes should share alpha: off0=%v off3=%v", a0, a3)
		}

		// 累计 100ms >= Phrase(100ms)：新开一个 mark，后到字节更透明。
		tt.Advance(60 * time.Millisecond)
		m.text = "abcdefghi"
		tt.Frame()
		if got := len(m.st.reveal.marks); got != 2 {
			t.Fatalf("past phrase window marks = %d, want 2", got)
		}
		if a0, a6 := m.st.fade(0), m.st.fade(6); !(a0 > a6) {
			t.Fatalf("new phrase should be more transparent: off0=%v off6=%v", a0, a6)
		}
	})

	t.Run("zero phrase keeps per-step marks", func(t *testing.T) {
		m := &revealChat{
			text: "abc",
			o: &Options{Reveal: &Reveal{
				Unit:    ByCharacter,
				CatchUp: time.Millisecond,
				Fade:    400 * time.Millisecond,
			}},
		}
		tt := ui.NewTester(m.view, 600, 300)
		tt.Advance(40 * time.Millisecond)
		m.text = "abcdef"
		tt.Frame()
		if got := len(m.st.reveal.marks); got != 2 {
			t.Fatalf("with Phrase=0 marks = %d, want 2", got)
		}
	})
}

func TestRevealRushMathAndCompatibility(t *testing.T) {
	base := time.Unix(2000, 0)
	const fade = 400 * time.Millisecond
	const rush = 120 * time.Millisecond

	// mark0 原本在 base+400ms 结束，早于 endAt+rush(base+440ms)，不受 rush 拖慢；
	// mark1 原本在 base+700ms 结束，晚于 endAt+rush(base+440ms)，从 reached 起在 120ms 内线性走到 1。
	endAt := base.Add(320 * time.Millisecond)
	makeState := func() revealState {
		return revealState{
			endAt: endAt,
			marks: []revealMark{
				{at: 0, t: base},
				{at: 10, t: base.Add(300 * time.Millisecond)},
			},
		}
	}

	rRush := &Reveal{Fade: fade, Rush: rush}

	// 在 endAt+60ms（base+380ms）：mark0 走原速 380/400 = 0.95；
	// mark1 已在 endAt 达到 20/400=0.05，rush 过半：0.05 + 0.95*0.5 = 0.525 -> 四舍五入 0.53。
	rs := makeState()
	f := rs.fadeAt(base.Add(380*time.Millisecond), false, rRush)
	if f == nil {
		t.Fatal("expected active fade at base+380ms")
	}
	if got := f(0); math.Abs(float64(got-0.95)) > 1e-6 {
		t.Errorf("mark0 alpha at +380ms = %v, want 0.95", got)
	}
	if got := f(10); math.Abs(float64(got-0.53)) > 1e-6 {
		t.Errorf("mark1 alpha at +380ms = %v, want 0.53", got)
	}

	// 在 base+400ms：mark0 正常结束被清理（返回 1），mark1 继续 rush。
	rs = makeState()
	f = rs.fadeAt(base.Add(400*time.Millisecond), false, rRush)
	if f == nil {
		t.Fatal("expected mark1 still fading at base+400ms")
	}
	if got := len(rs.marks); got != 1 || rs.marks[0].at != 10 {
		t.Fatalf("marks at +400ms = %+v, want only mark1", rs.marks)
	}
	if got := f(0); got != 1 {
		t.Errorf("expired mark0 alpha = %v, want 1", got)
	}

	// 在 endAt+rush（base+440ms）：全部清理，endAt 归零。
	rs = makeState()
	if f := rs.fadeAt(base.Add(440*time.Millisecond), false, rRush); f != nil {
		t.Fatalf("expected nil fade at endAt+rush, got alpha=%v", f(10))
	}
	if !rs.endAt.IsZero() || len(rs.marks) != 0 {
		t.Fatalf("expected marks and endAt cleared, got marks=%d endAt=%v", len(rs.marks), rs.endAt)
	}

	// Rush == 0 时保持原 Fade 时长（base+440ms 时 mark1 才走了 140/400 = 0.35）。
	rs = makeState()
	fNoRush := rs.fadeAt(base.Add(440*time.Millisecond), false, &Reveal{Fade: fade})
	if fNoRush == nil {
		t.Fatal("with Rush=0 mark1 should still fade at base+440ms")
	}
	if got := fNoRush(10); math.Abs(float64(got-0.35)) > 1e-6 {
		t.Errorf("with Rush=0 mark1 alpha = %v, want 0.35", got)
	}
}

func TestRevealRushStreamToViewAndResume(t *testing.T) {
	const fade = 400 * time.Millisecond
	const rush = 120 * time.Millisecond
	src := strings.Repeat("Quick brown fox jumps over the lazy dog. ", 6)
	m := &revealChat{
		o: &Options{Reveal: &Reveal{
			Unit:    ByWord,
			CatchUp: 50 * time.Millisecond,
			Fade:    fade,
			Phrase:  100 * time.Millisecond,
			Rush:    rush,
		}},
	}
	tt := ui.NewTester(m.view, 600, 600)
	for i := 0; i < len(src); {
		i = min(i+30, len(src))
		m.text = src[:i]
		tt.Frame()
		tt.Advance(16 * time.Millisecond)
	}
	m.done = true
	tt.Frame()

	want := strings.TrimSpace(src)
	var allAt time.Time
	for range 200 {
		tt.Advance(10 * time.Millisecond)
		if shows(tt) == want && allAt.IsZero() {
			allAt = tt.Now()
		}
		if m.revealed {
			break
		}
	}
	if !m.revealed {
		t.Fatalf("never revealed with Rush enabled")
	}
	if d := tt.Now().Sub(allAt); d < rush-20*time.Millisecond || d > rush+40*time.Millisecond {
		t.Errorf("rush finished in %v after all text shown, want about %v (not full fade %v)", d, rush, fade)
	}
	if tt.FramePending() {
		t.Error("still requesting frames after rush revealed")
	}

	// 验证在 Rush 期间重新切回 streaming 并追加字节时，endAt 清零，不再沿用旧的收尾加速。
	m2 := &revealChat{
		text: "Hello world",
		o: &Options{Reveal: &Reveal{
			Unit:    ByCharacter,
			CatchUp: time.Millisecond,
			Fade:    fade,
			Rush:    rush,
		}},
	}
	tt2 := ui.NewTester(m2.view, 600, 300)
	// 流式结束，记录 endAt。
	m2.done = true
	tt2.Advance(20 * time.Millisecond)
	if m2.st.reveal.endAt.IsZero() {
		t.Fatal("expected endAt set once stream finishes with active marks")
	}
	// 在 rush 完成前重新进入流式并追加文本，endAt 必须清零。
	m2.done = false
	m2.text += " again!"
	tt2.Advance(30 * time.Millisecond)
	if !m2.st.reveal.endAt.IsZero() {
		t.Fatalf("expected endAt cleared on resumed streaming, got %v", m2.st.reveal.endAt)
	}
}

func TestCodeBlockStreamingFadeIn(t *testing.T) {
	const fade = 300 * time.Millisecond
	part1 := "```go\npackage main\nfunc a() {}\n"
	part2 := part1 + "func b() { return }\n```"

	text := part1
	done := false
	o := &Options{Reveal: &Reveal{
		Unit:    ByCharacter,
		CatchUp: time.Millisecond,
		Fade:    fade,
	}}
	var st *viewState
	tt := ui.NewTester(func(c *ui.Context) {
		var root ui.Element
		if done {
			root = View(c, text, o)
		} else {
			root = Stream(c, text, o)
		}
		st = *ui.Local(root, stateKey{}, newState)
	}, 600, 400)

	// 先让前两行完全放出并淡入完毕。
	for range 30 {
		tt.Advance(20 * time.Millisecond)
	}
	cs := st.codes[0]
	if cs == nil || len(cs.chunks) == 0 {
		t.Fatal("missing codeState for code block")
	}
	if cs.chunks[0].fading || !cs.chunks[0].ok {
		t.Fatalf("settled code chunk should be cached: fading=%v ok=%v", cs.chunks[0].fading, cs.chunks[0].ok)
	}

	// 追加新的一行代码并结束流式。
	text = part2
	done = true
	tt.Frame()
	tt.Advance(20 * time.Millisecond)

	ch := &cs.chunks[0]
	if !ch.fading || ch.ok {
		t.Fatalf("streaming new code line should mark chunk fading: fading=%v ok=%v", ch.fading, ch.ok)
	}

	var settledSolid, newLineFading bool
	for _, sp := range ch.spans {
		if strings.Contains(sp.Text, "package") && sp.Color.A == 255 {
			settledSolid = true
		}
		if strings.Contains(sp.Text, "return") && sp.Color.A > 0 && sp.Color.A < 200 {
			newLineFading = true
		}
	}
	if !settledSolid {
		t.Errorf("earlier settled code line should remain solid, spans=%+v", ch.spans)
	}
	if !newLineFading {
		t.Errorf("newly revealed code line should fade in per span, spans=%+v", ch.spans)
	}

	// 推进完整淡入时间后，所有 span 恢复实色并重新缓存。
	for range 30 {
		tt.Advance(20 * time.Millisecond)
	}
	if ch.fading || !ch.ok {
		t.Fatalf("after fade completes chunk should recover cache: fading=%v ok=%v", ch.fading, ch.ok)
	}
	for _, sp := range ch.spans {
		if sp.Text != "\n" && sp.Text != " " && sp.Color.A != 255 {
			t.Errorf("after fade completes span %q still transparent: A=%d", sp.Text, sp.Color.A)
		}
	}
	if tt.FramePending() {
		t.Error("still requesting frames after code fade completes")
	}

	// 多 chunk 代码块（>32 行）流式追加新行时，前面的已淡完 chunk 保持缓存不重算。
	var longBuf strings.Builder
	longBuf.WriteString("```go\n")
	for i := range chunkLines + 2 {
		longBuf.WriteString("var x")
		longBuf.WriteString(itoa(i))
		longBuf.WriteString(" = 1\n")
	}
	longPart1 := longBuf.String()
	longPart2 := longPart1 + "var tail = 99\n```"
	longText := longPart1
	longDone := false
	var longSt *viewState
	ttLong := ui.NewTester(func(c *ui.Context) {
		var root ui.Element
		if longDone {
			root = View(c, longText, o)
		} else {
			root = Stream(c, longText, o)
		}
		longSt = *ui.Local(root, stateKey{}, newState)
	}, 600, 800)
	for range 40 {
		ttLong.Advance(20 * time.Millisecond)
	}
	longText = longPart2
	longDone = true
	ttLong.Frame()
	ttLong.Advance(20 * time.Millisecond)
	lcs := longSt.codes[0]
	if lcs == nil || len(lcs.chunks) < 2 {
		t.Fatalf("expected >=2 code chunks, got %+v", lcs)
	}
	if !lcs.chunks[0].ok || lcs.chunks[0].fading {
		t.Errorf("first settled code chunk should stay cached: ok=%v fading=%v", lcs.chunks[0].ok, lcs.chunks[0].fading)
	}
	if lcs.chunks[1].ok || !lcs.chunks[1].fading {
		t.Errorf("last streaming code chunk should be fading: ok=%v fading=%v", lcs.chunks[1].ok, lcs.chunks[1].fading)
	}
}

func TestCodeBlockHighlightLimitSkipsTokenize(t *testing.T) {
	line := "func main() { return 42 } // comment\n"
	smallCode := strings.Repeat(line, 4)
	largeCode := strings.Repeat(line, (codeHighlightLimit/len(line))+10)
	if len(largeCode) <= codeHighlightLimit {
		t.Fatalf("test setup error: largeCode len=%d <= %d", len(largeCode), codeHighlightLimit)
	}

	// 对照：小代码块启用词法高亮，产生多种 token 颜色。
	var smallSt *viewState
	ui.NewTester(func(c *ui.Context) {
		smallSt = *ui.Local(View(c, "```go\n"+smallCode+"```\n", nil), stateKey{}, newState)
	}, 600, 400)
	smallCS := smallSt.codes[0]
	if smallCS == nil || smallCS.plain || len(smallCS.toks) == 0 {
		t.Fatalf("small code block should be highlighted: cs=%+v", smallCS)
	}

	// 大代码块超过 60KB：跳过词法高亮，输出纯文本 spans，并保留换行与复制。
	var largeSt *viewState
	tt := ui.NewTester(func(c *ui.Context) {
		largeSt = *ui.Local(View(c, "```go\n"+largeCode+"```\n", nil), stateKey{}, newState)
	}, 600, 400)
	largeCS := largeSt.codes[0]
	if largeCS == nil {
		t.Fatal("missing codeState for large code block")
	}
	if !largeCS.plain {
		t.Fatal("large code block (>60KB) should set plain=true")
	}
	if len(largeCS.toks) != 0 {
		t.Fatalf("large code block should skip tokenization, got %d token slices", len(largeCS.toks))
	}
	textColor := largeSt.th.CodeColors.Text
	sawNewline := false
	for _, ch := range largeCS.chunks {
		for _, sp := range ch.spans {
			if sp.Text == "\n" {
				sawNewline = true
				continue
			}
			if sp.Color != textColor || sp.Weight != 0 || sp.Italic {
				t.Fatalf("plain large code span should use plain text style, got %+v (want color %+v)", sp, textColor)
			}
		}
	}
	if !sawNewline {
		t.Error("plain large code block should preserve line breaks")
	}
	if err := tt.Click("Copy"); err != nil {
		t.Fatalf("clicking Copy on large code block failed: %v", err)
	}
	if got := tt.Clipboard(); got != largeCode {
		t.Errorf("copied large code len=%d, want %d", len(got), len(largeCode))
	}

	// 流式从小代码块跨过 60KB 阈值时应平滑切换到 plain 模式。
	src := "```go\n" + smallCode
	var growSt *viewState
	ttGrow := ui.NewTester(func(c *ui.Context) {
		growSt = *ui.Local(Stream(c, src, &Options{Reveal: &Reveal{Unit: AtOnce}}), stateKey{}, newState)
	}, 600, 400)
	if growSt.codes[0].plain {
		t.Fatal("initially small streaming code block should be highlighted")
	}
	src = "```go\n" + largeCode
	ttGrow.Frame()
	if !growSt.codes[0].plain || len(growSt.codes[0].toks) != 0 {
		t.Fatalf("streaming code block past 60KB should drop highlighting: plain=%v toks=%d", growSt.codes[0].plain, len(growSt.codes[0].toks))
	}
}

func TestListNestedHeadingFlattened(t *testing.T) {
	thCfg := &Theme{
		FontSize:      14,
		LetterSpacing: 0.012,
		Headings: [6]HeadingStyle{
			{Size: 1.5, Weight: 700, Color: ui.RGB(20, 30, 40), Top: 2.0, Bottom: 1.0, LetterSpacing: -0.015},
		},
	}
	o := &Options{Theme: thCfg}
	src := "# Top Title\n\n- # List Title\n\n  After list title\n\n- Normal first\n\n  After normal first\n"
	var st *viewState
	tt := ui.NewTester(func(c *ui.Context) {
		st = *ui.Local(View(c, src, o), stateKey{}, newState)
	}, 600, 600)

	findSpan := func(want string) *ui.Span {
		for i := range st.paras {
			for _, pc := range st.paras[i].p.pieces {
				for k := range pc.spans {
					if pc.spans[k].Text == want {
						return &pc.spans[k]
					}
				}
			}
		}
		return nil
	}

	topSp := findSpan("Top Title")
	listSp := findSpan("List Title")
	if topSp == nil || listSp == nil {
		t.Fatalf("missing heading spans: top=%v list=%v", topSp, listSp)
	}

	// 顶层标题保持大字号、配置字重和标题字距。
	if math.Abs(float64(topSp.Size-14*1.5)) > 1e-4 {
		t.Errorf("top heading size = %v, want %v", topSp.Size, 14*1.5)
	}
	if topSp.Weight != 700 {
		t.Errorf("top heading weight = %d, want 700", topSp.Weight)
	}
	if wantLS := float32(14 * 1.5 * -0.015); math.Abs(float64(topSp.LetterSpacing-wantLS)) > 1e-5 {
		t.Errorf("top heading letter spacing = %v, want %v", topSp.LetterSpacing, wantLS)
	}

	// 列表内标题压回正文 1em 字号、Weight 600、保留标题色、继承正文字距。
	if math.Abs(float64(listSp.Size-14)) > 1e-4 {
		t.Errorf("list heading size = %v, want 14 (1em)", listSp.Size)
	}
	if listSp.Weight != 600 {
		t.Errorf("list heading weight = %d, want 600", listSp.Weight)
	}
	if listSp.Color != ui.RGB(20, 30, 40) {
		t.Errorf("list heading color = %+v, want heading color %+v", listSp.Color, ui.RGB(20, 30, 40))
	}
	if wantBodyLS := float32(14 * 0.012); math.Abs(float64(listSp.LetterSpacing-wantBodyLS)) > 1e-5 {
		t.Errorf("list heading letter spacing = %v, want body %v", listSp.LetterSpacing, wantBodyLS)
	}

	// 列表内标题去掉额外上下距：其与下方段落的垂直间距应与普通列表项内两段落间距一致。
	rListTitle, ok1 := tt.Find("List Title")
	rAfterListTitle, ok2 := tt.Find("After list title")
	rNormalFirst, ok3 := tt.Find("Normal first")
	rAfterNormal, ok4 := tt.Find("After normal first")
	if !(ok1 && ok2 && ok3 && ok4) {
		t.Fatalf("failed to locate list paragraphs: %v %v %v %v", ok1, ok2, ok3, ok4)
	}
	gapAfterListHeading := rAfterListTitle.Y - (rListTitle.Y + rListTitle.H)
	gapAfterNormalPara := rAfterNormal.Y - (rNormalFirst.Y + rNormalFirst.H)
	if math.Abs(float64(gapAfterListHeading-gapAfterNormalPara)) > 1.5 {
		t.Errorf("list heading kept extra spacing: afterHeading=%v afterNormal=%v", gapAfterListHeading, gapAfterNormalPara)
	}
}

func TestNestedListMarkers(t *testing.T) {
	src := strings.Join([]string{
		"- u0",
		"  - u1",
		"    - u2",
		"      - u3",
		"",
		"1. o0-1",
		"   1. o1-a",
		"      1. o2-i",
		"      2. o2-ii",
		"      3. o2-iii",
		"      4. o2-iv",
		"         1. o3-i",
		"   2. o1-b",
		"2. o0-2",
	}, "\n")
	tt := ui.NewTester(func(c *ui.Context) { View(c, src, nil) }, 600, 800)
	texts := tt.Texts()
	for _, want := range []string{"•", "◦", "▪", "1.", "2.", "a.", "b.", "i.", "ii.", "iii.", "iv."} {
		if !tt.HasText(want) {
			t.Errorf("missing list marker %q in %q", want, texts)
		}
	}

	// 边界校验：小写字母进位与小写罗马数字。
	for n, want := range map[int]string{
		0: "0", 1: "a", 26: "z", 27: "aa", 28: "ab", 52: "az", 53: "ba",
	} {
		if got := lowerAlpha(n); got != want {
			t.Errorf("lowerAlpha(%d) = %q, want %q", n, got, want)
		}
	}
	for n, want := range map[int]string{
		0: "0", 1: "i", 4: "iv", 8: "viii", 9: "ix", 14: "xiv", 42: "xlii", 1994: "mcmxciv", 4000: "4000",
	} {
		if got := lowerRoman(n); got != want {
			t.Errorf("lowerRoman(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestThemeLetterSpacing(t *testing.T) {
	src := "# Heading\n\nBody text with `inlineCode`.\n\n```go\nconst x = 1\n```\n"
	oSpaced := &Options{Theme: &Theme{
		FontSize:      16,
		LetterSpacing: 0.2,
		Headings: [6]HeadingStyle{
			{Size: 1.5, LetterSpacing: -0.05},
		},
	}}
	oPlain := &Options{Theme: &Theme{
		FontSize: 16,
		Headings: [6]HeadingStyle{
			{Size: 1.5},
		},
	}}

	var stSpaced, stPlain *viewState
	var bodyWSpaced, bodyWPlain float32
	ttSpaced := ui.NewTester(func(c *ui.Context) {
		root := View(c, src, oSpaced)
		stSpaced = *ui.Local(root, stateKey{}, newState)
		for i := range stSpaced.paras {
			if stSpaced.paras[i].kind == parser.Paragraph {
				bodyWSpaced = 0
				for _, pc := range stSpaced.paras[i].p.pieces {
					w, _ := c.MeasureText(0, pc.spans...)
					bodyWSpaced += w
				}
			}
		}
	}, 800, 400)
	ttPlain := ui.NewTester(func(c *ui.Context) {
		root := View(c, src, oPlain)
		stPlain = *ui.Local(root, stateKey{}, newState)
		for i := range stPlain.paras {
			if stPlain.paras[i].kind == parser.Paragraph {
				bodyWPlain = 0
				for _, pc := range stPlain.paras[i].p.pieces {
					w, _ := c.MeasureText(0, pc.spans...)
					bodyWPlain += w
				}
			}
		}
	}, 800, 400)

	findSpan := func(st *viewState, want string) *ui.Span {
		for i := range st.paras {
			for _, pc := range st.paras[i].p.pieces {
				for k := range pc.spans {
					if pc.spans[k].Text == want {
						return &pc.spans[k]
					}
				}
			}
		}
		return nil
	}

	bodySp := findSpan(stSpaced, "Body text with ")
	codeSp := findSpan(stSpaced, "inlineCode")
	headSp := findSpan(stSpaced, "Heading")
	plainBodySp := findSpan(stPlain, "Body text with ")
	if bodySp == nil || codeSp == nil || headSp == nil || plainBodySp == nil {
		t.Fatalf("missing spans: body=%v code=%v head=%v plainBody=%v", bodySp, codeSp, headSp, plainBodySp)
	}

	if want := float32(16 * 0.2); math.Abs(float64(bodySp.LetterSpacing-want)) > 1e-4 || bodySp.NoLetterSpacing {
		t.Errorf("body span spacing = %v (no=%v), want %v", bodySp.LetterSpacing, bodySp.NoLetterSpacing, want)
	}
	if !codeSp.NoLetterSpacing || codeSp.LetterSpacing != 0 {
		t.Errorf("inline code span should disable letter spacing: %+v", *codeSp)
	}
	if want := float32(16 * 1.5 * -0.05); math.Abs(float64(headSp.LetterSpacing-want)) > 1e-4 {
		t.Errorf("heading span spacing = %v, want %v", headSp.LetterSpacing, want)
	}
	if plainBodySp.LetterSpacing != 0 || plainBodySp.NoLetterSpacing {
		t.Errorf("zero Theme.LetterSpacing should leave span untracked: %+v", *plainBodySp)
	}

	// 验证正文受 LetterSpacing 变宽，而代码块文本宽度不受正文字距影响。
	if bodyWSpaced <= bodyWPlain+10 {
		t.Errorf("tracked body should be wider than plain body: spaced=%v plain=%v", bodyWSpaced, bodyWPlain)
	}
	rCodeSpaced, ok3 := ttSpaced.Find("const x = 1")
	rCodePlain, ok4 := ttPlain.Find("const x = 1")
	if !(ok3 && ok4) {
		t.Fatalf("failed to find code elements: %v %v", ok3, ok4)
	}
	if math.Abs(float64(rCodeSpaced.W-rCodePlain.W)) > 0.5 {
		t.Errorf("code block width should ignore body LetterSpacing: spaced=%v plain=%v", rCodeSpaced.W, rCodePlain.W)
	}
}

func TestTableMeasureAndRenderCellStreaming(t *testing.T) {
	const fade = 300 * time.Millisecond
	text := "| Name | Value |\n|---|---|\n| item | 1"
	done := false

	var lastWidths []float32
	var lastStreaming bool
	var st *viewState

	o := &Options{
		Reveal: &Reveal{
			Unit:    ByCharacter,
			CatchUp: time.Millisecond,
			Fade:    fade,
		},
		Block: func(c *ui.Context, d *parser.Document, i int) bool {
			b := d.Block(i)
			if b.Kind != parser.Table {
				return false
			}
			lastStreaming = StreamingActive(c)
			lastWidths = make([]float32, len(b.Align))
			ui.Column(c).Children(func() {
				for r := i + 1; r < b.Next; r = d.Block(r).Next {
					rb := d.Block(r)
					ui.Row(c).Children(func() {
						k := 0
						for cell := r + 1; cell < rb.Next && k < len(lastWidths); cell = d.Block(cell).Next {
							w := MeasureCell(c, cell, rb.Header)
							lastWidths[k] = max(lastWidths[k], w)
							RenderCell(c, cell, rb.Header, ui.Start, false)
							k++
						}
					})
				}
			})
			return true
		},
	}

	tt := ui.NewTester(func(c *ui.Context) {
		var root ui.Element
		if done {
			root = View(c, text, o)
		} else {
			root = Stream(c, text, o)
		}
		st = *ui.Local(root, stateKey{}, newState)
	}, 800, 400)

	// 先等初始表格行全部放出（未淡完）。
	tt.Advance(20 * time.Millisecond)
	if len(lastWidths) != 2 || lastWidths[1] <= 0 {
		t.Fatalf("initial measured widths invalid: %v", lastWidths)
	}
	if !lastStreaming {
		t.Error("StreamingActive should be true while table is streaming/fading")
	}
	w1 := lastWidths[1]

	// 让第一批字淡完后，流式延长第二列单元格内容。
	for range 25 {
		tt.Advance(20 * time.Millisecond)
	}
	text = "| Name | Value |\n|---|---|\n| item | 12345678901234567890 |"
	tt.Frame()
	tt.Advance(20 * time.Millisecond)

	w2 := lastWidths[1]
	if w2 <= w1+30 {
		t.Fatalf("MeasureCell did not re-measure grown streaming cell: w1=%v w2=%v", w1, w2)
	}

	// 新增长的单元格文本应通过 RenderCell 渲染流式淡入（存在半透明 span）。
	sawFadingCell := false
	for i := range st.paras {
		if st.paras[i].kind != parser.TableCell {
			continue
		}
		for _, pc := range st.paras[i].p.pieces {
			for _, sp := range pc.spans {
				if sp.Color.A > 0 && sp.Color.A < 220 {
					sawFadingCell = true
				}
			}
		}
	}
	if !sawFadingCell {
		t.Error("expected newly streamed table cell spans to fade in via RenderCell")
	}

	// 结束流式并等待淡入结束，StreamingActive 应归 false。
	done = true
	tt.Frame()
	for range 25 {
		tt.Advance(20 * time.Millisecond)
	}
	if lastStreaming {
		t.Error("StreamingActive should turn false once table finishes revealing and fading")
	}
	if !tt.HasText("12345678901234567890") {
		t.Errorf("final table cell text missing in %q", tt.Texts())
	}
}
