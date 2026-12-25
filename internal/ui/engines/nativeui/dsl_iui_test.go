// dsl_iui_test.go 覆盖宽容解析、表达式扩展、State/Calc/If 求值、步数上限与裸文字路径保号。
package nativeui

import (
	"fmt"
	"strings"
	"testing"
)

func TestExprExtensionsAndLiterals(t *testing.T) {
	scope := map[string]any{
		"total":  100.0,
		"used":   37.0,
		"my-var": 9.0,
		"nums":   []any{10.0, 20.0, 30.0},
	}
	cases := []struct {
		expr string
		want string
	}{
		{"total-used", "63"},
		{"total-used-3", "60"},
		{"my-var+1", "10"},
		{"avg(nums)", "20"},
		{"min(nums)", "10"},
		{"max(nums)", "30"},
		{"min(5, nums)", "5"},
		{"floor(3.9)", "3"},
		{"ceil(3.1)", "4"},
		{"pow(2, 10)", "1024"},
		{"round(93.857, 1)", "93.9"},
		{"num(1234567.89, 2)", "1,234,567.89"},
		{"num(-12345.6, 1)", "-12,345.6"},
		{"num(657, 0)", "657"},
		{"len(range(1, 5))", "5"},
		{"sum(range(5, 1))", "15"},
		{`map(range(1, 3), i, {day:"周一", n:i*2})[2].n`, "6"},
		{`map(range(1, 2), i, {day:"周一", n:i*2})[0].day`, "周一"},
		{`{ok: true, val: 1+2}.val`, "3"},
	}
	for _, tc := range cases {
		got, err := EvalExpr(tc.expr, scope)
		if err != nil {
			t.Fatalf("EvalExpr(%q) failed: %v", tc.expr, err)
		}
		if formatAny(got) != tc.want {
			t.Fatalf("EvalExpr(%q) = %q, want %q", tc.expr, formatAny(got), tc.want)
		}
	}

	// 插值使用 scanBalanced：引号内含 } 或对象字面量不得提前截断。
	tpl := `结果：{total-used > 50 ? "a}b" : "c"}`
	if got := Interpolate(tpl, scope); got != "结果：a}b" {
		t.Fatalf("Interpolate balanced failed: got %q", got)
	}

	// range 超过 500 项报错。
	if _, err := EvalExpr("range(0, 500)", nil); err == nil || !strings.Contains(err.Error(), "limit_range") {
		t.Fatalf("expected range(0,500) to exceed MaxRangeItems, got err=%v", err)
	}

	// 20 万步上限：500 * 500 > 200k。
	if _, err := EvalExpr("map(range(1, 500), i, sum(range(1, 500)))", nil); err == nil || !strings.Contains(err.Error(), "eval_steps") {
		t.Fatalf("expected step limit error, got err=%v", err)
	}
}

func TestLenientParseStreamingAndRecovery(t *testing.T) {
	// 1. 到结尾自动补全 + 错配闭合标签找最近祖先 + 未知标签画子内容 + 未知属性忽略 + a < b 当文字。
	src := `<Card title="标题" bogus="1">
  <UnknownWrap>
    <Text>条件 a < b 且 c < 10</Text>
    <Stack>
      <Text>未闭合栈
  </Card>
  </NotOpened>`
	roots, _, diags, err := ResolveLenient(src, nil, false)
	if err != nil {
		t.Fatalf("ResolveLenient unexpected fatal error: %v", err)
	}
	if len(roots) != 1 || roots[0].Type != CompCard {
		t.Fatalf("expected single Card root, got %+v", roots)
	}
	if _, hasBogus := roots[0].Props["bogus"]; hasBogus {
		t.Fatalf("unknown attr bogus should be ignored")
	}
	if len(diags) == 0 {
		t.Fatalf("expected diagnostics for repaired issues")
	}
	if roots[0].Children[0].Type != CompText || !strings.Contains(roots[0].Children[0].Text, "a < b") {
		t.Fatalf("expected unwrapped Text containing 'a < b', got %+v", roots[0].Children[0])
	}

	// 2. 支持不带花括号 data=[...] 及 Chart.data / Table.rows 流式部分元素先画。
	streamChart := `<Chart kind="area" x="day" y="n" data=[{day:"12/14",n:42},{day:"12/15",n:61},{day:"12/16"`
	cRoots, _, _, err := ResolveLenient(streamChart, nil, true)
	if err != nil || len(cRoots) != 1 || !cRoots[0].PartialData {
		t.Fatalf("expected partial Chart root, err=%v roots=%+v", err, cRoots)
	}
	if got := len(toSlice(cRoots[0].Props["data"])); got != 2 {
		t.Fatalf("expected 2 completed chart points, got %d", got)
	}

	streamTable := `<Table columns=["名称","值"] rows=[["a",1],["b",2],["c"`
	tRoots, _, _, err := ResolveLenient(streamTable, nil, true)
	if err != nil || len(tRoots) != 1 || !tRoots[0].PartialData {
		t.Fatalf("expected partial Table root, err=%v roots=%+v", err, tRoots)
	}
	if got := len(toSlice(tRoots[0].Props["rows"])); got != 2 {
		t.Fatalf("expected 2 completed table rows, got %d", got)
	}

	// 3. 普通标签开始标签没写完不画；Row 未闭合先不画。
	unfin := `<Card title="T"><Text>好</Text><Button label="未写完`
	uRoots, _, _, err := ResolveLenient(unfin, nil, true)
	if err != nil || len(uRoots[0].Children) != 1 {
		t.Fatalf("unfinished Button should not render, got %+v err=%v", uRoots, err)
	}
	openRow := `<Card><Text>上</Text><Row><Text>内</Text>`
	rRoots, _, _, err := ResolveLenient(openRow, nil, true)
	if err != nil || len(rRoots[0].Children) != 1 {
		t.Fatalf("unclosed Row should wait until closed, got %+v err=%v", rRoots, err)
	}

	// 4. 容器裸文字合成 Text，不占原有序号（旧按钮 Path 保持不变）。
	withoutBare := `<Card><Button send="ok">提交</Button></Card>`
	withBare := `<Card>说明文字<Button send="ok">提交</Button></Card>`
	b1, _, _, _ := ResolveLenient(withoutBare, nil, false)
	b2, _, _, _ := ResolveLenient(withBare, nil, false)
	if b1[0].Children[0].Path != b2[0].Children[1].Path {
		t.Fatalf("bare text shifted button path: %q vs %q", b1[0].Children[0].Path, b2[0].Children[1].Path)
	}
	if !b2[0].Children[0].Synthetic {
		t.Fatalf("bare text node must be marked Synthetic")
	}

	// 5. 安全禁令和嵌套上限仍整块失败；流式半截属性名不误杀。
	if _, _, _, err := ResolveLenient(`<Card style="color:red" />`, nil, false); err == nil {
		t.Fatal("style prop must fail fatally")
	}
	if _, _, _, err := ResolveLenient(`<Card on`, nil, true); err != nil {
		t.Fatalf("incomplete streaming attr 'on' must not fail fatally: %v", err)
	}
	deep := strings.Repeat("<Stack>", 40) + strings.Repeat("</Stack>", 40)
	if _, _, _, err := ResolveLenient(deep, nil, false); err == nil || !strings.Contains(err.Error(), "max_depth") {
		t.Fatalf("expected max_depth error, got %v", err)
	}

	// 6. 单属性求值错误只丢该属性并记录诊断；State/Calc/If 与两遍默认值收集。
	stateSrc := `<Card title="人数" subtitle={badFunc()}>
  <State people={4} />
  <Calc total={people*50} doubled={total*2} />
  <Text>提前引用：{sliderVal}</Text>
  <Slider name="sliderVal" default={7} min="0" max="10" />
  <Text>合计：{total}/{doubled}</Text>
  <If when={people == 4}><Text>四人档</Text></If>
</Card>`
	if _, _, _, err := ResolveLenient(stateSrc, nil, false); err == nil || !strings.Contains(err.Error(), "forbidden_call") {
		t.Fatalf("forbidden_call must fail fatally even on single attr, got %v", err)
	}
	okStateSrc := fmt.Sprintf(`<Card title="人数" subtitle={badObj.x + (}>
  <State people={4} />
  <Calc total={people*50} doubled={total*2} />
  <Text>提前引用：{sliderVal}</Text>
  <Slider name="sliderVal" default={7} min="0" max="10" />
  <Text>合计：{total}/{doubled}</Text>
  <If when={people == 4}><Text>四人档</Text></If>
</Card>`)
	sRoots, defs, sDiags, err := ResolveLenient(okStateSrc, nil, false)
	if err != nil {
		t.Fatalf("non-fatal attr error should drop only that attr, got %v", err)
	}
	if _, hasSub := sRoots[0].Props["subtitle"]; hasSub {
		t.Fatalf("bad subtitle attr should be dropped")
	}
	if len(sDiags) == 0 {
		t.Fatalf("expected diagnostic for dropped subtitle attr")
	}
	if defs["people"] != float64(4) || defs["sliderVal"] != float64(7) {
		t.Fatalf("unexpected defaults: %+v", defs)
	}
	if got := sRoots[0].Children[0].Text; got != "提前引用：7" {
		t.Fatalf("expected 2-pass default resolution, got %q", got)
	}
	if got := sRoots[0].Children[2].Text; got != "合计：200/400" {
		t.Fatalf("expected ordered Calc evaluation, got %q", got)
	}
	if got := sRoots[0].Children[3].Text; got != "四人档" {
		t.Fatalf("expected If branch rendered, got %q", got)
	}

	// 7. 畸形闭合标签跳过至 '>'，不得把残留属性漏进正文，且不吞后续合法标签。
	malRoots, _, malDiags, err := ResolveLenient(`<Card><Text>前</Text foo><Text>后</Text></Card>`, nil, false)
	if err != nil || len(malRoots) != 1 || len(malRoots[0].Children) != 2 {
		t.Fatalf("malformed close tag broke tree: err=%v roots=%+v", err, malRoots)
	}
	if malRoots[0].Children[0].Text != "前" || malRoots[0].Children[1].Text != "后" || len(malDiags) == 0 {
		t.Fatalf("malformed close tag leaked text or missed diag: kids=%+v diags=%+v", malRoots[0].Children, malDiags)
	}
}
