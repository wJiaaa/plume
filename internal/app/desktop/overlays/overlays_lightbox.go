// overlays_lightbox.go 负责媒体原图读取与支持缩放/切图/复制/保存的全屏图片灯箱。
package overlays

import (
	"fmt"
	"math"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/ui"

	deskannotate "plume/internal/app/desktop/annotate"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildImageLightbox 对齐旧 Plume ImageViewer.tsx：
// 72% 深色遮罩（刻意不加图片脏边阴影）、260ms FLIP 飞行放大与倒放关闭、300ms 多图同屏横滑切换、
// 连续缩放（双击 1x↔2x / 快捷键 / 左下角毛玻璃缩放条）、放大后拖拽平移、多图底中页码药丸与右上角工具条。
func (a *view) buildImageLightbox(c *ui.Context, p theme.Palette) {
	a.buildImageLightboxForPane(c, p, "")
}

func (a *view) buildImageLightboxForPane(c *ui.Context, p theme.Palette, paneID string) {
	st, lb, open, reduced := a.syncLightboxMotion(c, p, paneID)
	leaving := !open
	if leaving && st.track.Phase != anim.ImageFlightClosing {
		return
	}
	m := locales.In(c.Locale())

	var cur state.LightboxImage
	var source ui.ImageSource
	var bmpLoading bool
	if open {
		cur = lb.Images[lb.Index]
		source, bmpLoading = a.resolveLightboxSource(cur)
		st.lastImage = cur
		st.lastScale = lb.Scale
		st.lastOffX = lb.OffsetX
		st.lastOffY = lb.OffsetY
		if source != nil {
			st.lastSource = source
		}
	} else {
		cur = st.lastImage
		source = st.lastSource
	}
	winW, winH := c.Size()
	maxImgW := max(float32(200), winW-120)
	maxImgH := max(float32(200), winH-140)

	resetTransform := func() {
		if lb != nil {
			lb.Scale, lb.OffsetX, lb.OffsetY = 1, 0, 0
		}
	}
	setScale := func(next float32) {
		if lb == nil {
			return
		}
		st.slide.Reset()
		lb.Scale = min(float32(5), max(float32(0.25), next))
		if lb.Scale <= 1.01 {
			lb.OffsetX, lb.OffsetY = 0, 0
		}
	}
	stepIndex := func(delta int) {
		if lb == nil || len(lb.Images) <= 1 {
			return
		}
		now := c.Now()
		partingSrc, partingRect := source, st.lastRest
		if st.slide.Active {
			_, enterDX, _ := st.slide.SampleOffsets(now)
			partingRect.X += enterDX
		} else if lb.Scale > 1.01 || lb.OffsetX != 0 || lb.OffsetY != 0 {
			partingRect = anim.TransformedImageRect(st.lastRest, p.RCard, lb.Scale, lb.OffsetX, lb.OffsetY).Rect
		}
		if partingRect.W <= 0 || partingRect.H <= 0 {
			partingRect = ui.Rect{X: (winW - maxImgW) / 2, Y: (winH - maxImgH) / 2, W: maxImgW, H: maxImgH}
		}
		st.slide.Start(now, delta, max(partingRect.W, winW*0.5)+anim.LightboxSlideGap, partingSrc, partingRect, p.RCard, reduced)
		lb.Index = (lb.Index + delta + len(lb.Images)) % len(lb.Images)
		resetTransform()
		cur = lb.Images[lb.Index]
		st.originIdx = lb.Index
		st.origin = anim.ImageFlightRect{Rect: cur.OriginRect, Radius: cur.OriginRadius}
		st.sourcePath = cur.Path
		st.track.Settle()
		source, bmpLoading = a.resolveLightboxSource(cur)
		st.lastImage, st.lastScale, st.lastOffX, st.lastOffY = cur, lb.Scale, lb.OffsetX, lb.OffsetY
		if source != nil {
			st.lastSource = source
		}
		c.Invalidate()
	}

	copied := open && c.Now().Before(lb.CopiedUntil)
	if copied {
		c.After(lb.CopiedUntil.Sub(c.Now()))
	}
	chromeTr := anim.LightboxChromeTransition(reduced)

	ui.Overlay(c, func() {
		// 整层灯箱作为 Modal 对话框根容器，确保背景遮罩、左右切图按钮与工具条均在同一模态 Tab 焦点圈内。
		root := ui.Box(c.Key("lightbox-dialog")).Absolute().Fill().Role(ui.RoleDialog)
		if leaving {
			root.IgnoreInput(true).AccessHidden(true)
		} else {
			root.Modal()
			if root.OverlayShortcut(0, ui.KeyEscape) {
				a.CloseImageLightbox()
			}
			if root.OverlayShortcut(0, ui.KeyEqual) || root.OverlayShortcut(ui.Cmd, ui.KeyEqual) {
				setScale(lb.Scale * 1.25)
			}
			if root.OverlayShortcut(0, ui.KeyMinus) || root.OverlayShortcut(ui.Cmd, ui.KeyMinus) {
				setScale(lb.Scale / 1.25)
			}
			if root.OverlayShortcut(0, ui.Key0) || root.OverlayShortcut(ui.Cmd, ui.Key0) {
				resetTransform()
			}
			if len(lb.Images) > 1 {
				if root.OverlayShortcut(0, ui.KeyLeft) {
					stepIndex(-1)
				}
				if root.OverlayShortcut(0, ui.KeyRight) {
					stepIndex(1)
				}
			}
		}
		root.Label(m.LightboxLabel(cur.Title))

		flyingOpen := open && st.track.Phase == anim.ImageFlightOpening && source != nil
		sliding := open && st.slide.Active
		root.Children(func() {
			// 底层 72% 深色遮罩：点击空白关闭，透明度与 260ms 飞行同步，与上层控件同级避免冒泡误关。
			scrim := ui.Box(c.Key("lightbox-backdrop")).Absolute().Fill()
			scrim.Draw(func(painter *ui.Painter, r ui.Rect) {
				alpha, moving := st.track.BackdropAlpha(painter.Now(), anim.LightboxFlightDuration)
				if moving {
					painter.AnimationFrame()
				}
				if alpha <= 0.001 {
					return
				}
				painter.Fill(r, ui.RGBA(0, 0, 0, 0.72*alpha), 0)
			})
			if !leaving {
				scrim.OnClick(a.CloseImageLightbox)
			}

			if open {
				ui.Box(c.Key("lightbox-stage-wrap")).Absolute().Fill().Center().PassThrough().Clip().Children(func() {
					stage := ui.Box(c.Key("lightbox-stage")).MaxWidth(maxImgW).MaxHeight(maxImgH).Radius(p.RCard).Clip()
					if source != nil {
						if natW, natH := ui.ImageSize(source); natW > 0 && natH > 0 {
							if fitW, fitH := anim.ContainImageBox(natW, natH, maxImgW, maxImgH); fitW > 0 && fitH > 0 {
								stage.Width(fitW).Height(fitH)
							}
						}
					}
					stage.Draw(func(_ *ui.Painter, r ui.Rect) {
						st.lastRest = r
						if st.track.Phase == anim.ImageFlightOpening {
							st.track.SetTarget(r, p.RCard)
						}
					})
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
						panning || reduced,
					)
					stage.Children(func() {
						if source != nil {
							if !flyingOpen && !sliding {
								ui.Image(c, source).MaxWidth(maxImgW).MaxHeight(maxImgH).Fit(ui.Contain)
							}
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
			}

			if source != nil && (st.track.Phase == anim.ImageFlightOpening || st.track.Phase == anim.ImageFlightClosing) {
				ui.Box(c.Key("lightbox-flight")).Absolute().Fill().IgnoreInput(true).Draw(func(painter *ui.Painter, _ ui.Rect) {
					curBox, alpha, moving, ok := st.track.SampleVisual(painter.Now())
					if moving {
						painter.AnimationFrame()
					}
					if ok {
						anim.PaintFlightImage(painter, source, curBox, alpha)
					}
				})
			}
			if sliding {
				enterSrc := source
				ui.Box(c.Key("lightbox-slide")).Absolute().Fill().IgnoreInput(true).Draw(func(painter *ui.Painter, _ ui.Rect) {
					partDX, enterDX, moving := st.slide.SampleOffsets(painter.Now())
					if moving {
						painter.AnimationFrame()
					}
					if st.slide.PartingSource != nil {
						r := st.slide.PartingStart
						r.X += partDX
						anim.PaintFlightImage(painter, st.slide.PartingSource, anim.ImageFlightRect{Rect: r, Radius: st.slide.PartingRadius}, 1)
					}
					if enterSrc != nil && st.lastRest.W > 0 && st.lastRest.H > 0 {
						r := st.lastRest
						r.X += enterDX
						anim.PaintFlightImage(painter, enterSrc, anim.ImageFlightRect{Rect: r, Radius: p.RCard}, 1)
					}
				})
			}
			if leaving {
				return
			}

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

			// 顶栏：右上角毛玻璃工具条（标注、复制图片、另存为、关闭）。
			topBar := ui.Row(c.Key("lightbox-topbar")).Absolute().Top(16).Right(20).AlignItems(ui.Center).PassThrough()
			p.Motion(topBar, chromeTr).Children(func() {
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
			zoomBar := ui.Row(c.Key("lightbox-zoombar")).Absolute().Left(20).Bottom(20).Padding(4, 6).Gap(2).Radius(19).
				Background(glassPillBg).Border(1, glassPillBorder).AlignItems(ui.Center)
			p.Motion(zoomBar, chromeTr).Children(func() {
				glassIconBtn("lightbox-zoom-out", icons.ZoomOut, m.LightboxZoomOutLabel(), m.LightboxZoomOutTooltip(), ui.RGB(255, 255, 255), func() { setScale(lb.Scale / 1.25) })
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
				glassIconBtn("lightbox-zoom-in", icons.ZoomIn, m.LightboxZoomInLabel(), m.LightboxZoomInTooltip(), ui.RGB(255, 255, 255), func() { setScale(lb.Scale * 1.25) })
				if lb.Scale != 1 || lb.OffsetX != 0 || lb.OffsetY != 0 {
					glassIconBtn("lightbox-zoom-fit", icons.Maximize2, m.LightboxZoomFitLabel(), m.LightboxZoomFitTooltip(), ui.RGB(255, 255, 255), resetTransform)
				}
			})

			// 多图时底部居中毛玻璃页码药丸与左右切换按钮。
			if len(lb.Images) > 1 {
				pagerWrap := ui.Row(c.Key("lightbox-pager-wrap")).Absolute().Left(0).Right(0).Bottom(22).Justify(ui.Center).PassThrough()
				p.Motion(pagerWrap, chromeTr).Children(func() {
					ui.Row(c.Key("lightbox-pager")).Height(30).Padding(0, 12).Radius(15).
						Background(glassPillBg).Border(1, glassPillBorder).Center().Children(func() {
						ui.Text(c, fmt.Sprintf("%d / %d", lb.Index+1, len(lb.Images))).FontSize(12.5).
							TextColor(ui.RGBA(255, 255, 255, 0.88)).FontFeatures("tnum").SingleLine()
					})
				})

				stepBtn := func(key string, ic *ui.SVG, label string, leftSide bool, delta int) {
					btn := ui.ButtonBase(c.Key(key)).Absolute().Top(max(float32(60), (winH-36)/2)).Size(36, 36).Radius(18).
						Background(glassPillBg).Border(1, glassPillBorder).Center().Cursor(ui.CursorPointer).Label(label)
					if leftSide {
						btn.Left(20)
					} else {
						btn.Right(20)
					}
					p.Motion(btn, chromeTr)
					if btn.Hovered() {
						btn.Background(ui.RGBA(255, 255, 255, 0.24))
					}
					btn.Children(func() { ui.Icon(c, ic).Size(18, 18).TextColor(ui.RGB(255, 255, 255)) })
					btn.OnClick(func() { stepIndex(delta) })
				}
				stepBtn("lightbox-prev", icons.ChevronLeft, m.LightboxPrev(), true, -1)
				stepBtn("lightbox-next", icons.Chevron, m.LightboxNext(), false, 1)
			}
		})
	})
}
