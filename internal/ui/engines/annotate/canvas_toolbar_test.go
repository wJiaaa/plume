// canvas_toolbar_test.go 覆盖 annotate.BuildCanvasWithOptions、CanvasOptions.Viewport 与 ToolbarConfig 边界及 Watch 版本更新无碰撞。
package annotate

import (
	"image"
	"image/color"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestAnnotateSpecsBoundaries(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 120, 90))
	for y := 0; y < 90; y++ {
		for x := 0; x < 120; x++ {
			src.SetNRGBA(x, y, color.NRGBA{R: 40, G: 80, B: 140, A: 255})
		}
	}
	bmp := ui.NewBitmap(src)
	doc := NewDocument(120, 90)
	doc.SetActiveTool(ToolRect)
	st := &CanvasState{}

	vpSig := ui.NewSignal(ViewportMapping{
		ImgRect: ui.Rect{X: 10, Y: 10, W: 120, H: 90},
		Scale:   1,
	})
	sideSig := ui.NewSignal(BubbleAbove)
	vwSig := ui.NewSignal(float32(640))
	barLeftSig := ui.NewSignal(float32(40))
	confirmDisSig := ui.NewSignal(false)
	grabbingSig := ui.NewSignal(false)

	phSig := ui.NewSignal("输入")
	var confirmClicks int
	tt := ui.NewTester(func() {
		ui.Box().Key("t3-ann-root").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildCanvasWithOptions("t3-cv-dyn", bmp, doc, st, phSig.Get, CanvasOptions{
				SrcImg:   src,
				Viewport: vpSig.Get,
			})
			BuildCanvasWithOptions("t3-cv-nil", bmp, doc, &CanvasState{}, nil, CanvasOptions{
				SrcImg: src,
			})
			ui.Box().Key("t3-tb-dyn-wrap").Style(s.Position(s.Absolute), s.Left(40), s.Top(160)).Children(func() {
				BuildFloatingToolbar("t3-tb-dyn", doc, ToolbarConfig{
					Labels:          ToolbarLabels{Confirm: "确认标注", Cancel: "取消"},
					BubbleSide:      sideSig.Get,
					ViewportW:       vwSig.Get,
					BarLeft:         barLeftSig.Get,
					ConfirmDisabled: confirmDisSig.Get,
					Grabbing:        grabbingSig.Get,
					OnConfirm:       func() { confirmClicks++ },
					OnCancel:        func() {},
				})
			})
			ui.Box().Key("t3-tb-nil-wrap").Style(s.Position(s.Absolute), s.Left(40), s.Top(260)).Children(func() {
				BuildFloatingToolbar("t3-tb-nil", doc, ToolbarConfig{
					Labels:    ToolbarLabels{Confirm: "默认确认"},
					OnConfirm: func() {},
				})
			})
		})
	}, 640, 360)
	defer tt.Close()
	tt.Frame()

	if err := tt.Click("确认标注"); err != nil || confirmClicks != 1 {
		t.Fatalf("ConfirmDisabled=false 时点击确认应触发回调: err=%v clicks=%d", err, confirmClicks)
	}

	// 热更新全部字段：禁用确认、翻转气泡方向、更新视口、占位文案与拖拽态
	phSig.Set("Type annotation")
	vpSig.Set(ViewportMapping{ImgRect: ui.Rect{X: 20, Y: 20, W: 240, H: 180}, Scale: 2})
	sideSig.Set(BubbleBelow)
	vwSig.Set(0)
	barLeftSig.Set(0)
	confirmDisSig.Set(true)
	grabbingSig.Set(true)
	tt.Frame()

	_ = tt.Click("确认标注")
	if confirmClicks != 1 {
		t.Fatalf("ConfirmDisabled 热更新为 true 后点击确认应被阻断，clicks=%d", confirmClicks)
	}
	if n, ok := tt.AccessByRole(ui.RoleButton, "确认标注"); !ok || !n.Disabled {
		t.Fatalf("ConfirmDisabled=true 后按钮应具 Disabled 无障碍状态: ok=%v node=%+v", ok, n)
	}

	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("Untracked: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("OwnedWrites: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("StaticEffects: %v", got)
	}
}

func TestCanvasWatchNoXORCollisionOnTextSelect(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 120, 80))
	for y := range 80 {
		for x := range 120 {
			img.SetNRGBA(x, y, color.NRGBA{R: 30, G: 30, B: 30, A: 255})
		}
	}
	bmp := ui.NewBitmap(img)
	doc := NewDocument(120, 80)
	st := &CanvasState{}

	phSig := ui.NewSignal("Type...")
	tt := ui.NewTester(func() {
		BuildCanvasWithOptions("canvas-watch", bmp, doc, st, phSig.Get, CanvasOptions{ShowMosaic: true})
	}, 240, 160)
	defer tt.Close()
	tt.Frame()

	// 制造旧异或公式会碰撞的状态：docRev 增 2、stRev 增 1（2 ^ (1<<1) == 0）。
	txt := doc.AddItem(Item{Kind: ToolText, Start: Point{X: 10, Y: 10}, Text: "", TextWidth: 100, FontSize: 16})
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
	// 验证响应式占位文案直传 MyGo Placeholder 并在切换语言/信号后零重建热更新。
	if _, ok := tt.AccessByRole(ui.RoleTextField, "Type..."); !ok {
		t.Fatalf("expected initial reactive placeholder 'Type...' on RoleTextField")
	}
	textElBefore := st.TextEl
	phSig.Set("请输入标注")
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleTextField, "请输入标注"); !ok {
		t.Fatalf("expected updated reactive placeholder '请输入标注' on RoleTextField")
	}
	if st.TextEl != textElBefore {
		t.Fatalf("updating reactive placeholder must not rebuild inline TextArea element")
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
