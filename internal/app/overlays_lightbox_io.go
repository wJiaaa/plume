// overlays_lightbox_io.go 负责全屏图片灯箱的原图安全读取、异步图片源缓存、剪贴板写入与原子另存为。
package app

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/markdown"
)

func (a *app) readMediaImageBytes(relOrAbs string) ([]byte, error) {
	if relOrAbs == "" {
		return nil, os.ErrNotExist
	}
	if filepath.IsAbs(relOrAbs) {
		if raw, err := os.ReadFile(relOrAbs); err == nil {
			return raw, nil
		}
	}
	return os.ReadFile(filepath.Join(a.mediaDir(), filepath.Base(relOrAbs)))
}

func (a *app) writeImageToClipboard(raw []byte) error {
	if a.writeClipboardImage != nil {
		return a.writeClipboardImage(raw)
	}
	return mygo.Clipboard.WriteImage(raw)
}

func (a *app) saveLightboxImageWithBytes(cur lightboxImage, raw []byte) {
	if a.saveFileDialog == nil {
		return
	}
	saveDlg, update := a.saveFileDialog, a.update
	defName := cur.title
	if defName == "" {
		defName = "image.png"
	}
	go func() {
		dst, err := saveDlg(mygo.SaveDialogOptions{
			Title:       locales.LightboxSaveDialogTitle(),
			DefaultPath: defName,
		})
		if err != nil || strings.TrimSpace(dst) == "" {
			return
		}
		if wErr := writeFileAtomic(dst, raw, 0o644); wErr != nil {
			update(func() {
				a.pushToast(ui.Toast{Title: locales.LightboxSaveFailedToast(wErr.Error()), Type: "error"})
			})
			return
		}
		update(func() {
			a.pushToast(ui.Toast{Title: locales.LightboxSavedToast(filepath.Base(dst))})
		})
	}()
}

func (a *app) readLightboxImageBytes(image lightboxImage) ([]byte, error) {
	if image.path == "" && image.data != "" {
		return base64.StdEncoding.DecodeString(image.data)
	}
	if image.root == "" {
		return a.readMediaImageBytes(image.path)
	}
	rel, err := filepath.Rel(image.root, image.path)
	if err != nil {
		return nil, err
	}
	path, err := markdown.FileImagePath(image.root, rel)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

// openSingleMarkdownImageLightbox 打开已由 markdown.FileImagePath 校验过的单张工作区/文档图片灯箱。
func (a *app) openSingleMarkdownImageLightbox(root, path, title string) {
	if strings.TrimSpace(path) == "" {
		return
	}
	a.openImageLightbox([]lightboxImage{{title: title, path: path, root: root}}, 0)
}

// openContentImagesLightbox 从一组去重后的会话/工具图片块构造灯箱列表并定位到 index。
func (a *app) openContentImagesLightbox(c *ui.Context, imgs []llm.Content, index int) {
	if len(imgs) == 0 {
		return
	}
	fallback := locales.ChatImageAttachmentFallback()
	if c != nil {
		fallback = locales.In(c.Locale()).ChatImageAttachmentFallback()
	}
	lbImages := make([]lightboxImage, 0, len(imgs))
	for _, img := range imgs {
		p, d := strings.TrimSpace(img.Path), strings.TrimSpace(img.Data)
		title := strings.TrimSpace(img.Name)
		if title == "" {
			if p != "" {
				title = filepath.Base(p)
			} else {
				title = fallback
			}
		}
		lbImages = append(lbImages, lightboxImage{title: title, path: p, data: d})
	}
	a.openImageLightbox(lbImages, index)
}

// markdownImageSourceState 通过 workspace 路径键的异步缓存读取 Markdown 图片，
// 保留 SVG 源并避免不同 workspace 的同名文件互相串用。
type markdownImageEntry struct {
	source  ui.ImageSource
	loading bool
	failed  bool
}

type markdownImageCache struct {
	entries map[string]*markdownImageEntry
}

func (a *app) markdownImageSourceState(root, path string) (source ui.ImageSource, loading bool) {
	clean := filepath.Clean(path)
	if root != "" {
		rel, err := filepath.Rel(root, clean)
		if err != nil {
			return nil, false
		}
		validated, err := markdown.FileImagePath(root, rel)
		if err != nil {
			return nil, false
		}
		clean = validated
	}
	if !filepath.IsAbs(clean) || clean == "." {
		return nil, false
	}
	if a.markdownImages.entries == nil {
		a.markdownImages.entries = make(map[string]*markdownImageEntry)
	}
	entry := a.markdownImages.entries[clean]
	if entry == nil {
		entry = &markdownImageEntry{}
		a.markdownImages.entries[clean] = entry
	}
	if entry.source != nil || entry.failed {
		return entry.source, false
	}
	if entry.loading {
		return nil, true
	}
	if a.update == nil {
		raw, err := os.ReadFile(clean)
		if err == nil {
			entry.source, err = ui.DecodeImage(raw)
		}
		if entry.source == nil {
			entry.failed = true
		}
		return entry.source, false
	}
	entry.loading = true
	update := a.update
	go func() {
		raw, err := os.ReadFile(clean)
		var source ui.ImageSource
		if err == nil {
			source, err = ui.DecodeImage(raw)
		}
		update(func() {
			entry.loading = false
			entry.source = source
			entry.failed = source == nil || err != nil
		})
	}()
	return nil, true
}

// inlineImageBitmapState 以内容键查询或异步解码 base64 内联图片，复用 mediaBitmaps LRU 缓存且不阻塞渲染线程。
func (a *app) inlineImageBitmapState(data string) (*ui.Bitmap, bool) {
	if data == "" {
		return nil, false
	}
	key := "inline:" + data
	if len(data) > 256 {
		sum := sha256.Sum256([]byte(data))
		key = "inline:" + hex.EncodeToString(sum[:16])
	}
	if cached, ok := a.mediaBitmaps.get(key); ok {
		return cached, false
	}
	if a.mediaBitmaps.failed[key] {
		return nil, false
	}
	decode := func(rawB64 string) (*ui.Bitmap, error) {
		raw, err := base64.StdEncoding.DecodeString(rawB64)
		if err != nil {
			return nil, err
		}
		return ui.DecodeBitmap(raw)
	}
	if a.update == nil {
		bmp, err := decode(data)
		a.finishMediaBitmapLoad(key, bmp, err)
		return bmp, false
	}
	a.mediaBitmaps.init()
	if !a.mediaBitmaps.loading[key] {
		a.mediaBitmaps.loading[key] = true
		update, payload := a.update, data
		go func() {
			bmp, err := decode(payload)
			update(func() { a.finishMediaBitmapLoad(key, bmp, err) })
		}()
	}
	return nil, true
}
