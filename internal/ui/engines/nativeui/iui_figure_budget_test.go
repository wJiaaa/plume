// iui_figure_budget_test.go 验证图形里的循环上限与求值额度：能画的画全，画不全的必须报出来交给模型更正。
package nativeui

import (
	"fmt"
	"strings"
	"testing"
)

const (
	lissajousLine = `<Line from={[sin(rad(a*i+p)),sin(rad(b*i))]} to={[sin(rad(a*(i+1)+p)),sin(rad(b*(i+1)))]} color="blue"/>`
	heavyLine     = `<Line from={[(1+0.3*cos(rad(b*i+t)))*cos(rad(a*i+p)),(1+0.3*cos(rad(b*i+t)))*sin(rad(a*i+p))]} to={[(1+0.3*cos(rad(b*(i+1)+t)))*cos(rad(a*(i+1)+p)),(1+0.3*cos(rad(b*(i+1)+t)))*sin(rad(a*(i+1)+p))]} width={1+abs(sin(rad(i+t)))+abs(cos(rad(i-t)))}/>`
)

func loopFigure(count int, shape, attrs string) string {
	return fmt.Sprintf("<State a={3} b={4} p={90}/>\n<Card title=\"李萨如曲线\">\n<Figure label=\"图\" x={[-1.4,1.4]} y={[-1.4,1.4]} %s>\n<Each items={range(0,%d)} as=\"i\">%s</Each>\n</Figure>\n</Card>", attrs, count-1, shape)
}

// drawnShapes 返回画面在 t 秒时真正画出的图形数；解析失败时返回 -1。
func drawnShapes(t *testing.T, src string, at float64) int {
	t.Helper()
	roots, _, _, err := ResolveLenient(src, nil, false)
	if err != nil {
		return -1
	}
	return len(roots[0].Children[0].Figure.Scene(at).Shapes)
}

func TestFigureLoopDrawsEveryShape(t *testing.T) {
	still := strings.NewReplacer("+t", "", "-t", "").Replace(heavyLine)
	for _, tc := range []struct {
		name, shape, attrs string
		count              int
	}{
		{"用户反馈的 361 段", lissajousLine, "grid={true}", 361},
		{"刚好到上限", lissajousLine, "", 500},
		{"算式很长也画全", still, "", 500},
		{"会动的图", strings.ReplaceAll(lissajousLine, "+p", "+p+t*60"), "play={3}", 500},
	} {
		src := loopFigure(tc.count, tc.shape, tc.attrs)
		if got := drawnShapes(t, src, 1); got != tc.count {
			t.Errorf("%s：画出 %d 段，应为 %d", tc.name, got, tc.count)
		}
		if p := BlockProblems(src); len(p) != 0 {
			t.Errorf("%s：不应要求重画：%q", tc.name, p)
		}
	}
}

func TestFigureTooHeavyIsReported(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"图形循环超过上限", loopFigure(501, lissajousLine, ""), "limit_range"},
		{"嵌套循环超过总数", loopFigure(300, "<Each items={range(0,20)} as=\"j\"><Point at={[0,0]}/></Each>", ""), "limit_nodes"},
		{"会动的图每帧算不完", loopFigure(500, heavyLine, "play={3}"), "figure_frame_steps"},
		{"正文里的循环仍按原上限", "<Each items={range(0,360)} as=\"i\"><Text>{i}</Text></Each>", "limit_each"},
	} {
		if got := strings.Join(BlockProblems(tc.src), "|"); !strings.Contains(got, tc.want) {
			t.Errorf("%s：应报 %s 交给模型更正，实际=%q", tc.name, tc.want, got)
		}
	}
}

func TestCurvePointsFromMapDrawOneCurve(t *testing.T) {
	src := `<State a={3} b={4}/>
<Card><Figure label="图" x={[-1.4,1.4]} y={[-1.4,1.4]}><Curve points={map(range(0,360), i, [sin(rad(a*i)), sin(rad(b*i))])} /></Figure></Card>`
	roots, _, _, err := ResolveLenient(src, nil, false)
	if err != nil || len(BlockProblems(src)) != 0 {
		t.Fatalf("手册里的写法应能直接用：%v %q", err, BlockProblems(src))
	}
	shapes := roots[0].Children[0].Figure.Scene(0).Shapes
	if len(shapes) != 1 || len(shapes[0].Points) != 361 {
		t.Fatalf("应画成一条 361 个点的曲线，实际 %d 个图形", len(shapes))
	}
}
