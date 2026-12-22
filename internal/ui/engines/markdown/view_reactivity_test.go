package markdown

import (
	"image"
	"image/color"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestProseDoesNotBlockOuterPointerMoveAndAllowRemoteImagesReactive(t *testing.T) {
	outerMoves := 0
	src := ui.NewSignal("See [Go](https://go.dev) and more text.\n\nPlain prose line without links.")
	var loadCalled atomic.Bool
	o := &Options{
		LoadImage: func(string) (ui.ImageSource, error) {
			loadCalled.Store(true)
			img := image.NewNRGBA(image.Rect(0, 0, 12, 12))
			for y := range 12 {
				for x := range 12 {
					img.SetNRGBA(x, y, color.NRGBA{R: 40, G: 120, B: 220, A: 255})
				}
			}
			return ui.NewBitmap(img), nil
		},
	}

	tt := ui.NewTester(func() {
		wrap := ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(12))
		wrap.OnPointerMove(func(_, _ float32) { outerMoves++ })
		wrap.Children(func() {
			View(src, o)
		})
	}, 360, 240)
	defer tt.Close()

	// 在纯正文段落上移动鼠标时，不得被段落 OnPointerMove 截断，外层容器必须收到移动事件（用于 NativeScroll 右缘唤醒）。
	prose, ok := tt.Find("Plain prose line without links.")
	if !ok {
		t.Fatalf("plain prose not found in texts=%q", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: prose.X + prose.W - 4, Y: prose.Y + 4})
	tt.Frame()
	if outerMoves == 0 {
		t.Fatalf("plain markdown paragraph blocked outer OnPointerMove (expected outerMoves > 0)")
	}

	// 流式追加第二个链接时，前序链接经 ui.For 复用不失活且零 OwnedWrite/StaticEffects。
	src.Set("See [Go](https://go.dev) and [Plume](https://example.com).")
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleLink, "Go"); !ok {
		t.Fatalf("first link missing after streaming append")
	}
	if _, ok := tt.AccessByRole(ui.RoleLink, "Plume"); !ok {
		t.Fatalf("second link missing after streaming append")
	}

	// SetAllowRemoteImages 热切换后，已渲染的 HTTPS 远程图片降级按钮立即切换为图片视图。
	src.Set("![RemotePic](https://example.com/pic.png)")
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, "RemotePic"); !ok {
		t.Fatalf("expected fallback link button when remote images disabled; texts=%q", tt.Texts())
	}
	if loadCalled.Load() {
		t.Fatalf("LoadImage must not run while remote images are disabled")
	}
	o.SetAllowRemoteImages(true)
	deadline := time.After(2 * time.Second)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	gotImg := false
waitImg:
	for {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
		if _, ok := tt.AccessByRole(ui.RoleImage, "RemotePic"); ok && loadCalled.Load() {
			gotImg = true
			break
		}
		select {
		case <-tick.C:
		case <-deadline:
			break waitImg
		}
	}
	if !gotImg {
		t.Fatalf("expected SetAllowRemoteImages(true) to switch fallback button to RoleImage: loadCalled=%v texts=%q", loadCalled.Load(), tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "RemotePic"); ok {
		t.Fatalf("fallback button should unmount after remote images enabled")
	}
	assertCleanTester(t, tt)
}

func TestTableBlockHookFallbackZeroOwnedWrite(t *testing.T) {
	o := &Options{
		BlockKinds: 1 << uint(parser.Table),
		Block:      func(*parser.Document, int) bool { return false },
	}
	tt := ui.NewTester(func() {
		View("| A | B |\n|---|---|\n| 1 | 2 |\n", o)
	}, 360, 200)
	defer tt.Close()

	if !tt.HasText("A") || !tt.HasText("2") {
		t.Fatalf("expected fallback table cells rendered; texts=%q", tt.Texts())
	}
	assertCleanTester(t, tt)
}

func TestMarkdownOptionsThemeBoundaries(t *testing.T) {
	th1 := &Theme{FontSize: 14, Text: style.Hex("#111111"), Link: style.Hex("#0066cc")}
	th2 := &Theme{FontSize: 16, Text: style.Hex("#eeeeee"), Link: style.Hex("#66aaff")}
	thSig := ui.NewSignal(th1)

	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(320), style.Gap(8)).Children(func() {
			View("动态主题正文", &Options{Theme: thSig.Get}).Key("md-theme-dyn")
			View("静态闭包正文", &Options{Theme: func() *Theme { return th1 }}).Key("md-theme-static")
			View("默认主题正文", &Options{}).Key("md-theme-nil")
		})
	}, 360, 200)
	defer tt.Close()
	tt.Frame()

	if !tt.HasText("动态主题正文") || !tt.HasText("静态闭包正文") || !tt.HasText("默认主题正文") {
		t.Fatalf("Markdown 三种 Theme 入口渲染不完整: %v", tt.Texts())
	}

	thSig.Set(th2)
	tt.Frame()
	thSig.Set(nil)
	tt.Frame()
	if !tt.HasText("动态主题正文") {
		t.Fatalf("Theme 热更新及回退 nil 后正文不应丢失: %v", tt.Texts())
	}
	assertCleanTester(t, tt)
}
