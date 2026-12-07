package screencap

import (
	"context"
	"image"
	"image/color"
	"testing"
)

type fakeCapturer struct {
	res  *CaptureResult
	wins []WindowRect
}

func (f fakeCapturer) CaptureScreen(context.Context) (*CaptureResult, error) { return f.res, nil }
func (f fakeCapturer) ListWindows(context.Context) ([]WindowRect, error)     { return f.wins, nil }

func TestFakeCapturerWindowPickCropAndColorSample(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 100, 80))
	for y := range 80 {
		for x := range 100 {
			img.SetNRGBA(x, y, color.NRGBA{R: 16, G: 32, B: 48, A: 255})
		}
	}
	img.SetNRGBA(25, 35, color.NRGBA{R: 0xAB, G: 0xCD, B: 0xEF, A: 255})

	wins := []WindowRect{
		{ID: 1, Title: "Front", Bounds: image.Rect(10, 10, 60, 60)},
		{ID: 2, Title: "Back", Bounds: image.Rect(0, 0, 100, 80)},
	}
	restore := SetCapturerForTest(fakeCapturer{
		res:  &CaptureResult{Image: img, Bounds: img.Bounds(), Scale: 1, Windows: wins},
		wins: wins,
	})
	defer restore()

	got, err := CaptureScreen(context.Background())
	if err != nil || got.Image == nil || len(got.Windows) != 2 {
		t.Fatalf("capture screen failed: got=%+v err=%v", got, err)
	}

	// Z 序优先命中前景窗口
	w, ok := PickWindowAt(got.Windows, 25, 35)
	if !ok || w.ID != 1 {
		t.Fatalf("expected front window id=1, got ok=%v w=%+v", ok, w)
	}
	wBack, ok := PickWindowAt(got.Windows, 80, 70)
	if !ok || wBack.ID != 2 {
		t.Fatalf("expected back window id=2, got ok=%v w=%+v", ok, wBack)
	}

	// 像素取色
	r, g, b, hex, ok := SampleColor(got.Image, 25, 35)
	if !ok || r != 0xAB || g != 0xCD || b != 0xEF || hex != "#ABCDEF" {
		t.Fatalf("unexpected sample color: ok=%v %d,%d,%d %q", ok, r, g, b, hex)
	}

	// 裁剪与 PNG 编码
	cropped := CropImage(got.Image, image.Rect(20, 30, 40, 50))
	if cropped == nil || cropped.Bounds().Dx() != 20 || cropped.Bounds().Dy() != 20 {
		t.Fatalf("unexpected crop bounds: %v", cropped)
	}
	pngBytes, err := EncodePNG(cropped)
	if err != nil || len(pngBytes) == 0 {
		t.Fatalf("encode png failed: err=%v len=%d", err, len(pngBytes))
	}
}

func TestScaleWindowsToPixelsRetinaAlignment(t *testing.T) {
	// L3-14: macOS Retina (逻辑 1440x900 vs 物理 2880x1800) 必须算出 Scale=2.0 并换算窗口矩形为图内像素坐标
	logicalWins := []WindowRect{
		{ID: 10, Title: "Editor", Bounds: image.Rect(100, 50, 700, 550)},
		{ID: 11, Title: "EdgeOverlap", Bounds: image.Rect(-20, 0, 1500, 920)},
	}
	scale, scaled := ScaleWindowsToPixels(logicalWins, 1440, 900, 2880, 1800)
	if scale != 2.0 {
		t.Fatalf("expected Retina scale 2.0, got %v", scale)
	}
	if len(scaled) != 2 {
		t.Fatalf("expected 2 scaled windows, got %d", len(scaled))
	}
	wantFirst := image.Rect(200, 100, 1400, 1100)
	if scaled[0].Bounds != wantFirst {
		t.Fatalf("scaled[0].Bounds = %v, want %v", scaled[0].Bounds, wantFirst)
	}
	wantClamped := image.Rect(0, 0, 2880, 1800)
	if scaled[1].Bounds != wantClamped {
		t.Fatalf("scaled[1].Bounds = %v, want clamped %v", scaled[1].Bounds, wantClamped)
	}
	// 图内物理像素点 (1200, 900) 在逻辑坐标下超出 (700, 550)，但在 Retina 像素坐标下应命中 Editor
	w, ok := PickWindowAt(scaled, 1200, 900)
	if !ok || w.ID != 10 {
		t.Fatalf("expected Retina pixel pick to hit window 10, got ok=%v w=%+v", ok, w)
	}
}

func TestScaleRectAndWindowsToLogicalHighDPI(t *testing.T) {
	// R2-L3-02: Windows 150% DPI (144/96=1.5) 与负坐标副屏下，物理像素 Bounds/Windows 必须准确换算为逻辑 DIPs。
	physBounds := image.Rect(-2880, 0, 2880, 1620)
	gotBounds := scaleRectToLogical(physBounds, 1.5)
	wantBounds := image.Rect(-1920, 0, 1920, 1080)
	if gotBounds != wantBounds {
		t.Fatalf("scaleRectToLogical = %v, want %v", gotBounds, wantBounds)
	}

	physWins := []WindowRect{
		{ID: 1, Title: "LeftApp", Bounds: image.Rect(-2700, 150, -1200, 1050)},
		{ID: 2, Title: "Tiny", Bounds: image.Rect(0, 0, 18, 18)}, // 1.5x -> 12x12 < 16 应过滤
	}
	gotWins := scaleWindowsToLogical(physWins, 1.5)
	if len(gotWins) != 1 {
		t.Fatalf("expected 1 logical window after tiny filter, got %+v", gotWins)
	}
	wantWin := image.Rect(-1800, 100, -800, 700)
	if gotWins[0].Bounds != wantWin {
		t.Fatalf("gotWins[0].Bounds = %v, want %v", gotWins[0].Bounds, wantWin)
	}
}

func TestIsInternalOverlayTitle(t *testing.T) {
	for _, title := range []string{"Plume Screen Capture", "Plume Overlay Toast"} {
		if !isInternalOverlayTitle(title) {
			t.Fatalf("expected internal overlay title %q to be filtered", title)
		}
	}
	for _, title := range []string{"", "Plume", "Plume Pin", "Plume Screenshot", "Editor"} {
		if isInternalOverlayTitle(title) {
			t.Fatalf("unexpected filter for non-overlay title %q", title)
		}
	}
}
