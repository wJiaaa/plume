package backdrop

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"testing"

	"github.com/egoist/mygo/ui"
)

func sampleGradientImage(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			r := uint8(x * 255 / max(1, w-1))
			g := uint8(y * 255 / max(1, h-1))
			b := uint8(((x + y) * 255) / max(1, w+h-2))
			img.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: 255})
		}
	}
	return img
}

func TestAllSevenEffectsAndAnimationPreservation(t *testing.T) {
	// scanlines / grid / none 必须不重采样以保留 GIF 动效
	for _, eff := range []Effect{EffectNone, EffectScanlines, EffectGrid} {
		if !PreservesAnimation(eff) {
			t.Errorf("expected %s to preserve animation", eff)
		}
	}
	for _, eff := range []Effect{EffectDither, EffectASCII, EffectHalftone, EffectHaze} {
		if PreservesAnimation(eff) {
			t.Errorf("expected %s to require offscreen bake", eff)
		}
	}

	src := sampleGradientImage(48, 36)
	for _, eff := range []Effect{EffectNone, EffectDither, EffectASCII, EffectHalftone, EffectScanlines, EffectGrid, EffectHaze} {
		baked := BakeEffect(src, eff)
		if baked == nil {
			t.Fatalf("effect %s returned nil", eff)
		}
		if baked.Bounds().Dx() != 48 || baked.Bounds().Dy() != 36 {
			t.Fatalf("effect %s unexpected size %v", eff, baked.Bounds())
		}
		if !PreservesAnimation(eff) && bytes.Equal(baked.Pix, src.Pix) {
			t.Fatalf("effect %s produced unchanged pixels", eff)
		}
	}
}

func TestGrainIsNeutralMonochrome(t *testing.T) {
	tile := GrainTileImage()
	if tile == nil || tile.Bounds().Dx() != grainTileSize || tile.Bounds().Dy() != grainTileSize {
		t.Fatalf("unexpected grain tile: %v", tile)
	}
	nonZeroAlpha := 0
	for y := range grainTileSize {
		for x := range grainTileSize {
			c := tile.NRGBAAt(x, y)
			if c.R != c.G || c.G != c.B {
				t.Fatalf("grain pixel (%d,%d) has color cast: %+v", x, y, c)
			}
			if c.A > 0 {
				nonZeroAlpha++
			}
		}
	}
	if nonZeroAlpha == 0 {
		t.Fatal("grain tile has no visible noise particles")
	}
}

func TestCachePrepareGIFAndRenderOverlay(t *testing.T) {
	// 构造 2 帧动态 GIF，验证 scanlines / grid 复用原图保留动图源
	pal := color.Palette{color.Black, color.White, color.RGBA{R: 200, G: 60, B: 60, A: 255}}
	f1 := image.NewPaletted(image.Rect(0, 0, 16, 16), pal)
	f2 := image.NewPaletted(image.Rect(0, 0, 16, 16), pal)
	f2.SetColorIndex(4, 4, 2)
	var gifBuf bytes.Buffer
	if err := gif.EncodeAll(&gifBuf, &gif.GIF{
		Image: []*image.Paletted{f1, f2},
		Delay: []int{10, 10},
	}); err != nil {
		t.Fatalf("encode gif: %v", err)
	}

	cache := NewCache(2)
	srcScan, bmpScan, err := cache.Prepare("anim-1", EffectScanlines, gifBuf.Bytes())
	if err != nil || srcScan == nil {
		t.Fatalf("prepare gif scanlines failed: src=%v err=%v", srcScan, err)
	}
	// grid 与 scanlines 共用 raw 缓存键，不重复占槽
	srcGrid, _, err := cache.Prepare("anim-1", EffectGrid, gifBuf.Bytes())
	if err != nil || srcGrid == nil {
		t.Fatalf("prepare gif grid failed: %v", err)
	}
	if cache.Len() != 1 {
		t.Fatalf("expected scanlines/grid to share 1 raw entry, got %d", cache.Len())
	}

	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, sampleGradientImage(32, 32)); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	_, _, err = cache.Prepare("img-2", EffectDither, pngBuf.Bytes())
	if err != nil {
		t.Fatalf("prepare dither: %v", err)
	}
	_, _, err = cache.Prepare("img-3", EffectHaze, pngBuf.Bytes())
	if err != nil {
		t.Fatalf("prepare haze: %v", err)
	}
	if cache.Len() != 2 {
		t.Fatalf("expected LRU cap 2, got %d", cache.Len())
	}

	// 用 ui.NewTester 验证 Cover/Tile + Scanlines/Grid + Grain 完整渲染不 panic
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Box(c.Key("stage")).Size(320, 200).Children(func() {
			BuildBackdropOverlay(c, "bd-cover", srcScan, bmpScan, LayerSpec{
				Key:      "anim-1",
				Fit:      FitCover,
				Strength: 0.24,
				Effect:   EffectScanlines,
				Grain:    true,
			}, 0.5)
			BuildBackdropOverlay(c, "bd-tile", srcScan, bmpScan, LayerSpec{
				Key:      "anim-1",
				Fit:      FitTile,
				Strength: 0.38,
				Effect:   EffectGrid,
				Grain:    true,
			}, 1.0)
		})
	}, 320, 200)
	tester.Frame()
}
