// dsl_iui_test.go 覆盖宽容解析、表达式扩展、State/Calc/If 求值、步数上限与裸文字路径保号。
package nativeui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"plume/internal/ui/engines/nativeui/dsl"
	"plume/internal/ui/engines/nativeui/figure"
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
		{"(total/7).toFixed(2)", "14.29"},
		{`total.toFixed(0) + " 元"`, "100 元"},
		{"nums.length", "3"},
		{"nums[1].toString()", "20"},
		{"not (total > 50)", "false"},
		{"total > 50 and used > 50 or used == 37", "true"},
		{"total > 50 && not used", "false"},
	}
	for _, tc := range cases {
		got, err := dsl.EvalExpr(tc.expr, scope)
		if err != nil {
			t.Fatalf("EvalExpr(%q) failed: %v", tc.expr, err)
		}
		if dsl.FormatAny(got) != tc.want {
			t.Fatalf("EvalExpr(%q) = %q, want %q", tc.expr, dsl.FormatAny(got), tc.want)
		}
	}

	// 插值使用 scanBalanced：引号内含 } 或对象字面量不得提前截断。
	tpl := `结果：{total-used > 50 ? "a}b" : "c"}`
	if got := dsl.Interpolate(tpl, scope); got != "结果：a}b" {
		t.Fatalf("Interpolate balanced failed: got %q", got)
	}

	// range 超过 500 项报错。
	if _, err := dsl.EvalExpr("range(0, 500)", nil); err == nil || !strings.Contains(err.Error(), "limit_range") {
		t.Fatalf("expected range(0,500) to exceed MaxRangeItems, got err=%v", err)
	}

	// 20 万步上限：500 * 500 > 200k。
	if _, err := dsl.EvalExpr("map(range(1, 500), i, sum(range(1, 500)))", nil); err == nil || !strings.Contains(err.Error(), "eval_steps") {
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
	if got := len(dsl.ToSlice(cRoots[0].Props["data"])); got != 2 {
		t.Fatalf("expected 2 completed chart points, got %d", got)
	}

	streamTable := `<Table columns=["名称","值"] rows=[["a",1],["b",2],["c"`
	tRoots, _, _, err := ResolveLenient(streamTable, nil, true)
	if err != nil || len(tRoots) != 1 || !tRoots[0].PartialData {
		t.Fatalf("expected partial Table root, err=%v roots=%+v", err, tRoots)
	}
	if got := len(dsl.ToSlice(tRoots[0].Props["rows"])); got != 2 {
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

func TestPlainCoordinateSpellings(t *testing.T) {
	for name, shape := range map[string]string{
		"线段四个坐标":  `<Line x1={0} y1={0} x2={2} y2={3}/>`,
		"圆心分开写":   `<Circle cx={1} cy={1} r={1}/>`,
		"点的坐标分开写": `<Point x={1} y={2}/>`,
		"多边形写成文字": `<Polygon points="0,0 5,0 5,3"/>`,
		"漏写外层方括号": `<Polygon points={[[0-1,0],[2,0],[2,1+1]}/>`,
	} {
		t.Run(name, func(t *testing.T) {
			src := `<Figure label="图" x={[-1,6]} y={[-1,6]}>` + shape + `</Figure>`
			if got := BlockProblems(src); len(got) > 0 {
				t.Fatalf("应能直接画出，却报 %v", got)
			}
		})
	}
}

func TestLineAcrossTheFigureKeepsItsRange(t *testing.T) {
	src := `<Figure label="抛物线" x={[-7,7]} y={[-8,8]}><Curve fn="x*x-4"/><Line from={[1,-20]} to={[1,20]}/><Line from={[0,0]} to={[90,30]}/></Figure>`
	if got := BlockProblems(src); len(got) > 0 {
		t.Fatalf("贯穿画面的直线不该算越界：%v", got)
	}
}

func TestQuotesInsideQuotes(t *testing.T) {
	for src, want := range map[string]string{
		`<Text text="把旋转"摊平"：高度变化" tone="muted"/>`: `把旋转"摊平"：高度变化`,
		`<Text text="这叫"摊平"" tone="muted"/>`:       `这叫"摊平"`,
		`<Text text="普通文字" tone="muted"/>`:         `普通文字`,
	} {
		nodes, _, diags, err := ResolveLenient(src, nil, false)
		if err != nil || len(diags) > 0 || len(nodes) != 1 {
			t.Fatalf("%s: err=%v diags=%v", src, err, diags)
		}
		if got := dsl.PropString(nodes[0].Props, "text"); got != want || dsl.PropString(nodes[0].Props, "tone") != "muted" {
			t.Fatalf("%s: 读成 %q %v", src, got, nodes[0].Props)
		}
	}
}

func TestOverflowingFormulaGoesBackToTheModel(t *testing.T) {
	src := `<State a={1000000} r={3.1} y={30}/><Calc m={a*r/100/12} k={pow(1+m,y*12)} p={a*m*k/(k-1)}/><Stat label="月供" value={round(p)}/>`
	got := BlockProblems(src)
	if len(got) != 1 || !strings.Contains(got[0], "too_big") {
		t.Fatalf("算到溢出的公式应退回重写，得到 %v", got)
	}
	fixed := strings.Replace(src, "m={a*r/100/12}", "m={r/100/12}", 1)
	if got := BlockProblems(fixed); len(got) > 0 {
		t.Fatalf("正确的公式被误报：%v", got)
	}
}

func TestSliderKeepsTheGivenStart(t *testing.T) {
	src := `<Slider name="total" min={100} max={1000} step={10} default={688}/><Stat label="总额" value={total}/>`
	nodes, _, _, err := ResolveLenient(src, nil, false)
	if err != nil || len(nodes) != 2 {
		t.Fatal(err)
	}
	if got := statTextOf(nodes[1].Props).value; got != "688" {
		t.Fatalf("初始值应与题目一致，得到 %s", got)
	}
}

func TestParallelSignUsesACompleteGlyph(t *testing.T) {
	nodes, _, _, err := ResolveLenient(`<Text text="a∥b"/>`, nil, false)
	if err != nil || dsl.PropString(nodes[0].Props, "text") != "a‖b" {
		t.Fatal(err, nodes[0].Props)
	}
}

func TestCommonSlipsAreReadAsMeant(t *testing.T) {
	pairs := map[string][2]float64{
		`at={2 55.3}`: {2, 55.3}, `at="0 3"`: {0, 3}, `at={mu 0}`: {4, 0}, `at={mu {3-1}}`: {4, 2}, `at={mu -1}`: {4, -1},
		`at={mu - 1, 2}`: {3, 2}, `at={max(1, mu) 2 + 1}`: {4, 3},
	}
	for attr, want := range pairs {
		nodes, _, diags, err := ResolveLenient(`<State mu={4}/><Figure><Point `+attr+`/></Figure>`, nil, false)
		if err != nil || len(diags) > 0 || len(nodes) != 1 {
			t.Fatalf("%s: err=%v diags=%v", attr, err, diags)
		}
		got := dsl.ToSlice(plainCoordinates(nodes[0].Children[0].Props)["at"])
		if len(got) != 2 || fmt.Sprint(got[0]) != fmt.Sprint(want[0]) || fmt.Sprint(got[1]) != fmt.Sprint(want[1]) {
			t.Fatalf("%s: 读成 %v", attr, got)
		}
	}
	nodes, _, diags, err := ResolveLenient(`<Text text={"漏写了右括号。"/><Text text="下一段"/>`, nil, false)
	if err != nil || len(diags) > 0 || len(nodes) != 2 || dsl.PropString(nodes[0].Props, "text") != "漏写了右括号。" {
		t.Fatalf("漏写右花括号：%v %v %v", nodes, diags, err)
	}
	src := `<Weather place="上海" temp={6} text="阴" humidity={65} wind="北风 3 级"><Day label="今天" text="阴" high={9} low={5} hours={[[8,5,阴],[10,6,多云]]}/></Weather>`
	if got := BlockProblems(src); len(got) > 0 {
		t.Fatalf("逐时天气漏了引号应直接认：%v", got)
	}
	nodes, _, _, _ = ResolveLenient(src, nil, false)
	w, _ := weatherFromNode(nodes[0].Props, nodes[0].Children)
	if w.Humidity != "65%" || !slices.Equal(w.Facts, []string{"北风 3 级"}) || w.Days[0].Hours[1].Sky != figure.SkyPartly {
		t.Fatalf("湿度 %q，补充 %v，逐时 %v", w.Humidity, w.Facts, w.Days[0].Hours)
	}
}

func TestFormattedNumbersStillCount(t *testing.T) {
	src := `<State amt={100} rate={3.1} years={30}/><Calc bmi={num(9.5,1)}/>` +
		`<Stat label="每月还款" value={round(num(amt*10000*pow(1+rate/1200,years*12)*rate/1200/(pow(1+rate/1200,years*12)-1)),2)} unit="元"/>` +
		`<Text text={bmi > 24 ? "超重" : "正常"}/><Text text={num(9000) < num(10000) ? "少" : "多"}/><Stat label="对称轴" value={2} unit="x ="/>`
	nodes, _, diags, err := ResolveLenient(src, nil, false)
	if err != nil || len(diags) > 0 || len(nodes) != 4 {
		t.Fatal(err, diags, len(nodes))
	}
	if got := statTextOf(nodes[0].Props).value; got != "4,270.16 元" {
		t.Fatalf("带千分位的数再取整应保持原值，得到 %q", got)
	}
	if a, b := dsl.PropString(nodes[1].Props, "text"), dsl.PropString(nodes[2].Props, "text"); a != "正常" || b != "少" {
		t.Fatalf("写成文字的数字应按大小比较，得到 %q %q", a, b)
	}
	if got := statTextOf(nodes[3].Props).value; got != "x = 2" {
		t.Fatalf("得到 %q", got)
	}
}
