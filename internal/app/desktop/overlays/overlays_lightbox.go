// overlays_lightbox.go 负责媒体原图读取与支持缩放/切图/复制/保存的全屏图片灯箱。
package overlays

import (
	"fmt"
	"math"
	"path/filepath"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	deskannotate "plume/internal/app/desktop/annotate"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildImageLightbox 对齐旧 Plume ImageViewer.tsx：
// 72% 深色遮罩（刻意不加图片脏边阴影）、连续缩放（双击 1x↔2x / 快捷键 / 左下角毛玻璃缩放条）、
// 放大后拖拽平移、多图底中毛玻璃页码药丸、右上角标注/复制图片/另存为/关闭。
func (a *view) buildImageLightbox(p theme.Palette) {
	a.buildImageLightboxFor(p, func(lb *state.ImageLightboxState) bool {
		return lb != nil && len(lb.Images) > 0
	})
}

func (a *view) buildImageLightboxFor(p theme.Palette, match func(*state.ImageLightboxState) bool) {
	ui.DynamicOn(func() *state.ImageLightboxState {
		a.Signals.Watch(kit.DomainOverlays)
		lb := a.Overlays.Lightbox
		if !match(lb) {
			return nil
		}
		return lb
	}, func(lb *state.ImageLightboxState) {
		if lb == nil || len(lb.Images) == 0 {
			return
		}
		a.buildImageLightboxBody(p, lb)
	})
}

func (a *view) buildImageLightboxBody(p theme.Palette, lb *state.ImageLightboxState) {
	c := ui.Current()
	winSize := c.Size()
	m := locales.In(c.Locale())
	reduced := a.ReduceMotion() || p.Reduced
	if lb.Index < 0 || lb.Index >= len(lb.Images) {
		lb.Index = 0
	}
	if lb.Scale <= 0 {
		lb.Scale = 1
	}

	idxSig := ui.NewSignal(lb.Index)
	scaleSig := ui.NewSignal(lb.Scale)
	transformedSig := ui.NewSignal(lb.Scale != 1 || lb.OffsetX != 0 || lb.OffsetY != 0)
	copiedSig := ui.NewSignal(c.Now().Before(lb.CopiedUntil))

	var cancelCopied func()
	stopCopiedTimer := func() {
		if cancelCopied != nil {
			cancelCopied()
			cancelCopied = nil
		}
	}
	ui.OnCleanup(stopCopiedTimer)
	if copiedSig.Peek() {
		cancelCopied = c.After(lb.CopiedUntil.Sub(c.Now()), func() {
			cancelCopied = nil
			copiedSig.Set(false)
		})
	}

	poseAnimSpec := ui.Animation{Duration: 140 * time.Millisecond, Ease: anim.EasePlumeOut}
	animX := ui.NewAnimated(lb.OffsetX, poseAnimSpec)
	animY := ui.NewAnimated(lb.OffsetY, poseAnimSpec)
	animScale := ui.NewAnimated(lb.Scale, poseAnimSpec)
	syncPose := func(instant bool) {
		anim.JumpOrAnimate(animX, lb.OffsetX, poseAnimSpec, instant || reduced)
		anim.JumpOrAnimate(animY, lb.OffsetY, poseAnimSpec, instant || reduced)
		anim.JumpOrAnimate(animScale, lb.Scale, poseAnimSpec, instant || reduced)
		scaleSig.Set(lb.Scale)
		transformedSig.Set(lb.Scale != 1 || lb.OffsetX != 0 || lb.OffsetY != 0)
	}
	resetTransform := func() { lb.Scale, lb.OffsetX, lb.OffsetY = 1, 0, 0; syncPose(false) }
	setScale := func(next float32) {
		lb.Scale = min(float32(5), max(float32(0.25), next))
		if lb.Scale <= 1.01 {
			lb.OffsetX, lb.OffsetY = 0, 0
		}
		syncPose(false)
	}
	stepIndex := func(delta int) {
		if len(lb.Images) <= 1 {
			return
		}
		lb.Index = (lb.Index + delta + len(lb.Images)) % len(lb.Images)
		idxSig.Set(lb.Index)
		resetTransform()
	}
	imageAt := func(i int) state.LightboxImage {
		if i < 0 || i >= len(lb.Images) {
			i = 0
		}
		return lb.Images[i]
	}

	glassPillBg, glassPillBorder, white := s.RGBA(20, 20, 22, 0.72), s.RGBA(255, 255, 255, 0.14), s.RGB(255, 255, 255)
	glassIconBtn := func(key string, ic *ui.SVG, label, tip string, tipSide theme.TooltipPlacement, onClick func()) {
		btn := ui.ButtonBase().Key(key).Style(
			s.Width(30), s.Height(30), s.Radius(15), s.Align(s.Center), s.Justify(s.Center),
			s.Cursor(s.CursorPointer), s.Hover(s.Background(s.RGBA(255, 255, 255, 0.16))),
		).Group().Label(label)
		p.Hover(btn)
		theme.AttachTooltip(btn, tip, tipSide)
		btn.Children(func() { kit.AnimatedIconGroup(key+"-ic", ic, 15, white, reduced) })
		btn.OnClick(onClick)
	}

	ui.Overlay(func() {
		// 底层 72% 深色遮罩：点击空白关闭，不包裹图片与按钮避免误关。
		scrim := ui.ButtonBase().Key("lightbox-backdrop").Style(
			s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
			s.Background(s.RGBA(0, 0, 0, 0.72)), theme.DialogBackdropAttr(p.Reduced),
		).Modal().Role(ui.RoleDialog).Label(func() string { return m.LightboxLabel(imageAt(idxSig.Get()).Title) })
		scrim.OverlayShortcut(0, ui.KeyEscape, a.CloseImageLightbox)
		scrim.OverlayShortcut(0, ui.KeyEqual, func() { setScale(lb.Scale * 1.25) })
		scrim.OverlayShortcut(ui.Cmd, ui.KeyEqual, func() { setScale(lb.Scale * 1.25) })
		scrim.OverlayShortcut(0, ui.KeyMinus, func() { setScale(lb.Scale / 1.25) })
		scrim.OverlayShortcut(ui.Cmd, ui.KeyMinus, func() { setScale(lb.Scale / 1.25) })
		scrim.OverlayShortcut(0, ui.Key0, resetTransform)
		scrim.OverlayShortcut(ui.Cmd, ui.Key0, resetTransform)
		if len(lb.Images) > 1 {
			scrim.OverlayShortcut(0, ui.KeyLeft, func() { stepIndex(-1) })
			scrim.OverlayShortcut(0, ui.KeyRight, func() { stepIndex(1) })
		}
		scrim.OnClick(a.CloseImageLightbox)

		maxImgWFn := func() s.Length { return s.Px(max(float32(200), winSize.Get().Width-120)) }
		maxImgHFn := func() s.Length { return s.Px(max(float32(200), winSize.Get().Height-140)) }
		ui.Box().Key("lightbox-stage-wrap").Style(
			s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
			s.Align(s.Center), s.Justify(s.Center), s.Overflow(s.Clip),
		).PassThrough(true).Children(func() {
			var dragging bool
			var lastWinX, lastWinY float32
			stage := ui.Box().Key("lightbox-stage").Style(
				s.MaxWidth(maxImgWFn), s.MaxHeight(maxImgHFn), s.Radius(p.RCard), s.Overflow(s.Clip),
				s.When(func() bool { return scaleSig.Get() > 1.01 }, s.Cursor(s.CursorGrab)),
				ui.LivePose(ui.AnimatedPose{X: animX, Y: animY, Scale: animScale}),
			)
			// 消费点击避免穿透到遮罩；双击 1x↔2x；放大时可拖拽平移。
			stage.OnClick(func() {})
			stage.OnPointer(func(ev ui.PointerEvent) {
				switch ev.Kind {
				case ui.PointerPress:
					if ev.Button != 0 {
						return
					}
					if ev.Clicks == 2 {
						dragging = false
						if lb.Scale > 1.05 {
							resetTransform()
						} else {
							setScale(2.0)
						}
						return
					}
					if lb.Scale > 1.01 {
						dragging = true
						lastWinX, lastWinY = ev.Window.X, ev.Window.Y
					}
				case ui.PointerMove:
					if dragging {
						lb.OffsetX += ev.Window.X - lastWinX
						lb.OffsetY += ev.Window.Y - lastWinY
						lastWinX, lastWinY = ev.Window.X, ev.Window.Y
						syncPose(true)
					}
				case ui.PointerRelease, ui.PointerCancel:
					dragging = false
				}
			})
			stage.Children(func() {
				ui.Dynamic(func() {
					a.Signals.Watch(kit.DomainOverlays)
					cur := imageAt(idxSig.Get())
					source, bmpLoading := a.resolveLightboxSource(cur)
					if source != nil {
						switch src := source.(type) {
						case *ui.Bitmap:
							ui.Image(src).Fit(ui.Contain).Style(s.MaxWidth(maxImgWFn), s.MaxHeight(maxImgHFn))
						case *ui.SVG:
							ui.Image(src).Fit(ui.Contain).Style(s.MaxWidth(maxImgWFn), s.MaxHeight(maxImgHFn))
						}
					} else if bmpLoading {
						ui.Box().Style(s.Padding(24, 32), s.Background(p.Float)).Children(func() {
							ui.Text(m.CommonLoading()).Style(s.FontSize(13), s.TextColor(p.InkMuted))
						})
					} else {
						ui.Box().Style(s.Padding(24, 32), s.Background(p.Float)).Children(func() {
							ui.Text(m.LightboxLoadFailed(cur.Title)).Style(s.FontSize(13), s.TextColor(p.InkMuted))
						})
					}
				})
			})
		})

		// 顶栏：左侧文件名，右侧毛玻璃工具条（标注、复制图片、另存为、关闭）。
		ui.Row().Key("lightbox-topbar").Style(
			s.Position(s.Absolute), s.Top(16), s.Left(20), s.Right(20), s.Align(s.Center), s.Gap(12),
		).PassThrough(true).Children(func() {
			ui.Text(func() string { return imageAt(idxSig.Get()).Title }).Style(
				s.FontSize(13.5), s.FontWeight(500), s.TextColor(white),
				s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
			)
			ui.Spacer()
			ui.Row().Key("lightbox-toolbar").Style(
				s.Padding(4), s.Gap(2), s.Radius(19), s.Background(glassPillBg),
				s.BorderWidth(1), s.BorderColor(glassPillBorder), s.Align(s.Center),
			).Children(func() {
				host := a.host.orEmpty()
				openAnnotate := host.OpenLightboxAnnotate
				if openAnnotate == nil && host.Annotate != nil {
					openAnnotate = func(srcPath string, fromBubble bool, sessionID string) {
						deskannotate.Open(a.App, host.Annotate, srcPath, fromBubble, sessionID)
					}
				}
				if openAnnotate != nil {
					glassIconBtn("lightbox-annotate", icons.Pencil, m.AnnotateButton(), m.AnnotateButtonTooltip(), theme.TooltipBottom, func() {
						cur := imageAt(idxSig.Peek())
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
				cpBtn := ui.ButtonBase().Key("lightbox-copy").Style(
					s.Width(30), s.Height(30), s.Radius(15), s.Align(s.Center), s.Justify(s.Center),
					s.Cursor(s.CursorPointer), s.Hover(s.Background(s.RGBA(255, 255, 255, 0.16))),
				).Group().Label(m.LightboxCopyLabel())
				p.Hover(cpBtn)
				theme.AttachTooltip(cpBtn, m.LightboxCopyTooltip(), theme.TooltipBottom)
				cpBtn.Children(func() {
					ui.Dynamic(func() {
						if copiedSig.Get() {
							ui.Icon(icons.Check).Style(s.Width(15), s.Height(15), s.TextColor(p.Ok))
							return
						}
						kit.AnimatedIconGroup("lightbox-copy-ic", icons.Copy, 15, white, reduced)
					})
				})
				cpBtn.OnClick(func() {
					cur := imageAt(idxSig.Peek())
					raw, err := a.readLightboxImageBytes(cur)
					if err != nil {
						a.PushToast(ui.Toast{Title: m.LightboxCopyFailedToast(err.Error()), Type: "error"})
						return
					}
					if err := a.writeImageToClipboard(raw); err != nil {
						if a.Host.SaveFileDialog != nil {
							a.PushToast(ui.Toast{Title: m.LightboxCopyFallbackSaveToast()})
							a.saveLightboxImageWithBytes(cur, raw)
							return
						}
						a.PushToast(ui.Toast{Title: m.LightboxCopyFailedToast(err.Error()), Type: "error"})
						return
					}
					lb.CopiedUntil = c.Now().Add(1500 * time.Millisecond)
					copiedSig.Set(true)
					stopCopiedTimer()
					cancelCopied = c.After(1500*time.Millisecond, func() { cancelCopied = nil; copiedSig.Set(false) })
				})
				glassIconBtn("lightbox-save", icons.Download, m.LightboxSaveAsLabel(), m.LightboxSaveAsTooltip(), theme.TooltipBottom, func() {
					if a.Host.SaveFileDialog == nil {
						return
					}
					cur := imageAt(idxSig.Peek())
					raw, err := a.readLightboxImageBytes(cur)
					if err != nil {
						a.PushToast(ui.Toast{Title: m.LightboxReadSourceFailedToast(err.Error()), Type: "error"})
						return
					}
					a.saveLightboxImageWithBytes(cur, raw)
				})
				glassIconBtn("lightbox-close", icons.Close, m.LightboxCloseLabel(), m.SettingsCloseTooltip(), theme.TooltipBottom, a.CloseImageLightbox)
			})
		})

		// 左下角毛玻璃缩放条（- / 100% / + / 适应）。
		ui.Row().Key("lightbox-zoombar").Style(
			s.Position(s.Absolute), s.Left(20), s.Bottom(20), s.Padding(4, 6), s.Gap(2), s.Radius(19),
			s.Background(glassPillBg), s.BorderWidth(1), s.BorderColor(glassPillBorder), s.Align(s.Center),
		).Children(func() {
			glassIconBtn("lightbox-zoom-out", icons.ZoomOut, m.LightboxZoomOutLabel(), m.LightboxZoomOutTooltip(), theme.TooltipTop, func() {
				setScale(lb.Scale / 1.25)
			})
			pctBtn := ui.ButtonBase().Key("lightbox-zoom-pct").Style(
				s.Height(28), s.Padding(0, 8), s.Radius(14), s.Align(s.Center), s.Justify(s.Center),
				s.Cursor(s.CursorPointer), s.Hover(s.Background(s.RGBA(255, 255, 255, 0.14))),
			).Label(m.LightboxZoomResetLabel())
			p.Hover(pctBtn)
			theme.AttachTooltip(pctBtn, m.LightboxZoomResetTooltip(), theme.TooltipTop)
			pctBtn.Children(func() {
				ui.Text(func() string {
					return fmt.Sprintf("%d%%", int(math.Round(float64(scaleSig.Get())*100)))
				}).Style(s.FontSize(12), s.TextColor(white), s.FontFeatures("tnum"), s.SingleLine(true))
			})
			pctBtn.OnClick(resetTransform)
			glassIconBtn("lightbox-zoom-in", icons.ZoomIn, m.LightboxZoomInLabel(), m.LightboxZoomInTooltip(), theme.TooltipTop, func() {
				setScale(lb.Scale * 1.25)
			})
			ui.Show(transformedSig.Get, func() {
				glassIconBtn("lightbox-zoom-fit", icons.Maximize2, m.LightboxZoomFitLabel(), m.LightboxZoomFitTooltip(), theme.TooltipTop, resetTransform)
			})
		})

		// 多图时底部居中毛玻璃页码药丸与左右切换按钮。
		if len(lb.Images) > 1 {
			ui.Row().Key("lightbox-pager-wrap").Style(
				s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(22), s.Justify(s.Center),
			).PassThrough(true).Children(func() {
				ui.Row().Key("lightbox-pager").Style(
					s.Height(30), s.Padding(0, 12), s.Radius(15), s.Background(glassPillBg),
					s.BorderWidth(1), s.BorderColor(glassPillBorder), s.Align(s.Center), s.Justify(s.Center),
				).Children(func() {
					ui.Text(func() string { return fmt.Sprintf("%d / %d", idxSig.Get()+1, len(lb.Images)) }).Style(
						s.FontSize(12.5), s.TextColor(s.RGBA(255, 255, 255, 0.88)),
						s.FontFeatures("tnum"), s.SingleLine(true),
					)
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
					s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
					s.Hover(s.Background(s.RGBA(255, 255, 255, 0.24))),
				).Group().Label(label)
				p.Hover(btn)
				btn.Children(func() { kit.AnimatedIconGroup(key+"-ic", ic, 18, white, reduced) })
				btn.OnClick(func() { stepIndex(delta) })
			}
			buildNavBtn("lightbox-prev", true, icons.ChevronLeft, m.LightboxPrev(), -1)
			buildNavBtn("lightbox-next", false, icons.Chevron, m.LightboxNext(), 1)
		}
	})
}
