// stage.go 渲染 Satin 视频播放器主入口、内联舞台、缓冲旋转圈、大播放键、角落快捷图标、HUD 与错误回退页。
package videoplayer

import (
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

func (ctrl *Controller) clearHoverStates() {
	ctrl.hoverCtrlSig.Set(false)
	ctrl.hoverVolSig.Set(false)
	ctrl.scrubHoverSig.Set(false)
}

func (ctrl *Controller) wake() {
	if ctrl.idleSig.Peek() {
		ctrl.idleSig.Set(false)
	}
	ctrl.scheduleIdle()
}

func (ctrl *Controller) scheduleIdle() {
	stopTimer(&ctrl.cancelIdle)
	if !ctrl.alive || ctrl.ctx == nil || !ctrl.playingSig.Peek() || ui.Untrack(ctrl.hasErrMemo.Get) {
		return
	}
	ctrl.cancelIdle = ctrl.ctx.After(idleDelay, func() {
		ctrl.cancelIdle = nil
		if !ctrl.alive || !ctrl.playingSig.Peek() {
			return
		}
		if ctrl.hoverCtrlSig.Peek() || ctrl.scrubbingSig.Peek() || ctrl.volDraggingSig.Peek() || ctrl.focusVolSig.Peek() {
			ctrl.scheduleIdle()
			return
		}
		ctrl.idleSig.Set(true)
	})
}

func (ctrl *Controller) showHud(text string) {
	if text == "" {
		return
	}
	ctrl.hudTextSig.Set(text)
	ctrl.hudVisibleSig.Set(true)
	stopTimer(&ctrl.cancelHud)
	if !ctrl.alive || ctrl.ctx == nil {
		return
	}
	ctrl.cancelHud = ctrl.ctx.After(hudDelay, func() {
		ctrl.cancelHud = nil
		if ctrl.alive {
			ctrl.hudVisibleSig.Set(false)
		}
	})
}

func (ctrl *Controller) startBufferTimer() {
	stopTimer(&ctrl.cancelBuf)
	if !ctrl.alive || ctrl.ctx == nil {
		return
	}
	ctrl.cancelBuf = ctrl.ctx.After(bufferDelay, func() {
		ctrl.cancelBuf = nil
		if ctrl.alive && ui.Untrack(ctrl.loadingMemo.Get) {
			ctrl.bufferingShownSig.Set(true)
		}
	})
}

func (ctrl *Controller) syncBuffering(loading bool) {
	if !loading {
		stopTimer(&ctrl.cancelBuf)
		if ctrl.bufferingShownSig.Peek() {
			ctrl.bufferingShownSig.Set(false)
		}
		if ctrl.playingSig.Peek() {
			ctrl.ensureClock()
		}
		return
	}
	if !ctrl.bufferingShownSig.Peek() {
		ctrl.startBufferTimer()
	}
}

// HandleKey 处理无修饰键的视频播放器快捷键（Space/K、方向键、M、F、Esc）。
func (ctrl *Controller) HandleKey(k ui.KeyEvent, allowEscape bool) bool {
	if k.Mods != 0 {
		return false
	}
	switch k.Key {
	case ui.KeySpace, ui.KeyK:
		ctrl.TogglePlay()
		return true
	case ui.KeyLeft:
		ctrl.seekBy(-seekStep)
		return true
	case ui.KeyRight:
		ctrl.seekBy(seekStep)
		return true
	case ui.KeyUp:
		ctrl.stepVolume(volumeStep)
		return true
	case ui.KeyDown:
		ctrl.stepVolume(-volumeStep)
		return true
	case ui.KeyM:
		ctrl.ToggleMute(true)
		return true
	case ui.KeyF:
		if ctrl.fullscreenSig.Peek() && ctrl.lightboxMode {
			ctrl.ToggleExpanded()
			return true
		}
		ctrl.ToggleFullscreen()
		return true
	case ui.KeyEscape:
		if allowEscape && ctrl.fullscreenSig.Peek() {
			ctrl.handleOverlayEscape()
			return true
		}
	}
	return false
}

// View 渲染 Satin 视频播放器（包含内联舞台与自带的 FLIP 全屏层）。
func View(opts Options) {
	c := ui.Current()
	pal := theme.Reader()
	palReduced := theme.ReducedOf(pal)
	readReduced := func() bool {
		return (opts.Reduced != nil && opts.Reduced()) || palReduced()
	}
	if opts.Player == nil {
		buildErrorPane(opts.Key+"-err", opts.Text, opts.ErrorDetail, opts.OnRetry, opts.OnOpenExternal)
		return
	}

	ctrl := NewController(opts)
	ctrl.readReduced = readReduced
	ctrl.Bind(c)
	// 视图卸载时清理定时器并暂停播放，杜绝切标签、切会话或滚出视口后的后台幽灵声音。
	ui.OnCleanup(func() {
		ctrl.Dispose()
		opts.Player.Pause()
	})

	buildInlineStage(opts.Key+"-inline", ctrl, pal, readReduced, opts.AutoFocusInline)
	buildFullscreenOverlay(opts.Key+"-fs", ctrl, pal, readReduced)
}

func buildInlineStage(key string, ctrl *Controller, pal ui.Reader[theme.Palette], readReduced func() bool, autoFocus bool) {
	var stageEl ui.Element
	stageEl = ui.Box().Key(key).Ref(&stageEl).Style(
		s.Background(s.RGB(0, 0, 0)),
		s.Overflow(s.Clip),
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Height(s.Fill),
		s.Cursor(func() s.CursorShape {
			if ctrl.idleSig.Get() && !ctrl.hasErrMemo.Get() && !ctrl.fsMountedSig.Get() {
				return s.CursorNone
			}
			return s.CursorDefault
		}),
	).TabStop(true).
		Role(ui.RoleRegion).
		Label(ctrl.textReader(TextPlayerLabel)).
		OnPointerMove(func(_, _ float32) { ctrl.wake() }).
		OnKey(func(k ui.KeyEvent) bool { return ctrl.HandleKey(k, false) })
	if autoFocus {
		stageEl.AutoFocus()
	}
	ctrl.inlineRoot = stageEl

	stageSize := stageEl.Size()
	narrowMemo := ui.NewMemo(func() bool {
		w := stageSize.Get().Width
		return w > 0 && w < narrowWidth
	})
	veryNarrowMemo := ui.NewMemo(func() bool {
		w := stageSize.Get().Width
		return w > 0 && w < veryNarrowWidth
	})
	videoLabel := func() string {
		if ctrl.title != "" {
			return ctrl.title
		}
		return ctrl.text(TextPlayerLabel)
	}

	const inlineChromeOutDur = 48 * time.Millisecond
	inlineChromeAnim := ui.NewAnimated(float32(1), ui.Animation{Duration: motion.DurationSmallOut, Ease: motion.EaseOutStrong})
	watchAfterFirst(func() [2]bool {
		return [2]bool{ctrl.fullscreenSig.Get(), ctrl.fsMountedSig.Get()}
	}, func(st [2]bool) {
		fs, mounted := st[0], st[1]
		reduced := ui.Untrack(readReduced)
		if fs {
			theme.JumpOrAnimate(inlineChromeAnim, 0, ui.Animation{Duration: inlineChromeOutDur, Ease: motion.EaseOut}, reduced)
			return
		}
		if !mounted {
			if reduced {
				inlineChromeAnim.Jump(1)
				return
			}
			if inlineChromeAnim.Peek() > 0.99 {
				inlineChromeAnim.Jump(0)
			}
			inlineChromeAnim.Animate(1, ui.Animation{Duration: motion.DurationSmallOut, Ease: motion.EaseOutStrong})
		}
	})
	inlineChromeShown := ui.NewMemo(func() bool {
		return !ctrl.hasErrMemo.Get() && (!ctrl.fsMountedSig.Get() || inlineChromeAnim.Get() > hideAlphaEps)
	})

	stageEl.Children(func() {
		// 独立底层点击热区承载单击播放/暂停；全屏飞行期间内联视频同帧隐身防双影。
		ui.Box().Key(key+"-hit").Style(
			s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
			s.Align(s.Center), s.Justify(s.Center),
			ui.LiveOpacity(func() float32 {
				if ctrl.fsMountedSig.Get() {
					return 0
				}
				return 1
			}),
		).OnClick(func() {
			if ctrl.fsMountedSig.Peek() {
				return
			}
			ctrl.TogglePlay()
			if stageEl.Valid() {
				stageEl.Focus()
			}
		}).Children(func() {
			ui.Video(ctrl.vp).Fit(ui.Contain).Label(videoLabel).Style(s.Width(s.Fill), s.Height(s.Fill))
			// 因为切换至内联播放时系统解码器首帧异步就绪，所以先叠盖既有封面图防止海报切播放瞬间闪黑。
			if ctrl.poster != nil {
				ui.Show(func() bool { return !ctrl.videoReadyMemo.Get() }, func() {
					ui.Image(ctrl.poster).Fit(ui.Cover).Style(
						s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
						s.Width(s.Fill), s.Height(s.Fill),
					).IgnoreInput(true).AccessHidden(true)
				})
			}
		})

		ui.Show(inlineChromeShown, func() {
			ui.Box().Key(key+"-chrome").Style(
				s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
				ui.LiveOpacity(inlineChromeAnim),
				ui.LivePose(func() s.Transform {
					return s.Transform{Y: 6 * (1 - inlineChromeAnim.Get())}
				}),
			).PassThrough(true).IgnoreInput(ctrl.fsMountedSig.Get).Children(func() {
				if ctrl.mode == ModeInline && ctrl.onOpenPreview != nil {
					buildCornerActionBar(key+"-corner", ctrl, readReduced)
				}
				buildSpinner(key+"-spin", ctrl, readReduced)
				buildBigPlay(key+"-bigplay", ctrl, readReduced, func() {
					ctrl.TogglePlay()
					if stageEl.Valid() {
						stageEl.Focus()
					}
				})
				buildHud(key+"-hud", ctrl, readReduced)
				buildControlBar(key+"-ctrl", ctrl, pal, readReduced, narrowMemo.Get, veryNarrowMemo.Get, false)
			})
		})

		ui.Show(func() bool { return !ctrl.fsMountedSig.Get() && ctrl.hasErrMemo.Get() }, func() {
			ui.Box().Key(key+"-err-wrap").Style(
				s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
			).Children(func() {
				buildErrorPane(key+"-err", ctrl.textFn, ctrl.errTextMemo.Get, ctrl.onRetry, ctrl.onOpenExt)
			})
		})
	})
}

// buildCornerActionBar 在内联裸画布右上角呈现极简毛玻璃图标动作（转右侧预览）。
func buildCornerActionBar(key string, ctrl *Controller, readReduced func() bool) {
	alpha := theme.AnimateToOrJump(func() float32 {
		if ctrl.idleSig.Get() {
			return 0
		}
		return 1
	}, ui.Animation{Duration: ctrlFadeDur, Ease: motion.EaseOut}, readReduced)

	ui.Row().Key(key).Style(
		s.Position(s.Absolute), s.Top(8), s.Right(8), s.Gap(6), s.Align(s.Center),
		ui.LiveOpacity(alpha),
	).IgnoreInput(ctrl.idleSig.Get).OnHover(func(in bool) {
		ctrl.hoverCtrlSig.Set(in)
		if in {
			ctrl.wake()
		}
	}).Children(func() {
		if ctrl.onOpenPreview != nil {
			buildCornerGlassIcon(key+"-preview", icons.Columns, ctrl.textReader(TextOpenInPreview), ctrl.openPreviewWithCurrentPos)
		}
	})
}

func buildCornerGlassIcon(key string, icon *ui.SVG, label func() string, onClick func()) {
	var btnEl ui.Element
	btnEl = primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key:          key,
		Ref:          &btnEl,
		Label:        label,
		Tooltip:      label,
		Tone:         primitive.ToneBare,
		Width:        28,
		Height:       28,
		CustomRadius: 8,
		Align:        s.Center,
		Justify:      s.Center,
		PressScale:   0.90,
		ExtraStyle: []s.Attr{
			s.Hover(s.Background(s.RGBA(255, 255, 255, 0.16))),
			s.Pressed(s.Background(s.RGBA(255, 255, 255, 0.24))),
		},
		OnClick: onClick,
		Children: func(primitive.InteractiveState) {
			ui.Icon(icon).Style(s.Width(14), s.Height(14), s.NoShrink(true), s.TextColor(s.RGBA(255, 255, 255, 0.94)))
		},
	})
	btnEl.Draw(func(painter *ui.Painter, r ui.Rect) {
		theme.DrawGlassSurface(painter, r, glassSpec(8))
	})
}

func buildSpinner(key string, ctrl *Controller, readReduced func() bool) {
	ui.Show(ctrl.bufferingShownSig.Get, func() {
		ui.Box().Key(key+"-layer").Style(
			s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
			s.Align(s.Center), s.Justify(s.Center),
		).IgnoreInput(true).Children(func() {
			var ring ui.Element
			ring = ui.Box().Key(key).Ref(&ring).Style(s.Width(28), s.Height(28), s.NoShrink(true)).IgnoreInput(true)
			watchAfterFirst(readReduced, func(bool) {
				if ring.Valid() {
					ring.Repaint()
				}
			})
			ring.Draw(func(painter *ui.Painter, r ui.Rect) {
				cx, cy := r.X+r.W/2, r.Y+r.H/2
				rad := max(float32(1), min(r.W, r.H)/2-1)
				ringRect := ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}
				painter.Border(ringRect, s.RGBA(255, 255, 255, 0.25), 2, rad)
				progress := float32(0)
				if !ui.Untrack(readReduced) {
					painter.AnimationFrameRate(60)
					ms := math.Mod(float64(painter.Now().UnixMilli()), spinnerPeriodMS)
					if ms < 0 {
						ms += spinnerPeriodMS
					}
					progress = float32(ms / spinnerPeriodMS)
				}
				circum := float32(2 * math.Pi * float64(rad))
				arcLen := circum * 0.28
				arc := (&ui.Path{}).Circle(cx, cy, rad).Cap(ui.RoundCap).Dash(-progress*circum, arcLen, circum-arcLen)
				painter.StrokePath(arc, 2, s.RGB(255, 255, 255))
			})
		})
	})
}

func buildBigPlay(key string, ctrl *Controller, readReduced func() bool, onClick func()) {
	visibleMemo := ui.NewMemo(func() bool {
		return !ctrl.isPlayingMemo.Get() && !ctrl.loadingMemo.Get() && !ctrl.hasErrMemo.Get() && !ctrl.hudVisibleSig.Get()
	})
	hoveredSig := ui.NewSignal(false)
	fadeAnim := ui.Animation{Duration: bigPlayFadeDur, Ease: motion.EaseOutStrong}
	alphaAnim := theme.AnimateToOrJump(func() float32 {
		if visibleMemo.Get() {
			return 1
		}
		return 0
	}, fadeAnim, readReduced)
	scaleAnim := theme.AnimateToOrJump(func() float32 {
		if !visibleMemo.Get() {
			if ctrl.isPlayingMemo.Get() {
				return 1.12
			}
			return 0.90
		}
		if hoveredSig.Get() {
			return 1.06
		}
		return 1
	}, fadeAnim, readReduced)

	dim := float32(bigPlaySize)
	icoSize := float32(26)
	if ctrl.mode == ModeInline && !ctrl.fullscreenSig.Peek() {
		dim = bigPlayInline
		icoSize = 20
	}

	var btnEl ui.Element
	ui.Box().Key(key+"-layer").Style(
		s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
		s.Align(s.Center), s.Justify(s.Center),
	).PassThrough(true).Children(func() {
		ui.Box().Key(key+"-pose").Style(
			s.Width(dim), s.Height(dim),
			ui.LiveOpacity(alphaAnim),
			ui.LivePose(func() s.Transform {
				return s.Transform{Scale: max(float32(minScale), scaleAnim.Get())}
			}),
		).IgnoreInput(func() bool { return !visibleMemo.Get() }).Children(func() {
			btnEl = primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:          key,
				Ref:          &btnEl,
				Label:        ctrl.textReader(TextPlay),
				Tone:         primitive.ToneBare,
				Width:        dim,
				Height:       dim,
				CustomRadius: dim / 2,
				Align:        s.Center,
				Justify:      s.Center,
				PressScale:   0.92,
				OnHover:      func(in bool) { hoveredSig.Set(in) },
				OnClick:      onClick,
				ExtraStyle: []s.Attr{
					s.Shadow(s.BoxShadow{Y: 6, Blur: 24, Color: s.RGBA(0, 0, 0, 0.30)}),
				},
				Children: func(primitive.InteractiveState) {
					// 播放三角形重心偏左，右移 2px 视觉居中。
					ui.Icon(icons.Play).Style(
						s.Width(icoSize), s.Height(icoSize), s.X(2), s.NoShrink(true),
						s.TextColor(s.RGBA(255, 255, 255, 0.94)),
					)
				},
			}).IgnoreInput(func() bool { return !visibleMemo.Get() })
		})
	})

	wasShown := alphaAnim.Peek() > hideAlphaEps
	watchAfterFirst(alphaAnim.Get, func(a float32) {
		shown := a > hideAlphaEps
		if shown != wasShown {
			wasShown = shown
			if btnEl.Valid() {
				btnEl.Repaint()
			}
		}
	})
	btnEl.Draw(func(painter *ui.Painter, r ui.Rect) {
		if alphaAnim.Peek() <= hideAlphaEps {
			return
		}
		theme.DrawGlassSurface(painter, r, glassSpec(dim/2))
	})
}

func buildHud(key string, ctrl *Controller, readReduced func() bool) {
	alphaAnim := ui.NewAnimated(float32(0), ui.Animation{Duration: hudInDur, Ease: motion.EaseOut})
	watchAfterFirst(ctrl.hudVisibleSig.Get, func(vis bool) {
		dur := hudOutDur
		target := float32(0)
		if vis {
			dur = hudInDur
			target = 1
		}
		theme.JumpOrAnimate(alphaAnim, target, ui.Animation{Duration: dur, Ease: motion.EaseOut}, ui.Untrack(readReduced))
	})

	ui.Box().Key(key+"-layer").Style(
		s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0),
		s.Align(s.Center), s.Justify(s.Center),
	).IgnoreInput(true).Children(func() {
		ui.Box().Key(key).Style(
			s.Padding(8, 14), s.Radius(10),
			s.Background(s.RGBA(0, 0, 0, 0.58)),
			ui.LiveOpacity(alphaAnim),
			ui.LivePose(func() s.Transform {
				return s.Transform{Scale: max(float32(minScale), 0.96+0.04*alphaAnim.Get())}
			}),
		).IgnoreInput(true).Children(func() {
			ui.Text(ctrl.hudTextSig.Get).Style(
				s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium),
				s.FontFeatures("tnum"), s.SingleLine(true),
				s.TextColor(s.RGB(255, 255, 255)),
			)
		})
	})
}

func buildErrorPane(key string, textFn TextFunc, errDetail func() string, onRetry, onOpenExt func()) {
	readText := func(k TextKey) func() string {
		return func() string {
			if textFn != nil {
				if v := textFn(k); v != "" {
					return v
				}
			}
			return defaultText(k)
		}
	}
	ui.Column().Key(key).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Height(s.Fill),
		s.Background(s.RGB(0, 0, 0)),
		s.Align(s.Center), s.Justify(s.Center),
		s.Padding(theme.Space24), s.Gap(theme.Space10),
	).Children(func() {
		ui.Box().Style(
			s.Width(48), s.Height(48), s.Radius(14),
			s.Background(s.RGBA(255, 255, 255, 0.08)),
			s.Align(s.Center), s.Justify(s.Center),
		).Children(func() {
			ui.Icon(icons.Film).Style(s.Width(22), s.Height(22), s.TextColor(s.RGBA(255, 255, 255, 0.78)))
		})
		ui.Text(readText(TextLoadFailed)).Style(
			s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightSemibold),
			s.TextAlign(s.Center), s.TextColor(s.RGB(255, 255, 255)),
		)
		ui.Show(func() bool { return errDetail != nil && strings.TrimSpace(errDetail()) != "" }, func() {
			ui.Text(func() string { return strings.TrimSpace(errDetail()) }).Style(
				s.FontSize(theme.FontCaption), s.MaxWidth(360), s.MaxLines(3),
				s.TextAlign(s.Center), s.TextColor(s.RGBA(255, 255, 255, 0.64)),
			)
		})
		ui.Text(readText(TextUnsupported)).Style(
			s.FontSize(theme.FontCaption), s.MaxWidth(360),
			s.TextAlign(s.Center), s.TextColor(s.RGBA(255, 255, 255, 0.50)),
		)
		ui.Row().Style(s.Gap(theme.Space8), s.Margin(theme.Space4, 0, 0, 0)).Children(func() {
			if onRetry != nil {
				action.Button(action.ButtonSpec{
					Key:     key + "-retry",
					Icon:    icons.RotateCw,
					Label:   readText(TextRetry),
					Tone:    action.ToneSecondary,
					Size:    action.SizeMD,
					OnClick: onRetry,
				})
			}
			if onOpenExt != nil {
				action.Button(action.ButtonSpec{
					Key:     key + "-open",
					Label:   readText(TextOpenDefault),
					Tone:    action.ToneCard,
					Size:    action.SizeMD,
					OnClick: onOpenExt,
				})
			}
		})
	})
}

func buildSwapIcon(key string, iconA, iconB *ui.SVG, showB func() bool, narrow func() bool, compact bool, readReduced func() bool) {
	prog := theme.AnimateToOrJump(func() float32 {
		if showB() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: swapDur, Ease: motion.EaseOutStrong}, readReduced)

	ui.Box().Key(key).Style(
		s.Width(func() s.Length { return s.Px(glassIconDim(narrow(), compact)) }),
		s.Height(func() s.Length { return s.Px(glassIconDim(narrow(), compact)) }),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
	).Children(func() {
		ui.Icon(iconA).Style(
			s.Position(s.Absolute),
			s.Width(s.Fill), s.Height(s.Fill),
			s.TextColor(s.RGBA(255, 255, 255, 0.94)),
			ui.LiveOpacity(func() float32 { return 1 - prog.Get() }),
			ui.LivePose(func() s.Transform {
				t := 1 - prog.Get()
				return s.Transform{
					Scale:  max(float32(minScale), 0.6+0.4*t),
					Rotate: 12 * (1 - t),
				}
			}),
		)
		ui.Icon(iconB).Style(
			s.Position(s.Absolute),
			s.Width(s.Fill), s.Height(s.Fill),
			s.TextColor(s.RGBA(255, 255, 255, 0.94)),
			ui.LiveOpacity(prog),
			ui.LivePose(func() s.Transform {
				t := prog.Get()
				return s.Transform{
					Scale:  max(float32(minScale), 0.6+0.4*t),
					Rotate: -12 * (1 - t),
				}
			}),
		)
	})
}

func glassSpec(radius float32) theme.GlassSurfaceSpec {
	return theme.GlassSurfaceSpec{
		Blur:       20,
		Saturation: 1.6,
		Brightness: 0.8,
		Tint:       s.RGBA(20, 20, 24, 0.38),
		Fallback:   s.RGBA(20, 20, 24, 0.78),
		Radius:     radius,
		Opacity:    1,
	}
}
