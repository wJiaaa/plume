// overlays_lightbox_io.go 负责全屏图片灯箱的原图安全读取、异步图片源缓存、剪贴板写入与原子另存为。
package overlays

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/desktop/media"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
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
	if a.Host.WriteClipboardImage != nil {
		return a.Host.WriteClipboardImage(raw)
	}
	return mygo.Clipboard.WriteImage(raw)
}

func (a *view) saveLightboxImageWithBytes(cur state.LightboxImage, raw []byte) {
	if a.Host.SaveFileDialog == nil {
		return
	}
	saveDlg, update := a.Host.SaveFileDialog, a.RT.Dispatch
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

type panelPopoutBinding struct{ paneID string }
type panelPopoutCtxKey struct{}

// BindPanelPopoutPaneID 将独立面板窗的归属窗格 ID 绑定到窗口根元素，供弹出预览面板内的图片灯箱识别所属独立窗。
func BindPanelPopoutPaneID(c *ui.Context, paneID string) {
	if c != nil {
		ui.Local(c.Root(), panelPopoutCtxKey{}, func() panelPopoutBinding { return panelPopoutBinding{} }).paneID = paneID
	}
}

// WindowOverlayPaneID 返回当前渲染窗口的独立窗格 ID（同时支持独立会话窗与独立面板窗），主窗口返回空串。
func WindowOverlayPaneID(c *ui.Context) string {
	if id := state.WindowPopoutPaneID(c); id != "" {
		return id
	}
	if c == nil {
		return ""
	}
	return ui.Local(c.Root(), panelPopoutCtxKey{}, func() panelPopoutBinding { return panelPopoutBinding{} }).paneID
}

// BuildPanelWindowLightbox 在独立面板窗内渲染归属该窗口的全屏图片灯箱，并保留常驻 Overlay 节点以确保退场动画完整。
func BuildPanelWindowLightbox(a *state.App, h *Host, c *ui.Context, p theme.Palette, paneID string) {
	ui.Overlay(c, func() {})
	if a == nil || paneID == "" {
		return
	}
	(&view{App: a, host: h.orEmpty()}).buildImageLightboxForPane(c, p, paneID)
}

// lightboxMotionState 在窗口根节点追踪全屏灯箱的 FLIP 打开/关闭飞行状态，保证关闭后仍能流畅飞回缩略图。
type lightboxMotionState struct {
	wasOpen    bool
	openedPtr  *state.ImageLightboxState
	track      anim.ImageFlightTrack
	slide      anim.ImageSlideTrack
	lastImage  state.LightboxImage
	lastSource ui.ImageSource
	lastRest   ui.Rect
	lastScale  float32
	lastOffX   float32
	lastOffY   float32
	origin     anim.ImageFlightRect
	originIdx  int
	sourcePath string
}

func (a *view) resolveLightboxSource(cur state.LightboxImage) (source ui.ImageSource, loading bool) {
	if cur.Path == "" && cur.Data != "" {
		source, loading = a.inlineImageSourceState(cur.Data)
	} else if cur.Root != "" || filepath.IsAbs(cur.Path) {
		source, loading = a.markdownImageSourceState(cur.Root, cur.Path)
	} else {
		var bmp *ui.Bitmap
		bmp, loading = media.MediaBitmapState(a.App, cur.Path)
		if bmp == nil {
			if thumb, _ := media.MediaThumbBitmapState(a.App, cur.Path, state.MediaThumbLargeMax); thumb != nil {
				bmp = thumb
			}
		}
		source = bmp
	}
	if source == nil && !loading && cur.Path != "" && cur.Data != "" {
		source, loading = a.inlineImageSourceState(cur.Data)
	}
	return source, loading
}

func (a *view) syncLightboxMotion(c *ui.Context, p theme.Palette, paneID string) (st *lightboxMotionState, lb *state.ImageLightboxState, open, reduced bool) {
	lb = a.Overlays.Lightbox
	open = lb != nil && len(lb.Images) > 0 && ((paneID == "" && !a.IsPopoutPaneID(lb.PaneID)) || (paneID != "" && lb.PaneID == paneID))
	st = ui.Local(c.Root(), "lightbox-motion", func() lightboxMotionState { return lightboxMotionState{} })
	if !open && !st.wasOpen && st.track.Phase == anim.ImageFlightIdle {
		anim.SetLightboxOwnedSource(c, "")
		return st, nil, false, p.Reduced
	}
	reduced = p.Reduced || a.ReduceMotion(c)
	if open {
		if lb.Index < 0 || lb.Index >= len(lb.Images) {
			lb.Index = 0
		}
		if lb.Scale <= 0 {
			lb.Scale = 1
		}
		cur := lb.Images[lb.Index]
		if !st.wasOpen || st.openedPtr != lb {
			st.wasOpen = true
			st.openedPtr = lb
			st.originIdx = lb.Index
			st.lastRest = ui.Rect{}
			st.origin = anim.ImageFlightRect{Rect: cur.OriginRect, Radius: cur.OriginRadius}
			st.sourcePath = cur.Path
			st.slide.Reset()
			st.track.StartOpen(c.Now(), st.origin, anim.LightboxFlightDuration, anim.ImageFlightFallbackEnterDuration, reduced)
		} else if lb.Index != st.originIdx {
			st.originIdx = lb.Index
			st.origin = anim.ImageFlightRect{Rect: cur.OriginRect, Radius: cur.OriginRadius}
			st.sourcePath = cur.Path
			st.track.Settle()
		}
	} else if st.wasOpen {
		st.wasOpen = false
		st.openedPtr = nil
		st.slide.Reset()
		var start anim.ImageFlightRect
		if st.track.Phase == anim.ImageFlightOpening {
			if curBox, _, _, ok := st.track.SampleVisual(c.Now()); ok && curBox.Valid() {
				start = curBox
			}
		}
		if !start.Valid() && st.lastRest.W > 0 && st.lastRest.H > 0 {
			start = anim.TransformedImageRect(st.lastRest, p.RCard, st.lastScale, st.lastOffX, st.lastOffY)
		}
		st.track.StartClose(c.Now(), start, st.origin, anim.LightboxFlightDuration, anim.ImageFlightFallbackExitDuration, reduced)
	}
	if reduced {
		st.slide.Reset()
		if open {
			st.track.Phase = anim.ImageFlightSettled
			st.track.StartPending = false
			st.track.Duration = 0
		} else {
			st.track.Reset()
		}
	} else {
		st.track.SyncBuild(c)
		st.slide.SyncBuild(c)
	}
	if !open && st.track.Phase != anim.ImageFlightClosing {
		st.lastSource = nil
		st.sourcePath = ""
		anim.SetLightboxOwnedSource(c, "")
		return st, nil, false, reduced
	}
	if st.origin.Valid() && st.sourcePath != "" {
		anim.SetLightboxOwnedSource(c, st.sourcePath)
	} else {
		anim.SetLightboxOwnedSource(c, "")
	}
	return st, lb, open, reduced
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

// openContentImagesLightbox 从一组去重后的会话/工具图片块构造灯箱列表并定位到 index，按窗口上下文自动归属独立窗。
func (a *view) openContentImagesLightbox(c *ui.Context, imgs []llm.Content, index int) {
	a.openContentImagesLightboxFor(c, WindowOverlayPaneID(c), imgs, index)
}

func (a *view) openContentImagesLightboxFor(c *ui.Context, paneID string, imgs []llm.Content, index int) {
	if len(imgs) == 0 {
		return
	}
	fallback := locales.ChatImageAttachmentFallback()
	if c != nil {
		fallback = locales.In(c.Locale()).ChatImageAttachmentFallback()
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
		return
	}
	a.OpenImageLightbox(lbImages, index)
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
	if !a.RT.HasDispatch() {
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
	update := a.RT.Dispatch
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
			update(func() { media.FinishMediaBitmapLoad(a.App, key, bmp, err) })
		}()
	}
	return nil, true
}
