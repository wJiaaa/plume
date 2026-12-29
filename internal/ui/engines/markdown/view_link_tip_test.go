package markdown

import (
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func hoverForTooltip(tt *ui.Tester, target ui.Rect) {
	tt.MoveTo(ui.Point{X: target.X + target.W/2, Y: target.Y + target.H/2})
	for range 8 {
		tt.Advance(100 * time.Millisecond)
		tt.Frame()
	}
}

func TestLinkTooltipDefaultsBelowAndAvoidsFileActionBar(t *testing.T) {
	t.Run("plain web link shows tooltip below", func(t *testing.T) {
		tt := ui.NewTester(func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(60, 20)).Children(func() {
				View("Visit [Go](https://go.dev).", nil)
			})
		}, 400, 200)
		link, ok := tt.AccessByRole(ui.RoleLink, "Go")
		if !ok {
			t.Fatal("Go link not found")
		}
		hoverForTooltip(tt, link.Bounds)
		tip, ok := tt.Find("https://go.dev")
		if !ok {
			t.Fatalf("web link tooltip not shown; texts=%q", tt.Texts())
		}
		if tip.Y < link.Bounds.Y+link.Bounds.H {
			t.Fatalf("web link tooltip should sit below link: link=%+v tip=%+v", link.Bounds, tip)
		}
		assertCleanTester(t, tt)
	})

	t.Run("file action bar below flips tooltip above when top room suffices", func(t *testing.T) {
		o := &Options{
			FileLink: func(dest, label string) (FileLink, bool) {
				return FileLink{
					Label:   "README.md",
					Tooltip: "internal/ui/README.md",
					Actions: []FileLinkAction{{Label: "Open"}},
				}, true
			},
			FileActionBar: func(_ ui.Element, _ []FileLinkAction, _ int, _ float32) FileActionPlacement {
				return FileActionPlacement{Below: true, Clearance: 32}
			},
		}
		tt := ui.NewTester(func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(70, 20)).Children(func() {
				View("[README.md](internal/ui/README.md)", o)
			})
		}, 400, 220)
		link, ok := tt.AccessByRole(ui.RoleLink, "README.md")
		if !ok {
			t.Fatal("file link not found")
		}
		hoverForTooltip(tt, link.Bounds)
		tip, ok := tt.Find("internal/ui/README.md")
		if !ok {
			t.Fatalf("file tooltip not shown; texts=%q", tt.Texts())
		}
		if tip.Y+tip.H > link.Bounds.Y {
			t.Fatalf("tooltip should flip above link when action bar is below and top room suffices: link=%+v tip=%+v", link.Bounds, tip)
		}
		assertCleanTester(t, tt)
	})

	t.Run("file action bar above near bottom edge lifts tooltip clear of bar", func(t *testing.T) {
		const barClearance float32 = 32
		o := &Options{
			FileLink: func(dest, label string) (FileLink, bool) {
				return FileLink{
					Label:   "README.md",
					Tooltip: "internal/ui/README.md",
					Actions: []FileLinkAction{{Label: "Open"}},
				}, true
			},
			FileActionBar: func(_ ui.Element, _ []FileLinkAction, _ int, _ float32) FileActionPlacement {
				return FileActionPlacement{Below: false, Clearance: barClearance}
			},
		}
		tt := ui.NewTester(func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(132, 20, 0, 20)).Children(func() {
				View("[README.md](internal/ui/README.md)", o)
			})
		}, 400, 160)
		link, ok := tt.AccessByRole(ui.RoleLink, "README.md")
		if !ok {
			t.Fatal("file link not found")
		}
		hoverForTooltip(tt, link.Bounds)
		tip, ok := tt.Find("internal/ui/README.md")
		if !ok {
			t.Fatalf("file tooltip not shown; texts=%q", tt.Texts())
		}
		if tip.Y+tip.H > link.Bounds.Y-barClearance {
			t.Fatalf("tooltip should stay clear above action bar near bottom edge: link=%+v tip=%+v", link.Bounds, tip)
		}
		assertCleanTester(t, tt)
	})

	t.Run("wrapped plain web link aligns tooltip to hovered second line fragment", func(t *testing.T) {
		tt := ui.NewTester(func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(50, 20)).Children(func() {
				View(wrappedLinkText, nil)
			})
		}, 380, 220)
		link, ok := tt.AccessByRole(ui.RoleLink, wrappedLinkLabel)
		if !ok {
			t.Fatal("wrapped web link not found")
		}
		if link.Bounds.H < 30 {
			t.Fatalf("expected wrapped web link, got bounds=%+v", link.Bounds)
		}
		hoverX := link.Bounds.X + 20
		hoverY := link.Bounds.Y + link.Bounds.H*0.75
		tt.MoveTo(ui.Point{X: hoverX, Y: hoverY})
		for range 8 {
			tt.Advance(100 * time.Millisecond)
			tt.Frame()
		}
		tip, ok := tt.AccessByRole(ui.RoleTooltip, "")
		if !ok {
			t.Fatalf("wrapped web link tooltip not shown; texts=%q", tt.Texts())
		}
		if tip.Bounds.Y < link.Bounds.Y+link.Bounds.H {
			t.Fatalf("tooltip should sit below second line: link=%+v tip=%+v", link.Bounds, tip.Bounds)
		}
		if tip.Bounds.X > hoverX+20 {
			t.Fatalf("tooltip drifted away from left-side second-line fragment: hoverX=%v tip=%+v link=%+v", hoverX, tip.Bounds, link.Bounds)
		}
		assertCleanTester(t, tt)
	})

	t.Run("wrapped link tooltip stays pinned at open pointer and leaves outer OnPointerMove unblocked", func(t *testing.T) {
		outerMoves := 0
		tt := ui.NewTester(func() {
			wrap := ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(50, 20))
			wrap.OnPointerMove(func(_, _ float32) { outerMoves++ })
			wrap.Children(func() {
				View(wrappedLinkText, nil)
			})
		}, 380, 220)
		defer tt.Close()

		link, ok := tt.AccessByRole(ui.RoleLink, wrappedLinkLabel)
		if !ok || link.Bounds.H < 30 {
			t.Fatalf("expected wrapped web link, ok=%v bounds=%+v", ok, link.Bounds)
		}
		hoverX := link.Bounds.X + 20
		hoverY := link.Bounds.Y + link.Bounds.H*0.75
		tt.MoveTo(ui.Point{X: hoverX, Y: hoverY})
		for range 8 {
			tt.Advance(100 * time.Millisecond)
			tt.Frame()
		}
		tipBefore, ok := tt.AccessByRole(ui.RoleTooltip, "")
		if !ok {
			t.Fatalf("wrapped link tooltip not shown; texts=%q", tt.Texts())
		}

		// 提示展示期间继续在链接上移动鼠标：提示保持静止不漂移，且外层容器持续收到指针移动事件。
		outerMoves = 0
		tt.MoveTo(ui.Point{X: hoverX + 40, Y: hoverY})
		tt.Frame()
		tipAfter, ok := tt.AccessByRole(ui.RoleTooltip, "")
		if !ok {
			t.Fatal("tooltip disappeared while moving within wrapped link")
		}
		if tipAfter.Bounds != tipBefore.Bounds {
			t.Fatalf("wrapped link tooltip moved while reading: before=%+v after=%+v", tipBefore.Bounds, tipAfter.Bounds)
		}
		if outerMoves == 0 {
			t.Fatalf("wrapped link tooltip probe blocked outer OnPointerMove")
		}
		assertCleanTester(t, tt)
	})
}

const wrappedLinkLabel = "very-long-wrapped-guide-link-name"
const wrappedLinkText = "Prefix text pushing link to wrap across lines: [" + wrappedLinkLabel + "](https://go.dev/doc)"

func TestLinkPointerAfterReflow(t *testing.T) {
	moves := 0
	source := ui.NewSignal(wrappedLinkText)
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(50, 20)).
			OnPointerMove(func(_, _ float32) { moves++ }).Children(func() { View(source, nil) })
	}, 380, 220)
	defer tt.Close()
	for i := range 3 {
		tt.Resize(380, 220)
		link, ok := tt.AccessByRole(ui.RoleLink, wrappedLinkLabel)
		if !ok || link.Bounds.H < 30 {
			t.Fatalf("第 %d 次未折行 %+v", i+1, link.Bounds)
		}
		point := ui.Point{X: link.Bounds.X + 20, Y: link.Bounds.Y + link.Bounds.H*0.75}
		tt.MoveTo(point)
		tt.Advance(time.Second)
		tip, ok := tt.AccessByRole(ui.RoleTooltip, "")
		if !ok || tip.Bounds.Y < link.Bounds.Y+link.Bounds.H || tip.Bounds.X > point.X+20 {
			t.Fatalf("第 %d 次提示未对齐到第二行，链接 %+v，提示 %+v", i+1, link.Bounds, tip.Bounds)
		}
		tt.MoveTo(ui.Point{})
		tt.Resize(1000, 220)
		link, ok = tt.AccessByRole(ui.RoleLink, wrappedLinkLabel)
		if !ok || link.Bounds.H >= 30 {
			t.Fatalf("第 %d 次未恢复单行 %+v", i+1, link.Bounds)
		}
		moves = 0
		tt.MoveTo(link.Bounds.Center())
		if moves == 0 {
			t.Fatalf("第 %d 次恢复单行后父层未收到指针移动", i+1)
		}
		tt.MoveTo(ui.Point{})
		if i == 1 {
			source.Set("Plain text")
			tt.Frame()
			source.Set(wrappedLinkText)
			tt.Frame()
		}
	}
	assertCleanTester(t, tt)
}

func TestWrappedLinkFocusAndSelection(t *testing.T) {
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(50, 20)).Children(func() {
			View(wrappedLinkText, nil)
		})
	}, 380, 220)
	defer tt.Close()
	link, ok := tt.AccessByRole(ui.RoleLink, wrappedLinkLabel)
	if !ok || link.Bounds.H < 30 {
		t.Fatal("未找到折行链接")
	}
	point := ui.Point{X: link.Bounds.X + 20, Y: link.Bounds.Y + link.Bounds.H*0.75}
	tt.MoveTo(point)
	tt.Key(0, ui.KeyTab)
	tt.Advance(time.Second)
	tt.Frame()
	tip, ok := tt.AccessByRole(ui.RoleTooltip, "")
	if !ok || tip.Bounds.Y >= link.Bounds.Y+link.Bounds.H {
		t.Fatalf("键盘聚焦时提示应对齐到第一行，链接 %+v，提示 %+v", link.Bounds, tip.Bounds)
	}
	tt.Key(0, ui.KeyEnter)
	if urls := tt.OpenedURLs(); len(urls) != 1 || urls[0] != "https://go.dev/doc" {
		t.Fatalf("键盘打开链接 %q", urls)
	}
	tt.Drag(point, ui.Point{X: point.X + 90, Y: point.Y})
	tt.Command("copy")
	if tt.Clipboard() == "" || len(tt.OpenedURLs()) != 1 {
		t.Fatalf("从链接拖选后复制到 %q，打开链接 %q", tt.Clipboard(), tt.OpenedURLs())
	}
	assertCleanTester(t, tt)
}

func TestWrappedLinkPreservesParentClick(t *testing.T) {
	clicked := 0
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(50, 20)).
			OnClick(func() { clicked++ }).Children(func() { View(wrappedLinkText, &Options{ShareSelection: true}) })
	}, 380, 220)
	defer tt.Close()
	link, ok := tt.AccessByRole(ui.RoleLink, wrappedLinkLabel)
	if !ok || link.Bounds.H < 30 {
		t.Fatal("未找到折行链接")
	}
	tt.ClickAt(ui.Point{X: link.Bounds.X + 20, Y: link.Bounds.Y + link.Bounds.H*0.25})
	if clicked != 1 || len(tt.OpenedURLs()) != 0 {
		t.Fatalf("无选区的正文点击应到达父层，点击 %d 次，打开链接 %q", clicked, tt.OpenedURLs())
	}
	tt.ClickAt(ui.Point{X: link.Bounds.X + 20, Y: link.Bounds.Y + link.Bounds.H*0.75})
	if clicked != 1 || len(tt.OpenedURLs()) != 1 {
		t.Fatalf("链接应只打开一次，父层点击 %d 次，打开链接 %q", clicked, tt.OpenedURLs())
	}
	assertCleanTester(t, tt)
}

func TestWrappedLinkTooltipAfterScroll(t *testing.T) {
	tt := ui.NewTester(func() {
		ui.ScrollView().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(50, 20), style.Height(600)).Children(func() {
				View(wrappedLinkText, nil)
			})
		})
	}, 380, 220)
	defer tt.Close()
	link, ok := tt.AccessByRole(ui.RoleLink, wrappedLinkLabel)
	if !ok || link.Bounds.H < 30 {
		t.Fatal("未找到折行链接")
	}
	point := ui.Point{X: link.Bounds.X + 20, Y: link.Bounds.Y + link.Bounds.H*0.75}
	tt.MoveTo(point)
	tt.Advance(time.Second)
	if _, ok := tt.AccessByRole(ui.RoleTooltip, ""); !ok {
		t.Fatal("滚动前未显示提示")
	}
	tt.Scroll(point, 0, 25)
	tt.Advance(time.Second)
	if _, ok := tt.AccessByRole(ui.RoleTooltip, ""); ok {
		t.Fatal("滚动后旧提示仍可见")
	}
	moved, ok := tt.AccessByRole(ui.RoleLink, wrappedLinkLabel)
	if !ok || moved.Bounds.Y >= link.Bounds.Y {
		t.Fatalf("滚动后链接未上移 %+v", moved.Bounds)
	}
	point.Y = moved.Bounds.Y + moved.Bounds.H*0.75
	tt.MoveTo(point)
	tt.Advance(time.Second)
	tip, ok := tt.AccessByRole(ui.RoleTooltip, "")
	if !ok || tip.Bounds.Y < moved.Bounds.Y+moved.Bounds.H || tip.Bounds.Y >= link.Bounds.Y+link.Bounds.H {
		t.Fatalf("滚动后未对齐到新位置，链接 %+v，提示 %+v", moved.Bounds, tip.Bounds)
	}
	assertCleanTester(t, tt)
}

func TestLinkIconTooltipDismissesOnLeaveEscapeAndUnmount(t *testing.T) {
	const tipText = "docs/guide/spec.md\narchive/v1/guide/spec.md"
	mounted := ui.NewSignal(true)
	var iconRect ui.Rect
	o := &Options{
		LinkIcon: func(dest string, size float32) (InlineObject, bool) {
			return InlineObject{
				Width: 18, Height: 12, Depth: 2,
				Draw: func(_ *ui.Painter, r ui.Rect) { iconRect = r },
			}, true
		},
		FileLink: func(dest, label string) (FileLink, bool) {
			return FileLink{
				Label:   "spec.md",
				Tooltip: tipText,
				Choices: []FileLinkChoice{
					{Label: "a/spec.md", Path: "a/spec.md"},
					{Label: "b/spec.md", Path: "b/spec.md"},
				},
			}, true
		},
	}
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(60, 20)).Children(func() {
			ui.Show(mounted.Get, func() {
				View("[docs/guide/spec.md](docs/guide/spec.md)", o)
			})
		})
	}, 420, 260)
	defer tt.Close()

	tt.Frame()
	link, ok := tt.AccessByRole(ui.RoleLink, "spec.md")
	if !ok {
		t.Fatal("未找到重名文件链接 spec.md")
	}
	if iconRect.W <= 0 || iconRect.H <= 0 {
		t.Fatalf("未绘制文件图标对象，link=%+v icon=%+v", link.Bounds, iconRect)
	}

	// 1. 悬停图标后提示应出现在链接下方，移出指针必须立即消失。
	hoverForTooltip(tt, iconRect)
	tip, ok := tt.Find(tipText)
	if !ok {
		t.Fatalf("悬停文件图标后未显示多候选路径提示，texts=%q", tt.Texts())
	}
	if tip.Y < link.Bounds.Y+link.Bounds.H {
		t.Fatalf("文件图标提示应位于链接下方：link=%+v tip=%+v", link.Bounds, tip)
	}
	tt.MoveTo(ui.Point{X: 4, Y: 4})
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, still := tt.Find(tipText); still {
		t.Fatal("移出文件图标后路径提示未关闭（疑似 TooltipBase 嵌套 AttachTo 泄漏图层）")
	}

	// 2. 再次悬停图标后按 Esc 必须关闭提示。
	hoverForTooltip(tt, iconRect)
	if _, ok := tt.Find(tipText); !ok {
		t.Fatal("再次悬停文件图标未重新弹出提示")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if _, still := tt.Find(tipText); still {
		t.Fatal("按 Esc 后文件图标提示未关闭")
	}

	// 3. 移开重置后再悬停并卸载整棵视图（模拟滚动回收或切换会话），提示必须同步销毁。
	tt.MoveTo(ui.Point{X: 4, Y: 4})
	tt.Frame()
	hoverForTooltip(tt, iconRect)
	if _, ok := tt.Find(tipText); !ok {
		t.Fatal("卸载前悬停文件图标未弹出提示")
	}
	mounted.Set(false)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, still := tt.Find(tipText); still {
		t.Fatal("视图卸载后文件图标提示仍滞留屏幕")
	}
	assertCleanTester(t, tt)
}
