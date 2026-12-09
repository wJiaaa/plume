package richinput

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"plume/internal/ui/tokens/theme"
)

func TestFindMentionByteRanges(t *testing.T) {
	text := `看 @main.go 和 @"my dir/a \"b\".go" 以及 @'other file.ts'，邮箱 a@b.com 与单独 @ 不匹配`
	got := FindMentionByteRanges(text)
	want := []string{
		"@main.go",
		`@"my dir/a \"b\".go"`,
		"@'other file.ts'",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d mentions (%+v), want %d", len(got), got, len(want))
	}
	for i, sp := range got {
		if sp.Kind != TokenMention {
			t.Fatalf("mention[%d] kind = %v, want TokenMention", i, sp.Kind)
		}
		if sub := text[sp.StartByte:sp.EndByte]; sub != want[i] {
			t.Fatalf("mention[%d] = %q, want %q", i, sub, want[i])
		}
	}
}

func TestFindURLByteRanges(t *testing.T) {
	text := "访问 https://example.com/a?x=1，括号 (http://localhost:8080/test) 和维基 https://en.wikipedia.org/wiki/Go_(lang). 非边界 foohttps://skip.me"
	got := FindURLByteRanges(text)
	want := []string{
		"https://example.com/a?x=1",
		"http://localhost:8080/test",
		"https://en.wikipedia.org/wiki/Go_(lang)",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d urls (%+v), want %d", len(got), got, len(want))
	}
	for i, sp := range got {
		if sp.Kind != TokenURL {
			t.Fatalf("url[%d] kind = %v, want TokenURL", i, sp.Kind)
		}
		if sub := text[sp.StartByte:sp.EndByte]; sub != want[i] {
			t.Fatalf("url[%d] = %q, want %q", i, sub, want[i])
		}
	}
}

func TestApplyTokenSpansPreservesBytesAndSkipsCodeAndLinks(t *testing.T) {
	p := theme.Compute(false, style.Hex("#339cff"), 0.5)
	const codeFont = "JetBrains Mono"

	spans := []ui.Span{
		{Text: "/review @a.go "},
		{Text: "@in_code.go https://code.example", Style: style.Font(codeFont)},
		{Text: " https://plume.dev "},
		{Text: "https://linked.dev", Style: style.Of(style.Underline(true), style.TextColor(p.Accent))},
		{Text: " 中文@忽略 @文档.md"},
	}

	var full strings.Builder
	for _, s := range spans {
		full.WriteString(s.Text)
	}
	text := full.String()

	tokens := []TokenSpan{
		{StartByte: 0, EndByte: len("/review"), Kind: TokenCommand},
		// 故意注入重叠与越界区间，验证去重排序与防越界。
		{StartByte: 2, EndByte: 10, Kind: TokenMention},
		{StartByte: -3, EndByte: 2, Kind: TokenCommand},
		{StartByte: len(text) + 10, EndByte: len(text) + 20, Kind: TokenURL},
	}
	tokens = append(tokens, FindMentionByteRanges(text)...)
	tokens = append(tokens, FindURLByteRanges(text)...)

	out := ApplyTokenSpans(spans, tokens, codeFont, p)

	var rebuilt strings.Builder
	for _, s := range out {
		rebuilt.WriteString(s.Text)
	}
	if rebuilt.String() != text {
		t.Fatalf("ApplyTokenSpans altered text!\nwant: %q\ngot:  %q", text, rebuilt.String())
	}

	findSpan := func(sub string) (ui.Span, bool) {
		for _, s := range out {
			if s.Text == sub {
				return s, true
			}
		}
		return ui.Span{}, false
	}

	cmdSpan, ok := findSpan("/review")
	cmdStyle := style.Resolve(cmdSpan.Style)
	cmdPad := cmdStyle.Padding()
	if !ok || cmdStyle.TextColor() != p.Accent || cmdStyle.Background().A != 0 || cmdStyle.Radius() != 0 || cmdPad.Left != 0 || cmdPad.Right != 0 {
		t.Fatalf("command span must be plain accent text without pill bg/radius/padding: ok=%v span=%+v bg=%+v radius=%.1f pad=%+v",
			ok, cmdSpan, cmdStyle.Background(), cmdStyle.Radius(), cmdPad)
	}
	mentionSpan, ok := findSpan("@a.go")
	mentionStyle := style.Resolve(mentionSpan.Style)
	if !ok || mentionStyle.TextColor() != p.Accent || mentionStyle.Background() != p.Accent.Alpha(0.09) || mentionStyle.Radius() != p.RXS {
		t.Fatalf("mention span styled wrongly: ok=%v span=%+v", ok, mentionSpan)
	}
	cjkMention, ok := findSpan("@文档.md")
	cjkStyle := style.Resolve(cjkMention.Style)
	if !ok || cjkStyle.TextColor() != p.Accent || cjkStyle.Background() != p.Accent.Alpha(0.09) {
		t.Fatalf("CJK mention span styled wrongly: ok=%v span=%+v", ok, cjkMention)
	}
	urlSpan, ok := findSpan("https://plume.dev")
	urlStyle := style.Resolve(urlSpan.Style)
	if !ok || urlStyle.TextColor() != p.Accent || urlStyle.FontWeight() != 500 || urlStyle.Background().A != 0 {
		t.Fatalf("URL span styled wrongly: ok=%v span=%+v", ok, urlSpan)
	}
	// 行内代码与既有下划线链接 span 必须保持原样不被切分。
	codeSpan, ok := findSpan("@in_code.go https://code.example")
	codeStyle := style.Resolve(codeSpan.Style)
	if !ok || codeStyle.TextColor().A != 0 || codeStyle.Background().A != 0 {
		t.Fatalf("code span must remain untouched: ok=%v span=%+v", ok, codeSpan)
	}
	linkSpan, ok := findSpan("https://linked.dev")
	linkStyle := style.Resolve(linkSpan.Style)
	if !ok || !linkStyle.Underline() || linkStyle.FontWeight() != 0 {
		t.Fatalf("existing link span must remain untouched: ok=%v span=%+v", ok, linkSpan)
	}
}

func TestApplyTokenSpansSkipsSplitPillAdjacentToIMEUnderline(t *testing.T) {
	// P0 Bug #020B: `/` 紧贴带 Underline 的 IME 预编辑 span `"plan"` 时，
	// 严禁对 `/` 施加 Padding(0, 2) 撑出 `/ plan` 假空格裂隙。
	p := theme.Compute(false, style.Hex("#339cff"), 0.5)
	spans := []ui.Span{
		{Text: "/"},
		{Text: "plan", Style: style.Underline(true)},
	}
	tokens := []TokenSpan{{StartByte: 0, EndByte: len("/plan"), Kind: TokenCommand}}
	out := ApplyTokenSpans(spans, tokens, "monospace", p)
	if len(out) != 2 || out[0].Text != "/" || out[1].Text != "plan" {
		t.Fatalf("unexpected output spans: %+v", out)
	}
	slashStyle := style.Resolve(out[0].Style)
	if pad := slashStyle.Padding(); pad.Left > 0 || pad.Right > 0 {
		t.Fatalf("IME 组合期间相邻 `/` 不应被施加水平 Padding 撑出假空格，got pad=%+v", pad)
	}
	if slashStyle.Background().A != 0 {
		t.Fatalf("IME 组合期间未定稿 `/` 不应被拆成独立胶囊背景，got bg=%+v", slashStyle.Background())
	}
}

func TestTryConvertInlineLink(t *testing.T) {
	// 正常转换与单步撤销。
	doc := richtext.NewDocument(richtext.NewText("see [Plume文档](https://example.com/a_(b))"))
	if !TryConvertInlineLink(doc) {
		t.Fatal("expected inline link conversion")
	}
	if got := doc.Text().String(); got != "see Plume文档" {
		t.Fatalf("plain text after link convert = %q", got)
	}
	if got := SerializeMarkdown(doc.Text()); got != "see [Plume文档](https://example.com/a_(b))" {
		t.Fatalf("serialized md = %q", got)
	}
	if a, c := doc.Selection(); a != doc.Text().Len() || c != doc.Text().Len() {
		t.Fatalf("caret after convert = (%d,%d), want end %d", a, c, doc.Text().Len())
	}
	if doc.TypingAttributes().Link != "" {
		t.Fatalf("typing attributes must reset after link convert: %+v", doc.TypingAttributes())
	}
	// 单步撤销恢复原文。
	doc.Undo()
	if got := doc.Text().String(); got != "see [Plume文档](https://example.com/a_(b))" {
		t.Fatalf("undo did not restore raw link syntax: %q", got)
	}

	// 不应转换的边界场景：不安全协议、空 label、含方括号 label、代码块、行内代码、非折叠选区。
	rejects := []struct {
		name string
		doc  *richtext.Document
	}{
		{name: "javascript_scheme", doc: richtext.NewDocument(richtext.NewText("[x](javascript:alert(1))"))},
		{name: "empty_label", doc: richtext.NewDocument(richtext.NewText("[](https://example.com)"))},
		{name: "nested_bracket_label", doc: richtext.NewDocument(richtext.NewText("[a[0]](https://example.com)"))},
		{name: "space_in_url", doc: richtext.NewDocument(richtext.NewText("[x](https://example.com/a b)"))},
		{
			name: "code_block",
			doc: richtext.NewDocument(richtext.TextOf(richtext.Paragraph{
				Style: richtext.ParagraphStyle{CodeBlock: true},
				Runs:  []richtext.Run{{Text: "[Plume](https://example.com)"}},
			})),
		},
		{
			name: "inline_code",
			doc: richtext.NewDocument(richtext.TextOf(richtext.Paragraph{
				Runs: []richtext.Run{{Text: "[Plume](https://example.com)", Attributes: richtext.Attributes{Code: true}}},
			})),
		},
	}
	for _, tc := range rejects {
		t.Run(tc.name, func(t *testing.T) {
			if TryConvertInlineLink(tc.doc) {
				t.Fatalf("%s should not convert", tc.name)
			}
		})
	}

	// 非折叠选区不触发转换。
	selDoc := richtext.NewDocument(richtext.NewText("[Plume](https://example.com)"))
	selDoc.SetSelection(0, selDoc.Text().Len())
	if TryConvertInlineLink(selDoc) {
		t.Fatal("non-collapsed selection should not convert")
	}
}
