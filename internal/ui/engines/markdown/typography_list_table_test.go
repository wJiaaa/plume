// typography_list_table_test.go 覆盖列表内标题降级、多级列表标记、字距配置与流式表格单元格度量渲染。
package markdown

import (
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestListNestedHeadingFlattened(t *testing.T) {
	thCfg := &Theme{
		FontSize:      14,
		LetterSpacing: 0.012,
		Headings: [6]HeadingStyle{
			{Size: 1.5, Weight: 700, Color: style.RGB(20, 30, 40), Top: 2.0, Bottom: 1.0, LetterSpacing: -0.015},
		},
	}
	o := &Options{Theme: func() *Theme { return thCfg }}
	src := "# Top Title\n\n- # List Title\n\n  After list title\n\n- Normal first\n\n  After normal first\n"
	var v *ViewElement
	tt := ui.NewTester(func() { v = View(src, o) }, 600, 600)
	st := v.st

	topSp := spanText(st, "Top Title")
	listSp := spanText(st, "List Title")
	if topSp == nil || listSp == nil {
		t.Fatalf("missing heading spans: top=%v list=%v", topSp, listSp)
	}
	rTop, rList := style.Resolve(topSp.Style), style.Resolve(listSp.Style)

	if math.Abs(float64(rTop.FontSize()-14*1.5)) > 1e-4 {
		t.Errorf("top heading size = %v, want %v", rTop.FontSize(), 14*1.5)
	}
	if rTop.FontWeight() != 700 {
		t.Errorf("top heading weight = %d, want 700", rTop.FontWeight())
	}
	if wantLS := float32(14 * 1.5 * -0.015); math.Abs(float64(rTop.LetterSpacing()-wantLS)) > 1e-5 {
		t.Errorf("top heading letter spacing = %v, want %v", rTop.LetterSpacing(), wantLS)
	}

	if math.Abs(float64(rList.FontSize()-14)) > 1e-4 && rList.FontSize() != 0 {
		t.Errorf("list heading size = %v, want 14 or inherited 0", rList.FontSize())
	}
	if rList.FontWeight() != 600 {
		t.Errorf("list heading weight = %d, want 600", rList.FontWeight())
	}
	if rList.TextColor() != style.RGB(20, 30, 40) {
		t.Errorf("list heading color = %+v, want heading color %+v", rList.TextColor(), style.RGB(20, 30, 40))
	}
	if wantBodyLS := float32(14 * 0.012); math.Abs(float64(rList.LetterSpacing()-wantBodyLS)) > 1e-5 {
		t.Errorf("list heading letter spacing = %v, want body %v", rList.LetterSpacing(), wantBodyLS)
	}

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
	assertCleanTester(t, tt)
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
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Background(style.RGB(255, 255, 255)), style.Grow(1)).Children(func() {
			View(src, nil)
		})
	}, 600, 800)
	tt.SetScale(2)
	tt.Frame()
	texts := tt.Texts()
	for _, want := range []string{"1.", "2.", "a.", "b.", "i.", "ii.", "iii.", "iv."} {
		if !tt.HasText(want) {
			t.Errorf("missing ordered list marker %q in %q", want, texts)
		}
	}
	for _, legacy := range []string{"•", "◦", "▪"} {
		if tt.HasText(legacy) {
			t.Errorf("unordered marker should render as vector geometry instead of glyph %q", legacy)
		}
	}
	img := tt.Image()
	measureBullet := func(label string) (w, h int, centerDark bool) {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("missing list item %q", label)
		}
		const scale = 2
		b := img.Bounds()
		x0 := max(b.Min.X, int(r.X*scale)-48)
		x1 := max(x0, int(r.X*scale)-4)
		y0 := max(b.Min.Y, int(r.Y*scale))
		y1 := min(b.Max.Y, int((r.Y+r.H)*scale))
		isInk := func(x, y int) bool {
			cr, cg, cb, _ := img.At(x, y).RGBA()
			return cr>>8 < 235 || cg>>8 < 235 || cb>>8 < 235
		}
		minX, maxX := x1, x0-1
		minY, maxY := y1, y0-1
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				if isInk(x, y) {
					minX, maxX = min(minX, x), max(maxX, x)
					minY, maxY = min(minY, y), max(maxY, y)
				}
			}
		}
		if maxX < minX || maxY < minY {
			t.Fatalf("no geometric bullet rendered to the left of %q (scan=%v)", label, image.Rect(x0, y0, x1, y1))
		}
		return maxX - minX + 1, maxY - minY + 1, isInk((minX+maxX)/2, (minY+maxY)/2)
	}
	w0, h0, solid0 := measureBullet("u0")
	if w0 < 7 || h0 < 7 || !solid0 {
		t.Errorf("depth-0 bullet should be solid disc >=7px@2x, got %dx%d solid=%v", w0, h0, solid0)
	}
	w1, h1, solid1 := measureBullet("u1")
	if w1 < 7 || h1 < 7 || solid1 {
		t.Errorf("depth-1 bullet should be hollow circle >=7px@2x, got %dx%d solid=%v", w1, h1, solid1)
	}
	w2, h2, solid2 := measureBullet("u2")
	w3, h3, solid3 := measureBullet("u3")
	if w2 < 6 || h2 < 6 || !solid2 || !solid3 || math.Abs(float64(w2-w3)) > 1 || math.Abs(float64(h2-h3)) > 1 {
		t.Errorf("depth-2/3 bullets should be matching solid squares >=6px@2x, got d2=%dx%d(%v) d3=%dx%d(%v)",
			w2, h2, solid2, w3, h3, solid3)
	}
	assertCleanTester(t, tt)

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
	oSpaced := &Options{Theme: func() *Theme {
		return &Theme{
			FontSize:      16,
			LetterSpacing: 0.2,
			Headings:      [6]HeadingStyle{{Size: 1.5, LetterSpacing: -0.05}},
		}
	}}
	oPlain := &Options{Theme: func() *Theme {
		return &Theme{
			FontSize: 16,
			Headings: [6]HeadingStyle{{Size: 1.5}},
		}
	}}

	var vSpaced, vPlain *ViewElement
	ttSpaced := ui.NewTester(func() { vSpaced = View(src, oSpaced) }, 800, 400)
	ttPlain := ui.NewTester(func() { vPlain = View(src, oPlain) }, 800, 400)
	stSpaced, stPlain := vSpaced.st, vPlain.st

	bodySp := spanText(stSpaced, "Body text with ")
	codeSp := spanText(stSpaced, "inlineCode")
	headSp := spanText(stSpaced, "Heading")
	plainBodySp := spanText(stPlain, "Body text with ")
	if bodySp == nil || codeSp == nil || headSp == nil || plainBodySp == nil {
		t.Fatalf("missing spans: body=%v code=%v head=%v plainBody=%v", bodySp, codeSp, headSp, plainBodySp)
	}

	rBody, rCode, rHead, rPlain := style.Resolve(bodySp.Style), style.Resolve(codeSp.Style), style.Resolve(headSp.Style), style.Resolve(plainBodySp.Style)
	if want := float32(16 * 0.2); math.Abs(float64(rBody.LetterSpacing()-want)) > 1e-4 {
		t.Errorf("body span spacing = %v, want %v", rBody.LetterSpacing(), want)
	}
	if rCode.LetterSpacing() != 0 {
		t.Errorf("inline code span should disable letter spacing: %v", rCode.LetterSpacing())
	}
	if want := float32(16 * 1.5 * -0.05); math.Abs(float64(rHead.LetterSpacing()-want)) > 1e-4 {
		t.Errorf("heading span spacing = %v, want %v", rHead.LetterSpacing(), want)
	}
	if rPlain.LetterSpacing() != 0 {
		t.Errorf("zero Theme.LetterSpacing should leave span untracked: %v", rPlain.LetterSpacing())
	}

	measureWidth := func(st *viewState) float32 {
		var w float32
		for _, n := range st.elems {
			if n.row == nil || n.row.pass != st.pass || n.row.key.kind != parser.Paragraph {
				continue
			}
			for _, pc := range n.row.para.Pieces {
				for _, sp := range pc.Spans {
					w += st.c.ShapeText(sp.Text, sp.Style, 0).Width
				}
			}
		}
		return w
	}
	bodyWSpaced := measureWidth(stSpaced)
	bodyWPlain := measureWidth(stPlain)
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
	assertCleanTester(t, ttSpaced)
	assertCleanTester(t, ttPlain)
}

func TestTableMeasureAndRenderCellStreaming(t *testing.T) {
	const fade = 300 * time.Millisecond
	text := ui.NewSignal("| Name | Value |\n|---|---|\n| item | 1")
	done := ui.NewSignal(false)

	var lastWidths []float32
	var lastStreaming bool
	var v *ViewElement

	o := &Options{
		Reveal: &Reveal{
			Unit:    ByCharacter,
			CatchUp: time.Millisecond,
			Fade:    fade,
		},
		Block: func(d *parser.Document, i int) bool {
			b := d.Block(i)
			if b.Kind != parser.Table {
				return false
			}
			lastStreaming = StreamingActive()
			lastWidths = make([]float32, len(b.Align))
			ui.Column().Children(func() {
				for r := i + 1; r < b.Next; r = d.Block(r).Next {
					rb := d.Block(r)
					ui.Row().Children(func() {
						k := 0
						for cell := r + 1; cell < rb.Next && k < len(lastWidths); cell = d.Block(cell).Next {
							spec := TableCellSpec{Cell: cell, Header: rb.Header, Align: style.Start}
							w := MeasureCell(spec)
							lastWidths[k] = max(lastWidths[k], w)
							RenderCell(spec)
							k++
						}
					})
				}
			})
			return true
		},
	}

	tt := ui.NewTester(func() { v = Stream(text, done, o) }, 800, 400)

	tt.Advance(20 * time.Millisecond)
	if len(lastWidths) != 2 || lastWidths[1] <= 0 {
		t.Fatalf("initial measured widths invalid: %v", lastWidths)
	}
	if !lastStreaming {
		t.Error("StreamingActive should be true while table is streaming/fading")
	}
	w1 := lastWidths[1]

	for range 25 {
		tt.Advance(20 * time.Millisecond)
	}
	text.Set("| Name | Value |\n|---|---|\n| item | 12345678901234567890 |")
	tt.Frame()
	tt.Advance(20 * time.Millisecond)

	w2 := lastWidths[1]
	if w2 <= w1+30 {
		t.Fatalf("MeasureCell did not re-measure grown streaming cell: w1=%v w2=%v", w1, w2)
	}

	sawFadingCell := false
	for _, n := range v.st.elems {
		if n.row == nil || n.row.pass != v.st.pass || n.row.key.kind != parser.TableCell {
			continue
		}
		for _, pc := range n.row.para.Pieces {
			for _, sp := range pc.Spans {
				col := style.Resolve(sp.Style).TextColor()
				if col.IsSet() && col.A > 0 && col.A < 220 {
					sawFadingCell = true
				}
			}
		}
	}
	if !sawFadingCell {
		t.Error("expected newly streamed table cell spans to fade in via RenderCell")
	}

	done.Set(true)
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
	assertCleanTester(t, tt)
}

func TestStreamingTableHookAvoidsRebuildDuringTrailingStream(t *testing.T) {
	tablePart := "| Key | Val |\n| :--- | ---: |\n| alpha | 10 |\n| beta | 20 |\n\n"
	trailing := "Trailing paragraph streaming token by token after the table is already complete."
	srcSig := ui.NewSignal(tablePart + trailing[:12])
	doneSig := ui.NewSignal(false)

	var tableMounts int
	var lastStreaming bool
	cfg := DefaultStreamTextConfig()
	opts := &Options{
		BlockKinds: BlockKindMask(parser.Table),
		Block: func(d *parser.Document, i int) bool {
			if d.Block(i).Kind != parser.Table {
				return false
			}
			tableMounts++
			lastStreaming = StreamingActive()
			tb := d.Block(i)
			ui.Column().Children(func() {
				for r := i + 1; r < tb.Next; r = d.Block(r).Next {
					rb := d.Block(r)
					ui.Row().Children(func() {
						for cell := r + 1; cell < rb.Next; cell = d.Block(cell).Next {
							spec := TableCellSpec{Cell: cell, Header: rb.Header, Align: style.Start, Wrap: true}
							_ = MeasureCell(spec)
							RenderCell(spec)
						}
					})
				}
			})
			return true
		},
		Reveal: &Reveal{
			Unit:         ByCharacter,
			Direct:       true,
			CompleteTail: true,
			StreamEffect: func() StreamTextConfig { return cfg },
		},
	}

	tt := ui.NewTester(func() {
		StreamFrom(srcSig, doneSig, len(tablePart), opts)
	}, 600, 320)
	defer tt.Close()
	tt.Frame()
	if tableMounts != 1 {
		t.Fatalf("初始挂载应仅构建表格 1 次，实际 %d", tableMounts)
	}

	// 后续正文持续以 16ms 节拍流式追加时，已完成表格绝不得被反复销毁重建。
	for n := 20; n <= len(trailing); n += 12 {
		srcSig.Set(tablePart + trailing[:n])
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	if tableMounts != 1 {
		t.Fatalf("尾部正文流式输出期间不应重建已完成表格，实际 tableMounts=%d", tableMounts)
	}

	doneSig.Set(true)
	for range 40 {
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
	}
	if lastStreaming {
		t.Fatal("流式完全落定后表格钩子的 StreamingActive 应收敛为 false")
	}
	if tableMounts != 2 {
		t.Fatalf("流式落定应仅额外触发 1 次收尾构建，实际 tableMounts=%d", tableMounts)
	}
	assertCleanTester(t, tt)
}
