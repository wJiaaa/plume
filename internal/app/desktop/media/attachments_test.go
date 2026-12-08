package media

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
)

func makeTestPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img.Set(x, y, color.RGBA{R: 64, G: 128, B: 240, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestLoadFileAttachmentFolderBodilessCSVAndImage(t *testing.T) {
	dir := t.TempDir()
	app := &state.App{DataDir: filepath.Join(dir, "data")}

	// 1. 目录附件：不报错，标记 IsFolder=true 并记录完整路径。
	subDir := filepath.Join(dir, "workspace-sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	folderAtt, err := LoadFileAttachment(app, subDir)
	if err != nil {
		t.Fatalf("加载目录附件不应失败：%v", err)
	}
	if !folderAtt.IsFolder || folderAtt.Kind != kit.AttachmentKindFolder || folderAtt.SourcePath != filepath.Clean(subDir) {
		t.Fatalf("目录附件属性异常：%+v", folderAtt)
	}

	// 2. 二进制压缩包：不报错，标记 Bodiless=true、Kind=archive。
	zipPath := filepath.Join(dir, "archive.zip")
	if err := os.WriteFile(zipPath, []byte{'P', 'K', 0x03, 0x04, 0x00, 0x01}, 0o600); err != nil {
		t.Fatal(err)
	}
	zipAtt, err := LoadFileAttachment(app, zipPath)
	if err != nil {
		t.Fatalf("加载二进制 zip 附件不应失败：%v", err)
	}
	if !zipAtt.Bodiless || zipAtt.Kind != kit.AttachmentKindArchive || zipAtt.TextBody != "" {
		t.Fatalf("zip 附件应为 bodiless archive：%+v", zipAtt)
	}

	// 3. 超大纯文本（> 512 KiB）：降级为 Bodiless 保留路径而不直接报错。
	bigPath := filepath.Join(dir, "huge.log")
	if err := os.WriteFile(bigPath, bytes.Repeat([]byte("a"), maxTextAttachmentBytes+128), 0o600); err != nil {
		t.Fatal(err)
	}
	bigAtt, err := LoadFileAttachment(app, bigPath)
	if err != nil {
		t.Fatalf("超大文本应降级为 bodiless 而非报错：%v", err)
	}
	if !bigAtt.Bodiless || bigAtt.Kind != kit.AttachmentKindText || bigAtt.TextBody != "" {
		t.Fatalf("超大文本属性异常：%+v", bigAtt)
	}

	// 4. CSV：图标门类为 Excel，但内容作为可读文本带进 TextBody。
	csvPath := filepath.Join(dir, "sales.csv")
	if err := os.WriteFile(csvPath, []byte("name,val\na,1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	csvAtt, err := LoadFileAttachment(app, csvPath)
	if err != nil {
		t.Fatalf("加载 CSV 失败：%v", err)
	}
	if csvAtt.Bodiless || csvAtt.Kind != kit.AttachmentKindExcel || !strings.Contains(csvAtt.TextBody, "name,val") {
		t.Fatalf("CSV 附件属性异常：%+v", csvAtt)
	}

	// 5. 磁盘图片：落盘 session-media 同时保留原路径 SourcePath。
	pngPath := filepath.Join(dir, "shot.png")
	if err := os.WriteFile(pngPath, makeTestPNGBytes(t), 0o600); err != nil {
		t.Fatal(err)
	}
	imgAtt, err := LoadFileAttachment(app, pngPath)
	if err != nil {
		t.Fatalf("加载磁盘图片失败：%v", err)
	}
	if !imgAtt.IsImage || imgAtt.Kind != kit.AttachmentKindImage || imgAtt.SourcePath != filepath.Clean(pngPath) || imgAtt.MediaPath == "" {
		t.Fatalf("磁盘图片附件属性异常：%+v", imgAtt)
	}

	// 6. 验证 ComposeOutgoingPayloadWithQuotes 正确生成目录与 bodiless 英文块。
	outText, imgs := ComposeOutgoingPayloadWithQuotes("请检查 【workspace-sub】 【archive.zip】 【sales.csv】 【图片 1】", nil, []state.PendingAttachment{
		folderAtt, zipAtt, csvAtt, imgAtt,
	})
	if len(imgs) != 1 {
		t.Fatalf("应输出 1 张图片块，实际 %d", len(imgs))
	}
	if !strings.Contains(outText, "[Attached folder: workspace-sub") ||
		!strings.Contains(outText, "[Attached file: archive.zip") ||
		!strings.Contains(outText, "contents not included]") ||
		!strings.Contains(outText, "name,val") {
		t.Fatalf("发送载荷缺少预期内容块：%q", outText)
	}
}

func TestCopyMediaImageToClipboardMyGo1(t *testing.T) {
	dir := t.TempDir()
	app := &state.App{DataDir: filepath.Join(dir, "data")}

	// 准备一张 JPEG 图片，验证 CopyMediaImageToClipboard 自动转码为 PNG 写入 MyGo 1.0 ui.Clipboard。
	img := image.NewRGBA(image.Rect(0, 0, 6, 6))
	for y := 0; y < 6; y++ {
		for x := 0; x < 6; x++ {
			img.Set(x, y, color.RGBA{R: 120, G: 180, B: 240, A: 255})
		}
	}
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	att, err := SaveImageAttachment(app, "sample.jpg", jpgBuf.Bytes(), "image/jpeg")
	if err != nil {
		t.Fatalf("保存 JPEG 附件失败：%v", err)
	}

	var copyErr error
	var gotData transfer.Data
	tester := ui.NewTester(func() {
		ui.ButtonBase().Key("copy-img-btn").Style(s.Width(80), s.Height(32)).Label("Copy").OnClick(func() {
			cb := ui.Current().Clipboard()
			copyErr = CopyMediaImageToClipboard(app, cb, att.MediaPath)
			gotData = cb.Data(transfer.PNG)
		})
	}, 200, 80)
	tester.Frame()
	if err := tester.Click("Copy"); err != nil {
		t.Fatalf("点击复制按钮失败：%v", err)
	}
	if copyErr != nil {
		t.Fatalf("CopyMediaImageToClipboard 返回错误：%v", copyErr)
	}
	rawPNG, err := gotData.Read(transfer.PNG)
	if err != nil || len(rawPNG) == 0 {
		t.Fatalf("剪贴板未写入有效 PNG 数据：len=%d err=%v", len(rawPNG), err)
	}
	if _, err := png.Decode(bytes.NewReader(rawPNG)); err != nil {
		t.Fatalf("剪贴板写入数据不是合法 PNG：%v", err)
	}
	if u := tester.Untracked(); len(u) > 0 {
		t.Fatalf("检测到 Untracked 信号读取: %v", u)
	}
	if w := tester.OwnedWrites(); len(w) > 0 {
		t.Fatalf("检测到 OwnedWrites 违规写入: %v", w)
	}
	if sf := tester.StaticEffects(); len(sf) > 0 {
		t.Fatalf("检测到 StaticEffects 死监听: %v", sf)
	}
}
