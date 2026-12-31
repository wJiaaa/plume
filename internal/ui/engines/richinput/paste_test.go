package richinput

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"plume/internal/ui/tokens/theme"
)

// pasteHarness 是一个聚焦的输入框，剪贴板内容由测试放入。
type pasteHarness struct {
	tt  *ui.Tester
	st  *State
	sig *ui.Signal[string]
	c   *ui.Context
}

func newPasteHarness(t *testing.T) *pasteHarness {
	t.Helper()
	h := &pasteHarness{st: &State{}}
	h.tt = ui.NewTester(func() {
		h.c = ui.Current()
		theme.Bind(theme.StaticReader(theme.Compute(false, theme.AccentBlue, 0.5)))
		h.sig = ui.NewSignal("")
		View(h.st, h.sig, theme.Reader(), Options{AutoFocus: true, Placeholder: func() string { return "想到什么直接说" }})
	}, 480, 160)
	t.Cleanup(h.tt.Close)
	h.tt.Frame()
	return h
}

func (h *pasteHarness) paste(html, plain string) {
	h.c.Clipboard().SetData(transfer.New(transfer.NewItem(
		transfer.Bytes(transfer.HTML, []byte(html)),
		transfer.Bytes(transfer.Text, []byte(plain)),
	)))
	h.tt.Key(ui.Cmd, ui.KeyV)
	h.tt.Frame()
}

func (h *pasteHarness) clear() {
	h.tt.Key(ui.Cmd, ui.KeyA)
	h.tt.Key(0, ui.KeyBackspace)
	h.tt.Frame()
}

func TestPasteWebTitleBecomesPlainText(t *testing.T) {
	for name, html := range map[string]string{
		"居中标题":  `<meta charset="utf-8"><h1 style="text-align:center">DeepSeek Harness</h1>`,
		"居中粗体块": `<div style="text-align:center"><span style="font-weight:600">DeepSeek Harness</span></div>`,
		"靠右":    `<p align="right">DeepSeek Harness</p>`,
	} {
		t.Run(name, func(t *testing.T) {
			h := newPasteHarness(t)
			h.paste(html, "DeepSeek Harness")
			if got := h.sig.Peek(); got != "DeepSeek Harness" {
				t.Fatalf("粘贴网页标题应只留下文字，实际=%q", got)
			}
			if st := h.st.EnsureDoc().Text().ParagraphStyleAt(0); st != (richtext.ParagraphStyle{}) {
				t.Fatalf("粘贴后不应带段落样式，实际=%+v", st)
			}
			h.clear()
			if st := h.st.EnsureDoc().Text().ParagraphStyleAt(0); st != (richtext.ParagraphStyle{}) || h.sig.Peek() != "" {
				t.Fatalf("删光后光标应回到开头，实际样式=%+v 内容=%q", st, h.sig.Peek())
			}
			h.tt.Key(ui.Cmd, ui.KeyZ)
			h.tt.Key(ui.Cmd, ui.KeyZ)
			h.tt.Frame()
			if got := h.sig.Peek(); got != "" {
				t.Fatalf("粘贴应能一步撤销，实际=%q", got)
			}
		})
	}
}

// 整篇内容的标题、列表和局部加粗是有意义的格式，照旧转成 Markdown，只去掉对齐。
func TestPasteDocumentKeepsMeaningfulFormat(t *testing.T) {
	h := newPasteHarness(t)
	h.paste(`<h2 style="text-align:center">标题</h2><p>先看<b>重点</b></p><ul><li>一</li><li>二</li></ul>`, "标题\n先看重点\n一\n二")
	got := h.sig.Peek()
	for _, want := range []string{"## 标题", "**重点**", "- 一", "- 二"} {
		if !strings.Contains(got, want) {
			t.Fatalf("应保留 %q，实际=%q", want, got)
		}
	}
	for i, para := range h.st.EnsureDoc().Text().Paragraphs() {
		if para.Style.Align != richtext.AlignStart {
			t.Fatalf("第 %d 段仍带对齐: %+v", i, para.Style)
		}
	}
	h.clear()
	if st := h.st.EnsureDoc().Text().ParagraphStyleAt(0); st != (richtext.ParagraphStyle{}) || h.sig.Peek() != "" {
		t.Fatalf("全选删除后应是干净的空输入框，实际样式=%+v 内容=%q", st, h.sig.Peek())
	}
	h.tt.Key(ui.Cmd, ui.KeyZ)
	h.tt.Frame()
	if back := h.sig.Peek(); back != got {
		t.Fatalf("清空应能一步撤销回来，实际=%q", back)
	}
}

func TestPasteIntoMiddleReplacesSelection(t *testing.T) {
	h := newPasteHarness(t)
	h.tt.Type("看看 旧的 吧")
	h.st.EnsureDoc().SetSelection(3, 5)
	h.paste(`<h1 style="text-align:center">新的</h1>`, "新的")
	h.tt.Type("！")
	if got := h.sig.Peek(); got != "看看 新的！ 吧" {
		t.Fatalf("应替换选中的文字并把光标放在其后，实际=%q", got)
	}
}

func TestAlignShortcutsDoNothing(t *testing.T) {
	h := newPasteHarness(t)
	h.tt.Type("你好")
	for _, k := range []ui.Key{ui.KeyL, ui.KeyE, ui.KeyR} {
		h.tt.Key(ui.Cmd, k)
	}
	for _, k := range []ui.Key{ui.KeyBracketLeft, ui.KeyBracketRight, ui.KeyBackslash} {
		h.tt.Key(ui.Cmd|ui.Shift, k)
	}
	if st := h.st.EnsureDoc().Text().ParagraphStyleAt(0); st.Align != richtext.AlignStart {
		t.Fatalf("输入框不支持对齐，快捷键不应改变它，实际=%+v", st)
	}
}
