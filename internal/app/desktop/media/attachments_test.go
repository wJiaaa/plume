package media

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/scratch"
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

	// 5. 磁盘图片：落盘受管 media/blobs 同时保留原路径 SourcePath。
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
	outText, imgs := ComposeOutgoingPayloadWithQuotes("请检查 【workspace-sub】 【archive.zip】 【sales.csv】 【图片 1】", nil, []pane.PendingAttachment{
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

// 加密的 PDF 只带路径交给读取工具说明原因，不能告诉模型「这是扫描件，需要 OCR」。
func TestEncryptedPDFAttachmentIsNotCalledAScan(t *testing.T) {
	app := &state.App{DataDir: filepath.Join(t.TempDir(), "data")}
	sample := filepath.Join("..", "..", "..", "infra", "doctext", "testdata", "libreoffice-encrypted.pdf")
	att, err := LoadFileAttachment(app, sample)
	if err != nil {
		t.Fatal(err)
	}
	if att.ImageOnly || !att.Bodiless || att.TextBody != "" || att.SourcePath == "" {
		t.Fatalf("加密 PDF 附件属性不对：%+v", att)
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

	// 1. 工作区内普通文件：零拷贝直引，不向受管媒体库写入文件。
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
		t.Fatalf("工作区内普通文件不应写入受管媒体库，got=%v", entries)
	}

	// 2. 工作区外普通文本文件：同步导入 <DataDir>/media/blobs/，返回单段受管对象 ID 且保留显示名与完整字节。
	outTextBytes := []byte("outside workspace notes\n第二行\n")
	outTextPath := filepath.Join(outside, "notes.md")
	if err := os.WriteFile(outTextPath, outTextBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	outAtt, err := LoadFileAttachment(app, outTextPath)
	if err != nil {
		t.Fatalf("工作区外普通文件导入失败：%v", err)
	}
	if outAtt.Name != "notes.md" || !llm.IsSafeMediaObjectID(outAtt.MediaPath) {
		t.Fatalf("工作区外普通文件应保留显示名并生成安全单段对象 ID，got=%+v", outAtt)
	}
	wantImportedPath := filepath.Join(llm.MediaBlobsDir(mediaDir), outAtt.MediaPath)
	if outAtt.SourcePath != wantImportedPath {
		t.Fatalf("导入后 SourcePath 应指向 media/blobs 落盘文件，got=%q want=%q", outAtt.SourcePath, wantImportedPath)
	}
	gotBytes, err := os.ReadFile(wantImportedPath)
	if err != nil || !bytes.Equal(gotBytes, outTextBytes) {
		t.Fatalf("导入文件内容与原文件不一致：err=%v got=%q want=%q", err, gotBytes, outTextBytes)
	}

	// 3. 工作区外 >512KiB 且 <=10MiB 的二进制/大文件：同样导入为受管对象 ID 供沙箱插件按会话作用域读取。
	outBinBytes := bytes.Repeat([]byte{0x00, 0x01, 0xFE, 0x7F}, (maxTextAttachmentBytes+4096)/4)
	outBinPath := filepath.Join(outside, "payload.bin")
	if err := os.WriteFile(outBinPath, outBinBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	binAtt, err := LoadFileAttachment(app, outBinPath)
	if err != nil {
		t.Fatalf("工作区外受控大小二进制文件导入失败：%v", err)
	}
	if binAtt.Name != "payload.bin" || !binAtt.Bodiless || !llm.IsSafeMediaObjectID(binAtt.MediaPath) {
		t.Fatalf("工作区外二进制文件应导入为受管对象 ID 并保留 bodiless，got=%+v", binAtt)
	}
	gotBin, err := os.ReadFile(binAtt.SourcePath)
	if err != nil || !bytes.Equal(gotBin, outBinBytes) {
		t.Fatalf("导入二进制文件内容不一致：err=%v len=%d want=%d", err, len(gotBin), len(outBinBytes))
	}

	// 4. 超过 10 MiB 上限的工作区外文件：降级为仅原路径 bodiless，绝不拷贝进受管媒体库。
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
	blobsDir := llm.MediaBlobsDir(mediaDir)
	beforeCount := countDirFiles(t, blobsDir)
	hugeAtt, err := LoadFileAttachment(app, hugePath)
	if err != nil {
		t.Fatalf("超限普通文件应降级保护而非报错：%v", err)
	}
	if !hugeAtt.Bodiless || hugeAtt.MediaPath != "" || hugeAtt.SourcePath != filepath.Clean(hugePath) {
		t.Fatalf("超限普通文件不应生成受管对象 ID，got=%+v", hugeAtt)
	}
	if afterCount := countDirFiles(t, blobsDir); afterCount != beforeCount {
		t.Fatalf("超限普通文件不得写入受管媒体库，before=%d after=%d", beforeCount, afterCount)
	}

	// 5. 符号链接逃逸拦截：工作区外软链与工作区内指向工作区外的软链均拒绝且不写入受管媒体库。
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
	if afterLink := countDirFiles(t, blobsDir); afterLink != beforeCount {
		t.Fatalf("符号链接被拒绝后不得写入受管媒体库，before=%d after=%d", beforeCount, afterLink)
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

func TestLoadFileAttachmentReusesManagedMediaBlobIdentity(t *testing.T) {
	dataDir := t.TempDir()
	app := &state.App{DataDir: dataDir}

	// 构造未压缩（NoCompression）PNG 写入 <DataDir>/media/blobs/，验证若走无损重压会产生不同哈希；
	// LoadFileAttachment 对已在受管 blobs 目录内的常规图片必须直接复用原 objectID，零重复落盘。
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x * 3), G: uint8(y * 3), B: 180, A: 255})
		}
	}
	var rawBuf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.NoCompression}
	if err := enc.Encode(&rawBuf, img); err != nil {
		t.Fatal(err)
	}
	mediaRoot := llm.MediaRoot(dataDir)
	origID, blobPath, err := llm.WriteMediaBlobAtomic(mediaRoot, ".png", rawBuf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	blobsDir := llm.MediaBlobsDir(mediaRoot)
	beforeCount := countDirFiles(t, blobsDir)

	att, err := LoadFileAttachment(app, blobPath)
	if err != nil {
		t.Fatalf("LoadFileAttachment managed blob failed: %v", err)
	}
	if att.MediaPath != origID {
		t.Fatalf("受管 blobs 图片必须复用原 objectID=%q，避免 CAS 分裂，实际=%q", origID, att.MediaPath)
	}
	if afterCount := countDirFiles(t, blobsDir); afterCount != beforeCount {
		t.Fatalf("复用受管 blobs 图片不应新增副本文件：before=%d after=%d", beforeCount, afterCount)
	}
}

func TestPruneOrphanScratchAsyncUsesExistingIDsAndRuntimeSpawn(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	alive, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	archived, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetArchived(ctx, archived.ID, true); err != nil {
		t.Fatal(err)
	}

	mgr := scratch.NewManager(dataDir)
	aliveDir, err := mgr.EnsureSessionDir(alive.ID)
	if err != nil {
		t.Fatal(err)
	}
	archivedDir, err := mgr.EnsureSessionDir(archived.ID)
	if err != nil {
		t.Fatal(err)
	}
	orphanDir, err := mgr.EnsureSessionDir("orphan-dead-id")
	if err != nil {
		t.Fatal(err)
	}

	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir, Store: store})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	app := &state.App{RT: rt, DataDir: dataDir}

	PruneOrphanScratchAsync(app)
	rt.WaitTurns()

	if _, err := os.Stat(orphanDir); !os.IsNotExist(err) {
		t.Fatalf("孤儿 scratch 目录应已被移除，err=%v", err)
	}
	if _, err := os.Stat(aliveDir); err != nil {
		t.Fatalf("活跃会话 scratch 不应被误删：%v", err)
	}
	if _, err := os.Stat(archivedDir); err != nil {
		t.Fatalf("已归档会话 scratch 不应被误删：%v", err)
	}
}
