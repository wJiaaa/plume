// overlays_lightbox_io.go 负责全屏图片灯箱的原图安全读取、异步图片源缓存、剪贴板写入与原子另存为。
package main

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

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
