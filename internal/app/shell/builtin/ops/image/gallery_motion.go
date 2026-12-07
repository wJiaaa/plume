// gallery_motion.go 管理画廊详情页打开与关闭时的 FLIP 图片飞行动画、遮罩淡变、控件延迟微浮与图块矩形追踪。
package image

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/image"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type galleryDetailMotion struct {
	track        anim.ImageFlightTrack
	flightMedia  string
	stageRect    ui.Rect
	albumBounds  ui.Rect
	tileBounds   map[string]ui.Rect
	closingEntry domain.GalleryEntry
	hasClosing   bool
}

func (m *galleryDetailMotion) reset() {
	m.track.Reset()
	m.flightMedia = ""
	m.stageRect = ui.Rect{}
	m.closingEntry = domain.GalleryEntry{}
	m.hasClosing = false
}

func (m *galleryDetailMotion) settleOpen() {
	m.reset()
	m.track.Phase = anim.ImageFlightSettled
}

func (m *galleryDetailMotion) beginTileFrame() {
	if m.tileBounds == nil {
		m.tileBounds = map[string]ui.Rect{}
		return
	}
	clear(m.tileBounds)
}

func (m *galleryDetailMotion) recordTileBounds(media string, rect ui.Rect) {
	if media == "" || rect.W <= 0 || rect.H <= 0 {
		return
	}
	if m.tileBounds == nil {
		m.tileBounds = map[string]ui.Rect{}
	}
	m.tileBounds[media] = rect
}

func (m *galleryDetailMotion) visibleTileRect(media string, radius float32) anim.ImageFlightRect {
	if media == "" || len(m.tileBounds) == 0 {
		return anim.ImageFlightRect{}
	}
	r, ok := m.tileBounds[media]
	if !ok || r.W <= 0 || r.H <= 0 {
		return anim.ImageFlightRect{}
	}
	if ab := m.albumBounds; ab.W > 0 && ab.H > 0 {
		if r.X+r.W <= ab.X || r.X >= ab.X+ab.W || r.Y+r.H <= ab.Y || r.Y >= ab.Y+ab.H {
			return anim.ImageFlightRect{}
		}
	}
	return anim.ImageFlightRect{Rect: r, Radius: radius}
}

func (m *galleryDetailMotion) hidesTile(media string) bool {
	if media == "" || m.flightMedia != media || m.track.FadeOnly {
		return false
	}
	return m.track.Phase == anim.ImageFlightOpening || m.track.Phase == anim.ImageFlightClosing
}

func (m *galleryDetailMotion) flyingOpen() bool {
	return m.track.Phase == anim.ImageFlightOpening
}

func (m *galleryDetailMotion) closingActive() bool {
	return m.hasClosing && m.track.Phase == anim.ImageFlightClosing
}

func (m *galleryDetailMotion) currentStageBox(now time.Time, stageRadius float32) anim.ImageFlightRect {
	if m.track.Phase == anim.ImageFlightOpening {
		if cur, _, _, ok := m.track.SampleVisual(now); ok && cur.Valid() {
			return cur
		}
	}
	if m.stageRect.W > 0 && m.stageRect.H > 0 {
		return anim.ImageFlightRect{Rect: m.stageRect, Radius: stageRadius}
	}
	return anim.ImageFlightRect{}
}

func (m *galleryDetailMotion) syncBuild(c *ui.Context, hasOpened, reduced bool) {
	if reduced {
		if hasOpened {
			m.track.Phase = anim.ImageFlightSettled
			m.track.StartPending = false
			m.track.Duration = 0
		} else {
			m.reset()
		}
		return
	}
	moving := m.track.SyncBuild(c)
	if !moving {
		if m.track.Phase == anim.ImageFlightIdle {
			m.hasClosing = false
			m.closingEntry = domain.GalleryEntry{}
			m.flightMedia = ""
		} else if m.track.Phase == anim.ImageFlightSettled {
			m.flightMedia = ""
		}
		return
	}
	if _, _, chromeMoving := m.track.GalleryChromeState(c.Now()); chromeMoving {
		c.AnimationFrame()
	}
}

func (p *Plugin) openGalleryMediaSettled(mediaPath string) {
	wasClosed := p.openMedia == ""
	p.openMedia = filepath.Base(strings.TrimSpace(mediaPath))
	p.clearDetailTransient()
	p.detailMotion.hasClosing = false
	p.detailMotion.closingEntry = domain.GalleryEntry{}
	p.detailMotion.flightMedia = ""
	if p.openMedia != "" {
		p.detailMotion.track.Phase = anim.ImageFlightSettled
		p.detailMotion.track.StartPending = false
		p.detailMotion.track.Duration = 0
	}
	if wasClosed && p.openMedia != "" {
		p.detailBackHandle.Focus()
	}
}

func (p *Plugin) closeGalleryDetailNow() {
	p.openMedia = ""
	p.editDraft = ""
	p.detailMotion.reset()
	p.clearDetailTransient()
}

// openGalleryMediaFrom 从相册网格点击某张图块打开详情层，并启动 300ms FLIP 飞行放大动画。
func (p *Plugin) openGalleryMediaFrom(mediaPath string, tileRect ui.Rect, tileRadius float32, now time.Time, reduced bool) {
	wasClosed := p.openMedia == ""
	base := filepath.Base(strings.TrimSpace(mediaPath))
	if base == "." {
		base = ""
	}
	p.openMedia = base
	p.clearDetailTransient()
	p.detailMotion.hasClosing = false
	p.detailMotion.closingEntry = domain.GalleryEntry{}
	p.detailMotion.stageRect = ui.Rect{}
	if wasClosed && base != "" {
		p.detailBackHandle.Focus()
		p.detailMotion.flightMedia = base
		p.detailMotion.track.StartOpen(
			now,
			anim.ImageFlightRect{Rect: tileRect, Radius: tileRadius},
			anim.GalleryFlightDuration,
			anim.ImageFlightFallbackEnterDuration,
			reduced,
		)
	} else {
		p.detailMotion.track.Settle()
		p.detailMotion.flightMedia = ""
	}
}

// closeGalleryDetailAnimated 关闭画廊详情层：立即清空逻辑状态与输入拦截，同时播放图片飞回缩略图与底色淡出动画。
func (p *Plugin) closeGalleryDetailAnimated(entry domain.GalleryEntry, now time.Time, tileRadius, stageRadius float32, reduced bool) {
	current := p.detailMotion.currentStageBox(now, stageRadius)
	var target anim.ImageFlightRect
	if entry.IsDrawn() {
		target = p.detailMotion.visibleTileRect(entry.Record.MediaPath, tileRadius)
	}
	p.closeGalleryDetail()
	if reduced || !current.Valid() {
		return
	}
	p.detailMotion.closingEntry = entry
	p.detailMotion.hasClosing = true
	p.detailMotion.flightMedia = entry.Record.MediaPath
	p.detailMotion.track.StartClose(
		now,
		current,
		target,
		anim.GalleryFlightDuration,
		anim.ImageFlightFallbackExitDuration,
		false,
	)
}

// openGalleryLightboxFrom 从画廊详情页大图舞台打开全屏灯箱，并携带舞台矩形与圆角用于 260ms 飞行放大。
func (p *Plugin) openGalleryLightboxFrom(entry domain.GalleryEntry, originRect ui.Rect, originRadius float32) {
	if p.app == nil || strings.TrimSpace(entry.Record.MediaPath) == "" {
		return
	}
	if originRect.W <= 0 || originRect.H <= 0 {
		originRect = p.detailMotion.stageRect
	}
	title := ""
	if entry.IsDrawn() {
		title = strings.TrimSpace(entry.Record.Prompt)
	}
	if title == "" {
		title = filepath.Base(entry.Record.MediaPath)
	}
	p.app.OpenImageLightbox([]state.LightboxImage{{
		Title:        title,
		Path:         entry.Record.MediaPath,
		FromBubble:   true,
		OriginRect:   originRect,
		OriginRadius: originRadius,
		OnAttach:     p.setMarkedImage,
	}}, 0)
}

func (p *Plugin) galleryFlightBitmap(mediaPath string) *ui.Bitmap {
	if full, _ := p.fullBitmapState(mediaPath); full != nil {
		return full
	}
	thumb, _ := p.thumbBitmapState(mediaPath, galleryTileThumb)
	return thumb
}

func (p *Plugin) paintGalleryBackdrop(painter *ui.Painter, r ui.Rect, pal theme.Palette) {
	alpha, moving := p.detailMotion.track.BackdropAlpha(painter.Now(), anim.GalleryBackdropDuration)
	if moving {
		painter.AnimationFrame()
	}
	if alpha <= 0.001 {
		return
	}
	painter.Fill(r, pal.Shell.Alpha(alpha), 0)
}

func (p *Plugin) buildGalleryFlightLayer(c *ui.Context, mediaPath string) {
	if p.detailMotion.track.Phase != anim.ImageFlightOpening && p.detailMotion.track.Phase != anim.ImageFlightClosing {
		return
	}
	bmp := p.galleryFlightBitmap(mediaPath)
	if bmp == nil {
		return
	}
	ui.Box(c.Key("gallery-detail-flight")).Absolute().Fill().IgnoreInput(true).Draw(func(painter *ui.Painter, _ ui.Rect) {
		cur, alpha, moving, ok := p.detailMotion.track.SampleVisual(painter.Now())
		if moving {
			painter.AnimationFrame()
		}
		if !ok {
			return
		}
		anim.PaintFlightImage(painter, bmp, cur, alpha)
	})
}

func applyGalleryChromeMotion(el ui.Element, alpha, offsetY float32, leaving bool) {
	if leaving {
		el.IgnoreInput(true).AccessHidden(true)
	}
	if alpha < 0.999 {
		el.Opacity(max(float32(0), alpha))
	}
	if offsetY > 0.05 || offsetY < -0.05 {
		el.Translate(0, offsetY)
	}
}

func (p *Plugin) buildGalleryDetailTopBar(c *ui.Context, pal theme.Palette, m locales.Messages, at, total int, step func(int), onClose func(), chromeAlpha, chromeOffsetY float32, leaving bool) {
	bar := ui.Row(c.Key("gallery-detail-bar")).FillWidth().Height(44).Shrink(0).
		Padding(0, 14).AlignItems(ui.Center).Gap(4)
	applyGalleryChromeMotion(bar, chromeAlpha, chromeOffsetY, leaving)
	bar.Children(func() {
		action.IconButton(c, pal, action.IconSpec{
			Key: "gallery-detail-back", Icon: icons.ArrowLeft, Label: m.GalleryCloseDetail(),
			Size: theme.HeightMD, IconSize: 16, Tone: action.IconToneMuted,
			Handle: &p.detailBackHandle, OnClick: onClose,
		})
		ui.Spacer(c)
		if at >= 0 && total > 1 {
			ui.Row(c.Key("gallery-detail-steps")).AlignItems(ui.Center).Gap(4).Children(func() {
				ui.Text(c, fmt.Sprintf("%d / %d", at+1, total)).Margin(0, 4, 0, 0).
					FontSize(theme.FontCaption).TextColor(pal.InkFaint).FontFeatures("tnum").SingleLine()
				action.IconButton(c, pal, action.IconSpec{
					Key: "gallery-detail-prev", Icon: icons.ChevronLeft, Label: m.GalleryPrevious(),
					Size: theme.HeightMD, IconSize: 16, Tone: action.IconToneMuted, OnClick: func() { step(-1) },
				})
				action.IconButton(c, pal, action.IconSpec{
					Key: "gallery-detail-next", Icon: icons.Chevron, Label: m.GalleryNext(),
					Size: theme.HeightMD, IconSize: 16, Tone: action.IconToneMuted, OnClick: func() { step(1) },
				})
			})
		}
	})
}
