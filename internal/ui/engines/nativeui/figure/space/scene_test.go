package space

import (
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
)

func water() Scene {
	o, a, b := Vec{0, 0, 0}, Vec{0.96, 0, 0}, Vec{-0.24, 0.93, 0}
	return Scene{Kind: KindMatter,
		Balls:  []Ball{{At: o, R: 0.4, Color: s.RGB(232, 40, 38)}, {At: a, R: 0.3}, {At: b, R: 0.3}},
		Sticks: []Stick{{From: o, To: a, R: 0.1, Lines: 1}, {From: o, To: b, R: 0.1, Lines: 2}},
	}
}

// 任何大小、任何位置的坐标都要收进单位球，转到哪个角度都不出画面。
func TestFitKeepsEveryBallInsideUnitSphere(t *testing.T) {
	sc := water()
	for i := range sc.Balls {
		for k := range sc.Balls[i].At {
			sc.Balls[i].At[k] = sc.Balls[i].At[k]*40 + 300
		}
		sc.Balls[i].R *= 40
	}
	sc.Sticks = nil
	fit := FitBalls([]Scene{sc})
	edge := 0.0
	for _, b := range sc.Balls {
		edge = max(edge, distance(fit.apply(b.At), Vec{})+b.R*fit.Scale)
	}
	if edge > 1+1e-9 || edge < 0.99 {
		t.Fatalf("最远的球应刚好贴到单位球边上，got %.4f", edge)
	}
}

// 棒按端点找到所连的球；没有球的端点补一个看不见的接头，多重键排在前面才分得到方向。
func TestPackMatterJoinsSticksToBalls(t *testing.T) {
	sc := water()
	sc.Sticks = append(sc.Sticks, Stick{From: Vec{0, 0, 0}, To: Vec{0, 0, 2}, R: 0.05, Arrow: true})
	data := packMatter(sc)
	if got := len(data.balls) / 4; got != 4 {
		t.Fatalf("三个球加一个接头，got %d", got)
	}
	if data.balls[4*3+3] != 0 {
		t.Fatalf("接头的半径应为 0，got %v", data.balls[4*3+3])
	}
	if first := data.sticks[:4]; first[3] != 2 || first[0] != 0 || first[1] != 2 {
		t.Fatalf("双键应排在最前并连着 0 号和 2 号球，got %v", first)
	}
	if last := data.sticks[len(data.sticks)-1]; last != 0 {
		t.Fatalf("箭头用 0 标记，got %v", last)
	}
	side := Vec{float64(data.sides[0]), float64(data.sides[1]), float64(data.sides[2])}
	if math.Abs(distance(side, Vec{})-1) > 1e-6 || math.Abs(side[2]) > 1e-6 {
		t.Fatalf("双键应并排在三个原子所在的平面里，got %v", side)
	}
}

func TestPackMatterStaysWithinShaderArrays(t *testing.T) {
	var sc Scene
	for i := range 200 {
		p := Vec{float64(i % 10), float64(i / 10 % 10), float64(i / 100)}
		sc.Balls = append(sc.Balls, Ball{At: p, R: 0.2})
		sc.Sticks = append(sc.Sticks, Stick{From: p, To: Vec{p[0], p[1], p[2] + 9}, R: 0.05, Lines: 3})
	}
	data := packMatter(sc)
	if len(data.balls) > 4*maxBalls || len(data.sticks) > 4*maxSticks || len(data.sides) > 4*maxSides {
		t.Fatalf("超出着色器数组：%d %d %d", len(data.balls)/4, len(data.sticks)/4, len(data.sides)/4)
	}
	for i := 0; i < len(data.sticks); i += 4 {
		if a, b := int(data.sticks[i]), int(data.sticks[i+1]); a >= len(data.balls)/4 || b >= len(data.balls)/4 {
			t.Fatalf("第 %d 根棒指向不存在的球：%d %d", i/4, a, b)
		}
	}
}

// 名称贴着球走：正对时投影左右上下不颠倒，转过半圈左右互换。
func TestProjectFollowsTurn(t *testing.T) {
	sc := Scene{Kind: KindMatter, Balls: []Ball{{At: Vec{1, 0.5, 0}, R: 0.1}, {At: Vec{-1, -0.5, 0}, R: 0.1}}}
	x, y := sc.Project(Vec{1, 0.5, 0}, 0, 0, 760, 380)
	if x <= 380 || y >= 190 || x > 760 || y < 0 {
		t.Fatalf("右上方的球应投在画面右上，got %.1f %.1f", x, y)
	}
	if back, _ := sc.Project(Vec{1, 0.5, 0}, math.Pi, 0, 760, 380); back >= 380 {
		t.Fatalf("转过半圈后应到左边，got %.1f", back)
	}
}

// 松手后滑一小段就停，停住以后不再请求新帧，窗口才能进入空闲。
func TestStageCoastsThenStops(t *testing.T) {
	var st Stage
	now := time.Unix(1000, 0)
	st.Grab(Scene{Yaw: 0.4}, 0, 0, now)
	for i := range 10 {
		now = now.Add(16 * time.Millisecond)
		st.Drag(float32(i*8), 0, now)
	}
	st.Drop(now)
	yaw, _ := st.Angles(Scene{})
	moving := 0
	for range 600 {
		now = now.Add(16 * time.Millisecond)
		if !st.coast(now, false) {
			break
		}
		moving++
	}
	after, _ := st.Angles(Scene{})
	if after <= yaw || moving == 0 || moving > 300 {
		t.Fatalf("应顺着手的方向滑一段再停：%.2f → %.2f，%d 帧", yaw, after, moving)
	}
	if st.coast(now.Add(time.Second), false) {
		t.Fatal("停住后仍在请求新帧")
	}
	st.speed = [2]float64{2, 0}
	if st.coast(now.Add(2*time.Second), true) {
		t.Fatal("减弱动态效果时不应滑行")
	}
}

func TestPitchNeverFlipsOver(t *testing.T) {
	var st Stage
	st.Turn(Scene{}, 0, 9)
	if _, pitch := st.Angles(Scene{}); pitch != pitchLimit {
		t.Fatalf("俯仰应停在上限，got %.2f", pitch)
	}
}

// 换一个分子或点亮一部分时要看得到过程，并且很快停下，不会一直请求新帧。
func TestMatterGlidesToNewShapeThenRests(t *testing.T) {
	var mo matterMotion
	now := time.Unix(1000, 0)
	before, after := water(), water()
	after.Balls[1].Accent, after.Balls[2].At = 1, Vec{-0.9, -0.9, 0}
	after.Balls = append(after.Balls, Ball{At: Vec{0, 0, 1}, R: 0.3})
	before.Fit, after.Fit = Fit{Scale: 0.4}, Fit{Scale: 0.4}
	if mo.step(packMatter(before), now, false) {
		t.Fatal("第一次出现应直接到位")
	}
	target := packMatter(after)
	now = now.Add(16 * time.Millisecond)
	if !mo.step(target, now, false) || mo.shown.paint[7] <= 0 || mo.shown.paint[7] >= 1 {
		t.Fatalf("点亮应有过程，第一帧就是 %v", mo.shown.paint[7])
	}
	if grown := mo.shown.balls[15]; grown >= target.balls[15] {
		t.Fatalf("新出现的球应从小长大，got %v", grown)
	}
	frames := 1
	for ; frames < 200 && mo.step(target, now, false); frames++ {
		now = now.Add(16 * time.Millisecond)
	}
	if frames > 60 || mo.shown.sum() != target.sum() {
		t.Fatalf("应在一秒内停在目标上，用了 %d 帧", frames)
	}
	if mo.step(packMatter(before), now, true); mo.shown.sum() != packMatter(before).sum() {
		t.Fatal("减弱动态效果时应直接到位")
	}
}

// 细长的螺旋上下不能顶出画面，扁平的分子则推近占满画面。
func TestTallShapesStayInFrame(t *testing.T) {
	var helix, plate Scene
	for i := range 12 {
		a := float64(i) * math.Pi / 5
		for _, turn := range []float64{0, 2.6} {
			helix.Balls = append(helix.Balls, Ball{At: Vec{math.Cos(a + turn), (float64(i) - 5.5) * 0.4, math.Sin(a + turn)}, R: 0.17})
		}
		plate.Balls = append(plate.Balls, Ball{At: Vec{math.Cos(a) * 3, math.Sin(a) * 0.6, 0}, R: 0.17})
	}
	for _, sc := range []*Scene{&helix, &plate} {
		sc.Kind = KindMatter
		sc.Fit = FitBalls([]Scene{*sc})
	}
	if plate.Fit.Near <= helix.Fit.Near {
		t.Fatalf("扁平的应该推得更近：%.2f 对 %.2f", plate.Fit.Near, helix.Fit.Near)
	}
	for _, pitch := range []float64{0, 0.17, 0.4, 0.8} {
		for _, b := range helix.Balls {
			top := b.At
			top[1] += b.R
			if _, y := helix.Project(top, 0.7, pitch, 496, 340); y < 0 {
				t.Fatalf("俯仰 %.2f 时顶端出画 %.1f", pitch, y)
			}
		}
	}
}
