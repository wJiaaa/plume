// overlays_lightbox.go 实现全屏图片灯箱：260ms FLIP 飞行开合、300ms 多图同屏横滑、
// 1x 自然尺寸防暴拉缩放、拖拽平移、隐藏顶栏文件名与退场零阻塞。
package overlays

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

var (
	lbGlassBg     = s.RGBA(20, 20, 22, 0.72)
	lbGlassBorder = s.RGBA(255, 255, 255, 0.14)
	lbWhite       = s.RGB(255, 255, 255)
	lbFullAbs     = s.Of(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0))
	lbIconBtnAttr = s.Of(
		s.Width(30), s.Height(30), s.Radius(15), s.Align(s.Center), s.Justify(s.Center),
		s.Cursor(s.CursorPointer), s.Hover(s.Background(s.RGBA(255, 255, 255, 0.16))),
	)
	lbPoseAnimSpec = ui.Animation{Duration: 140 * time.Millisecond, Ease: anim.EasePlumeOut}
)

func cancelTimer(fn *func()) {
	if *fn != nil {
		(*fn)()
		*fn = nil
	}
}

func scheduleLightboxTimer(c *ui.Context, cancel *func(), sample func(time.Time) (float32, bool, time.Duration), onDone func()) {
	cancelTimer(cancel)
	if _, moving, rem := sample(c.Now()); moving {
		if rem <= 0 {
			rem = 16 * time.Millisecond
		}
		*cancel = c.After(rem, func() {
			*cancel = nil
			scheduleLightboxTimer(c, cancel, sample, onDone)
		})
		return
	}
	onDone()
}

func (a *view) buildImageLightbox() {
	a.buildImageLightboxFor(func(lb *state.ImageLightboxState) bool {
		return lb != nil && len(lb.Images) > 0
	})
}

func (a *view) buildImageLightboxFor(match func(*state.ImageLightboxState) bool) {
	c := ui.Current()
	r := theme.Reader()
	reducedOf := theme.ReducedOf(r)
	var localMotion lightboxMotionState
	st := &localMotion
	if a.host != nil && WindowOverlayPaneID(a.App) == "" {
		st = &a.host.lightboxMotion
	}
	isReduced := func() bool { return ui.Untrack(reducedOf) || a.ReduceMotion() }
	watchReduced := func() bool { return reducedOf() || a.WatchReduceMotion() }
	readLB := func() *state.ImageLightboxState {
		a.Signals.Watch(kit.DomainOverlays)
		if lb := a.Overlays.Lightbox; match(lb) {
			return lb
		}
		return nil
	}
	initOpen, initFlying, initClosing, initSliding := st.syncFromApp(c, ui.Untrack(readLB), r.Peek().RCard, isReduced(), a.resolveLightboxSource)
	openSig, flyingSig := ui.NewSignal(initOpen), ui.NewSignal(initFlying)
	closingSig, slidingSig := ui.NewSignal(initClosing), ui.NewSignal(initSliding)

	var cancelFlight, cancelSlide func()
	ui.OnCleanup(func() {
		cancelTimer(&cancelFlight)
		cancelTimer(&cancelSlide)
		if !st.wasOpen {
			anim.SetLightboxOwnedSource(c, "")
		}
	})
	scheduleFlight := func() {
		if st.track.Phase != anim.ImageFlightOpening && st.track.Phase != anim.ImageFlightClosing {
			return
		}
		scheduleLightboxTimer(c, &cancelFlight, st.track.Sample, func() {
			if st.track.Phase == anim.ImageFlightOpening {
				st.track.Phase = anim.ImageFlightSettled
				flyingSig.Set(false)
				return
			}
			st.track.Reset()
			st.syncOwnedSource(c, false)
			closingSig.Set(false)
		})
	}
	scheduleSlide := func() {
		if !st.slide.Active {
			return
		}
		scheduleLightboxTimer(c, &cancelSlide, st.slide.Sample, func() {
			st.slide.Reset()
			slidingSig.Set(false)
		})
	}
	if initFlying || initClosing {
		scheduleFlight()
	}
	if initSliding {
		scheduleSlide()
	}
	ui.Watch(readLB, func(lb, _ *state.ImageLightboxState) {
		cancelTimer(&cancelFlight)
		cancelTimer(&cancelSlide)
		open, flying, closing, sliding := st.syncFromApp(c, lb, r.Peek().RCard, isReduced(), a.resolveLightboxSource)
		flyingSig.Set(flying)
		closingSig.Set(closing)
		slidingSig.Set(sliding)
		openSig.Set(open)
		if flying || closing {
			scheduleFlight()
		}
		if sliding {
			scheduleSlide()
		}
	})

	// 打开态：整层作为 Modal 根容器，Tab 焦点圈完整覆盖工具条与切图按钮；关闭瞬间卸载 Modal 立即放行底层输入。
	ui.Show(openSig.Get, func() {
		if lb := ui.Untrack(readLB); lb != nil && len(lb.Images) > 0 {
			a.buildLightboxOpenModal(r, st, readLB, flyingSig, slidingSig, isReduced, watchReduced, scheduleFlight, scheduleSlide)
		}
	})
	// 退场态：无 Modal、IgnoreInput + AccessHidden 的纯动画层，倒飞回源矩形或轻缩淡出。
	ui.Show(closingSig.Get, func() {
		a.buildLightboxClosingLayer(c, st, scheduleFlight)
	})
}

type lightboxModalCtrl struct {
	v                             *view
	c                             *ui.Context
	r                             ui.Reader[theme.Palette]
	st                            *lightboxMotionState
	winSize                       ui.Reader[ui.Size]
	curLB                         func() *state.ImageLightboxState
	isReduced, watchReduced       func() bool
	flyingSig, slidingSig         *ui.Signal[bool]
	idxSig                        *ui.Signal[int]
	scaleSig, fitScaleSig, dprSig *ui.Signal[float32]
	transformedSig, copiedSig     *ui.Signal[bool]
	animX, animY, animScale       *ui.Animated
	cancelCopied                  func()
	scheduleFlight, scheduleSlide func()
}

func (a *view) buildLightboxOpenModal(
	r ui.Reader[theme.Palette], st *lightboxMotionState, curLB func() *state.ImageLightboxState,
	flyingSig, slidingSig *ui.Signal[bool], isReduced, watchReduced func() bool, scheduleFlight, scheduleSlide func(),
) {
	c := ui.Current()
	lb0 := ui.Untrack(curLB)
	if lb0.Index < 0 || lb0.Index >= len(lb0.Images) {
		lb0.Index = 0
	}
	if lb0.Scale <= 0 {
		lb0.Scale = 1
	}
	ctrl := &lightboxModalCtrl{
		v: a, c: c, r: r, st: st, winSize: c.Size(), curLB: curLB,
		isReduced: isReduced, watchReduced: watchReduced, flyingSig: flyingSig, slidingSig: slidingSig,
		idxSig: ui.NewSignal(lb0.Index), scaleSig: ui.NewSignal(lb0.Scale),
		fitScaleSig: ui.NewSignal[float32](1), dprSig: ui.NewSignal[float32](1),
		transformedSig: ui.NewSignal(lb0.Scale != 1 || lb0.OffsetX != 0 || lb0.OffsetY != 0),
		copiedSig:      ui.NewSignal(c.Now().Before(lb0.CopiedUntil)),
		animX:          ui.NewAnimated(lb0.OffsetX, lbPoseAnimSpec),
		animY:          ui.NewAnimated(lb0.OffsetY, lbPoseAnimSpec),
		animScale:      ui.NewAnimated(lb0.Scale, lbPoseAnimSpec),
		scheduleFlight: scheduleFlight, scheduleSlide: scheduleSlide,
	}
	ui.OnCleanup(func() { cancelTimer(&ctrl.cancelCopied) })
	if ctrl.copiedSig.Peek() {
		ctrl.cancelCopied = c.After(lb0.CopiedUntil.Sub(c.Now()), func() { ctrl.cancelCopied = nil; ctrl.copiedSig.Set(false) })
	}
	ui.Watch(curLB, func(next, prev *state.ImageLightboxState) {
		if next != nil && next != prev && len(next.Images) > 0 {
			if next.Index < 0 || next.Index >= len(next.Images) {
				next.Index = 0
			}
			if next.Scale <= 0 {
				next.Scale = 1
			}
			ctrl.idxSig.Set(next.Index)
			ctrl.syncPose(true)
		}
	})

	ui.Overlay(func() {
		root := ui.Box().Key("lightbox-dialog").Style(lbFullAbs).Role(ui.RoleDialog).Modal().
			Label(func() string {
				return locales.LightboxLabel(ctrl.imageAt(ctrl.idxSig.Get()).Title)
			})
		root.OverlayShortcut(0, ui.KeyEscape, a.CloseImageLightbox)
		zoomIn := func() { ctrl.setScale(ui.Untrack(curLB).Scale * 1.25) }
		zoomOut := func() { ctrl.setScale(ui.Untrack(curLB).Scale / 1.25) }
		for _, mod := range []ui.Modifiers{0, ui.Cmd} {
			root.OverlayShortcut(mod, ui.KeyEqual, zoomIn)
			root.OverlayShortcut(mod, ui.KeyMinus, zoomOut)
			root.OverlayShortcut(mod, ui.Key0, ctrl.resetTransform)
		}
		root.OverlayShortcut(0, ui.KeyLeft, func() { ctrl.stepIndex(-1) })
		root.OverlayShortcut(0, ui.KeyRight, func() { ctrl.stepIndex(1) })
		root.Children(func() {
			var lastDPR float32 = 1
			scrim := ui.Box().Key("lightbox-backdrop").Style(lbFullAbs)
			scrim.Draw(func(painter *ui.Painter, r ui.Rect) {
				if sc := painter.Scale(); sc > 0 && math.Abs(float64(sc-lastDPR)) > 0.01 {
					lastDPR = sc
					c.Post(func() { ctrl.dprSig.Set(sc) })
				}
				alpha, moving := st.track.BackdropAlpha(painter.Now(), anim.LightboxFlightDuration)
				if moving {
					painter.AnimationFrame()
				}
				if alpha > 0.001 {
					painter.Fill(r, s.RGBA(0, 0, 0, 0.72*alpha), 0)
				}
			})
			scrim.OnClick(a.CloseImageLightbox)
			a.buildLightboxStage(ctrl)
			a.buildLightboxBars(ctrl, zoomIn, zoomOut)
		})
	})
}

func (a *view) buildLightboxStage(ctrl *lightboxModalCtrl) {
	maxWVal := func() float32 { return max(float32(200), ctrl.winSize.Get().Width-120) }
	maxHVal := func() float32 { return max(float32(200), ctrl.winSize.Get().Height-140) }
	maxWFn, maxHFn := func() s.Length { return s.Px(maxWVal()) }, func() s.Length { return s.Px(maxHVal()) }
	ui.Box().Key("lightbox-stage-wrap").Style(
		lbFullAbs, s.Align(s.Center), s.Justify(s.Center), s.Overflow(s.Clip),
	).PassThrough(true).Children(func() {
		var dragging bool
		var lastX, lastY float32
		// 不在带 Scale 变换的 stage 上挂 Overflow(Clip)+Radius（避免触发 MyGo c.moved=true 导致
		// 全屏级 8 核 CPU ClipMask）；圆角直接由内部 ui.Image 着色器绘制，外层由 stage-wrap 硬件裁切。
		stage := ui.Box().Key("lightbox-stage").Style(
			s.MaxWidth(maxWFn), s.MaxHeight(maxHFn),
			s.When(func() bool { return ctrl.scaleSig.Get() > 1.01 }, s.Cursor(s.CursorGrab)),
			ui.LivePose(ui.AnimatedPose{X: ctrl.animX, Y: ctrl.animY, Scale: ctrl.animScale}),
		)
		stage.Draw(func(_ *ui.Painter, r ui.Rect) {
			ctrl.st.lastRest = r
			if ctrl.st.track.Phase == anim.ImageFlightOpening {
				ctrl.st.track.SetTarget(r, ctrl.r.Peek().RCard)
			}
		})
		stage.OnClick(func() {})
		stage.OnScroll(func(ev ui.ScrollEvent) bool {
			if ev.DY == 0 {
				return false
			}
			factor := float32(1.08)
			if ev.DY > 0 {
				factor = 1 / factor
			}
			ctrl.setScale(ui.Untrack(ctrl.curLB).Scale * factor)
			return true
		})
		stage.OnPointer(func(ev ui.PointerEvent) {
			lb := ui.Untrack(ctrl.curLB)
			if lb == nil {
				return
			}
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button != 0 {
					return
				}
				if ev.Clicks == 2 {
					dragging = false
					if lb.Scale > 1.05 {
						ctrl.resetTransform()
					} else {
						ctrl.setScale(2.0)
					}
				} else if lb.Scale > 1.01 {
					dragging, lastX, lastY = true, ev.Window.X, ev.Window.Y
				}
			case ui.PointerMove:
				if dragging {
					lb.OffsetX += ev.Window.X - lastX
					lb.OffsetY += ev.Window.Y - lastY
					lastX, lastY = ev.Window.X, ev.Window.Y
					ctrl.syncPose(true)
				}
			case ui.PointerRelease, ui.PointerCancel:
				dragging = false
			}
		})
		stage.Children(func() {
			type lbStageKey struct {
				ovVer, mediaVer uint64
				idx             int
				dpr, maxW, maxH float32
			}
			ui.DynamicOn(func() lbStageKey {
				return lbStageKey{a.Signals.Watch(kit.DomainOverlays), a.Composer.MediaBitmaps.EnsureVersion().Get(), ctrl.idxSig.Get(), ctrl.dprSig.Get(), maxWVal(), maxHVal()}
			}, func(k lbStageKey) {
				var cur state.LightboxImage
				var source ui.ImageSource
				var bmpLoading bool
				ui.Untrack(func() struct{} {
					cur = ctrl.imageAt(k.idx)
					source, bmpLoading = a.resolveLightboxSource(cur)
					return struct{}{}
				})
				ctrl.st.lastImage = cur
				if source != nil {
					ctrl.st.lastSource = source
					pxW, pxH, isVec := lightboxSourceIntrinsicSize(source)
					dispW, dispH, fit := ComputeLightboxDisplaySize(pxW, pxH, isVec, k.dpr, k.maxW, k.maxH)
					if math.Abs(float64(fit-ctrl.fitScaleSig.Peek())) > 0.005 {
						f := fit
						ctrl.c.Post(func() { ctrl.fitScaleSig.Set(f) })
					}
					boxAttr := s.Of(s.MaxWidth(maxWFn), s.MaxHeight(maxHFn))
					if dispW > 0 && dispH > 0 {
						boxAttr = s.Of(s.Width(s.Px(dispW)), s.Height(s.Px(dispH)))
					}
					ui.Box().Style(boxAttr).Children(func() {
						ui.Show(func() bool { return !ctrl.flyingSig.Get() && !ctrl.slidingSig.Get() }, func() {
							ui.Image(func() ui.ImageSource { return source }).Fit(ui.Contain).Style(
								s.Width(s.Fill), s.Height(s.Fill),
								s.Radius(func() float32 { return ctrl.r.Get().RCard }),
							)
						})
					})
					return
				}
				title := cur.Title
				ui.Box().Style(s.Padding(24, 32), theme.StyleOf(ctrl.r, func(cur theme.Palette) s.Attr {
					return s.Of(s.Radius(cur.RCard), s.Background(cur.Float))
				})).Children(func() {
					ui.Text(func() string {
						if bmpLoading {
							return locales.CommonLoading()
						}
						return locales.LightboxLoadFailed(title)
					}).Style(s.FontSize(13), s.TextColor(theme.ColorOf(ctrl.r, func(cur theme.Palette) s.Color { return cur.InkMuted })))
				})
			})
		})
	})

	ui.Show(ctrl.flyingSig.Get, func() {
		ui.Box().Key("lightbox-flight").Style(lbFullAbs).IgnoreInput(true).AccessHidden(true).Draw(func(painter *ui.Painter, _ ui.Rect) {
			curBox, alpha, moving, ok := ctrl.st.track.SampleVisual(painter.Now())
			if moving {
				painter.AnimationFrame()
			} else {
				ctrl.c.Post(ctrl.scheduleFlight)
			}
			if ok && ctrl.st.lastSource != nil {
				anim.PaintFlightImage(painter, ctrl.st.lastSource, curBox, alpha)
			}
		})
	})
	ui.Show(ctrl.slidingSig.Get, func() {
		ui.Box().Key("lightbox-slide").Style(lbFullAbs).IgnoreInput(true).AccessHidden(true).Draw(func(painter *ui.Painter, _ ui.Rect) {
			partDX, enterDX, moving := ctrl.st.slide.SampleOffsets(painter.Now())
			if moving {
				painter.AnimationFrame()
			} else {
				ctrl.c.Post(ctrl.scheduleSlide)
			}
			if ctrl.st.slide.PartingSource != nil {
				r := ctrl.st.slide.PartingStart
				r.X += partDX
				anim.PaintFlightImage(painter, ctrl.st.slide.PartingSource, anim.ImageFlightRect{Rect: r, Radius: ctrl.st.slide.PartingRadius}, 1)
			}
			if ctrl.st.lastSource != nil && ctrl.st.lastRest.W > 0 && ctrl.st.lastRest.H > 0 {
				r := ctrl.st.lastRest
				r.X += enterDX
				anim.PaintFlightImage(painter, ctrl.st.lastSource, anim.ImageFlightRect{Rect: r, Radius: ctrl.r.Peek().RCard}, 1)
			}
		})
	})
}
