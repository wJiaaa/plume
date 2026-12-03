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
	"plume/internal/infra/locales"
)

const (
	MaxImageAttachmentBytes = 10 * 1024 * 1024 // 10 MiB
	maxTextAttachmentBytes  = 512 * 1024       // 512 KiB
	maxMediaBitmapCache     = 48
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
		IsImage:   true,
		MediaType: mediaType,
		MediaPath: filename,
	}, nil
}

// loadFileAttachment 读取本地文件：图片落盘进 session-media/，UTF-8 文本文件作为文本片段附上。
func (a *view) loadFileAttachment(path string) (state.PendingAttachment, error) {
	info, err := os.Stat(path)
	if err != nil {
		return state.PendingAttachment{}, err
	}
	if info.IsDir() {
		return state.PendingAttachment{}, errors.New(locales.AttachFolderUnsupported(filepath.Base(path)))
	}
	name := filepath.Base(path)
	if !info.Mode().IsRegular() {
		return state.PendingAttachment{}, errors.New(locales.AttachBinaryUnsupported(name))
	}
	// 先按磁盘体积拦截超大文件，避免在 UI 主线程把大归档/视频整文件读入内存导致卡死或 OOM。
	if info.Size() > MaxImageAttachmentBytes {
		return state.PendingAttachment{}, errors.New(locales.AttachTextTooLarge(name))
	}
	if info.Size() > maxTextAttachmentBytes {
		f, err := os.Open(path)
		if err != nil {
			return state.PendingAttachment{}, err
		}
		var head [512]byte
		n, _ := f.Read(head[:])
		_ = f.Close()
		if extForImageMediaType(detectImageMediaType(head[:n], name)) == "" {
			return state.PendingAttachment{}, errors.New(locales.AttachTextTooLarge(name))
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return state.PendingAttachment{}, err
	}
	if mt := detectImageMediaType(raw, name); extForImageMediaType(mt) != "" {
		return a.saveImageAttachment(name, raw, mt)
	}
	if len(raw) > maxTextAttachmentBytes {
		return state.PendingAttachment{}, errors.New(locales.AttachTextTooLarge(name))
	}
	if !utf8.Valid(raw) {
		return state.PendingAttachment{}, errors.New(locales.AttachBinaryUnsupported(name))
	}
	a.NextAttachmentID++
	return state.PendingAttachment{
		Id:         fmt.Sprintf("att-%d", a.NextAttachmentID),
		Name:       name,
		IsImage:    false,
		SourcePath: filepath.Clean(path),
		TextBody:   string(raw),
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

// composeOutgoingPayload 把用户文字、单条引用文本和待发附件整理成最终发给 agent 的文本与图片块。
func ComposeOutgoingPayload(text, quote string, atts []state.PendingAttachment) (outText string, images []llm.Content) {
	var quotes []state.DraftQuote
	if q := strings.TrimSpace(quote); q != "" {
		quotes = []state.DraftQuote{{Text: q}}
	}
	return ComposeOutgoingPayloadWithQuotes(text, quotes, atts)
}

// composeOutgoingPayloadWithQuotes 把用户文字、多条对话引用和待发附件整理成最终发给 agent 的文本与图片块。
func ComposeOutgoingPayloadWithQuotes(text string, quotes []state.DraftQuote, atts []state.PendingAttachment) (outText string, images []llm.Content) {
	var parts []string
	for _, item := range quotes {
		if q := strings.TrimSpace(item.Text); q != "" {
			quoted := "> " + strings.ReplaceAll(q, "\n", "\n> ")
			parts = append(parts, quoted)
		}
	}
	for _, att := range atts {
		if att.IsImage {
			images = append(images, llm.Content{
				Type:      "image",
				MediaType: att.MediaType,
				Path:      att.MediaPath,
				Name:      att.Name,
			})
			continue
		}
		parts = append(parts, fmt.Sprintf("```text\n// 附件：%s\n%s\n```", att.Name, strings.TrimRight(att.TextBody, "\n")))
	}
	if t := strings.TrimSpace(text); t != "" {
		parts = append(parts, t)
	}
	return strings.Join(parts, "\n\n"), images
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
