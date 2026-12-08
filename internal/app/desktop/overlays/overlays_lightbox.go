// overlays_lightbox.go 负责媒体原图读取与支持缩放/切图/复制/保存的全屏图片灯箱。
package overlays

import (
	"fmt"
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	deskannotate "plume/internal/app/desktop/annotate"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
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
	reducedFn := a.ReduceMotion
	var localTrack theme.DialogMotionTrack
	track := &localTrack
	if a.host != nil && WindowOverlayPaneID(a.App) == "" {
		track = &a.host.lightboxTrack
	}
	var cachedLB *state.ImageLightboxState
	openReader := func() bool {
		a.Signals.Watch(kit.DomainOverlays)
		lb := a.Overlays.Lightbox
		if match(lb) {
			cachedLB = lb
			return true
		}
		return false
	}
	mounted, animating := theme.BindDialogMotion(track, openReader, reducedFn)
	curLB := func() *state.ImageLightboxState {
		if cur := a.Overlays.Lightbox; match(cur) {
			cachedLB = cur
			return cur
		}
		return cachedLB
	}
	ui.Show(mounted.Get, func() {
		if lb := curLB(); lb == nil || len(lb.Images) == 0 {
			return
		}
		a.buildImageLightboxBody(p, curLB, track, openReader, animating)
	})
}

func (a *view) buildImageLightboxBody(p theme.Palette, curLB func() *state.ImageLightboxState, track *theme.DialogMotionTrack, openReader func() bool, animating ui.Reader[bool]) {
	c, lb0 := ui.Current(), curLB()
	winSize := c.Size()
	m := locales.In(c.Locale())
	reduced := a.ReduceMotion() || p.Reduced
	leavingReader := func() bool { return !openReader() }
	if lb0.Index < 0 || lb0.Index >= len(lb0.Images) {
		lb0.Index = 0
	}
	if lb0.Scale <= 0 {
		lb0.Scale = 1
	}
	idxSig, scaleSig := ui.NewSignal(lb0.Index), ui.NewSignal(lb0.Scale)
	fitScaleSig, dprSig := ui.NewSignal[float32](1), ui.NewSignal[float32](1)
	var lastDPR float32 = 1
	transformedSig, copiedSig := ui.NewSignal(lb0.Scale != 1 || lb0.OffsetX != 0 || lb0.OffsetY != 0), ui.NewSignal(c.Now().Before(lb0.CopiedUntil))

	var cancelCopied func()
	stopCopiedTimer := func() {
		if cancelCopied != nil {
			cancelCopied()
			cancelCopied = nil
		}
	}
	ui.OnCleanup(stopCopiedTimer)
	if copiedSig.Peek() {
		cancelCopied = c.After(lb0.CopiedUntil.Sub(c.Now()), func() { cancelCopied = nil; copiedSig.Set(false) })
	}

	poseAnimSpec := ui.Animation{Duration: 140 * time.Millisecond, Ease: anim.EasePlumeOut}
	animX, animY, animScale := ui.NewAnimated(lb0.OffsetX, poseAnimSpec), ui.NewAnimated(lb0.OffsetY, poseAnimSpec), ui.NewAnimated(lb0.Scale, poseAnimSpec)
	syncPose := func(instant bool) {
		lb := curLB()
		anim.JumpOrAnimate(animX, lb.OffsetX, poseAnimSpec, instant || reduced)
		anim.JumpOrAnimate(animY, lb.OffsetY, poseAnimSpec, instant || reduced)
		anim.JumpOrAnimate(animScale, lb.Scale, poseAnimSpec, instant || reduced)
		scaleSig.Set(lb.Scale)
		transformedSig.Set(lb.Scale != 1 || lb.OffsetX != 0 || lb.OffsetY != 0)
	}
	resetTransform := func() {
		lb := curLB()
		lb.Scale, lb.OffsetX, lb.OffsetY = 1, 0, 0
		syncPose(false)
	}
	setScale := func(next float32) {
		lb := curLB()
		lb.Scale = min(float32(5), max(float32(0.25), next))
		if lb.Scale <= 1.01 {
			lb.OffsetX, lb.OffsetY = 0, 0
		}
		syncPose(false)
	}
	stepIndex := func(delta int) {
		lb := curLB()
		if len(lb.Images) > 1 {
			lb.Index = (lb.Index + delta + len(lb.Images)) % len(lb.Images)
			idxSig.Set(lb.Index)
			resetTransform()
		}
	}
	imageAt := func(i int) state.LightboxImage {
		lb := curLB()
		if lb == nil || len(lb.Images) == 0 {
			return state.LightboxImage{}
		}
		if i < 0 || i >= len(lb.Images) {
			return lb.Images[0]
		}
		return lb.Images[i]
	}
	ui.Watch(func() *state.ImageLightboxState {
		a.Signals.Watch(kit.DomainOverlays)
		return curLB()
	}, func(next, prev *state.ImageLightboxState) {
		if next == nil || next == prev || len(next.Images) == 0 {
			return
		}
		if next.Index < 0 || next.Index >= len(next.Images) {
			next.Index = 0
		}
		if next.Scale <= 0 {
			next.Scale = 1
		}
		idxSig.Set(next.Index)
		syncPose(true)
	})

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
	bindFadeEffect := func(el ui.Element, withScale bool) {
		var margin ui.Point
		if withScale {
			margin = theme.DialogEffectMargin
		}
		ui.Effect(func() {
			if animating.Get() || !openReader() {
				el.Effect(theme.DialogScaleFadeEffect(track, margin))
			} else {
				el.Effect(nil)
			}
		})
	}

	ui.Show(openReader, func() {
		ui.Overlay(func() {
			guard := ui.Box().Key("lightbox-modal-guard").Style(s.Position(s.Absolute), s.Width(0), s.Height(0)).Modal().IgnoreInput(true)
			guard.OverlayShortcut(0, ui.KeyEscape, a.CloseImageLightbox)
			zoomIn, zoomOut := func() { setScale(curLB().Scale * 1.25) }, func() { setScale(curLB().Scale / 1.25) }
			for _, mod := range []ui.Modifiers{0, ui.Cmd} {
				guard.OverlayShortcut(mod, ui.KeyEqual, zoomIn)
				guard.OverlayShortcut(mod, ui.KeyMinus, zoomOut)
				guard.OverlayShortcut(mod, ui.Key0, resetTransform)
			}
			guard.OverlayShortcut(0, ui.KeyLeft, func() { stepIndex(-1) })
			guard.OverlayShortcut(0, ui.KeyRight, func() { stepIndex(1) })
		})
	})

	ui.Overlay(func() {
		// 底层 72% 深色遮罩：随 track 平滑淡入淡出，退场期立即放行底层输入且不挂 Modal 阻断交互。
		scrim := ui.Box().Key("lightbox-backdrop").Style(
			s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
		).IgnoreInput(leavingReader).AccessHidden(leavingReader).
			Role(ui.RoleDialog).Label(func() string { return m.LightboxLabel(imageAt(idxSig.Get()).Title) })
		scrim.Draw(func(painter *ui.Painter, r ui.Rect) {
			if sc := painter.Scale(); sc > 0 && math.Abs(float64(sc-lastDPR)) > 0.01 {
				lastDPR = sc
				c.Post(func() { dprSig.Set(sc) })
			}
			cur, moving, _ := track.Sample(painter.Now())
			if moving {
				painter.RepaintNext()
			}
			if cur <= kit.DialogOverlayEpsilon {
				return
			}
			painter.Fill(r, s.RGBA(0, 0, 0, 0.72*cur), 0)
		})
		scrim.OnPress(func(down bool) {
			if down && openReader() {
				a.CloseImageLightbox()
			}
		})

		maxImgWVal := func() float32 { return max(float32(200), winSize.Get().Width-120) }
		maxImgHVal := func() float32 { return max(float32(200), winSize.Get().Height-140) }
		maxImgWFn := func() s.Length { return s.Px(maxImgWVal()) }
		maxImgHFn := func() s.Length { return s.Px(maxImgHVal()) }
		stageWrap := ui.Box().Key("lightbox-stage-wrap").Style(
			s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
			s.Align(s.Center), s.Justify(s.Center), s.Overflow(s.Clip),
		).PassThrough(true).IgnoreInput(leavingReader).AccessHidden(leavingReader)
		stageWrap.Children(func() {
			var dragging bool
			var lastWinX, lastWinY float32
			stage := ui.Box().Key("lightbox-stage").Style(
				s.MaxWidth(maxImgWFn), s.MaxHeight(maxImgHFn), s.Radius(p.RCard), s.Overflow(s.Clip),
				s.When(func() bool { return scaleSig.Get() > 1.01 }, s.Cursor(s.CursorGrab)),
				ui.LivePose(ui.AnimatedPose{X: animX, Y: animY, Scale: animScale}),
			).IgnoreInput(leavingReader)
			bindFadeEffect(stage, true)
			stage.OnClick(func() {})
			stage.OnScroll(func(ev ui.ScrollEvent) bool {
				if !openReader() || ev.DY == 0 {
					return false
				}
				factor := float32(1.08)
				if ev.DY > 0 {
					factor = 1 / factor
				}
				setScale(curLB().Scale * factor)
				return true
			})
			stage.OnPointer(func(ev ui.PointerEvent) {
				lb := curLB()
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
					} else if lb.Scale > 1.01 {
						dragging, lastWinX, lastWinY = true, ev.Window.X, ev.Window.Y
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
					_ = a.Composer.MediaBitmaps.EnsureVersion().Get()
					cur := imageAt(idxSig.Get())
					source, bmpLoading := a.resolveLightboxSource(cur)
					if source != nil {
						pxW, pxH, isVec := lightboxSourceIntrinsicSize(source)
						dispW, dispH, fit := ComputeLightboxDisplaySize(pxW, pxH, isVec, dprSig.Get(), maxImgWVal(), maxImgHVal())
						if math.Abs(float64(fit-fitScaleSig.Peek())) > 0.005 {
							f := fit
							c.Post(func() { fitScaleSig.Set(f) })
						}
						imgStyle := []s.Attr{s.MaxWidth(maxImgWFn), s.MaxHeight(maxImgHFn)}
						if dispW > 0 && dispH > 0 {
							imgStyle = []s.Attr{s.Width(s.Px(dispW)), s.Height(s.Px(dispH))}
						}
						ui.Image(func() ui.ImageSource { return source }).Fit(ui.Contain).Style(imgStyle...)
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

		// 顶栏：左侧文件名，右侧毛玻璃工具条（标注、复制图片、另存为、关闭），协同淡入淡出。
		topBar := ui.Row().Key("lightbox-topbar").Style(
			s.Position(s.Absolute), s.Top(16), s.Left(20), s.Right(20), s.Align(s.Center), s.Gap(12),
		).PassThrough(true).IgnoreInput(leavingReader).AccessHidden(leavingReader)
		topBar.Children(func() {
			titleEl := ui.Text(func() string { return imageAt(idxSig.Get()).Title }).Style(
				s.FontSize(13.5), s.FontWeight(500), s.TextColor(white),
				s.SingleLine(true), s.Shrink(1), s.MinWidth(0),
			).IgnoreInput(leavingReader)
			bindFadeEffect(titleEl, false)
			ui.Spacer()
			toolbar := ui.Row().Key("lightbox-toolbar").Style(
				s.Padding(4), s.Gap(2), s.Radius(19), s.Background(glassPillBg),
				s.BorderWidth(1), s.BorderColor(glassPillBorder), s.Align(s.Center),
			).IgnoreInput(leavingReader)
			bindFadeEffect(toolbar, false)
			toolbar.Children(func() {
				host := a.host.orEmpty()
				openAnnotate := host.OpenLightboxAnnotate
				if openAnnotate == nil && host.Annotate != nil {
					openAnnotate = func(srcPath string, fromBubble bool, sessionID string) {
						deskannotate.Open(a.App, host.Annotate, srcPath, fromBubble, sessionID)
					}
				}
				if openAnnotate != nil {
					glassIconBtn("lightbox-annotate", icons.Pencil, m.AnnotateButton(), m.AnnotateButtonTooltip(), theme.TooltipBottom, func() {
						a.openLightboxAnnotate(imageAt(idxSig.Peek()), m, openAnnotate)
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
					if !a.copyLightboxImage(imageAt(idxSig.Peek()), m) {
						return
					}
					curLB().CopiedUntil = c.Now().Add(1500 * time.Millisecond)
					copiedSig.Set(true)
					stopCopiedTimer()
					cancelCopied = c.After(1500*time.Millisecond, func() { cancelCopied = nil; copiedSig.Set(false) })
				})
				glassIconBtn("lightbox-save", icons.Download, m.LightboxSaveAsLabel(), m.LightboxSaveAsTooltip(), theme.TooltipBottom, func() {
					a.saveLightboxImage(imageAt(idxSig.Peek()), m)
				})
				glassIconBtn("lightbox-close", icons.Close, m.LightboxCloseLabel(), m.SettingsCloseTooltip(), theme.TooltipBottom, a.CloseImageLightbox)
			})
		})

		// 左下角毛玻璃缩放条（- / 真实缩放% / + / 适应），协同淡入淡出。
		zoomBar := ui.Row().Key("lightbox-zoombar").Style(
			s.Position(s.Absolute), s.Left(20), s.Bottom(20), s.Padding(4, 6), s.Gap(2), s.Radius(19),
			s.Background(glassPillBg), s.BorderWidth(1), s.BorderColor(glassPillBorder), s.Align(s.Center),
		).IgnoreInput(leavingReader).AccessHidden(leavingReader)
		bindFadeEffect(zoomBar, false)
		zoomBar.Children(func() {
			glassIconBtn("lightbox-zoom-out", icons.ZoomOut, m.LightboxZoomOutLabel(), m.LightboxZoomOutTooltip(), theme.TooltipTop, func() { setScale(curLB().Scale / 1.25) })
			pctBtn := ui.ButtonBase().Key("lightbox-zoom-pct").Style(
				s.Height(28), s.Padding(0, 8), s.Radius(14), s.Align(s.Center), s.Justify(s.Center),
				s.Cursor(s.CursorPointer), s.Hover(s.Background(s.RGBA(255, 255, 255, 0.14))),
			).Label(m.LightboxZoomResetLabel())
			p.Hover(pctBtn)
			theme.AttachTooltip(pctBtn, m.LightboxZoomResetTooltip(), theme.TooltipTop)
			pctBtn.Children(func() {
				ui.Text(func() string {
					return fmt.Sprintf("%d%%", max(1, int(math.Round(float64(fitScaleSig.Get()*scaleSig.Get())*100))))
				}).Style(s.FontSize(12), s.TextColor(white), s.FontFeatures("tnum"), s.SingleLine(true))
			})
			pctBtn.OnClick(resetTransform)
			glassIconBtn("lightbox-zoom-in", icons.ZoomIn, m.LightboxZoomInLabel(), m.LightboxZoomInTooltip(), theme.TooltipTop, func() { setScale(curLB().Scale * 1.25) })
			ui.Show(transformedSig.Get, func() {
				glassIconBtn("lightbox-zoom-fit", icons.Maximize2, m.LightboxZoomFitLabel(), m.LightboxZoomFitTooltip(), theme.TooltipTop, resetTransform)
			})
		})

		// 多图时底部居中毛玻璃页码药丸与左右切换按钮。
		ui.Show(func() bool { a.Signals.Watch(kit.DomainOverlays); return len(curLB().Images) > 1 }, func() {
			a.buildLightboxPager(p, winSize, curLB, idxSig, leavingReader, bindFadeEffect, stepIndex, m, reduced)
		})
	})
}
