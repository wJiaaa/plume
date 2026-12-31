// iui_streaming_state_style_test.go 覆盖 State 默认值优先级、流式半截记号与属性顺序稳定性、
// 指数级嵌套字面量防爆内存、reset() 保留求值默认值及 Badge/Callout/Button 动态样式联动。
package nativeui

import (
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/nativeui/dsl"
	"plume/internal/ui/tokens/theme"
)

func TestIUIStateOverridesControlDefaults(t *testing.T) {
	t.Run("state_before_controls", func(t *testing.T) {
		src := `<Card title="默认值优先级">
  <State people={4} note="hello" env="prod" pick="b" on={true} />
  <Slider name="people" label="人数" min={1} max={20} />
  <Input name="note" label="备注" />
  <Select name="env" label="环境" options='["dev","prod"]' />
  <Choice name="pick" label="选项" options='["a","b"]' />
  <Toggle name="on" label="启用" />
  <Text>快照：{people}|{note}|{env}|{pick}|{on}</Text>
  <Button label="加一" do="people = people + 1" />
  <Button label="提交" send="p={people} n={note} e={env} k={pick} o={on}" />
</Card>`
		st := NewBlockState()
		var sent string
		pal := theme.Compute(false, s.Hex("#339cff"), 0.6)
		pal.Reduced = true

		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(pal))
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16)).Children(func() {
				RenderLive(func() string { return src }, nil, st, RenderOptions{
					Key:           "state-override",
					PaneKey:       "pane-state-override",
					Interactive:   func() bool { return true },
					ReducedMotion: true,
					OnSend: func(_, model string) bool {
						sent = model
						return true
					},
				})
			})
		}, 680, 760)
		defer tt.Close()

		tt.Frame()
		wantDefs := map[string]string{
			"people": "4",
			"note":   "hello",
			"env":    "prod",
			"pick":   "b",
			"on":     "true",
		}
		for k, want := range wantDefs {
			if got := dsl.FormatAny(st.Value(k)); got != want {
				t.Fatalf("state.Value(%q)=%q, want %q", k, got, want)
			}
			if got := dsl.FormatAny(st.defaults[k]); got != want {
				t.Fatalf("state.defaults[%q]=%q, want %q", k, got, want)
			}
		}
		if !tt.HasText("快照：4|hello|prod|b|true") {
			t.Fatalf("interpolated text mismatch, texts=%q", tt.Texts())
		}
		// 核对控件自身渲染读到的初值（Slider 右侧数值、Input 文本、Select 显示项）。
		if !tt.HasText("4") || !tt.HasText("hello") || !tt.HasText("prod") {
			t.Fatalf("controls did not reflect State defaults, texts=%q", tt.Texts())
		}

		tt.Click("提交")
		tt.Frame()
		if !strings.Contains(sent, "p=4 n=hello e=prod k=b o=true") {
			t.Fatalf("send payload mismatch: %q", sent)
		}

		tt.Click("加一")
		tt.Frame()
		if got := dsl.FormatAny(st.Value("people")); got != "5" {
			t.Fatalf("after do people=people+1 got %q, want 5", got)
		}
		if !tt.HasText("快照：5|hello|prod|b|true") {
			t.Fatalf("linked text after increment mismatch, texts=%q", tt.Texts())
		}
	})

	t.Run("state_after_controls", func(t *testing.T) {
		src := `<Card title="后置声明">
  <Slider name="people" label="人数" min={1} max={20} />
  <Input name="note" label="备注" />
  <Select name="env" label="环境" options='["dev","prod"]' />
  <Choice name="pick" label="选项" options='["a","b"]' />
  <Toggle name="on" label="启用" />
  <State people={4} note="hello" env="prod" pick="b" on={true} />
  <Text>结果：{people}|{note}|{env}|{pick}|{on}</Text>
</Card>`
		_, defs, _, err := ResolveLenient(src, nil, false)
		if err != nil {
			t.Fatalf("ResolveLenient failed: %v", err)
		}
		if dsl.FormatAny(defs["people"]) != "4" || dsl.FormatAny(defs["note"]) != "hello" ||
			dsl.FormatAny(defs["env"]) != "prod" || dsl.FormatAny(defs["pick"]) != "b" || dsl.FormatAny(defs["on"]) != "true" {
			t.Fatalf("post-declared State should override control defaults, got defs=%v", defs)
		}
	})
}

func TestIUIStreamingNoHalfTokensAndStablePaths(t *testing.T) {
	samples := []struct {
		name     string
		src      string
		skipPref []string
	}{
		{name: "trend", src: sampleTrendDSL},
		{name: "compound", src: sampleCompoundDSL, skipPref: []string{"0.7."}},
		{name: "quiz", src: sampleQuizDSL, skipPref: []string{"0.3.", "0.4.", "0.5."}},
	}

	for _, tc := range samples {
		t.Run(tc.name, func(t *testing.T) {
			runes := []rune(tc.src)
			seen := map[string]int{}
			for i := 0; i <= len(runes); i++ {
				prefix := string(runes[:i])
				roots, _, _, err := ResolveLenient(prefix, nil, true)
				if err != nil {
					t.Fatalf("pos %d: unexpected error: %v", i, err)
				}
				cur := map[string]bool{}
				walkResolved(roots, func(n *ResolvedNode) {
					key := n.Path + "\x00" + n.Type
					if !hasAnyPrefix(n.Path, tc.skipPref) {
						cur[key] = true
						if _, ok := seen[key]; !ok {
							seen[key] = i
						}
					}
					checkNoHalfTokenText(t, i, n.Path, "Text", n.Text)
					for pk, pv := range n.Props {
						if str, ok := pv.(string); ok {
							checkNoHalfTokenText(t, i, n.Path, "Props."+pk, str)
						}
					}
				})
				for key, firstPos := range seen {
					if !cur[key] {
						t.Fatalf("pos %d: node %q appeared at pos %d then disappeared (prefix tail=%q)",
							i, key, firstPos, tailRunes(runes[:i], 40))
					}
				}
			}
		})
	}
}

func walkResolved(list []*ResolvedNode, fn func(*ResolvedNode)) {
	for _, n := range list {
		if n == nil {
			continue
		}
		fn(n)
		walkResolved(n.Children, fn)
	}
}

func hasAnyPrefix(s string, prefs []string) bool {
	for _, p := range prefs {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func checkNoHalfTokenText(t *testing.T, pos int, path, field, val string) {
	t.Helper()
	if val == "" {
		return
	}
	if strings.HasSuffix(val, "<") || strings.HasSuffix(val, "</") {
		t.Fatalf("pos %d node %s %s ends with half tag marker: %q", pos, path, field, val)
	}
	if hasUnclosedBrace(val) {
		t.Fatalf("pos %d node %s %s contains unclosed '{': %q", pos, path, field, val)
	}
}

func hasUnclosedBrace(src string) bool {
	for i := 0; i < len(src); {
		if src[i] != '{' {
			i++
			continue
		}
		_, next, err := dsl.ScanBalanced(src, i, '{', '}')
		if err != nil {
			return true
		}
		i = next
	}
	return false
}

func tailRunes(r []rune, n int) string {
	if len(r) <= n {
		return string(r)
	}
	return string(r[len(r)-n:])
}

func TestIUIStreamDataBeforeOtherProps(t *testing.T) {
	cases := []struct {
		name     string
		src      string
		wantType string
	}{
		{
			name:     "chart_bare_data_before_attrs",
			src:      `<Card title="图"><Chart data=[{day:"D1",v:1},{day:"D2",v:2}] kind="area" title="访问趋势" height="160" /></Card>`,
			wantType: CompChart,
		},
		{
			name:     "chart_brace_data_before_attrs",
			src:      `<Card title="图"><Chart data={[{day:"D1",v:1},{day:"D2",v:2}]} kind="bar" title="柱图" /></Card>`,
			wantType: CompChart,
		},
		{
			name:     "table_bare_rows_before_columns",
			src:      `<Card title="表"><Table rows=[["甲",1],["乙",2]] columns=["名称","数值"] /></Card>`,
			wantType: CompTable,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runes := []rune(tc.src)
			appearedAt := -1
			for i := 0; i <= len(runes); i++ {
				roots, _, _, err := ResolveLenient(string(runes[:i]), nil, true)
				if err != nil {
					t.Fatalf("pos %d: unexpected error: %v", i, err)
				}
				found := false
				walkResolved(roots, func(n *ResolvedNode) {
					if n.Type == tc.wantType {
						found = true
					}
				})
				if appearedAt < 0 && found {
					appearedAt = i
				} else if appearedAt >= 0 && !found {
					t.Fatalf("pos %d: %s appeared at pos %d then disappeared (tail=%q)",
						i, tc.wantType, appearedAt, tailRunes(runes[:i], 36))
				}
			}
			if appearedAt < 0 {
				t.Fatalf("%s never appeared while streaming", tc.wantType)
			}
		})
	}
}

func TestIUIExponentialLiteralBombs(t *testing.T) {
	buildChain := func(tag, initExpr, stepFmt, tail string) string {
		var b strings.Builder
		fmt.Fprintf(&b, "<%s a0={%s}", tag, initExpr)
		for i := 1; i < 30; i++ {
			fmt.Fprintf(&b, " a%d={%s}", i, fmt.Sprintf(stepFmt, i-1, i-1))
		}
		b.WriteString(" />")
		b.WriteString(tail)
		return b.String()
	}

	cases := []struct {
		name string
		src  string
	}{
		{name: "state_array_30", src: buildChain(CompState, "[0,0]", "[a%d,a%d]", "")},
		{name: "calc_array_30_text", src: buildChain(CompCalc, "[0,0]", "[a%d,a%d]", "<Text>{a29}</Text>")},
		{name: "state_object_30", src: buildChain(CompState, `{x:0,y:0}`, `{x:a%d,y:a%d}`, "")},
		{name: "state_trailing_comma_30", src: buildChain(CompState, "[0,0,]", "[a%d,a%d,]", "")},
		{name: "state_obj_trailing_comma_30", src: buildChain(CompState, `{x:0,y:0,}`, `{x:a%d,y:a%d,}`, "")},
	}
	for _, sc := range amplificationCases() {
		cases = append(cases, sc)
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Now()
			_, _, diags, err := ResolveLenient(tc.src, nil, false)
			dur := time.Since(start)
			t.Logf("%s: %v (len=%d)", tc.name, dur, len(tc.src))
			if !raceDetectorEnabled && dur > 250*time.Millisecond {
				t.Fatalf("%s took %v > 250ms", tc.name, dur)
			}
			hit := err != nil && (strings.Contains(err.Error(), "expr_size_limit") || strings.Contains(err.Error(), "eval_steps"))
			for _, d := range diags {
				if strings.Contains(d.Message, "expr_size_limit") || strings.Contains(d.Message, "eval_steps") {
					hit = true
				}
			}
			if !hit {
				t.Fatalf("%s expected size/steps guard diagnostic, err=%v diags=%v", tc.name, err, diags)
			}
		})
	}
}

func buildNestedArr13() string {
	var b strings.Builder
	b.WriteString(`<State a0={[0,0]}`)
	for i := 1; i <= 13; i++ {
		fmt.Fprintf(&b, " a%d={[a%d,a%d]}", i, i-1, i-1)
	}
	b.WriteString(" />")
	return b.String()
}

func buildDoubledStr13() string {
	var b strings.Builder
	b.WriteString(`<State s0="abcdefgh"`)
	for i := 1; i <= 13; i++ {
		fmt.Fprintf(&b, " s%d={s%d+s%d}", i, i-1, i-1)
	}
	b.WriteString(" />")
	return b.String()
}

func amplificationCases() []struct{ name, src string } {
	arr13 := buildNestedArr13()
	str13 := buildDoubledStr13()
	return []struct{ name, src string }{
		{name: "state_a13_cmp_map", src: arr13 + `<Calc z={map(range(0,499),i,map(range(0,499),j,""==a13))} />`},
		{name: "state_a13_upper_map", src: arr13 + `<Calc z={map(range(0,499),i,map(range(0,499),j,upper(a13)))} />`},
		{name: "state_s13_len_map", src: str13 + `<Calc z={map(range(0,499),i,map(range(0,499),j,len(s13)))} />`},
		{name: "each_200_text_s13", src: str13 + `<Each items={range(0,199)}>` + strings.Repeat(`<Text>{s13}</Text>`, 6) + `</Each>`},
		{name: "each_200_prop_s13", src: str13 + `<Each items={range(0,199)}>` + strings.Repeat(`<Text text={s13} />`, 6) + `</Each>`},
		{name: "each_200_state_40_a13", src: arr13 + `<Each items={range(0,199)}><State ` + buildStateCopies("b", 40, "a13") + ` /></Each>`},
		{name: "map2_ternary_60k_str", src: `<Calc z={map(range(0,499),i,map(range(0,499),j,true?1:"` + strings.Repeat("x", 60000) + `"))} />`},
		{name: "minus_chain_250k", src: `<Text>{` + strings.TrimSuffix(strings.Repeat("a-", 125000), "-") + `}</Text>`},
	}
}

func buildStateCopies(prefix string, count int, valExpr string) string {
	var b strings.Builder
	for i := 0; i < count; i++ {
		if i > 0 {
			b.WriteByte(' ')
		}
		fmt.Fprintf(&b, "%s%d={%s}", prefix, i, valExpr)
	}
	return b.String()
}

type fuzzSeed struct {
	src  string
	open bool
}

func extraFuzzSeeds() []fuzzSeed {
	out := []fuzzSeed{
		{src: `<Chart data=[{day:"12/14",n:42},{day:"12/15"`, open: true},
		{src: `<Card title={a + b}><Text>a < b</Text>`, open: true},
		{src: strings.Repeat("{", 128), open: false},
		{src: strings.Repeat("<Stack>", 50), open: false},
	}
	for _, sc := range amplificationCases() {
		out = append(out, fuzzSeed{src: sc.src, open: false})
	}
	return out
}

func TestIUIResetKeepsEvaluatedDefaults(t *testing.T) {
	src := `<Card title="重置校验">
  <State step={1} />
  <Calc show={step} />
  <Slider name="vol" min={0} max={100} default={30} label="音量" />
  <Text>step={step} show={show} vol={vol}</Text>
  <Button label="加一" do="step = step + 1" />
  <Button label="重置加五" do="reset(); step = step + 5" />
  <Button label="仅重置" do="reset()" />
</Card>`
	st := NewBlockState()
	pal := theme.Compute(false, s.Hex("#339cff"), 0.6)
	pal.Reduced = true

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16)).Children(func() {
			RenderLive(func() string { return src }, nil, st, RenderOptions{
				Key:           "reset-defaults",
				PaneKey:       "pane-reset",
				Interactive:   func() bool { return true },
				ReducedMotion: true,
			})
		})
	}, 640, 420)
	defer tt.Close()

	tt.Frame()
	tt.Click("加一")
	tt.Frame()
	if got := dsl.FormatAny(st.Value("step")); got != "2" {
		t.Fatalf("after +1 expected step=2, got %s", got)
	}

	tt.Click("重置加五")
	tt.Frame()
	if got := dsl.FormatAny(st.Value("step")); got != "6" {
		t.Fatalf("after reset(); step=step+5 expected step=6, got %s", got)
	}
	if !tt.HasText("step=6 show=6 vol=30") {
		t.Fatalf("linked text mismatch after reset+5, texts=%q", tt.Texts())
	}

	// 真实拖动滑杆到偏右位置，再点「仅重置」确认回到初始值 30。
	lblRect, ok := tt.Find("音量")
	if !ok {
		t.Fatalf("slider label not found, texts=%q", tt.Texts())
	}
	trackY := lblRect.Y + lblRect.H + 16
	tt.Press(ui.Point{X: lblRect.X + 420, Y: trackY}, 0)
	tt.MoveTo(ui.Point{X: lblRect.X + 420, Y: trackY})
	tt.Release(ui.Point{X: lblRect.X + 420, Y: trackY})
	tt.Frame()
	if dsl.ToFloat(st.Value("vol")) <= 50 {
		t.Fatalf("expected dragged vol > 50, got %v", st.Value("vol"))
	}

	tt.Click("仅重置")
	tt.Frame()
	if got := dsl.FormatAny(st.Value("vol")); got != "30" {
		t.Fatalf("after reset() expected vol=30, got %s", got)
	}
	if !tt.HasText("step=1 show=1 vol=30") {
		t.Fatalf("linked text mismatch after reset, texts=%q", tt.Texts())
	}
}

func TestIUIBadgeCalloutButtonDynamicStyle(t *testing.T) {
	counts := map[string]int{}
	nodeBuildHook = func(kind, path string) {
		counts[kind+":"+path]++
	}
	defer func() { nodeBuildHook = nil }()

	src := `<Card title="样式联动">
  <State over={false} />
  <Badge tone={over ? "danger" : "success"} text={over ? "超预算" : "正常"} />
  <Callout tone={over ? "danger" : "success"} title="提示">状态正文</Callout>
  <Button label="切换" primary={over} do="over = !over" />
  <Text>固定文本</Text>
</Card>`
	st := NewBlockState()
	pal := theme.Compute(false, s.Hex("#339cff"), 0.6)

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Background(pal.Shell)).Children(func() {
			RenderLive(func() string { return src }, nil, st, RenderOptions{
				Key:           "dyn-style",
				PaneKey:       "pane-dyn-style",
				Interactive:   func() bool { return true },
				ReducedMotion: false,
			})
		})
	}, 640, 420)
	defer tt.Close()

	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("initial animations must settle before toggling state")
	}

	badgeBefore, ok := tt.Find("正常")
	if !ok {
		t.Fatalf("initial badge text not found, texts=%q", tt.Texts())
	}
	calloutTitle, ok := tt.Find("提示")
	if !ok {
		t.Fatalf("callout title not found, texts=%q", tt.Texts())
	}
	btnRect, ok := tt.Find("切换")
	if !ok {
		t.Fatalf("toggle button not found, texts=%q", tt.Texts())
	}
	beforeImg := tt.Image()
	clear(counts)

	// 先通过状态直接切换，排除按钮点击自带的 hover/press 弹簧过渡，严证切换样式零淡入重播。
	st.SetValue("over", true)
	tt.Frame()
	afterImg := tt.Image()

	if !tt.HasText("超预算") {
		t.Fatalf("expected updated badge text 超预算 in same frame, texts=%q", tt.Texts())
	}
	if tt.FrameRequested() {
		t.Fatal("tone change must not replay entrance animation")
	}
	if counts["badge:0.1"] != 1 || counts["callout-icon:0.2"] != 1 || counts["button:0.3"] != 1 {
		t.Fatalf("unexpected rebuild counts: %v", counts)
	}
	for k, n := range counts {
		if strings.HasPrefix(k, "text:") && n > 0 {
			t.Fatalf("unrelated text node rebuilt %d times (%s)", n, k)
		}
	}

	badgeRect := expandRect(badgeBefore, 12, 8)
	calloutIconRect := ui.Rect{X: calloutTitle.X - 30, Y: calloutTitle.Y - 4, W: 30, H: 24}
	calloutBoxRect := ui.Rect{X: calloutTitle.X - 36, Y: calloutTitle.Y - 12, W: 520, H: 60}
	btnBoxRect := expandRect(btnRect, 14, 10)

	if !regionDiffers(beforeImg, afterImg, badgeRect) {
		t.Fatal("badge pixels did not change when tone switched from success to danger")
	}
	if !regionDiffers(beforeImg, afterImg, calloutIconRect) {
		t.Fatal("callout icon pixels did not change when tone switched")
	}
	if !regionDiffers(beforeImg, afterImg, calloutBoxRect) {
		t.Fatal("callout box pixels did not change when tone switched")
	}
	if !regionDiffers(beforeImg, afterImg, btnBoxRect) {
		t.Fatal("button pixels did not change when primary switched")
	}
	if deltaRMinusG(afterImg, calloutIconRect) <= deltaRMinusG(beforeImg, calloutIconRect) {
		t.Fatalf("callout icon did not shift toward danger red: before=%v after=%v",
			deltaRMinusG(beforeImg, calloutIconRect), deltaRMinusG(afterImg, calloutIconRect))
	}

	// 再真实点击「切换」按钮确认双向联动并恢复 success 配色，且不重播淡入。
	clear(counts)
	tt.Click("切换")
	tt.Frame()
	restoredImg := tt.Image()
	if !tt.HasText("正常") {
		t.Fatalf("expected button click to toggle back to 正常, texts=%q", tt.Texts())
	}
	if counts["badge:0.1"] != 1 || counts["callout-icon:0.2"] != 1 || counts["button:0.3"] != 1 {
		t.Fatalf("unexpected rebuild counts after click: %v", counts)
	}
	if deltaRMinusG(restoredImg, calloutIconRect) >= deltaRMinusG(afterImg, calloutIconRect) {
		t.Fatalf("callout icon did not shift back to success green: danger=%v restored=%v",
			deltaRMinusG(afterImg, calloutIconRect), deltaRMinusG(restoredImg, calloutIconRect))
	}
}

func expandRect(r ui.Rect, dx, dy float32) ui.Rect {
	return ui.Rect{X: r.X - dx, Y: r.Y - dy, W: r.W + dx*2, H: r.H + dy*2}
}

func regionDiffers(a, b image.Image, r ui.Rect) bool {
	if a == nil || b == nil {
		return false
	}
	bounds := a.Bounds().Intersect(b.Bounds())
	x0 := max(bounds.Min.X, int(r.X))
	y0 := max(bounds.Min.Y, int(r.Y))
	x1 := min(bounds.Max.X, int(r.X+r.W))
	y1 := min(bounds.Max.Y, int(r.Y+r.H))
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			r1, g1, b1, _ := a.At(x, y).RGBA()
			r2, g2, b2, _ := b.At(x, y).RGBA()
			if r1 != r2 || g1 != g2 || b1 != b2 {
				return true
			}
		}
	}
	return false
}

func deltaRMinusG(img image.Image, r ui.Rect) int64 {
	bounds := img.Bounds()
	x0 := max(bounds.Min.X, int(r.X))
	y0 := max(bounds.Min.Y, int(r.Y))
	x1 := min(bounds.Max.X, int(r.X+r.W))
	y1 := min(bounds.Max.Y, int(r.Y+r.H))
	var sum int64
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			rr, gg, _, _ := img.At(x, y).RGBA()
			sum += int64(rr>>8) - int64(gg>>8)
		}
	}
	return sum
}
