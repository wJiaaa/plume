package nativeui

import (
	"strings"
	"testing"

	"plume/internal/ui/engines/nativeui/dsl"
)

const bareIfSource = `<Slider name="a" label="开口" min={-3} max={3} step={1} value={2}/>
<Text>If when={a > 0} tone="accent">a &gt; 0，开口向上</Text>
<Text>If when={a < 0} tone="danger">a &lt; 0，开口向下</Text>
<Text>If when={a == 0} tone="muted">a = 0，退化成直线</Text>
<Stat label="系数" value={a}/>`

func shownText(t *testing.T, src string) string {
	t.Helper()
	tt, _ := mountDragSource(t, src)
	return strings.Join(tt.Texts(), "\n")
}

func TestTagMissingAngleBracketStillWorks(t *testing.T) {
	got := shownText(t, bareIfSource)
	if !strings.Contains(got, "开口向上") {
		t.Errorf("成立的那条应当显示：%q", got)
	}
	for _, leak := range []string{"If", "when=", "tone=", "开口向下", "退化成直线"} {
		if strings.Contains(got, leak) {
			t.Errorf("不该出现 %q：%q", leak, got)
		}
	}
	if !strings.Contains(got, "系数") {
		t.Errorf("后面的内容不能丢：%q", got)
	}
}

func TestPlainSentenceStartingWithTagNameKept(t *testing.T) {
	for _, line := range []string{"If you double x, y grows four times.", "Text size = 14 looks fine", "Row 3 > Row 2"} {
		if got := shownText(t, "<Text>"+line+"</Text>"); !strings.Contains(got, line) {
			t.Errorf("普通句子被改动了：想要 %q，得到 %q", line, got)
		}
	}
}

func TestHalfWrittenBareTagNeverFlashes(t *testing.T) {
	runes := []rune(bareIfSource)
	for n := 1; n <= len(runes); n++ {
		nodes, _, _, err := ResolveLenient(string(runes[:n]), nil, true)
		if err != nil {
			t.Fatalf("写到第 %d 个字时出错：%v", n, err)
		}
		walkResolved(nodes, func(node *ResolvedNode) {
			for _, leak := range []string{"If", "when", "tone=", "{a"} {
				if strings.Contains(node.Text, leak) {
					t.Fatalf("写到第 %d 个字时露出了 %q：%q", n, leak, node.Text)
				}
			}
		})
	}
}

func TestCoordinateWithBrokenBracesKeepsRest(t *testing.T) {
	const src = `<State L={1.2}/>
<Figure label="单摆" x={[-2,2]} y={[1,5]}>
  <Line from={0,4} to={0,{4-L}} color="gray"/>
  <Line from={0,4} to={L*sin(0.5),{4-L*cos(0.5)} color="blue"/>
  <Point at={L*sin(0.5),{4-L*cos(0.5)} color="orange"/>
</Figure>
<Slider name="k" label="阻力" min={0} max={2}/>
<Stat label="周期" value={round(2*3.14*sqrt(L/9.8),1)} unit="s"/>`
	nodes, _, _, err := ResolveLenient(src, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	walkResolved(nodes, func(n *ResolvedNode) {
		seen[n.Type]++
		if n.Type == CompLine || n.Type == CompPoint {
			for _, key := range []string{"to", "at"} {
				if v, ok := n.Props[key]; ok && len(dsl.ToSlice(v)) != 2 {
					t.Errorf("%s 的 %s 应当是两个坐标：%v", n.Type, key, v)
				}
			}
		}
	})
	if seen[CompLine] != 2 || seen[CompPoint] != 1 || seen[CompSlider] != 1 || seen[CompStat] != 1 {
		t.Fatalf("括号没配齐不能吞掉后面的内容：%v", seen)
	}
}

func TestSliderNeverStartsOnFlatCurve(t *testing.T) {
	for _, tc := range []struct {
		name, slider, body string
		want               float64
	}{
		{"是除数", `<Slider name="a" min={-3} max={3} step={0.1}/>`, `<Stat label="对称轴" value={round(-b/(2*a),2)}/>`, 1},
		{"是首项系数", `<Slider name="a" min={-3} max={3} step={0.1}/>`, `<Figure label="f" x={[-5,5]} y={[-5,5]}><Curve fn="a*x^2+b*x"/></Figure>`, 1},
		{"范围很小", `<Slider name="a" min={-0.5} max={0.5} step={0.05}/>`, `<Figure label="f" x={[-5,5]} y={[-5,5]}><Curve fn="a*sin(x)"/></Figure>`, 0.25},
		{"只是平移", `<Slider name="a" min={-3} max={3} step={0.1}/>`, `<Figure label="f" x={[-5,5]} y={[-5,5]}><Curve fn="x^2+a"/></Figure>`, 0},
		{"分母不会为零", `<Slider name="a" min={-3} max={3} step={0.1}/>`, `<Stat label="比值" value={2/(5+a)}/>`, 0},
		{"作者写了初始值", `<Slider name="a" min={-3} max={3} default={0}/>`, `<Stat label="比值" value={2/a}/>`, 0},
		{"变量已声明", `<State a={-2}/><Slider name="a" min={-3} max={3}/>`, `<Stat label="比值" value={2/a}/>`, -2},
	} {
		_, values, _, err := ResolveLenient(`<State b={1}/>`+tc.body+tc.slider, nil, false)
		if err != nil {
			t.Fatalf("%s：%v", tc.name, err)
		}
		if got := dsl.ToFloat(values["a"]); got != tc.want {
			t.Errorf("%s：初始值 = %v，应为 %v", tc.name, values["a"], tc.want)
		}
	}
}
