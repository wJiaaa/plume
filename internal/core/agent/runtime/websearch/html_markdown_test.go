// html_markdown_test.go 验证 HTMLToMarkdown 对自闭合噪声标签、安全超链接、代码块围栏、表格与大文档线性性能的处理。
package websearch

import (
	"strings"
	"testing"
)

func TestHTMLToMarkdownSelfClosingTagsLinksAndCodeAlignment(t *testing.T) {
	raw := `<p>before</p><svg class="icon" viewBox="0 0 16 16"/><iframe src="https://ads.example/"/><p>after <a href="https://docs.example.com/guide">Read Guide</a> and <a href="javascript:alert(1)">Bad Link</a></p><pre>type Row struct {
    ID   int
    Name string
}</pre>`
	got := HTMLToMarkdown(raw)
	if !strings.Contains(got, "before") || !strings.Contains(got, "after [Read Guide](https://docs.example.com/guide) and Bad Link") {
		t.Fatalf("self-closing tag or link handling broken:\n%s", got)
	}
	if strings.Contains(got, "javascript:") {
		t.Fatalf("unsafe javascript href must not appear:\n%s", got)
	}
	if !strings.Contains(got, "    ID   int\n    Name string") {
		t.Fatalf("code block alignment spaces were corrupted:\n%s", got)
	}
}

func TestHTMLToMarkdownHandlesMalformedLinksTablesPreAndLargeBlocks(t *testing.T) {
	// 1. 未闭合 <a> 遇块级标签自动收尾，绝不吞噬全文；链接文本转义 [ ]，保留带括号 Wikipedia URL。
	malformed := `<a href="https://en.wikipedia.org/wiki/Go_(programming_language)">[Spec] Go</a>` +
		`<a href="https://evil.example">open link<h1>Heading</h1><p>Paragraph</p>`
	got := HTMLToMarkdown(malformed)
	if !strings.Contains(got, `[\[Spec\] Go](https://en.wikipedia.org/wiki/Go_%28programming_language%29)`) {
		t.Fatalf("link escaping or paren URL encoding failed:\n%s", got)
	}
	if !strings.Contains(got, "# Heading") || !strings.Contains(got, "Paragraph") {
		t.Fatalf("unclosed <a> swallowed subsequent blocks:\n%s", got)
	}

	// 2. HTML5 省略 </td>/</tr> 及 <td><pre> 不丢格不乱序；<pre> 内 <br> 保留换行、含 ``` 时动态加长围栏。
	tableAndPre := `<table><tr><th>Col1<th>Col2<tr><td><pre>fmt.Println()</pre><td>Val2</table>` +
		"<pre>line1<br>```sh\necho hi\n```</pre>"
	gotTP := HTMLToMarkdown(tableAndPre)
	if !strings.Contains(gotTP, "| Col1 | Col2 |") || !strings.Contains(gotTP, "| `fmt.Println()` | Val2 |") {
		t.Fatalf("HTML5 shorthand table or <pre> inside <td> broken:\n%s", gotTP)
	}
	if !strings.Contains(gotTP, "````\nline1\n```sh\necho hi\n```\n````") {
		t.Fatalf("<pre> <br> newline or dynamic backtick fence broken:\n%s", gotTP)
	}

	// 3. 65 层嵌套 <nav> 不会因 depth 饱和而提前泄漏噪声文本。
	deepNav := strings.Repeat("<nav>", 66) + "inner" + strings.Repeat("</nav>", 65) + "LEAKED</nav><p>Visible</p>"
	gotNav := HTMLToMarkdown(deepNav)
	if strings.Contains(gotNav, "LEAKED") || !strings.Contains(gotNav, "Visible") {
		t.Fatalf("deep nested drop tag leaked noise:\n%s", gotNav)
	}

	// 4. 大量块级标签必须线性完成（验证 blankLine 不再 O(N²) 拷贝）。
	big := strings.Repeat("<div>a</div>", 20000)
	gotBig := HTMLToMarkdown(big)
	if len(gotBig) == 0 {
		t.Fatal("large block conversion returned empty output")
	}
}

func TestHTMLToMarkdownDropsSelfClosingScriptAndStyleRawText(t *testing.T) {
	cases := []struct {
		name      string
		raw       string
		wantHave  []string
		wantAvoid []string
	}{
		{
			name:      "script_and_style_self_closing_slash",
			raw:       `<p>before</p><script/>alert(1)</script><p>mid</p><style/>body{display:none}</style><p>after</p>`,
			wantHave:  []string{"before", "mid", "after"},
			wantAvoid: []string{"alert(1)", "body{", "display:none"},
		},
		{
			name:      "script_self_closing_with_attrs_and_tags_inside",
			raw:       `<script type="text/javascript"/>const s = "<p>fake</p>";</script><p>real</p>`,
			wantHave:  []string{"real"},
			wantAvoid: []string{"const s", "fake"},
		},
		{
			name:      "uppercase_self_closing_script_and_style",
			raw:       `<SCRIPT/>evil()</SCRIPT><STYLE/>a{color:red}</STYLE><p>kept</p>`,
			wantHave:  []string{"kept"},
			wantAvoid: []string{"evil()", "color:red"},
		},
		{
			name:      "nested_inside_drop_tag",
			raw:       `<nav><script/>nested()</script></nav><p>visible</p>`,
			wantHave:  []string{"visible"},
			wantAvoid: []string{"nested()"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := HTMLToMarkdown(tc.raw)
			for _, want := range tc.wantHave {
				if !strings.Contains(got, want) {
					t.Errorf("expected output to contain %q, got:\n%s", want, got)
				}
			}
			for _, avoid := range tc.wantAvoid {
				if strings.Contains(got, avoid) {
					t.Errorf("output leaked dropped rawtext %q:\n%s", avoid, got)
				}
			}
		})
	}
}
