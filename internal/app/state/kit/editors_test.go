// editors_test.go 覆盖外部编辑器扫描、macOS .app 符号链接解析与编辑器图标解码。
package kit_test

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"plume/internal/app/state/kit"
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
	found := kit.ScanInstalledEditors(installed)
	byID := map[string]kit.DetectedEditor{}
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

func TestInstalledEditorSnapshotsAreIndependent(t *testing.T) {
	installed := []kit.DetectedEditor{{ID: "zed"}, {ID: "vscode"}}
	t.Cleanup(kit.SetEditorsCacheForTest(installed))
	installed[0].ID = "changed"
	detected := kit.DetectInstalledEditors()
	detected[1].ID = "changed"
	cached, ready := kit.CachedInstalledEditors()
	if !ready || len(cached) != 2 || cached[0].ID != "zed" || cached[1].ID != "vscode" {
		t.Fatalf("外部修改污染编辑器缓存：ready=%t editors=%v", ready, cached)
	}
	cached[0].ID = "changed"
	if editor, ok := kit.PreferredEditorCachedFor(""); !ok || editor.ID != "zed" {
		t.Fatalf("缓存快照被写回：%+v", editor)
	}
}

func TestPreferredEditorSelection(t *testing.T) {
	t.Cleanup(kit.SetEditorsCacheForTest([]kit.DetectedEditor{{ID: "zed"}, {ID: "vscode"}}))
	for _, test := range []struct{ pref, want string }{
		{"", "zed"}, {" vscode ", "vscode"}, {"missing", "zed"}, {" reveal ", ""},
	} {
		for _, selectEditor := range []func(string) (kit.DetectedEditor, bool){kit.PreferredEditorFor, kit.PreferredEditorCachedFor} {
			editor, ok := selectEditor(test.pref)
			if editor.ID != test.want || ok != (test.want != "") {
				t.Fatalf("偏好 %q：got=(%q, %t) want=%q", test.pref, editor.ID, ok, test.want)
			}
		}
	}
	t.Cleanup(kit.SetEditorsCacheForTest(nil))
	if _, ok := kit.PreferredEditorFor("vscode"); ok {
		t.Fatal("空安装列表不应选中编辑器")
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
	got := kit.EnclosingMacAppBundle(linkPath)
	want, err := filepath.EvalSymlinks(filepath.Join(root, "Visual Studio Code.app"))
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("kit.EnclosingMacAppBundle = %q, want %q", got, want)
	}
}

func TestHydrateEditorIconsDecodesMenuIconAndBitmap(t *testing.T) {
	validPNG := encodeEditorIconTestPNG(t, 32, color.NRGBA{R: 0x10, G: 0x90, B: 0xf0, A: 0xff})
	eds := []kit.DetectedEditor{
		{ID: "vscode", Name: "VS Code", AppPath: "/Applications/Visual Studio Code.app"},
		{ID: "xcode", Name: "Xcode", AppPath: "/Applications/Xcode.app"},
		{ID: "broken", Name: "Broken", AppPath: "/Applications/Broken.app"},
		{ID: "nopath", Name: "NoPath"},
	}

	var requested []string
	kit.HydrateEditorIcons(eds, func(path string, size int) ([]byte, error) {
		if size != kit.EditorIconPixels {
			t.Errorf("FileIcon size = %d, want %d", size, kit.EditorIconPixels)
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
