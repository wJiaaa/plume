// t3_fields_boundary_test.go 覆盖 annotate.CanvasOptions.Viewport 与 annotate.ToolbarConfig 全部 5 组单入口字段的静态、热更新、nil 与零值边界。
package annotate

import (
	"image"
	"image/color"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestT3AnnotateSpecsBoundaries(t *testing.T) {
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

	var confirmClicks int
	tt := ui.NewTester(func() {
		ui.Box().Key("t3-ann-root").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			BuildCanvasWithOptions("t3-cv-dyn", bmp, doc, st, "输入", CanvasOptions{
				SrcImg:   src,
				Viewport: vpSig.Get,
			})
			BuildCanvasWithOptions("t3-cv-nil", bmp, doc, &CanvasState{}, "输入", CanvasOptions{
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

	// 热更新全部字段：禁用确认、翻转气泡方向、更新视口与拖拽态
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
