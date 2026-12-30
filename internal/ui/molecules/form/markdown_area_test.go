// markdown_area_test.go 验证 Markdown 源码编辑框：高亮片段、加粗斜体、续写列表，以及预览切换后草稿、光标与撤销记录都还在。
package form

import (
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func rangeOf(t *testing.T, src, part string, ranges []ui.TextRange) ui.TextRange {
	t.Helper()
	at := strings.Index(src, part)
	if at < 0 {
		t.Fatalf("源码里没有 %q", part)
	}
	start := len([]rune(src[:at]))
	end := start + len([]rune(part))
	var got ui.TextRange
	for _, r := range ranges {
		if r.Start <= start && end <= r.End {
			if r.Color.A > 0 {
				got.Color = r.Color
			}
			if r.Weight > 0 {
				got.Weight = r.Weight
			}
			if r.Background.A > 0 {
				got.Background = r.Background
			}
		}
	}
	return got
}

func TestMarkdownRangesStyleSourceByMeaning(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	src := "# 开发约定\n正文 **重点** 和 `pnpm check`，见[文档](docs/a.md)\n- 第一条\n12. 第十二条\n> 引用\n```go\nfunc main() {}\n```\n结尾"
	ranges := markdownRanges(src, p)
	if got := rangeOf(t, src, "开发约定", ranges); got.Weight != theme.WeightSemibold || got.Color != p.Ink {
		t.Errorf("标题应加重：%+v", got)
	}
	if got := rangeOf(t, src, "重点", ranges); got.Weight != theme.WeightSemibold {
		t.Errorf("粗体应加重：%+v", got)
	}
	if got := rangeOf(t, src, "pnpm check", ranges); got.Background != p.InlineCodeBg || got.Color != p.InlineCodeFg {
		t.Errorf("行内代码应有底色：%+v", got)
	}
	if got := rangeOf(t, src, "文档", ranges); got.Color != p.Link {
		t.Errorf("链接文字应为链接色：%+v", got)
	}
	for _, marker := range []string{"- ", "12. "} {
		if got := rangeOf(t, src, strings.TrimSpace(marker), ranges); got.Color != p.Accent {
			t.Errorf("列表标记 %q 应为强调色：%+v", marker, got)
		}
	}
	for _, faint := range []string{"#", "**", "(docs/a.md)", ">", "```"} {
		if got := rangeOf(t, src, faint, ranges); got.Color != p.InkFaint {
			t.Errorf("语法符号 %q 应变浅：%+v", faint, got)
		}
	}
	if got := rangeOf(t, src, "func", ranges); got.Color != p.Violet {
		t.Errorf("代码块里的关键字应高亮：%+v", got)
	}
	if got := rangeOf(t, src, "结尾", ranges); got != (ui.TextRange{}) {
		t.Errorf("普通正文不应有样式：%+v", got)
	}
}

func applyEdit(src string, e sourceEdit) string {
	r := []rune(src)
	out := string(r[:e.start]) + e.text + string(r[e.end:])
	o := []rune(out)
	return string(o[:e.from]) + "‹" + string(o[e.from:e.to]) + "›" + string(o[e.to:])
}

func selection(marked string) (src string, start, end int) {
	start = len([]rune(marked[:strings.Index(marked, "‹")]))
	marked = strings.Replace(marked, "‹", "", 1)
	end = len([]rune(marked[:strings.Index(marked, "›")]))
	return strings.Replace(marked, "›", "", 1), start, end
}

func TestToggleMarksWrapsAndUnwraps(t *testing.T) {
	for _, tc := range []struct{ in, marks, want string }{
		{"先‹说›结论", "**", "先**‹说›**结论"},
		{"先**‹说›**结论", "**", "先‹说›结论"},
		{"先‹说›结论", "*", "先*‹说›*结论"},
		{"先*‹说›*结论", "*", "先‹说›结论"},
		{"先**‹说›**结论", "*", "先***‹说›***结论"},
		{"先***‹说›***结论", "**", "先*‹说›*结论"},
		{"‹›", "**", "**‹›**"},
		{"**‹›**", "**", "‹›"},
	} {
		src, start, end := selection(tc.in)
		if got := applyEdit(src, toggleMarks([]rune(src), start, end, tc.marks)); got != tc.want {
			t.Errorf("%s 加 %s = %s，期望 %s", tc.in, tc.marks, got, tc.want)
		}
	}
}

func TestContinueItemCarriesMarkerAndEndsOnEmptyItem(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"- 一‹›", "- 一\n- ‹›"},
		{"  * 一‹›二\n尾", "  * 一\n  * ‹›二\n尾"},
		{"9. 一‹›", "9. 一\n10. ‹›"},
		{"- [x] 完成‹›", "- [x] 完成\n- [ ] ‹›"},
		{"> 引用‹›", "> 引用\n> ‹›"},
		{"- 一\n- ‹›", "- 一\n‹›"},
		{"正文‹›", ""},
		{"‹›- 一", ""},
	} {
		src, caret, _ := selection(tc.in)
		edit, ok := continueItem([]rune(src), caret)
		got := ""
		if ok {
			got = applyEdit(src, edit)
		}
		if got != tc.want {
			t.Errorf("%q 回车 = %q，期望 %q", tc.in, got, tc.want)
		}
	}
}

func TestMarkdownAreaPreviewKeepsEditingState(t *testing.T) {
	draft := ui.NewSignal("")
	previewing := ui.NewSignal(false)
	progress := float32(-1)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(theme.Compute(false, theme.AccentBlue, 0.5)))
		ui.Column().Style(s.Width(360), s.Height(240)).Children(func() {
			MarkdownPreviewToggle(MarkdownPreviewToggleSpec{
				Key: "toggle", Previewing: previewing, Value: draft,
				PreviewLabel: func() string { return "预览" }, EditLabel: func() string { return "编辑" },
			})
			box, input := MarkdownArea(MarkdownAreaSpec{
				TextAreaSpec: TextAreaSpec{InputKey: "src", Label: func() string { return "源码" }, Value: draft, Height: 160},
				Previewing:   previewing,
				Preview: func(at float32) {
					progress = at
					ui.Text(func() string { return "预览：" + draft.Get() })
				},
			})
			box.Style(s.Height(160))
			input.Style(s.Height(160))
		})
	}, 360, 240)
	defer tt.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%v，画面=%q", err, tt.Texts())
		}
		for range 4 {
			tt.Frame()
		}
	}
	key := func(mods ui.Modifiers, k ui.Key) {
		t.Helper()
		tt.Key(mods, k)
		must(nil)
	}

	must(tt.Focus("源码"))
	key(ui.Cmd, ui.KeyE)
	if tt.HasText("预览：") {
		t.Fatal("内容为空时不应进入预览")
	}
	tt.Type("- 一")
	key(0, ui.KeyEnter)
	tt.Type("二")
	if draft.Peek() != "- 一\n- 二" {
		t.Fatalf("回车应续写列表：%q", draft.Peek())
	}
	must(tt.Click("预览"))
	if !tt.HasText("预览：- 一") || progress != 0 {
		t.Fatalf("应显示预览并从开头开始：progress=%v 画面=%q", progress, tt.Texts())
	}
	tt.Type("不该写进去")
	if draft.Peek() != "- 一\n- 二" {
		t.Fatalf("预览时打字不应改动源码：%q", draft.Peek())
	}
	must(tt.Click("编辑"))
	if tt.HasText("预览：") || !tt.Focused("源码") {
		t.Fatalf("回到编辑态应重新聚焦编辑框，画面=%q", tt.Texts())
	}
	tt.Type("三")
	if draft.Peek() != "- 一\n- 二三" {
		t.Fatalf("光标应留在原处：%q", draft.Peek())
	}
	for range 8 {
		key(ui.Cmd, ui.KeyZ)
	}
	if draft.Peek() != "" {
		t.Fatalf("切换预览后仍应能一路撤销：%q", draft.Peek())
	}
	key(ui.Cmd, ui.KeyB)
	tt.Type("粗")
	if draft.Peek() != "**粗**" {
		t.Fatalf("加粗快捷键应插入一对标记：%q", draft.Peek())
	}

	draft.Set(strings.Repeat("一行\n", 200))
	must(tt.Focus("源码"))
	key(ui.Cmd, ui.KeyDown)
	key(ui.Cmd, ui.KeyE)
	if progress < 0.95 {
		t.Fatalf("源码滚到底时预览也应从底部开始：%v", progress)
	}
	if u, w, e := tt.Untracked(), tt.OwnedWrites(), tt.StaticEffects(); len(u)+len(w)+len(e) > 0 {
		t.Errorf("响应式检查异常：untracked=%v writes=%v static=%v", u, w, e)
	}
}
