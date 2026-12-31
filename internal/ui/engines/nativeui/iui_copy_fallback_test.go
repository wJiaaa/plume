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
		RenderFallback("fb-test", src, RenderOptions{Labels: labels})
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
	r, ok := tt.Find("查看源码")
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

func TestExtractFallbackContentUnquotedChartAndJSONPropsTable(t *testing.T) {
	// 提示词里的趋势图加上 style="x" 后，降级视图仍应提取出 day、n 两列和全部数据行。
	chartSrc := `<Card title="最近七天报名人数趋势">
<Chart name="p" kind="area" x="day" y="n" data={[{day:"12/14",n:42},{day:"12/15",n:61}]} style="x"/>
<Stat label="累计报名" value={sum(p.values)} unit="人"/>
<Text tone="muted">日均 {round(avg(p.values),1)} 人 · 最高 {max(p.values)} 人</Text>
</Card>`
	fbChart := ExtractFallbackContent(chartSrc)
	if !strings.Contains(strings.Join(fbChart.Lines, "\n"), "最近七天报名人数趋势") {
		t.Fatalf("chart fallback missing card title: %+v", fbChart.Lines)
	}
	if len(fbChart.Tables) != 1 {
		t.Fatalf("expected 1 chart data table, got %+v", fbChart.Tables)
	}
	tbl := fbChart.Tables[0]
	if strings.Join(tbl.Headers, ",") != "day,n" {
		t.Fatalf("expected headers day,n, got %v", tbl.Headers)
	}
	if len(tbl.Rows) != 2 || strings.Join(tbl.Rows[0], ",") != "12/14,42" || strings.Join(tbl.Rows[1], ",") != "12/15,61" {
		t.Fatalf("unexpected chart fallback rows: %+v", tbl.Rows)
	}

	// JSON props 写法的 Table 应能提取出标题、表头和全部行。
	propsJSON := `{"type":"Table","props":{"title":"月度账单","columns":["类目","金额"],"rows":[["餐饮",120],["交通",35]]}}`
	fbProps := ExtractFallbackContent(propsJSON)
	if !strings.Contains(strings.Join(fbProps.Lines, "\n"), "月度账单") {
		t.Fatalf("json props table missing title: %+v", fbProps.Lines)
	}
	if len(fbProps.Tables) != 1 {
		t.Fatalf("expected 1 table from JSON props, got %+v", fbProps.Tables)
	}
	pt := fbProps.Tables[0]
	if strings.Join(pt.Headers, ",") != "类目,金额" {
		t.Fatalf("expected headers 类目,金额, got %v", pt.Headers)
	}
	if len(pt.Rows) != 2 || strings.Join(pt.Rows[0], ",") != "餐饮,120" || strings.Join(pt.Rows[1], ",") != "交通,35" {
		t.Fatalf("unexpected json props rows: %+v", pt.Rows)
	}
}

func TestFallbackShowsOnlyWhatReadsOnItsOwn(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		want      []string
		tables    int
	}{
		{"只有图形和控件", `<Card title="李萨如曲线 · Lissajous"><Figure label="双向简谐振动合成"><Label at={[0,0]} text="原点"/></Figure><Slider name="a" label="水平振动频率"/><Button do="a = 1">圆形</Button></Card>`, nil, 0},
		{"成段文字", `<Card title="说明"><Text>两个方向的振动合成一条曲线。</Text><Button>圆形</Button></Card>`, []string{"说明", "两个方向的振动合成一条曲线。"}, 0},
		{"表格带标题", `<Card title="报名"><Table columns={["名称"]} rows={[["甲"]]}/><Slider label="人数"/></Card>`, []string{"报名"}, 1},
		{"属性里的正文", `<Callout title="注意" text="先保存再关闭"/>`, []string{"注意", "先保存再关闭"}, 0},
		{"标签没闭合", `<Card title="说明"><Text>第一段<Text>第二段</Text>`, []string{"说明", "第一段", "第二段"}, 0},
		{"没有标签", "只是一段话", []string{"只是一段话"}, 0},
	} {
		fb := ExtractFallbackContent(tc.src)
		if strings.Join(fb.Prose, "|") != strings.Join(tc.want, "|") || len(fb.Tables) != tc.tables {
			t.Errorf("%s：显示 %q、表格 %d 个，应为 %q、%d 个", tc.name, fb.Prose, len(fb.Tables), tc.want, tc.tables)
		}
	}
	if fb := ExtractFallbackContent(`<Slider label="水平振动频率"/>`); len(fb.Lines) != 1 {
		t.Fatalf("复制时仍要保留全部文字：%q", fb.Lines)
	}
}

func TestRenderFallbackOffersRedrawOnlyWhenAllowed(t *testing.T) {
	const src = `<Card title="李萨如曲线"><Slider label="相位差"/><Button>蝴蝶结</Button></Card>`
	labels := Labels{NodeError: "这部分没画出来", ViewSource: "查看源码", Redraw: "重新画"}
	allowed := ui.NewSignal(true)
	asked := 0
	tt := ui.NewTester(func() {
		RenderFallback("fb-redraw", src, RenderOptions{Labels: labels, CanRedraw: allowed.Get, OnRedraw: func() { asked++ }})
	}, 720, 300)
	defer tt.Close()
	tt.Frame()
	if got := strings.Join(tt.Texts(), "|"); got != "这部分没画出来|重新画|查看源码" {
		t.Fatalf("失败时只应有一行提示和两个按钮，实际=%q", got)
	}
	clickByText(t, tt, "重新画")
	tt.Frame()
	if asked != 1 {
		t.Fatalf("点一次应只请求一次，实际=%d", asked)
	}
	allowed.Set(false)
	tt.Frame()
	if tt.HasText("重新画") || !tt.HasText("查看源码") {
		t.Fatalf("不能发送时应收起「重新画」，实际=%q", tt.Texts())
	}
	clickByText(t, tt, "查看源码")
	tt.Frame()
	if !tt.HasText("蝴蝶结") {
		t.Fatalf("展开后应能看到源码，实际=%q", tt.Texts())
	}
	clickByText(t, tt, "查看源码")
	tt.Frame()
	if tt.HasText("蝴蝶结") {
		t.Fatal("再点一次应收起源码")
	}
	assertCleanReactive(t, tt)
}
