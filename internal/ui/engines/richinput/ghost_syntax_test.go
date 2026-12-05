package richinput

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestGhostSuggestionDisplayAndTabAccept(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	st := &State{}
	val := ""
	var handle ui.Handle

	tt := ui.NewTester(func(c *ui.Context) {
		View(c, st, &val, p, Options{
			Key:             "ghost-test",
			Placeholder:     "默认占位",
			GhostSuggestion: "运行测试并汇报差异",
			GhostHint:       "Tab 填入",
			Handle:          &handle,
			AutoFocus:       true,
			PadTop:          12,
			PadLeft:         16,
			PadRight:        16,
			PadBottom:       12,
		})
	}, 600, 200)
	tt.Frame()

	if !tt.HasText("运行测试并汇报差异") || !tt.HasText("Tab 填入") {
		t.Fatalf("expected ghost suggestion and Tab badge in %q", tt.Texts())
	}

	// 按 Tab 一键填入幽灵建议
	tt.Key(0, ui.KeyTab)
	tt.Frame()

	if val != "运行测试并汇报差异" {
		t.Fatalf("after Tab val=%q, want %q", val, "运行测试并汇报差异")
	}
	if tt.HasText("Tab 填入") {
		t.Fatalf("ghost hint should disappear once filled, texts=%q", tt.Texts())
	}
}

func TestActiveMarkdownSyntaxHintPreservesChineseIME(t *testing.T) {
	st := &State{}
	val := "## 标题内容\n\n包含 **中文加粗** 与 `code`"
	st.SetMarkdown(val, &val)

	// 光标位于第 0 段标题内
	st.SetCaret(2)
	if hint := ActiveMarkdownSyntaxHint(st.EnsureDoc()); hint != "##" {
		t.Fatalf("heading caret hint = %q, want %q", hint, "##")
	}

	// 光标移到加粗词内，应提示 **text**，且不修改原文档任何字符
	plain := st.PlainText()
	boldIdx := 0
	for i, r := range []rune(plain) {
		if r == '中' {
			boldIdx = i + 1
			break
		}
	}
	st.SetCaret(boldIdx)
	if hint := ActiveMarkdownSyntaxHint(st.EnsureDoc()); hint != "**text**" {
		t.Fatalf("bold caret hint = %q, want %q", hint, "**text**")
	}
	if st.Markdown() != val {
		t.Fatalf("syntax hint must never mutate document: got %q want %q", st.Markdown(), val)
	}

	// 验证行内未转换标记字节扫描不越界、保 UTF-8 边界
	spans := FindMarkdownSyntaxByteRanges("## **中文** `x`")
	if len(spans) < 4 {
		t.Fatalf("expected markdown syntax token spans, got %+v", spans)
	}
}
