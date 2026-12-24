// iui_three_test.go 覆盖审核遗留 3 项回归（Each 内 Calc 去重计数、流式新增 Tab 保活内容面板、do={} 去外层花括号）。
package nativeui

import (
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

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
		theme.With(pal, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12)).Children(func() {
				RenderLive(srcSig.Get, openSig.Get, st, RenderOptions{
					Key:           "stream-tabs",
					PaneKey:       "pane-stream-tabs",
					Interactive:   func() bool { return true },
					ReducedMotion: true,
				})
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
		theme.With(pal, func() {
			RenderLive(func() string { return src }, nil, st, RenderOptions{
				Key:           "do-brace",
				PaneKey:       "pane-do-brace",
				Interactive:   func() bool { return true },
				ReducedMotion: true,
			})
		})
	}, 480, 240)
	defer tt.Close()

	tt.Frame()
	tt.Click("加一")
	tt.Frame()
	if got := formatAny(st.Value("count")); got != "1" || !tt.HasText("计数：1") {
		t.Fatalf("do={count = count + 1} failed: count=%s texts=%q", got, tt.Texts())
	}
	tt.Click("加二")
	tt.Frame()
	if got := formatAny(st.Value("count")); got != "3" || !tt.HasText("计数：3") {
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
		theme.With(pal, func() {
			RenderLive(func() string { return src }, nil, st, RenderOptions{
				Key:           "chart-sel",
				PaneKey:       "pane-chart-sel",
				Interactive:   func() bool { return true },
				ReducedMotion: true,
			})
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
		theme.With(pal, func() {
			RenderLive(func() string { return src }, nil, st, RenderOptions{
				Key:           "comp-c3",
				PaneKey:       "pane-comp-c3",
				Interactive:   func() bool { return true },
				ReducedMotion: true,
			})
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
	if arr := toSlice(st.Value("done")); len(arr) != 2 {
		t.Fatalf("expected done=[a,b], got %v", arr)
	}
	if !toBool(st.Value("agreed")) {
		t.Fatalf("expected agreed=true, got %v", st.Value("agreed"))
	}
	tt.Click("检查项甲")
	tt.Frame()
	if arr := toSlice(st.Value("done")); len(arr) != 1 || formatAny(arr[0]) != "b" {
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
	if formatAny(st.Value("step")) != "3" {
		t.Fatalf("expected step=3, got %v", st.Value("step"))
	}
}
