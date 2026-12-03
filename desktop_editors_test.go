package main

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

func encodeEditorIconTestPNG(t *testing.T, size int, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("编码测试 PNG 失败：%v", err)
	}
	return buf.Bytes()
}

func TestScanInstalledEditorsCapturesAppPath(t *testing.T) {
	installed := map[string]string{
		"visual studio code": "/Applications/Visual Studio Code.app",
		"xcode":              "/Applications/Xcode.app",
	}
	found := scanInstalledEditors(installed)
	byID := map[string]detectedEditor{}
	for _, ed := range found {
		byID[ed.ID] = ed
	}
	if ed, ok := byID["vscode"]; !ok || ed.AppPath != "/Applications/Visual Studio Code.app" {
		t.Fatalf("vscode AppPath 解析错误：ok=%v ed=%+v", ok, ed)
	}
	if ed, ok := byID["xcode"]; !ok || ed.AppPath != "/Applications/Xcode.app" {
		t.Fatalf("xcode AppPath 解析错误：ok=%v ed=%+v", ok, ed)
	}
}

func TestEnclosingMacAppBundleResolvesSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("仅验证类 Unix 符号链接到 .app 包解析")
	}
	root := t.TempDir()
	binDir := filepath.Join(root, "Visual Studio Code.app", "Contents", "Resources", "app", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	realBin := filepath.Join(binDir, "code")
	if err := os.WriteFile(realBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(root, "code")
	if err := os.Symlink(realBin, linkPath); err != nil {
		t.Fatal(err)
	}
	got := enclosingMacAppBundle(linkPath)
	want, err := filepath.EvalSymlinks(filepath.Join(root, "Visual Studio Code.app"))
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("enclosingMacAppBundle = %q, want %q", got, want)
	}
}

func TestHydrateEditorIconsDecodesMenuIconAndBitmap(t *testing.T) {
	validPNG := encodeEditorIconTestPNG(t, 32, color.NRGBA{R: 0x10, G: 0x90, B: 0xf0, A: 0xff})
	eds := []detectedEditor{
		{ID: "vscode", Name: "VS Code", AppPath: "/Applications/Visual Studio Code.app"},
		{ID: "xcode", Name: "Xcode", AppPath: "/Applications/Xcode.app"},
		{ID: "broken", Name: "Broken", AppPath: "/Applications/Broken.app"},
		{ID: "nopath", Name: "NoPath"},
	}

	var requested []string
	hydrateEditorIcons(eds, func(path string, size int) ([]byte, error) {
		if size != editorIconPixels {
			t.Errorf("FileIcon size = %d, want %d", size, editorIconPixels)
		}
		requested = append(requested, path)
		switch path {
		case "/Applications/Visual Studio Code.app":
			return validPNG, nil
		case "/Applications/Xcode.app":
			return nil, errors.New("not found")
		default:
			return []byte("not-a-png"), nil
		}
	})

	if len(requested) != 3 {
		t.Fatalf("有 AppPath 的条目均应尝试加载图标，实际请求=%v", requested)
	}
	if eds[0].MenuIcon == nil || eds[0].Bitmap == nil {
		t.Fatalf("有效 PNG 应同时解码 MenuIcon 与 Bitmap：menu=%v bmp=%v", eds[0].MenuIcon, eds[0].Bitmap)
	}
	if eds[1].MenuIcon != nil || eds[1].Bitmap != nil {
		t.Fatalf("加载失败条目应降级为 nil 图标：%+v", eds[1])
	}
	if eds[2].MenuIcon != nil || eds[2].Bitmap != nil {
		t.Fatalf("损坏 PNG 应降级为 nil 图标：%+v", eds[2])
	}
	if eds[3].MenuIcon != nil || eds[3].Bitmap != nil {
		t.Fatalf("无 AppPath 条目不应生成图标：%+v", eds[3])
	}
}

func countRectColorPixels(img *image.RGBA, box ui.Rect, match func(color.RGBA) bool) int {
	n := 0
	x0 := max(img.Bounds().Min.X, int(box.X))
	y0 := max(img.Bounds().Min.Y, int(box.Y))
	x1 := min(img.Bounds().Max.X, int(box.X+box.W))
	y1 := min(img.Bounds().Max.Y, int(box.Y+box.H))
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if match(img.RGBAAt(x, y)) {
				n++
			}
		}
	}
	return n
}

func TestSettingsPreferredEditorShowsIconAndSwitches(t *testing.T) {
	editorsCacheMu.Lock()
	prevDone, prevList := editorsCacheDone, editorsCacheList
	editorsCacheMu.Unlock()
	t.Cleanup(func() {
		editorsCacheMu.Lock()
		editorsCacheDone, editorsCacheList = prevDone, prevList
		editorsCacheMu.Unlock()
	})

	vsPNG := encodeEditorIconTestPNG(t, 32, color.NRGBA{R: 0x00, G: 0x88, B: 0xff, A: 0xff})
	xcPNG := encodeEditorIconTestPNG(t, 32, color.NRGBA{R: 0x18, G: 0xc8, B: 0x48, A: 0xff})
	testEditors := []detectedEditor{
		{ID: "vscode", Name: "VS Code", AppName: "Visual Studio Code", AppPath: "/Applications/Visual Studio Code.app"},
		{ID: "xcode", Name: "Xcode", AppName: "Xcode", AppPath: "/Applications/Xcode.app"},
	}
	hydrateEditorIcons(testEditors, func(path string, _ int) ([]byte, error) {
		if path == "/Applications/Visual Studio Code.app" {
			return vsPNG, nil
		}
		return xcPNG, nil
	})
	editorsCacheMu.Lock()
	editorsCacheList = testEditors
	editorsCacheDone = true
	editorsCacheMu.Unlock()

	h := newHarness(t)
	h.app.prefs.PreferredEditor = "vscode"
	h.app.settingsOpen = true
	h.app.settingsSection = secGeneral
	h.app.settingsScroll.Y = 240
	h.settle()

	var box ui.Rect
	foundSelect := false
	for _, info := range h.tester.AccessAll() {
		if info.Name == "默认外部编辑器" && info.HasPopup != ui.PopupNone {
			box = info.Bounds
			foundSelect = true
			break
		}
	}
	if !foundSelect {
		t.Fatalf("设置通用页未找到「默认外部编辑器」下拉框按钮，texts=%v", h.tester.Texts())
	}
	// 仅采样触发框左侧图标槽（前 36px），避免误命中右侧文字或焦点描边。
	iconSlot := ui.Rect{X: box.X, Y: box.Y, W: min(float32(36), box.W), H: box.H}
	isBlue := func(px color.RGBA) bool { return px.B > 200 && px.R < 60 && px.G > 80 }
	isGreen := func(px color.RGBA) bool { return px.G > 160 && px.R < 70 && px.B < 110 }

	if got := countRectColorPixels(h.tester.Image(), iconSlot, isBlue); got < 50 {
		t.Fatalf("选中 VS Code 时触发框左侧未绘制蓝色图标像素：got=%d box=%+v", got, box)
	}

	h.tester.ClickAt(box.X+box.W/2, box.Y+box.H/2)
	menuItems := h.tester.Menu()
	for _, want := range []string{"自动（优先 Zed）", "VS Code", "Xcode"} {
		if !slices.Contains(menuItems, want) {
			t.Fatalf("下拉菜单缺少项 %q，实际=%v", want, menuItems)
		}
	}
	if err := h.tester.ChooseMenuItem("Xcode"); err != nil {
		t.Fatalf("选择 Xcode 菜单项失败：%v", err)
	}
	h.settle()

	if h.app.prefs.PreferredEditor != "xcode" {
		t.Fatalf("PreferredEditor = %q, want %q", h.app.prefs.PreferredEditor, "xcode")
	}
	if got := countRectColorPixels(h.tester.Image(), iconSlot, isGreen); got < 50 {
		t.Fatalf("切换到 Xcode 后触发框左侧未绘制绿色图标像素：got=%d box=%+v", got, box)
	}

	h.tester.ClickAt(box.X+box.W/2, box.Y+box.H/2)
	if err := h.tester.ChooseMenuItem("自动（优先 Zed）"); err != nil {
		t.Fatalf("切换回自动模式失败：%v", err)
	}
	h.settle()
	if h.app.prefs.PreferredEditor != "" {
		t.Fatalf("切回自动后 PreferredEditor = %q, want empty", h.app.prefs.PreferredEditor)
	}
	if got := countRectColorPixels(h.tester.Image(), iconSlot, isGreen); got != 0 {
		t.Fatalf("切回自动后触发框左侧不应残留绿色编辑器图标：got=%d", got)
	}
}
