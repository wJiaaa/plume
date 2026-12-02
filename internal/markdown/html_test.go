package markdown

import (
	"strings"
	"testing"
)

func TestParseHTMLContainerKeepsOnlySafeStructure(t *testing.T) {
	got, ok := ParseHTMLContainer(`<div align="center" style="color:red">
<a href="https://example.com">徽章</a>
</div>`)
	if !ok {
		t.Fatal("合法容器解析失败")
	}
	if got.Tag != "div" || got.Align != HTMLAlignCenter || got.Body == "" {
		t.Fatalf("容器结构异常：%+v", got)
	}
	if _, ok := ParseHTMLContainer(`<script>alert(1)</script>`); ok {
		t.Fatal("script 不应被识别为安全容器")
	}
	if _, ok := ParseHTMLContainer(`<div>一</div><div>二</div>`); ok {
		t.Fatal("并列容器不应被单个容器解析")
	}
}

func TestParseHTMLContainerSupportsNestedContainers(t *testing.T) {
	got, ok := ParseHTMLContainer(`<section><div><p>正文</p></div></section>`)
	if !ok || got.Body != `<div><p>正文</p></div>` {
		t.Fatalf("嵌套容器解析异常：ok=%v body=%q", ok, got.Body)
	}
}

func TestParseHTMLDetailsExtractsMarkdownSummarySafely(t *testing.T) {
	got, ok := ParseHTMLDetails("<details open>\n<summary>**查看** &amp; 展开</summary>\n\n```text\n<script>not code</script>\n```\n</details>")
	if !ok || !got.Open || got.Summary != "**查看** & 展开" {
		t.Fatalf("details 头部解析异常：ok=%v value=%+v", ok, got)
	}
	if got.Body == "" || got.Body == got.Summary {
		t.Fatalf("details 正文丢失：%q", got.Body)
	}
	if _, ok := ParseHTMLDetails(`<details><summary>半截</summary>`); ok {
		t.Fatal("未闭合 details 不应解析成功")
	}
	if _, ok := ParseHTMLDetails(`<details><summary>一</summary>a</details><details>b</details>`); ok {
		t.Fatal("并列 details 不应被吞并")
	}
}

func TestParseHTMLDetailsEscapesHTMLInSummary(t *testing.T) {
	got, ok := ParseHTMLDetails(`<details><summary>**safe** <script>alert(1)</script></summary>正文</details>`)
	if !ok || strings.Contains(got.Summary, "<script>") || got.Summary != "**safe** alert(1)" {
		t.Fatalf("summary 应保留 Markdown 文本并移除不可信 HTML 标签：ok=%v summary=%q", ok, got.Summary)
	}
}

func TestParseHTMLDetailsAllowsSummaryWithoutMarkup(t *testing.T) {
	got, ok := ParseHTMLDetails(`<details><summary>默认</summary>正文</details>`)
	if !ok || got.Summary != "默认" || got.Body != "正文" || got.Open {
		t.Fatalf("details 默认状态异常：ok=%v value=%+v", ok, got)
	}
}
