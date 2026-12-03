// overlays_lightbox_io.go 负责全屏图片灯箱的原图安全读取、异步图片源缓存、剪贴板写入与原子另存为。
package overlays

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/desktop/media"
	"plume/internal/app/state"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
)

func (a *view) readMediaImageBytes(relOrAbs string) ([]byte, error) {
	if relOrAbs == "" {
		return nil, os.ErrNotExist
	}
	if filepath.IsAbs(relOrAbs) {
		if raw, err := os.ReadFile(relOrAbs); err == nil {
			return raw, nil
		}
	}
	return os.ReadFile(filepath.Join(media.MediaDir(a.App), filepath.Base(relOrAbs)))
}

func (a *view) writeImageToClipboard(raw []byte) error {
	if a.WriteClipboardImage != nil {
		return a.WriteClipboardImage(raw)
	}
	return mygo.Clipboard.WriteImage(raw)
}

func (a *view) saveLightboxImageWithBytes(cur state.LightboxImage, raw []byte) {
	if a.SaveFileDialog == nil {
		return
	}
	saveDlg, update := a.SaveFileDialog, a.Update
	defName := cur.Title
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
		if wErr := media.WriteFileAtomic(dst, raw, 0o644); wErr != nil {
			update(func() {
				a.PushToast(ui.Toast{Title: locales.LightboxSaveFailedToast(wErr.Error()), Type: "error"})
			})
			return
		}
		update(func() {
			a.PushToast(ui.Toast{Title: locales.LightboxSavedToast(filepath.Base(dst))})
		})
	}()
}

func (a *view) readLightboxImageBytes(image state.LightboxImage) ([]byte, error) {
	if image.Root == "" {
		return a.readMediaImageBytes(image.Path)
	}
	rel, err := filepath.Rel(image.Root, image.Path)
	if err != nil {
		return nil, err
	}
	path, err := markdown.FileImagePath(image.Root, rel)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

// openSingleMarkdownImageLightbox 打开已由 markdown.FileImagePath 校验过的单张工作区/文档图片灯箱。
func (a *view) openSingleMarkdownImageLightbox(root, path, title string) {
	if strings.TrimSpace(path) == "" {
		return
	}
	a.OpenImageLightbox([]state.LightboxImage{{Title: title, Path: path, Root: root}}, 0)
}

func (a *view) markdownImageSourceState(root, path string) (source ui.ImageSource, loading bool) {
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
	if a.MarkdownImages.Entries == nil {
		a.MarkdownImages.Entries = make(map[string]*state.MarkdownImageEntry)
	}
	entry := a.MarkdownImages.Entries[clean]
	if entry == nil {
		entry = &state.MarkdownImageEntry{}
		a.MarkdownImages.Entries[clean] = entry
	}
	if entry.Source != nil || entry.Failed {
		return entry.Source, false
	}
	if entry.Loading {
		return nil, true
	}
	if a.Update == nil {
		raw, err := os.ReadFile(clean)
		if err == nil {
			entry.Source, err = ui.DecodeImage(raw)
		}
		if entry.Source == nil {
			entry.Failed = true
		}
		return entry.Source, false
	}
	entry.Loading = true
	update := a.Update
	go func() {
		raw, err := os.ReadFile(clean)
		var source ui.ImageSource
		if err == nil {
			source, err = ui.DecodeImage(raw)
		}
		update(func() {
			entry.Loading = false
			entry.Source = source
			entry.Failed = source == nil || err != nil
		})
	}()
	return nil, true
}
