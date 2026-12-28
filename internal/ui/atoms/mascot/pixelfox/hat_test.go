// hat_test.go 验证小帽从头顶落下扣好、所有动作里都跟着头走且不出画布、减弱动态效果时直接戴着、颜色随主题。

package pixelfox

import (
	"image/color"
	"testing"
)

// testHat 是一顶实心帽，高度取插件契约允许的上限 16 格。
func testHat() *Hat {
	h := &Hat{W: 21, H: 16, Cells: make([]byte, 21*16), Inks: []HatInk{{Light: color.RGBA{R: 1, A: 255}, Dark: color.RGBA{B: 1, A: 255}}}}
	for i := range h.Cells {
		h.Cells[i] = 1
	}
	return h
}

// hatCells 返回画布里属于帽子的格子数和它们最低的一行。
func hatCells(c *Controller) (n, low int) {
	for i, v := range c.Grid().Cells {
		if v >= hatInkBase {
			n, low = n+1, i/GridWidth
		}
	}
	return n, low
}

func TestHatDropsOntoTheHead(t *testing.T) {
	c := NewController(WithSeed(7))
	c.WearHat(testHat())
	if !c.NeedsContinuousFrame() {
		t.Fatal("a falling hat needs frames")
	}
	last := c.grid.hatLift
	if last < 10 {
		t.Fatalf("the hat starts only %d rows above the head", last)
	}
	for range 60 {
		sign := c.VisualSignature()
		c.Step(1.0 / 60)
		lift := c.grid.hatLift
		if lift > last {
			t.Fatalf("the hat went back up from %d to %d rows above the head", last, lift)
		}
		if lift != last && c.VisualSignature() == sign {
			t.Fatal("a moved hat must change the picture signature")
		}
		last = lift
	}
	if last != 0 {
		t.Fatalf("the hat still hovers %d rows above the head", last)
	}
	// 帽檐正下方紧挨着头，中间不露缝。
	_, low := hatCells(c)
	if below := c.Grid().Cells[(low+1)*GridWidth+GridCenterX]; below == 0 || below >= hatInkBase {
		t.Fatalf("nothing right under the brim, cell = %#x", below)
	}

	c.WearHat(nil)
	if n, _ := hatCells(c); n != 0 {
		t.Fatalf("%d hat cells left after taking it off", n)
	}
}

func TestHatStaysOnDuringEveryAction(t *testing.T) {
	lay := DefaultLayout()
	lay.CompX, lay.CompY, lay.CompW = 0, 300, 1000
	lay.LeftClearance, lay.SafeMinX = 900, 0
	// 首页给狐狸留的画布高出输入框 88 格。
	top := lay.CompY - 88*DefaultCellSize
	for _, name := range ActionNames() {
		c := NewController(WithLayout(lay), WithSeed(7))
		c.WearHat(testHat())
		for range 60 {
			c.Step(1.0 / 60)
		}
		if !c.Play(name) {
			t.Fatalf("Play(%q) refused", name)
		}
		full, _ := hatCells(c)
		for i := range int((actionTable[name].dur + 1) * 60) {
			c.Step(1.0 / 60)
			// 钻进输入框时整只都看不见，不必再数。
			if _, _, h := c.Pos(); h < 0 {
				continue
			}
			if n, _ := hatCells(c); n < full*3/4 {
				t.Fatalf("%s frame %d: only %d of %d hat cells left", name, i, n, full)
			}
			if _, minY, _, _, ok := c.PixelBounds(); ok && minY < top {
				t.Fatalf("%s frame %d: %.1f above the canvas", name, i, top-minY)
			}
		}
	}
}

func TestHatIsSimplyWornWithReducedMotion(t *testing.T) {
	c := NewController(WithSeed(7))
	c.SetReducedMotion(true)
	c.WearHat(testHat())
	n, low := hatCells(c)
	c.Step(1)
	if after, end := hatCells(c); n == 0 || after != n || end != low || c.NeedsContinuousFrame() {
		t.Fatalf("hat moved with reduced motion: %d cells to row %d, then %d to %d", n, low, after, end)
	}
}

func TestHatInkFollowsTheThemeAndBadHatsAreIgnored(t *testing.T) {
	h := testHat()
	for dark, want := range map[bool]color.RGBA{false: h.Inks[0].Light, true: h.Inks[0].Dark} {
		if got, ok := h.color(hatInkBase+1, dark); !ok || got != want {
			t.Errorf("dark=%v: %v, %v", dark, got, ok)
		}
	}
	c := NewController(WithSeed(7))
	c.WearHat(&Hat{W: 3, H: 3, Cells: []byte{1}, Inks: h.Inks})
	if n, _ := hatCells(c); n != 0 || c.NeedsContinuousFrame() {
		t.Fatal("a hat whose cells do not match its size must be ignored")
	}
}
