package annotate

import (
	"image"
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestP2CanvasWatchNoXORCollisionOnTextSelect(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 120, 80))
	for y := range 80 {
		for x := range 120 {
			img.SetNRGBA(x, y, color.NRGBA{R: 30, G: 30, B: 30, A: 255})
		}
	}
	bmp := ui.NewBitmap(img)
	doc := NewDocument(120, 80)
	st := &CanvasState{}

	tt := ui.NewTester(func() {
		BuildCanvas("p2-ann", bmp, doc, st, "Type...")
	}, 240, 160)
	defer tt.Close()
	tt.Frame()

	// 制造旧异或公式会碰撞的状态：docRev 增 2、stRev 增 1（2 ^ (1<<1) == 0）。
	txt := doc.AddItem(Item{Kind: ToolText, Start: Point{X: 10, Y: 10}, Text: "hello", TextWidth: 100, FontSize: 16})
	doc.Select(txt.ID) // docRev 累计 +2
	st.PendingTextFocus = true
	st.bump() // stRev +1 -> 旧公式下 (2 ^ (1<<1)) == 0 与初始值 0 碰撞！
	tt.Frame()

	if st.EditingTextID != txt.ID {
		t.Fatalf("Watch must not drop text selection when docRev^(stRev<<1)==0: EditingTextID=%d want=%d", st.EditingTextID, txt.ID)
	}
	if st.PendingTextFocus {
		t.Fatalf("PendingTextFocus should have been consumed by Watch")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("unexpected owned writes: %v", ow)
	}
}
