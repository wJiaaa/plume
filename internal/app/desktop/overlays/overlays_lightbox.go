// overlays_lightbox.go 负责媒体原图读取与支持缩放/切图/复制/保存的全屏图片灯箱。
package overlays

import (
	"fmt"
	"math"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/ui"

	deskannotate "plume/internal/app/desktop/annotate"
	"plume/internal/app/desktop/media"
	"plume/internal/app/state/anim"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildImageLightbox 对齐旧 Plume ImageViewer.tsx：
// 72% 深色遮罩（刻意不加图片脏边阴影）、连续缩放（双击 1x↔2x / 快捷键 / 左下角毛玻璃缩放条）、
// 放大后拖拽平移、多图底中毛玻璃页码药丸、右上角复制图片/另存为/关闭。
func (a *view) buildImageLightbox(c *ui.Context, p theme.Palette) {
	lb := a.Overlays.Lightbox
	if lb == nil || len(lb.Images) == 0 {
		return
	}
	m := locales.In(c.Locale())
	if lb.Index < 0 || lb.Index >= len(lb.Images) {
		lb.Index = 0
	}
	if lb.Scale <= 0 {
		lb.Scale = 1
	}
	cur := lb.Images[lb.Index]
	var source ui.ImageSource
	var bmpLoading bool
	if cur.Path == "" && cur.Data != "" {
		source, bmpLoading = a.inlineImageSourceState(cur.Data)
	} else if cur.Root != "" || filepath.IsAbs(cur.Path) {
		source, bmpLoading = a.markdownImageSourceState(cur.Root, cur.Path)
	} else {
		var bmp *ui.Bitmap
		bmp, bmpLoading = media.MediaBitmapState(a.App, cur.Path)
		source = bmp
	}
	if source == nil && !bmpLoading && cur.Path != "" && cur.Data != "" {
		source, bmpLoading = a.inlineImageSourceState(cur.Data)
	}
	winW, winH := c.Size()

	resetTransform := func() {
		lb.Scale = 1
		lb.OffsetX = 0
		lb.OffsetY = 0
	}
	setScale := func(next float32) {
		lb.Scale = min(float32(5), max(float32(0.25), next))
		if lb.Scale <= 1.01 {
			lb.OffsetX = 0
			lb.OffsetY = 0
		}
	}
	stepIndex := func(delta int) {
		if len(lb.Images) <= 1 {
			return
		}
		lb.Index = (lb.Index + delta + len(lb.Images)) % len(lb.Images)
		resetTransform()
	}

	copied := c.Now().Before(lb.CopiedUntil)
	if copied {
		c.After(lb.CopiedUntil.Sub(c.Now()))
	}

	ui.Overlay(c, func() {
		// 底层 72% 深色遮罩：点击空白关闭，不包裹图片与按钮避免误关。
		scrim := ui.ButtonBase(c.Key("lightbox-backdrop")).Absolute().Fill().
			Background(ui.RGBA(0, 0, 0, 0.72)).Modal().
			Role(ui.RoleDialog).Label(m.LightboxLabel(cur.Title))
		p.Motion(scrim, theme.DialogBackdropTransition(p.Reduced))

		if scrim.OverlayShortcut(0, ui.KeyEscape) {
			a.CloseImageLightbox()
		}
		if scrim.OverlayShortcut(0, ui.KeyEqual) || scrim.OverlayShortcut(ui.Cmd, ui.KeyEqual) {
			setScale(lb.Scale * 1.25)
		}
		if scrim.OverlayShortcut(0, ui.KeyMinus) || scrim.OverlayShortcut(ui.Cmd, ui.KeyMinus) {
			setScale(lb.Scale / 1.25)
		}
		if scrim.OverlayShortcut(0, ui.Key0) || scrim.OverlayShortcut(ui.Cmd, ui.Key0) {
			resetTransform()
		}
		if len(lb.Images) > 1 {
			if scrim.OverlayShortcut(0, ui.KeyLeft) {
				stepIndex(-1)
			}
			if scrim.OverlayShortcut(0, ui.KeyRight) {
				stepIndex(1)
			}
		}
		scrim.OnClick(a.CloseImageLightbox)

		maxImgW := max(float32(200), winW-120)
		maxImgH := max(float32(200), winH-140)
		ui.Box(c.Key("lightbox-stage-wrap")).Absolute().Fill().Center().PassThrough().Clip().Children(func() {
			stage := ui.Box(c.Key("lightbox-stage")).MaxWidth(maxImgW).MaxHeight(maxImgH).Radius(p.RCard).Clip()
			// 消费点击避免穿透到遮罩；双击 1x↔2x；放大时可拖拽平移。
			stage.OnClick(func() {})
			if stage.DoubleClicked() {
				if lb.Scale > 1.05 {
					resetTransform()
				} else {
					setScale(2.0)
				}
			}
			panning := false
			if lb.Scale > 1.01 {
				stage.Cursor(ui.CursorGrab)
				if dx, dy, dragging := stage.Dragged(); dragging {
					lb.OffsetX += dx
					lb.OffsetY += dy
					panning = true
				}
			}
			anim.AnimatePoseOrInstant(
				stage,
				ui.Pose{X: lb.OffsetX, Y: lb.OffsetY, Scale: lb.Scale},
				ui.Animation{Duration: 140 * time.Millisecond, Ease: anim.EasePlumeOut},
				panning || a.ReduceMotion(c),
			)
			stage.Children(func() {
				if source != nil {
					ui.Image(c, source).MaxWidth(maxImgW).MaxHeight(maxImgH).Fit(ui.Contain)
				} else if bmpLoading {
					ui.Box(c).Padding(24, 32).Background(p.Float).Children(func() {
						ui.Text(c, m.CommonLoading()).FontSize(13).TextColor(p.InkMuted)
					})
				} else {
					ui.Box(c).Padding(24, 32).Background(p.Float).Children(func() {
						ui.Text(c, m.LightboxLoadFailed(cur.Title)).FontSize(13).TextColor(p.InkMuted)
					})
				}
			})
		})

		glassPillBg := ui.RGBA(20, 20, 22, 0.72)
		glassPillBorder := ui.RGBA(255, 255, 255, 0.14)
		glassIconBtn := func(key string, ic *ui.SVG, label, tip string, icCol ui.Color, onClick func()) {
			btn := ui.ButtonBase(c.Key(key)).Size(30, 30).Radius(15).Center().
				Cursor(ui.CursorPointer).Label(label).Tooltip(tip)
			p.Hover(btn)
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
			ui.Text(c, cur.Title).FontSize(13.5).FontWeight(500).TextColor(ui.RGB(255, 255, 255)).SingleLine().Shrink(1).MinWidth(0)
			ui.Spacer(c)
			ui.Row(c.Key("lightbox-toolbar")).Padding(4).Gap(2).Radius(19).
				Background(glassPillBg).Border(1, glassPillBorder).AlignItems(ui.Center).Children(func() {
				cpIcon, cpCol := icons.Copy, ui.RGB(255, 255, 255)
				if copied {
					cpIcon, cpCol = icons.Check, p.Ok
				}
				host := a.host.orEmpty()
				openAnnotate := host.OpenLightboxAnnotate
				if openAnnotate == nil && host.Annotate != nil {
					openAnnotate = func(srcPath string, fromBubble bool, sessionID string) {
						deskannotate.Open(a.App, host.Annotate, srcPath, fromBubble, sessionID)
					}
				}
				if openAnnotate != nil {
					glassIconBtn("lightbox-annotate", icons.Pencil, m.AnnotateButton(), m.AnnotateButtonTooltip(), ui.RGB(255, 255, 255), func() {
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
						if cur.OnAttach != nil && host.Annotate != nil {
							deskannotate.OpenWithCallback(a.App, host.Annotate, src, a.ActiveSessionID(), cur.OnAttach)
							return
						}
						openAnnotate(src, cur.FromBubble, a.ActiveSessionID())
					})
				}
				glassIconBtn("lightbox-copy", cpIcon, m.LightboxCopyLabel(), m.LightboxCopyTooltip(), cpCol, func() {
					raw, err := a.readLightboxImageBytes(cur)
					if err != nil {
						a.PushToast(ui.Toast{Title: m.LightboxCopyFailedToast(err.Error()), Type: "error"})
						return
					}
					if err := a.writeImageToClipboard(raw); err != nil {
						// 剪贴板写入失败时自动降级打开「另存为」对话框，避免用户图片无法导出。
						if a.Host.SaveFileDialog != nil {
							a.PushToast(ui.Toast{Title: m.LightboxCopyFallbackSaveToast()})
							a.saveLightboxImageWithBytes(cur, raw)
							return
						}
						a.PushToast(ui.Toast{Title: m.LightboxCopyFailedToast(err.Error()), Type: "error"})
						return
					}
					lb.CopiedUntil = c.Now().Add(1500 * time.Millisecond)
				})
				glassIconBtn("lightbox-save", icons.Download, m.LightboxSaveAsLabel(), m.LightboxSaveAsTooltip(), ui.RGB(255, 255, 255), func() {
					if a.Host.SaveFileDialog == nil {
						return
					}
					raw, err := a.readLightboxImageBytes(cur)
					if err != nil {
						a.PushToast(ui.Toast{Title: m.LightboxReadSourceFailedToast(err.Error()), Type: "error"})
						return
					}
					a.saveLightboxImageWithBytes(cur, raw)
				})
				glassIconBtn("lightbox-close", icons.Close, m.LightboxCloseLabel(), m.SettingsCloseTooltip(), ui.RGB(255, 255, 255), a.CloseImageLightbox)
			})
		})

		// 左下角毛玻璃缩放条（- / 100% / + / 适应）。
		ui.Row(c.Key("lightbox-zoombar")).Absolute().Left(20).Bottom(20).Padding(4, 6).Gap(2).Radius(19).
			Background(glassPillBg).Border(1, glassPillBorder).AlignItems(ui.Center).Children(func() {
			glassIconBtn("lightbox-zoom-out", icons.ZoomOut, m.LightboxZoomOutLabel(), m.LightboxZoomOutTooltip(), ui.RGB(255, 255, 255), func() {
				setScale(lb.Scale / 1.25)
			})
			pctLabel := fmt.Sprintf("%d%%", int(math.Round(float64(lb.Scale)*100)))
			pctBtn := ui.ButtonBase(c.Key("lightbox-zoom-pct")).Height(28).Padding(0, 8).Radius(14).Center().
				Cursor(ui.CursorPointer).Label(m.LightboxZoomResetLabel()).Tooltip(m.LightboxZoomResetTooltip())
			p.Hover(pctBtn)
			if pctBtn.Hovered() {
				pctBtn.Background(ui.RGBA(255, 255, 255, 0.14))
			}
			pctBtn.Children(func() {
				ui.Text(c, pctLabel).FontSize(12).TextColor(ui.RGB(255, 255, 255)).FontFeatures("tnum").SingleLine()
			})
			pctBtn.OnClick(resetTransform)
			glassIconBtn("lightbox-zoom-in", icons.ZoomIn, m.LightboxZoomInLabel(), m.LightboxZoomInTooltip(), ui.RGB(255, 255, 255), func() {
				setScale(lb.Scale * 1.25)
			})
			if lb.Scale != 1 || lb.OffsetX != 0 || lb.OffsetY != 0 {
				glassIconBtn("lightbox-zoom-fit", icons.Maximize2, m.LightboxZoomFitLabel(), m.LightboxZoomFitTooltip(), ui.RGB(255, 255, 255), resetTransform)
			}
		})

		// 多图时底部居中毛玻璃页码药丸与左右切换按钮。
		if len(lb.Images) > 1 {
			ui.Row(c.Key("lightbox-pager-wrap")).Absolute().Left(0).Right(0).Bottom(22).Justify(ui.Center).PassThrough().Children(func() {
				ui.Row(c.Key("lightbox-pager")).Height(30).Padding(0, 12).Radius(15).
					Background(glassPillBg).Border(1, glassPillBorder).Center().Children(func() {
					ui.Text(c, fmt.Sprintf("%d / %d", lb.Index+1, len(lb.Images))).FontSize(12.5).
						TextColor(ui.RGBA(255, 255, 255, 0.88)).FontFeatures("tnum").SingleLine()
				})
			})

			prevBtn := ui.ButtonBase(c.Key("lightbox-prev")).Absolute().Left(20).Top(max(float32(60), (winH-36)/2)).Size(36, 36).Radius(18).
				Background(glassPillBg).Border(1, glassPillBorder).Center().Cursor(ui.CursorPointer).
				Label(m.LightboxPrev())
			p.Hover(prevBtn)
			if prevBtn.Hovered() {
				prevBtn.Background(ui.RGBA(255, 255, 255, 0.24))
			}
			prevBtn.Children(func() {
				ui.Icon(c, icons.ChevronLeft).Size(18, 18).TextColor(ui.RGB(255, 255, 255))
			})
			prevBtn.OnClick(func() { stepIndex(-1) })

			nextBtn := ui.ButtonBase(c.Key("lightbox-next")).Absolute().Right(20).Top(max(float32(60), (winH-36)/2)).Size(36, 36).Radius(18).
				Background(glassPillBg).Border(1, glassPillBorder).Center().Cursor(ui.CursorPointer).
				Label(m.LightboxNext())
			p.Hover(nextBtn)
			if nextBtn.Hovered() {
				nextBtn.Background(ui.RGBA(255, 255, 255, 0.24))
			}
			nextBtn.Children(func() {
				ui.Icon(c, icons.Chevron).Size(18, 18).TextColor(ui.RGB(255, 255, 255))
			})
			nextBtn.OnClick(func() { stepIndex(1) })
		}
	})
}
