package main

import (
	"container/list"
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

	"plume/internal/llm"
	"plume/internal/locales"
)

const (
	maxImageAttachmentBytes = 10 * 1024 * 1024 // 10 MiB
	maxTextAttachmentBytes  = 512 * 1024       // 512 KiB
	maxMediaBitmapCache     = 48
)

type mediaBitmapEntry struct {
	key string
	bmp *ui.Bitmap
}

// mediaBitmapCache 以固定容量 LRU 缓存已解码的会话图片，并记录异步加载中与失败项。
type mediaBitmapCache struct {
	order   *list.List
	entries map[string]*list.Element
	loading map[string]bool
	failed  map[string]bool
}

func (c *mediaBitmapCache) init() {
	if c.order == nil {
		c.order = list.New()
	}
	if c.entries == nil {
		c.entries = map[string]*list.Element{}
	}
	if c.loading == nil {
		c.loading = map[string]bool{}
	}
	if c.failed == nil {
		c.failed = map[string]bool{}
	}
}

func (c *mediaBitmapCache) get(key string) (*ui.Bitmap, bool) {
	if c.entries == nil {
		return nil, false
	}
	el, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(el)
	return el.Value.(*mediaBitmapEntry).bmp, true
}

func (c *mediaBitmapCache) put(key string, bmp *ui.Bitmap, limit int) {
	c.init()
	delete(c.loading, key)
	delete(c.failed, key)
	if el, ok := c.entries[key]; ok {
		el.Value.(*mediaBitmapEntry).bmp = bmp
		c.order.MoveToFront(el)
		return
	}
	el := c.order.PushFront(&mediaBitmapEntry{key: key, bmp: bmp})
	c.entries[key] = el
	for limit > 0 && c.order.Len() > limit {
		tail := c.order.Back()
		if tail == nil {
			break
		}
		c.order.Remove(tail)
		delete(c.entries, tail.Value.(*mediaBitmapEntry).key)
	}
}

func (c *mediaBitmapCache) len() int {
	return len(c.entries)
}

// pendingAttachment 是输入框上挂着、尚未发出的附件（图片或文本文件）。
type pendingAttachment struct {
	id        string
	name      string
	isImage   bool
	mediaType string
	// 图片已内容寻址落盘在 <dataDir>/session-media/<mediaPath>
	mediaPath string
	// 本地磁盘原路径（非图片文件点击芯片直达文件预览/访达）
	sourcePath string
	// 文本文件内容（发送时拼进用户消息正文）
	textBody string
}

func (a *app) mediaDir() string {
	return filepath.Join(a.dataDir, "session-media")
}

// saveImageAttachment 把图片字节按内容哈希存进 session-media/，返回待发附件。
func (a *app) saveImageAttachment(name string, raw []byte, mediaType string) (pendingAttachment, error) {
	if len(raw) == 0 {
		return pendingAttachment{}, errors.New(locales.AttachImageEmpty())
	}
	if len(raw) > maxImageAttachmentBytes {
		return pendingAttachment{}, errors.New(locales.AttachImageTooLarge())
	}
	if mediaType == "" {
		mediaType = detectImageMediaType(raw, name)
	}
	ext := extForImageMediaType(mediaType)
	if ext == "" {
		return pendingAttachment{}, errors.New(locales.AttachImageUnsupported(mediaType))
	}
	dir := a.mediaDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return pendingAttachment{}, err
	}
	sum := sha256.Sum256(raw)
	filename := hex.EncodeToString(sum[:16]) + ext
	dst := filepath.Join(dir, filename)
	if _, err := os.Stat(dst); err != nil {
		if err := writeFileAtomic(dst, raw, 0o600); err != nil {
			return pendingAttachment{}, err
		}
	} else {
		// 复贴旧哈希文件时刷新原图与缩略图 mtime，若恰被并发 GC 删去则回落原子补写，彻底消除竞态微窗。
		now := time.Now()
		if err := os.Chtimes(dst, now, now); err != nil {
			if werr := writeFileAtomic(dst, raw, 0o600); werr != nil {
				return pendingAttachment{}, werr
			}
		}
		_ = os.Chtimes(mediaThumbPath(dir, filename, mediaThumbLargeMax), now, now)
		_ = os.Chtimes(mediaThumbPath(dir, filename, mediaThumbSmallMax), now, now)
	}
	if a.update != nil {
		rawCopy := append([]byte(nil), raw...)
		update := a.update
		go func() {
			generateMediaThumbnails(dir, filename, rawCopy, mediaType)
			update(func() {
				delete(a.mediaBitmaps.failed, mediaThumbPath(dir, filename, mediaThumbLargeMax))
				delete(a.mediaBitmaps.failed, mediaThumbPath(dir, filename, mediaThumbSmallMax))
			})
		}()
	} else {
		generateMediaThumbnails(dir, filename, raw, mediaType)
	}
	if bmp, err := ui.DecodeBitmap(raw); err == nil {
		a.mediaBitmaps.put(filename, bmp, maxMediaBitmapCache)
	}
	if name == "" {
		name = locales.AttachClipboardName() + ext
	}
	a.nextAttachmentID++
	return pendingAttachment{
		id:        fmt.Sprintf("att-%d", a.nextAttachmentID),
		name:      name,
		isImage:   true,
		mediaType: mediaType,
		mediaPath: filename,
	}, nil
}

// loadFileAttachment 读取本地文件：图片落盘进 session-media/，UTF-8 文本文件作为文本片段附上。
func (a *app) loadFileAttachment(path string) (pendingAttachment, error) {
	info, err := os.Stat(path)
	if err != nil {
		return pendingAttachment{}, err
	}
	if info.IsDir() {
		return pendingAttachment{}, errors.New(locales.AttachFolderUnsupported(filepath.Base(path)))
	}
	name := filepath.Base(path)
	if !info.Mode().IsRegular() {
		return pendingAttachment{}, errors.New(locales.AttachBinaryUnsupported(name))
	}
	// 先按磁盘体积拦截超大文件，避免在 UI 主线程把大归档/视频整文件读入内存导致卡死或 OOM。
	if info.Size() > maxImageAttachmentBytes {
		return pendingAttachment{}, errors.New(locales.AttachTextTooLarge(name))
	}
	if info.Size() > maxTextAttachmentBytes {
		f, err := os.Open(path)
		if err != nil {
			return pendingAttachment{}, err
		}
		var head [512]byte
		n, _ := f.Read(head[:])
		_ = f.Close()
		if extForImageMediaType(detectImageMediaType(head[:n], name)) == "" {
			return pendingAttachment{}, errors.New(locales.AttachTextTooLarge(name))
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return pendingAttachment{}, err
	}
	if mt := detectImageMediaType(raw, name); extForImageMediaType(mt) != "" {
		return a.saveImageAttachment(name, raw, mt)
	}
	if len(raw) > maxTextAttachmentBytes {
		return pendingAttachment{}, errors.New(locales.AttachTextTooLarge(name))
	}
	if !utf8.Valid(raw) {
		return pendingAttachment{}, errors.New(locales.AttachBinaryUnsupported(name))
	}
	a.nextAttachmentID++
	return pendingAttachment{
		id:         fmt.Sprintf("att-%d", a.nextAttachmentID),
		name:       name,
		isImage:    false,
		sourcePath: filepath.Clean(path),
		textBody:   string(raw),
	}, nil
}

func (a *app) finishMediaBitmapLoad(key string, bmp *ui.Bitmap, err error) {
	a.mediaBitmaps.init()
	delete(a.mediaBitmaps.loading, key)
	if err != nil || bmp == nil {
		a.mediaBitmaps.failed[key] = true
		return
	}
	a.mediaBitmaps.put(key, bmp, maxMediaBitmapCache)
}

// mediaBitmapState 查询图片 LRU 缓存（支持 session-media 相对文件名与本地绝对路径）；未命中时后台异步读盘解码。
func (a *app) mediaBitmapState(relOrAbs string) (bmp *ui.Bitmap, loading bool) {
	if relOrAbs == "" {
		return nil, false
	}
	key := filepath.Base(relOrAbs)
	filePath := filepath.Join(a.mediaDir(), key)
	if filepath.IsAbs(relOrAbs) {
		key = filepath.Clean(relOrAbs)
		filePath = key
	}
	if cached, ok := a.mediaBitmaps.get(key); ok {
		return cached, false
	}
	if a.mediaBitmaps.failed[key] {
		return nil, false
	}
	if a.update == nil {
		raw, err := os.ReadFile(filePath)
		if err != nil {
			a.finishMediaBitmapLoad(key, nil, err)
			return nil, false
		}
		decoded, err := ui.DecodeBitmap(raw)
		a.finishMediaBitmapLoad(key, decoded, err)
		return decoded, false
	}
	a.mediaBitmaps.init()
	if !a.mediaBitmaps.loading[key] {
		a.mediaBitmaps.loading[key] = true
		update := a.update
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
func (a *app) mediaThumbBitmapState(relPath string, maxSide int) (bmp *ui.Bitmap, loading bool) {
	if relPath == "" {
		return nil, false
	}
	if !filepath.IsAbs(relPath) && !strings.EqualFold(filepath.Ext(relPath), ".gif") && a.dataDir != "" {
		if thumb := mediaThumbPath(a.mediaDir(), relPath, maxSide); thumb != "" {
			if cached, ok := a.mediaBitmaps.get(thumb); ok {
				return cached, false
			}
			if !a.mediaBitmaps.failed[thumb] {
				return a.mediaBitmapState(thumb)
			}
		}
	}
	return a.mediaBitmapState(relPath)
}

// mediaBitmap 读取并缓存 session-media/ 里的位图，未加载完成时返回 nil 并在后台触发解码。
func (a *app) mediaBitmap(relPath string) *ui.Bitmap {
	bmp, _ := a.mediaBitmapState(relPath)
	return bmp
}

// composeOutgoingPayload 把用户文字、单条引用文本和待发附件整理成最终发给 agent 的文本与图片块。
func composeOutgoingPayload(text, quote string, atts []pendingAttachment) (outText string, images []llm.Content) {
	var quotes []draftQuote
	if q := strings.TrimSpace(quote); q != "" {
		quotes = []draftQuote{{text: q}}
	}
	return composeOutgoingPayloadWithQuotes(text, quotes, atts)
}

// composeOutgoingPayloadWithQuotes 把用户文字、多条对话引用和待发附件整理成最终发给 agent 的文本与图片块。
func composeOutgoingPayloadWithQuotes(text string, quotes []draftQuote, atts []pendingAttachment) (outText string, images []llm.Content) {
	var parts []string
	for _, item := range quotes {
		if q := strings.TrimSpace(item.text); q != "" {
			quoted := "> " + strings.ReplaceAll(q, "\n", "\n> ")
			parts = append(parts, quoted)
		}
	}
	for _, att := range atts {
		if att.isImage {
			images = append(images, llm.Content{
				Type:      "image",
				MediaType: att.mediaType,
				Path:      att.mediaPath,
				Name:      att.name,
			})
			continue
		}
		parts = append(parts, fmt.Sprintf("```text\n// 附件：%s\n%s\n```", att.name, strings.TrimRight(att.textBody, "\n")))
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
