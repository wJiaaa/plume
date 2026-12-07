// attachments.go 负责图片落盘与磁盘文件/目录附件读取（含文件夹、文本与无内容 bodiless 分流）及缩略图 LRU 缓存查询。
package media

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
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
	return filepath.Join(a.DataDir, "session-media")
}

// saveImageAttachment 把图片字节按内容哈希存进 session-media/，返回待发附件。
func (a *view) saveImageAttachment(name string, raw []byte, mediaType string) (state.PendingAttachment, error) {
	if len(raw) == 0 {
		return state.PendingAttachment{}, errors.New(locales.AttachImageEmpty())
	}
	if len(raw) > MaxImageAttachmentBytes {
		return state.PendingAttachment{}, errors.New(locales.AttachImageTooLarge())
	}
	if mediaType == "" {
		mediaType = detectImageMediaType(raw, name)
	}
	ext := extForImageMediaType(mediaType)
	if ext == "" {
		return state.PendingAttachment{}, errors.New(locales.AttachImageUnsupported(mediaType))
	}
	dir := a.mediaDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return state.PendingAttachment{}, err
	}
	sum := sha256.Sum256(raw)
	filename := hex.EncodeToString(sum[:16]) + ext
	dst := filepath.Join(dir, filename)
	if _, err := os.Stat(dst); err != nil {
		if err := WriteFileAtomic(dst, raw, 0o600); err != nil {
			return state.PendingAttachment{}, err
		}
	} else {
		// 复贴旧哈希文件时刷新原图与缩略图 mtime，若恰被并发 GC 删去则回落原子补写，彻底消除竞态微窗。
		now := time.Now()
		if err := os.Chtimes(dst, now, now); err != nil {
			if werr := WriteFileAtomic(dst, raw, 0o600); werr != nil {
				return state.PendingAttachment{}, werr
			}
		}
		_ = os.Chtimes(MediaThumbPath(dir, filename, MediaThumbLargeMax), now, now)
		_ = os.Chtimes(MediaThumbPath(dir, filename, MediaThumbSmallMax), now, now)
	}
	if a.RT.HasDispatch() {
		rawCopy := append([]byte(nil), raw...)
		update := a.RT.Dispatch
		go func() {
			generateMediaThumbnails(dir, filename, rawCopy, mediaType)
			update(func() {
				delete(a.Composer.MediaBitmaps.Failed, MediaThumbPath(dir, filename, MediaThumbLargeMax))
				delete(a.Composer.MediaBitmaps.Failed, MediaThumbPath(dir, filename, MediaThumbSmallMax))
				a.Signals.Notify(kit.DomainComposer, kit.DomainChat, kit.DomainOverlays)
			})
		}()
	} else {
		generateMediaThumbnails(dir, filename, raw, mediaType)
	}
	if bmp, err := ui.DecodeBitmap(raw); err == nil {
		a.Composer.MediaBitmaps.Put(filename, bmp, maxMediaBitmapCache)
	}
	if name == "" {
		name = locales.AttachClipboardName() + ext
	}
	a.Composer.NextAttachmentID++
	return state.PendingAttachment{
		Id:        fmt.Sprintf("att-%d", a.Composer.NextAttachmentID),
		Name:      name,
		Kind:      kit.AttachmentKindImage,
		IsImage:   true,
		MediaType: mediaType,
		MediaPath: filename,
	}, nil
}

// loadFileAttachment 读取本地文件或目录：
// - 目录记为文件夹路径附件；
// - 可解码图片落盘进 session-media/ 并保留原磁盘路径（SVG ≤ 512 KiB 按文本读）；
// - 支持抽字的文档（PDF/DOCX/ODT/PPTX/ODP/XLSX/XLSM/XLSB/ODS/ZIP）经 doctext 抽取文字层（上限 12 万字，区分扫描件 ImageOnly，解析失败自动降级 Bodiless）；
// - 可读且 ≤ 512 KiB 的 UTF-8 文本带全文并记录总字数供 >3 万字智能截断；
// - 其余二进制、未知或超大（> 512 KiB）非图片普通文件以零全量读取 Bodiless 挂接，发送时只传名/类型/路径。
func (a *view) loadFileAttachment(path string) (state.PendingAttachment, error) {
	cleanPath := filepath.Clean(path)
	info, err := os.Stat(cleanPath)
	if err != nil {
		return state.PendingAttachment{}, err
	}
	name := filepath.Base(cleanPath)
	if info.IsDir() {
		a.Composer.NextAttachmentID++
		return state.PendingAttachment{
			Id:         fmt.Sprintf("att-%d", a.Composer.NextAttachmentID),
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

	kind := kit.DetectAttachmentKind(name, "")
	if kind == kit.AttachmentKindImage && info.Size() <= MaxImageAttachmentBytes {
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
		// 非位图图片（如 .svg/.ico/.heic/.avif）：SVG 按可读文本抽字，其余降级 bodiless。
		if strings.EqualFold(filepath.Ext(name), ".svg") && len(raw) <= maxTextAttachmentBytes && utf8.Valid(raw) && !kit.LooksBinary(raw) {
			text, truncated, totalChars := doctext.TruncateMaxChars(string(raw), doctext.MaxChars)
			a.Composer.NextAttachmentID++
			return state.PendingAttachment{
				Id: fmt.Sprintf("att-%d", a.Composer.NextAttachmentID), Name: name, Kind: kit.AttachmentKindImage,
				MediaType: "image/svg+xml", SourcePath: cleanPath, TextBody: text, TotalChars: totalChars,
				Truncated: truncated || totalChars > InlineTextChars,
			}, nil
		}
		return a.makeBodilessAttachment(name, kind, sniffFileMIME(raw, name), cleanPath), nil
	}

	// 支持抽字的文档（PDF/DOCX/ODT/PPTX/ODP/XLSX/XLSM/XLSB/ODS/ZIP_LIKE）；损坏或无法抽取的归档自动降级 Bodiless。
	ext := strings.ToLower(filepath.Ext(name))
	if doctext.IsExtractableExt(ext) {
		head := readFileHead(cleanPath, 512)
		mimeType := sniffFileMIME(head, name)
		res, err := doctext.Extract(cleanPath)
		if err != nil || res == nil {
			return a.makeBodilessAttachment(name, kind, mimeType, cleanPath), nil
		}
		a.Composer.NextAttachmentID++
		att := state.PendingAttachment{
			Id:         fmt.Sprintf("att-%d", a.Composer.NextAttachmentID),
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
	a.Composer.NextAttachmentID++
	return state.PendingAttachment{
		Id:         fmt.Sprintf("att-%d", a.Composer.NextAttachmentID),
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
	a.Composer.NextAttachmentID++
	if kind == "" {
		kind = kit.AttachmentKindBinary
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	return state.PendingAttachment{
		Id:         fmt.Sprintf("att-%d", a.Composer.NextAttachmentID),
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

func (a *view) finishMediaBitmapLoad(key string, bmp *ui.Bitmap, err error) {
	a.Composer.MediaBitmaps.Init()
	delete(a.Composer.MediaBitmaps.Loading, key)
	if err != nil || bmp == nil {
		a.Composer.MediaBitmaps.Failed[key] = true
		return
	}
	a.Composer.MediaBitmaps.Put(key, bmp, maxMediaBitmapCache)
}

// mediaBitmapState 查询图片 LRU 缓存（支持 session-media 相对文件名与本地绝对路径）；未命中时后台异步读盘解码。
func (a *view) mediaBitmapState(relOrAbs string) (bmp *ui.Bitmap, loading bool) {
	if relOrAbs == "" {
		return nil, false
	}
	key := filepath.Base(relOrAbs)
	filePath := filepath.Join(a.mediaDir(), key)
	if filepath.IsAbs(relOrAbs) {
		key = filepath.Clean(relOrAbs)
		filePath = key
	}
	if cached, ok := a.Composer.MediaBitmaps.Get(key); ok {
		return cached, false
	}
	if a.Composer.MediaBitmaps.Failed[key] {
		return nil, false
	}
	if !a.RT.HasDispatch() {
		raw, err := os.ReadFile(filePath)
		if err != nil {
			a.finishMediaBitmapLoad(key, nil, err)
			return nil, false
		}
		decoded, err := ui.DecodeBitmap(raw)
		a.finishMediaBitmapLoad(key, decoded, err)
		return decoded, false
	}
	a.Composer.MediaBitmaps.Init()
	if !a.Composer.MediaBitmaps.Loading[key] {
		a.Composer.MediaBitmaps.Loading[key] = true
		update := a.RT.Dispatch
		go func() {
			raw, err := os.ReadFile(filePath)
			var decoded *ui.Bitmap
			if err == nil {
				decoded, err = ui.DecodeBitmap(raw)
			}
			update(func() {
				a.finishMediaBitmapLoad(key, decoded, err)
				a.Signals.Notify(kit.DomainComposer, kit.DomainChat, kit.DomainOverlays)
			})
		}()
	}
	return nil, true
}

// mediaThumbBitmapState 优先读取内存缓存中的缩略图（零同步 os.Stat），未命中时由后台异步解码，缩略图缺失则自动回退原图。
func (a *view) mediaThumbBitmapState(relPath string, maxSide int) (bmp *ui.Bitmap, loading bool) {
	if relPath == "" {
		return nil, false
	}
	if !filepath.IsAbs(relPath) && !strings.EqualFold(filepath.Ext(relPath), ".gif") && a.DataDir != "" {
		if thumb := MediaThumbPath(a.mediaDir(), relPath, maxSide); thumb != "" {
			if cached, ok := a.Composer.MediaBitmaps.Get(thumb); ok {
				return cached, false
			}
			if !a.Composer.MediaBitmaps.Failed[thumb] {
				return a.mediaBitmapState(thumb)
			}
		}
	}
	return a.mediaBitmapState(relPath)
}

// mediaBitmap 读取并缓存 session-media/ 里的位图，未加载完成时返回 nil 并在后台触发解码。
func (a *view) mediaBitmap(relPath string) *ui.Bitmap {
	bmp, _ := a.mediaBitmapState(relPath)
	return bmp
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
