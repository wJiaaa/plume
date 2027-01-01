package richinput

import (
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func TestScanAndRenameChipPlaceholders(t *testing.T) {
	chips := []InlineChip{
		{ID: "img-1", Label: "图片 1"},
		{ID: "img-2", Label: "图片 2"},
		{ID: "file-1", Label: "notes.md"},
	}

	// 普通中文方括号与嵌套未匹配括号保留，合法标记按顺序配对且不重复绑定。
	text := "这个【重要】请对比【图片 1】和【a【notes.md】还有【图片 2】再提一次【图片 1】"
	hits := ScanChipPlaceholders(text, chips)
	if len(hits) != 3 {
		t.Fatalf("应命中 3 枚占位符，实际 %d: %+v", len(hits), hits)
	}
	if hits[0].Chip.ID != "img-1" || hits[1].Chip.ID != "file-1" || hits[2].Chip.ID != "img-2" {
		t.Fatalf("占位符匹配顺序异常：%+v", hits)
	}

	// 删除图片 1 并把图片 2 重编为图片 1：多余空格被收敛且不伤及普通中文方括号。
	renamed := renameChipPlaceholders("看 【图片 1】 与 【图片 2】 【重要】", chips[:2], func(id string) (string, bool) {
		if id == "img-1" {
			return "", false
		}
		return "图片 1", true
	})
	if renamed != "看 与 【图片 1】 【重要】" {
		t.Fatalf("重命名并清理空格结果异常：%q", renamed)
	}
}

func TestChipMarkdownRoundTripAndCodeSkip(t *testing.T) {
	st := &State{}
	chips := []InlineChip{
		{ID: "a1", Label: "图片 1", Icon: icons.Image},
		{ID: "a2", Label: "main.go", Icon: icons.FileCode},
	}

	src := "请看 **【图片 1】** 和 `【main.go】` 以及 【main.go】\n```go\n// 【图片 1】\n```"
	var val = src
	st.SyncExternalWithChips(&val, chips, 480, 14, 20.0/14.0)

	ids := st.PresentChipIDs()
	if !slices.Equal(ids, []string{"a1", "a2"}) {
		t.Fatalf("反引号和代码块内的标记不应转芯片，实际芯片 ID=%v", ids)
	}
	// 行内代码中的【main.go】保留原样，正文中的【main.go】被转为芯片，往返序列化后完全一致。
	if got := st.Markdown(); got != src {
		t.Fatalf("Markdown 往返不一致:\ngot:  %q\nwant: %q", got, src)
	}
}

func TestChipTruncationAndBaselineNormalization(t *testing.T) {
	font := s.Of(s.FontSize(14), s.LineHeight(1.0))
	longName := "very_long_quarterly_financial_summary_report_final_v2026_reviewed.xlsx"
	disp, w, _ := truncateChipLabel(longName, 120, font)
	if !strings.HasSuffix(disp, ".xlsx") || !strings.Contains(disp, "…") {
		t.Fatalf("超长文件名应中间截断并保留扩展名，实际 %q", disp)
	}
	if w > 120.5 {
		t.Fatalf("截断后宽度不应超限：w=%v", w)
	}

	// 验证超宽场景下芯片总宽被钳制在可用宽度内，不会触发 MyGo 等比缩扁。
	st := &State{}
	at, _ := st.ensureChipAttachment(InlineChip{ID: "f1", Label: longName, Icon: icons.FileSpreadsheet}, 160, 14, 20.0/14.0)
	if at.Width > 148 {
		t.Fatalf("芯片宽度未按可用宽度钳制：width=%v", at.Width)
	}

	// 验证 normalizeChipObjectSpans 清零内联芯片可能继承的 Link 下划线。
	spans := normalizeChipObjectSpans([]ui.Span{
		{Text: "前"},
		{Text: string(richtext.ObjectReplacement), Style: s.Underline(true)},
		{Text: "后"},
	})
	if s.Resolve(spans[1].Style).Underline() {
		t.Fatal("内联芯片不应绘制下划线")
	}
}

func TestChipTokenBoundaryForMentionAndURL(t *testing.T) {
	obj := string(richtext.ObjectReplacement)
	text := obj + "@main.go" + obj + "https://example.com/a"
	mentions := findMentionByteRanges(text)
	if len(mentions) != 1 || text[mentions[0].StartByte:mentions[0].EndByte] != "@main.go" {
		t.Fatalf("紧贴内联对象后的 @mention 应被正确识别，got=%+v", mentions)
	}
	urls := findURLByteRanges(text)
	if len(urls) != 1 || text[urls[0].StartByte:urls[0].EndByte] != "https://example.com/a" {
		t.Fatalf("紧贴内联对象后的 URL 应被正确识别，got=%+v", urls)
	}
}

func TestChipAtomicEditClickAndClipboard(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0)
	pal := ui.NewSignal(p)
	var (
		st          State
		ed          ui.Element
		value       = ui.NewSignal("对比")
		clickedID   string
		clickedRect ui.Rect
	)
	chips := []InlineChip{
		{ID: "img-1", Label: "图片 1", Icon: icons.Image, IconColor: func(cur theme.Palette) s.Color { return theme.AttachmentKindColor("image", cur) }},
		{ID: "img-2", Label: "图片 2", Icon: icons.Image, IconColor: func(cur theme.Palette) s.Color { return theme.AttachmentKindColor("image", cur) }},
	}

	tt := ui.NewTester(func() {
		View(&st, value, pal, Options{
			Key:          "chip-test",
			Label:        func() string { return "芯片测试框" },
			Ref:          &ed,
			AutoFocus:    true,
			PadTop:       8,
			PadRight:     12,
			PadBottom:    8,
			PadLeft:      12,
			Chips:        func() []InlineChip { return chips },
			ChipsVersion: func() int { return 1 },
			OnChipClick: func(id string, rect ui.Rect) {
				clickedID = id
				clickedRect = rect
			},
		})
	}, 480, 220)
	tt.Frame()
	tt.Frame()

	// 在正文末尾插入 2 枚芯片，应自动在 "对比" 后补前置空格。
	st.SetCaretEnd()
	st.InsertChipsAtCaret(chips, 440, 14, 20.0/14.0, nil)
	tt.Frame()
	tt.Frame()
	if got := value.Peek(); got != "对比 【图片 1】【图片 2】" {
		t.Fatalf("插入芯片后 Markdown 异常：%q", got)
	}
	if len(st.drawnChips) != 2 {
		t.Fatalf("应绘制 2 枚芯片矩形，实际 %d", len(st.drawnChips))
	}

	// 左键单击第 1 枚芯片（不按 Cmd），应直接触发 OnChipClick。
	r0 := st.drawnChips[0].Rect
	tt.ClickAt(ui.Point{X: r0.X + r0.W/2, Y: r0.Y + r0.H/2})
	tt.Frame()
	if clickedID != "img-1" || clickedRect.W <= 0 {
		t.Fatalf("左键单击芯片未命中：id=%q rect=%+v", clickedID, clickedRect)
	}

	// 全选并复制，验证剪贴板纯文本完整保留【图片 1】【图片 2】而非被清空。
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(ui.Cmd, ui.KeyC)
	tt.Frame()
	clip := tt.ClipboardData()
	plainBytes, err := clip.Read(transfer.Text)
	if err != nil || string(plainBytes) != "对比 【图片 1】【图片 2】" {
		t.Fatalf("复制含芯片文本时纯文本剪贴板异常：err=%v text=%q", err, string(plainBytes))
	}

	// 光标移到末尾，按 1 次 Backspace 应整枚删掉【图片 2】，绝不残留半个方括号。
	st.SetCaretEnd()
	tt.Frame()
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if got := value.Peek(); got != "对比 【图片 1】" {
		t.Fatalf("单次退格应整枚删掉图片 2，实际 %q", got)
	}
	if !slices.Equal(st.PresentChipIDs(), []string{"img-1"}) {
		t.Fatalf("退格后剩余芯片 ID 异常：%v", st.PresentChipIDs())
	}

	// 验证 SyncChipsInDoc 原地改名零额外撤销步，且 1 次 Cmd+Z 即可恢复被删的图片 2。
	renamed := []InlineChip{{ID: "img-1", Label: "Image 1", Icon: icons.Image}}
	st.SyncChipsInDoc(renamed, false, 440, 14, 20.0/14.0, nil)
	tt.Frame()
	if got := value.Peek(); got != "对比 【Image 1】" {
		t.Fatalf("原地改名未写回 Markdown：%q", got)
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if !slices.Equal(st.PresentChipIDs(), []string{"img-1", "img-2"}) {
		t.Fatalf("单次 Cmd+Z 应立刻恢复两枚芯片，实际 %v", st.PresentChipIDs())
	}
	assertCleanReactive(t, tt)
}

func TestQuoteStyleChipTailTruncateTokenCopyAndUndo(t *testing.T) {
	p := theme.Compute(true, theme.AccentBlue, 0)
	pal := ui.NewSignal(p)
	var (
		st          State
		ed          ui.Element
		value       = ui.NewSignal("测试")
		clickedID   string
		clickedRect ui.Rect
	)
	q1 := InlineChip{
		ID:       "quote:q-1",
		Label:    "【重要】临时副本中还原这两处后，阶段 1 静态门禁已全部…",
		Token:    "quote:q-1",
		CopyText: "“【重要】临时副本中还原这两处后，阶段 1 静态门禁已全部通过。”",
		Style:    ChipStyleQuote,
		Icon:     icons.QuoteOpen,
	}
	q2 := InlineChip{
		ID:       "quote:q-2",
		Label:    "在干净的临时 worktree 中跑 make c…",
		Token:    "quote:q-2",
		CopyText: "“在干净的临时 worktree 中跑 make check”",
		Style:    ChipStyleQuote,
		Icon:     icons.QuoteOpen,
	}

	// 验证尾截断保留前缀而非像文件名那样中间截断扩展名。
	font := s.Of(s.FontSize(14), s.LineHeight(1.0))
	disp, tw, _ := truncateChipLabelEnd("在干净的临时 worktree 中跑 view.go 检查", 120, font)
	if !strings.HasSuffix(disp, "…") || strings.Contains(disp, ".go") {
		t.Fatalf("引文芯片应做尾部截断而非保留尾部扩展名，实际 %q", disp)
	}
	if tw > 120.5 {
		t.Fatalf("引文尾截断后宽度超限：w=%v", tw)
	}

	chips := []InlineChip{q1, q2}
	tt := ui.NewTester(func() {
		View(&st, value, pal, Options{
			Key:          "quote-chip-test",
			Label:        func() string { return "引文测试框" },
			Ref:          &ed,
			AutoFocus:    true,
			PadTop:       10,
			PadRight:     16,
			PadBottom:    10,
			PadLeft:      16,
			Chips:        func() []InlineChip { return chips },
			ChipsVersion: func() int { return 1 },
			OnChipClick: func(id string, rect ui.Rect) {
				clickedID = id
				clickedRect = rect
			},
		})
	}, 720, 180)
	tt.Frame()
	tt.Frame()

	// 在“测试”后插入引文 1，再输入“测试完全”，再插入引文 2。
	st.SetCaretEnd()
	st.InsertChipsAtCaret([]InlineChip{q1}, 680, 14, 20.0/14.0, nil)
	tt.Frame()
	if got := value.Peek(); got != "测试 【quote:q-1】" {
		t.Fatalf("插入引文 1 后 Markdown 异常：%q", got)
	}
	for _, r := range "测试完全" {
		tt.Type(string(r))
	}
	tt.Frame()
	st.InsertChipsAtCaret([]InlineChip{q2}, 680, 14, 20.0/14.0, nil)
	tt.Frame()
	tt.Frame()

	if got := value.Peek(); got != "测试 【quote:q-1】测试完全 【quote:q-2】" {
		t.Fatalf("双引文混排 Markdown 异常：%q", got)
	}
	if len(st.drawnChips) != 2 {
		t.Fatalf("应绘制 2 枚行内引文芯片，实际 %d", len(st.drawnChips))
	}

	// 验证点击第 1 枚引文芯片命中回调。
	r0 := st.ChipRect("quote:q-1")
	tt.ClickAt(ui.Point{X: r0.X + r0.W/2, Y: r0.Y + r0.H/2})
	tt.Frame()
	if clickedID != "quote:q-1" || clickedRect.W <= 0 {
		t.Fatalf("点击行内引文芯片未触发回调：id=%q rect=%+v", clickedID, clickedRect)
	}

	// 验证复制选区时外拷纯文本使用 CopyText 而非内部【quote:q-1】占位符。
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(ui.Cmd, ui.KeyC)
	tt.Frame()
	plainBytes, err := tt.ClipboardData().Read(transfer.Text)
	if err != nil || strings.Contains(string(plainBytes), "quote:q-1") || !strings.Contains(string(plainBytes), "阶段 1 静态门禁") {
		t.Fatalf("复制含引文芯片选区应输出可读引文：err=%v plain=%q", err, string(plainBytes))
	}

	// 验证包含【重要】的引文芯片通过内部 Token 往返解析零破损。
	var roundTrip State
	valCopy := value.Peek()
	roundTrip.SyncExternalWithChips(&valCopy, chips, 680, 14, 20.0/14.0)
	if !slices.Equal(roundTrip.PresentChipIDs(), []string{"quote:q-1", "quote:q-2"}) {
		t.Fatalf("含【】字符的引文往返解析失败，got=%v", roundTrip.PresentChipIDs())
	}
	assertCleanReactive(t, tt)
}

func TestInlineChipsZeroBaselineAndHeightShift(t *testing.T) {
	// 1. 排版层硬断言：多字号下插入文件芯片或引文芯片，整行行高与基线偏移必须严格为 0。
	for _, fs := range []float32{13, 14, 15, 16, 18} {
		lh := float32(20.0 / 14.0)
		font := s.Of(s.FontSize(fs), s.LineHeight(lh))
		plain := ui.ShapeRichText([]ui.Span{{Text: "c 嗯问问", Style: s.FontSize(fs)}}, font, 520)
		pl := plain.Lines[0]

		for _, cs := range []ChipStyle{ChipStylePill, ChipStyleQuote} {
			var st State
			ch := InlineChip{ID: "c1", Label: "Clash.yaml", Style: cs, Icon: icons.FileCode}
			at, _ := st.ensureChipAttachment(ch, 520, fs, lh)
			spans := normalizeChipObjectSpans([]ui.Span{
				{Text: "c 嗯问问 ", Style: s.FontSize(fs)},
				{Text: string(richtext.ObjectReplacement), ObjectWidth: at.Width, ObjectHeight: at.Height, Style: s.FontSize(fs)},
			})
			withChip := ui.ShapeRichText(spans, font, 520)
			wl := withChip.Lines[0]
			if math.Abs(float64(wl.Height-pl.Height)) > 0.001 {
				t.Fatalf("fs=%.0f style=%d 插入芯片导致行高变化：plain=%.4f withChip=%.4f", fs, cs, pl.Height, wl.Height)
			}
			if math.Abs(float64(wl.Baseline-pl.Baseline)) > 0.001 {
				t.Fatalf("fs=%.0f style=%d 插入芯片导致基线抖动：plain=%.4f withChip=%.4f", fs, cs, pl.Baseline, wl.Baseline)
			}
		}
	}

	// 2. 真实 View 渲染断言：纯文本 -> 插入文件芯片 -> 插入引文芯片 -> 全部删回纯文本，
	// 编辑器 ContentHeight 与左侧正文“c 嗯问问”像素 Y 坐标保持 0px 漂移。
	p := theme.Compute(true, theme.AccentBlue, 0)
	pal := ui.NewSignal(p)
	var (
		st    State
		ed    ui.Element
		value = ui.NewSignal("c 嗯问问")
	)
	fileChip := InlineChip{
		ID:        "att-1",
		Label:     "Clash.yaml",
		Style:     ChipStylePill,
		Icon:      icons.FileCode,
		IconColor: func(cur theme.Palette) s.Color { return cur.Warning },
	}
	quoteChip := InlineChip{ID: "quote:q-1", Label: "第 35 行写 shell 含 bus_wire…", Token: "quote:q-1", Style: ChipStyleQuote, Icon: icons.QuoteOpen}
	chips := []InlineChip{fileChip, quoteChip}

	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Float)).Children(func() {
			View(&st, value, pal, Options{
				Key:          "zero-shift-test",
				Label:        func() string { return "基线测试框" },
				Ref:          &ed,
				AutoFocus:    true,
				FontSize:     14,
				LineHeight:   20.0 / 14.0,
				MinLines:     2,
				MaxLines:     8,
				PadTop:       12,
				PadRight:     16,
				PadBottom:    12,
				PadLeft:      16,
				Chips:        func() []InlineChip { return chips },
				ChipsVersion: func() int { return 1 },
			})
		})
	}, 520, 120)
	settle := func() {
		for range 3 {
			tt.Frame()
		}
	}
	settle()
	baseH, ok := st.EnsureDoc().ContentHeight()
	if !ok {
		t.Fatal("首帧后应获得有效 ContentHeight")
	}
	textYBounds := func() (int, int) {
		img := tt.Image()
		b := img.Bounds()
		minY, maxY := b.Max.Y, b.Min.Y
		for y := b.Min.Y; y < min(b.Max.Y, 44); y++ {
			for x := 16; x < 54; x++ {
				px := img.RGBAAt(x, y)
				if int(px.R)+int(px.G)+int(px.B) > 260 {
					if y < minY {
						minY = y
					}
					if y > maxY {
						maxY = y
					}
				}
			}
		}
		return minY, maxY
	}
	plainMinY, plainMaxY := textYBounds()
	if plainMinY >= plainMaxY {
		t.Fatalf("未能采样到纯文本正文像素：(%d,%d)", plainMinY, plainMaxY)
	}

	saveSnap := func(name string) {
		dir := os.Getenv("PLUME_CHIP_ALIGN_DIR")
		if dir == "" {
			return
		}
		_ = os.MkdirAll(dir, 0o755)
		if f, err := os.Create(filepath.Join(dir, name)); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
	}
	saveSnap("01-plain.png")

	st.SetCaretEnd()
	st.InsertChipsAtCaret([]InlineChip{fileChip}, 488, 14, 20.0/14.0, nil)
	settle()
	fileH, _ := st.EnsureDoc().ContentHeight()
	fileMinY, fileMaxY := textYBounds()
	saveSnap("02-file-chip.png")
	if math.Abs(float64(fileH-baseH)) > 0.001 || fileMinY != plainMinY || fileMaxY != plainMaxY {
		t.Fatalf("插入文件芯片引起高度或文字 Y 偏移：H %.3f->%.3f, Y (%d,%d)->(%d,%d)", baseH, fileH, plainMinY, plainMaxY, fileMinY, fileMaxY)
	}

	st.InsertChipsAtCaret([]InlineChip{quoteChip}, 488, 14, 20.0/14.0, nil)
	settle()
	quoteH, _ := st.EnsureDoc().ContentHeight()
	quoteMinY, quoteMaxY := textYBounds()
	saveSnap("03-file-and-quote.png")
	if math.Abs(float64(quoteH-baseH)) > 0.001 || quoteMinY != plainMinY || quoteMaxY != plainMaxY {
		t.Fatalf("插入引文芯片引起高度或文字 Y 偏移：H %.3f->%.3f, Y (%d,%d)->(%d,%d)", baseH, quoteH, plainMinY, plainMaxY, quoteMinY, quoteMaxY)
	}

	// 退格删除两枚芯片回到纯文本，高度与正文 Y 坐标依然零变化。
	tt.Key(0, ui.KeyBackspace)
	tt.Key(0, ui.KeyBackspace)
	settle()
	backH, _ := st.EnsureDoc().ContentHeight()
	backMinY, backMaxY := textYBounds()
	if math.Abs(float64(backH-baseH)) > 0.001 || backMinY != plainMinY || backMaxY != plainMaxY {
		t.Fatalf("删除芯片回到纯文本引起高度或文字 Y 偏移：H %.3f->%.3f, Y (%d,%d)->(%d,%d)", baseH, backH, plainMinY, plainMaxY, backMinY, backMaxY)
	}
	assertCleanReactive(t, tt)
}

func TestRichInputChipIconFollowsZeroRebuildThemeSwitch(t *testing.T) {
	lightPal := theme.Compute(false, theme.AccentBlue, 0)
	darkPal := theme.Compute(true, theme.AccentBlue, 0)
	palSig := ui.NewSignal(lightPal)
	var st State
	value := ui.NewSignal("【main.go】检查这段代码")
	chips := []InlineChip{
		{
			ID:        "f1",
			Label:     "main.go",
			Style:     ChipStylePill,
			Icon:      icons.FileCode,
			IconColor: func(cur theme.Palette) s.Color { return theme.FileExtColor(".go", cur) },
		},
	}

	tt := ui.NewTester(func() {
		theme.Bind(palSig)
		ui.Box().Style(
			s.Width(s.Fill), s.Height(s.Fill),
			s.Background(theme.ColorOf(palSig, func(cur theme.Palette) s.Color { return cur.Float })),
		).Children(func() {
			View(&st, value, palSig, Options{
				Key:          "chip-theme-test",
				Label:        func() string { return "主题芯片测试框" },
				FontSize:     14,
				LineHeight:   20.0 / 14.0,
				MinLines:     2,
				MaxLines:     4,
				PadTop:       12,
				PadRight:     16,
				PadBottom:    12,
				PadLeft:      16,
				Chips:        func() []InlineChip { return chips },
				ChipsVersion: func() int { return 1 },
			})
		})
	}, 420, 100)
	defer tt.Close()
	tt.Frame()

	chipRect := st.ChipRect("f1")
	if chipRect.W <= 0 || chipRect.H <= 0 {
		t.Fatalf("首次挂载后未记录到芯片绘制区域：%#v", chipRect)
	}

	// 不变更 ChipsVersion、不重建输入框，仅切至深色模式，验证芯片图标色与芯片文字均刷新为深色色板。
	palSig.Set(darkPal)
	tt.SetDark(true)
	tt.Frame()

	img := tt.Image()
	b := img.Bounds()
	iconPx, textPx := 0, 0
	for y := max(b.Min.Y, int(chipRect.Y)); y < min(b.Max.Y, int(chipRect.Y+chipRect.H)); y++ {
		for x := max(b.Min.X, int(chipRect.X)); x < min(b.Max.X, int(chipRect.X+chipRect.W)); x++ {
			px := img.RGBAAt(x, y)
			if x < int(chipRect.X+24) && px.G >= 150 && px.B >= 165 && int(px.B)-int(px.R) >= 40 {
				iconPx++
			}
			if x >= int(chipRect.X+20) && px.R >= 160 && px.G >= 160 && px.B >= 160 &&
				math.Abs(float64(int(px.R)-int(px.G))) <= 12 &&
				math.Abs(float64(int(px.G)-int(px.B))) <= 12 {
				textPx++
			}
		}
	}
	if iconPx < 8 {
		t.Fatalf("零重建切深色后输入框芯片图标未刷新为深色青蓝：iconPx=%d chipRect=%+v", iconPx, chipRect)
	}
	if textPx < 12 {
		t.Fatalf("零重建切深色后输入框芯片文字未刷新为亮色：textPx=%d chipRect=%+v", textPx, chipRect)
	}
	assertCleanReactive(t, tt)
}

func TestRawTokenSessionChipsRoundTripAutocompleteAndMaterialize(t *testing.T) {
	sid := "11111111-2222-4333-8444-555555555555"
	sessChip := InlineChip{
		ID:           "session:" + sid,
		Label:        "排查脚本执行环境差异",
		RawToken:     "@session:" + sid,
		CopyText:     "@session:" + sid,
		Icon:         icons.MessagesSquare,
		TruncateTail: true,
	}

	// 1. Markdown 解析与往返：代码围栏、行内代码与转义外的重复 RawToken 全部芯片化并原样写回，不套【…】。
	var st State
	src := "参考 @session:" + sid + " 与重复 @session:" + sid + "，跳过 `@session:" + sid + "` 与 \\@session:" + sid + "\n```\n@session:" + sid + "\n```"
	val := src
	st.SyncExternalWithChips(&val, []InlineChip{sessChip}, 480, 14, 20.0/14.0)
	if got := st.PresentChipIDs(); !slices.Equal(got, []string{"session:" + sid, "session:" + sid}) {
		t.Fatalf("正文两处合法会话引用应全部转为芯片且跳过代码/转义，got=%v", got)
	}
	if got := st.Markdown(); got != src {
		t.Fatalf("RawToken 芯片 Markdown 往返应完全无损:\ngot:  %q\nwant: %q", got, src)
	}
	// SyncChipsInDoc 刷新标题时不应对可复用的 RawToken 芯片做去重降级。
	renamed := sessChip
	renamed.Label = "重命名后的会话标题"
	if !st.SyncChipsInDoc([]InlineChip{renamed}, false, 480, 14, 20.0/14.0, &val) {
		t.Fatal("会话改名后 SyncChipsInDoc 应报告视觉变更")
	}
	if got := st.PresentChipIDs(); len(got) != 2 {
		t.Fatalf("可复用 RawToken 芯片刷新后不应被去重降级，got=%v", got)
	}

	// 2. 自动补全原位替换为芯片 + 退格整块删除 + RemoveChipsByID。
	var stAc State
	acVal := "请看 @排查"
	stAc.SyncExternal(&acVal)
	stAc.ReplacePlainRangeWithChip(3, 6, sessChip, true, 480, 14, 20.0/14.0, &acVal)
	if acVal != "请看 @session:"+sid+" " {
		t.Fatalf("补全落位后序列化值应为原样 @session:<id> + 空格，got=%q", acVal)
	}
	if got := stAc.PresentChipIDs(); !slices.Equal(got, []string{"session:" + sid}) {
		t.Fatalf("补全落位后应存在 1 枚会话芯片，got=%v", got)
	}
	if !stAc.RemoveChipsByID("session:"+sid, &acVal) {
		t.Fatal("RemoveChipsByID 应删除已插入的会话芯片")
	}
	if acVal != "请看" || len(stAc.PresentChipIDs()) != 0 {
		t.Fatalf("删除芯片后应收敛孤立空格并清空芯片，val=%q ids=%v", acVal, stAc.PresentChipIDs())
	}

	// 3. 粘贴纯文本 @session:<id> 后通过 MaterializeRawTokenChipsInDoc 原地芯片化并保持末尾光标。
	var stPaste State
	pasteVal := "查看 @session:" + sid + " 的原因"
	stPaste.SyncExternal(&pasteVal)
	stPaste.SetCaretEnd()
	if !stPaste.MaterializeRawTokenChipsInDoc([]InlineChip{sessChip}, 480, 14, 20.0/14.0, &pasteVal) {
		t.Fatal("MaterializeRawTokenChipsInDoc 应将粘贴的 @session:<id> 转为芯片")
	}
	if pasteVal != "查看 @session:"+sid+" 的原因" {
		t.Fatalf("原地芯片化不应改变序列化文本，got=%q", pasteVal)
	}
	if got := stPaste.PresentChipIDs(); !slices.Equal(got, []string{"session:" + sid}) {
		t.Fatalf("原地芯片化后应包含目标芯片，got=%v", got)
	}
	plainCopy := chipAwarePlainText(stPaste.EnsureDoc().Text())
	if plainCopy != "查看 @session:"+sid+" 的原因" {
		t.Fatalf("复制含 RawToken 芯片选区应还原为 @session:<id>，got=%q", plainCopy)
	}
}

func TestDuplicateChipIDTracksIndependentRectsAndClipsHitArea(t *testing.T) {
	var st State
	r1 := ui.Rect{X: 20, Y: 20, W: 60, H: 20}
	r2 := ui.Rect{X: 120, Y: 20, W: 60, H: 20}

	// 同 ID 两枚芯片实例均应保留各自矩形；新一轮绘制前 beginChipPaintPass 清空上帧残留。
	st.beginChipPaintPass()
	st.upsertDrawnChip("dup-1", r1)
	st.upsertDrawnChip("dup-1", r2)
	if len(st.drawnChips) != 2 {
		t.Fatalf("同 ID 不同矩形芯片应分别保留，got=%d", len(st.drawnChips))
	}
	id1, hit1, ok1 := st.hitChipAtWindowPoint(40, 30)
	id2, hit2, ok2 := st.hitChipAtWindowPoint(140, 30)
	if !ok1 || !ok2 || id1 != "dup-1" || id2 != "dup-1" || hit1 != r1 || hit2 != r2 {
		t.Fatalf("两枚同 ID 芯片应按各自矩形独立命中：hit1=(%v,%q,%+v) hit2=(%v,%q,%+v)", ok1, id1, hit1, ok2, id2, hit2)
	}

	// 编辑器挂载后，位于容器可见范围之外的芯片坐标不得被误命中。
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(theme.Compute(false, theme.AccentBlue, 0.5)))
		sig := ui.NewSignal("hello")
		ui.Box().Style(s.Width(100), s.Height(40)).Children(func() {
			View(&st, sig, theme.Reader(), Options{})
		})
	}, 240, 120)
	defer tt.Close()
	tt.Frame()
	st.beginChipPaintPass()
	st.upsertDrawnChip("out-1", ui.Rect{X: 150, Y: 10, W: 60, H: 20})
	if _, _, ok := st.hitChipAtWindowPoint(170, 20); ok {
		t.Fatal("落在编辑器可视区域外的芯片矩形不应被命中")
	}
}

func TestCopyDraftFromIsolatesDocumentPointerAndSelection(t *testing.T) {
	var src, dst State
	srcText := "源窗格草稿内容"
	src.SyncExternal(&srcText)
	src.EnsureDoc().SetSelection(2, 5)
	dstText := "旧草稿"
	dst.SyncExternal(&dstText)
	origDstDoc := dst.EnsureDoc()

	dst.CopyDraftFrom(&src)
	if dst.EnsureDoc() != origDstDoc {
		t.Fatal("CopyDraftFrom 应复用目标既有 Doc 指针而非替换指针")
	}
	if dst.EnsureDoc() == src.EnsureDoc() {
		t.Fatal("CopyDraftFrom 不得使源与目标共享同一 Doc 实例")
	}
	if got := dst.PlainText(); got != srcText {
		t.Fatalf("CopyDraftFrom 后目标正文不符：got=%q want=%q", got, srcText)
	}
	a, c := dst.EnsureDoc().Selection()
	if a != 2 || c != 5 {
		t.Fatalf("CopyDraftFrom 应同步选区：got=(%d,%d) want=(2,5)", a, c)
	}

	// 修改目标文档不得反向污染源文档。
	dst.EnsureDoc().SetText(richtext.TextOf(richtext.Paragraph{Runs: []richtext.Run{{Text: "仅目标改动"}}}))
	if got := src.PlainText(); got != srcText {
		t.Fatalf("修改目标文档后源文档被意外污染：got=%q want=%q", got, srcText)
	}
}
