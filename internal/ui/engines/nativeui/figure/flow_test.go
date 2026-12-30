// flow_test.go 校验边生成边画的过渡：图形依次画出、换目标不跳、写完后直接到位、离屏不耗帧。
package figure

import (
	"math"
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func flowAt(live *bool) *Flow {
	return &Flow{
		live: func() bool { return *live }, now: time.Unix(1_000, 0),
		drifts: map[flowKey]*drift{}, born: map[flowKey]time.Time{},
	}
}

func TestFlowDrawsNewShapesInTurn(t *testing.T) {
	live := true
	f := flowAt(&live)
	for i := range 3 {
		if got := f.Grown("shape", i, 0); got != 0 {
			t.Fatalf("第 %d 个图形刚到达就画出了 %.2f", i, got)
		}
	}
	f.now = f.now.Add(flowStagger * 2)
	first, second, third := f.Grown("shape", 0, 0), f.Grown("shape", 1, 0), f.Grown("shape", 2, 0)
	if first <= second || second <= third || third != 0 {
		t.Fatalf("应依次画出：%.2f %.2f %.2f", first, second, third)
	}
	f.now, f.moving = f.now.Add(flowDraw+flowQueue), false
	for i := range 3 {
		if got := f.Grown("shape", i, 0); got != 1 {
			t.Fatalf("第 %d 个图形最终应完整，实际 %.2f", i, got)
		}
	}
	if f.moving {
		t.Fatal("全部画完后不应再请求下一帧")
	}
	live = false
	if got := f.Grown("late", 0, 0); got != 1 {
		t.Fatalf("写完后才出现的图形应直接完整，实际 %.2f", got)
	}
}

func TestFlowTurnsWithoutJumping(t *testing.T) {
	live := true
	f := flowAt(&live)
	f.Steer("x", 0, 0, 0)
	last, target := 0.0, 100.0
	for frame := range 60 {
		if frame == 8 {
			target = -40 // 途中改变目标
		}
		now := f.Steer("x", 0, target, 0)
		// 缓动开头最快，每帧最多走全程（140）的约六分之一。
		if math.Abs(now-last) > 24 {
			t.Fatalf("第 %d 帧跳了 %.1f", frame, now-last)
		}
		last = now
		f.now = f.now.Add(16 * time.Millisecond)
	}
	if last != target {
		t.Fatalf("应停在目标上：%.2f", last)
	}
	live = false
	if got := f.Steer("x", 0, 70, 0); got != 70 {
		t.Fatalf("写完后拖动滑杆应立即到位，实际 %.2f", got)
	}
}

func TestFlowMissingMeansFinished(t *testing.T) {
	if NewFlow(func() bool { return false }) != nil {
		t.Fatal("内容已写完时不应建立过渡")
	}
	var f *Flow
	if f.Steer("x", 0, 5, 0) != 5 || f.Grown("s", 0, time.Second) != 1 {
		t.Fatal("没有过渡时应直接给出最终结果")
	}
}

func TestPlaybackRestsWhileOutOfSight(t *testing.T) {
	stopped := -1.0
	h := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(theme.Compute(false, s.RGB(51, 156, 255), 0.6)))
		ui.ScrollView().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			prog := movingBall(1)
			View(Spec{
				Key: "fig", Program: func() *Program { return prog }, Label: func() string { return "示意图" },
				Labels:      Labels{Play: "播放", Pause: "暂停", Replay: "重播", Timeline: "时间"},
				Interactive: func() bool { return true },
				OnTime:      func(v float64) { stopped = v },
			})
			ui.Box().Style(s.Width(s.Fill), s.Height(2_000))
		})
	}, 400, 320)
	t.Cleanup(h.Close)
	run := func(frames int) {
		for range frames {
			h.Advance(16 * time.Millisecond)
		}
	}
	run(4)
	if err := h.Click("播放"); err != nil {
		t.Fatal(err)
	}
	run(12)
	at := ui.Point{X: 200, Y: 160}
	h.Scroll(at, 0, 1_200)
	run(20)
	if h.FrameRequested() {
		t.Fatal("图滚出视口后不应继续出帧")
	}
	run(200)
	if stopped == 1 {
		t.Fatal("看不见时不应把动画播完")
	}
	h.Scroll(at, 0, -1_200)
	run(100)
	if stopped != 1 {
		t.Fatalf("滚回来应接着播完，停在 %.2f", stopped)
	}
}

func TestFlowFollowsShapesAcrossDrafts(t *testing.T) {
	live := true
	f := flowAt(&live)
	line := func(name string) Shape { return Shape{Kind: KindLine, Label: name, Color: "blue"} }
	first := []Shape{{Kind: KindCircle}, line("高"), line("底"), {Kind: KindPoint}}
	place := func(shapes []Shape, at map[string]float64) (grown []float32, spots map[string]float64) {
		spots = map[string]float64{}
		for i, sh := range shapes {
			grown = append(grown, f.Grown(shapeBorn, i, 0))
			if sh.Label != "" {
				spots[sh.Label] = f.Steer(labelY, i+1, at[sh.Label], at[sh.Label])
			}
		}
		return grown, spots
	}
	at := map[string]float64{"高": 10, "底": 90, "斜边": 50}
	place(first, at)
	f.now = f.now.Add(flowDraw + flowQueue)

	added := []Shape{{Kind: KindCircle}, line("斜边"), line("高"), line("底"), {Kind: KindPoint}}
	f.follow(first, added)
	grown, spots := place(added, at)
	if grown[1] != 0 {
		t.Fatalf("补进来的线应从头画出，实际已画 %.2f", grown[1])
	}
	for _, i := range []int{0, 2, 3, 4} {
		if grown[i] != 1 {
			t.Fatalf("原有的第 %d 个图形被重画了：%.2f", i, grown[i])
		}
	}
	if spots["高"] != 10 || spots["底"] != 90 {
		t.Fatalf("原有名称不应移动：%v", spots)
	}

	f.now = f.now.Add(flowDraw + flowQueue)
	removed := []Shape{{Kind: KindCircle}, line("底"), {Kind: KindPoint}}
	f.follow(added, removed)
	if grown, spots = place(removed, at); spots["底"] != 90 || slices.Min(grown) != 1 {
		t.Fatalf("删掉一条后其余不应变化：%v %v", grown, spots)
	}
}
