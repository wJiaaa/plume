// overlay.go 渲染视频播放器的窗口级居中灯箱与满窗全屏浮层（含半透明暗幕、GPU 圆角舞台与右上角统一毛玻璃胶囊栏）。
package videoplayer

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

var (
	lbVideoScrim       = s.RGBA(0, 0, 0, 0.72)
	lbVideoGlassBg     = s.RGBA(20, 20, 22, 0.72)
	lbVideoGlassBorder = s.RGBA(255, 255, 255, 0.14)
	lbVideoWhite       = s.RGB(255, 255, 255)
)

// FullscreenView 渲染独立的窗口级视频灯箱（供对话缩略图与海报点击拉起）：
// 默认以对齐图片灯箱的半透明暗幕、居中圆角舞台与右上角毛玻璃胶囊栏呈现，支持点击暗幕关闭与一键展开满窗全屏。
func FullscreenView(opts FullscreenOptions) {
	c := ui.Current()
	pal := theme.Reader()
	palReduced := theme.ReducedOf(pal)
	readReduced := func() bool {
		return (opts.Reduced != nil && opts.Reduced()) || palReduced()
	}

	var origin FlightOrigin
	if opts.OriginValid && opts.OriginRect.W > 4 && opts.OriginRect.H > 4 {
		origin = FlightOrigin{Rect: opts.OriginRect, Valid: true}
	}
	// 通过构造参数一次性初始化灯箱状态信号，避免在视图构建体内调用 Signal.Set。
	ctrl := newController(Options{
		Key:            opts.Key,
		Player:         opts.Player,
		Title:          opts.Title,
		Mode:           ModeFull,
		Reduced:        readReduced,
		Text:           opts.Text,
		ErrorDetail:    opts.ErrorDetail,
		Poster:         opts.Poster,
		NaturalWidth:   opts.NaturalWidth,
		NaturalHeight:  opts.NaturalHeight,
		OnRetry:        opts.OnRetry,
		OnOpenExternal: opts.OnOpenExternal,
		OnOpenPreview:  opts.OnOpenPreview,
		InitialSeek:    opts.InitialSeek,
		AutoPlay:       opts.AutoPlay,
	}, controllerFSInit{
		standaloneFS: true,
		lightboxMode: true,
		origin:       origin,
		onCloseFS:    opts.OnClose,
	})
	ctrl.Bind(c)

	startOpenFlight := func() {
		if !ctrl.alive || ctrl.openFlightStarted || !ctrl.fullscreenSig.Peek() {
			return
		}
		ctrl.openFlightStarted = true
		if ctrl.isReduced() {
			ctrl.fsFlightAnim.Jump(1)
			ctrl.fsBackdropAnim.Jump(1)
			return
		}
		ctrl.fsFlightAnim.Animate(1, motion.FlightOpenAnim())
		ctrl.fsBackdropAnim.Animate(1, motion.FlightBackdropAnim(true))
	}
	if !ui.Untrack(readReduced) {
		// 因为系统视频解码器首帧异步就绪，所以无封面时延迟到首帧到达、超时缓冲或报错再启动飞入，避免纯黑盒起飞。
		watchAfterFirst(ctrl.openFlightReady, func(ready bool) {
			if ready {
				startOpenFlight()
			}
		})
		if ui.Untrack(ctrl.openFlightReady) {
			c.Post(startOpenFlight)
		}
	}

	ui.OnCleanup(func() {
		ctrl.Dispose()
		if opts.Player != nil {
			opts.Player.Pause()
		}
	})
	buildFullscreenOverlay(opts.Key, ctrl, pal, readReduced)
}

func buildFullscreenOverlay(key string, ctrl *Controller, pal ui.Reader[theme.Palette], readReduced func() bool) {
	c := ui.Current()
	winSize := c.Size()
	fullAbs := s.Of(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0))

	ui.Show(ctrl.fsMountedSig.Get, func() {
		// 监听飞行与暗幕动画双双归零的同一帧卸载 Overlay，确保与内联视频 0px 无缝交接。
		ui.Watch(func() [2]float32 {
			return [2]float32{ctrl.fsFlightAnim.Get(), ctrl.fsBackdropAnim.Get()}
		}, func(v, _ [2]float32) {
			if !ctrl.fullscreenSig.Peek() && v[0] <= flightEpsilon && v[1] <= flightEpsilon {
				c.Post(ctrl.finishExitFullscreen)
			}
		})

		isLightbox := func() bool {
			return ctrl.lightboxMode && !ctrl.expandedSig.Get()
		}
		targetMemo := ui.NewMemo(func() ui.Rect {
			sz := winSize.Get()
			natW, natH := ctrl.resolvedNaturalSize()
			if isLightbox() {
				return ComputeLightboxRect(sz.Width, sz.Height, natW, natH)
			}
			return ComputeContentRect(ui.Rect{W: sz.Width, H: sz.Height}, natW, natH)
		})
		readPose := func() s.Transform {
			tr, _ := ComputeFlightPose(ctrl.fsOriginSig.Get(), targetMemo.Get(), ctrl.fsFlightAnim.Get())
			return tr
		}
		videoLabel := func() string {
			if ctrl.title != "" {
				return ctrl.title
			}
			return ctrl.text(TextPlayerLabel)
		}

		ui.Overlay(func() {
			var stageEl ui.Element
			refocusStage := func() {
				if ctrl.fullscreenSig.Peek() && stageEl.Valid() {
					stageEl.Focus()
				}
			}
			ui.Box().Key(key+"-root").Style(fullAbs, s.Overflow(s.Clip)).
				IgnoreInput(func() bool { return !ctrl.fullscreenSig.Get() }).Children(func() {
				buildFullscreenBackdropAndMedia(key, ctrl, pal, fullAbs, isLightbox, targetMemo.Get, readPose, videoLabel)
				stageEl = buildFullscreenStageHit(key, ctrl, fullAbs, targetMemo.Get, refocusStage)
				buildFullscreenChrome(key, ctrl, pal, fullAbs, isLightbox, targetMemo.Get, readReduced, refocusStage)
			})
		})
	})
}

func buildFullscreenBackdropAndMedia(
	key string,
	ctrl *Controller,
	pal ui.Reader[theme.Palette],
	fullAbs s.Attr,
	isLightbox func() bool,
	target func() ui.Rect,
	readPose func() s.Transform,
	videoLabel func() string,
) {
	cardRadius := func() float32 {
		if isLightbox() {
			return pal.Get().RCard
		}
		return 0
	}

	ui.Box().Key(key+"-backdrop").Style(
		fullAbs,
		s.Background(func() s.Color {
			if isLightbox() {
				return lbVideoScrim
			}
			return s.RGB(0, 0, 0)
		}),
		ui.LiveOpacity(ctrl.fsBackdropAnim),
	).IgnoreInput(true).AccessHidden(true)

	// 独立悬浮景深阴影层：灯箱态随暗幕常驻柔和托起视频卡片，满窗全屏态仅飞行途中钟形淡现。
	ui.Box().Key(key+"-shadow-wrap").Style(fullAbs, s.Align(s.Center), s.Justify(s.Center)).
		IgnoreInput(true).AccessHidden(true).Children(func() {
		ui.Box().Key(key+"-shadow").Style(
			s.Width(func() s.Length { return s.Px(target().W) }),
			s.Height(func() s.Length { return s.Px(target().H) }),
			s.Radius(cardRadius),
			s.Background(s.RGB(0, 0, 0)),
			s.Shadow(s.BoxShadow{Y: 16, Blur: 48, Color: s.RGBA(0, 0, 0, 0.56)}),
			ui.LivePose(readPose),
			ui.LiveOpacity(func() float32 {
				if !ctrl.visualReady() {
					return 0
				}
				if isLightbox() {
					return ctrl.fsBackdropAnim.Get()
				}
				return FlightShadowAlpha(ctrl.fsOriginSig.Get().Valid, ctrl.fsFlightAnim.Get())
			}),
		)
	})

	// 因为 LivePose(Scale) 节点叠挂 Overflow(Clip)+Radius 会触发 CPU ClipMask，
	// 所以此处仅对背景盒与 GPU 原生圆角着色器 ui.Video/ui.Image 设置 Radius，严禁挂 Overflow(Clip)。
	// 同时保持 ui.Video 始终挂载以触发 MyGo attach 并唤醒解码器；首帧到达前由封面图占位，无封面时整体透明不露出黑底。
	ui.Box().Key(key+"-media-wrap").Style(fullAbs, s.Align(s.Center), s.Justify(s.Center)).
		IgnoreInput(true).AccessHidden(true).Children(func() {
		ui.Box().Key(key+"-media").Style(
			s.Width(func() s.Length { return s.Px(target().W) }),
			s.Height(func() s.Length { return s.Px(target().H) }),
			s.Radius(cardRadius),
			s.Background(func() s.Color {
				if !ctrl.videoReadyMemo.Get() {
					return s.RGBA(0, 0, 0, 0)
				}
				return s.RGB(0, 0, 0)
			}),
			ui.LivePose(readPose),
			ui.LiveOpacity(func() float32 {
				if !ctrl.visualReady() {
					return 0
				}
				_, op := ComputeFlightPose(ctrl.fsOriginSig.Get(), target(), ctrl.fsFlightAnim.Get())
				return op
			}),
		).Children(func() {
			if ctrl.vp != nil {
				ui.Video(ctrl.vp).Fit(ui.Contain).Label(videoLabel).Style(
					s.Width(s.Fill), s.Height(s.Fill), s.Radius(cardRadius),
				)
			}
			if ctrl.poster != nil {
				ui.Show(func() bool { return !ctrl.videoReadyMemo.Get() }, func() {
					ui.Image(ctrl.poster).Fit(ui.Cover).Style(
						fullAbs, s.Width(s.Fill), s.Height(s.Fill), s.Radius(cardRadius),
					).IgnoreInput(true).AccessHidden(true)
				})
			}
		})
	})
}

func buildFullscreenStageHit(
	key string,
	ctrl *Controller,
	fullAbs s.Attr,
	target func() ui.Rect,
	refocusStage func(),
) ui.Element {
	var stageEl ui.Element
	stageEl = ui.Box().Key(key).Ref(&stageEl).Style(fullAbs).
		TabStop(true).
		Modal().
		Hidden(func() bool { return !ctrl.fullscreenSig.Get() }).
		Role(ui.RoleDialog).
		Label(ctrl.textReader(TextPlayerLabel)).
		OverlayShortcut(0, ui.KeyEscape, ctrl.handleOverlayEscape).
		AutoFocus().
		OnPointerMove(func(_, _ float32) { ctrl.wake() }).
		OnKey(func(k ui.KeyEvent) bool { return ctrl.HandleKey(k, true) })

	stageEl.Children(func() {
		// 底层全窗点击热区：灯箱态点击暗幕空白直接关闭，满窗全屏态点击切换播放。
		ui.Box().Key(key + "-backdrop-hit").Style(fullAbs).OnClick(func() {
			if !ctrl.fullscreenSig.Peek() {
				return
			}
			if ctrl.lightboxMode && !ctrl.expandedSig.Peek() {
				ctrl.ExitFullscreen()
				return
			}
			if ui.Untrack(ctrl.hasErrMemo.Get) {
				return
			}
			ctrl.TogglePlay()
			refocusStage()
		})
		// 居中视频本体点击热区（与 backdrop-hit 同级，无事件冒泡）：单击画面切换播放/暂停而不误关灯箱。
		ui.Box().Key(key+"-stage-hit-wrap").Style(
			fullAbs, s.Align(s.Center), s.Justify(s.Center),
		).PassThrough(true).Children(func() {
			ui.Box().Key(key+"-stage-hit").Style(
				s.Width(func() s.Length { return s.Px(target().W) }),
				s.Height(func() s.Length { return s.Px(target().H) }),
				s.Cursor(func() s.CursorShape {
					if ctrl.idleSig.Get() && !ctrl.hasErrMemo.Get() {
						return s.CursorNone
					}
					return s.CursorDefault
				}),
			).IgnoreInput(func() bool { return ctrl.vp == nil || ctrl.hasErrMemo.Get() }).OnClick(func() {
				if !ctrl.fullscreenSig.Peek() || ui.Untrack(ctrl.hasErrMemo.Get) {
					return
				}
				ctrl.TogglePlay()
				refocusStage()
			})
		})
	})
	return stageEl
}

func buildFullscreenChrome(
	key string,
	ctrl *Controller,
	pal ui.Reader[theme.Palette],
	fullAbs s.Attr,
	isLightbox func() bool,
	target func() ui.Rect,
	readReduced func() bool,
	refocusStage func(),
) {
	stageNarrow := func() bool {
		if !isLightbox() {
			return false
		}
		w := target().W
		return w > 0 && w < narrowWidth
	}
	stageVeryNarrow := func() bool {
		if !isLightbox() {
			return false
		}
		w := target().W
		return w > 0 && w < veryNarrowWidth
	}

	ui.Show(func() bool { return ctrl.vp != nil && !ctrl.hasErrMemo.Get() }, func() {
		ui.Box().Key(key+"-chrome").Style(
			fullAbs,
			ui.LiveOpacity(func() float32 {
				a, _ := FlightChromeAlpha(ctrl.fsFlightAnim.Get(), ctrl.fullscreenSig.Get())
				return a
			}),
			ui.LivePose(func() s.Transform {
				_, y := FlightChromeAlpha(ctrl.fsFlightAnim.Get(), ctrl.fullscreenSig.Get())
				return s.Transform{Y: y}
			}),
		).PassThrough(true).
			IgnoreInput(func() bool { return !ctrl.fullscreenSig.Get() }).
			OnPointerMove(func(_, _ float32) { ctrl.wake() }).
			OnKey(func(k ui.KeyEvent) bool {
				if !ctrl.fullscreenSig.Peek() {
					return false
				}
				return ctrl.HandleKey(k, true)
			}).Children(func() {
			if ctrl.lightboxMode || ctrl.standaloneFS || ctrl.onOpenPreview != nil {
				buildLightboxTopPill(key+"-top", ctrl, pal, isLightbox, readReduced)
			}
			// 舞台内控件层：灯箱态对齐居中视频卡边界，满窗全屏态铺满窗口。
			ui.Box().Key(key+"-stage-chrome-wrap").Style(
				fullAbs, s.Align(s.Center), s.Justify(s.Center),
			).PassThrough(true).Children(func() {
				ui.Box().Key(key+"-stage-chrome").Style(
					s.Width(func() s.Length {
						if isLightbox() {
							return s.Px(target().W)
						}
						return s.Fill
					}),
					s.Height(func() s.Length {
						if isLightbox() {
							return s.Px(target().H)
						}
						return s.Fill
					}),
				).PassThrough(true).Children(func() {
					buildSpinner(key+"-spin", ctrl, readReduced)
					buildBigPlay(key+"-bigplay", ctrl, readReduced, func() {
						ctrl.TogglePlay()
						refocusStage()
					})
					buildHud(key+"-hud", ctrl, readReduced)
					buildControlBar(key+"-ctrl", ctrl, pal, readReduced, stageNarrow, stageVeryNarrow, true)
				})
			})
		})
	})

	ui.Show(func() bool { return ctrl.vp == nil || ctrl.hasErrMemo.Get() }, func() {
		ui.Box().Key(key+"-err-wrap").Style(
			fullAbs,
			ui.LiveOpacity(ctrl.fsBackdropAnim),
		).PassThrough(true).IgnoreInput(func() bool { return !ctrl.fullscreenSig.Get() }).Children(func() {
			buildLightboxTopPill(key+"-err-top", ctrl, pal, isLightbox, readReduced)
			ui.Box().Key(key+"-err-stage-wrap").Style(
				fullAbs, s.Align(s.Center), s.Justify(s.Center),
			).PassThrough(true).Children(func() {
				ui.Box().Key(key+"-err-card").Style(
					s.Width(func() s.Length {
						if isLightbox() {
							return s.Px(420)
						}
						return s.Fill
					}),
					s.Height(func() s.Length {
						if isLightbox() {
							return s.Px(280)
						}
						return s.Fill
					}),
					s.Radius(func() float32 {
						if isLightbox() {
							return pal.Get().RCard
						}
						return 0
					}),
					s.Overflow(s.Clip),
					s.Cursor(s.CursorDefault),
				).OnPointer(func(ui.PointerEvent) { ctrl.wake() }).Children(func() {
					buildErrorPane(key+"-err", ctrl.textFn, ctrl.errTextMemo.Get, ctrl.onRetry, ctrl.onOpenExt)
				})
			})
		})
	})
}

// buildLightboxTopPill 在窗口右上角（Top 16, Right 20）渲染与图片灯箱同款的统一深色毛玻璃胶囊工具条。
func buildLightboxTopPill(
	key string,
	ctrl *Controller,
	pal ui.Reader[theme.Palette],
	isLightbox func() bool,
	readReduced func() bool,
) {
	pillHidden := func() bool {
		return !isLightbox() && ctrl.idleSig.Get()
	}
	alpha := theme.AnimateToOrJump(func() float32 {
		if pillHidden() {
			return 0
		}
		return 1
	}, ui.Animation{Duration: ctrlFadeDur, Ease: motion.EaseOut}, readReduced)

	hoverAttr := theme.HoverOf(pal)
	pillBtn := func(btnKey string, ic *ui.SVG, label func() string, onClick func()) {
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:              btnKey,
			Label:            label,
			Tooltip:          label,
			TooltipPlacement: theme.TooltipBottom,
			Tone:             primitive.ToneBare,
			Width:            30,
			Height:           30,
			CustomRadius:     15,
			Justify:          s.Center,
			Align:            s.Center,
			ExtraStyle: []s.Attr{
				s.Hover(s.Background(s.RGBA(255, 255, 255, 0.16))),
				hoverAttr,
			},
			OnClick: onClick,
			Children: func(primitive.InteractiveState) {
				action.AnimatedIconGroup(btnKey+"-ic", ic, 15, lbVideoWhite)
			},
		})
	}

	ui.Row().Key(key).Style(
		s.Position(s.Absolute), s.Top(16), s.Right(20), s.Align(s.Center),
		ui.LiveOpacity(alpha),
	).PassThrough(true).IgnoreInput(pillHidden).Children(func() {
		// 显式置位 CursorDefault 阻断胶囊内边距与按钮缝隙的点击穿透至暗幕误关灯箱。
		ui.Row().Key(key+"-pill").Style(
			s.Padding(4), s.Gap(2), s.Radius(19),
			s.Background(lbVideoGlassBg), s.BorderWidth(1), s.BorderColor(lbVideoGlassBorder),
			s.Align(s.Center), s.Cursor(s.CursorDefault),
		).OnHover(func(in bool) {
			ctrl.hoverCtrlSig.Set(in)
			if in {
				ctrl.wake()
			}
		}).OnPointer(func(ui.PointerEvent) { ctrl.wake() }).Children(func() {
			if ctrl.onOpenPreview != nil {
				pillBtn(key+"-preview", icons.Columns, ctrl.textReader(TextOpenInPreview), ctrl.openPreviewWithCurrentPos)
			}
			if ctrl.onOpenExt != nil {
				pillBtn(key+"-external", icons.ExternalLink, ctrl.textReader(TextOpenDefault), ctrl.onOpenExt)
			}
			pillBtn(key+"-close", icons.Close, ctrl.textReader(TextClose), ctrl.ExitFullscreen)
		})
	})
}
