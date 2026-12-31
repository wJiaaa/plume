package richinput

import (
	"testing"

	"github.com/egoist/mygo/ui/richtext"
)

func TestMarkdownCodecRoundTripAndNoEscape(t *testing.T) {
	cases := []struct {
		name string
		md   string
	}{
		{name: "empty", md: ""},
		{name: "plain_text", md: "hello world"},
		{name: "identifiers_and_tokens", md: "foo_bar a[0] /git:commit-v2_a @internal/app/chat_composer.go $skill_name"},
		{name: "slash_command_with_file", md: "/review foo_bar.go"},
		{name: "mention_path", md: "@a/b_c.go"},
		{name: "math_asterisks", md: "result = a * b * c"},
		{name: "single_newline_multiline", md: "first line\nsecond line\nthird line"},
		{name: "blank_line_paragraph", md: "para one\n\npara two"},
		{name: "headings_h1_to_h3", md: "# Heading 1\n## Heading 2\n### Heading 3"},
		{name: "inline_formats", md: "**bold** *italic* `code` ~~del~~ [docs](https://example.com)"},
		{name: "nested_bold_italic", md: "**bold *both*** and ***both* bold**"},
		{name: "bold_link", md: "[**Plume**](https://example.com)"},
		{name: "inline_code_with_backtick", md: "run `` `go test` `` now"},
		{name: "unordered_and_nested_list", md: "- item 1\n  - nested a\n  - nested b\n- item 2"},
		{name: "ordered_list", md: "1. first\n2. second\n  1. sub one\n  2. sub two\n3. third"},
		{name: "task_list", md: "- [ ] todo item\n- [x] done item"},
		{name: "quote_and_nested", md: "> quote line\n> > nested quote"},
		{name: "code_block_with_lang", md: "before\n```go\nfmt.Println(\"hi\")\nx := a_b[0]\n```\nafter"},
		{name: "adjacent_code_blocks_diff_lang", md: "```go\na := 1\n```\n```py\nb = 2\n```"},
		{name: "code_block_with_triple_backticks", md: "````md\n```go\nfmt.Println()\n```\n````"},
		{name: "quoted_code_block", md: "> ```sh\n> echo hi\n> ```"},
		{name: "unclosed_fence_preserved", md: "```go\nfmt.Println(\"draft\")"},
		{name: "unclosed_backtick_preserved", md: "check `unclosed_var_name"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parsed := ParseMarkdown(tc.md)
			got := SerializeMarkdown(parsed)
			if got != tc.md {
				t.Fatalf("round-trip mismatch:\nwant: %q\ngot:  %q", tc.md, got)
			}
		})
	}
}

func TestParseMarkdownDetailsAndSafety(t *testing.T) {
	// CRLF 归一化并保留单换行。
	crlf := ParseMarkdown("a\r\nb\rc")
	if crlf.ParagraphCount() != 3 || crlf.String() != "a\nb\nc" {
		t.Fatalf("CRLF parse failed: count=%d text=%q", crlf.ParagraphCount(), crlf.String())
	}

	// snake_case 下划线与不安全协议不得误解析。
	safe := ParseMarkdown("foo_bar_baz [bad](javascript:alert(1)) [ok](mailto:a@b.com) [f](file:///tmp/a.go)")
	if got := SerializeMarkdown(safe); got != "foo_bar_baz [bad](javascript:alert(1)) [ok](mailto:a@b.com) [f](file:///tmp/a.go)" {
		t.Fatalf("unexpected serialization: %q", got)
	}
	for _, r := range safe.Runs(0, safe.Len()) {
		if r.Attributes.Italic {
			t.Fatalf("underscore misparsed as italic in run %q", r.Text)
		}
		if r.Text == "bad" && r.Attributes.Link != "" {
			t.Fatalf("javascript link must not be parsed as Link: %+v", r.Attributes)
		}
	}

	// 首尾带空格的加粗 run 序列化时将空白留在星号外侧。
	spaced := richtext.TextOf(richtext.Paragraph{
		Runs: []richtext.Run{
			{Text: " bold ", Attributes: richtext.Attributes{Weight: 700}},
			{Text: "tail"},
		},
	})
	if got := SerializeMarkdown(spaced); got != " **bold** tail" {
		t.Fatalf("expected outer spaces outside markers, got %q", got)
	}

	// 多行代码块逐段写入原生 ParagraphStyle.CodeInfo（不占用 ID），连续同语言合并、不同语言分段。
	multiCode := ParseMarkdown("```go\na := 1\nb := 2\n```\n```py\nc = 3\n```")
	if multiCode.ParagraphCount() != 3 {
		t.Fatalf("multiCode ParagraphCount = %d, want 3", multiCode.ParagraphCount())
	}
	var codeStyles []richtext.ParagraphStyle
	for _, p := range multiCode.Paragraphs() {
		codeStyles = append(codeStyles, p.Style)
	}
	if !codeStyles[0].CodeBlock || codeStyles[0].CodeInfo != "go" || codeStyles[0].ID != "" {
		t.Fatalf("para 0 style = %+v, want CodeBlock CodeInfo=go ID=\"\"", codeStyles[0])
	}
	if !codeStyles[1].CodeBlock || codeStyles[1].CodeInfo != "go" || codeStyles[1].ID != "" {
		t.Fatalf("para 1 style = %+v, want CodeBlock CodeInfo=go ID=\"\"", codeStyles[1])
	}
	if !codeStyles[2].CodeBlock || codeStyles[2].CodeInfo != "py" || codeStyles[2].ID != "" {
		t.Fatalf("para 2 style = %+v, want CodeBlock CodeInfo=py ID=\"\"", codeStyles[2])
	}
}

func TestStateBidirectionalSyncAndReplacePlainRange(t *testing.T) {
	var st State
	val := "# Title\ncheck @src"

	// 首次初始化从外部加载，返回 false。
	if edited := st.SyncExternal(&val); edited {
		t.Fatal("initial SyncExternal must return false")
	}
	if st.PlainText() != "Title\ncheck @src" {
		t.Fatalf("PlainText = %q", st.PlainText())
	}
	if st.SyncExternal(&val) {
		t.Fatal("steady state SyncExternal must return false")
	}

	// 在编辑器内编辑一段文本（保留第 0 段 Heading 样式），SyncExternal 应返回 true 并写回 *value。
	st.EnsureDoc().Edit(func(e *richtext.Edit) {
		end := e.Text().Len()
		e.ReplaceString(end, end, "/main", richtext.Attributes{})
	})
	if !st.SyncExternal(&val) {
		t.Fatal("SyncExternal must return true after doc edit")
	}
	if val != "# Title\ncheck @src/main" {
		t.Fatalf("val after user edit = %q", val)
	}

	// ReplacePlainRange 替换第 1 段的 "@src/main" 为 "@internal/app.go "，应保留第 0 段 Heading 与撤销栈。
	plain := st.PlainText()
	startRune := len([]rune("Title\ncheck "))
	endRune := len([]rune(plain))
	rep := "@internal/app.go "
	st.ReplacePlainRange(startRune, endRune, rep, startRune+len([]rune(rep)), &val)

	if val != "# Title\ncheck @internal/app.go " {
		t.Fatalf("val after ReplacePlainRange = %q", val)
	}
	if _, caret := st.Selection(); caret != startRune+len([]rune(rep)) {
		t.Fatalf("caret after ReplacePlainRange = %d", caret)
	}
	if st.EnsureDoc().Text().ParagraphStyleAt(0).Heading != 1 {
		t.Fatal("ReplacePlainRange lost heading style in paragraph 0")
	}
	if !st.EnsureDoc().CanUndo() {
		t.Fatal("ReplacePlainRange must preserve undo stack")
	}
	st.EnsureDoc().Undo()
	if got := st.Markdown(); got != "# Title\ncheck @src/main" {
		t.Fatalf("undo after ReplacePlainRange = %q", got)
	}

	// 外部直接覆写 *value（如切换会话 restoreDraft）应同步回文档且返回 false。
	st.SyncExternal(&val)
	val = "new draft **bold**"
	if edited := st.SyncExternal(&val); edited {
		t.Fatal("external value rewrite must return false")
	}
	if st.PlainText() != "new draft bold" || st.Markdown() != "new draft **bold**" {
		t.Fatalf("doc not synced from external rewrite: plain=%q md=%q", st.PlainText(), st.Markdown())
	}
}

func TestStateCaretPredicates(t *testing.T) {
	var st State
	val := "say `code` end"
	st.SetMarkdown(val, &val)

	// "say code end" -> 0:'s',1:'a',2:'y',3:' ',4:'c',5:'o',6:'d',7:'e',8:' ',9:'e'...
	st.SetCaret(4) // 行内代码左边界：非代码内部
	if st.CaretInCode() {
		t.Fatal("caret at left edge of inline code should not be in code")
	}
	st.SetCaret(6) // 行内代码内部
	if !st.CaretInCode() {
		t.Fatal("caret inside inline code should report CaretInCode=true")
	}
	st.SetCaret(8) // 行内代码右边界：非代码内部
	if st.CaretInCode() {
		t.Fatal("caret at right edge of inline code should not be in code")
	}
	if !st.CaretInPlainFirstPara() {
		t.Fatal("plain paragraph 0 should report CaretInPlainFirstPara=true")
	}

	// 代码块段落内始终 CaretInCode=true 且 CaretInPlainFirstPara=false。
	val = "```go\nx := 1\n```\nsecond"
	st.SetMarkdown(val, &val)
	st.SetCaret(2)
	if !st.CaretInCode() {
		t.Fatal("caret in CodeBlock must report CaretInCode=true")
	}
	if st.CaretInPlainFirstPara() {
		t.Fatal("CodeBlock paragraph 0 must report CaretInPlainFirstPara=false")
	}

	// 第 1 段普通正文应返回 CaretInPlainFirstPara=false。
	st.SetCaretEnd()
	if st.CaretInCode() {
		t.Fatal("caret on trailing plain paragraph should not be in code")
	}
	if st.CaretInPlainFirstPara() {
		t.Fatal("caret on paragraph 1 must report CaretInPlainFirstPara=false")
	}

	// 标题/列表/引用第 0 段均应返回 CaretInPlainFirstPara=false。
	for _, md := range []string{"# Heading", "- bullet", "> quote"} {
		st.SetMarkdown(md, &val)
		st.SetCaret(1)
		if st.CaretInPlainFirstPara() {
			t.Fatalf("%q should report CaretInPlainFirstPara=false", md)
		}
	}
}

func TestStateReplaceMarkdownUndoAndStyles(t *testing.T) {
	var st State
	val := "# 原标题\n原正文"
	st.SetMarkdown(val, &val)

	// 替换为带语言的代码块，验证段落样式与语言 CodeInfo 均生效且单步撤销可还原原文档。
	codeMD := "```go\nfmt.Println(1)\n```"
	st.ReplaceMarkdown(codeMD, &val)
	if val != codeMD || st.Markdown() != codeMD {
		t.Fatalf("ReplaceMarkdown to code block failed: val=%q md=%q", val, st.Markdown())
	}
	if gotLang := st.EnsureDoc().Text().ParagraphStyleAt(0).CodeInfo; gotLang != "go" {
		t.Fatalf("ReplaceMarkdown should preserve code block CodeInfo, got %q", gotLang)
	}
	if gotName := st.EnsureDoc().UndoName(); gotName != "Replace Draft" {
		t.Fatalf("ReplaceMarkdown should name undo step %q, got %q", "Replace Draft", gotName)
	}

	// 替换为空字符串应彻底清掉代码块样式，且支持撤销回代码块、再撤销回原标题。
	st.ReplaceMarkdown("", &val)
	if st.PlainText() != "" || st.EnsureDoc().Text().ParagraphStyleAt(0).CodeBlock {
		t.Fatalf("ReplaceMarkdown empty should clear code block style: plain=%q style=%+v", st.PlainText(), st.EnsureDoc().Text().ParagraphStyleAt(0))
	}

	st.EnsureDoc().Undo()
	if !st.SyncExternal(&val) || val != codeMD {
		t.Fatalf("first Undo should restore code block: val=%q want=%q", val, codeMD)
	}
	st.EnsureDoc().Undo()
	if !st.SyncExternal(&val) || val != "# 原标题\n原正文" {
		t.Fatalf("second Undo should restore original heading draft: val=%q", val)
	}
	if st.EnsureDoc().Text().ParagraphStyleAt(0).Heading != 1 {
		t.Fatalf("second Undo should restore Heading=1: style=%+v", st.EnsureDoc().Text().ParagraphStyleAt(0))
	}
}

func TestParseInlineUnmatchedDelimitersAndBacktickInURL(t *testing.T) {
	// 大量未闭合定界符保持无损纯文本解析且不误格式化。
	unmatched := "*a *b **c **d ~~e ~~f `g [h(i [j](not-a-url [k](https://example.com/bad url"
	runs := parseInlineMarkdown(unmatched)
	if len(runs) != 1 || runs[0].Text != unmatched || runs[0].Attributes != (richtext.Attributes{}) {
		t.Fatalf("未闭合定界符应保持单段普通文本：got=%+v", runs)
	}

	// 链接 URL 含反引号后，后续合法删除线仍须被正常解析（验证 resetAfterLink 边界）。
	mixed := "~~a [ok](https://example.com/a`b) ~~strike~~ `"
	mixedRuns := parseInlineMarkdown(mixed)
	foundLink, foundStrike := false, false
	for _, r := range mixedRuns {
		if r.Text == "ok" && r.Attributes.Link == "https://example.com/a`b" {
			foundLink = true
		}
		if r.Text == "strike" && r.Attributes.Strikethrough {
			foundStrike = true
		}
	}
	if !foundLink || !foundStrike {
		t.Fatalf("含反引号链接后的合法删除线应正常解析：link=%v strike=%v runs=%+v", foundLink, foundStrike, mixedRuns)
	}
}

func TestParagraphIndexAtBoundaries(t *testing.T) {
	docText := ParseMarkdown("p0\n\np2\np3\np4\n")
	wantIdx := 0
	for start := range docText.Paragraphs() {
		ps, pe := docText.ParagraphRange(start)
		if got := paragraphIndexAt(docText, ps, pe); got != wantIdx {
			t.Fatalf("paragraphIndexAt(ps=%d, pe=%d) = %d, want %d", ps, pe, got, wantIdx)
		}
		wantIdx++
	}
}

func TestHandleShiftEnterCodeFencePreservesParagraphStyleFields(t *testing.T) {
	doc := richtext.NewDocument(richtext.Text{})
	doc.Edit(func(e *richtext.Edit) {
		e.ReplaceString(0, 0, "```go", richtext.Attributes{})
		e.FormatParagraphs(0, 0, func(ps *richtext.ParagraphStyle) {
			ps.Align = richtext.AlignCenter
			ps.Indent = 2
			ps.Quote = true
			ps.QuoteDepth = 2
			ps.Checked = true
			ps.Row = richtext.BodyRow
			ps.Columns = "lr"
			ps.ID = "para-42"
		})
		e.Select(5, 5)
	})

	if !handleShiftEnter(doc) {
		t.Fatal("handleShiftEnter 应将 ```go 转为代码块")
	}
	got := doc.Text().ParagraphStyleAt(0)
	if !got.CodeBlock || got.CodeInfo != "go" {
		t.Fatalf("代码块标记异常：CodeBlock=%v CodeInfo=%q", got.CodeBlock, got.CodeInfo)
	}
	if got.Checked || got.Row != richtext.NoRow || got.Columns != "" {
		t.Fatalf("转代码块后应清零 Checked/Row/Columns：%+v", got)
	}
	if got.Align != richtext.AlignCenter || got.Indent != 2 || !got.Quote || got.QuoteDepth != 2 || got.ID != "para-42" {
		t.Fatalf("转代码块应原地保留其余 ParagraphStyle 字段：%+v", got)
	}
}
