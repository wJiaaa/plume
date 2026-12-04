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
	"plume/internal/core/llm"
	"plume/internal/infra/doctext"
	"plume/internal/infra/locales"
)

const (
	MaxImageAttachmentBytes = 10 * 1024 * 1024 // 10 MiB
	maxMediaBitmapCache     = 48
	MaxAttachmentsPerBatch  = 8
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
	if a.Update != nil {
		rawCopy := append([]byte(nil), raw...)
		update := a.Update
		go func() {
			generateMediaThumbnails(dir, filename, rawCopy, mediaType)
			update(func() {
				delete(a.MediaBitmaps.Failed, MediaThumbPath(dir, filename, MediaThumbLargeMax))
				delete(a.MediaBitmaps.Failed, MediaThumbPath(dir, filename, MediaThumbSmallMax))
			})
		}()
	} else {
		generateMediaThumbnails(dir, filename, raw, mediaType)
	}
	if bmp, err := ui.DecodeBitmap(raw); err == nil {
		a.MediaBitmaps.Put(filename, bmp, maxMediaBitmapCache)
	}
	if name == "" {
		name = locales.AttachClipboardName() + ext
	}
	a.NextAttachmentID++
	return state.PendingAttachment{
		Id:        fmt.Sprintf("att-%d", a.NextAttachmentID),
		Name:      name,
		Kind:      "image",
		IsImage:   true,
		MediaType: mediaType,
		MediaPath: filename,
	}, nil
}

// loadFileAttachment 读取本地文件或目录：
// - 目录保留为 folder 路径附件；
// - 图片落盘进 session-media/；
// - 可抽字文档（PDF/Office/ODS/ZIP_LIKE）经 doctext 抽取文字层（上限 12 万字，区分扫描件 ImageOnly）；
// - 文本文件不设 512KB 粗暴拒收，抽取至 12 万字并记录总字数供智能截断；
// - 不可抽字二进制保留为 Bodiless 路径引用，不再拒收报错。
func (a *view) loadFileAttachment(path string) (state.PendingAttachment, error) {
	cleanPath := filepath.Clean(path)
	info, err := os.Stat(cleanPath)
	if err != nil {
		return state.PendingAttachment{}, err
	}
	name := filepath.Base(cleanPath)
	if info.IsDir() {
		a.NextAttachmentID++
		return state.PendingAttachment{
			Id:         fmt.Sprintf("att-%d", a.NextAttachmentID),
			Name:       name,
			Kind:       "folder",
			IsFolder:   true,
			SourcePath: cleanPath,
			Bodiless:   true,
		}, nil
	}
	if !info.Mode().IsRegular() {
		return state.PendingAttachment{}, errors.New(locales.AttachBinaryUnsupported(name))
	}

	ext := strings.ToLower(filepath.Ext(name))
	kind := classifyAttachmentKind(ext)

	// 1. 图片优先走 session-media 持久化管线（保留 10MiB 上限）。
	if isImageExt(ext) {
		if info.Size() > MaxImageAttachmentBytes {
			return state.PendingAttachment{}, errors.New(locales.AttachImageTooLarge())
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
	}

	// 2. 支持抽字的文档（PDF/DOCX/ODT/PPTX/ODP/XLSX/XLSM/XLSB/ODS/ZIP_LIKE）。
	if doctext.IsExtractableExt(ext) {
		a.NextAttachmentID++
		att := state.PendingAttachment{
			Id:         fmt.Sprintf("att-%d", a.NextAttachmentID),
			Name:       name,
			Kind:       kind,
			SourcePath: cleanPath,
		}
		res, err := doctext.Extract(cleanPath)
		if err != nil || res == nil {
			att.Bodiless = true
			return att, nil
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

	// 3. 普通文件超过 10 MiB 在读取前即拦截（零 OOM），避免把大体积二进制/日志整文件读入内存。
	if info.Size() > MaxImageAttachmentBytes {
		return state.PendingAttachment{}, errors.New(locales.AttachImageTooLarge())
	}

	raw, err := os.ReadFile(cleanPath)
	if err != nil {
		return state.PendingAttachment{}, err
	}
	if mt := detectImageMediaType(raw, name); extForImageMediaType(mt) != "" && info.Size() <= MaxImageAttachmentBytes {
		att, err := a.saveImageAttachment(name, raw, mt)
		if err != nil {
			return state.PendingAttachment{}, err
		}
		att.SourcePath = cleanPath
		return att, nil
	}

	// 4. 二进制探测（前 8192 字节含 NUL 或 C0 控制字符 >5%）：保留路径引用，不拒收。
	if doctext.LooksBinary(raw) || !utf8.Valid(raw) {
		a.NextAttachmentID++
		return state.PendingAttachment{
			Id:         fmt.Sprintf("att-%d", a.NextAttachmentID),
			Name:       name,
			Kind:       "binary",
			MediaType:  http.DetectContentType(raw),
			SourcePath: cleanPath,
			Bodiless:   true,
		}, nil
	}

	// 5. 纯文本 / 代码 / CSV：抽取至 12 万字，超 3 万字在发送时智能截断为 4000 字 + 磁盘路径。
	text, truncated, totalChars := doctext.TruncateMaxChars(string(raw), doctext.MaxChars)
	a.NextAttachmentID++
	return state.PendingAttachment{
		Id:         fmt.Sprintf("att-%d", a.NextAttachmentID),
		Name:       name,
		Kind:       kind,
		SourcePath: cleanPath,
		TextBody:   text,
		TotalChars: totalChars,
		Truncated:  truncated || totalChars > InlineTextChars,
	}, nil
}

func (a *view) finishMediaBitmapLoad(key string, bmp *ui.Bitmap, err error) {
	a.MediaBitmaps.Init()
	delete(a.MediaBitmaps.Loading, key)
	if err != nil || bmp == nil {
		a.MediaBitmaps.Failed[key] = true
		return
	}
	a.MediaBitmaps.Put(key, bmp, maxMediaBitmapCache)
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
	if cached, ok := a.MediaBitmaps.Get(key); ok {
		return cached, false
	}
	if a.MediaBitmaps.Failed[key] {
		return nil, false
	}
	if a.Update == nil {
		raw, err := os.ReadFile(filePath)
		if err != nil {
			a.finishMediaBitmapLoad(key, nil, err)
			return nil, false
		}
		decoded, err := ui.DecodeBitmap(raw)
		a.finishMediaBitmapLoad(key, decoded, err)
		return decoded, false
	}
	a.MediaBitmaps.Init()
	if !a.MediaBitmaps.Loading[key] {
		a.MediaBitmaps.Loading[key] = true
		update := a.Update
		go func() {
			raw, err := os.ReadFile(filePath)
			var decoded *ui.Bitmap
			if err == nil {
				decoded, err = ui.DecodeBitmap(raw)
			}
			update(func() {
				a.finishMediaBitmapLoad(key, decoded, err)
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
			if cached, ok := a.MediaBitmaps.Get(thumb); ok {
				return cached, false
			}
			if !a.MediaBitmaps.Failed[thumb] {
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

// ComposeOutgoingPayload 把用户文字、单条引用文本和待发附件整理成最终发给 agent 的文本与图片块。
func ComposeOutgoingPayload(text, quote string, atts []state.PendingAttachment) (outText string, images []llm.Content) {
	var quotes []state.DraftQuote
	if q := strings.TrimSpace(quote); q != "" {
		quotes = []state.DraftQuote{{Text: q}}
	}
	return ComposeOutgoingPayloadWithQuotes(text, quotes, atts)
}

func isImageExt(ext string) bool {
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return true
	default:
		return false
	}
}

func classifyAttachmentKind(ext string) string {
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp":
		return "image"
	case ".pdf":
		return "pdf"
	case ".docx", ".odt":
		return "document"
	case ".pptx", ".odp":
		return "presentation"
	case ".xlsx", ".xlsm", ".xlsb", ".ods", ".csv", ".tsv":
		return "spreadsheet"
	default:
		if doctext.IsZipLikeExt(ext) {
			return "archive"
		}
		return "text"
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
