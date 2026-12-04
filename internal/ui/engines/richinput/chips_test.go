package richinput

import (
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
