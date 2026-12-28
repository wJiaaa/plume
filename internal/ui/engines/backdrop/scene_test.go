// scene_test.go 验证首页背景模拟：各种运动都不越界，静止小图让开标题，花环铺满顶边，灯光各闪各的，
// 图集里各块互不相碰， 烟花左右轮流且间歇能休眠，同一种子逐帧相同。
package backdrop

import (
	"image"
	"image/color"
	"math"
	"testing"
	"time"
)

func testScene(layers ...SceneLayer) *Scene {
	inks := []SceneInk{
		{Light: color.NRGBA{R: 200, A: 255}, Dark: color.NRGBA{B: 200, A: 255}},
		{Light: color.NRGBA{G: 200, A: 255}, Dark: color.NRGBA{G: 200, A: 255}, Twinkle: true},
	}
	return NewScene(inks, []SceneSprite{
		{W: 2, H: 2, Runs: []SceneRun{{W: 2}, {Y: 1, W: 2}}, Glow: -1},
		// 一段花环：上面一行铺满整宽，下面吊一盏灯。
		{W: 30, H: 2, Runs: []SceneRun{{W: 30}, {X: 14, Y: 1, W: 1, Ink: 1}}, Glow: -1},
		{W: 20, H: 24, Runs: []SceneRun{{W: 1}, {Y: 23, W: 20}}},
	}, layers, 18)
}

func testArea() SceneArea { return SceneArea{W: 400, H: 170, Ledge0: 40, Ledge1: 360} }

func snowLayer(settle int) SceneLayer {
	return SceneLayer{Motion: SceneFall, Sprites: []int{0}, Count: 20, MinSpeed: 10, MaxSpeed: 20, Sway: 4, SettleInk: settle}
}

func riseLayer() SceneLayer {
	return SceneLayer{Motion: SceneRise, Sprites: []int{0}, Count: 20, MinSpeed: 10, MaxSpeed: 20, SettleInk: -1}
}

func burstLayer(count int, minGap, maxGap time.Duration) SceneLayer {
	return SceneLayer{Motion: SceneBurst, Sprites: []int{0}, Count: count, MinGap: minGap, MaxGap: maxGap, SettleInk: -1}
}

func stillLayer(place ScenePlace, sprite int, sway float64, anchors ...SceneAnchor) SceneLayer {
	return SceneLayer{Motion: SceneStill, Sprites: []int{sprite}, Sway: sway, Place: place, Anchors: anchors, SettleInk: -1}
}

func trimLayer() SceneLayer {
	return SceneLayer{Motion: SceneStill, Sprites: []int{1}, Repeat: true, SettleInk: -1}
}

// sceneRect 是画出来的一块；from 是贴图在图集里的位置，直接涂的矩形没有。
type sceneRect struct {
	x, y, w, h, alpha float64
	from              image.Rectangle
}

func paintedRects(s *SceneSim) (out []sceneRect) {
	s.Paint(SceneBrush{
		Fill: func(x, y, w, h float64, _ int, alpha float64) {
			out = append(out, sceneRect{x: x, y: y, w: w, h: h, alpha: alpha})
		},
		Stamp: func(from image.Rectangle, x, y, alpha float64) {
			out = append(out, sceneRect{x, y, float64(from.Dx()), float64(from.Dy()), alpha, from})
		},
		Glow: func(_, _, _ float64, _ int, _ float64) {},
	})
	return out
}

// stillCells 返回静止图里不透明度不小于 least 的格子数。
func stillCells(s *SceneSim, least uint8) (n int) {
	img := s.StillPicture(0)
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] >= least {
			n++
		}
	}
	return n
}

func TestSceneStaysInsideItsRegion(t *testing.T) {
	for name, layer := range map[string]SceneLayer{
		"fall":    snowLayer(0),
		"rise":    riseLayer(),
		"burst":   burstLayer(2, time.Second, 2*time.Second),
		"hanging": stillLayer(SceneTop, 0, 2, SceneAnchor{From: SceneLeft, X: 5, Y: 40}, SceneAnchor{From: SceneRight, X: 5, Y: 40}),
		"stood":   stillLayer(SceneLedge, 0, 2, SceneAnchor{From: SceneLeft, X: 5}, SceneAnchor{From: SceneRight, X: 5}),
		"trim":    trimLayer(),
	} {
		sim := NewSceneSim(testScene(layer), 7)
		if !sim.Empty() || len(paintedRects(sim))+stillCells(sim, 1) != 0 {
			t.Fatalf("%s: a scene without a size must paint nothing", name)
		}
		sim.Resize(testArea())
		drawn := stillCells(sim, 1)
		for range 30 * 60 {
			sim.Step(1.0 / 30)
			rects := paintedRects(sim)
			drawn += len(rects)
			if len(rects) > 500 {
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

func TestSceneSettledSnowStaysThinAndTapersOff(t *testing.T) {
	sim := NewSceneSim(testScene(snowLayer(0)), 3)
	sim.Resize(testArea())
	if n := len(sim.drift); n != 320 {
		t.Fatalf("snow covers %d columns, want the whole ledge", n)
	}
	for i, h := range sim.drift {
		if h < 1 || h > 5 {
			t.Fatalf("column %d is %d cells high", i, h)
		}
	}
	if sim.drift[0] != 1 || sim.drift[len(sim.drift)-1] != 1 {
		t.Fatal("snow must taper off at both ends")
	}

	bare := NewSceneSim(testScene(snowLayer(-1)), 3)
	bare.Resize(testArea())
	if bare.drift != nil {
		t.Fatal("a layer without a settle ink must not pile up")
	}
}

func TestSceneStillSpritesKeepClearOfTheTitle(t *testing.T) {
	title := SceneBox{X0: 150, Y0: 140, X1: 250, Y1: 165}
	area := testArea()
	area.Keep = []SceneBox{title}
	var anchors []SceneAnchor
	for x := -60.0; x <= 380; x += 20 {
		anchors = append(anchors, SceneAnchor{From: SceneLeft, X: x})
	}
	sim := NewSceneSim(testScene(stillLayer(SceneLedge, 2, 0, anchors...)), 1)
	sim.Resize(area)
	left, right := 0, 0
	for i, p := range sim.props {
		box := SceneBox{X0: p.x, Y0: p.y, X1: p.x + 20, Y1: p.y + 24}
		if box.overlaps(title, 0) || box.X0 < area.Ledge0 || box.X1 > area.Ledge1 {
			t.Fatalf("prop %+v covers the title or hangs over the end", box)
		}
		if box.X1 <= title.X0 {
			left++
		} else {
			right++
		}
		for _, q := range sim.props[:i] {
			if p.x < q.x+20-sceneLedgeSlack && q.x < p.x+20-sceneLedgeSlack {
				t.Fatalf("props at %v and %v are piled on top of each other", q.x, p.x)
			}
		}
	}
	if left < 3 || right < 3 {
		t.Fatalf("%d props left of the title, %d right of it", left, right)
	}

	area.Keep = []SceneBox{{X0: 0, Y0: 100, X1: 400, Y1: 170}}
	sim.Resize(area)
	if len(sim.props) != 0 {
		t.Fatalf("%d props left when the title takes the whole width", len(sim.props))
	}
}

func TestSceneEarlierAnchorsWin(t *testing.T) {
	sim := NewSceneSim(testScene(stillLayer(SceneLedge, 2, 0, SceneAnchor{From: SceneLeft, X: 50}, SceneAnchor{From: SceneLeft, X: 55}, SceneAnchor{From: SceneLeft, X: 65})), 1)
	sim.Resize(testArea())
	if len(sim.props) != 2 || sim.props[0].x != 80 || sim.props[1].x != 95 {
		t.Fatalf("props = %+v, want the first and the one that only leans on it", sim.props)
	}
}

func TestSceneSpritesFlushWithTheEndsAlwaysFit(t *testing.T) {
	ends := []SceneAnchor{{From: SceneLeft, X: 10}, {From: SceneRight, X: 10}}
	for i := range 300 {
		off := float64(i) / 7
		area := SceneArea{W: 400 + off, H: 170 + off/3, Ledge0: 40 + off/3, Ledge1: 360 + off/3}
		sim := NewSceneSim(testScene(stillLayer(SceneLedge, 2, 0, ends...), stillLayer(SceneTop, 2, 0, ends...)), 1)
		sim.Resize(area)
		if len(sim.props) != 4 {
			t.Fatalf("%d of 4 sprites fit in %+v", len(sim.props), area)
		}
	}
}

func TestSceneTrimCoversTheWholeTopEdge(t *testing.T) {
	for _, w := range []float64{20, 100, 304, 397.3, 1000} {
		sim := NewSceneSim(testScene(trimLayer()), 1)
		sim.Resize(SceneArea{W: w, H: 170.4, Ledge1: w})
		img := sim.StillPicture(0)
		if size := img.Bounds().Size(); float64(size.X) < w || float64(size.X) >= w+1 || size.Y != 171 {
			t.Fatalf("width %v: the still picture is %v", w, size)
		}
		for x := range img.Bounds().Dx() {
			if img.RGBAAt(x, 0).A != 255 {
				t.Fatalf("width %v: a gap at %d", w, x)
			}
		}
	}
	low := NewSceneSim(testScene(trimLayer()), 1)
	low.Resize(SceneArea{W: 400, H: sceneMinHang - 1, Ledge1: 400})
	if n := stillCells(low, 1); n != 0 {
		t.Fatalf("%d cells on a page too low for a trim", n)
	}
}

func TestSceneLampsTwinkleOutOfStep(t *testing.T) {
	sim := NewSceneSim(testScene(trimLayer()), 1)
	sim.Resize(testArea())
	if sim.NextWake() != 0 {
		t.Fatal("twinkling lamps need frames")
	}
	if solid, all := stillCells(sim, 255), stillCells(sim, 1); solid != 400 || all-solid < 13 || all-solid > 14 {
		t.Fatalf("still picture has %d solid and %d dimmed cells, want one full row and a dimmed lamp under each piece", solid, all-solid)
	}
	low, high, together := map[float64]float64{}, map[float64]float64{}, true
	for range 30 * 20 {
		sim.Step(1.0 / 30)
		rects := paintedRects(sim)
		for _, r := range rects {
			if r.w != 1 || r.h != 1 || r.y != 1 {
				t.Fatalf("only lamps may be repainted every frame, got %+v", r)
			}
			if _, seen := low[r.x]; !seen {
				low[r.x] = 1
			}
			low[r.x], high[r.x] = math.Min(low[r.x], r.alpha), math.Max(high[r.x], r.alpha)
			together = together && math.Abs(r.alpha-rects[0].alpha) < 0.05
		}
	}
	if len(low) < 10 || together {
		t.Fatalf("%d lamps, all in step: %v", len(low), together)
	}
	for x := range low {
		if low[x] > 0.3 || high[x] < 0.9 {
			t.Errorf("lamp at %v only ranges over %.2f..%.2f", x, low[x], high[x])
		}
	}
}

func TestSceneBurstsTakeTurnsOnBothSides(t *testing.T) {
	sim := NewSceneSim(testScene(burstLayer(1, time.Second, 2*time.Second)), 5)
	sim.Resize(testArea())
	var b sceneBurst
	for i, last := 0, 0.0; i < 40; i++ {
		sim.launchBurst(&b)
		off := b.x - 200
		if math.Abs(off) < 0.25*400 || off*last > 0 {
			t.Fatalf("burst %d at %+v from the middle, the previous one at %+v", i, off, last)
		}
		last = off
	}
}

func TestSceneRisingSpritesAppearAboveTheSetting(t *testing.T) {
	sim := NewSceneSim(testScene(riseLayer()), 5)
	sim.Resize(testArea())
	seen := false
	for range 30 * 20 {
		sim.Step(1.0 / 30)
		for _, r := range paintedRects(sim) {
			if seen = true; r.y+r.h/2 > 170-sceneRiseLow+1 {
				t.Fatalf("%+v rises in front of what stands on the ledge", r)
			}
		}
	}
	if !seen {
		t.Fatal("nothing ever rose")
	}
}

func TestSceneSleepsBetweenBursts(t *testing.T) {
	sim := NewSceneSim(testScene(burstLayer(1, 5*time.Second, 8*time.Second)), 5)
	sim.Resize(testArea())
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
	still := NewSceneSim(testScene(stillLayer(SceneLedge, 2, 0, SceneAnchor{From: SceneCenter})), 1)
	still.Resize(testArea())
	if stillCells(still, 1) == 0 || still.NextWake() < time.Minute {
		t.Fatal("a still layer without sway or lamps is painted once and needs no frames")
	}
}

func TestSceneResizeKeepsParticlesAndSeedIsDeterministic(t *testing.T) {
	a, b := NewSceneSim(testScene(snowLayer(0)), 9), NewSceneSim(testScene(snowLayer(0)), 9)
	for _, sim := range []*SceneSim{a, b} {
		sim.Resize(testArea())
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
	a.Resize(SceneArea{W: 800, H: 85, Ledge0: 40, Ledge1: 760})
	if after := a.flakes[0]; after.x != before.x*2 || after.y != before.y/2 {
		t.Fatalf("resize restarted the scene: %+v -> %+v", before, after)
	}
}

func TestSceneLampsAreGroupedWholeAndApart(t *testing.T) {
	inks := []SceneInk{{Light: color.NRGBA{R: 200, A: 255}}, {Light: color.NRGBA{G: 200, A: 200}, Twinkle: true}}
	// 十盏 2×2 的灯排成一行，每盏占两行，中间隔一格。
	sp := SceneSprite{W: 30, H: 4, Runs: []SceneRun{{W: 30}}, Glow: -1}
	for y := 1; y <= 2; y++ {
		for i := range 10 {
			sp.Runs = append(sp.Runs, SceneRun{X: 3 * i, Y: y, W: 2, Ink: 1})
		}
	}
	sc := NewScene(inks, []SceneSprite{sp}, nil, 0)
	groupOf := map[image.Point]int{}
	for i, g := range sc.Sprites[0].lamps {
		for _, c := range g.cells {
			if !image.Pt(c.x, c.y).In(image.Rect(g.x, g.y, g.x+g.from.Dx(), g.y+g.from.Dy())) {
				t.Fatalf("cell %+v lies outside its group %+v", c, g.from)
			}
			if !c.halo {
				groupOf[image.Pt(c.x, c.y)] = i + 1
			}
		}
	}
	for i := range 10 {
		own := groupOf[image.Pt(3*i, 1)]
		for _, at := range []image.Point{{X: 3*i + 1, Y: 1}, {X: 3 * i, Y: 2}, {X: 3*i + 1, Y: 2}} {
			if own == 0 || groupOf[at] != own {
				t.Fatalf("lamp %d is split between groups", i)
			}
		}
		if i > 0 && own == groupOf[image.Pt(3*i-3, 1)] {
			t.Fatalf("lamps %d and %d twinkle together", i-1, i)
		}
	}

	sheet, seen := sc.Sheet(0), map[uint8]int{}
	for i := 0; i < len(sheet.Pix); i += 4 {
		seen[sheet.Pix[i+3]]++
	}
	// 小图自己那份 40 格灯，各组合起来又是 40 格，外面一圈光晕是 200×0.15。
	if seen[255] != 30 || seen[200] != 80 || seen[30] < 40 || len(seen) != 4 {
		t.Fatalf("sheet alphas = %v", seen)
	}
}

func TestSceneSheetPiecesDoNotOverlap(t *testing.T) {
	inks := []SceneInk{{Light: color.NRGBA{A: 255}}, {Light: color.NRGBA{A: 255}, Twinkle: true}}
	var sprites []SceneSprite
	for i := range 32 {
		sp := SceneSprite{W: 96 - i, H: 40 + i, Glow: -1}
		for y := range sp.H {
			sp.Runs = append(sp.Runs, SceneRun{X: y % 7, Y: y, W: 3, Ink: (y / 4) % 2})
		}
		sprites = append(sprites, sp)
	}
	sc := NewScene(inks, sprites, nil, 0)
	var pieces []image.Rectangle
	for _, sp := range sc.Sprites {
		pieces = append(pieces, sp.from)
		for _, g := range sp.lamps {
			pieces = append(pieces, g.from)
		}
	}
	bounds := sc.Sheet(0).Bounds()
	for i, a := range pieces {
		if !a.In(bounds) {
			t.Fatalf("piece %v lies outside the sheet %v", a, bounds)
		}
		for _, b := range pieces[:i] {
			if a.Inset(-1).Overlaps(b) {
				t.Fatalf("pieces %v and %v touch", a, b)
			}
		}
	}
	if bounds.Dy() > 8192 {
		t.Fatalf("the sheet is %v, too tall for a texture", bounds)
	}
}

func TestSceneSwayingSpritesStayInOnePiece(t *testing.T) {
	anchor := SceneAnchor{From: SceneCenter, Y: 60}
	hung, stood := NewSceneSim(testScene(stillLayer(SceneTop, 2, 3, anchor)), 1), NewSceneSim(testScene(stillLayer(SceneLedge, 2, 3, SceneAnchor{From: SceneCenter})), 1)
	moved := false
	for _, sim := range []*SceneSim{hung, stood} {
		sim.Resize(testArea())
		for range 200 {
			sim.Step(1.0 / 30)
			rects := paintedRects(sim)
			if len(rects) > 16 {
				t.Fatalf("%d pieces for one swaying sprite", len(rects))
			}
			for i, r := range rects[1:] {
				if last := rects[i]; r.y != last.y+last.h || math.Abs(r.x-last.x) > 10.5 {
					t.Fatalf("%+v does not follow %+v", r, last)
				}
			}
			moved = moved || rects[0].x != rects[len(rects)-1].x
		}
	}
	if !moved {
		t.Fatal("nothing swayed")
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
