package figure

import (
	"testing"

	"plume/internal/ui/engines/nativeui/figure/space"
)

func body(kind string, at ...float64) Shape {
	sh := Shape{Kind: KindBody, Body: kind, Points: []Vec{{at[0], at[1]}}, W: 1}
	if len(at) > 2 {
		sh.Depth = []float64{at[2]}
	}
	return sh
}

// 单独一枚火箭仍是示意图里的物体，和星空在一起才进入三维太空；写了第三个坐标的球和线也是三维。
func TestSpaceKindFollowsContent(t *testing.T) {
	for _, tc := range []struct {
		name   string
		shapes []Shape
		want   space.Kind
	}{
		{"平面图形", []Shape{{Kind: KindCircle, Points: []Vec{{0, 0}}, R: 1}, body(BodyBox, 0, 0)}, ""},
		{"坐标图里的火箭", []Shape{body(BodyRocket, 0, 0)}, ""},
		{"太空里的火箭", []Shape{body(BodyStars, 0, 0), body(BodyRocket, 0, 0)}, space.KindRocket},
		{"黑洞", []Shape{body(BodyHole, 0, 0)}, space.KindHole},
		{"三维的球", []Shape{body(BodyBall, 0, 0, 1)}, space.KindMatter},
	} {
		if got := (Scene{Shapes: tc.shapes}).spaceKind(); got != tc.want {
			t.Errorf("%s：got %q want %q", tc.name, got, tc.want)
		}
	}
}

// 三维坐标不参与平面取景，否则旁边的平面图形会被挤到角落。
func TestDepthShapesDoNotStretchFlatRanges(t *testing.T) {
	flat := Shape{Kind: KindCircle, Points: []Vec{{0, 0}}, R: 1}
	x, _, _ := FitRanges([]Scene{{Shapes: []Shape{flat, body(BodyBall, 50, 50, 50)}}})
	if x.Max > 2 {
		t.Fatalf("横轴被三维坐标撑到 %.1f", x.Max)
	}
}

func TestMatterKeepsBondsAndAccent(t *testing.T) {
	lit := body(BodyBall, 0, 0, 0)
	lit.Power, lit.Color = 1, "blue"
	bond := Shape{Kind: KindLine, Points: []Vec{{0, 0}, {1, 0}}, Depth: []float64{0, 1}, Order: 2, Width: 3}
	out := Scene{Shapes: []Shape{bond, lit}}.matter(solidColor, func(int) float64 { return 1 })
	if len(out.Balls) != 1 || out.Balls[0].Accent != 1 || out.Balls[0].Color != solidColor("blue") {
		t.Fatalf("球的颜色与点亮没带过去：%+v", out.Balls)
	}
	if len(out.Sticks) != 1 || out.Sticks[0].Lines != 2 || out.Sticks[0].To != (space.Vec{1, 0, 1}) || out.Sticks[0].R != 0.03 {
		t.Fatalf("双键没带过去：%+v", out.Sticks)
	}
}
