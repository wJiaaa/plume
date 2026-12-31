// drag_follow_test.go 验证拖动时画面跟手：读数每一帧都等于当前值，图中的名称不来回跳，松手后没有残留的过渡。
package nativeui

import (
	"math"
	"strconv"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/engines/nativeui/dsl"
	"plume/internal/ui/engines/nativeui/figure"
	"plume/internal/ui/tokens/theme"
)

const unitCircle = `<State a={45}/>
<Calc x={cos(rad(a))} y={sin(rad(a))}/>
<Figure label="单位圆" x={[-1.9,1.9]} y={[-1.5,1.5]} axes={true} grid={true}>
  <Circle at={[0,0]} r={1} color="blue"/>
  <Line from={[0,0]} to={[x,y]} color="ink" label="半径 r = 1"/>
  <Line from={[0,0]} to={[x,0]} color="orange" label="cos θ = x 坐标"/>
  <Line from={[x,0]} to={[x,y]} color="green" label="sin θ = y 坐标"/>
  <Point at={[x,y]} color="purple" label="P(cos θ, sin θ)"/>
</Figure>
<Slider name="a" label="角度" min={0} max={360} step={1} unit="°"/>
<Stat label="余弦" value={round(x,2)} delta={a}/>
<Stat label="正弦" value={round(y,2)}/>`

func mountDragSource(t *testing.T, src string) (*ui.Tester, *BlockState) {
	t.Helper()
	pal, st := theme.Compute(false, s.Hex("#339cff"), 0.6), NewBlockState()
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(pal))
		ui.Column().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
			RenderLive(func() string { return src }, func() bool { return false }, st, RenderOptions{
				Key: "drag", PaneKey: "drag", Interactive: func() bool { return true },
			})
		})
	}, 720, 640)
	t.Cleanup(tt.Close)
	for range 60 {
		tt.Frame()
	}
	return tt, st
}

func TestReadoutsMatchSliderOnEveryDragFrame(t *testing.T) {
	tt, st := mountDragSource(t, unitCircle)
	info, ok := tt.AccessByRole(ui.RoleSlider, "角度")
	if !ok {
		t.Fatalf("没有找到滑块：%q", tt.Texts())
	}
	r := info.Bounds
	at := func(k float32) ui.Point { return ui.Point{X: r.X + 8 + (r.W-16)*k, Y: r.Y + r.H/2} }
	tt.MoveTo(at(0.125))
	tt.Press(at(0.125), 0)
	sine, _ := tt.Find("正弦")
	for f := range 60 {
		tt.MoveTo(at(0.125 + 0.5*float32(f)/60))
		tt.Frame()
		deg, _ := st.Value("a").(float64)
		for _, want := range []float64{math.Cos(deg * math.Pi / 180), math.Sin(deg * math.Pi / 180)} {
			text := strings.Replace(strconv.FormatFloat(math.Round(want*100)/100+0, 'f', 2, 64), "-", "−", 1)
			if !tt.HasText(text) {
				t.Fatalf("第 %d 帧角度 %v°，读数应为 %s，画面上是 %q", f, deg, text, tt.Texts())
			}
		}
		if now, _ := tt.Find("正弦"); now != sine {
			t.Fatalf("第 %d 帧旁边的数字卡移位了：%v → %v", f, sine, now)
		}
	}
	tt.Release(at(0.625))
	held := tt.Image()
	tt.Frame()
	if st.Held() {
		t.Fatal("松开后不应仍算按住")
	}
	for range 40 {
		tt.Frame()
	}
	for _, txt := range tt.Texts() {
		if strings.HasPrefix(txt, "+") {
			t.Fatalf("delta 只写了滑块的值，不是变化量，不应显示：%q", txt)
		}
	}
	if held.Bounds() != tt.Image().Bounds() {
		t.Fatal("松开后画面尺寸不应变化")
	}
}

func TestStatKeepsRealDelta(t *testing.T) {
	tt, _ := mountDragSource(t, `<State a={3}/>
<Calc diff={a-1}/>
<Stat label="计算出来的变化" value={a} delta={diff}/>
<Stat label="直接写出的变化" value={9} delta={5}/>
<Slider name="a" label="数量" min={0} max={9}/>`)
	for _, want := range []string{"2", "5"} {
		found := false
		for _, txt := range tt.Texts() {
			found = found || strings.TrimLeft(txt, "+") == want && txt != want
		}
		if !found {
			t.Fatalf("真正的变化量 +%s 应保留：%q", want, tt.Texts())
		}
	}
}

func TestStatDirectionWordBecomesIcon(t *testing.T) {
	for word, want := range map[string]int{"up": 1, "Down": -1} {
		nodes, _, _, err := ResolveLenient(`<Stat label="较一季度" value="+64.3" unit="%" delta="`+word+`"/>`, nil, false)
		if err != nil || len(nodes) != 1 {
			t.Fatal(err, nodes)
		}
		if got := statTextOf(nodes[0].Props); got.note != "" || got.trend != want {
			t.Errorf("%s 应当只显示涨跌图标：%+v", word, got)
		}
	}
}

func TestComputedDecimalsStayShort(t *testing.T) {
	for v, want := range map[float64]string{
		0.1 + 0.2: "0.3", 333 * 1.2: "399.6", 1425265.7345122078: "1,425,266", 981.402708: "981.402708", 100.0 / 3: "33.33",
		2000.0 / 3: "666.7", 0.0123456789: "0.0123", 3.14159: "3.14159", 1234.5: "1,234.5", -2.0 / 3: "-0.667", 42: "42",
	} {
		if got := dsl.FormatGroupedNumber(v, 0, false); got != want {
			t.Errorf("%v 应写成 %s，得到 %s", v, want, got)
		}
	}
}

func TestReadoutKeepsDecimalPlaces(t *testing.T) {
	var places figure.Decimals
	for _, step := range [][2]string{{"36 m", "36 m"}, {"35.9 m", "35.9 m"}, {"36 m", "36.0 m"}, {"1,204.25 元", "1,204.25 元"}, {"-3", "-3.00"}, {"约 5", "约 5"}} {
		if got := places.Hold(step[0]); got != step[1] {
			t.Errorf("%s 应写成 %s，得到 %s", step[0], step[1], got)
		}
	}
}
