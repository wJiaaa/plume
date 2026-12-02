package markdown

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestSafeHTMLContainersAndDetailsRenderNestedMarkdown(t *testing.T) {
	source := "<details open>\n<summary>**展开** &amp; 说明</summary>\n正文 `code`\n</details>\n\n<div align=\"center\">**容器**</div>"
	opts := &Options{}
	tt := ui.NewTester(func(c *ui.Context) {
		opts.Block = func(c *ui.Context, d *parser.Document, i int) bool {
			raw := strings.TrimRight(d.Lines(i), "\n")
			if details, ok := ParseHTMLDetails(raw); ok {
				ui.Column(c).Children(func() {
					View(c.Key("details-summary"), details.Summary, opts)
					View(c.Key("details-body"), details.Body, opts)
				})
				return true
			}
			if container, ok := ParseHTMLContainer(raw); ok {
				ui.Column(c).Children(func() { View(c.Key("html-body"), container.Body, opts) })
				return true
			}
			return false
		}
		View(c, source, opts)
	}, 600, 240)
	tt.Frame()
	for _, text := range []string{"展开", "说明", "正文", "code", "容器"} {
		if !tt.HasText(text) {
			t.Fatalf("安全 HTML 嵌套 Markdown 未渲染 %q，画面为 %q", text, tt.Texts())
		}
	}
}
