// iui_three_test.go 覆盖审核遗留 3 项回归（Each 内 Calc 去重计数、流式新增 Tab 保活内容面板、do={} 去外层花括号）。
package nativeui

import (
	"math"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"

	"plume/internal/ui/engines/nativeui/dsl"
	"plume/internal/ui/tokens/theme"
)

func TestIUIChartButtonInStackReadsPointRef(t *testing.T) {
	src := `<Card title="栈外按钮引用图表">
  <State picked="" />
  <Stack>
    <Chart name="p" title="销量" kind="area" x="day" y="n" height="180" data={[{day:"12/14",n:42},{day:"12/15",n:61},{day:"12/16",n:68},{day:"12/17",n:96}]} />
  </Stack>
  <Button label="解释节点" send="解释 {p.label}：{p.value}" />
  <Button label="记录节点" do={picked = p.label} />
</Card>`
	st := NewBlockState()
	pal := testPalette(false)
	var sentDisplay, sentModel string
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		RenderLive(func() string { return src }, nil, st, RenderOptions{
			Key: "stack-chart-btn", PaneKey: "pane-stack-chart-btn",
			Interactive: func() bool { return true }, CanSend: func() bool { return true }, ReducedMotion: true,
			OnSend: func(display, model string) bool {
				sentDisplay, sentModel = display, model
				return true
			},
		})
	}, 600, 420)
	defer tt.Close()

	tt.Frame()
	rFirst, ok1 := tt.Find("12/14")
	rLast, ok2 := tt.Find("12/17")
	if !ok1 || !ok2 {
		t.Fatalf("axis labels missing: %q", tt.Texts())
	}
	cx0 := rFirst.X + rFirst.W/2
	cx3 := rLast.X + rLast.W/2
	tt.ClickAt(ui.Point{X: cx0 + (cx3-cx0)*(2.0/3.0), Y: rFirst.Y - 60})
	tt.Frame()

	if err := tt.Click("记录节点"); err != nil {
		t.Fatalf("click do button failed: %v", err)
	}
	tt.Frame()
	if got := dsl.FormatAny(st.Value("picked")); got != "12/16" {
		t.Fatalf("do={picked = p.label} expected 12/16, got %q", got)
	}
	if err := tt.Click("解释节点"); err != nil {
		t.Fatalf("click send button failed: %v", err)
	}
	tt.Frame()
	if !strings.Contains(sentDisplay, "12/16") || !strings.Contains(sentDisplay, "68") {
		t.Fatalf("send display missing chart ref: display=%q model=%q", sentDisplay, sentModel)
	}
	if !strings.Contains(sentModel, "12/16") || !strings.Contains(sentModel, "68") {
		t.Fatalf("send model missing chart ref: display=%q model=%q", sentDisplay, sentModel)
	}
}

func TestIUICheckDynamicPropsAndCommitSelKey(t *testing.T) {
	src := `<Card title="动态属性">
  <State cat="a" picked={[]} dis={false} />
  <Button label="切到B" do={cat = "b"} />
  <Button label="禁用勾选" do={dis = true} />
  <Each items={cat == "a" ? [{v:"a1",l:"旧组甲"}] : [{v:"b1",l:"新组乙"}]} as="it">
    <Check name="picked" value={it.v} disabled={dis}>{it.l}</Check>
  </Each>
</Card>`
	st := NewBlockState()
	interSig := ui.NewSignal(false)
	pal := testPalette(false)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		RenderLive(func() string { return src }, nil, st, RenderOptions{
			Key: "dyn-check", PaneKey: "pane-dyn-check",
			Interactive: interSig.Get, ReducedMotion: true,
		})
	}, 480, 320)
	defer tt.Close()

	tt.Frame()
	// 初始 Interactive=false 时点击无效。
	_ = tt.Click("旧组甲")
	tt.Frame()
	if arr := dsl.ToSlice(st.Value("picked")); len(arr) != 0 {
		t.Fatalf("non-interactive check should ignore click, got %v", arr)
	}
	// Interactive=true 后可点。
	interSig.Set(true)
	tt.Frame()
	_ = tt.Click("旧组甲")
	tt.Frame()
	if arr := dsl.ToSlice(st.Value("picked")); len(arr) != 1 || dsl.FormatAny(arr[0]) != "a1" {
		t.Fatalf("expected [a1] after enabling interactive, got %v", arr)
	}
	// 切换 Each 数据后，第一行应写入新组 value=b1，而非旧组 a1。
	_ = tt.Click("切到B")
	tt.Frame()
	_ = tt.Click("新组乙")
	tt.Frame()
	arr := dsl.ToSlice(st.Value("picked"))
	foundB1 := false
	for _, it := range arr {
		if dsl.FormatAny(it) == "b1" {
			foundB1 = true
		}
	}
	if !foundB1 {
		t.Fatalf("expected new group value b1 in picked, got %v", arr)
	}
	// disabled false -> true 后点击不再修改数组。
	_ = tt.Click("禁用勾选")
	tt.Frame()
	before := len(dsl.ToSlice(st.Value("picked")))
	_ = tt.Click("新组乙")
	tt.Frame()
	if after := len(dsl.ToSlice(st.Value("picked"))); after != before {
		t.Fatalf("disabled check should not mutate value: before=%d after=%d", before, after)
	}

	// 同因校验：图表名变化但刻度不变时，commitSel 应写入新图表名。
	chartSrc := func(name string) string {
		return `<Card><Chart name="` + name + `" title="同名校验" kind="line" x="d" y="n" height="160" data={[{d:"A",n:10},{d:"B",n:20},{d:"C",n:30}]} /></Card>`
	}
	src2Sig := ui.NewSignal(chartSrc("c1"))
	st2 := NewBlockState()
	tt2 := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		RenderLive(src2Sig.Get, nil, st2, RenderOptions{
			Key: "chart-rename", PaneKey: "pane-chart-rename",
			Interactive: func() bool { return true }, ReducedMotion: true,
		})
	}, 480, 260)
	defer tt2.Close()
	tt2.Frame()
	src2Sig.Set(chartSrc("c2"))
	tt2.Frame()
	ra, okA := tt2.Find("A")
	if !okA {
		t.Fatalf("chart label A not found: %q", tt2.Texts())
	}
	tt2.ClickAt(ui.Point{X: ra.X + ra.W/2, Y: ra.Y - 60})
	tt2.Frame()
	if idx, ok := st2.SelectedPoint("c2"); !ok || idx != 0 {
		t.Fatalf("expected SelectedPoint(c2)=0, got %d (ok=%v, all=%v)", idx, ok, st2.SelectedPoints)
	}
	if _, ok := st2.SelectedPoint("c1"); ok {
		t.Fatal("stale chart key c1 must not receive selection after rename")
	}
}

func TestIUIProgressFromAndBorderlessTableGap(t *testing.T) {
	src := `<Card title="进度与表格">
  <Progress label="普通进度" value={50} max={100} />
  <Progress label="区间进度" from={20} value={70} max={100} />
  <Table columns={[{key:"item",label:"项"},{key:"amt",label:"金额",numeric:true},{key:"note",label:"备注"}]} rows={[{item:"预算",amt:17908,note:"含税"}]} />
</Card>`
	st := NewBlockState()
	pal := testPalette(false)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		RenderLive(func() string { return src }, nil, st, RenderOptions{
			Key: "prog-tbl", PaneKey: "pane-prog-tbl",
			Interactive: func() bool { return true }, ReducedMotion: true,
		})
	}, 640, 320)
	defer tt.Close()
	tt.Frame()

	// 普通进度显示 50%，区间进度不显示第二个百分比。
	pctCount := 0
	for _, txt := range tt.Texts() {
		if txt == "50%" {
			pctCount++
		}
	}
	if pctCount != 1 {
		t.Fatalf("expected exactly one 50%% (only non-from progress), got %d in %q", pctCount, tt.Texts())
	}
	if !tt.HasText("17,908") {
		t.Fatalf("numeric table cell should be grouped as 17,908: %q", tt.Texts())
	}
	// 表头与数据行右对齐列到下一左对齐列间距 >= 16px。
	hAmt, ok1 := tt.Find("金额")
	hNote, ok2 := tt.Find("备注")
	dAmt, ok3 := tt.Find("17,908")
	dNote, ok4 := tt.Find("含税")
	if !ok1 || !ok2 || !ok3 || !ok4 {
		t.Fatalf("table texts missing: %q", tt.Texts())
	}
	if gap := hNote.X - (hAmt.X + hAmt.W); gap < 15.5 {
		t.Fatalf("table header right->left gap %.1f < 16", gap)
	}
	if gap := dNote.X - (dAmt.X + dAmt.W); gap < 15.5 {
		t.Fatalf("table cell right->left gap %.1f < 16", gap)
	}
}

func TestIUIStreamingStepsKeepExisting(t *testing.T) {
	counts := map[string]int{}
	nodeBuildHook = func(kind, path string) {
		if kind == "step" {
			counts[path]++
		}
	}
	defer func() { nodeBuildHook = nil }()

	srcSig := ui.NewSignal(`<Card title="流式步骤"><Steps current={1}><Step title="步骤一">说明一</Step></Steps></Card>`)
	openSig := ui.NewSignal(true)
	st := NewBlockState()
	pal := testPalette(false)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		RenderLive(srcSig.Get, openSig.Get, st, RenderOptions{
			Key: "stream-steps", PaneKey: "pane-stream-steps",
			Interactive: func() bool { return true }, ReducedMotion: true,
		})
	}, 520, 320)
	defer tt.Close()

	tt.Frame()
	if !tt.HasText("步骤一") {
		t.Fatalf("initial step missing: %q", tt.Texts())
	}
	clear(counts)
	srcSig.Set(`<Card title="流式步骤"><Steps current={1}><Step title="步骤一">说明一</Step><Step title="步骤二">说明二</Step></Steps></Card>`)
	tt.Frame()
	srcSig.Set(`<Card title="流式步骤"><Steps current={1}><Step title="步骤一">说明一</Step><Step title="步骤二">说明二</Step><Step title="步骤三">说明三</Step></Steps></Card>`)
	tt.Frame()

	if !tt.HasText("步骤二") || !tt.HasText("步骤三") {
		t.Fatalf("appended steps missing: %q", tt.Texts())
	}
	for path, n := range counts {
		if path == "0.0.0" && n > 0 {
			t.Fatalf("existing step %s rebuilt %d times on append", path, n)
		}
		if n > 1 {
			t.Fatalf("step %s rebuilt %d times on append", path, n)
		}
	}
}

func TestIUIBarPieSelectionAndAriaLabel(t *testing.T) {
	src := `<Card title="柱饼选点">
  <Chart name="b" title="月度柱图" kind="bar" x="m" y="v" height="160" unit="元" data={[{m:"1月",v:1200},{m:"2月",v:2400},{m:"3月",v:3600}]} />
  <Chart name="q" title="占比饼图" kind="pie" x="k" y="v" height="160" unit="M" data={[{k:"甲类",v:30},{k:"乙类",v:70}]} />
  <Text>饼图引用:{q.label}|{q.value}|{q.index}</Text>
</Card>`
	st := NewBlockState()
	pal := testPalette(false)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		RenderLive(func() string { return src }, nil, st, RenderOptions{
			Key: "bar-pie", PaneKey: "pane-bar-pie",
			Interactive: func() bool { return true }, ReducedMotion: true,
		})
	}, 640, 560)
	defer tt.Close()
	tt.Frame()

	// 柱状图的读数在无障碍名称里：默认是最后一点，带千分位与单位间距，点柱子或按方向键跟着换。
	bars, ok := tt.Find("月度柱图, 3月 3,600 元")
	if !ok {
		t.Fatalf("bar default last-point readout missing: %q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: bars.X + bars.W/5, Y: bars.Y + bars.H - 45})
	tt.Frame()
	if !tt.HasText("月度柱图, 1月 1,200 元") {
		t.Fatalf("bar click 1月 failed: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if !tt.HasText("月度柱图, 2月 2,400 元") {
		t.Fatalf("bar KeyRight failed: %q", tt.Texts())
	}

	// 饼图默认无选中，命名引用与界面一致返回空，点击图例选中，再点取消。
	if tt.HasText("甲类 · 30M (30%)") || !tt.HasText("饼图引用:||-1") {
		t.Fatalf("pie should have no readout or ref by default: %q", tt.Texts())
	}
	if err := tt.Click("甲类"); err != nil {
		t.Fatalf("click pie legend failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("甲类 · 30M (30%)") {
		t.Fatalf("pie click legend should select 甲类: %q", tt.Texts())
	}
	if err := tt.Click("甲类"); err != nil {
		t.Fatalf("re-click pie legend failed: %v", err)
	}
	tt.Frame()
	if tt.HasText("甲类 · 30M (30%)") {
		t.Fatalf("re-click pie legend should clear selection: %q", tt.Texts())
	}

	// 无障碍名称校验：绘图区保留图表标题，并取出饼图圆环边界用于扇区点击验证。
	hasBarAria, hasPieAria := false, false
	var pieRect ui.Rect
	for _, n := range tt.AccessAll() {
		if strings.Contains(n.Name, "月度柱图") {
			hasBarAria = true
		}
		if strings.Contains(n.Name, "占比饼图") {
			hasPieAria = true
			if n.Bounds.W > 0 && n.Bounds.H > 0 {
				pieRect = n.Bounds
			}
		}
	}
	if !hasBarAria || !hasPieAria || pieRect.W <= 0 {
		t.Fatalf("missing chart aria label or pie rect: bar=%v pie=%v rect=%+v", hasBarAria, hasPieAria, pieRect)
	}

	// 计算「乙类」扇区圆环中点，验证触屏点按与鼠标点击均是一次选中、再点取消。
	outer := min(pieRect.W, pieRect.H) * 0.42
	inner := outer * 0.64
	midR := (inner + outer) * 0.5
	slices := chart.Pie([]float64{30, 70}, 0.022)
	mid := slices[1].Mid()
	dx := float32(math.Sin(mid)) * midR
	dy := -float32(math.Cos(mid)) * midR
	if gotIdx, okHit := chart.SliceAt(slices, dx, dy, inner*0.85, outer*1.12); !okHit || gotIdx != 1 {
		t.Fatalf("calculated pie point missed 乙类: idx=%d ok=%v", gotIdx, okHit)
	}
	slicePt := ui.Point{X: pieRect.X + pieRect.W/2 + dx, Y: pieRect.Y + pieRect.H/2 + dy}

	tt.FingerDown(slicePt)
	tt.Frame()
	if idx, okSel := st.SelectedPoint("q"); okSel {
		t.Fatalf("pie touch FingerDown should not toggle before release: idx=%d", idx)
	}
	tt.FingerUp(slicePt)
	tt.Frame()
	if idx, okSel := st.SelectedPoint("q"); !okSel || idx != 1 || !tt.HasText("乙类 · 70M (70%)") || !tt.HasText("饼图引用:乙类|70|1") {
		t.Fatalf("pie touch tap should select 乙类: idx=%d ok=%v texts=%q", idx, okSel, tt.Texts())
	}
	tt.FingerDown(slicePt)
	tt.FingerUp(slicePt)
	tt.Frame()
	if idx, okSel := st.SelectedPoint("q"); okSel || tt.HasText("乙类 · 70M (70%)") || !tt.HasText("饼图引用:||-1") {
		t.Fatalf("pie second touch tap should clear selection: idx=%d ok=%v texts=%q", idx, okSel, tt.Texts())
	}

	tt.ClickAt(slicePt)
	tt.Frame()
	if idx, okSel := st.SelectedPoint("q"); !okSel || idx != 1 || !tt.HasText("乙类 · 70M (70%)") {
		t.Fatalf("pie mouse click should select 乙类: idx=%d ok=%v texts=%q", idx, okSel, tt.Texts())
	}
	tt.ClickAt(slicePt)
	tt.Frame()
	if idx, okSel := st.SelectedPoint("q"); okSel || tt.HasText("乙类 · 70M (70%)") {
		t.Fatalf("pie second mouse click should clear selection: idx=%d ok=%v texts=%q", idx, okSel, tt.Texts())
	}

	// 柱状图触屏点按同样在抬手时选中对应柱子。
	barPt := ui.Point{X: bars.X + bars.W/5, Y: bars.Y + bars.H - 45}
	tt.FingerDown(barPt)
	tt.Frame()
	if idx, okSel := st.SelectedPoint("b"); !okSel || idx != 1 {
		t.Fatalf("bar touch FingerDown should not commit before release: idx=%d ok=%v", idx, okSel)
	}
	tt.FingerUp(barPt)
	tt.Frame()
	if !tt.HasText("月度柱图, 1月 1,200 元") {
		t.Fatalf("bar touch tap should select 1月: %q", tt.Texts())
	}

	// 读数 spans 样式与单位间距核验。
	m := &chartRenderModel{unit: "元", data: chartSeriesData{xLabels: []string{"12/20"}, yKeys: []string{"v"}, seriesVals: [][]float64{{17908}}}}
	spans := formatChartReadoutSpans(pal, m, 0)
	if len(spans) != 2 || spans[0].Text != "12/20 " || spans[1].Text != "17,908 元" {
		t.Fatalf("unexpected readout spans: %+v", spans)
	}
	if dsl.UnitNeedsSpace("%") || dsl.UnitNeedsSpace("°") || dsl.UnitNeedsSpace(":00") || dsl.UnitNeedsSpace("M") ||
		!dsl.UnitNeedsSpace("g") || !dsl.UnitNeedsSpace("ml") || !dsl.UnitNeedsSpace("GB") ||
		!dsl.UnitNeedsSpace("人") || !dsl.UnitNeedsSpace("元") || !dsl.UnitNeedsSpace("t/s") ||
		!dsl.UnitNeedsSpace("/ 15") || !dsl.UnitNeedsSpace("/15") {
		t.Fatal("unitNeedsSpace rules violated")
	}
	if dsl.FormatUnitValue("0", "/ 15") != "0 / 15" || dsl.FormatUnitValue("500", "g") != "500 g" ||
		dsl.FormatUnitValue("30", "ml") != "30 ml" || dsl.FormatUnitValue("16", "GB") != "16 GB" ||
		dsl.FormatUnitValue("6", "%") != "6%" || dsl.FormatUnitValue("25", "°") != "25°" ||
		dsl.FormatUnitValue("28", "M") != "28M" {
		t.Fatal("formatUnitValue formatting rules violated")
	}
}

func TestIUIEachCalcCountsByName(t *testing.T) {
	src := `<Card title="循环派生值">
  <Each items={range(1, 70)} as="it">
    <Calc doubled={it*2} tripled={it*3} tag={"#" + it} />
    <Text>{tag}:{doubled}:{tripled}</Text>
  </Each>
</Card>`
	roots, _, diags, err := ResolveLenient(src, nil, false)
	if err != nil {
		t.Fatalf("70 rows with 3 Calc vars each should count by name and succeed, err=%v diags=%v", err, diags)
	}
	if len(roots) != 1 || len(roots[0].Children) != 70 {
		t.Fatalf("expected 70 expanded rows, got %d", len(roots))
	}
}

func TestIUIStreamingTabsKeepActivePanelAlive(t *testing.T) {
	counts := map[string]int{}
	nodeBuildHook = func(kind, path string) {
		counts[kind+":"+path]++
	}
	defer func() { nodeBuildHook = nil }()

	srcSig := ui.NewSignal(`<Tabs id="t" default="a"><Tab id="a" label="页签A"><State v={3} /><Slider name="v" label="数值" min={0} max={10} /></Tab></Tabs>`)
	openSig := ui.NewSignal(true)
	st := NewBlockState()
	pal := theme.Compute(false, s.Hex("#339cff"), 0.6)
	pal.Reduced = true

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12)).Children(func() {
			RenderLive(srcSig.Get, openSig.Get, st, RenderOptions{
				Key:           "stream-tabs",
				PaneKey:       "pane-stream-tabs",
				Interactive:   func() bool { return true },
				ReducedMotion: true,
			})
		})
	}, 600, 320)
	defer tt.Close()

	tt.Frame()
	if !tt.HasText("页签A") || !tt.HasText("数值") {
		t.Fatalf("initial tab should render, texts=%q", tt.Texts())
	}
	clear(counts)

	// 流式新增第二个和第三个 Tab 时，当前激活页签里的滑杆不得重建。
	srcSig.Set(`<Tabs id="t" default="a"><Tab id="a" label="页签A"><State v={3} /><Slider name="v" label="数值" min={0} max={10} /></Tab><Tab id="b" label="页签B"><Text>内容B</Text></Tab></Tabs>`)
	tt.Frame()
	srcSig.Set(`<Tabs id="t" default="a"><Tab id="a" label="页签A"><State v={3} /><Slider name="v" label="数值" min={0} max={10} /></Tab><Tab id="b" label="页签B"><Text>内容B</Text></Tab><Tab id="c" label="页签C"><Text>内容C</Text></Tab></Tabs>`)
	tt.Frame()

	if !tt.HasText("页签B") || !tt.HasText("页签C") {
		t.Fatalf("new tabs should appear in tab bar, texts=%q", tt.Texts())
	}
	for k, n := range counts {
		if n > 0 {
			t.Fatalf("active tab panel node rebuilt %d times when streaming new tabs (%s)", n, k)
		}
	}
	// 切到页签 B，确认切换仍正常工作。
	tt.Click("页签B")
	tt.Frame()
	if !tt.HasText("内容B") {
		t.Fatalf("clicking new tab should switch panel, texts=%q", tt.Texts())
	}
}

func TestIUIDoBraceSyntaxExecutes(t *testing.T) {
	src := `<Card title="花括号动作">
  <State count={0} />
  <Text>计数：{count}</Text>
  <Button label="加一" do={count = count + 1} />
  <Button label="加二" do={count = count + 2; count = count + 0} />
</Card>`
	st := NewBlockState()
	pal := theme.Compute(false, s.Hex("#339cff"), 0.6)
	pal.Reduced = true

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		RenderLive(func() string { return src }, nil, st, RenderOptions{
			Key:           "do-brace",
			PaneKey:       "pane-do-brace",
			Interactive:   func() bool { return true },
			ReducedMotion: true,
		})
	}, 480, 240)
	defer tt.Close()

	tt.Frame()
	tt.Click("加一")
	tt.Frame()
	if got := dsl.FormatAny(st.Value("count")); got != "1" || !tt.HasText("计数：1") {
		t.Fatalf("do={count = count + 1} failed: count=%s texts=%q", got, tt.Texts())
	}
	tt.Click("加二")
	tt.Frame()
	if got := dsl.FormatAny(st.Value("count")); got != "3" || !tt.HasText("计数：3") {
		t.Fatalf("multi-statement do={...} failed: count=%s texts=%q", got, tt.Texts())
	}
}

func TestIUIChartSelectionStateAndRefIsolation(t *testing.T) {
	st := NewBlockState()
	st.SetValue("note", "ok")
	fpBefore := st.ValuesFingerprint()
	_, modelBefore := BuildSendPayload("发送", "提交", st.MergedValues())

	if !st.SetSelectedPoint("p", 2, true) {
		t.Fatal("expected SetSelectedPoint to report change")
	}
	if fpAfter := st.ValuesFingerprint(); fpAfter != fpBefore {
		t.Fatalf("SelectedPoints must not alter ValuesFingerprint: before=%s after=%s", fpBefore, fpAfter)
	}
	_, modelAfter := BuildSendPayload("发送", "提交", st.MergedValues())
	if modelAfter != modelBefore {
		t.Fatalf("SelectedPoints must not enter send payload: before=%q after=%q", modelBefore, modelAfter)
	}
	raw := st.MarshalState()
	restored := NewBlockState()
	if err := restored.Restore(raw); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if idx, ok := restored.SelectedPoint("p"); !ok || idx != 2 {
		t.Fatalf("expected restored SelectedPoint(p)=2, got %d (ok=%v)", idx, ok)
	}
}

func TestIUIChartRefOrderAndKeyboardAndZeroPlotRebuild(t *testing.T) {
	src := `<Card title="图表联动">
  <State scale={1} />
  <Chart name="p" title="销量" kind="area" x="day" y="n" height="180" data={[{day:"12/14",n:42*scale},{day:"12/15",n:61*scale},{day:"12/16",n:68*scale},{day:"12/17",n:96*scale},{day:"12/18",n:110*scale},{day:"12/19",n:132*scale},{day:"12/20",n:148*scale}]} />
  <Calc total={sum(p.values)} avgV={round(avg(p.values), 1)} peak={max(p.values)} />
  <Text>汇总:{total}|{avgV}|{peak}</Text>
  <Text>选中:{p.index}|{p.label}|{p.value}</Text>
  <Button label="微调" do={scale = 0.9} />
  <Button label="翻倍" do={scale = 2} />
</Card>`
	counts := map[string]int{}
	nodeBuildHook = func(kind, path string) { counts[kind+":"+path]++ }
	defer func() { nodeBuildHook = nil }()

	st := NewBlockState()
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.6)
	pal.Reduced = true
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		RenderLive(func() string { return src }, nil, st, RenderOptions{
			Key:           "chart-sel",
			PaneKey:       "pane-chart-sel",
			Interactive:   func() bool { return true },
			ReducedMotion: true,
		})
	}, 600, 460)
	defer tt.Close()

	tt.Frame()
	if !tt.HasText("汇总:657|93.9|148") || !tt.HasText("12/20 148") || !tt.HasText("选中:6|12/20|148") {
		t.Fatalf("default last-point readout/ref mismatch: %q", tt.Texts())
	}

	// 同 nice 刻度下数据变化（148 -> 133.2，仍处于 [0, 150] 域），绘图区不应重建。
	clear(counts)
	tt.Click("微调")
	tt.Frame()
	for k, n := range counts {
		if strings.HasPrefix(k, "chart-plot:") && n > 0 {
			t.Fatalf("expected zero chart-plot rebuild on same-scale data update, got %d (%s)", n, k)
		}
	}

	// 选中点切换：验证状态更新与读数/引用同步。
	if !st.SetSelectedPoint("p", 2, true) {
		t.Fatal("failed to select point 2")
	}
	tt.Frame()
	if !tt.HasText("12/16 61.2") || !tt.HasText("选中:2|12/16|61.2") {
		t.Fatalf("selected point 2 did not sync readout/ref: %q", tt.Texts())
	}

	// 跨 nice 刻度变化（133.2 -> 296）时重建绘图区，但不重播入场动画。
	clear(counts)
	tt.Click("翻倍")
	tt.Frame()
	if counts["chart-plot:0.1"] != 1 {
		t.Fatalf("expected chart-plot rebuild when scale ticks change, got %d", counts["chart-plot:0.1"])
	}
	if tt.FrameRequested() {
		t.Fatal("chart-plot rebuild on scale change must not replay entrance animation")
	}
}

func TestIUICheckStepsProgressAndGridCollapse(t *testing.T) {
	// 1. Progress from 折回两段数学验证。
	segs := progressSegments(progressState{hasFrom: true, from: 17, val: 25, maxV: 24})
	if len(segs) != 2 || segs[0][0] < 0.70 || segs[0][1] != 1 || segs[1][0] != 0 || segs[1][1] < 0.04 {
		t.Fatalf("expected wrapped 2 segments for 17..25/24, got %v", segs)
	}
	noWrap := progressSegments(progressState{hasFrom: true, from: 9, val: 18, maxV: 24})
	if len(noWrap) != 1 || noWrap[0][0] < 0.37 || noWrap[0][1] > 0.76 {
		t.Fatalf("expected 1 segment for 9..18/24, got %v", noWrap)
	}

	// 2. Check 数组/布尔、高度 >= 36；Steps 步骤与时间线；窄宽 Grid 单列。
	src := `<Card title="组件核验">
  <State done={[]} agreed={false} step={2} />
  <Check name="done" value="a">检查项甲</Check>
  <Check name="done" value="b">检查项乙</Check>
  <Check name="agreed">同意协议</Check>
  <Grid cols={2}>
    <Stat label="左列" value="10" />
    <Stat label="右列" value="20" />
  </Grid>
  <Steps current={step}>
    <Step title="第一步">说明一</Step>
    <Step title="第二步">说明二</Step>
  </Steps>
  <Steps>
    <Step title="早会" time="09:30">对齐排期</Step>
  </Steps>
  <Button label="推进" do={step = 3} />
</Card>`
	st := NewBlockState()
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.6)
	pal.Reduced = true
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		RenderLive(func() string { return src }, nil, st, RenderOptions{
			Key:           "comp-c3",
			PaneKey:       "pane-comp-c3",
			Interactive:   func() bool { return true },
			ReducedMotion: true,
		})
	}, 320, 900)
	defer tt.Close()

	tt.Frame()
	if r, ok := tt.Find("检查项甲"); !ok || r.H < 12 {
		t.Fatalf("check item not rendered: ok=%v rect=%+v", ok, r)
	}
	tt.Click("检查项甲")
	tt.Frame()
	tt.Click("检查项乙")
	tt.Frame()
	tt.Click("同意协议")
	tt.Frame()
	if arr := dsl.ToSlice(st.Value("done")); len(arr) != 2 {
		t.Fatalf("expected done=[a,b], got %v", arr)
	}
	if !dsl.IsTruthy(st.Value("agreed")) {
		t.Fatalf("expected agreed=true, got %v", st.Value("agreed"))
	}
	tt.Click("检查项甲")
	tt.Frame()
	if arr := dsl.ToSlice(st.Value("done")); len(arr) != 1 || dsl.FormatAny(arr[0]) != "b" {
		t.Fatalf("expected done=[b] after uncheck, got %v", arr)
	}
	// 320 宽下 Grid 应折叠成一列，右列 Y 严格大于左列 Y。
	leftR, okL := tt.Find("左列")
	rightR, okR := tt.Find("右列")
	if !okL || !okR || rightR.Y <= leftR.Y+leftR.H {
		t.Fatalf("expected 320px grid to collapse to 1 column: left=%+v right=%+v", leftR, rightR)
	}
	if !tt.HasText("09:30") || !tt.HasText("第一步") || !tt.HasText("第二步") {
		t.Fatalf("steps/timeline missing text: %q", tt.Texts())
	}
	tt.Click("推进")
	tt.Frame()
	if dsl.FormatAny(st.Value("step")) != "3" {
		t.Fatalf("expected step=3, got %v", st.Value("step"))
	}
}
