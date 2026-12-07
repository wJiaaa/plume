package richinput

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestGhostSuggestionDisplayAndTabAccept(t *testing.T) {
	pal := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	st := &State{}
	val := ui.NewSignal("")
	var ed ui.Element

	tt := ui.NewTester(func() {
		View(st, val, pal, Options{
			Key:             "ghost-test",
			Placeholder:     "默认占位",
			GhostSuggestion: func() string { return "运行测试并汇报差异" },
			GhostHint:       "Tab 填入",
			Ref:             &ed,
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

	if got := val.Peek(); got != "运行测试并汇报差异" {
		t.Fatalf("after Tab val=%q, want %q", got, "运行测试并汇报差异")
	}
	if tt.HasText("Tab 填入") {
		t.Fatalf("ghost hint should disappear once filled, texts=%q", tt.Texts())
	}
	assertCleanReactive(t, tt)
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

func TestGhostSuggestionHiddenAndTabIgnoredDuringIMEComposition(t *testing.T) {
	// L3-10: IME 组字（preedit）期间必须隐藏幽灵提示且忽略 Tab 接受建议
	pal := ui.NewSignal(theme.Compute(false, theme.AccentBlue, 0.5))
	st := &State{}
	val := ui.NewSignal("")
	var ed ui.Element

	tt := ui.NewTester(func() {
		View(st, val, pal, Options{
			Key:             "ghost-ime-test",
			Placeholder:     "默认占位",
			GhostSuggestion: func() string { return "后续建议内容" },
			GhostHint:       "Tab 填入",
			Ref:             &ed,
			AutoFocus:       true,
			PadTop:          12,
			PadLeft:         16,
			PadRight:        16,
			PadBottom:       12,
		})
	}, 600, 200)
	tt.Frame()
	if !tt.HasText("后续建议内容") {
		t.Fatalf("expected ghost suggestion before IME compose, got %q", tt.Texts())
	}

	// 进入中文拼音 IME 预编辑态
	tt.Compose("zhongwen", 8)
	tt.Frame()
	if tt.HasText("后续建议内容") || tt.HasText("Tab 填入") {
		t.Fatalf("ghost suggestion must hide during IME composition, got %q", tt.Texts())
	}

	// 组字期间按 Tab 不得吞掉输入并填入建议
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if got := val.Peek(); got != "" {
		t.Fatalf("Tab during IME composition must not accept ghost suggestion, got val=%q", got)
	}

	// 退出预编辑态后幽灵提示恢复可见
	tt.Compose("", 0)
	tt.Frame()
	if !tt.HasText("后续建议内容") {
		t.Fatalf("ghost suggestion should reappear after IME composition ends, got %q", tt.Texts())
	}
	assertCleanReactive(t, tt)
}
