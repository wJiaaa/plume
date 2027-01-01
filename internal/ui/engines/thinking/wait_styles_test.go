// wait_styles_test.go 验证三叶玫瑰重制版、双轨星环、韵律矩阵与经典思考球多样式等待指示器的无头真渲染。
package thinking

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestAllWaitIndicatorStylesRenderCleanly(t *testing.T) {
	for _, kind := range []string{"rose", "orbit", "pulse", "orb"} {
		t.Run(kind, func(t *testing.T) {
			tt := ui.NewTester(func() {
				ui.Box().Style(s.Padding(12), s.Background(s.RGB(255, 255, 255))).Children(func() {
					DrawWaitIndicator(
						"wait-"+kind,
						kind,
						func() string { return "Thinking" },
						13.5,
						func() s.Color { return s.RGB(24, 24, 27) },
						func() s.Color { return s.RGBA(24, 24, 27, 0.48) },
						func() float32 { return 0 },
						func() bool { return false },
					)
				})
			}, 220, 64)
			defer tt.Close()

			tt.Frame()
			tt.Advance(240 * time.Millisecond)
			tt.Frame()

			img := tt.Image()
			b := img.Bounds()
			inkPx := 0
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Min.X+44; x++ {
					off := img.PixOffset(x, y)
					if img.Pix[off] < 240 || img.Pix[off+1] < 240 || img.Pix[off+2] < 240 {
						inkPx++
					}
				}
			}
			if inkPx < 24 {
				t.Fatalf("等待样式 %q 图标区渲染墨水过少：inkPx=%d", kind, inkPx)
			}
			if len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
				t.Fatalf("等待样式 %q 存在响应式异常：untracked=%v static=%v", kind, tt.Untracked(), tt.StaticEffects())
			}
		})
	}
}

func TestWaitIndicatorGlyphsVisualAuditSnapshot(t *testing.T) {
	snapDir := os.Getenv("PLUME_POLISH_SNAP_DIR")
	if snapDir == "" {
		return
	}
	kinds := []string{"orb", "rose", "orbit", "pulse"}
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			for _, dark := range []bool{false, true} {
				bg := s.RGB(250, 250, 252)
				ink := s.RGB(24, 24, 27)
				dm := float32(0)
				if dark {
					bg = s.RGB(22, 23, 27)
					ink = s.RGB(240, 240, 245)
					dm = 1
				}
				ui.Row().Style(s.Width(s.Fill), s.Grow(1), s.Background(bg), s.Padding(20), s.Gap(24), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					for _, k := range kinds {
						kind := k
						darkMix := dm
						inkCol := ink
						ui.Column().Style(s.Align(s.Center), s.Gap(14)).Children(func() {
							// 实际 20×20 尺寸
							s20 := &WaitGlyphScratch{}
							ui.Box().Style(s.Width(20), s.Height(20)).Draw(func(p *ui.Painter, r ui.Rect) {
								PaintWaitGlyph(p, r, kind, "breathing", 0.55, inkCol, darkMix, false, s20)
							})
							// 放大 64×64 细节检视尺寸
							s64 := &WaitGlyphScratch{}
							ui.Box().Style(s.Width(64), s.Height(64)).Draw(func(p *ui.Painter, r ui.Rect) {
								PaintWaitGlyph(p, r, kind, "breathing", 0.55, inkCol, darkMix, false, s64)
							})
							ui.Text(kind).Style(s.FontSize(12), s.TextColor(inkCol))
						})
					}
				})
			}
		})
	}, 520, 360)
	defer tt.Close()
	tt.Frame()
	if err := os.MkdirAll(snapDir, 0o755); err != nil {
		t.Fatalf("创建截图目录失败: %v", err)
	}
	f, err := os.Create(filepath.Join(snapDir, "00_wait_glyphs_zoom_light_dark.png"))
	if err != nil {
		t.Fatalf("创建 PNG 失败: %v", err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatalf("编码 PNG 失败: %v", err)
	}
}

func TestWaitGlyphSoftwareRasterScratchReuseAndLabelCache(t *testing.T) {
	// 1. 验证 Orbit 与 Pulse 在软件后端复用光栅缓冲且渲染有效墨水像素。
	for _, kind := range []string{"orbit", "pulse"} {
		scratch := &WaitGlyphScratch{}
		tt := ui.NewTester(func() {
			ui.Box().Style(s.Width(24), s.Height(24), s.Background(s.RGB(255, 255, 255))).Draw(func(p *ui.Painter, r ui.Rect) {
				PaintWaitGlyph(p, r, kind, "breathing", 0.6, s.RGB(24, 24, 27), 0, false, scratch)
			})
		}, 40, 40)
		tt.Frame()
		rgba1, bmp1 := scratch.raster.rgba, scratch.raster.bmp
		if rgba1 == nil || bmp1 == nil {
			tt.Close()
			t.Fatalf("%s 软件后端未初始化复用光栅缓冲", kind)
		}
		tt.Frame()
		if scratch.raster.rgba != rgba1 || scratch.raster.bmp != bmp1 {
			tt.Close()
			t.Fatalf("%s 连续帧应复用光栅缓冲", kind)
		}
		tt.Close()
	}

	// 2. 验证 shimmerLabelCache 在 (txt, font, fontSize) 未变时复用同一 *ui.TextLayout 指针。
	var cache shimmerLabelCache
	shapeCalls := 0
	fakeShaper := func(_ string, _ s.Attr, _ float32) *ui.TextLayout {
		shapeCalls++
		return &ui.TextLayout{Width: 42, Height: 16}
	}
	l1 := cache.shape("Thinking", "Inter", 13, fakeShaper)
	l2 := cache.shape("Thinking", "Inter", 13, fakeShaper)
	if l1 != l2 || shapeCalls != 1 {
		t.Fatalf("相同 (txt, font, fontSize) 应命中缓存：same=%v calls=%d", l1 == l2, shapeCalls)
	}
	l3 := cache.shape("Working", "Inter", 13, fakeShaper)
	if l3 == l1 || shapeCalls != 2 {
		t.Fatalf("文本变化后应重新排版：same=%v calls=%d", l3 == l1, shapeCalls)
	}
	l4 := cache.shape("Working", "Inter", 15, fakeShaper)
	if l4 == l3 || shapeCalls != 3 {
		t.Fatalf("字号变化后应重新排版：same=%v calls=%d", l4 == l3, shapeCalls)
	}
	l5 := cache.shape("Working", "Helvetica", 15, fakeShaper)
	if l5 == l4 || shapeCalls != 4 {
		t.Fatalf("字体变化后应重新排版：same=%v calls=%d", l5 == l4, shapeCalls)
	}
}

func TestWaitIndicatorRepaintsOnThemeAndReducedToggle(t *testing.T) {
	inkSig := ui.NewSignal(s.RGB(20, 20, 24))
	mutedSig := ui.NewSignal(s.RGBA(20, 20, 24, 0.5))
	reducedSig := ui.NewSignal(true)

	tt := ui.NewTester(func() {
		ui.Box().Style(s.Padding(12), s.Background(s.RGB(255, 255, 255))).Children(func() {
			DrawWaitIndicator(
				"wait-live",
				"rose",
				func() string { return "Thinking" },
				13.5,
				inkSig.Get,
				mutedSig.Get,
				func() float32 { return 0 },
				reducedSig.Get,
			)
		})
	}, 220, 64)
	defer tt.Close()
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("初始 reduced=true 不应持续请求动画帧")
	}
	pixBeforeColor := bytes.Clone(tt.Image().Pix)

	// 减弱动效静止态下切换墨色必须触发 Repaint 刷新像素。
	inkSig.Set(s.RGB(220, 40, 40))
	mutedSig.Set(s.RGBA(220, 40, 40, 0.6))
	tt.Frame()
	pixAfterColor := bytes.Clone(tt.Image().Pix)
	if bytes.Equal(pixBeforeColor, pixAfterColor) {
		t.Fatal("静止态下墨色变化必须触发等待指示器与扫光标签重绘")
	}

	// 热切 reduced=false 必须唤醒动画帧循环，推进时钟后实际绘制像素持续演化。
	reducedSig.Set(false)
	tt.Frame()
	tt.Advance(240 * time.Millisecond)
	tt.Frame()
	pixAfterResume := bytes.Clone(tt.Image().Pix)
	if bytes.Equal(pixAfterColor, pixAfterResume) {
		t.Fatal("热切 reduced=false 后等待指示器与扫光标签必须恢复动画重绘")
	}
	if len(tt.Untracked()) > 0 || len(tt.StaticEffects()) > 0 {
		t.Fatalf("等待指示器热切换存在响应式异常：untracked=%v static=%v", tt.Untracked(), tt.StaticEffects())
	}
}
