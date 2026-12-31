// iui_samples_test.go 验收八份 intelligent 样例（零诊断、逐帧、模糊、趋势选点、复利 60 帧、测验零发送、时区折回、320 窄宽与 48 张截图）。
package nativeui

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"

	"plume/internal/ui/engines/nativeui/dsl"
	"plume/internal/ui/tokens/theme"
)

var intelligentSampleNames = []string{
	"compare", "checklist", "recipe", "timezone",
	"trend", "flow", "simulator", "quiz",
}

func loadIntelligentSample(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "intelligent", name+".ui"))
	if err != nil {
		t.Fatalf("read sample %s failed: %v", name, err)
	}
	return string(b)
}

func testPalette(dark bool) theme.Palette {
	accent := s.RGB(51, 156, 255)
	if !dark {
		accent = s.RGB(0, 122, 255)
	}
	p := theme.Compute(dark, accent, 0.6)
	p.Reduced = true
	return p
}

func TestIUISamplesZeroDiagsFrameAndFuzz(t *testing.T) {
	cases := map[string]frameSampleCase{
		"compare": {
			anchors:  []string{"三款旗舰手机对比", "关注维度", "iPhone 16 Pro", "起售价"},
			mutateAt: 55, mutateKey: "focus", mutateVal: "续航", checkVal: "续航",
		},
		"checklist": {
			anchors:  []string{"产品上线前检查清单", "完成进度", "技术与稳定性", "体验与发布准备", "重置清单"},
			mutateAt: 55, mutateKey: "done", mutateVal: []any{"tests", "rollback"}, checkVal: "tests, rollback",
		},
		"recipe": {
			anchors:  []string{"家常红烧肉（可调人数）", "用餐人数", "五花肉", "焯水去腥"},
			mutateAt: 55, mutateKey: "servings", mutateVal: float64(6), checkVal: "6",
		},
		"timezone": {
			anchors:  []string{"跨时区会议时间对比", "北京工作时段（09:00–18:00）", "模拟北京开会时间"},
			mutateAt: 55, mutateKey: "meetingHour", mutateVal: float64(22), checkVal: "22",
		},
		"trend": {
			anchors: []string{"最近七天报名人数趋势", "七天累计报名"},
		},
		"flow": {
			anchors:  []string{"版本发布标准流程", "冻结代码与分支校验", "参考时间线", "发布前评审"},
			mutateAt: 55, mutateKey: "step", mutateVal: float64(3), checkVal: "3",
		},
		"simulator": {
			anchors:  []string{"复利增长模拟器", "期末总额", "累计收益", "初始本金", "年化利率", "投资年限"},
			mutateAt: 55, mutateKey: "years", mutateVal: float64(15), checkVal: "15",
		},
		"quiz": {
			anchors:  []string{"地理知识小测验", "1. 澳大利亚的首都是？", "交卷计分", "重置测验"},
			mutateAt: 55, mutateKey: "q1", mutateVal: "堪培拉", checkVal: "堪培拉",
		},
	}
	rng := rand.New(rand.NewSource(202612))
	for _, name := range intelligentSampleNames {
		t.Run(name, func(t *testing.T) {
			src := loadIntelligentSample(t, name)
			blk, pDiags, err := ParseLenient(src, false)
			if err != nil {
				t.Fatalf("sample %s parse failed: %v", name, err)
			}
			if len(pDiags) != 0 {
				t.Fatalf("sample %s has %d parse diags: %+v", name, len(pDiags), pDiags)
			}
			_, _, eDiags, err := ResolveBlockLenientSelected(blk, nil, nil, false)
			if err != nil {
				t.Fatalf("sample %s eval failed: %v", name, err)
			}
			if len(eDiags) != 0 {
				t.Fatalf("sample %s has %d eval diags: %+v", name, len(eDiags), eDiags)
			}
			fc := cases[name]
			fc.name = "sample-" + name
			fc.src = src
			runFrameByFrameCase(t, fc)
			checkFuzz := func(label, s string, open bool) {
				start := time.Now()
				b, _, perr := ParseLenient(s, open)
				if perr == nil && b != nil {
					_, _, _, _ = ResolveBlockLenientSelected(b, nil, nil, open)
				}
				if d := time.Since(start); d > 250*time.Millisecond {
					t.Fatalf("%s (%s) took %v > 250ms", name, label, d)
				}
			}
			for i := 0; i <= len(src); i++ {
				checkFuzz(fmt.Sprintf("trunc-%d-open", i), src[:i], true)
				checkFuzz(fmt.Sprintf("trunc-%d-close", i), src[:i], false)
			}
			for i := 0; i < 80; i++ {
				buf := []byte(src)
				for j := 0; j < 1+rng.Intn(6) && len(buf) > 0; j++ {
					a, b := rng.Intn(len(buf)), rng.Intn(len(buf))
					buf[a], buf[b] = buf[b], buf[a]
				}
				cut := rng.Intn(len(buf) + 1)
				checkFuzz(fmt.Sprintf("shuffle-%d", i), string(buf[:cut]), i%2 == 0)
			}
		})
	}
}

func TestIUITrendSampleSelectionAndReopen(t *testing.T) {
	src := loadIntelligentSample(t, "trend")
	st := NewBlockState()
	pal := testPalette(false)
	render := func(state *BlockState) *ui.Tester {
		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(pal))
			ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Background(pal.Shell)).Children(func() {
				RenderLive(func() string { return src }, nil, state, RenderOptions{
					Key:           "trend-qa",
					PaneKey:       "pane-trend-qa",
					Interactive:   func() bool { return true },
					ReducedMotion: true,
				})
			})
		}, 760, 620)
		tt.Frame()
		return tt
	}

	tt := render(st)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{"657", "93.9", "148", "12/20 148", "已选节点：12/20（148 人，第 7 天）"} {
		if !strings.Contains(texts, want) {
			tt.Close()
			t.Fatalf("trend default missing %q, texts=%q", want, tt.Texts())
		}
	}

	// 按真实 X 轴标签位置定位第 3 个点（索引 2，12/16）并点击绘图区。
	rFirst, ok1 := tt.Find("12/14")
	rLast, ok2 := tt.Find("12/20")
	if !ok1 || !ok2 {
		tt.Close()
		t.Fatalf("trend axis labels not found: ok1=%v ok2=%v texts=%q", ok1, ok2, tt.Texts())
	}
	cx0 := rFirst.X + rFirst.W/2
	cx6 := rLast.X + rLast.W/2
	plotY := rFirst.Y - 60
	pt3X := cx0 + (cx6-cx0)*(2.0/6.0)
	tt.ClickAt(ui.Point{X: pt3X, Y: plotY})
	tt.Frame()

	if !tt.HasText("12/16 68") || !tt.HasText("已选节点：12/16（68 人，第 3 天）") {
		tt.Close()
		t.Fatalf("clicking 3rd point failed to sync readout/ref: texts=%q", tt.Texts())
	}

	// 键盘 Home / Right / End 导航验证。
	tt.Key(0, ui.KeyHome)
	tt.Frame()
	if !tt.HasText("12/14 42") {
		tt.Close()
		t.Fatalf("KeyHome should select first point, texts=%q", tt.Texts())
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if !tt.HasText("12/15 61") {
		tt.Close()
		t.Fatalf("KeyRight should select 2nd point, texts=%q", tt.Texts())
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if !tt.HasText("12/16 68") {
		tt.Close()
		t.Fatalf("KeyRight again should select 3rd point, texts=%q", tt.Texts())
	}
	tt.Close()

	// 序列化重开仍选中第 3 个点。
	raw := st.MarshalState()
	reopened := NewBlockState()
	if err := reopened.Restore(raw); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	tt2 := render(reopened)
	defer tt2.Close()
	if !tt2.HasText("12/16 68") || !tt2.HasText("已选节点：12/16（68 人，第 3 天）") {
		t.Fatalf("reopened trend did not preserve 3rd point: texts=%q", tt2.Texts())
	}
}

func TestIUISimulatorSlider60Frames(t *testing.T) {
	src := loadIntelligentSample(t, "simulator")
	counts := map[string]int{}
	nodeBuildHook = func(kind, path string) { counts[kind+":"+path]++ }
	defer func() { nodeBuildHook = nil }()

	st := NewBlockState()
	pal := testPalette(false)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
			RenderLive(func() string { return src }, nil, st, RenderOptions{
				Key:           "sim-60",
				PaneKey:       "pane-sim-60",
				Interactive:   func() bool { return true },
				ReducedMotion: true,
			})
		})
	}, 760, 960)
	defer tt.Close()

	tt.Frame()
	lblRect, ok := tt.Find("初始本金")
	if !ok {
		t.Fatalf("principal slider not found: %q", tt.Texts())
	}
	clear(counts)

	// 拖初始本金滑杆 60 帧，验证曲线/数字同帧变化，滑杆和说明文字重建 0 次。
	trackY := lblRect.Y + lblRect.H + 16
	startX := lblRect.X + 20
	endX := lblRect.X + 420
	curTotal := func() float64 {
		p := dsl.ToFloat(st.Value("principal"))
		r := dsl.ToFloat(st.Value("rate"))
		y := dsl.ToFloat(st.Value("years"))
		return math.Round(p * math.Pow(1+r/100, y))
	}
	scaleChanges := 0
	prevHi := chart.NewLinear(0, curTotal()).Nice(4).Hi
	recordScale := func() float64 {
		tot := curTotal()
		hi := chart.NewLinear(0, tot).Nice(4).Hi
		if hi != prevHi {
			scaleChanges++
			prevHi = hi
		}
		return tot
	}

	tt.Press(ui.Point{X: startX + 30, Y: trackY}, 0)
	tt.Frame()
	recordScale()

	distinct := map[string]bool{}
	for i := 0; i < 60; i++ {
		ratio := float32(i%30) / 29.0
		if (i/30)%2 == 1 {
			ratio = 1 - ratio
		}
		tt.MoveTo(ui.Point{X: startX + (endX-startX)*ratio, Y: trackY})
		tt.Frame()

		tot := recordScale()
		want := formatNum(tot, 0)
		distinct[want] = true
		if !tt.HasText(want) {
			t.Fatalf("frame %d: total %s not updated in same frame, texts=%q", i, want, tt.Texts())
		}
	}
	tt.Release(ui.Point{X: startX + 60, Y: trackY})
	tt.Frame()
	recordScale()

	if len(distinct) < 5 {
		t.Fatalf("expected >=5 distinct totals during drag, got %v", distinct)
	}
	for k, n := range counts {
		if strings.HasPrefix(k, "slider:") && n > 0 {
			t.Fatalf("slider rebuilt %d times during 60-frame drag (%s)", n, k)
		}
		if strings.HasPrefix(k, "text:") && n > 0 {
			t.Fatalf("unrelated text rebuilt %d times during 60-frame drag (%s)", n, k)
		}
		if strings.HasPrefix(k, "chart-plot:") && n > scaleChanges {
			t.Fatalf("chart-plot rebuilt %d times, exceeds scaleChanges=%d (%s)", n, scaleChanges, k)
		}
	}
	// 验证 years < 10 时横轴标签不重复且滑杆格式统一（千分位 + 单位间距）。
	st.SetValue("principal", float64(10000))
	st.SetValue("rate", float64(6))
	st.SetValue("years", float64(5))
	tt.Frame()
	if !tt.HasText("10,000 元") || !tt.HasText("6.0%") || !tt.HasText("5 年") {
		t.Fatalf("simulator formatted slider values missing: texts=%q", tt.Texts())
	}
	seenY := map[string]bool{}
	for _, txt := range tt.Texts() {
		if strings.HasPrefix(txt, "第") && strings.HasSuffix(txt, "年") {
			if seenY[txt] {
				t.Fatalf("duplicate x-axis year label %q when years=5: texts=%q", txt, tt.Texts())
			}
			seenY[txt] = true
		}
	}
}

func formatNum(v float64, prec int) string {
	s := fmt.Sprintf("%.*f", prec, v)
	parts := strings.SplitN(s, ".", 2)
	intPart := parts[0]
	neg := strings.HasPrefix(intPart, "-")
	if neg {
		intPart = intPart[1:]
	}
	var out strings.Builder
	for i, ch := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			out.WriteByte(',')
		}
		out.WriteRune(ch)
	}
	res := out.String()
	if neg {
		res = "-" + res
	}
	if len(parts) == 2 {
		return res + "." + parts[1]
	}
	return res
}

func TestIUIQuizZeroSendAndScoring(t *testing.T) {
	src := loadIntelligentSample(t, "quiz")
	st := NewBlockState()
	pal := testPalette(false)
	sendCount := 0
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
			RenderLive(func() string { return src }, nil, st, RenderOptions{
				Key:           "quiz-qa",
				PaneKey:       "pane-quiz-qa",
				Interactive:   func() bool { return true },
				CanSend:       func() bool { return true },
				ReducedMotion: true,
				OnSend: func(display, model string) bool {
					sendCount++
					t.Fatalf("quiz must not call OnSend, got %q", display)
					return false
				},
			})
		})
	}, 760, 1080)
	defer tt.Close()

	tt.Frame()
	for _, ans := range []string{"堪培拉", "尼罗河", "马里亚纳海沟", "秘鲁", "冰岛"} {
		if err := tt.Click(ans); err != nil {
			t.Fatalf("click answer %s failed: %v", ans, err)
		}
		tt.Frame()
	}
	if err := tt.Click("交卷计分"); err != nil {
		t.Fatalf("click submit failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("本次得分：100 分") {
		t.Fatalf("expected 100 score after submit, texts=%q", tt.Texts())
	}
	if err := tt.Click("重置测验"); err != nil {
		t.Fatalf("click reset failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("作答进度（0/5）") || tt.HasText("本次得分：100 分") {
		t.Fatalf("quiz reset did not restore initial state, texts=%q", tt.Texts())
	}
	if sendCount != 0 {
		t.Fatalf("expected 0 OnSend calls, got %d", sendCount)
	}
}

func styleToColor(c s.Color) color.Color {
	return color.RGBA{R: c.R, G: c.G, B: c.B, A: c.A}
}

func colorDiff(a, b color.Color) int {
	ra, ga, ba, _ := a.RGBA()
	rb, gb, bb, _ := b.RGBA()
	d := func(x, y uint32) int {
		v := int(x>>8) - int(y>>8)
		if v < 0 {
			return -v
		}
		return v
	}
	return d(ra, rb) + d(ga, gb) + d(ba, bb)
}

func TestIUITimezoneWrapSegmentsAndOverlap(t *testing.T) {
	src := loadIntelligentSample(t, "timezone")
	st := NewBlockState()
	pal := testPalette(false)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Background(pal.Shell)).Children(func() {
			RenderLive(func() string { return src }, nil, st, RenderOptions{
				Key:           "tz-qa",
				PaneKey:       "pane-tz-qa",
				Interactive:   func() bool { return true },
				ReducedMotion: true,
			})
		})
	}, 760, 880)
	defer tt.Close()
	tt.Frame()
	img := tt.Image()
	trackColor := styleToColor(pal.Line)

	sampleTrack := func(label string, xFrac float32) color.Color {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("track label %q not found", label)
		}
		// 内容不再套卡片外壳，轨道与正文同宽，只扣掉测试容器自己的左右内边距。
		trackX0 := float32(16)
		trackW := float32(760 - 32)
		px := int(trackX0 + trackW*xFrac)
		py := int(r.Y + r.H + 8)
		return img.RGBAAt(px, py)
	}
	// 伦敦 17..25/24 -> 两段 [0, 1/24] 与 [17/24, 1]
	lLabel := "伦敦工作时段（北京 17:00–次日 01:00）"
	if d := colorDiff(sampleTrack(lLabel, 0.02), trackColor); d < 30 {
		t.Fatalf("london wrapped left segment not highlighted (diff=%d)", d)
	}
	if d := colorDiff(sampleTrack(lLabel, 0.35), trackColor); d > 20 {
		t.Fatalf("london middle gap should match track (diff=%d)", d)
	}
	if d := colorDiff(sampleTrack(lLabel, 0.85), trackColor); d < 30 {
		t.Fatalf("london right segment not highlighted (diff=%d)", d)
	}

	// 纽约 22..30/24 -> 两段 [0, 6/24] 与 [22/24, 1]
	nLabel := "纽约工作时段（北京 22:00–次日 06:00）"
	if d := colorDiff(sampleTrack(nLabel, 0.12), trackColor); d < 30 {
		t.Fatalf("new york wrapped left segment not highlighted (diff=%d)", d)
	}
	if d := colorDiff(sampleTrack(nLabel, 0.50), trackColor); d > 20 {
		t.Fatalf("new york middle gap should match track (diff=%d)", d)
	}
	if d := colorDiff(sampleTrack(nLabel, 0.96), trackColor); d < 30 {
		t.Fatalf("new york right segment not highlighted (diff=%d)", d)
	}

	// 伦敦与纽约重叠窗口 22:00–次日 01:00（跨零点折回 [22/24, 1] 与 [0, 1/24]）。
	oLabel := "伦敦与纽约重叠（北京 22:00–次日 01:00）"
	for _, frac := range []float32{22.5 / 24.0, 23.5 / 24.0, 0.5 / 24.0} {
		if d := colorDiff(sampleTrack(oLabel, frac), trackColor); d < 30 {
			t.Fatalf("overlap segment at %.3f not highlighted (diff=%d)", frac, d)
		}
	}
	for _, frac := range []float32{0.10, 0.80} {
		if d := colorDiff(sampleTrack(oLabel, frac), trackColor); d > 20 {
			t.Fatalf("overlap outside %.2f should match track (diff=%d)", frac, d)
		}
	}
}

func TestIUINarrow320ThirtyPointsAndRectBounds(t *testing.T) {
	// 1. 320 宽下 30 个点逐点可点击选中。
	var pts strings.Builder
	pts.WriteByte('[')
	labels := make([]string, 30)
	for i := 0; i < 30; i++ {
		if i > 0 {
			pts.WriteByte(',')
		}
		labels[i] = fmt.Sprintf("D%d", i+1)
		fmt.Fprintf(&pts, `{d:"D%d",v:%d}`, i+1, 10+i)
	}
	pts.WriteByte(']')
	src := fmt.Sprintf(`<Card title="三十点窄屏"><Chart name="p30" kind="line" x="d" y="v" height="180" data=%s /><Text>点:{p30.index}</Text></Card>`, "{"+pts.String()+"}")
	st := NewBlockState()
	pal := testPalette(false)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(s.Fill), s.Padding(8)).Children(func() {
			RenderLive(func() string { return src }, nil, st, RenderOptions{
				Key:           "n30",
				PaneKey:       "pane-n30",
				Interactive:   func() bool { return true },
				ReducedMotion: true,
			})
		})
	}, 320, 420)
	tt.Frame()

	// 绘图区左侧存在 Y 轴刻度标签，30 点按 step=5 抽稀显示 D1、D6...D26。
	// 用 D1 与 D26 的真实绘制中心反推绘图区起止 X，避免依赖私有布局细节。
	tick0, ok0 := tt.Find("D1")
	tick25, ok25 := tt.Find("D26")
	if !ok0 || !ok25 {
		tt.Close()
		t.Fatalf("D1/D26 axis labels not found: ok0=%v ok25=%v texts=%q", ok0, ok25, tt.Texts())
	}
	xScale := chart.NewBand(labels...).Padding(0.25, 0.1)
	cx0 := tick0.X + tick0.W/2
	cx25 := tick25.X + tick25.W/2
	areaW := (cx25 - cx0) / (xScale.At(25) - xScale.At(0))
	areaX0 := cx0 - xScale.At(0)*areaW
	if areaW < 100 {
		tt.Close()
		t.Fatalf("plot area too narrow at 320px: areaX0=%.1f areaW=%.1f tick0=%+v tick25=%+v", areaX0, areaW, tick0, tick25)
	}
	plotY := tick0.Y - 60
	for i := 0; i < 30; i++ {
		clickX := areaX0 + xScale.At(i)*areaW
		tt.ClickAt(ui.Point{X: clickX, Y: plotY})
		tt.Frame()
		gotIdx, okSel := st.SelectedPoint("p30")
		if !okSel || gotIdx != i {
			tt.Close()
			t.Fatalf("320px click point %d (x=%.1f, area=[%.1f..%.1f]): got idx=%d (ok=%v)",
				i, clickX, areaX0, areaX0+areaW, gotIdx, okSel)
		}
	}
	tt.Close()

	// 2. 全部 8 份样例在 320px 下文本不超出卡片内边界（[8, 312]）且两两不重叠。
	for _, name := range intelligentSampleNames {
		sample := loadIntelligentSample(t, name)
		st2 := NewBlockState()
		tt2 := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(pal))
			ui.Column().Style(s.Width(s.Fill), s.Padding(8)).Children(func() {
				RenderLive(func() string { return sample }, nil, st2, RenderOptions{
					Key:           "bound-" + name,
					PaneKey:       "pane-bound-" + name,
					Interactive:   func() bool { return true },
					ReducedMotion: true,
				})
			})
		}, 320, 1280)
		tt2.Frame()
		type textBox struct {
			txt string
			r   ui.Rect
		}
		var boxes []textBox
		seen := map[string]bool{}
		for _, txt := range tt2.Texts() {
			if strings.TrimSpace(txt) == "" || seen[txt] {
				continue
			}
			seen[txt] = true
			r, found := tt2.Find(txt)
			if !found {
				continue
			}
			if r.X < 7 || r.X+r.W > 313 {
				tt2.Close()
				t.Fatalf("sample %s text %q overflows 320px card bounds [8..312]: rect=%+v", name, txt, r)
			}
			boxes = append(boxes, textBox{txt: txt, r: r})
		}
		for i := 0; i < len(boxes); i++ {
			a := boxes[i]
			for j := i + 1; j < len(boxes); j++ {
				b := boxes[j]
				// 跳过包含关系子串匹配造成的同节点误判。
				if strings.Contains(a.txt, b.txt) || strings.Contains(b.txt, a.txt) {
					continue
				}
				ovX := min(a.r.X+a.r.W, b.r.X+b.r.W) - max(a.r.X, b.r.X)
				ovY := min(a.r.Y+a.r.H, b.r.Y+b.r.H) - max(a.r.Y, b.r.Y)
				if ovX > 1.5 && ovY > 1.5 {
					tt2.Close()
					t.Fatalf("sample %s texts overlap at 320px: %q (%+v) vs %q (%+v)", name, a.txt, a.r, b.txt, b.r)
				}
			}
		}
		tt2.Close()
	}
}

func savePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s failed: %v", path, err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create %s failed: %v", path, err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode %s failed: %v", path, err)
	}
}

func TestIUIDump48Screenshots(t *testing.T) {
	outDir := os.Getenv("PLUME_DUMP_QA_DIR")
	if outDir == "" {
		t.Skip("PLUME_DUMP_QA_DIR not set")
	}
	widths := []struct {
		w int
		h int
	}{
		{1200, 960},
		{760, 1020},
		{320, 1320},
	}
	themes := []struct {
		name string
		dark bool
	}{
		{"light", false},
		{"dark", true},
	}
	count := 0
	for _, name := range intelligentSampleNames {
		src := loadIntelligentSample(t, name)
		for _, sz := range widths {
			for _, th := range themes {
				pal := testPalette(th.dark)
				st := NewBlockState()
				// 流程和测验保持代表性画面；其余默认状态即可展示完整交互结构。
				pad := float32(16)
				if sz.w <= 360 {
					pad = 8
				}
				tt := ui.NewTester(func() {
					theme.Bind(theme.StaticReader(pal))
					ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(pad), s.Background(pal.Shell)).Children(func() {
						RenderLive(func() string { return src }, nil, st, RenderOptions{
							Key:           fmt.Sprintf("shot-%s-%d-%s", name, sz.w, th.name),
							PaneKey:       fmt.Sprintf("pane-shot-%s-%d-%s", name, sz.w, th.name),
							Interactive:   func() bool { return true },
							ReducedMotion: true,
						})
					})
				}, float32(sz.w), float32(sz.h))
				tt.Frame()
				file := filepath.Join(outDir, fmt.Sprintf("%s_%d_%s.png", name, sz.w, th.name))
				savePNG(t, file, tt.Image())
				tt.Close()
				count++
			}
		}
	}
	// 额外导出 3 张交互状态截图：清单勾选一半（浅、深）与交卷后的测验（浅）。
	for _, th := range themes {
		pal := testPalette(th.dark)
		st := NewBlockState()
		src := loadIntelligentSample(t, "checklist")
		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(pal))
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Background(pal.Shell)).Children(func() {
				RenderLive(func() string { return src }, nil, st, RenderOptions{
					Key: "shot-cl-half-" + th.name, PaneKey: "pane-cl-half-" + th.name,
					Interactive: func() bool { return true }, ReducedMotion: true,
				})
			})
		}, 760, 1020)
		tt.Frame()
		st.SetValue("done", []any{"tests", "rollback", "monitor"})
		tt.Frame()
		savePNG(t, filepath.Join(outDir, fmt.Sprintf("checklist_half_760_%s.png", th.name)), tt.Image())
		tt.Close()
		count++
	}
	{
		pal := testPalette(false)
		st := NewBlockState()
		src := loadIntelligentSample(t, "quiz")
		tt := ui.NewTester(func() {
			theme.Bind(theme.StaticReader(pal))
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(16), s.Background(pal.Shell)).Children(func() {
				RenderLive(func() string { return src }, nil, st, RenderOptions{
					Key: "shot-quiz-sub", PaneKey: "pane-quiz-sub",
					Interactive: func() bool { return true }, ReducedMotion: true,
				})
			})
		}, 760, 1080)
		tt.Frame()
		for _, ans := range []string{"堪培拉", "尼罗河", "马里亚纳海沟", "秘鲁", "冰岛"} {
			_ = tt.Click(ans)
			tt.Frame()
		}
		_ = tt.Click("交卷计分")
		tt.Frame()
		savePNG(t, filepath.Join(outDir, "quiz_submitted_760_light.png"), tt.Image())
		tt.Close()
		count++
	}
	t.Logf("dumped %d screenshots to %s", count, outDir)
}
