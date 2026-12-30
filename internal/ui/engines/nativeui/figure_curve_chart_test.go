// figure_curve_chart_test.go 校验空名称防护、曲线间接引用环检测与画布图表空模型回退。
package nativeui

import (
	"math"
	"slices"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/nativeui/dsl"
	"plume/internal/ui/engines/nativeui/figure"
	"plume/internal/ui/tokens/theme"
)

func TestLiveNamesAndTimedCalcIgnoreEmptyTargets(t *testing.T) {
	// 按钮含无左值赋值 do="=1" 与清单进度条共存时，liveNames 必须跳过空名且不陷入死循环。
	src := `<Stack>
		<Check name="c1" label="A" />
		<Check name="c2" label="B" />
		<Button do="=1">Noop</Button>
		<Progress value={count} />
	</Stack>`
	blk, _, err := ParseLenient(src, false)
	if err != nil {
		t.Fatalf("ParseLenient failed: %v", err)
	}
	names := liveNames(blk.Roots)
	if slices.Contains(names, "") {
		t.Fatalf("liveNames must not contain empty string: %v", names)
	}

	// JSON 中空白 Calc 属性名不得进入 timedCalc，且手写空名调用 noteTimed 亦应被忽略。
	jsonSrc := `[{"type":"Calc","props":{"":"{t}","   ":"{t}","pos":"{t * 2}"}},{"type":"Figure","props":{"x":[0,10],"y":[0,10],"play":2},"children":[{"type":"Point","props":{"at":["{pos}",1]}}]}]`
	roots, _, _, err := ResolveLenient(jsonSrc, nil, false)
	if err != nil {
		t.Fatalf("ResolveLenient JSON failed: %v", err)
	}
	if len(roots) != 1 || roots[0].Figure == nil {
		t.Fatalf("expected resolved figure, got %#v", roots)
	}

	ec := &evalContext{}
	scope := map[string]any{}
	ec.noteTimed("", PropValue{Expr: "t + 1", IsEx: true}, scope)
	ec.noteTimed("   ", PropValue{Expr: "t + 2", IsEx: true}, scope)
	if len(ec.timed) != 0 {
		t.Fatalf("noteTimed must ignore blank calc names, got %#v", ec.timed)
	}
}

func TestCompileCurveRejectsCycleAndExcessiveIndirection(t *testing.T) {
	// 合法单层与多层有限间接引用保持正常工作。
	fn, err := compileCurve("formula", map[string]any{"formula": "2*x + 1"})
	if err != nil {
		t.Fatalf("single indirection should succeed: %v", err)
	}
	if got := fn(3); math.Abs(got-7) > 1e-9 {
		t.Fatalf("expected 7, got %v", got)
	}

	fnChain, err := compileCurve("f1", map[string]any{"f1": "f2", "f2": "x^2"})
	if err != nil {
		t.Fatalf("finite two-hop indirection should succeed: %v", err)
	}
	if got := fnChain(4); math.Abs(got-16) > 1e-9 {
		t.Fatalf("expected 16, got %v", got)
	}

	// 互引环（含规范化等价前缀）、自引环与超深间接链必须返回错误而非栈溢出。
	if _, err := compileCurve("a", map[string]any{"a": "b", "b": "a"}); err == nil || !strings.Contains(err.Error(), "cyclic") {
		t.Fatalf("expected cyclic reference error for a<->b, got %v", err)
	}
	if _, err := compileCurve("a", map[string]any{"a": "y = b", "b": "f(x) = a"}); err == nil || !strings.Contains(err.Error(), "cyclic") {
		t.Fatalf("expected cyclic reference error for normalized alias cycle, got %v", err)
	}
	if _, err := compileCurve("a", map[string]any{"a": "a"}); err == nil || !strings.Contains(err.Error(), "cyclic") {
		t.Fatalf("expected cyclic reference error for self-cycle, got %v", err)
	}

	deepScope := map[string]any{}
	for i := 0; i <= maxCurveIndirectionDepth+2; i++ {
		deepScope[string(rune('a'+i))] = string(rune('a' + i + 1))
	}
	deepScope[string(rune('a'+maxCurveIndirectionDepth+3))] = "x + 1"
	if _, err := compileCurve("a", deepScope); err == nil || !strings.Contains(err.Error(), "exceeds limit") {
		t.Fatalf("expected indirection depth limit error, got %v", err)
	}

	// 端到端通过 ResolveLenient 校验 <State a="b" b="a"/><Figure><Curve fn="a"/></Figure> 正常返回而无崩溃。
	roots, _, _, err := ResolveLenient(`<State a="b" b="a" /><Figure x={[-5,5]} y={[-5,5]}><Curve fn="a" /></Figure>`, nil, false)
	if err != nil {
		t.Fatalf("ResolveLenient cyclic curve should not fail fatally: %v", err)
	}
	if len(roots) != 1 || roots[0].Figure == nil {
		t.Fatalf("expected figure root, got %#v", roots)
	}
	sc := roots[0].Figure.Scene(0)
	if len(sc.Shapes) != 0 {
		t.Fatalf("cyclic curve must not emit drawable shape, got %#v", sc.Shapes)
	}
}

func TestCanvasChartSelectedFallsBackWhenCanvasNil(t *testing.T) {
	pal := theme.Compute(false, s.RGB(51, 156, 255), 0.6)
	initCanvas := &figure.Chart{
		Kind:   figure.ChartBars,
		Labels: []string{"Q1", "Q2"},
		Series: []figure.Series{{Name: "Rev", Values: []float64{10, 20}}},
	}
	initModel := &chartRenderModel{
		stateKey: "chart-0",
		height:   180,
		canvas:   initCanvas,
	}
	// 模拟动态读取模型中 canvas 临时变为 nil 的过渡态，同时 state 已记录有效选中点。
	liveModel := ui.NewSignal(&chartRenderModel{
		stateKey: "chart-0",
		height:   180,
		canvas:   nil,
	})
	st := NewBlockState()
	st.SetSelectedPoint("chart-0", 1, true)

	hover := ui.NewSignal(-1)
	rc := &renderCtx{state: st}
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			rc.renderCanvasChart(
				"c0",
				initModel,
				liveModel.Get,
				func() bool { return true },
				hover,
				func(idx int) { st.SetSelectedPoint("chart-0", idx, true) },
				func() string { return "Sales" },
				nil,
			)
		})
	}, 360, 220)
	t.Cleanup(tt.Close)
	tt.Frame()

	// 再次触发 state 修订变更，确保 Selected 回调重算时不会对 nil canvas 解引用。
	st.SetSelectedPoint("chart-0", 0, true)
	tt.Frame()

	if len(tt.Untracked()) > 0 {
		t.Fatalf("unexpected untracked reads: %v", tt.Untracked())
	}
	if len(tt.StaticEffects()) > 0 {
		t.Fatalf("unexpected static effects: %v", tt.StaticEffects())
	}
	_ = dsl.HasWord("ok", "ok")
}
