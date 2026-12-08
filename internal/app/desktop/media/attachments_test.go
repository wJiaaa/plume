package media

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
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

func TestLoadFileAttachmentOutsideWorkspaceImportAndGuards(t *testing.T) {
	root := t.TempDir()
	workspace := filepath.Join(root, "workspace")
	outside := filepath.Join(root, "outside")
	dataDir := filepath.Join(root, "data")
	for _, d := range []string{workspace, outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	app := &state.App{
		DataDir:   dataDir,
		CurrentID: "sess-1",
		Sessions:  []session.Summary{{ID: "sess-1", CWD: workspace}},
	}
	mediaDir := MediaDir(app)

	// 1. 工作区内普通文件：零拷贝直引，不向 session-media 写入文件。
	inFile := filepath.Join(workspace, "in_repo.txt")
	if err := os.WriteFile(inFile, []byte("inside workspace content"), 0o600); err != nil {
		t.Fatal(err)
	}
	inAtt, err := LoadFileAttachment(app, inFile)
	if err != nil {
		t.Fatalf("工作区内文件加载失败：%v", err)
	}
	if inAtt.Name != "in_repo.txt" || inAtt.SourcePath != filepath.Clean(inFile) || inAtt.MediaPath != "" {
		t.Fatalf("工作区内文件应零拷贝直引，got=%+v", inAtt)
	}
	if entries, err := os.ReadDir(mediaDir); err == nil && len(entries) != 0 {
		t.Fatalf("工作区内普通文件不应写入 session-media，got=%v", entries)
	}

	// 2. 工作区外普通文本文件：同步导入 session-media，生成只读 media://_session/<file> 且保留显示名与完整字节。
	outTextBytes := []byte("outside workspace notes\n第二行\n")
	outTextPath := filepath.Join(outside, "notes.md")
	if err := os.WriteFile(outTextPath, outTextBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	outAtt, err := LoadFileAttachment(app, outTextPath)
	if err != nil {
		t.Fatalf("工作区外普通文件导入失败：%v", err)
	}
	if outAtt.Name != "notes.md" || !strings.HasPrefix(outAtt.MediaPath, SessionMediaURIPrefix) {
		t.Fatalf("工作区外普通文件应保留显示名并生成 media://_session/ 引用，got=%+v", outAtt)
	}
	importedFile := strings.TrimPrefix(outAtt.MediaPath, SessionMediaURIPrefix)
	wantImportedPath := filepath.Join(mediaDir, importedFile)
	if outAtt.SourcePath != wantImportedPath {
		t.Fatalf("导入后 SourcePath 应指向 session-media 落盘文件，got=%q want=%q", outAtt.SourcePath, wantImportedPath)
	}
	gotBytes, err := os.ReadFile(wantImportedPath)
	if err != nil || !bytes.Equal(gotBytes, outTextBytes) {
		t.Fatalf("导入文件内容与原文件不一致：err=%v got=%q want=%q", err, gotBytes, outTextBytes)
	}

	// 3. 工作区外 >512KiB 且 <=10MiB 的二进制/大文件：同样导入为 media://_session/<file> 供沙箱插件读取。
	outBinBytes := bytes.Repeat([]byte{0x00, 0x01, 0xFE, 0x7F}, (maxTextAttachmentBytes+4096)/4)
	outBinPath := filepath.Join(outside, "payload.bin")
	if err := os.WriteFile(outBinPath, outBinBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	binAtt, err := LoadFileAttachment(app, outBinPath)
	if err != nil {
		t.Fatalf("工作区外受控大小二进制文件导入失败：%v", err)
	}
	if binAtt.Name != "payload.bin" || !binAtt.Bodiless || !strings.HasPrefix(binAtt.MediaPath, SessionMediaURIPrefix) {
		t.Fatalf("工作区外二进制文件应导入为 media://_session/ 并保留 bodiless，got=%+v", binAtt)
	}
	gotBin, err := os.ReadFile(binAtt.SourcePath)
	if err != nil || !bytes.Equal(gotBin, outBinBytes) {
		t.Fatalf("导入二进制文件内容不一致：err=%v len=%d want=%d", err, len(gotBin), len(outBinBytes))
	}

	// 4. 超过 10 MiB 上限的工作区外文件：降级为仅原路径 bodiless，绝不拷贝进 session-media。
	hugePath := filepath.Join(outside, "too_big.bin")
	hugeFile, err := os.Create(hugePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := hugeFile.Truncate(MaxImportedFileAttachmentBytes + 1); err != nil {
		_ = hugeFile.Close()
		t.Fatal(err)
	}
	_ = hugeFile.Close()
	beforeCount := countDirFiles(t, mediaDir)
	hugeAtt, err := LoadFileAttachment(app, hugePath)
	if err != nil {
		t.Fatalf("超限普通文件应降级保护而非报错：%v", err)
	}
	if !hugeAtt.Bodiless || hugeAtt.MediaPath != "" || hugeAtt.SourcePath != filepath.Clean(hugePath) {
		t.Fatalf("超限普通文件不应生成 media://_session/ 引用，got=%+v", hugeAtt)
	}
	if afterCount := countDirFiles(t, mediaDir); afterCount != beforeCount {
		t.Fatalf("超限普通文件不得写入 session-media，before=%d after=%d", beforeCount, afterCount)
	}

	// 5. 符号链接逃逸拦截：工作区外软链与工作区内指向工作区外的软链均拒绝且不写入 session-media。
	outLink := filepath.Join(outside, "escape-link.txt")
	if err := os.Symlink(outTextPath, outLink); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFileAttachment(app, outLink); err == nil {
		t.Fatal("工作区外符号链接应被拒绝导入")
	}
	inEscapeLink := filepath.Join(workspace, "ws-escape.txt")
	if err := os.Symlink(outTextPath, inEscapeLink); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFileAttachment(app, inEscapeLink); err == nil {
		t.Fatal("工作区内指向工作区外的逃逸符号链接应被拒绝")
	}
	if afterLink := countDirFiles(t, mediaDir); afterLink != beforeCount {
		t.Fatalf("符号链接被拒绝后不得写入 session-media，before=%d after=%d", beforeCount, afterLink)
	}

	// 6. 非普通文件（Unix FIFO 命名管道）：降级保护，不阻塞、不读取、不导入。
	if runtime.GOOS != "windows" {
		fifoPath := filepath.Join(outside, "pipe.fifo")
		if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
			t.Fatal(err)
		}
		fifoAtt, err := LoadFileAttachment(app, fifoPath)
		if err != nil {
			t.Fatalf("非普通文件应降级保护而非阻塞报错：%v", err)
		}
		if !fifoAtt.Bodiless || fifoAtt.MediaPath != "" || fifoAtt.SourcePath != filepath.Clean(fifoPath) {
			t.Fatalf("非普通文件不得导入为 media://_session/，got=%+v", fifoAtt)
		}
		if afterFifo := countDirFiles(t, mediaDir); afterFifo != beforeCount {
			t.Fatalf("非普通文件不得写入 session-media，before=%d after=%d", beforeCount, afterFifo)
		}
	}
}

func countDirFiles(t *testing.T, dir string) int {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}
