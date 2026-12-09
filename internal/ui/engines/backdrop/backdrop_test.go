package backdrop

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"testing"

	s "github.com/egoist/mygo/style"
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
	tester := ui.NewTester(func() {
		ui.Box().Key("stage").Style(s.Width(320), s.Height(200)).Children(func() {
			BuildBackdropOverlay("bd-cover", srcScan, bmpScan, LayerSpec{
				Key:      "anim-1",
				Fit:      FitCover,
				Strength: 0.24,
				Effect:   EffectScanlines,
				Grain:    true,
			}, func() float32 { return 0.5 })
			BuildBackdropOverlay("bd-tile", srcScan, bmpScan, LayerSpec{
				Key:      "anim-1",
				Fit:      FitTile,
				Strength: 0.38,
				Effect:   EffectGrid,
				Grain:    true,
			}, func() float32 { return 1.0 })
		})
	}, 320, 200)
	tester.Frame()
}

func TestTinyBitmapTileGuardPreventsMillionDraws(t *testing.T) {
	// L3-11: 1×1 图平铺在 1920×1080 与超大 16384×16384 视口均须保持瓦片 >= 32px 且总绘制数 <= maxTileDrawCount
	tw, th, total := computeSafeTileSize(1, 1, ui.Rect{W: 1920, H: 1080})
	if tw < minTileSize || th < minTileSize {
		t.Fatalf("1x1 tile must be clamped to >= %.0fpx, got %.1fx%.1f", minTileSize, tw, th)
	}
	if total > maxTileDrawCount {
		t.Fatalf("1920x1080 tile draw count %d exceeds cap %d", total, maxTileDrawCount)
	}
	twBig, thBig, totalBig := computeSafeTileSize(1, 1, ui.Rect{W: 16384, H: 16384})
	if twBig < minTileSize || thBig < minTileSize || totalBig > maxTileDrawCount {
		t.Fatalf("huge viewport tile unsafe: %.1fx%.1f count=%d", twBig, thBig, totalBig)
	}

	// 无头渲染 1×1 PNG FitTile 验证快速完成无卡死
	tiny := image.NewNRGBA(image.Rect(0, 0, 1, 1))
	tiny.SetNRGBA(0, 0, color.NRGBA{R: 120, G: 140, B: 200, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, tiny); err != nil {
		t.Fatalf("encode 1x1 png: %v", err)
	}
	cache := NewCache(2)
	src, bmp, err := cache.Prepare("tiny-1x1", EffectNone, buf.Bytes())
	if err != nil {
		t.Fatalf("prepare 1x1 png: %v", err)
	}
	tester := ui.NewTester(func() {
		ui.Box().Key("stage").Style(s.Width(1280), s.Height(720)).Children(func() {
			BuildBackdropOverlay("bd-tiny-tile", src, bmp, LayerSpec{
				Key:      "tiny-1x1",
				Fit:      FitTile,
				Strength: 0.3,
				Effect:   EffectNone,
			}, func() float32 { return 0 })
		})
	}, 1280, 720)
	tester.Frame()
}
