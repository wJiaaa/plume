// overlays_lightbox.go 负责媒体原图读取与支持缩放/切图/复制/保存的全屏图片灯箱。
package main

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/markdown"
	"plume/internal/ui/theme"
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

// openMarkdownImageLightbox opens one image whose path has already been resolved
// by markdown.FileImages. Keeping path resolution outside the overlay prevents
// the viewer from becoming a second, less restrictive file reader.
func (a *app) openMarkdownImageLightbox(root, path, title string) {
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

// buildImageLightbox 对齐旧 Plume ImageViewer.tsx：
// 72% 深色遮罩（刻意不加图片脏边阴影）、连续缩放（双击 1x↔2x / 快捷键 / 左下角毛玻璃缩放条）、
// 放大后拖拽平移、多图底中毛玻璃页码药丸、右上角复制图片/另存为/关闭。
func (a *app) buildImageLightbox(c *ui.Context, p palette) {
	lb := a.lightbox
	if lb == nil || len(lb.images) == 0 {
		return
	}
	m := locales.In(c.Locale())
	if lb.index < 0 || lb.index >= len(lb.images) {
		lb.index = 0
	}
	if lb.scale <= 0 {
		lb.scale = 1
	}
	cur := lb.images[lb.index]
	var source ui.ImageSource
	var bmpLoading bool
	if filepath.IsAbs(cur.path) {
		source, bmpLoading = a.markdownImageSourceState(cur.root, cur.path)
	} else {
		var bmp *ui.Bitmap
		bmp, bmpLoading = a.mediaBitmapState(cur.path)
		source = bmp
	}
	winW, winH := c.Size()

	resetTransform := func() {
		lb.scale = 1
		lb.offsetX = 0
		lb.offsetY = 0
	}
	setScale := func(next float32) {
		lb.scale = min(float32(5), max(float32(0.25), next))
		if lb.scale <= 1.01 {
			lb.offsetX = 0
			lb.offsetY = 0
		}
	}
	stepIndex := func(delta int) {
		if len(lb.images) <= 1 {
			return
		}
		lb.index = (lb.index + delta + len(lb.images)) % len(lb.images)
		resetTransform()
	}

	copied := c.Now().Before(lb.copiedUntil)
	if copied {
		c.After(lb.copiedUntil.Sub(c.Now()))
	}

	ui.Overlay(c, func() {
		// 底层 72% 深色遮罩：点击空白关闭，不包裹图片与按钮避免误关。
		scrim := ui.ButtonBase(c.Key("lightbox-backdrop")).Absolute().Fill().
			Background(ui.RGBA(0, 0, 0, 0.72)).Modal().
			Role(ui.RoleDialog).Label(m.LightboxLabel(cur.title))
		p.motion(scrim, theme.DialogBackdropTransition(p.core.Reduced))

		if scrim.OverlayShortcut(0, ui.KeyEscape) {
			a.closeImageLightbox()
		}
		if scrim.OverlayShortcut(0, ui.KeyEqual) || scrim.OverlayShortcut(ui.Cmd, ui.KeyEqual) {
			setScale(lb.scale * 1.25)
		}
		if scrim.OverlayShortcut(0, ui.KeyMinus) || scrim.OverlayShortcut(ui.Cmd, ui.KeyMinus) {
			setScale(lb.scale / 1.25)
		}
		if scrim.OverlayShortcut(0, ui.Key0) || scrim.OverlayShortcut(ui.Cmd, ui.Key0) {
			resetTransform()
		}
		if len(lb.images) > 1 {
			if scrim.OverlayShortcut(0, ui.KeyLeft) {
				stepIndex(-1)
			}
			if scrim.OverlayShortcut(0, ui.KeyRight) {
				stepIndex(1)
			}
		}
		scrim.OnClick(a.closeImageLightbox)

		maxImgW := max(float32(200), winW-120)
		maxImgH := max(float32(200), winH-140)
		ui.Box(c.Key("lightbox-stage-wrap")).Absolute().Fill().Center().PassThrough().Clip().Children(func() {
			stage := ui.Box(c.Key("lightbox-stage")).MaxWidth(maxImgW).MaxHeight(maxImgH).Radius(p.rCard).Clip()
			// 消费点击避免穿透到遮罩；双击 1x↔2x；放大时可拖拽平移。
			stage.OnClick(func() {})
			if stage.DoubleClicked() {
				if lb.scale > 1.05 {
					resetTransform()
				} else {
					setScale(2.0)
				}
			}
			if lb.scale > 1.01 {
				stage.Cursor(ui.CursorGrab)
				if dx, dy, dragging := stage.Dragged(); dragging {
					lb.offsetX += dx
					lb.offsetY += dy
				}
			}
			stage.AnimatePose(ui.Pose{X: lb.offsetX, Y: lb.offsetY, Scale: lb.scale}, ui.Animation{
				Duration: 140 * time.Millisecond,
				Ease:     easePlumeOut,
			})
			stage.Children(func() {
				if source != nil {
					ui.Image(c, source).MaxWidth(maxImgW).MaxHeight(maxImgH).Fit(ui.Contain)
				} else if bmpLoading {
					ui.Box(c).Padding(24, 32).Background(p.float).Children(func() {
						ui.Text(c, m.CommonLoading()).FontSize(13).TextColor(p.inkMuted)
					})
				} else {
					ui.Box(c).Padding(24, 32).Background(p.float).Children(func() {
						ui.Text(c, m.LightboxLoadFailed(cur.title)).FontSize(13).TextColor(p.inkMuted)
					})
				}
			})
		})

		glassPillBg := ui.RGBA(20, 20, 22, 0.72)
		glassPillBorder := ui.RGBA(255, 255, 255, 0.14)
		glassIconBtn := func(key string, ic *ui.SVG, label, tip string, icCol ui.Color, onClick func()) {
			btn := ui.ButtonBase(c.Key(key)).Size(30, 30).Radius(15).Center().
				Cursor(ui.CursorPointer).Label(label).Tooltip(tip)
			p.hover(btn)
			if btn.Hovered() {
				btn.Background(ui.RGBA(255, 255, 255, 0.16))
			}
			btn.Children(func() {
				ui.Icon(c, ic).Size(15, 15).TextColor(icCol).ContentTransition(ui.ContentTransition{})
			})
			btn.OnClick(onClick)
		}

		// 顶栏：左侧文件名，右侧毛玻璃工具条（复制图片、另存为、关闭）。
		ui.Row(c.Key("lightbox-topbar")).Absolute().Top(16).Left(20).Right(20).AlignItems(ui.Center).Gap(12).PassThrough().Children(func() {
			ui.Text(c, cur.title).FontSize(13.5).FontWeight(500).TextColor(ui.RGB(255, 255, 255)).SingleLine().Shrink(1).MinWidth(0)
			ui.Spacer(c)
			ui.Row(c.Key("lightbox-toolbar")).Padding(4).Gap(2).Radius(19).
				Background(glassPillBg).Border(1, glassPillBorder).AlignItems(ui.Center).Children(func() {
				cpIcon, cpCol := iconCopy, ui.RGB(255, 255, 255)
				if copied {
					cpIcon, cpCol = iconCheck, p.ok
				}
				glassIconBtn("lightbox-copy", cpIcon, m.LightboxCopyLabel(), m.LightboxCopyTooltip(), cpCol, func() {
					raw, err := a.readLightboxImageBytes(cur)
					if err != nil {
						a.pushToast(ui.Toast{Title: m.LightboxCopyFailedToast(err.Error()), Type: "error"})
						return
					}
					if err := mygo.Clipboard.WriteImage(raw); err != nil {
						a.pushToast(ui.Toast{Title: m.LightboxCopyFailedToast(err.Error()), Type: "error"})
						return
					}
					lb.copiedUntil = c.Now().Add(1500 * time.Millisecond)
				})
				glassIconBtn("lightbox-save", iconDownload, m.LightboxSaveAsLabel(), m.LightboxSaveAsTooltip(), ui.RGB(255, 255, 255), func() {
					if a.saveFileDialog == nil {
						return
					}
					raw, err := a.readLightboxImageBytes(cur)
					if err != nil {
						a.pushToast(ui.Toast{Title: m.LightboxReadSourceFailedToast(err.Error()), Type: "error"})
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
						if wErr := os.WriteFile(dst, raw, 0o644); wErr != nil {
							update(func() {
								a.pushToast(ui.Toast{Title: locales.LightboxSaveFailedToast(wErr.Error()), Type: "error"})
							})
							return
						}
						update(func() {
							a.pushToast(ui.Toast{Title: locales.LightboxSavedToast(filepath.Base(dst))})
						})
					}()
				})
				glassIconBtn("lightbox-close", iconClose, m.LightboxCloseLabel(), m.SettingsCloseTooltip(), ui.RGB(255, 255, 255), a.closeImageLightbox)
			})
		})

		// 左下角毛玻璃缩放条（- / 100% / + / 适应）。
		ui.Row(c.Key("lightbox-zoombar")).Absolute().Left(20).Bottom(20).Padding(4, 6).Gap(2).Radius(19).
			Background(glassPillBg).Border(1, glassPillBorder).AlignItems(ui.Center).Children(func() {
			glassIconBtn("lightbox-zoom-out", iconZoomOut, m.LightboxZoomOutLabel(), m.LightboxZoomOutTooltip(), ui.RGB(255, 255, 255), func() {
				setScale(lb.scale / 1.25)
			})
			pctLabel := fmt.Sprintf("%d%%", int(math.Round(float64(lb.scale)*100)))
			pctBtn := ui.ButtonBase(c.Key("lightbox-zoom-pct")).Height(28).Padding(0, 8).Radius(14).Center().
				Cursor(ui.CursorPointer).Label(m.LightboxZoomResetLabel()).Tooltip(m.LightboxZoomResetTooltip())
			p.hover(pctBtn)
			if pctBtn.Hovered() {
				pctBtn.Background(ui.RGBA(255, 255, 255, 0.14))
			}
			pctBtn.Children(func() {
				ui.Text(c, pctLabel).FontSize(12).TextColor(ui.RGB(255, 255, 255)).FontFeatures("tnum").SingleLine()
			})
			pctBtn.OnClick(resetTransform)
			glassIconBtn("lightbox-zoom-in", iconZoomIn, m.LightboxZoomInLabel(), m.LightboxZoomInTooltip(), ui.RGB(255, 255, 255), func() {
				setScale(lb.scale * 1.25)
			})
			if lb.scale != 1 || lb.offsetX != 0 || lb.offsetY != 0 {
				glassIconBtn("lightbox-zoom-fit", iconMaximize2, m.LightboxZoomFitLabel(), m.LightboxZoomFitTooltip(), ui.RGB(255, 255, 255), resetTransform)
			}
		})

		// 多图时底部居中毛玻璃页码药丸与左右切换按钮。
		if len(lb.images) > 1 {
			ui.Row(c.Key("lightbox-pager-wrap")).Absolute().Left(0).Right(0).Bottom(22).Justify(ui.Center).PassThrough().Children(func() {
				ui.Row(c.Key("lightbox-pager")).Height(30).Padding(0, 12).Radius(15).
					Background(glassPillBg).Border(1, glassPillBorder).Center().Children(func() {
					ui.Text(c, fmt.Sprintf("%d / %d", lb.index+1, len(lb.images))).FontSize(12.5).
						TextColor(ui.RGBA(255, 255, 255, 0.88)).FontFeatures("tnum").SingleLine()
				})
			})

			prevBtn := ui.ButtonBase(c.Key("lightbox-prev")).Absolute().Left(20).Top(max(float32(60), (winH-36)/2)).Size(36, 36).Radius(18).
				Background(glassPillBg).Border(1, glassPillBorder).Center().Cursor(ui.CursorPointer).
				Label(m.LightboxPrev())
			p.hover(prevBtn)
			if prevBtn.Hovered() {
				prevBtn.Background(ui.RGBA(255, 255, 255, 0.24))
			}
			prevBtn.Children(func() {
				ui.Icon(c, iconChevronLeft).Size(18, 18).TextColor(ui.RGB(255, 255, 255))
			})
			prevBtn.OnClick(func() { stepIndex(-1) })

			nextBtn := ui.ButtonBase(c.Key("lightbox-next")).Absolute().Right(20).Top(max(float32(60), (winH-36)/2)).Size(36, 36).Radius(18).
				Background(glassPillBg).Border(1, glassPillBorder).Center().Cursor(ui.CursorPointer).
				Label(m.LightboxNext())
			p.hover(nextBtn)
			if nextBtn.Hovered() {
				nextBtn.Background(ui.RGBA(255, 255, 255, 0.24))
			}
			nextBtn.Children(func() {
				ui.Icon(c, iconChevron).Size(18, 18).TextColor(ui.RGB(255, 255, 255))
			})
			nextBtn.OnClick(func() { stepIndex(1) })
		}
	})
}
