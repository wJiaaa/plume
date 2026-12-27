// scene_test.go 验证首页背景模拟：四种运动都不越界、积雪始终很薄、烟花之间能休眠、同一种子逐帧相同。
package backdrop

import (
	"image/color"
	"math"
	"testing"
	"time"
)

func testScene(layers ...SceneLayer) *Scene {
	return &Scene{
		Inks:        []SceneInk{{Light: color.NRGBA{R: 200, A: 255}, Dark: color.NRGBA{B: 200, A: 255}}},
		Sprites:     []SceneSprite{{W: 2, H: 2, Runs: []SceneRun{{W: 2}, {Y: 1, W: 2}}}},
		Layers:      layers,
		BurstSparks: 18,
	}
}

func snowLayer(settle int) SceneLayer {
	return SceneLayer{Motion: SceneFall, Sprites: []int{0}, Count: 20, MinSpeed: 10, MaxSpeed: 20, Sway: 4, SettleInk: settle}
}

type sceneRect struct{ x, y, w, h, alpha float64 }

func paintedRects(s *SceneSim) (out []sceneRect) {
	s.Paint(func(x, y, w, h float64, _ int, alpha float64) { out = append(out, sceneRect{x, y, w, h, alpha}) })
	return out
}

func TestSceneStaysInsideItsRegion(t *testing.T) {
	for name, layer := range map[string]SceneLayer{
		"fall":  snowLayer(0),
		"rise":  {Motion: SceneRise, Sprites: []int{0}, Count: 20, MinSpeed: 10, MaxSpeed: 20, SettleInk: -1},
		"burst": {Motion: SceneBurst, Sprites: []int{0}, Count: 2, MinGap: time.Second, MaxGap: 2 * time.Second, SettleInk: -1},
		"still": {Motion: SceneStill, Sprites: []int{0}, Sway: 2, Anchors: []SceneAnchor{{X: -0.5, Y: 0.1}, {X: 0.5, Y: 0.1}}, SettleInk: -1},
	} {
		sim := NewSceneSim(testScene(layer), 7)
		if !sim.Empty() || len(paintedRects(sim)) != 0 {
			t.Fatalf("%s: a scene without a size must paint nothing", name)
		}
		sim.Resize(400, 170, 40, 360)
		drawn := 0
		for range 30 * 60 {
			sim.Step(1.0 / 30)
			rects := paintedRects(sim)
			drawn += len(rects)
			if len(rects) > 400 {
				t.Fatalf("%s: %d rectangles in one frame", name, len(rects))
			}
			for _, r := range rects {
				if r.alpha < 0 || r.alpha > 1 || math.IsNaN(r.x+r.y) {
					t.Fatalf("%s: bad rectangle %+v", name, r)
				}
				// 看得见的格子不许压到输入框里，也不许飞出两侧。
				if r.alpha > 0.05 && (r.y+r.h > 170+3 || r.x < -2 || r.x+r.w > 402) {
					t.Fatalf("%s: %+v leaves the region", name, r)
				}
			}
		}
		if drawn == 0 {
			t.Errorf("%s: never painted anything", name)
		}
	}
}

func TestSceneSettledLayerStaysThinAndOffTheEnds(t *testing.T) {
	sim := NewSceneSim(testScene(snowLayer(0)), 3)
	sim.Resize(400, 170, 40, 360)
	sim.Step(600)
	total := 0
	for i, h := range sim.pile.height {
		if h > scenePileMax {
			t.Fatalf("column %d is %d cells high", i, h)
		}
		total += int(h)
	}
	if n := len(sim.pile.height); total == 0 || total > n*3/2 {
		t.Fatalf("settled %d cells over %d columns", total, n)
	}

	bare := NewSceneSim(testScene(snowLayer(-1)), 3)
	bare.Resize(400, 170, 40, 360)
	if bare.pile != nil {
		t.Fatal("a layer without a settle ink must not pile up")
	}
}

func TestSceneSleepsBetweenBursts(t *testing.T) {
	sim := NewSceneSim(testScene(SceneLayer{Motion: SceneBurst, Sprites: []int{0}, Count: 1, MinGap: 5 * time.Second, MaxGap: 8 * time.Second, SettleInk: -1}), 5)
	sim.Resize(400, 170, 0, 400)
	slept, awake := time.Duration(0), 0
	for range 5 {
		idle := sim.NextWake()
		if idle <= 0 || idle > 8*time.Second {
			t.Fatalf("NextWake between bursts = %v", idle)
		}
		if len(paintedRects(sim)) != 0 {
			t.Fatal("nothing may be on screen while the scene sleeps")
		}
		slept += idle
		sim.Step(idle.Seconds() + 0.001)
		for ; sim.NextWake() == 0; awake++ {
			sim.Step(1.0 / 30)
		}
	}
	if busy := time.Duration(awake) * time.Second / 30; busy > slept {
		t.Fatalf("busy %v, asleep %v", busy, slept)
	}
	still := NewSceneSim(testScene(SceneLayer{Motion: SceneStill, Sprites: []int{0}, Anchors: []SceneAnchor{{}}, SettleInk: -1}), 1)
	still.Resize(400, 170, 0, 400)
	if still.NextWake() < time.Minute {
		t.Fatal("a still layer without sway needs no frames")
	}
}

func TestSceneResizeKeepsParticlesAndSeedIsDeterministic(t *testing.T) {
	a, b := NewSceneSim(testScene(snowLayer(0)), 9), NewSceneSim(testScene(snowLayer(0)), 9)
	for _, sim := range []*SceneSim{a, b} {
		sim.Resize(400, 170, 40, 360)
		sim.Step(3)
	}
	ra, rb := paintedRects(a), paintedRects(b)
	if len(ra) != len(rb) {
		t.Fatalf("same seed painted %d and %d rectangles", len(ra), len(rb))
	}
	for i := range ra {
		if ra[i] != rb[i] {
			t.Fatalf("rectangle %d differs for the same seed", i)
		}
	}
	before := a.flakes[0]
	a.Resize(800, 85, 40, 760)
	if after := a.flakes[0]; after.x != before.x*2 || after.y != before.y/2 {
		t.Fatalf("resize restarted the scene: %+v -> %+v", before, after)
	}
}

func TestSceneInkFollowsTheTheme(t *testing.T) {
	ink := SceneInk{Light: color.NRGBA{R: 100, A: 255}, Dark: color.NRGBA{R: 200, A: 155}}
	if got := ink.At(0); got != ink.Light {
		t.Errorf("light = %v", got)
	}
	if got := ink.At(1); got != ink.Dark {
		t.Errorf("dark = %v", got)
	}
	if got, want := ink.At(0.5), (color.NRGBA{R: 150, A: 205}); got != want {
		t.Errorf("halfway = %v, want %v", got, want)
	}
}
