// iui_space_test.go 验收三维图形的写法：三个坐标的球与线、太空里的火箭和黑洞都能零诊断解析，并把该有的数带到画图工具。
package nativeui

import (
	"testing"

	"plume/internal/ui/engines/nativeui/figure"
)

const waterBlock = `<State lit={false} />
<Calc m={{a:[[0,0,0,2],[0.96,0,0.1,3],[-0.24,0.93,0,3]],b:[[0,1,1],[0,2,2]]}} />
<Figure label="水分子" view={[20,10]}>
  <Each items={m.a} as="q"><Body kind="ball" at={q} w={0.4} color={q[3] == 2 ? "red" : "white"} power={lit ? 1 : 0} /></Each>
  <Each items={m.b} as="k"><Line from={m.a[k[0]]} to={m.a[k[1]]} order={k[2]} width={3} /></Each>
</Figure>
<Toggle name="lit" label="点亮" />`

func firstFigure(t *testing.T, src string, values map[string]any) *figure.Program {
	t.Helper()
	roots, _, diags, err := ResolveLenient(src, values, false)
	if err != nil || len(diags) > 0 {
		t.Fatalf("应当零诊断：err=%v diags=%v", err, diags)
	}
	var prog *figure.Program
	var visit func(nodes []*ResolvedNode)
	visit = func(nodes []*ResolvedNode) {
		for _, n := range nodes {
			if n.Figure != nil && prog == nil {
				prog = n.Figure
			}
			visit(n.Children)
		}
	}
	visit(roots)
	if prog == nil {
		t.Fatal("没有找到图")
	}
	return prog
}

func TestFigureReadsThirdCoordinate(t *testing.T) {
	sc := firstFigure(t, waterBlock, map[string]any{"lit": true}).Scene(0)
	if len(sc.Shapes) != 5 {
		t.Fatalf("三个球两根键，got %d", len(sc.Shapes))
	}
	ball, bond := sc.Shapes[1], sc.Shapes[4]
	if len(ball.Depth) != 1 || ball.Depth[0] != 0.1 || ball.Power != 1 || ball.Color != "white" {
		t.Fatalf("球丢了纵深、点亮或颜色：%+v", ball)
	}
	if len(bond.Depth) != 2 || bond.Order != 2 {
		t.Fatalf("线丢了纵深或几重键：%+v", bond)
	}
	if !sc.ViewSet || sc.View != [2]float64{20, 10} {
		t.Fatalf("初始角度没带过去：%v", sc.View)
	}
}

// 平面图形照旧不带纵深，否则所有图都会被当成三维。
func TestFlatFigureHasNoDepth(t *testing.T) {
	sc := firstFigure(t, `<Figure label="圆"><Circle at={[1,2]} r={1} /><Line from={[0,0]} to={[1,1]} /><Body kind="box" at={[0,0]} /></Figure>`, nil).Scene(0)
	for i, sh := range sc.Shapes {
		if sh.Depth != nil {
			t.Fatalf("第 %d 个平面图形带上了纵深：%+v", i, sh)
		}
	}
}

// 吸积盘自己会转，图里不写 t 也要留住播放键。
func TestBlackHoleKeepsPlayWithoutTime(t *testing.T) {
	src := `<Figure label="黑洞" play={20} loop={true}><Body kind="blackhole" w={m} /></Figure><Slider name="m" label="质量" min={0.6} max={1.6} step={0.1} default={1} />`
	prog := firstFigure(t, src, map[string]any{"m": 1.4})
	if prog.Duration != 20 || !prog.Loop {
		t.Fatalf("播放时长丢了：%v %v", prog.Duration, prog.Loop)
	}
	if hole := prog.Scene(0).Shapes[0]; hole.Body != figure.BodyHole || hole.W != 1.4 {
		t.Fatalf("质量没跟着滑杆走：%+v", hole)
	}
}

// 平面图里的点常带着多余的第三个数（投影时算出的深度），声明了坐标范围就必须照平面画，否则整张图会散掉。
func TestFramedFigureIgnoresExtraCoordinate(t *testing.T) {
	src := `<Figure label="地球上的航线" x={[-1.04,1.04]} y={[-1.04,1.04]}>
  <Circle r={1} color="blue" fill={true} />
  <Curve points={[[0,0,0.9],[0.5,0.2,0.7],[0.8,0.4,0.3]]} color="blue" />
  <Polygon points={[[0,0,1],[0.2,0,0.9],[0.1,0.3,0.8]]} color="green" />
  <Point at={[0.3,0.4,0.5]} label="上海" />
</Figure>`
	sc := firstFigure(t, src, nil).Scene(0)
	for i, sh := range sc.Shapes {
		if sh.Depth != nil {
			t.Fatalf("第 %d 个图形被当成三维：%+v", i, sh)
		}
	}
}

// 没写坐标范围，但有平面图形混在里面，也按平面画。
func TestMixedFigureStaysFlat(t *testing.T) {
	src := `<Figure label="混着写"><Circle at={[0,0]} r={1} /><Line from={[0,0,1]} to={[1,1,0]} /></Figure>`
	for i, sh := range firstFigure(t, src, nil).Scene(0).Shapes {
		if sh.Depth != nil {
			t.Fatalf("第 %d 个图形被当成三维", i)
		}
	}
}
