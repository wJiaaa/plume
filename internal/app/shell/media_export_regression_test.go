// media_export_regression_test.go 覆盖 P1-09 缩略图生成、正文 Markdown 多图灯箱、灯箱剪贴板降级另存与原子导出。
package shell

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"os"
	"path/filepath"
	"plume/internal/app/state"
	"testing"

	"github.com/egoist/mygo"
)

func encodeSolidPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 40, G: 120, B: 220, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func encodeSolidGIF(t *testing.T, w, h int) []byte {
	t.Helper()
	pal := color.Palette{color.Black, color.White}
	img := image.NewPaletted(image.Rect(0, 0, w, h), pal)
	var buf bytes.Buffer
	if err := gif.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestMediaThumbnailsGeneratedForPNGAndSkippedForGIF(t *testing.T) {
	h := newHarness(t)
	pngBytes := encodeSolidPNG(t, 1200, 600)
	attPNG, err := h.app.saveImageAttachment("photo.png", pngBytes, "image/png")
	if err != nil {
		t.Fatal(err)
	}
	thumb800 := mediaThumbPath(h.app.mediaDir(), attPNG.MediaPath, state.MediaThumbLargeMax)
	thumb128 := mediaThumbPath(h.app.mediaDir(), attPNG.MediaPath, state.MediaThumbSmallMax)
	h.applyUntil("异步缩略图落盘", func() bool {
		_, e1 := os.Stat(thumb800)
		_, e2 := os.Stat(thumb128)
		return e1 == nil && e2 == nil
	})
	for _, tc := range []struct {
		path    string
		wantMax int
	}{
		{thumb800, 800},
		{thumb128, 128},
	} {
		raw, err := os.ReadFile(tc.path)
		if err != nil {
			t.Fatalf("应生成缩略图 %s：%v", tc.path, err)
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("缩略图解码失败 %s：%v", tc.path, err)
		}
		if cfg.Width != tc.wantMax || cfg.Height != tc.wantMax/2 {
			t.Fatalf("缩略图尺寸不符 %s：got %dx%d want %dx%d", tc.path, cfg.Width, cfg.Height, tc.wantMax, tc.wantMax/2)
		}
	}

	// GIF 必须跳过缩略图，保留动图原文件。
	gifBytes := encodeSolidGIF(t, 64, 64)
	attGIF, err := h.app.saveImageAttachment("anim.gif", gifBytes, "image/gif")
	if err != nil {
		t.Fatal(err)
	}
	gifThumb := mediaThumbPath(h.app.mediaDir(), attGIF.MediaPath, state.MediaThumbLargeMax)
	if _, err := os.Stat(gifThumb); !os.IsNotExist(err) {
		t.Fatalf("GIF 应跳过缩略图生成，但找到了 %s", gifThumb)
	}
}

func TestMarkdownStandaloneImagesOpenLightboxAndExcludeLinkedAndRemote(t *testing.T) {
	h := newHarness(t)
	cwd := t.TempDir()
	img1 := filepath.Join(cwd, "one.png")
	img2 := filepath.Join(cwd, "two.png")
	if err := os.WriteFile(img1, encodeSolidPNG(t, 40, 40), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(img2, encodeSolidPNG(t, 40, 40), 0o644); err != nil {
		t.Fatal(err)
	}
	md := "![图一](one.png)\n\n[![链接图](one.png)](https://example.com)\n\n![远程图](https://example.com/pic.png)\n\n![图二](two.png)\n"
	view := &sessionView{
		Messages: []*chatMessage{{Id: 42, Mine: false, Text: md, Done: true}},
	}
	h.app.Draft = view
	h.app.CurrentID = ""

	h.app.openMarkdownImageLightbox(cwd, 42, "two.png", "图二")
	if h.app.Lightbox == nil {
		t.Fatal("点击正文独立图片应打开灯箱")
	}
	if len(h.app.Lightbox.Images) != 2 {
		t.Fatalf("灯箱应只收集同回复的 2 张独立本地图（排除链接图与远程图），got=%+v", h.app.Lightbox.Images)
	}
	if h.app.Lightbox.Index != 1 || filepath.Base(h.app.Lightbox.Images[1].Path) != "two.png" {
		t.Fatalf("应定位到被点击的第二张图，got idx=%d imgs=%+v", h.app.Lightbox.Index, h.app.Lightbox.Images)
	}
}

func TestLightboxClipboardFailureFallsBackToSaveAs(t *testing.T) {
	h := newHarness(t)
	pngBytes := encodeSolidPNG(t, 32, 32)
	att, err := h.app.saveImageAttachment("shot.png", pngBytes, "image/png")
	if err != nil {
		t.Fatal(err)
	}
	saveDst := filepath.Join(t.TempDir(), "saved-shot.png")
	h.app.WriteClipboardImage = func([]byte) error {
		return errors.New("clipboard unavailable")
	}
	h.app.SaveFileDialog = func(mygo.SaveDialogOptions) (string, error) {
		return saveDst, nil
	}
	h.app.OpenImageLightbox([]lightboxImage{{Title: "shot.png", Path: att.MediaPath}}, 0)
	h.settle()

	if err := h.tester.Click("复制图片"); err != nil {
		t.Fatal(err)
	}
	h.applyUntil("剪贴板失败后自动降级另存完成", func() bool {
		raw, err := os.ReadFile(saveDst)
		return err == nil && len(raw) == len(pngBytes)
	})
}

func TestWriteFileAtomicPreservesExistingOnFailure(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "export.md")
	if err := writeFileAtomic(target, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(target, []byte("updated"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "updated" {
		t.Fatalf("原子替换写入内容不符：got=%q err=%v", got, err)
	}
	// 向目录路径原子替换应失败且不留下残留 .plume-tmp-* 临时文件。
	subDir := filepath.Join(dir, "not-a-file")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(subDir, []byte("bad"), 0o644); err == nil {
		t.Fatal("向已存在目录写入应返回错误")
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".tmp" || len(e.Name()) >= 10 && e.Name()[:10] == ".plume-tmp" {
			t.Fatalf("原子写入失败后不应残留临时文件：%s", e.Name())
		}
	}
}
