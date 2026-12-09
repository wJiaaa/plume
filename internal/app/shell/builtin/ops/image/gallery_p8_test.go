package image

import (
	"image/color"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/image"
	"plume/internal/ui/tokens/theme"
)

func TestGalleryDetailEditFocusDoesNotSwallowNavigationShortcuts(t *testing.T) {
	dir := t.TempDir()
	bmp1, _ := writeTestMediaPNG(t, dir, "a.png", 160, 100, color.NRGBA{R: 40, G: 110, B: 210, A: 255})
	bmp2, _ := writeTestMediaPNG(t, dir, "b.png", 120, 120, color.NRGBA{R: 210, G: 100, B: 50, A: 255})

	app := &state.App{
		DataDir:  dir,
		Sessions: []session.Summary{{ID: "s1", Title: "视觉画廊"}},
	}
	plg := newGalleryTestPlugin(t, app, &Host{
		MediaThumbBitmapState: func(path string, _ int) (*ui.Bitmap, bool) {
			if path == "b.png" {
				return bmp2, false
			}
			return bmp1, false
		},
		MediaBitmapState: func(path string) (*ui.Bitmap, bool) {
			if path == "b.png" {
				return bmp2, false
			}
			return bmp1, false
		},
	})
	now := time.Now()
	if err := plg.Store().Add(
		domain.Record{ID: "r1", SessionID: "s1", AskText: "图一", Prompt: "p1", Width: 160, Height: 100, MediaPath: "a.png", CreatedAt: now.Add(-time.Minute)},
		domain.Record{ID: "r2", SessionID: "s1", AskText: "图二", Prompt: "p2", Width: 120, Height: 120, MediaPath: "b.png", CreatedAt: now},
	); err != nil {
		t.Fatalf("add records: %v", err)
	}

	m := locales.In("zh-Hans")
	tester := ui.NewTester(func() {
		plg.BuildRailPage(m, galleryRailPageID, 1100, 720)
	}, 1100, 720)
	defer tester.Close()
	tester.SetLocale("zh-Hans")
	tester.Frame()

	// 打开详情层（倒序首图 b.png）。
	if err := tester.Click("图二"); err != nil {
		t.Fatalf("click tile: %v", err)
	}
	tester.Frame()
	if plg.openMedia != "b.png" {
		t.Fatalf("expected b.png opened, got %q", plg.openMedia)
	}

	// 聚焦底部改图输入框并输入文本，验证 ←/→ 光标移动不被 ui.Shortcut 吞键，且不切换图片。
	if err := tester.Click(m.GalleryEditPlaceholder()); err != nil {
		t.Fatalf("focus edit bar: %v", err)
	}
	tester.Frame()
	if !plg.editFocusedSig.Peek() || !plg.editEl.Focused() {
		t.Fatalf("expected edit bar focused, sig=%v el=%v", plg.editFocusedSig.Peek(), plg.editEl.Focused())
	}
	tester.Type("abc")
	tester.Key(0, ui.KeyLeft)
	tester.Type("X")
	tester.Key(0, ui.KeyRight)
	tester.Type("Y")
	tester.Frame()

	if plg.openMedia != "b.png" {
		t.Fatalf("arrow keys in focused edit bar must not navigate images, got %q", plg.openMedia)
	}
	if plg.editDraft != "abXcY" {
		t.Fatalf("expected edit bar to receive Left/Right cursor movement (abXcY), got %q", plg.editDraft)
	}

	// 编辑条聚焦时按 Esc 仅退焦而不关闭详情层。
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if !plg.HasRailPageOverlay() || plg.openMedia != "b.png" {
		t.Fatalf("Escape while editing must blur instead of closing detail, overlay=%v media=%q", plg.HasRailPageOverlay(), plg.openMedia)
	}
	if plg.editFocusedSig.Peek() {
		t.Fatal("expected editFocusedSig cleared after Escape blur")
	}

	// 退焦后快捷导航自动恢复：→ 翻到 a.png，Esc 关闭详情。
	tester.Key(0, ui.KeyRight)
	tester.Frame()
	if plg.openMedia != "a.png" {
		t.Fatalf("expected Right arrow after blur to step to a.png, got %q", plg.openMedia)
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if plg.HasRailPageOverlay() || plg.openMedia != "" {
		t.Fatalf("expected Escape after blur to close detail, overlay=%v media=%q", plg.HasRailPageOverlay(), plg.openMedia)
	}
	assertCleanImageSignals(t, tester)
}

func TestGalleryZeroRebuildOnThemeAndLocaleSwitch(t *testing.T) {
	dir := t.TempDir()
	bmp, _ := writeTestMediaPNG(t, dir, "pic.png", 160, 120, color.NRGBA{R: 80, G: 140, B: 220, A: 255})
	app := &state.App{
		DataDir:  dir,
		Sessions: []session.Summary{{ID: "s1", Title: "零重建测试"}},
	}
	plg := newGalleryTestPlugin(t, app, &Host{
		MediaThumbBitmapState: func(string, int) (*ui.Bitmap, bool) { return bmp, false },
		MediaBitmapState:      func(string) (*ui.Bitmap, bool) { return bmp, false },
	})
	if err := plg.Store().Add(domain.Record{
		ID: "r1", SessionID: "s1", ToolCallID: "c1", AskText: "测试海报", Prompt: "poster prompt",
		ModelName: "GPT Image 1", Width: 160, Height: 120, MediaPath: "pic.png", CreatedAt: time.Now(),
	}); err != nil {
		t.Fatalf("add record: %v", err)
	}
	plg.openGalleryMedia("pic.png")

	darkSig := ui.NewSignal(false)
	reducedSig := ui.NewSignal(false)
	mounts := 0
	mZH := locales.In("zh-Hans")

	tester := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     darkSig.Get(),
				Accent:   theme.AccentBlue,
				Contrast: 0.5,
				Reduced:  reducedSig.Get(),
			}
		})
		theme.Bind(res)
		mounts++
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			plg.BuildRailPage(mZH, galleryRailPageID, 1100, 720)
		})
	}, 1100, 720)
	defer tester.Close()
	tester.SetLocale("zh-Hans")
	tester.Frame()

	if mounts != 1 {
		t.Fatalf("expected 1 initial mount, got %d", mounts)
	}
	if err := tester.Click(mZH.GalleryEditPlaceholder()); err != nil {
		t.Fatalf("focus edit input: %v", err)
	}
	tester.Frame()

	// 明暗 Oklab 渐变 + 减弱动效热切均不得重建子树，且保留编辑输入框焦点。
	darkSig.Set(true)
	tester.Advance(60 * time.Millisecond)
	tester.Advance(240 * time.Millisecond)
	reducedSig.Set(true)
	tester.Frame()

	if mounts != 1 {
		t.Fatalf("theme/reduced switch must not rebuild gallery root: mounts=%d", mounts)
	}
	if !plg.editEl.Focused() {
		t.Fatal("edit bar input lost focus during zero-rebuild theme transition")
	}

	// 语言热切 zh-Hans → en 应原地更新详情栏与画廊文案。
	tester.SetLocale("en")
	tester.Frame()
	if mounts != 1 {
		t.Fatalf("locale switch must not rebuild gallery root: mounts=%d", mounts)
	}
	mEN := locales.In("en")
	if !tester.HasText(mEN.GalleryLocateChat()) || !tester.HasText(mEN.GalleryDetailPrompt()) {
		t.Fatalf("expected English detail labels after locale switch, texts=%v", tester.Texts())
	}
	assertCleanImageSignals(t, tester)
}
