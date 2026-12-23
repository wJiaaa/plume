package screencap

import (
	"image"
	"image/color"
	"testing"
)

func TestWindowPickCropColorSampleAndEncodePNG(t *testing.T) {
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
		{ID: 3, Title: "Tiny", Bounds: image.Rect(0, 0, 10, 10)},
	}

	// Z 序优先命中前景窗口，并跳过尺寸过小的辅助窗。
	w, ok := PickWindowAt(wins, 25, 35)
	if !ok || w.ID != 1 {
		t.Fatalf("expected front window id=1, got ok=%v w=%+v", ok, w)
	}
	wBack, ok := PickWindowAt(wins, 80, 70)
	if !ok || wBack.ID != 2 {
		t.Fatalf("expected back window id=2, got ok=%v w=%+v", ok, wBack)
	}
	if _, ok := PickWindowAt(wins[:3], 5, 5); !ok {
		t.Fatal("expected back window to match (5,5) after skipping tiny window")
	}

	// 像素取色
	r, g, b, hex, ok := SampleColor(img, 25, 35)
	if !ok || r != 0xAB || g != 0xCD || b != 0xEF || hex != "#ABCDEF" {
		t.Fatalf("unexpected sample color: ok=%v %d,%d,%d %q", ok, r, g, b, hex)
	}
	if _, _, _, _, ok := SampleColor(img, -1, 0); ok {
		t.Fatal("out-of-bounds SampleColor must return false")
	}

	// 裁剪与 PNG 编码
	cropped := CropImage(img, image.Rect(20, 30, 40, 50))
	if cropped == nil || cropped.Bounds().Dx() != 20 || cropped.Bounds().Dy() != 20 {
		t.Fatalf("unexpected crop bounds: %v", cropped)
	}
	pngBytes, err := EncodePNG(cropped)
	if err != nil || len(pngBytes) == 0 {
		t.Fatalf("encode png failed: err=%v len=%d", err, len(pngBytes))
	}
}
