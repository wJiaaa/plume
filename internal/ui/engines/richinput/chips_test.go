package richinput

import (
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
	renamed := RenameChipPlaceholders("看 【图片 1】 与 【图片 2】 【重要】", chips[:2], func(id string) (string, bool) {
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
	font := ui.Font{Size: 14, LineHeight: 1.0}
	longName := "very_long_quarterly_financial_summary_report_final_v2026_reviewed.xlsx"
	disp, _, w, _ := TruncateChipLabel(longName, 120, font)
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

	// 验证 normalizeChipObjectSpans 清零 Link 下划线并按约 78/22 分配基线上下高度。
	spans := normalizeChipObjectSpans([]ui.Span{
		{Text: "前"},
		{Text: string(richtext.ObjectReplacement), ObjectWidth: 80, ObjectHeight: 18, Underline: true},
		{Text: "后"},
	})
	if spans[1].Underline {
		t.Fatal("内联芯片不应绘制下划线")
	}
	if spans[1].ObjectDescent <= 0 || spans[1].ObjectHeight <= 0 || spans[1].ObjectHeight+spans[1].ObjectDescent != 18 {
		t.Fatalf("基线分配异常：h=%v d=%v", spans[1].ObjectHeight, spans[1].ObjectDescent)
	}
}

func TestChipTokenBoundaryForMentionAndURL(t *testing.T) {
	obj := string(richtext.ObjectReplacement)
	text := obj + "@main.go" + obj + "https://example.com/a"
	mentions := FindMentionByteRanges(text)
	if len(mentions) != 1 || text[mentions[0].StartByte:mentions[0].EndByte] != "@main.go" {
		t.Fatalf("紧贴内联对象后的 @mention 应被正确识别，got=%+v", mentions)
	}
	urls := FindURLByteRanges(text)
	if len(urls) != 1 || text[urls[0].StartByte:urls[0].EndByte] != "https://example.com/a" {
		t.Fatalf("紧贴内联对象后的 URL 应被正确识别，got=%+v", urls)
	}
}

func TestChipAtomicEditClickAndClipboard(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0)
	var (
		st          State
		handle      ui.Handle
		value       = "对比"
		clickedID   string
		clickedRect ui.Rect
	)
	chips := []InlineChip{
		{ID: "img-1", Label: "图片 1", Icon: icons.Image, IconColor: theme.AttachmentKindColor("image", p)},
		{ID: "img-2", Label: "图片 2", Icon: icons.Image, IconColor: theme.AttachmentKindColor("image", p)},
	}

	tt := ui.NewTester(func(c *ui.Context) {
		View(c, &st, &value, p, Options{
			Key:          "chip-test",
			Label:        "芯片测试框",
			Handle:       &handle,
			AutoFocus:    true,
			PadTop:       8,
			PadRight:     12,
			PadBottom:    8,
			PadLeft:      12,
			Chips:        chips,
			ChipsVersion: 1,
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
	st.InsertChipsAtCaret(chips, 440, 14, 20.0/14.0, &value)
	tt.Frame()
	tt.Frame()
	if value != "对比 【图片 1】【图片 2】" {
		t.Fatalf("插入芯片后 Markdown 异常：%q", value)
	}
	if len(st.drawnChips) != 2 {
		t.Fatalf("应绘制 2 枚芯片矩形，实际 %d", len(st.drawnChips))
	}

	// 左键单击第 1 枚芯片（不按 Cmd），应直接触发 OnChipClick。
	r0 := st.drawnChips[0].Rect
	tt.ClickAt(r0.X+r0.W/2, r0.Y+r0.H/2)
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
	st.SyncExternalWithChips(&value, chips, 440, 14, 20.0/14.0)
	if value != "对比 【图片 1】" {
		t.Fatalf("单次退格应整枚删掉图片 2，实际 %q", value)
	}
	if !slices.Equal(st.PresentChipIDs(), []string{"img-1"}) {
		t.Fatalf("退格后剩余芯片 ID 异常：%v", st.PresentChipIDs())
	}

	// 验证 SyncChipsInDoc 原地改名零额外撤销步，且 1 次 Cmd+Z 即可恢复被删的图片 2。
	renamed := []InlineChip{{ID: "img-1", Label: "Image 1", Icon: icons.Image}}
	st.SyncChipsInDoc(renamed, false, 440, 14, 20.0/14.0, &value)
	if value != "对比 【Image 1】" {
		t.Fatalf("原地改名未写回 Markdown：%q", value)
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	st.SyncExternalWithChips(&value, chips, 440, 14, 20.0/14.0)
	if !slices.Equal(st.PresentChipIDs(), []string{"img-1", "img-2"}) {
		t.Fatalf("单次 Cmd+Z 应立刻恢复两枚芯片，实际 %v", st.PresentChipIDs())
	}
}

func TestQuoteStyleChipTailTruncateTokenCopyAndUndo(t *testing.T) {
	p := theme.Compute(true, theme.AccentBlue, 0)
	var (
		st          State
		handle      ui.Handle
		value       = "测试"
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
	font := ui.Font{Size: 14, LineHeight: 1.0}
	disp, _, tw, _ := TruncateChipLabelEnd("在干净的临时 worktree 中跑 view.go 检查", 120, font)
	if !strings.HasSuffix(disp, "…") || strings.Contains(disp, ".go") {
		t.Fatalf("引文芯片应做尾部截断而非保留尾部扩展名，实际 %q", disp)
	}
	if tw > 120.5 {
		t.Fatalf("引文尾截断后宽度超限：w=%v", tw)
	}

	chips := []InlineChip{q1, q2}
	tt := ui.NewTester(func(c *ui.Context) {
		View(c, &st, &value, p, Options{
			Key:          "quote-chip-test",
			Label:        "引文测试框",
			Handle:       &handle,
			AutoFocus:    true,
			PadTop:       10,
			PadRight:     16,
			PadBottom:    10,
			PadLeft:      16,
			Chips:        chips,
			ChipsVersion: 1,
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
	st.InsertChipsAtCaret([]InlineChip{q1}, 680, 14, 20.0/14.0, &value)
	tt.Frame()
	if value != "测试 【quote:q-1】" {
		t.Fatalf("插入引文 1 后 Markdown 异常：%q", value)
	}
	for _, r := range "测试完全" {
		tt.Type(string(r))
	}
	tt.Frame()
	st.SyncExternalWithChips(&value, chips, 680, 14, 20.0/14.0)
	st.InsertChipsAtCaret([]InlineChip{q2}, 680, 14, 20.0/14.0, &value)
	tt.Frame()
	tt.Frame()

	if value != "测试 【quote:q-1】测试完全 【quote:q-2】" {
		t.Fatalf("双引文混排 Markdown 异常：%q", value)
	}
	if len(st.drawnChips) != 2 {
		t.Fatalf("应绘制 2 枚行内引文芯片，实际 %d", len(st.drawnChips))
	}

	// 验证点击第 1 枚引文芯片命中回调。
	r0 := st.ChipRect("quote:q-1")
	tt.ClickAt(r0.X+r0.W/2, r0.Y+r0.H/2)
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
	valCopy := value
	roundTrip.SyncExternalWithChips(&valCopy, chips, 680, 14, 20.0/14.0)
	if !slices.Equal(roundTrip.PresentChipIDs(), []string{"quote:q-1", "quote:q-2"}) {
		t.Fatalf("含【】字符的引文往返解析失败，got=%v", roundTrip.PresentChipIDs())
	}
}

func TestInlineChipsZeroBaselineAndHeightShift(t *testing.T) {
	// 1. 排版层硬断言：多字号下插入文件芯片或引文芯片，整行行高与基线偏移必须严格为 0。
	for _, fs := range []float32{13, 14, 15, 16, 18} {
		lh := float32(20.0 / 14.0)
		font := ui.Font{Size: fs, LineHeight: lh}
		plain := ui.ShapeRichText([]ui.Span{{Text: "c 嗯问问", Size: fs}}, font, 520)
		pl := plain.Lines()[0]

		for _, style := range []ChipStyle{ChipStylePill, ChipStyleQuote} {
			var st State
			ch := InlineChip{ID: "c1", Label: "Clash.yaml", Style: style, Icon: icons.FileCode}
			at, _ := st.ensureChipAttachment(ch, 520, fs, lh)
			spans := normalizeChipObjectSpans([]ui.Span{
				{Text: "c 嗯问问 ", Size: fs},
				{Text: string(richtext.ObjectReplacement), Size: fs, ObjectWidth: at.Width, ObjectHeight: at.Height},
			})
			withChip := ui.ShapeRichText(spans, font, 520)
			wl := withChip.Lines()[0]
			if math.Abs(float64(wl.Rect.H-pl.Rect.H)) > 0.001 {
				t.Fatalf("fs=%.0f style=%d 插入芯片导致行高变化：plain=%.4f withChip=%.4f", fs, style, pl.Rect.H, wl.Rect.H)
			}
			if math.Abs(float64(wl.Baseline-pl.Baseline)) > 0.001 {
				t.Fatalf("fs=%.0f style=%d 插入芯片导致基线抖动：plain=%.4f withChip=%.4f", fs, style, pl.Baseline, wl.Baseline)
			}
		}
	}

	// 2. 真实 View 渲染断言：纯文本 -> 插入文件芯片 -> 插入引文芯片 -> 全部删回纯文本，
	// 编辑器 ContentHeight 与左侧正文“c 嗯问问”像素 Y 坐标保持 0px 漂移。
	p := theme.Compute(true, theme.AccentBlue, 0)
	var (
		st     State
		handle ui.Handle
		value  = "c 嗯问问"
	)
	fileChip := InlineChip{ID: "att-1", Label: "Clash.yaml", Style: ChipStylePill, Icon: icons.FileCode, IconColor: p.Warning}
	quoteChip := InlineChip{ID: "quote:q-1", Label: "第 35 行写 shell 含 bus_wire…", Token: "quote:q-1", Style: ChipStyleQuote, Icon: icons.QuoteOpen}
	chips := []InlineChip{fileChip, quoteChip}

	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Fill().Background(p.Float).Children(func() {
			View(c, &st, &value, p, Options{
				Key:          "zero-shift-test",
				Label:        "基线测试框",
				Handle:       &handle,
				AutoFocus:    true,
				FontSize:     14,
				LineHeight:   20.0 / 14.0,
				MinLines:     2,
				MaxLines:     8,
				PadTop:       12,
				PadRight:     16,
				PadBottom:    12,
				PadLeft:      16,
				Chips:        chips,
				ChipsVersion: 1,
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
	st.InsertChipsAtCaret([]InlineChip{fileChip}, 488, 14, 20.0/14.0, &value)
	settle()
	fileH, _ := st.EnsureDoc().ContentHeight()
	fileMinY, fileMaxY := textYBounds()
	saveSnap("02-file-chip.png")
	if math.Abs(float64(fileH-baseH)) > 0.001 || fileMinY != plainMinY || fileMaxY != plainMaxY {
		t.Fatalf("插入文件芯片引起高度或文字 Y 偏移：H %.3f->%.3f, Y (%d,%d)->(%d,%d)", baseH, fileH, plainMinY, plainMaxY, fileMinY, fileMaxY)
	}

	st.InsertChipsAtCaret([]InlineChip{quoteChip}, 488, 14, 20.0/14.0, &value)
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
}
