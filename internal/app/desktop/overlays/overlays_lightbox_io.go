// overlays_lightbox_io.go 负责全屏图片灯箱的原图安全读取、异步图片源缓存、剪贴板写入与原子另存为。
package overlays

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	deskannotate "plume/internal/app/desktop/annotate"
	"plume/internal/app/desktop/media"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func currentUIContextSafe() (c *ui.Context) { defer func() { _ = recover() }(); return ui.Current() }
func currentLocaleSafe() string {
	if c := currentUIContextSafe(); c != nil {
		return c.Locale()
	}
	return ""
}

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
	if a.Host.WriteClipboardImage != nil {
		return a.Host.WriteClipboardImage(raw)
	}
	return mygo.Clipboard.WriteImage(raw)
}

func (a *view) saveLightboxImageWithBytes(cur state.LightboxImage, raw []byte) {
	if a.Host.SaveFileDialog == nil {
		return
	}
	saveDlg, update, defName := a.Host.SaveFileDialog, a.RT.Dispatch, cur.Title
	if defName == "" {
		defName = "image.png"
	}
	go func() {
		dst, err := saveDlg(mygo.SaveDialogOptions{Title: locales.LightboxSaveDialogTitle(), DefaultPath: defName})
		if err != nil || strings.TrimSpace(dst) == "" {
			return
		}
		if wErr := media.WriteFileAtomic(dst, raw, 0o644); wErr != nil {
			update(func() { a.PushToast(ui.Toast{Title: locales.LightboxSaveFailedToast(wErr.Error()), Type: "error"}) })
			return
		}
		update(func() { a.PushToast(ui.Toast{Title: locales.LightboxSavedToast(filepath.Base(dst))}) })
	}()
}

func (a *view) copyLightboxImage(cur state.LightboxImage, m locales.Messages) bool {
	raw, err := a.readLightboxImageBytes(cur)
	if err != nil {
		a.PushToast(ui.Toast{Title: m.LightboxCopyFailedToast(err.Error()), Type: "error"})
		return false
	}
	if err := a.writeImageToClipboard(raw); err != nil {
		if a.Host.SaveFileDialog != nil {
			a.PushToast(ui.Toast{Title: m.LightboxCopyFallbackSaveToast()})
			a.saveLightboxImageWithBytes(cur, raw)
			return false
		}
		a.PushToast(ui.Toast{Title: m.LightboxCopyFailedToast(err.Error()), Type: "error"})
		return false
	}
	return true
}

func (a *view) openLightboxAnnotate(cur state.LightboxImage, m locales.Messages, openAnnotate func(string, bool, string)) {
	src := cur.Path
	if src == "" && cur.Data != "" {
		src = "data:image/png;base64," + cur.Data
	} else if cur.Root != "" {
		rel, err := filepath.Rel(cur.Root, cur.Path)
		if err != nil {
			a.PushToast(ui.Toast{Title: m.LightboxReadSourceFailedToast(err.Error()), Type: "error"})
			return
		}
		validated, err := markdown.FileImagePath(cur.Root, rel)
		if err != nil {
			a.PushToast(ui.Toast{Title: m.LightboxReadSourceFailedToast(err.Error()), Type: "error"})
			return
		}
		src = validated
	}
	host := a.host.orEmpty()
	if cur.OnAttach != nil && host.Annotate != nil {
		deskannotate.OpenWithCallback(a.App, host.Annotate, src, a.ActiveSessionID(), cur.OnAttach)
		return
	}
	openAnnotate(src, cur.FromBubble, a.ActiveSessionID())
}

func (a *view) saveLightboxImage(cur state.LightboxImage, m locales.Messages) {
	if a.Host.SaveFileDialog == nil {
		return
	}
	raw, err := a.readLightboxImageBytes(cur)
	if err != nil {
		a.PushToast(ui.Toast{Title: m.LightboxReadSourceFailedToast(err.Error()), Type: "error"})
		return
	}
	a.saveLightboxImageWithBytes(cur, raw)
}

func (a *view) buildLightboxPager(
	p theme.Palette, winSize ui.Reader[ui.Size], curLB func() *state.ImageLightboxState,
	idxSig *ui.Signal[int], leavingReader func() bool, bindFadeEffect func(ui.Element, bool),
	stepIndex func(int), m locales.Messages, reduced bool,
) {
	glassPillBg, glassPillBorder, white := s.RGBA(20, 20, 22, 0.72), s.RGBA(255, 255, 255, 0.14), s.RGB(255, 255, 255)
	pagerWrap := ui.Row().Key("lightbox-pager-wrap").Style(
		s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(22), s.Justify(s.Center),
	).PassThrough(true).IgnoreInput(leavingReader).AccessHidden(leavingReader)
	bindFadeEffect(pagerWrap, false)
	pagerWrap.Children(func() {
		ui.Row().Key("lightbox-pager").Style(
			s.Height(30), s.Padding(0, 12), s.Radius(15), s.Background(glassPillBg),
			s.BorderWidth(1), s.BorderColor(glassPillBorder), s.Align(s.Center), s.Justify(s.Center),
		).Children(func() {
			ui.Text(func() string {
				a.Signals.Watch(kit.DomainOverlays)
				return fmt.Sprintf("%d / %d", idxSig.Get()+1, len(curLB().Images))
			}).Style(s.FontSize(12.5), s.TextColor(s.RGBA(255, 255, 255, 0.88)), s.FontFeatures("tnum"), s.SingleLine(true))
		})
	})
	navTopFn := func() s.Length { return s.Px(max(float32(60), (winSize.Get().Height-36)/2)) }
	buildNavBtn := func(key string, isPrev bool, ic *ui.SVG, label string, delta int) {
		sideAttr := s.Right(20)
		if isPrev {
			sideAttr = s.Left(20)
		}
		btn := ui.ButtonBase().Key(key).Style(
			s.Position(s.Absolute), sideAttr, s.Top(navTopFn), s.Width(36), s.Height(36), s.Radius(18),
			s.Background(glassPillBg), s.BorderWidth(1), s.BorderColor(glassPillBorder),
			s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.Hover(s.Background(s.RGBA(255, 255, 255, 0.24))),
		).Group().Label(label).IgnoreInput(leavingReader).AccessHidden(leavingReader)
		p.Hover(btn)
		bindFadeEffect(btn, false)
		btn.Children(func() { kit.AnimatedIconGroup(key+"-ic", ic, 18, white, reduced) })
		btn.OnClick(func() { stepIndex(delta) })
	}
	buildNavBtn("lightbox-prev", true, icons.ChevronLeft, m.LightboxPrev(), -1)
	buildNavBtn("lightbox-next", false, icons.Chevron, m.LightboxNext(), 1)
}

func (a *view) readLightboxImageBytes(image state.LightboxImage) ([]byte, error) {
	if image.Path == "" && image.Data != "" {
		return base64.StdEncoding.DecodeString(image.Data)
	}
	var (
		raw []byte
		err error
	)
	if image.Root != "" || filepath.IsAbs(image.Path) {
		validated, ok := media.ResolveMarkdownLocalImagePath(a.App, image.Root, image.Path)
		if !ok {
			err = os.ErrPermission
		} else {
			raw, err = os.ReadFile(validated)
		}
	} else {
		raw, err = a.readMediaImageBytes(image.Path)
	}
	if err != nil && image.Data != "" {
		return base64.StdEncoding.DecodeString(image.Data)
	}
	return raw, err
}

// openSingleMarkdownImageLightbox 打开已校验的单张工作区/文档图片灯箱，按窗口上下文自动归属独立会话窗或独立面板窗。
func (a *view) openSingleMarkdownImageLightbox(root, path, title string) {
	if strings.TrimSpace(path) == "" {
		return
	}
	a.OpenImageLightboxFor(WindowOverlayPaneID(a.App), []state.LightboxImage{{Title: title, Path: path, Root: root}}, 0)
	a.Signals.Notify(kit.DomainOverlays)
}

// openContentImagesLightbox 从一组去重后的会话/工具图片块构造灯箱列表并定位到 index，按窗口上下文自动归属独立窗。
func (a *view) openContentImagesLightbox(imgs []llm.Content, index int) {
	a.openContentImagesLightboxFor(WindowOverlayPaneID(a.App), imgs, index)
}

func (a *view) openContentImagesLightboxFor(paneID string, imgs []llm.Content, index int) {
	if len(imgs) == 0 {
		return
	}
	fallback := locales.ChatImageAttachmentFallback()
	if loc := currentLocaleSafe(); loc != "" {
		fallback = locales.In(loc).ChatImageAttachmentFallback()
	}
	lbImages := make([]state.LightboxImage, 0, len(imgs))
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
		lbImages = append(lbImages, state.LightboxImage{Title: title, Path: p, Data: d, FromBubble: true})
	}
	if paneID != "" {
		a.OpenImageLightboxFor(paneID, lbImages, index)
	} else {
		a.OpenImageLightbox(lbImages, index)
	}
	a.Signals.Notify(kit.DomainOverlays)
}

func (a *view) resolveLightboxSource(cur state.LightboxImage) (ui.ImageSource, bool) {
	var source ui.ImageSource
	var loading bool
	if cur.Path == "" && cur.Data != "" {
		source, loading = a.inlineImageSourceState(cur.Data)
	} else if cur.Root != "" || filepath.IsAbs(cur.Path) {
		source, loading = a.markdownImageSourceState(cur.Root, cur.Path)
	} else {
		var bmp *ui.Bitmap
		bmp, loading = media.MediaBitmapState(a.App, cur.Path)
		source = bmp
	}
	if source == nil && !loading && cur.Path != "" && cur.Data != "" {
		source, loading = a.inlineImageSourceState(cur.Data)
	}
	return source, loading
}

func (a *view) markdownImageSourceState(root, path string) (source ui.ImageSource, loading bool) {
	clean, ok := media.ResolveMarkdownLocalImagePath(a.App, root, path)
	if !ok {
		return nil, false
	}
	if a.Composer.MarkdownImages.Entries == nil {
		a.Composer.MarkdownImages.Entries = make(map[string]*state.MarkdownImageEntry)
	}
	entry := a.Composer.MarkdownImages.Entries[clean]
	if entry == nil {
		entry = &state.MarkdownImageEntry{}
		a.Composer.MarkdownImages.Entries[clean] = entry
	}
	if entry.Source != nil || entry.Failed {
		return entry.Source, false
	}
	if entry.Loading {
		return nil, true
	}
	decode := func(raw []byte) (ui.ImageSource, error) {
		if !llm.IsImageDimensionsSafe(raw) && !bytes.HasPrefix(bytes.ToLower(bytes.TrimSpace(raw)), []byte("<svg")) {
			return nil, os.ErrInvalid
		}
		return ui.DecodeImage(raw)
	}
	if !a.RT.HasDispatch() {
		if raw, err := os.ReadFile(clean); err == nil {
			entry.Source, _ = decode(raw)
		}
		entry.Failed = entry.Source == nil
		return entry.Source, false
	}
	entry.Loading = true
	update := a.RT.Dispatch
	go func() {
		var src ui.ImageSource
		var err error
		if raw, rErr := os.ReadFile(clean); rErr == nil {
			src, err = decode(raw)
		} else {
			err = rErr
		}
		update(func() {
			entry.Loading, entry.Source, entry.Failed = false, src, src == nil || err != nil
			a.Signals.Notify(kit.DomainOverlays)
		})
	}()
	return nil, true
}

// inlineImageSourceState 支持工具结果等纯 base64 内联图片（兼顾位图与 SVG）在灯箱中展示。
func (a *view) inlineImageSourceState(data string) (ui.ImageSource, bool) {
	if data == "" {
		return nil, false
	}
	if !isInlineSVGBase64(data) {
		return a.inlineImageBitmapState(data)
	}
	key := "inline-svg:" + data
	if len(data) > 256 {
		sum := sha256.Sum256([]byte(data))
		key = "inline-svg:" + hex.EncodeToString(sum[:16])
	}
	if a.Composer.MarkdownImages.Entries == nil {
		a.Composer.MarkdownImages.Entries = map[string]*state.MarkdownImageEntry{}
	}
	if entry := a.Composer.MarkdownImages.Entries[key]; entry != nil {
		return entry.Source, false
	}
	var src ui.ImageSource
	if raw, err := base64.StdEncoding.DecodeString(data); err == nil {
		src, _ = ui.ParseSVG(raw)
	}
	entry := &state.MarkdownImageEntry{Source: src, Failed: src == nil}
	a.Composer.MarkdownImages.Entries[key] = entry
	return entry.Source, false
}

func isInlineSVGBase64(data string) bool {
	prefix := strings.TrimSpace(data)
	if len(prefix) > 344 {
		prefix = prefix[:344]
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(prefix, "="))
	if err != nil {
		return false
	}
	head := bytes.ToLower(bytes.TrimSpace(raw))
	return bytes.HasPrefix(head, []byte("<svg")) || (bytes.HasPrefix(head, []byte("<?xml")) && bytes.Contains(head, []byte("<svg")))
}

// inlineImageBitmapState 以内容键查询或异步解码 base64 内联图片，复用 MediaBitmaps LRU 缓存且不阻塞渲染线程。
func (a *view) inlineImageBitmapState(data string) (*ui.Bitmap, bool) {
	if data == "" {
		return nil, false
	}
	key := "inline:" + data
	if len(data) > 256 {
		sum := sha256.Sum256([]byte(data))
		key = "inline:" + hex.EncodeToString(sum[:16])
	}
	if cached, ok := a.Composer.MediaBitmaps.Get(key); ok {
		return cached, false
	}
	if a.Composer.MediaBitmaps.Failed[key] {
		return nil, false
	}
	decode := func(rawB64 string) (*ui.Bitmap, error) {
		raw, err := base64.StdEncoding.DecodeString(rawB64)
		if err != nil {
			return nil, err
		}
		if !llm.IsImageDimensionsSafe(raw) {
			return nil, os.ErrInvalid
		}
		return ui.DecodeBitmap(raw)
	}
	if !a.RT.HasDispatch() {
		bmp, err := decode(data)
		media.FinishMediaBitmapLoad(a.App, key, bmp, err)
		return bmp, false
	}
	a.Composer.MediaBitmaps.Init()
	if !a.Composer.MediaBitmaps.Loading[key] {
		a.Composer.MediaBitmaps.Loading[key] = true
		update, payload := a.RT.Dispatch, data
		go func() {
			bmp, err := decode(payload)
			update(func() {
				media.FinishMediaBitmapLoad(a.App, key, bmp, err)
				a.Signals.Notify(kit.DomainOverlays)
			})
		}()
	}
	return nil, true
}
