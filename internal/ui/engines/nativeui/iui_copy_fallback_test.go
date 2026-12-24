// iui_copy_fallback_test.go 验证宽容模式复制、按行号取状态复制、以及整块失败提取与默认收起源码降级视图。
package nativeui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestRenderBlockForCopyLenientAndAtLine(t *testing.T) {
	// 缺少闭合标签且带未知属性：宽容模式仍可修复并带出用户改过的值。
	src := `<Card title="清单" foo="bar">
<Input name="env" label="环境" default="dev" />
<Text>当前环境 {env}</Text>`
	st := NewBlockState()
	st.SetValue("env", "staging")
	got := RenderBlockForCopy(src, st)
	if !strings.Contains(got, "环境: staging") || !strings.Contains(got, "当前环境 staging") {
		t.Fatalf("lenient copy lost repaired content or edited value:\n%s", got)
	}

	// 按 1-based 行号对齐状态（前置一个 go 代码块后，ui 围栏从第 7 行开始）。
	md := strings.Join([]string{
		"说明",         // 1
		"",           // 2
		"```go",      // 3
		"println(1)", // 4
		"```",        // 5
		"",           // 6
		"```ui",      // 7
		`<Slider name="ratio" label="比例" min="0" max="100" default="10" />`,
		"```",
	}, "\n")
	var seenLines []int
	out := RenderMarkdownForCopyAtLine(md, func(line int) *BlockState {
		seenLines = append(seenLines, line)
		s := NewBlockState()
		s.SetValue("ratio", float64(75))
		return s
	})
	if len(seenLines) != 1 || seenLines[0] != 7 {
		t.Fatalf("expected ui fence start line 7, got %v", seenLines)
	}
	if !strings.Contains(out, "比例: 75") {
		t.Fatalf("expected updated slider value in copy output:\n%s", out)
	}
}

func TestExtractFallbackContentTagJSONAndTruncate200(t *testing.T) {
	tagSrc := `<Card title="报表说明">
<Text>第一段正文</Text>
<Button onclick="alert(1)" send="secret" label="忽略敏感属性" />
<Table columns='["名称","数量"]' rows='[["苹果",3],["香蕉",5]]' />
</Card>`
	fb := ExtractFallbackContent(tagSrc)
	joined := strings.Join(fb.Lines, "\n")
	if !strings.Contains(joined, "报表说明") || !strings.Contains(joined, "第一段正文") {
		t.Fatalf("tag fallback missing readable text: %+v", fb.Lines)
	}
	if strings.Contains(joined, "alert(1)") || strings.Contains(joined, "secret") {
		t.Fatalf("tag fallback leaked unsafe/action attrs: %+v", fb.Lines)
	}
	if len(fb.Tables) != 1 || len(fb.Tables[0].Rows) != 2 || fb.Tables[0].Headers[0] != "名称" {
		t.Fatalf("tag fallback table mismatch: %+v", fb.Tables)
	}

	jsonSrc := `{"title":"JSON卡片","children":[{"text":"说明文字"},{"columns":["A","B"],"rows":[["1","2"]]}]}`
	fbj := ExtractFallbackContent(jsonSrc)
	if len(fbj.Lines) < 2 || len(fbj.Tables) != 1 {
		t.Fatalf("json fallback mismatch: %+v", fbj)
	}

	var many strings.Builder
	many.WriteString("<Stack>\n")
	for i := 0; i < 250; i++ {
		fmt.Fprintf(&many, "<Text>第 %d 行内容</Text>\n", i+1)
	}
	many.WriteString("</Stack>")
	fbLong := ExtractFallbackContent(many.String())
	if !fbLong.Truncated || len(fbLong.Lines) != FallbackMaxLines {
		t.Fatalf("expected truncated at %d lines, got truncated=%v len=%d", FallbackMaxLines, fbLong.Truncated, len(fbLong.Lines))
	}
}

func TestRenderFallbackDefaultCollapsedAndExpand(t *testing.T) {
	var many strings.Builder
	for i := 0; i < 210; i++ {
		fmt.Fprintf(&many, "说明第%d行\n", i+1)
	}
	src := many.String() + `<Button onclick="alert(1)">点我</Button>`
	labels := Labels{
		NodeError:         "此部分未能正常显示",
		ViewSource:        "查看源码",
		FallbackTruncated: "（已显示前 {limit} 行）",
	}
	tt := ui.NewTester(func() {
		RenderFallback("fb-test", src, labels, true)
	}, 720, 600)
	tt.Frame()
	before := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(before, "此部分未能正常显示") {
		t.Fatalf("missing localized error header: %q", before)
	}
	if !strings.Contains(before, "（已显示前 200 行）") {
		t.Fatalf("missing truncation hint: %q", before)
	}
	if strings.Contains(before, `onclick="alert(1)"`) {
		t.Fatalf("source should be collapsed by default: %q", before)
	}
	r, ok := tt.Find("▸ 查看源码")
	if !ok {
		t.Fatalf("ViewSource toggle not found in %q", before)
	}
	tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	tt.Frame()
	after := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(after, `onclick="alert(1)"`) {
		t.Fatalf("source should appear after clicking ViewSource: %q", after)
	}
}
