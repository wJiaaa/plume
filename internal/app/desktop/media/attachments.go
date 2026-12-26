// attachments.go 负责图片落盘与磁盘文件/目录附件读取（含文件夹、文本与无内容 bodiless 分流）及缩略图 LRU 缓存查询。
package media

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/infra/doctext"
	"plume/internal/infra/locales"
)

const (
	MaxImageAttachmentBytes = 10 * 1024 * 1024 // 10 MiB
	maxTextAttachmentBytes  = 512 * 1024       // 512 KiB
	maxMediaBitmapCache     = 48
	MaxAttachmentsPerBatch  = kit.MaxAttachmentBatchCount
)

func (a *view) mediaDir() string {
	return llm.MediaRoot(a.app.DataDir)
}

// saveImageAttachment 做安全像素尺寸护栏与无损优化后按内容哈希存进 <DataDir>/media/blobs/，返回待发附件；
// 全程避免在主线程同步全分辨率 ui.DecodeBitmap，缩略图由受限后台工作池生成并直接预热内存 LRU。
func (a *view) saveImageAttachment(name string, raw []byte, mediaType string) (state.PendingAttachment, error) {
	if len(raw) == 0 {
		return state.PendingAttachment{}, errors.New(locales.AttachImageEmpty())
	}
	if len(raw) > MaxImageAttachmentBytes {
		return state.PendingAttachment{}, errors.New(locales.AttachImageTooLarge())
	}
	if !llm.IsImageDimensionsSafe(raw) {
		return state.PendingAttachment{}, errors.New(locales.AttachImageTooLarge())
	}
	if mediaType == "" {
		mediaType = detectImageMediaType(raw, name)
	}
	ext := extForImageMediaType(mediaType)
	if ext == "" {
		return state.PendingAttachment{}, errors.New(locales.AttachImageUnsupported(mediaType))
	}
	optRaw, optMT, _, optErr := llm.OptimizeLocalImageLossless(raw, mediaType)
	if optErr != nil {
		return state.PendingAttachment{}, optErr
	}
	mediaType = optMT
	ext = extForImageMediaType(mediaType)
	dir := a.mediaDir()
	filename, _, err := llm.WriteMediaBlobAtomic(dir, ext, optRaw)
	if err != nil {
		return state.PendingAttachment{}, err
	}
	return a.finalizeImageAttachment(name, filename, optRaw, mediaType), nil
}

func (a *view) finalizeImageAttachment(name, filename string, raw []byte, mediaType string) state.PendingAttachment {
	dir := a.mediaDir()
	now := time.Now()
	// 尽力刷新既有缩略图时间戳，避免并发 GC 误判；缩略图不存在时无害忽略。
	_ = os.Chtimes(MediaThumbPath(dir, filename, MediaThumbLargeMax), now, now)
	_ = os.Chtimes(MediaThumbPath(dir, filename, MediaThumbSmallMax), now, now)
	a.app.Composer.MediaBitmaps.Init()
	if a.app.RT.HasDispatch() {
		a.app.Composer.MediaBitmaps.Generating[filename] = true
		rawCopy := append([]byte(nil), raw...)
		update := a.app.RT.Dispatch
		runMediaDecodeJob(a.app.RT, func() {
			prewarmed := buildThumbBitmapsInMemory(dir, filename, rawCopy, mediaType)
			update(func() {
				a.app.Composer.MediaBitmaps.Init()
				delete(a.app.Composer.MediaBitmaps.Generating, filename)
				delete(a.app.Composer.MediaBitmaps.Failed, MediaThumbPath(dir, filename, MediaThumbLargeMax))
				delete(a.app.Composer.MediaBitmaps.Failed, MediaThumbPath(dir, filename, MediaThumbSmallMax))
				for k, bmp := range prewarmed {
					a.app.Composer.MediaBitmaps.PutWithBudget(k, bmp, maxMediaBitmapEntries, maxMediaBitmapBytes)
				}
				a.app.Composer.MediaBitmaps.Bump()
				a.app.Composer.ComposerSignals().BumpDraft()
				for _, p := range a.app.DraftPanes() {
					if p != nil && p.Composer != &a.app.Composer.ComposerUIState {
						p.EnsureComposer().ComposerSignals().BumpDraft()
					}
				}
			})
		})
	} else {
		for k, bmp := range buildThumbBitmapsInMemory(dir, filename, raw, mediaType) {
			a.app.Composer.MediaBitmaps.PutWithBudget(k, bmp, maxMediaBitmapEntries, maxMediaBitmapBytes)
		}
	}
	if name == "" {
		name = locales.AttachClipboardName() + extForImageMediaType(mediaType)
	}
	a.app.Composer.NextAttachmentID++
	return state.PendingAttachment{
		Id:        fmt.Sprintf("att-%d", a.app.Composer.NextAttachmentID),
		Name:      name,
		Kind:      kit.AttachmentKindImage,
		IsImage:   true,
		MediaType: mediaType,
		MediaPath: filename,
	}
}

// existingManagedMediaBlobID 判定非软链路径是否已位于本应用 <DataDir>/media/blobs/ 下，
// 命中时直接复用其单段对象 ID，避免二次无损重压导致 CAS 哈希分裂与 media_refs/media_assets 脱钩。
func existingManagedMediaBlobID(mediaDir, cleanPath string, isSymlink bool) (string, bool) {
	if isSymlink || strings.TrimSpace(mediaDir) == "" || strings.TrimSpace(cleanPath) == "" {
		return "", false
	}
	base := filepath.Base(cleanPath)
	if !llm.IsSafeMediaObjectID(base) {
		return "", false
	}
	blobsDir := filepath.Clean(llm.MediaBlobsDir(mediaDir))
	parentDir := filepath.Clean(filepath.Dir(cleanPath))
	if parentDir == blobsDir {
		return base, true
	}
	fi1, err1 := os.Stat(parentDir)
	fi2, err2 := os.Stat(blobsDir)
	if err1 == nil && err2 == nil && os.SameFile(fi1, fi2) {
		return base, true
	}
	return "", false
}

// loadFileAttachment 读取本地文件或目录：
// - 目录记为文件夹路径附件；
// - 可解码图片落盘进 <DataDir>/media/blobs/ 并保留原磁盘路径（SVG ≤ 512 KiB 按文本读）；
// - 支持抽字的文档（PDF/DOCX/ODT/PPTX/ODP/XLSX/XLSM/XLSB/ODS/ZIP）经 doctext 抽取文字层（上限 12 万字，区分扫描件 ImageOnly，解析失败自动降级 Bodiless）；
// - 可读且 ≤ 512 KiB 的 UTF-8 文本带全文并记录总字数供 >3 万字智能截断；
// - 其余二进制、未知或超大（> 512 KiB）非图片普通文件以零全量读取 Bodiless 挂接，发送时只传名/类型/路径。
func (a *view) loadFileAttachment(path string) (state.PendingAttachment, error) {
	cleanPath := filepath.Clean(path)
	linfo, err := os.Lstat(cleanPath)
	if err != nil {
		return state.PendingAttachment{}, err
	}
	isSymlink := linfo.Mode()&os.ModeSymlink != 0
	info, err := os.Stat(cleanPath)
	if err != nil {
		return state.PendingAttachment{}, err
	}
	name := filepath.Base(cleanPath)
	if info.IsDir() {
		a.app.Composer.NextAttachmentID++
		return state.PendingAttachment{
			Id:         fmt.Sprintf("att-%d", a.app.Composer.NextAttachmentID),
			Name:       name,
			Kind:       kit.AttachmentKindFolder,
			IsFolder:   true,
			MediaType:  "inode/directory",
			SourcePath: cleanPath,
		}, nil
	}
	if !info.Mode().IsRegular() {
		return a.makeBodilessAttachment(name, kit.AttachmentKindBinary, "application/octet-stream", cleanPath), nil
	}

	outsideWorkspace, _ := a.isOutsideWorkspaceForAttachment(cleanPath)
	kind := kit.DetectAttachmentKind(name, "")
	if kind == kit.AttachmentKindImage && info.Size() <= MaxImageAttachmentBytes {
		if outsideWorkspace {
			if err := a.checkOutsideWorkspaceAttachmentSafety(cleanPath, isSymlink); err != nil {
				return state.PendingAttachment{}, err
			}
		}
		raw, err := os.ReadFile(cleanPath)
		if err != nil {
			return state.PendingAttachment{}, err
		}
		if mt := detectImageMediaType(raw, name); extForImageMediaType(mt) != "" {
			if existingID, ok := existingManagedMediaBlobID(a.mediaDir(), cleanPath, isSymlink); ok {
				if !llm.IsImageDimensionsSafe(raw) {
					return state.PendingAttachment{}, errors.New(locales.AttachImageTooLarge())
				}
				att := a.finalizeImageAttachment(name, existingID, raw, mt)
				att.SourcePath = cleanPath
				return att, nil
			}
			att, err := a.saveImageAttachment(name, raw, mt)
			if err != nil {
				return state.PendingAttachment{}, err
			}
			att.SourcePath = cleanPath
			return att, nil
		}
		// 非位图图片（如 .svg/.ico/.heic/.avif）：SVG 按可读文本抽字，其余降级 bodiless。
		var att state.PendingAttachment
		if strings.EqualFold(filepath.Ext(name), ".svg") && len(raw) <= maxTextAttachmentBytes && utf8.Valid(raw) && !kit.LooksBinary(raw) {
			text, truncated, totalChars := doctext.TruncateMaxChars(string(raw), doctext.MaxChars)
			a.app.Composer.NextAttachmentID++
			att = state.PendingAttachment{
				Id: fmt.Sprintf("att-%d", a.app.Composer.NextAttachmentID), Name: name, Kind: kit.AttachmentKindImage,
				MediaType: "image/svg+xml", SourcePath: cleanPath, TextBody: text, TotalChars: totalChars,
				Truncated: truncated || totalChars > InlineTextChars,
			}
		} else {
			att = a.makeBodilessAttachment(name, kind, sniffFileMIME(raw, name), cleanPath)
		}
		return a.maybeImportOutsideWorkspaceFile(att, cleanPath, info, outsideWorkspace)
	}

	if outsideWorkspace {
		if err := a.checkOutsideWorkspaceAttachmentSafety(cleanPath, isSymlink); err != nil {
			return state.PendingAttachment{}, err
		}
	}
	att, err := a.loadNonImageRegularAttachment(cleanPath, name, kind, info)
	if err != nil {
		return state.PendingAttachment{}, err
	}
	return a.maybeImportOutsideWorkspaceFile(att, cleanPath, info, outsideWorkspace)
}

func (a *view) loadNonImageRegularAttachment(cleanPath, name string, kind kit.AttachmentKind, info os.FileInfo) (state.PendingAttachment, error) {
	// 支持抽字的文档（PDF/DOCX/ODT/PPTX/ODP/XLSX/XLSM/XLSB/ODS/ZIP_LIKE）；损坏或无法抽取的归档自动降级 Bodiless。
	ext := strings.ToLower(filepath.Ext(name))
	if doctext.IsExtractableExt(ext) {
		head := readFileHead(cleanPath, 512)
		mimeType := sniffFileMIME(head, name)
		res, err := doctext.Extract(cleanPath)
		if err != nil || res == nil {
			return a.makeBodilessAttachment(name, kind, mimeType, cleanPath), nil
		}
		a.app.Composer.NextAttachmentID++
		att := state.PendingAttachment{
			Id:         fmt.Sprintf("att-%d", a.app.Composer.NextAttachmentID),
			Name:       name,
			Kind:       kind,
			MediaType:  mimeType,
			SourcePath: cleanPath,
		}
		if res.ImageOnly {
			att.ImageOnly = true
			att.Bodiless = true
			return att, nil
		}
		att.TextBody = res.Text
		att.TotalChars = res.FullLength
		att.Truncated = res.Truncated || res.FullLength > InlineTextChars
		return att, nil
	}

	// 大于文本上限时仅嗅探头部 512 字节识别是否为可发送图片，否则按 bodiless 挂接（避免大归档/视频/大日志 OOM）。
	if info.Size() > maxTextAttachmentBytes {
		head := readFileHead(cleanPath, 512)
		if mt := detectImageMediaType(head, name); extForImageMediaType(mt) != "" && info.Size() <= MaxImageAttachmentBytes {
			raw, err := os.ReadFile(cleanPath)
			if err != nil {
				return state.PendingAttachment{}, err
			}
			att, err := a.saveImageAttachment(name, raw, mt)
			if err != nil {
				return state.PendingAttachment{}, err
			}
			att.SourcePath = cleanPath
			return att, nil
		}
		return a.makeBodilessAttachment(name, kind, sniffFileMIME(head, name), cleanPath), nil
	}

	raw, err := os.ReadFile(cleanPath)
	if err != nil {
		return state.PendingAttachment{}, err
	}
	if mt := detectImageMediaType(raw, name); extForImageMediaType(mt) != "" {
		att, err := a.saveImageAttachment(name, raw, mt)
		if err != nil {
			return state.PendingAttachment{}, err
		}
		att.SourcePath = cleanPath
		return att, nil
	}
	if !kit.IsReadableAsText(kind, name) {
		return a.makeBodilessAttachment(name, kind, sniffFileMIME(raw, name), cleanPath), nil
	}
	if kit.LooksBinary(raw) || !utf8.Valid(raw) {
		return a.makeBodilessAttachment(name, kit.AttachmentKindBinary, sniffFileMIME(raw, name), cleanPath), nil
	}

	// 纯文本 / 代码 / CSV：抽取至 12 万字，超 3 万字在发送时智能截断为 4000 字 + 磁盘路径。
	text, truncated, totalChars := doctext.TruncateMaxChars(string(raw), doctext.MaxChars)
	a.app.Composer.NextAttachmentID++
	return state.PendingAttachment{
		Id:         fmt.Sprintf("att-%d", a.app.Composer.NextAttachmentID),
		Name:       name,
		Kind:       kind,
		MediaType:  "text/plain",
		SourcePath: cleanPath,
		TextBody:   text,
		TotalChars: totalChars,
		Truncated:  truncated || totalChars > InlineTextChars,
	}, nil
}

func (a *view) makeBodilessAttachment(name string, kind kit.AttachmentKind, mimeType, cleanPath string) state.PendingAttachment {
	a.app.Composer.NextAttachmentID++
	if kind == "" {
		kind = kit.AttachmentKindBinary
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	return state.PendingAttachment{
		Id:         fmt.Sprintf("att-%d", a.app.Composer.NextAttachmentID),
		Name:       name,
		Kind:       kind,
		Bodiless:   true,
		MediaType:  mimeType,
		SourcePath: cleanPath,
	}
}

func readFileHead(path string, n int) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }() // 只读嗅探句柄关闭错误无害。
	buf := make([]byte, n)
	got, _ := f.Read(buf)
	return buf[:got]
}

func sniffFileMIME(sample []byte, name string) string {
	if len(sample) > 0 {
		if mt := http.DetectContentType(sample); mt != "" && mt != "application/octet-stream" {
			return mt
		}
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".pdf":
		return "application/pdf"
	case ".zip":
		return "application/zip"
	case ".svg":
		return "image/svg+xml"
	default:
		return "application/octet-stream"
	}
}

func detectImageMediaType(raw []byte, name string) string {
	sniff := http.DetectContentType(raw)
	if strings.HasPrefix(sniff, "image/") {
		return sniff
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	default:
		return ""
	}
}

func extForImageMediaType(mediaType string) string {
	switch strings.ToLower(mediaType) {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	default:
		return ""
	}
}
