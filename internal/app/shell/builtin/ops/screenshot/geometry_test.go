package screenshot

import (
	"testing"

	"github.com/egoist/mygo/ui"

	eng "plume/internal/ui/engines/annotate"
)

func TestSelectionHandlesOrderResizeFlipAndMoveClamp(t *testing.T) {
	// 小选区上角手柄优先于边手柄命中
	small := ui.Rect{X: 100, Y: 100, W: 14, H: 14}
	if h := hitSelHandle(small, 102, 102, handleGrabPx); h != HandleNW {
		t.Fatalf("small rect corner must win over edge, got %q", h)
	}

	// 拖过对边自动翻转且不产生负宽高
	orig := ui.Rect{X: 100, Y: 100, W: 80, H: 60}
	flipped := resizeSelectionRect(orig, HandleNW, 240, 220)
	if flipped.X != 180 || flipped.Y != 160 || flipped.W != 60 || flipped.H != 60 {
		t.Fatalf("resize past opposite edge must flip cleanly, got %+v", flipped)
	}

	// 平移触边保持原宽高不缩水
	moved := moveSelectionRect(orig, 2000, -500, 1440, 900)
	if moved.X != 1360 || moved.Y != 0 || moved.W != 80 || moved.H != 60 {
		t.Fatalf("moveSelectionRect must clamp without shrinking: %+v", moved)
	}
}

func TestToolbarPlacementBelowAboveOverAndManualDrag(t *testing.T) {
	const (
		vpW, vpH   float32 = 1440, 900
		barW, barH float32 = 540, 48
		bubbleH    float32 = 48
	)

	// 1. 选区下方空间充足：放下方且右对齐选区右侧，气泡向下展开
	pos := computeToolbarPosition(ui.Rect{X: 200, Y: 100, W: 600, H: 300}, barW, barH, bubbleH, vpW, vpH)
	if pos.BubbleSide != eng.BubbleBelow || pos.X != 260 || pos.Y != 412 {
		t.Fatalf("expected below right-aligned toolbar, got %+v", pos)
	}

	// 2. 选区贴底放不下整摞：自动翻到选区上方，气泡向上展开
	posAbove := computeToolbarPosition(ui.Rect{X: 200, Y: 550, W: 600, H: 300}, barW, barH, bubbleH, vpW, vpH)
	if posAbove.BubbleSide != eng.BubbleAbove || posAbove.Y != 550-barH-toolbarGapPx {
		t.Fatalf("expected flipped-above toolbar, got %+v", posAbove)
	}

	// 3. 整屏选区上下都放不下：叠放在选区内部底边附近，气泡向上展开
	posOver := computeToolbarPosition(ui.Rect{X: 0, Y: 0, W: 1440, H: 900}, barW, barH, bubbleH, vpW, vpH)
	if posOver.BubbleSide != eng.BubbleAbove || posOver.Y != 900-barH-screenMarginPx {
		t.Fatalf("expected over-bottom toolbar for full-screen selection, got %+v", posOver)
	}

	// 4. 手动拖动后解绑选区跟随，但仍随视口边缘钳制
	var st toolbarPlacementState
	st.resolve(ui.Rect{X: 200, Y: 100, W: 600, H: 300}, barW, barH, bubbleH, vpW, vpH)
	st.handleDrag(0, 0, true, false, barW, barH, bubbleH, vpW, vpH)
	st.handleDrag(50, -30, true, false, barW, barH, bubbleH, vpW, vpH)
	st.handleDrag(0, 0, false, false, barW, barH, bubbleH, vpW, vpH)
	if !st.manual {
		t.Fatal("expected toolbar to detach into manual mode after drag")
	}
	afterResize := st.resolve(ui.Rect{X: 10, Y: 10, W: 100, H: 100}, barW, barH, bubbleH, vpW, vpH)
	if afterResize.X != 310 || afterResize.Y != 382 {
		t.Fatalf("manual toolbar should ignore subsequent selection moves, got %+v", afterResize)
	}
}
