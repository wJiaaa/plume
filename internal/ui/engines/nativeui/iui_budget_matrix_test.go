// iui_budget_matrix_test.go 验证大值来源放大矩阵、解析器长输入、满规格 500x30 表格可用性
// 以及按钮点击动作的留存大小与最新作用域行为。
package nativeui

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

const (
	budgetMatrixMaxDuration = 250 * time.Millisecond
	budgetMatrixMaxAlloc    = uint64(128 * 1024 * 1024)
	maxRetainedPropsCost    = MaxEvalSteps
	maxRetainedDefsCost     = MaxEvalSteps * 2
)

func retainedValueCost(v any) int {
	switch x := v.(type) {
	case string:
		return max(1, (len(x)+31)/32)
	case []any:
		sum := 1
		for _, it := range x {
			sum += retainedValueCost(it)
		}
		return sum
	case map[string]any:
		sum := 1
		for k, it := range x {
			sum += max(1, (len(k)+31)/32) + retainedValueCost(it)
		}
		return sum
	default:
		return 1
	}
}

func retainedTreePropsCost(roots []*ResolvedNode) int {
	total := 0
	walkResolved(roots, func(n *ResolvedNode) {
		for _, v := range n.Props {
			total += retainedValueCost(v)
		}
	})
	return total
}

func retainedMapCost(m map[string]any) int {
	total := 0
	for _, v := range m {
		total += retainedValueCost(v)
	}
	return total
}

func buildNestedObj13() string {
	var b strings.Builder
	b.WriteString(`<State o0={{k:0,m:0}}`)
	for i := 1; i <= 13; i++ {
		fmt.Fprintf(&b, " o%d={{k:o%d,m:o%d}}", i, i-1, i-1)
	}
	b.WriteString(" />")
	return b.String()
}

func buildJSONArrayStr60K() string {
	var b strings.Builder
	b.WriteString(`<State j0="0,0,0,0,0,0,0,0,"`)
	for i := 1; i <= 11; i++ {
		fmt.Fprintf(&b, " j%d={j%d+j%d}", i, i-1, i-1)
	}
	b.WriteString(` j={"["+j11+"0]"} />`)
	return b.String()
}

func buildManyKeysDataJSON(n int, children string) string {
	var b strings.Builder
	b.WriteString(`{"data":{`)
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `"%s":%d`, fmt.Sprintf("k%x", i), i%7)
	}
	b.WriteString(`},"children":[`)
	b.WriteString(children)
	b.WriteString(`]}`)
	return b.String()
}

func buildCostMatrixSources() []struct {
	name    string
	isJSON  bool
	prefix  string
	varExpr string
} {
	bigLit := `"` + strings.Repeat("x", 60*1024) + `"`
	return []struct {
		name    string
		isJSON  bool
		prefix  string
		varExpr string
	}{
		{name: "arr13", prefix: buildNestedArr13(), varExpr: "a13"},
		{name: "obj13", prefix: buildNestedObj13(), varExpr: "o13"},
		{name: "str64k", prefix: buildDoubledStr13(), varExpr: "s13"},
		{name: "jsonStr60k", prefix: buildJSONArrayStr60K(), varExpr: "j"},
		{name: "data20k", isJSON: true, varExpr: "k0"},
		{name: "lit60k", prefix: "", varExpr: bigLit},
	}
}

func buildMatrixOpUsages(v string) []struct{ name, expr string } {
	return []struct{ name, expr string }{
		{"eq", `""==` + v},
		{"ne", `""!=` + v},
		{"lt", `""<` + v},
		{"le", `""<=` + v},
		{"gt", `"">` + v},
		{"ge", `"">=` + v},
		{"add_str", `""+` + v},
		{"add_num", `0+` + v},
		{"sub", `0-` + v},
		{"mul", `1*` + v},
		{"div", `1/` + v},
		{"mod", `1%` + v},
		{"and", `true&&` + v},
		{"or", `false||` + v},
		{"not", `!` + v},
		{"neg", `-` + v},
		{"ternary", `(` + v + `)?1:0`},
		{"index", `(` + v + `)[0]`},
		{"idx_key", `{}[` + v + `]`},
		{"len", `len(` + v + `)`},
		{"sum", `sum(` + v + `)`},
		{"avg", `avg(` + v + `)`},
		{"min", `min(` + v + `)`},
		{"max", `max(` + v + `)`},
		{"range", `range(` + v + `,` + v + `)`},
		{"round", `round(` + v + `,2)`},
		{"floor", `floor(` + v + `)`},
		{"ceil", `ceil(` + v + `)`},
		{"pow", `pow(` + v + `,2)`},
		{"num", `num(` + v + `,2)`},
		{"abs", `abs(` + v + `)`},
		{"upper", `upper(` + v + `)`},
		{"lower", `lower(` + v + `)`},
	}
}

func measureBothPaths(t *testing.T, label, src string) {
	t.Helper()
	var best time.Duration
	var bestAlloc uint64
	// 正常情况首轮即远低于预算，避免 160+ 子用例每轮反复执行 6 次 ReadMemStats STW；
	// 仅在首次触及阈值时追加 2 轮取最小值以排除瞬时抖动。-race 下插桩会放大 5–10 倍墙钟耗时，仅跑 1 轮并保留内存与留存成本断言。
	maxRuns := 3
	if raceDetectorEnabled {
		maxRuns = 1
	}
	for run := 0; run < maxRuns; run++ {
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		start := time.Now()
		_, _, _ = ResolveAndValidate(src, nil)
		roots, defs, _, _ := ResolveLenient(src, nil, false)
		dur := time.Since(start)
		runtime.ReadMemStats(&m1)
		alloc := m1.TotalAlloc - m0.TotalAlloc
		if run == 0 || dur < best {
			best = dur
		}
		if run == 0 || alloc < bestAlloc {
			bestAlloc = alloc
		}
		if pCost := retainedTreePropsCost(roots); pCost > maxRetainedPropsCost {
			t.Fatalf("%s: retained props cost %d > %d", label, pCost, maxRetainedPropsCost)
		}
		if dCost := retainedMapCost(defs); dCost > maxRetainedDefsCost {
			t.Fatalf("%s: retained defaults cost %d > %d", label, dCost, maxRetainedDefsCost)
		}
		if best <= budgetMatrixMaxDuration && bestAlloc <= budgetMatrixMaxAlloc {
			break
		}
	}
	if !raceDetectorEnabled && best > budgetMatrixMaxDuration {
		t.Fatalf("%s: min duration %v > %v (len=%d)", label, best, budgetMatrixMaxDuration, len(src))
	}
	if bestAlloc > budgetMatrixMaxAlloc {
		t.Fatalf("%s: alloc %d > %d bytes", label, bestAlloc, budgetMatrixMaxAlloc)
	}
}

func TestIUICostMatrix(t *testing.T) {
	compNames := make([]string, 0, len(AllowedComponents))
	for name := range AllowedComponents {
		switch name {
		case CompState, CompCalc, CompIf, CompEach:
			continue
		default:
			compNames = append(compNames, name)
		}
	}
	slices.Sort(compNames)

	for _, srcDef := range buildCostMatrixSources() {
		t.Run(srcDef.name, func(t *testing.T) {
			if srcDef.isJSON {
				expr := fmt.Sprintf(`{map(range(0,499),i,map(range(0,499),j,%s))}`, srcDef.varExpr)
				jSrc := buildManyKeysDataJSON(20000, fmt.Sprintf(`{"type":"Calc","z":%q}`, expr))
				measureBothPaths(t, srcDef.name+"/map2", jSrc)

				eachSrc := buildManyKeysDataJSON(20000,
					`{"type":"Each","items":"{range(0,199)}","children":[{"type":"Text","text":"{k0}"}]}`)
				measureBothPaths(t, srcDef.name+"/each", eachSrc)
				return
			}

			for _, op := range buildMatrixOpUsages(srcDef.varExpr) {
				dsl := fmt.Sprintf(`%s<Calc z={map(range(0,499),i,map(range(0,499),j,%s))} />`, srcDef.prefix, op.expr)
				measureBothPaths(t, srcDef.name+"/op/"+op.name, dsl)
			}

			for _, comp := range compNames {
				attr := "label"
				switch comp {
				case CompTable:
					attr = "rows"
				case CompChart:
					attr = "data"
				case CompSelect, CompChoice:
					attr = "options"
				case CompText:
					attr = "text"
				}
				dsl := fmt.Sprintf(`%s<Each items={range(0,199)}><%s %s={%s} /></Each>`,
					srcDef.prefix, comp, attr, srcDef.varExpr)
				measureBothPaths(t, srcDef.name+"/comp/"+comp, dsl)
			}

			measureBothPaths(t, srcDef.name+"/if",
				fmt.Sprintf(`%s<Each items={range(0,199)}><If when={%s}><Text>ok</Text></If></Each>`, srcDef.prefix, srcDef.varExpr))
			measureBothPaths(t, srcDef.name+"/state",
				fmt.Sprintf(`%s<Each items={range(0,199)}><State b0={%s} /></Each>`, srcDef.prefix, srcDef.varExpr))
			measureBothPaths(t, srcDef.name+"/calc",
				fmt.Sprintf(`%s<Each items={range(0,199)}><Calc c0={%s} /></Each>`, srcDef.prefix, srcDef.varExpr))
			measureBothPaths(t, srcDef.name+"/interp",
				fmt.Sprintf(`%s<Each items={range(0,199)}><Text>{%s}</Text></Each>`, srcDef.prefix, srcDef.varExpr))
		})
	}
	// 静态长文本套 Each 同样须在入口扣费，防止漏计无花括号长模板。
	staticLong := `<Each items={range(0,199)}><Text>` + strings.Repeat("s", 60*1024) + `</Text></Each>`
	measureBothPaths(t, "static_long_text_each", staticLong)
}

func TestIUIParserLongInputs(t *testing.T) {
	cases := []struct {
		name string
		src  string
		open bool
	}{
		{
			name: "long_tag_bangs",
			src:  "<" + strings.Repeat("a", 100000) + " " + strings.Repeat("!", 100000),
			open: false,
		},
		{
			name: "synth_text_stray_close",
			src:  "<Card>" + strings.Repeat("a</b>", 50000) + "</Card>",
			open: false,
		},
		{
			name: "minus_chain_250k",
			src:  "<Text>{" + strings.TrimSuffix(strings.Repeat("a-", 125000), "-") + "}</Text>",
			open: false,
		},
		{
			name: "unclosed_rows_10k_sum_map",
			src:  "<Table rows=[" + strings.Repeat("sum(map(range(0,499),i,1)),", 9000),
			open: true,
		},
		{
			name: "each_200_many_bad_calc_attrs",
			src: func() string {
				var b strings.Builder
				b.WriteString(`<Each items={range(0,199)}><Calc`)
				for i := 0; i < 20000; i++ {
					fmt.Fprintf(&b, " c%d={1+}", i)
				}
				b.WriteString(` /></Each>`)
				return b.String()
			}(),
			open: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var best time.Duration
			var bestAlloc uint64
			for run := 0; run < 3; run++ {
				var m0, m1 runtime.MemStats
				runtime.ReadMemStats(&m0)
				start := time.Now()
				blk, _, err := ParseLenient(tc.src, tc.open)
				if err == nil && blk != nil {
					_, _, _, _ = ResolveBlockLenient(blk, nil, tc.open)
				}
				dur := time.Since(start)
				runtime.ReadMemStats(&m1)
				alloc := m1.TotalAlloc - m0.TotalAlloc
				if run == 0 || dur < best {
					best = dur
				}
				if run == 0 || alloc < bestAlloc {
					bestAlloc = alloc
				}
			}
			t.Logf("%s: best=%v alloc=%dB", tc.name, best, bestAlloc)
			if !raceDetectorEnabled && best > budgetMatrixMaxDuration {
				t.Fatalf("%s: min duration %v > %v", tc.name, best, budgetMatrixMaxDuration)
			}
			if bestAlloc > budgetMatrixMaxAlloc {
				t.Fatalf("%s: alloc %d > %d bytes", tc.name, bestAlloc, budgetMatrixMaxAlloc)
			}
		})
	}
}

func buildFullTableExpr() string {
	var b strings.Builder
	b.WriteByte('[')
	for r := 0; r < MaxTableRows; r++ {
		if r > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('{')
		for c := 0; c < MaxTableCols; c++ {
			if c > 0 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, "c%d:%d", c, (r+c)%10)
		}
		b.WriteByte('}')
	}
	b.WriteByte(']')
	return b.String()
}

func TestIUIFullTable500x30NotBlocked(t *testing.T) {
	tblExpr := buildFullTableExpr()
	if len(tblExpr) > MaxSourceBytes-128 {
		t.Fatalf("full table source exceeds MaxSourceBytes: %d", len(tblExpr))
	}
	cases := []struct {
		name string
		src  string
	}{
		{name: "direct_prop", src: `<Table rows={` + tblExpr + `} />`},
		{name: "via_state", src: `<State tbl={` + tblExpr + `} /><Table rows={tbl} />`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, diag, err := ResolveAndValidate(tc.src, nil); err != nil {
				t.Fatalf("strict mode blocked full table: err=%v diag=%+v", err, diag)
			}
			_, _, diags, err := ResolveLenient(tc.src, nil, false)
			if err != nil {
				t.Fatalf("lenient mode failed: %v", err)
			}
			for _, d := range diags {
				if strings.Contains(d.Message, "eval_steps") {
					t.Fatalf("lenient mode hit eval_steps on full table: %+v", d)
				}
			}
		})
	}
}

func TestIUIButtonFreshScopeAndDoubleLimit(t *testing.T) {
	t.Run("fresh_calc_and_each_local_scope", func(t *testing.T) {
		src := `<Card title="作用域刷新">
  <State n={1} picked="" mode={0} />
  <Calc c={n*2} items={mode == 0 ? ["A","B"] : ["X","Y"]} />
  <Text>n={n} c={c} picked={picked}</Text>
  <Button label="取派生" do="n = c" />
  <Button label="切列表" do="mode = 1" />
  <Each items={items}>
    <Button label={"选"+(""+index)} do="picked = item" />
  </Each>
</Card>`
		st := NewBlockState()
		pal := theme.Compute(false, s.Hex("#339cff"), 0.6)
		pal.Reduced = true

		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(pal))
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12)).Children(func() {
				RenderLive(func() string { return src }, nil, st, RenderOptions{
					Key:           "fresh-scope",
					PaneKey:       "pane-fresh-scope",
					Interactive:   func() bool { return true },
					ReducedMotion: true,
				})
			})
		}, 600, 400)
		defer tt.Close()

		tt.Frame()
		tt.Click("取派生")
		tt.Frame()
		if st.Value("n") != float64(2) {
			t.Fatalf("first click n=c expected 2, got %v", st.Value("n"))
		}
		tt.Click("取派生")
		tt.Frame()
		if st.Value("n") != float64(4) {
			t.Fatalf("second click n=c must read fresh CalcScope c=4, got %v", st.Value("n"))
		}
		tt.Click("选0")
		tt.Frame()
		if st.Value("picked") != "A" {
			t.Fatalf("expected picked=A, got %v", st.Value("picked"))
		}
		tt.Click("切列表")
		tt.Frame()
		tt.Click("选0")
		tt.Frame()
		if st.Value("picked") != "X" {
			t.Fatalf("expected picked=X from fresh LocalScope, got %v", st.Value("picked"))
		}
	})

	t.Run("double_action_hits_limit_keeps_old_value", func(t *testing.T) {
		st := NewBlockState()
		st.SetDefaults(map[string]any{"x": []any{float64(0), float64(0)}})
		var lastOK any
		hitErr := false
		for i := 0; i < 20; i++ {
			before := st.Value("x")
			_, err := ExecuteAction("x = [x,x]", st, nil, nil, nil)
			if err != nil {
				hitErr = true
				if st.Value("x") == nil {
					t.Fatal("failed action cleared old value")
				}
				if retainedValueCost(st.Value("x")) != retainedValueCost(before) {
					t.Fatalf("click %d: failed action mutated x size", i)
				}
				continue
			}
			lastOK = st.Value("x")
		}
		if !hitErr {
			t.Fatal("expected repeated x=[x,x] to hit size/steps limit within 20 clicks")
		}
		if retainedValueCost(lastOK) > MaxEvalSteps {
			t.Fatalf("last accepted x exceeded limit: %d", retainedValueCost(lastOK))
		}
	})
}
