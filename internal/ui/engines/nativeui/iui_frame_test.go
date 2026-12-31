// iui_frame_test.go 验证智能界面一的逐帧稳定性、闭合零重建、60 帧拖滑杆、输入框保焦、
// CanSend 与 do→send 顺序、模糊/极限边界以及 6KB/200 节点解析求值中位数基准。
package nativeui

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/nativeui/dsl"
	"plume/internal/ui/tokens/theme"
)

const sampleTrendDSL = `<Card title="访问趋势">
  <State scale={1} />
  <Calc total={round(scale*210, 0)} peak={round(scale*60, 0)} />
  <Calc series={map(range(1, 6), i, {day:"D" + i, val:round(i*10*scale, 1)})} />
  <Row>
    <Stat label="总访问" value={num(total, 0)} />
    <Stat label="峰值" value={num(peak, 0)} />
  </Row>
  <Slider name="scale" label="倍率" min="1" max="5" step="0.5" default="1" unit="x" />
  <Chart kind="area" title="趋势曲线" x="day" y="val" height="160" data={series} />
  <Text>说明：当前倍率 {scale}x，均值 {round(avg(map(range(1, 6), i, i*10*scale)), 1)}</Text>
</Card>`

const sampleCompoundDSL = `<Card title="复利模拟">
  <State principal={10000} rate={5} years={10} note="" />
  <Calc total={round(principal*pow(1+rate/100, years), 0)} gain={total-principal} />
  <Calc points={map(range(1, 5), i, {y:"第" + i + "段", v:round(principal*pow(1+rate/100, i*years/4), 0)})} />
  <Text>无关说明：固定文本不随滑杆变化</Text>
  <Row>
    <Stat label="固定指标" value="42" />
    <Stat label="期末总额" value={num(total, 0)} />
  </Row>
  <Slider name="years" label="年限" min="1" max="30" step="1" default="10" unit="年" />
  <Text>联动年限：{years} 年，收益 {num(gain, 0)}</Text>
  <If when={years >= 10}>
    <Text>已达到长期持有区间</Text>
  </If>
  <Chart kind="bar" title="增长阶段" x="y" y="v" height="150" data={points} />
  <Button label="加一年" do="years = years + 1" />
</Card>`

const sampleQuizDSL = `<Card title="快速测验">
  <State step={1} score={0} />
  <Calc finished={step > 2} />
  <Text>当前得分：{score}</Text>
  <If when={step == 1}>
    <Text>第一题：1 + 1 等于多少？</Text>
    <Button label="答对进下题" do="step = 2; score = score + 10" />
  </If>
  <If when={step == 2}>
    <Text>第二题：2 * 3 等于多少？</Text>
    <Button label="完成测验" do="step = 3; score = score + 10" />
  </If>
  <If when={finished}>
    <Text>测验结束，总分 {score}</Text>
    <Button label="重新开始" do="reset()" />
  </If>
</Card>`

type frameSampleCase struct {
	name      string
	src       string
	anchors   []string
	mutateAt  int
	mutateKey string
	mutateVal any
	checkVal  string
}

func runFrameByFrameCase(t *testing.T, tc frameSampleCase) {
	t.Helper()
	runes := []rune(tc.src)
	srcSig := ui.NewSignal("")
	openSig := ui.NewSignal(true)
	st := NewBlockState()
	pal := theme.Compute(false, s.Hex("#339cff"), 0.6)
	pal.Reduced = true

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12)).Children(func() {
			RenderLive(srcSig.Get, openSig.Get, st, RenderOptions{
				Key:           "frame-" + tc.name,
				PaneKey:       "pane-frame-" + tc.name,
				Interactive:   func() bool { return true },
				ReducedMotion: true,
			})
		})
	}, 720, 960)
	defer tt.Close()

	rng := rand.New(rand.NewSource(42))
	seenRect := map[string]ui.Rect{}
	mutated := false
	pos := 0
	for pos < len(runes) {
		step := 1 + rng.Intn(4)
		pos = min(len(runes), pos+step)
		srcSig.Set(string(runes[:pos]))
		if !mutated && tc.mutateKey != "" && pos*100/len(runes) >= tc.mutateAt {
			st.SetValue(tc.mutateKey, tc.mutateVal)
			mutated = true
		}
		tt.Frame()
		if mutated && dsl.FormatAny(st.Value(tc.mutateKey)) != tc.checkVal {
			t.Fatalf("pos %d: user value %s overwritten, got %v want %s",
				pos, tc.mutateKey, st.Value(tc.mutateKey), tc.checkVal)
		}
		verifyAnchorGeometry(t, tt, tc.anchors, seenRect, pos)
	}
	openSig.Set(false)
	tt.Frame()
	if tc.mutateKey != "" && dsl.FormatAny(st.Value(tc.mutateKey)) != tc.checkVal {
		t.Fatalf("close frame: user value %s lost, got %v want %s",
			tc.mutateKey, st.Value(tc.mutateKey), tc.checkVal)
	}
	verifyAnchorGeometry(t, tt, tc.anchors, seenRect, len(runes))
}

func TestIUIFrameByFrameSamples(t *testing.T) {
	cases := []frameSampleCase{
		{
			name:      "trend",
			src:       sampleTrendDSL,
			anchors:   []string{"访问趋势", "总访问", "峰值", "倍率"},
			mutateAt:  55,
			mutateKey: "scale",
			mutateVal: float64(3),
			checkVal:  "3",
		},
		{
			name:      "compound",
			src:       sampleCompoundDSL,
			anchors:   []string{"复利模拟", "无关说明：固定文本不随滑杆变化", "固定指标", "年限"},
			mutateAt:  60,
			mutateKey: "years",
			mutateVal: float64(22),
			checkVal:  "22",
		},
		{
			name:      "quiz",
			src:       sampleQuizDSL,
			anchors:   []string{"快速测验"},
			mutateAt:  50,
			mutateKey: "score",
			mutateVal: float64(15),
			checkVal:  "15",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) { runFrameByFrameCase(t, tc) })
	}
}

func verifyAnchorGeometry(t *testing.T, tt *ui.Tester, anchors []string, seen map[string]ui.Rect, pos int) {
	t.Helper()
	heightChanged := false
	curRects := make(map[string]ui.Rect, len(anchors))
	for _, anchor := range anchors {
		rect, ok := tt.Find(anchor)
		if prev, existed := seen[anchor]; existed {
			if !ok {
				t.Fatalf("pos %d: anchor %q disappeared after appearing", pos, anchor)
			}
			if absF32(rect.X-prev.X) > 1 || absF32(rect.W-prev.W) > 1 {
				t.Fatalf("pos %d: anchor %q x/w shifted: prev=%+v cur=%+v", pos, anchor, prev, rect)
			}
			if absF32(rect.H-prev.H) > 1 {
				heightChanged = true
			}
			if !heightChanged && absF32(rect.Y-prev.Y) > 1 {
				t.Fatalf("pos %d: anchor %q y shifted without height change above: prev=%+v cur=%+v",
					pos, anchor, prev, rect)
			}
		}
		if ok {
			curRects[anchor] = rect
			seen[anchor] = rect
		}
	}
	for i := 0; i < len(anchors); i++ {
		ra, okA := curRects[anchors[i]]
		if !okA {
			continue
		}
		for j := i + 1; j < len(anchors); j++ {
			rb, okB := curRects[anchors[j]]
			if !okB {
				continue
			}
			if rectsOverlap(ra, rb) {
				t.Fatalf("pos %d: anchors %q and %q overlap: %+v vs %+v",
					pos, anchors[i], anchors[j], ra, rb)
			}
		}
	}
}

func absF32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func rectsOverlap(a, b ui.Rect) bool {
	ox := min(a.X+a.W, b.X+b.W) - max(a.X, b.X)
	oy := min(a.Y+a.H, b.Y+b.H) - max(a.Y, b.Y)
	return ox > 1 && oy > 1
}

func TestIUICloseFramePixelIdentical(t *testing.T) {
	srcSig := ui.NewSignal(sampleTrendDSL)
	openSig := ui.NewSignal(true)
	st := NewBlockState()
	pal := theme.Compute(false, s.Hex("#339cff"), 0.6)

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Background(pal.Shell)).Children(func() {
			RenderLive(srcSig.Get, openSig.Get, st, RenderOptions{
				Key:           "close-eq",
				PaneKey:       "pane-close",
				Interactive:   func() bool { return true },
				ReducedMotion: false,
			})
		})
	}, 720, 720)
	defer tt.Close()

	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("settled frame should be 0fps before close")
	}
	beforeImg := tt.Image()
	beforeMade := tt.Stats().Made

	openSig.Set(false)
	tt.Frame()
	afterMade := tt.Stats().Made
	if afterMade != beforeMade {
		t.Fatalf("close frame made elements: before=%d after=%d", beforeMade, afterMade)
	}
	if chartImagesDiffer(beforeImg, tt.Image()) {
		t.Fatal("close frame pixels differ from preceding open frame")
	}
	if tt.FrameRequested() {
		t.Fatal("close frame should not trigger animation")
	}
}

func TestIUISlider60FramesZeroRebuild(t *testing.T) {
	counts := map[string]int{}
	nodeBuildHook = func(kind, path string) {
		counts[kind+":"+path]++
	}
	defer func() { nodeBuildHook = nil }()

	srcSig := ui.NewSignal(sampleCompoundDSL)
	openSig := ui.NewSignal(false)
	st := NewBlockState()
	pal := theme.Compute(false, s.Hex("#339cff"), 0.6)

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Background(pal.Shell)).Children(func() {
			RenderLive(srcSig.Get, openSig.Get, st, RenderOptions{
				Key:           "slider-60",
				PaneKey:       "pane-slider",
				Interactive:   func() bool { return true },
				ReducedMotion: false,
			})
		})
	}, 720, 900)
	defer tt.Close()

	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("initial animations must settle before dragging slider")
	}

	lblRect, ok := tt.Find("年限")
	if !ok {
		t.Fatalf("slider label not found, texts=%q", tt.Texts())
	}
	clear(counts)

	// 滑杆标签下方即为水平轨道，按下后按 60 帧左右往返拖拽。
	trackY := lblRect.Y + lblRect.H + 16
	startX := lblRect.X + 20
	endX := lblRect.X + 460
	tt.Press(ui.Point{X: startX + 120, Y: trackY}, 0)
	tt.Frame()

	distinctYears := map[string]bool{}
	for i := 0; i < 60; i++ {
		ratio := float32(i%30) / 29.0
		if (i/30)%2 == 1 {
			ratio = 1 - ratio
		}
		x := startX + (endX-startX)*ratio
		tt.MoveTo(ui.Point{X: x, Y: trackY})
		tt.Frame()

		curYears := dsl.FormatAny(st.Value("years"))
		distinctYears[curYears] = true
		wantText := fmt.Sprintf("联动年限：%s 年", curYears)
		found := false
		for _, txt := range tt.Texts() {
			if strings.HasPrefix(txt, wantText) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("frame %d: dependent text did not update in same frame for years=%s, texts=%q",
				i, curYears, tt.Texts())
		}
		// 读数滚动本身要出帧，所以直接看图表：值没变时下一帧应与这一帧相同，否则就是在重播入场动画。
		title, hasTitle := tt.Find("增长阶段")
		button, hasButton := tt.Find("加一年")
		if !hasTitle || !hasButton || button.Y-title.Y < 100 {
			t.Fatalf("frame %d: chart area not found, texts=%q", i, tt.Texts())
		}
		shown := tt.Image()
		tt.Frame()
		if regionDiffers(shown, tt.Image(), ui.Rect{X: 0, Y: title.Y, W: 720, H: button.Y - title.Y - 12}) {
			t.Fatalf("frame %d: chart rebuild during slider drag replayed entrance animation", i)
		}
	}
	tt.Release(ui.Point{X: startX + 60, Y: trackY})
	tt.Advance(time.Second)
	if tt.FrameRequested() {
		t.Fatal("animations must settle after the drag ends")
	}

	if len(distinctYears) < 10 {
		t.Fatalf("slider drag produced too few distinct values: %v", distinctYears)
	}
	for k, n := range counts {
		if strings.HasPrefix(k, "slider:") && n > 0 {
			t.Fatalf("slider rebuilt %d times during 60-frame drag (%s)", n, k)
		}
		// 0.7.* 位于 <If when={years >= 10}> 分支内，跨阈值时允许正常挂载/卸载。
		if strings.HasPrefix(k, "text:0.7.") {
			continue
		}
		if (strings.HasPrefix(k, "text:") || strings.HasPrefix(k, "stat:")) && n > 0 {
			t.Fatalf("unrelated or bound display node rebuilt %d times during drag (%s)", n, k)
		}
	}
}

func TestIUIInput20CharsFocusAndCursor(t *testing.T) {
	counts := map[string]int{}
	nodeBuildHook = func(kind, path string) {
		counts[kind+":"+path]++
	}
	defer func() { nodeBuildHook = nil }()

	src := `<Card title="输入框联动">
  <State note="" other={1} />
  <Calc noteLen={len(note)} />
  <Input name="note" label="备注" placeholder="输入备注" />
  <Text>字数：{noteLen}</Text>
  <Stat label="联动计数" value={other} />
</Card>`
	st := NewBlockState()
	pal := theme.Compute(false, s.Hex("#339cff"), 0.6)
	pal.Reduced = true

	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16)).Children(func() {
			RenderLive(func() string { return src }, nil, st, RenderOptions{
				Key:           "input-20",
				PaneKey:       "pane-input",
				Interactive:   func() bool { return true },
				ReducedMotion: true,
			})
		})
	}, 600, 360)
	defer tt.Close()

	tt.Frame()
	lblRect, ok := tt.Find("备注")
	if !ok {
		t.Fatalf("input label not found, texts=%q", tt.Texts())
	}
	tt.Click("备注")
	tt.Frame()
	if !tt.Focused("备注") {
		// 若命中外层静态标签文本，则改点输入框本体区域。
		tt.Press(ui.Point{X: lblRect.X + 40, Y: lblRect.Y + lblRect.H + 18}, 0)
		tt.Release(ui.Point{X: lblRect.X + 40, Y: lblRect.Y + lblRect.H + 18})
		tt.Frame()
	}
	if !tt.Focused("备注") {
		t.Fatalf("input should have focus after clicking input area, texts=%q", tt.Texts())
	}
	prevCaret, ok := tt.TextCaret()
	if !ok {
		t.Fatalf("expected active text caret after focusing input")
	}
	firstCaretX := prevCaret.X
	clear(counts)

	chars := "abcdefghij1234567890"
	for i, r := range chars {
		tt.Type(string(r))
		// 每隔 5 个字修改无关状态，确认联动重算不丢焦点和光标。
		if (i+1)%5 == 0 {
			st.SetValue("other", float64(i+2))
		}
		tt.Frame()
		wantLen := fmt.Sprintf("字数：%d", i+1)
		if !tt.HasText(wantLen) {
			t.Fatalf("char %d: missing linked text %q, texts=%q", i+1, wantLen, tt.Texts())
		}
		if !tt.Focused("备注") {
			t.Fatalf("char %d: input lost focus", i+1)
		}
		caret, ok := tt.TextCaret()
		if !ok {
			t.Fatalf("char %d: text caret disappeared", i+1)
		}
		if caret.X < prevCaret.X-0.5 {
			t.Fatalf("char %d: caret moved backward: prev=%+v cur=%+v", i+1, prevCaret, caret)
		}
		prevCaret = caret
	}
	if prevCaret.X <= firstCaretX {
		t.Fatalf("caret did not advance after typing 20 chars: first=%v last=%v", firstCaretX, prevCaret.X)
	}
	if got := dsl.FormatAny(st.Value("note")); got != chars {
		t.Fatalf("final input value=%q, want %q", got, chars)
	}
	for k, n := range counts {
		if strings.HasPrefix(k, "input:") && n > 0 {
			t.Fatalf("input rebuilt %d times while typing (%s)", n, k)
		}
	}
}

func TestIUIButtonCanSendAndDoOrder(t *testing.T) {
	src := `<Card title="动作权限">
  <State count={1} />
  <Calc doubled={count*2} />
  <Button label="仅本地" do="count = count + 1" />
  <Button label="先改再发" do="count = count + 5" send="结果 count={count} doubled={doubled}" />
  <Button label="纯发送" send="纯发 {count}" />
</Card>`
	st := NewBlockState()
	interSig := ui.NewSignal(true)
	canSendSig := ui.NewSignal(false)
	var sentModels []string

	tt := ui.NewTester(func() {
		RenderLive(func() string { return src }, nil, st, RenderOptions{
			Key:           "btn-auth",
			PaneKey:       "pane-btn",
			Interactive:   interSig.Get,
			CanSend:       canSendSig.Get,
			ReducedMotion: true,
			OnSend: func(_, model string) bool {
				sentModels = append(sentModels, model)
				return true
			},
		})
	}, 600, 320)
	defer tt.Close()

	tt.Frame()
	// CanSend=false 时，纯 do 按钮可用，带 send 的按钮被禁用。
	tt.Click("仅本地")
	tt.Frame()
	if st.Value("count") != float64(2) {
		t.Fatalf("local do button should run when CanSend=false, count=%v", st.Value("count"))
	}
	tt.Click("先改再发")
	tt.Click("纯发送")
	tt.Frame()
	if len(sentModels) != 0 || st.Value("count") != float64(2) {
		t.Fatalf("send buttons must be disabled when CanSend=false: sent=%v count=%v", sentModels, st.Value("count"))
	}

	// 开启 CanSend 后，先执行 do 再执行 send。
	canSendSig.Set(true)
	tt.Frame()
	tt.Click("先改再发")
	tt.Frame()
	if st.Value("count") != float64(7) {
		t.Fatalf("expected count=7 after do, got %v", st.Value("count"))
	}
	if len(sentModels) != 1 || !strings.Contains(sentModels[0], "count=7") || !strings.Contains(sentModels[0], "doubled=14") {
		t.Fatalf("expected send payload to include updated count=7 and doubled=14, got %v", sentModels)
	}
}

func TestIUIFuzzAndLimits(t *testing.T) {
	checkOne := func(label, src string, open bool) {
		t.Helper()
		start := time.Now()
		blk, _, err := ParseLenient(src, open)
		if err == nil && blk != nil {
			_, _, _, _ = ResolveBlockLenient(blk, nil, open)
		}
		if d := time.Since(start); d > 250*time.Millisecond {
			t.Fatalf("%s (open=%v len=%d) took %v > 250ms", label, open, len(src), d)
		}
	}

	// 1. 三份样例逐字节截断。
	for name, sample := range map[string]string{
		"trend":    sampleTrendDSL,
		"compound": sampleCompoundDSL,
		"quiz":     sampleQuizDSL,
	} {
		for i := 0; i <= len(sample); i++ {
			checkOne(fmt.Sprintf("trunc-%s-%d", name, i), sample[:i], true)
			checkOne(fmt.Sprintf("trunc-close-%s-%d", name, i), sample[:i], false)
		}
	}

	// 2. 500 次固定种子乱序变异。
	rng := rand.New(rand.NewSource(2026))
	seeds := []string{sampleTrendDSL, sampleCompoundDSL, sampleQuizDSL}
	for i := 0; i < 500; i++ {
		base := []byte(seeds[i%len(seeds)])
		for j := 0; j < 1+rng.Intn(8) && len(base) > 0; j++ {
			a, b := rng.Intn(len(base)), rng.Intn(len(base))
			base[a], base[b] = base[b], base[a]
		}
		cut := rng.Intn(len(base) + 1)
		checkOne(fmt.Sprintf("shuffle-%d", i), string(base[:cut]), i%2 == 0)
	}

	// 3. 极限负载：256KB+1、10 万个 {、1 万层嵌套。
	checkOne("256kb+1", strings.Repeat("a", MaxSourceBytes+1), false)
	checkOne("100k-lbrace", strings.Repeat("{", 100000), false)
	checkOne("10k-stack-open", strings.Repeat("<Stack>", 10000), true)
	checkOne("10k-stack-closed", strings.Repeat("<Stack>", 10000)+strings.Repeat("</Stack>", 10000), false)
	checkOne("10k-json-nested", strings.Repeat("[", 10000)+strings.Repeat("]", 10000), false)
	// 回归：超大浮点端点在 int64 转换前被拦截，杜绝 makeslice cap 溢出。
	checkOne("range-huge-endpoint", `<State years={10} l={pow(100,years)} x={range(l,0)} />`, false)
	if _, err := dsl.EvalExpr("range(pow(100, 10), 0)", nil); err == nil || !strings.Contains(err.Error(), "limit_range") {
		t.Fatalf("expected limit_range for huge endpoint, got %v", err)
	}
}

func FuzzParseLenient(f *testing.F) {
	f.Add(sampleTrendDSL, true)
	f.Add(sampleCompoundDSL, false)
	f.Add(sampleQuizDSL, true)
	for _, seed := range extraFuzzSeeds() {
		f.Add(seed.src, seed.open)
	}
	f.Fuzz(func(t *testing.T, src string, open bool) {
		if len(src) > MaxSourceBytes+64 || !utf8.ValidString(src) {
			return
		}
		blk, _, err := ParseLenient(src, open)
		if err == nil && blk != nil {
			roots, defs, _, _ := ResolveBlockLenient(blk, nil, open)
			if pCost := retainedTreePropsCost(roots); pCost > maxRetainedPropsCost {
				t.Fatalf("retained props cost %d > %d", pCost, maxRetainedPropsCost)
			}
			if dCost := retainedMapCost(defs); dCost > maxRetainedDefsCost {
				t.Fatalf("retained defaults cost %d > %d", dCost, maxRetainedDefsCost)
			}
		}
	})
}

func buildBenchSample() string {
	var b strings.Builder
	b.WriteString(`<Card title="基准样例"><State base={10} /><Calc total={base*3} />`)
	for i := 0; i < 30; i++ {
		fmt.Fprintf(&b, `<Row><Stat label="指标%d" value={total+%d} /><Text>项 %d：{base+%d}</Text></Row>`, i, i, i, i)
	}
	b.WriteString(`<Chart kind="bar" x="d" y="v" data={map(range(1, 12), i, {d:"D"+i, v:i*base})} /></Card>`)
	return b.String()
}

func TestBenchmarkParseAndEvalMedian(t *testing.T) {
	src := buildBenchSample()
	if len(src) > 6*1024 {
		t.Fatalf("bench sample exceeds 6KB: %d bytes", len(src))
	}
	blk, _, err := ParseLenient(src, false)
	if err != nil {
		t.Fatalf("bench sample parse failed: %v", err)
	}
	roots, _, _, err := ResolveBlockLenient(blk, nil, false)
	if err != nil {
		t.Fatalf("bench sample eval failed: %v", err)
	}
	nodeCount := countResolvedNodes(roots)
	if nodeCount > 200 {
		t.Fatalf("bench sample exceeds 200 nodes: %d", nodeCount)
	}
	if raceDetectorEnabled {
		// -race 插桩会放大 5–10 倍墙钟耗时，保留上方样本解析与求值校验，跳过纯中位数延迟门槛。
		t.Skip("race 模式跳过 parse+eval 中位数 1ms 墙钟门槛")
	}
	// 预热
	for i := 0; i < 10; i++ {
		b, _, _ := ParseLenient(src, false)
		_, _, _, _ = ResolveBlockLenient(b, nil, false)
	}
	const runs = 200
	durs := make([]time.Duration, runs)
	for i := 0; i < runs; i++ {
		start := time.Now()
		b, _, err := ParseLenient(src, false)
		if err != nil {
			t.Fatalf("run %d parse failed: %v", i, err)
		}
		if _, _, _, err := ResolveBlockLenient(b, nil, false); err != nil {
			t.Fatalf("run %d eval failed: %v", i, err)
		}
		durs[i] = time.Since(start)
	}
	slices.Sort(durs)
	p50 := durs[runs/2]
	p95 := durs[runs*95/100]
	t.Logf("bench sample: %d bytes, %d nodes, p50=%v, p95=%v", len(src), nodeCount, p50, p95)
	if p50 > time.Millisecond {
		t.Fatalf("parse+eval median %v exceeds 1ms limit (bytes=%d nodes=%d)", p50, len(src), nodeCount)
	}
}

func countResolvedNodes(list []*ResolvedNode) int {
	n := 0
	for _, rn := range list {
		if rn == nil {
			continue
		}
		n += 1 + countResolvedNodes(rn.Children)
	}
	return n
}

func BenchmarkParseAndEval(b *testing.B) {
	src := buildBenchSample()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		blk, _, err := ParseLenient(src, false)
		if err != nil {
			b.Fatal(err)
		}
		if _, _, _, err := ResolveBlockLenient(blk, nil, false); err != nil {
			b.Fatal(err)
		}
	}
}
