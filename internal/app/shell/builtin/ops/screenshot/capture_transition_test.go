package screenshot

import (
	"image"
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/infra/locales"
	"plume/internal/infra/platform/screencap"
	eng "plume/internal/ui/engines/annotate"
)

func makeSolidScene(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func TestDragSelectReleaseImmediatelyRendersAnnotateWithoutWhiteFrame(t *testing.T) {
	// 浅色模式下 MyGo c.Root() 默认背景为纯白 #FFFFFF；深蓝底图能立刻暴露任何空帧白屏。
	scene := makeSolidScene(640, 420, color.NRGBA{R: 30, G: 80, B: 160, A: 255})
	app := &state.App{DataDir: t.TempDir()}
	plg := New(app, nil)
	sess := &captureSession{
		res:     &screencap.CaptureResult{Image: scene, Bounds: scene.Bounds(), Scale: 1},
		fullBmp: ui.NewBitmap(scene),
		phase:   phasePick,
	}

	tester := ui.NewTester(func() {
		plg.buildCaptureOverlayView(sess)
	}, 640, 420)
	tester.SetDark(false)
	tester.Frame()

	// 模拟框选拖拽并在松手后不再移动鼠标
	tester.MoveTo(ui.Point{X: 60, Y: 50})
	tester.Press(ui.Point{X: 60, Y: 50}, 0)
	tester.MoveTo(ui.Point{X: 340, Y: 230})
	tester.Release(ui.Point{X: 340, Y: 230})

	if sess.phase != phaseAnnotate {
		t.Fatalf("expected phaseAnnotate immediately after drag release, got %v", sess.phase)
	}
	img := tester.Image()
	inside := img.RGBAAt(180, 140)
	outside := img.RGBAAt(12, 12)
	if inside.R > 60 || inside.B < 140 {
		t.Fatalf("mouse-up frame must render un-dimmed scene inside selection (not white screen), got %+v", inside)
	}
	// 选区外应呈 30% 压暗深蓝（B≈112），绝不能是纯白 (255,255,255)
	if outside.R > 45 || outside.B < 95 || outside.B > 135 {
		t.Fatalf("mouse-up frame must render 30%% dimmed scene outside selection (not white screen), got %+v", outside)
	}
	assertCleanScreenshotSignals(t, tester)
}

func TestPhaseToastRootIsTransparentNotWhiteInLightMode(t *testing.T) {
	scene := makeSolidScene(400, 300, color.NRGBA{R: 40, G: 90, B: 170, A: 255})
	app := &state.App{DataDir: t.TempDir()}
	plg := New(app, nil)
	sess := &captureSession{
		res:     &screencap.CaptureResult{Image: scene, Bounds: scene.Bounds(), Scale: 1},
		fullBmp: ui.NewBitmap(scene),
		phase:   phaseToast,
		toast:   &overlayToast{text: locales.In("zh-Hans").ShotToastColorCopied()},
	}

	tester := ui.NewTester(func() {
		plg.buildCaptureOverlayView(sess)
	}, 400, 300)
	tester.SetDark(false)
	tester.Frame()

	corner := tester.Image().RGBAAt(4, 4)
	if corner.A != 0 {
		t.Fatalf("phaseToast outside center card must stay transparent (A==0), got %+v", corner)
	}
	assertCleanScreenshotSignals(t, tester)
}

func TestEscDeselectInAnnotateDoesNotProduceBlankWhiteFrame(t *testing.T) {
	scene := makeSolidScene(640, 420, color.NRGBA{R: 30, G: 80, B: 160, A: 255})
	app := &state.App{DataDir: t.TempDir()}
	plg := New(app, nil)
	sess := &captureSession{
		res:       &screencap.CaptureResult{Image: scene, Bounds: scene.Bounds(), Scale: 1},
		fullBmp:   ui.NewBitmap(scene),
		selection: image.Rect(60, 50, 340, 230),
	}
	enterAnnotatePhase(sess)
	it := sess.doc.AddItem(eng.Item{Kind: eng.ToolRect, Start: eng.Point{X: 80, Y: 70}, End: eng.Point{X: 160, Y: 140}})
	sess.doc.SelectedID = it.ID

	tester := ui.NewTester(func() {
		plg.buildCaptureOverlayView(sess)
	}, 640, 420)
	tester.SetDark(false)
	tester.Frame()

	tester.Key(0, ui.KeyEscape)
	if sess.doc.SelectedID != 0 {
		t.Fatalf("Esc must deselect active item, got SelectedID=%d", sess.doc.SelectedID)
	}
	inside := tester.Image().RGBAAt(260, 180)
	if inside.R > 60 || inside.B < 140 {
		t.Fatalf("Esc deselect frame must still render backdrop (not white screen), got %+v", inside)
	}
	assertCleanScreenshotSignals(t, tester)
}
