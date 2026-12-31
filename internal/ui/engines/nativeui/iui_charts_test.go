// iui_charts_test.go 校验图表对真实写法的容忍度、不同种类的转换，以及数值、滑块和诊断的收拾。
package nativeui

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/nativeui/dsl"
	"plume/internal/ui/engines/nativeui/figure"
	"plume/internal/ui/tokens/theme"
)

func chartFrom(t *testing.T, src string) (*figure.Chart, chartSeriesData) {
	t.Helper()
	roots, _, diags, err := ResolveLenient(src, nil, false)
	if err != nil || len(roots) == 0 {
		t.Fatalf("解析失败：%v %+v", err, diags)
	}
	var found *ResolvedNode
	var walk func([]*ResolvedNode)
	walk = func(nodes []*ResolvedNode) {
		for _, n := range nodes {
			if n.Type == CompChart && found == nil {
				found = n
			}
			walk(n.Children)
		}
	}
	walk(roots)
	if found == nil {
		t.Fatalf("没有图表：%+v", roots)
	}
	cd := normalizeChartData(found.Props)
	return canvasChart(found.Props, cd), cd
}

func TestChartAcceptsLooseData(t *testing.T) {
	// y 写的列名不存在时改用数据里的数值列，「1,200」「5.4%」按数值读，缺的点留空而不是当成 0。
	_, cd := chartFrom(t, `<Chart kind="line" x="月份" y="value" data={[{月份:"1月",北京:"1,200",上海:5},{月份:"2月",北京:"1,300"},{月份:"3月",北京:"5.4%",上海:7}]} />`)
	if !slices.Contains(cd.yKeys, "北京") || !slices.Contains(cd.yKeys, "上海") {
		t.Fatalf("应改用实际的数值列：%v", cd.yKeys)
	}
	north, sea := cd.seriesVals[slices.Index(cd.yKeys, "北京")], cd.seriesVals[slices.Index(cd.yKeys, "上海")]
	if north[0] != 1200 || north[2] != 5.4 {
		t.Errorf("带千分位与百分号的文字应按数值读：%v", north)
	}
	if !math.IsNaN(sea[1]) {
		t.Errorf("缺失的点应留空：%v", sea)
	}
}

func TestNamesMayBeInAnyLanguage(t *testing.T) {
	src := `<Slider name="速度" min={0} max={10} default={4} /><Calc 距离={速度 * 2 - v₀} /><State v₀={1} /><Text>走了 {距离} 米，{速度-1}</Text><Button do="速度 = 速度 + 1">加速</Button>`
	if got := BlockProblems(src); len(got) > 0 {
		t.Fatalf("中文与带下标的名称应能直接用：%v", got)
	}
	tt, _ := mountLearning(t, src, NewBlockState(), 640, 400)
	if !tt.HasText("走了 7 米，3") {
		t.Errorf("计算结果不对：%q", tt.Texts())
	}
	clickAll(t, tt, "加速")
	if !tt.HasText("走了 9 米，4") {
		t.Errorf("按钮应能改中文变量：%q", tt.Texts())
	}
	less, _ := mountLearning(t, `<Text>速度<声速 时不会，v<5 时也不会</Text>`, NewBlockState(), 640, 400)
	if !less.HasText("速度<声速 时不会，v<5 时也不会") {
		t.Errorf("正文里的小于号不是标签：%q", less.Texts())
	}
	if got := strings.Join(BlockProblems(`<Text>{1，2}</Text>`), ""); !strings.Contains(got, "，") {
		t.Errorf("中文标点不是名称，报错里应写出原字：%q", got)
	}
}

func TestChartKindsReachCanvas(t *testing.T) {
	data := ` x="m" y={["a","b"]} data={[{m:"一",a:120,b:80},{m:"二",a:150,b:90}]} />`
	if c, _ := chartFrom(t, `<Chart kind="bar" stacked={true}`+data); c == nil || !c.Stacked || c.Flat {
		t.Errorf("堆叠柱：%+v", c)
	}
	if c, _ := chartFrom(t, `<Chart kind="bar" horizontal={true}`+data); c == nil || !c.Flat {
		t.Errorf("横向柱：%+v", c)
	}
	if c, _ := chartFrom(t, `<Chart kind="radar"`+data); c == nil || c.Kind != figure.ChartRadar || len(c.Series) != 2 {
		t.Errorf("雷达图：%+v", c)
	}
	if c, _ := chartFrom(t, `<Chart kind="bar" line="b" lineUnit="%"`+data); c == nil || c.Series[0].Line || !c.Series[1].Line || c.LineUnit != "%" {
		t.Errorf("指定折线的双轴：%+v", c)
	}
	if c, _ := chartFrom(t, `<Chart kind="bar" highlight={[1]}`+data); c == nil || !slices.Equal(c.Marked, []int{1}) {
		t.Errorf("突出某根柱：%+v", c)
	}
	// 两组相差悬殊时自动分两条轴；差不多大时仍并排。
	if c, _ := chartFrom(t, `<Chart kind="bar" x="m" y={["销量","占比"]} data={[{m:"一",销量:949,占比:35},{m:"二",销量:1286,占比:47}]} />`); c.Series[0].Line || !c.Series[1].Line {
		t.Errorf("相差悬殊的两组应自动双轴：%+v", c.Series)
	}
	if c, _ := chartFrom(t, `<Chart kind="bar"`+data); c.Series[0].Line || c.Series[1].Line {
		t.Errorf("大小相近的两组应并排：%+v", c.Series)
	}
	c, _ := chartFrom(t, `<Chart kind="scatter" x="身高" y="体重" group="性别" data={[{身高:170,体重:60,性别:"男",名字:"甲"},{身高:160,体重:50,性别:"女",名字:"乙"},{身高:null,体重:50,性别:"女"}]} />`)
	if c == nil || len(c.Dots) != 2 || len(c.Series) != 2 || c.Dots[0].Name != "甲" || c.Dots[1].Group != 1 {
		t.Errorf("散点应按分组着色、带名称并跳过缺失的点：%+v", c)
	}
}

func TestBadBlocksGoBackToModel(t *testing.T) {
	cases := map[string]string{
		"chart_kind":   `<Chart kind="sankey" x="a" y="b" data={[{a:"x",b:1}]} />`,
		"chart_data":   `<Chart kind="bar" x="a" y="b" data={[{a:"x",b:"无"}]} />`,
		"unknown_name": `<Slider name="v" min={0} max={9} /><Text>{v * speed}</Text>`,
		"control_idle": `<Slider name="v" label="速度" min={0} max={9} /><Text>不随它变化</Text>`,
	}
	for code, src := range cases {
		if got := strings.Join(BlockProblems(src), "\n"); !strings.Contains(got, code) {
			t.Errorf("%s 应退回重画，实际 %q", code, got)
		}
	}
	good := []string{
		`<Slider name="v" min={0} max={9} /><Text>{w}</Text><Calc w={v * 2} />`,
		`<Slider name="v" min={0} max={9} /><Button send="速度 {v}">提交</Button>`,
		`<Chart name="p" kind="bar" x="a" y="b" data={[{a:"x",b:1}]} /><Text>{p.label}</Text>`,
		`<Text>{p.label}</Text><Chart name="p" kind="bar" x="a" y="b" data={[{a:"x",b:1}]} />`,
		`<State a={[5,2,4]} /><Chart kind="bar" x="n" y="v" data={map(a, x, {n: index + 1, v: x})} />`,
	}
	for _, src := range good {
		if got := BlockProblems(src); len(got) > 0 {
			t.Errorf("%s 不应退回：%v", src, got)
		}
	}
}

func TestStatsSitTogetherAndReadCleanly(t *testing.T) {
	tt, diags := mountLearning(t, `<Stat label="月供" value={3726.4567} unit="元" delta={-120.5} /><Stat label="涨幅" value="5.4" unit="%" delta="↑ 0.3" /><Text>a &gt; b</Text>`, NewBlockState(), 640, 400)
	if len(*diags) > 0 {
		t.Fatalf("不应有诊断：%+v", *diags)
	}
	first, ok1 := tt.Find("月供")
	second, ok2 := tt.Find("涨幅")
	if !ok1 || !ok2 || first.Y != second.Y || second.X <= first.X {
		t.Errorf("相邻的数值卡应并排：%+v %+v", first, second)
	}
	all := strings.Join(tt.Texts(), "|")
	if strings.ContainsAny(all, "↑↓") || strings.Contains(all, "3726.4567") || strings.Contains(all, "3,726.4567") {
		t.Errorf("小数应收敛、箭头应换成自有图标：%s", all)
	}
	if !strings.Contains(all, "a > b") {
		t.Errorf("转义字符应还原：%s", all)
	}
}

func TestSliderStartsSomewhereUseful(t *testing.T) {
	for _, c := range []struct{ lo, hi, want float64 }{{0, 10, 5}, {-5, 5, 0}, {2, 10, 6}} {
		if got := sliderStart(map[string]any{}, c.lo, c.hi, 1); got != c.want {
			t.Errorf("%v..%v 的起点应为 %v，实际 %v", c.lo, c.hi, c.want, got)
		}
	}
	if got := sliderStart(map[string]any{"default": 3.0}, 0, 10, 1); got != 3 {
		t.Errorf("写了 default 就用它：%v", got)
	}
}

func TestSequenceStepsThrough(t *testing.T) {
	src := `<Diagram name="d" label="登录" steps={true}><Node id="u" label="用户" /><Node id="s" label="服务器" note="核对身份。" />` +
		`<Edge from="u" to="s" label="1. 发送密码" note="密码经加密通道发出。" /><Edge from="s" to="u" label="2. 返回令牌" note="令牌一小时后过期。" />` +
		`<Edge from="u" to="s" label="3. 带令牌访问" /><Edge from="s" to="u" label="4. 返回数据" /></Diagram>`
	tt, diags := mountLearning(t, src, NewBlockState(), 640, 700)
	if len(*diags) > 0 {
		t.Fatalf("不应有诊断：%+v", *diags)
	}
	clickAll(t, tt, "Next")
	if !tt.HasText("1. 发送密码") || !tt.HasText("密码经加密通道发出。") || !tt.HasText("1 / 4") {
		t.Errorf("第一步应写出消息与说明：%q", tt.Texts())
	}
	clickAll(t, tt, "Next", "Next")
	if !tt.HasText("3. 带令牌访问") || !tt.HasText("核对身份。") {
		t.Errorf("没写说明的消息应改用接收方的说明：%q", tt.Texts())
	}
	clickAll(t, tt, "Next", "Start over")
	if tt.HasText("4 / 4") || !tt.HasText("Next") {
		t.Errorf("走到头后应能从头开始：%q", tt.Texts())
	}
	clickAll(t, tt, "返回令牌")
	if !tt.HasText("令牌一小时后过期。") {
		t.Errorf("点消息应看到它的说明：%q", tt.Texts())
	}
}

func TestChecklistCountsItself(t *testing.T) {
	// 模型常把文字写进 name、把进度绑到没人改的变量上；勾选后进度仍要跟着走。
	src := `<State s1={0} /><Check name="联系搬家公司，定好时间" value={s1} /><Check name="打包衣物" value={s1} /><Check name="拍照留底" value={s1} /><Check name="退押金" value={s1} /><Progress label="进度" value={sum(s1)} max={17} />`
	if got := BlockProblems(src); len(got) > 0 {
		t.Fatalf("应能自动收拾：%v", got)
	}
	tt, _ := mountLearning(t, src, NewBlockState(), 640, 500)
	if !tt.HasText("0%") {
		t.Fatalf("开始时应为 0%%：%q", tt.Texts())
	}
	clickAll(t, tt, "打包衣物")
	if !tt.HasText("25%") {
		t.Errorf("勾一项应走四分之一：%q", tt.Texts())
	}
	// 同名又没写 value 的，各勾各的。
	tt, _ = mountLearning(t, `<Check name="done" label="甲" /><Check name="done" label="乙" /><Progress />`, NewBlockState(), 640, 300)
	clickAll(t, tt, "甲")
	if !tt.HasText("50%") {
		t.Errorf("同名的两项不应一起被勾上：%q", tt.Texts())
	}
	// 自己写对的进度保持原样。
	tt, _ = mountLearning(t, `<Check name="done" value="a">甲</Check><Check name="done" value="b">乙</Check><Calc n={len(done)} /><Progress value={n} max={4} />`, NewBlockState(), 640, 300)
	clickAll(t, tt, "甲")
	if !tt.HasText("25%") {
		t.Errorf("写了表达式的进度应按表达式：%q", tt.Texts())
	}
	if got := strings.Join(BlockProblems(`<Check name="a" />`), ""); !strings.Contains(got, "check_label") {
		t.Errorf("没有文字的勾选项应退回：%q", got)
	}
}

func TestScheduleIsNotProgress(t *testing.T) {
	src := `<Steps current={3}><Step title="宽窄巷子" time="09:30-11:30">逛</Step><Step title="春熙路" time="12:00-14:30">吃</Step><Step title="火锅" time="18:00-22:00">吃</Step></Steps>`
	roots, _, _, _ := ResolveLenient(src, nil, false)
	if _, ok := roots[0].Props["current"]; ok {
		t.Error("日程不应显示成已完成")
	}
	tt, _ := mountLearning(t, src, NewBlockState(), 640, 400)
	r, ok := tt.Find("09:30-11:30")
	if !ok || r.W < 70 {
		t.Errorf("时间应写出来并留够宽度：%+v %q", r, tt.Texts())
	}
	// 快递这类真正的进度保留当前步，时间也要写出来。
	src = `<Steps current={2}><Step title="已揽收" time="08:12" /><Step title="运输中" time="13:40" /><Step title="派送" /></Steps>`
	roots, _, _, _ = ResolveLenient(src, nil, false)
	if _, ok := roots[0].Props["current"]; !ok {
		t.Error("进度应保留当前步")
	}
	if tt, _ = mountLearning(t, src, NewBlockState(), 640, 400); !tt.HasText("08:12") {
		t.Errorf("有当前步时也要写出时间：%q", tt.Texts())
	}
}

func TestCoordinatesInBraces(t *testing.T) {
	src := `<Figure x={[-2,2]} y={[-2,2]}><Arrow from={{0,-1}} to={{0,1+0.5}} label="透镜" /></Figure>`
	if got := BlockProblems(src); len(got) > 0 {
		t.Errorf("{x, y} 写法应按坐标读：%v", got)
	}
}

func TestLooseTablesAndTitles(t *testing.T) {
	tt, diags := mountLearning(t, `<Table columns={["城市","房价"]} rows={["北京|6.5","上海|6.8"]} />`, NewBlockState(), 640, 300)
	if len(*diags) > 0 || !tt.HasText("北京") || !tt.HasText("6.8") {
		t.Errorf("整行写成一段文字的表格应能拆开：%q %+v", tt.Texts(), *diags)
	}
	if got := strings.Join(BlockProblems(`<Table columns={["城市"]} rows={[{"a":""},{"a":""}]} />`), ""); !strings.Contains(got, "table_data") {
		t.Errorf("一个字都没有的表格应退回：%q", got)
	}
	data := ` data={[{name:"房租",value:4200} {name:"吃饭",value:2600}]} />`
	if tt, _ = mountLearning(t, `<Chart name="各项金额（元）" kind="bar"`+data, NewBlockState(), 640, 300); !tt.HasText("各项金额（元）") {
		t.Errorf("写在 name 里的标题应显示出来：%q", tt.Texts())
	}
	// 横向图把两个轴写反、数据之间漏写逗号，都能读。
	c, _ := chartFrom(t, `<Chart kind="bar" horizontal={true} x="value" y="name"`+data)
	if c == nil || !slices.Equal(c.Labels, []string{"房租", "吃饭"}) || c.Series[0].Values[0] != 4200 {
		t.Errorf("写反的两个轴应对调：%+v", c)
	}
}

func TestNestedBracesAreValues(t *testing.T) {
	tt, diags := mountLearning(t, `<State a={2} /><Calc p={[{a * 3}, 0]} /><Text>{p[0]} / {p[1]}</Text>`, NewBlockState(), 640, 200)
	if len(*diags) > 0 || !tt.HasText("6 / 0") {
		t.Errorf("算式外多套一层花括号仍是数值：%q %+v", tt.Texts(), *diags)
	}
}

func TestSliderNamedLikeTime(t *testing.T) {
	at := func(src string, values map[string]any) (figureX float64, seconds float64) {
		t.Helper()
		roots, _, diags, err := ResolveLenient(src, values, false)
		if err != nil || len(diags) > 0 {
			t.Fatalf("%v %+v", err, diags)
		}
		return roots[0].Figure.Scene(0).Shapes[0].Points[0].X, roots[0].Figure.Duration
	}
	// 滑块也叫 t：不播放的图跟着滑块走，写了播放的仍按时间走。
	still := `<Figure x={[0,9]} y={[0,9]}><Point at={[t,1]} /></Figure><Slider name="t" min={0} max={8} default={5} />`
	if x, _ := at(still, map[string]any{"t": 7.0}); x != 7 {
		t.Errorf("图应跟着名为 t 的滑块：x=%v", x)
	}
	moving := `<Figure x={[0,9]} y={[0,9]} play={3}><Point at={[t,1]} /></Figure>`
	if x, d := at(moving, nil); x != 0 || d != 3 {
		t.Errorf("播放的图从 0 秒开始：x=%v d=%v", x, d)
	}
	// 用 t 写成的函数以横轴为时间；图里没有别的东西在动，就不放播放键。
	roots, _, _, _ := ResolveLenient(`<Figure x={[0,8]} y={[-60,60]} axes={true} play={3}><Curve fn="20*cos(2*t)" /><Label at={[1,40]} text="θ(t)" /></Figure>`, nil, false)
	prog := roots[0].Figure
	if fn := prog.Scene(0).Shapes[0].Fn; fn(0) != 20 || fn(math.Pi/2) > -19.9 {
		t.Errorf("以 t 为自变量的函数应画成随横轴变化的曲线：%v %v", fn(0), fn(math.Pi/2))
	}
	if prog.Duration != 0 {
		t.Errorf("没有图形随时间变化时不应有播放键：%v", prog.Duration)
	}
}

func TestOddCellsAndTones(t *testing.T) {
	_, cd := chartFrom(t, `<Chart kind="bar" x="name" y="甲" data={[{name:"性能",甲:{num:9}},{name:"续航",甲:{num:5}}]} />`)
	if cd.seriesVals[0][0] != 9 {
		t.Errorf("外面多包一层的数值应能读出：%v", cd.seriesVals)
	}
	tt, _ := mountLearning(t, `<Stat label="状态" value="静止" delta="success" />`, NewBlockState(), 400, 200)
	if tt.HasText("success") {
		t.Errorf("颜色名不应当文字显示：%q", tt.Texts())
	}
}

func TestTableCellsComputeTheirFormulas(t *testing.T) {
	src := `<State t={22} v={{"pos":1}}/><Table columns={["城市","当地时间","评价"]} rows={[["北京","{t} 时","{t < 20 ? '正常' : '偏晚'}"],["伦敦","{t - 8} 时","{a: 1}"]]}/>`
	roots, _, diags, err := ResolveLenient(src, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	rows := tableRows(roots[len(roots)-1].Props)
	if got := extractCellText(rows[0], "", 1) + extractCellText(rows[0], "", 2); got != "22 时偏晚" {
		t.Errorf("单元格里的算式应算出来，实际 %q（%v）", got, diags)
	}
	if got := extractCellText(rows[1], "", 2); got != "{a: 1}" {
		t.Errorf("算不出来的花括号应保持原文，实际 %q", got)
	}
}

func TestConditionalTextShowsOneSentence(t *testing.T) {
	src := `<State a={3} b={5}/><Text>If(a > b, "甲高 {a - b} 分", If(b > a, "乙高 {b - a} 分", "一样"))</Text>`
	roots, _, _, err := ResolveLenient(src, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := roots[len(roots)-1].Text; got != "乙高 2 分" {
		t.Errorf("应只显示成立的那一句，实际 %q", got)
	}
}

func TestQuantityColumnsLineUp(t *testing.T) {
	rows := []any{[]any{"Q1", "—", "¥1,200", "偏低"}, []any{"Q2", "+20.8%", "¥980", "12 月"}}
	for i, want := range []bool{false, true, true, false} {
		if got := quantityColumn(rows, "", i); got != want {
			t.Errorf("第 %d 列是否全为数：得到 %v，期望 %v", i, got, want)
		}
	}
}

func TestChartFindsNamesWhenOnlyValuesAreGiven(t *testing.T) {
	data := []any{map[string]any{"城市": "上海", "房价": 6.8}, map[string]any{"城市": "北京", "房价": 6.5}}
	x, y := chartKeys(map[string]any{"x": "房价"}, data)
	if x != "城市" || len(y) != 1 || y[0] != "房价" {
		t.Errorf("只写数值列时应自动找到名称列，实际 x=%q y=%v", x, y)
	}
}

func TestFigureKeepsSquaresSquareAndLabelsOnce(t *testing.T) {
	src := `<Figure x={[-5,8]} y={[-3,8]} axes={true}><Polygon points={[[3,0],[0,4],[4,7],[7,3]]} label="c²"/><Label at={[2,2]} text="c²"/><Label at={[1,1]} text="另一处"/></Figure>`
	roots, _, _, err := ResolveLenient(src, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	sc := roots[0].Figure.Scene(0)
	if !sc.Equal || len(sc.Shapes) != 2 {
		t.Errorf("正方形应等比，重复名称只留一个：equal=%v shapes=%d", sc.Equal, len(sc.Shapes))
	}
}

func TestStrayItemsReturnToTheirContainer(t *testing.T) {
	src := `<Flashcards title="动词"/><Flashcard front="a" back="1"/><Flashcard front="b" back="2"/><Text>后面</Text><Question prompt="1+1" options={["2","3"]} answer="A"/>` +
		`<Quiz><Each items={[1,2]} as="i"><Question prompt="{i}+0" options={["1","2"]} answer="A"/></Each></Quiz>`
	blk, _, err := ParseLenient(src, false)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, n := range blk.Roots {
		got = append(got, fmt.Sprintf("%s%d", n.Type, len(n.Children)))
	}
	if want := "Flashcards2 Text0 Quiz1 Quiz1"; strings.Join(got, " ") != want {
		t.Errorf("散落的子项应收回容器，得到 %v，期望 %s", got, want)
	}
}

func TestTimelineBarsUseTheFullWidth(t *testing.T) {
	src := `<Figure x={[0,10]} y={[0,6]} axes={true}><Polygon points={[[0,5],[2,5],[2,4.5],[0,4.5]]} label="需求"/></Figure>`
	roots, _, _, err := ResolveLenient(src, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if roots[0].Figure.Scene(0).Equal {
		t.Error("横平竖直的时间条不应强制等比")
	}
	if !chartKindOf(map[string]any{"kind": "area", "name": "季度构成（堆叠）"}).stacked {
		t.Error("标题写明堆叠的图应按堆叠画")
	}
}

func TestStatsShareOneArrangement(t *testing.T) {
	for _, tc := range []struct {
		name       string
		width, ems float32
		count      int
		font       float32
		perRow     int
	}{
		{"宽窗三个", 720, 6, 3, theme.FontDisplay, 3},
		{"窄栏三个改小字", 340, 4.8, 3, theme.FontH1, 3},
		{"窄栏四个排两排", 340, 3, 4, theme.FontDisplay, 2},
		{"一句话各占一行", 340, 14, 3, theme.FontDisplay, 1},
	} {
		got := arrangeStats(tc.width, 20, tc.ems, tc.count)
		perRow := int((tc.width + 20) / (got.width + 20))
		if got.font != tc.font || perRow != tc.perRow {
			t.Errorf("%s：字号 %v、每行 %d 个，应为 %v、%d", tc.name, got.font, perRow, tc.font, tc.perRow)
		}
	}
}

func TestLongTextColumnGetsMoreRoom(t *testing.T) {
	rows := []any{[]any{"线上", 120.0, "持续加速，第四季度环比增长百分之四十四"}}
	if a, b, c := columnShare(rows, "", 0), columnShare(rows, "", 1), columnShare(rows, "", 2); a != 1 || b != 1 || c <= 2 {
		t.Fatalf("列宽份数 %v %v %v", a, b, c)
	}
}

func TestScheduleBarsStartWhereTheyBegin(t *testing.T) {
	c, _ := chartFrom(t, `<Chart kind="bar" horizontal stacked x="任务" y={["开始","工期"]} unit="周" data={[{"任务":"需求","开始":0,"工期":2},{"任务":"开发","开始":3,"工期":4}]}/>`)
	if names := legendNames(c); !slices.Equal(names, []string{"工期"}) || !slices.Equal(c.Lead, []float64{0, 3}) {
		t.Fatalf("图例 %v，起点 %v", names, c.Lead)
	}
}

func TestFormulaFillsComputedNumbers(t *testing.T) {
	nodes, _, diags, err := ResolveLenient(`<State T={2.4567}/><Formula tex="T = 2\pi\sqrt{L/g} \approx {round(T*100)/100}\ \text{s}"/>`, nil, false)
	if err != nil || len(diags) > 0 || len(nodes) != 1 {
		t.Fatal(err, diags)
	}
	if got := dsl.PropString(nodes[0].Props, "tex"); !strings.Contains(got, "{2.46}") || !strings.Contains(got, "\\sqrt{L/g}") {
		t.Fatalf("公式 %q", got)
	}
}

func TestComputedAxisValuesAreRounded(t *testing.T) {
	nodes, _, _, err := ResolveLenient(`<Chart kind="line" x="年" y="总额" data={map(range(239, 241), i, {"年": i/12, "总额": i})}/>`, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := buildChartRenderModel(nodes[0]).data.xLabels; !slices.Equal(got, []string{"19.92", "20", "20.08"}) {
		t.Fatalf("横轴读数应取两位小数，得到 %v", got)
	}
}

func TestChartWithOnlyLineKeyKeepsBars(t *testing.T) {
	c, cd := chartFrom(t, `<Chart kind="bar" x="年份" unit="万辆" line="渗透率" lineUnit="%" data={[{"年份":"2024","销量":1287,"渗透率":40.9},{"年份":"2025","销量":1600,"渗透率":48}]} />`)
	if !slices.Equal(cd.yKeys, []string{"销量", "渗透率"}) || cd.maxVal < 1600 {
		t.Fatalf("没写明柱子是哪列时不能丢掉销量：%v 最大值 %v", cd.yKeys, cd.maxVal)
	}
	if c.Series[0].Line || !c.Series[1].Line {
		t.Fatalf("销量画柱、渗透率画折线：%+v", c.Series)
	}
}

func TestLineChartMultiSeriesSelectionMissingPrevPoint(t *testing.T) {
	// 序列 0 在起点缺失（NaN） vs 起点为 100；序列 1 均为 [0, 100]。
	// 切到终点过渡中段（35ms）时，序列 0 不得覆写共享 prevIdx 导致序列 1 跳到顶部，
	// 因此两张图在绘图区中下带（避开顶边 y=100）的像素必须完全一致，且与动画结束态（240ms）不同。
	buildModel := func(src string) *chartRenderModel {
		nodes, _, diags, err := ResolveLenient(src, nil, false)
		if err != nil || len(diags) > 0 || len(nodes) != 1 {
			t.Fatalf("解析多序列折线图失败：err=%v diags=%v", err, diags)
		}
		m := buildChartRenderModel(nodes[0])
		if m == nil || len(m.data.seriesVals) != 2 {
			t.Fatalf("前置模型异常：%+v", m)
		}
		return m
	}
	missingModel := buildModel(`<Chart kind="line" x="m" y={["a","b"]} data={[{m:"1",b:0},{m:"2",a:100,b:100}]} />`)
	presentModel := buildModel(`<Chart kind="line" x="m" y={["a","b"]} data={[{m:"1",a:100,b:0},{m:"2",a:100,b:100}]} />`)
	if !math.IsNaN(missingModel.data.seriesVals[0][0]) {
		t.Fatalf("missingModel 序列 0 首点应为 NaN：%+v", missingModel.data.seriesVals[0])
	}

	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.5)
	pal.Reduced = false
	const w, h = 360, 240
	captureMidBand := func(m *chartRenderModel, advance time.Duration) []byte {
		var selSig *ui.Signal[int]
		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(pal))
			selSig = ui.NewSignal(0)
			hoverSig := ui.NewSignal(-1)
			modelSig := ui.NewSignal(m)
			ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(pal.Shell), s.Padding(12)).Children(func() {
				renderCartesianChartNative(
					theme.Reader(),
					"multi-series-missing",
					m,
					modelSig.Get,
					func() bool { return true },
					func() bool { return false },
					hoverSig,
					selSig.Get,
					func(int) {},
					func() string { return "chart" },
					nil,
				)
			})
		}, w, h)
		defer tt.Close()
		tt.Frame()
		selSig.Set(1)
		tt.Advance(advance)
		if u := tt.Untracked(); len(u) > 0 {
			t.Fatalf("unexpected untracked signals: %v", u)
		}
		if se := tt.StaticEffects(); len(se) > 0 {
			t.Fatalf("unexpected static effects: %v", se)
		}
		img := tt.Image()
		// 仅裁取中下水平带（y∈[60,180)），排除顶部 y=100 处的序列 0 线条与圆点差异。
		return append([]byte(nil), img.Pix[60*img.Stride:180*img.Stride]...)
	}

	missingAt35 := captureMidBand(missingModel, 35*time.Millisecond)
	presentAt35 := captureMidBand(presentModel, 35*time.Millisecond)
	missingAtEnd := captureMidBand(missingModel, 240*time.Millisecond)
	if slices.Equal(missingAt35, missingAtEnd) {
		t.Fatal("过渡 35ms 时序列 1 圆点应位于绘图区中下带，不应已跳至终点顶部")
	}
	if !slices.Equal(missingAt35, presentAt35) {
		t.Fatal("序列 0 首点缺失不应影响序列 1 在过渡中段的垂直插值位置")
	}
}
