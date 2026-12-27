// fox_intro_overlay.go 负责透明无边框 3D 开场窗口的逐帧渲染、首页离屏抓取及与真实主窗口的无闪烁交接。
package onboarding

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"log"
	"math"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/platform"
	"plume/internal/ui/atoms/mascot/pixelfox"
	"plume/internal/ui/engines/backdrop/foxintro"
)

func (c *FoxIntroController) createOverlayWindow(planned FoxIntroLayout) (overlay *mygo.Window, retErr error) {
	defer func() {
		if rec := recover(); rec != nil {
			retErr = fmt.Errorf("overlay window panic: %v", rec)
		}
	}()

	opts := c.opts
	blankColor := opts.BlankColor
	if blankColor == ([3]float32{}) {
		blankColor = foxintro.DefaultLightBlankColor()
		if opts.IsDark {
			blankColor = foxintro.DefaultDarkBlankColor()
		}
	}
	scaleFactor := planned.Display.Scale
	if scaleFactor <= 0 {
		scaleFactor = 2.0
	}

	var (
		player           *foxintro.Player
		warmedUp         bool
		seatApplied      bool
		appliedSeat      FoxIntroSeatSnapshot
		adaptedTargetLoc image.Rectangle
		settleFox        overlaySettleFox
		frameLogStart    time.Time
		lastFrameAt      time.Time
		pacer            foxIntroPacer
		lastMousePoll    time.Time
		handoffAt        time.Time
		handoffSimSec    float64
		frameCount       int
		accelWaitStart   time.Time
		accelWaitCnt     int
		accelWakeTimer   *time.Timer
	)

	winOpts := mygo.WindowOptions{
		Title:             "Plume Intro",
		Width:             planned.LayerRect.Dx(),
		Height:            planned.LayerRect.Dy(),
		Position:          &mygo.Point{X: planned.LayerRect.Min.X, Y: planned.LayerRect.Min.Y},
		Hidden:            true,
		Frameless:         true,
		Transparent:       true,
		AlwaysOnTop:       true,
		SkipTaskbar:       true,
		DisableShadow:     true,
		DisableFocus:      true,
		IgnoreMouseEvents: true,
		Content: ui.View(func() {
			// 透明原生窗口必须清除根背景色，否则会把整个桌面盖黑。
			ui.Current().Root().Style(style.Background(style.Transparent))
			fadeSig := ui.NewSignal(float32(1))

			ui.Box().Style(
				style.Width(style.Fill),
				style.Height(style.Fill),
				style.Background(style.Transparent),
				ui.LiveOpacity(fadeSig),
			).Draw(func(p *ui.Painter, r ui.Rect) {
				defer func() {
					if rec := recover(); rec != nil {
						log.Printf("fox intro draw panic recovered: %v", rec)
						c.finish(FoxIntroResult{
							Fallback: true,
							Reason:   "draw_panic",
							ErrText:  fmt.Sprint(rec),
						}, true)
					}
				}()

				if !c.IsActive() {
					return
				}

				if player == nil {
					if opts.ForceNoAccel {
						log.Printf("fox intro disabled: GPU acceleration unavailable (forced)")
						c.finish(FoxIntroResult{
							Fallback: true,
							Reason:   "no_gpu_acceleration",
						}, true)
						return
					}
					// MyGo 首帧会异步在后台准备 GPU Surface，期间 p.Accelerated() 短暂返回 false 并在就绪后回调重绘；
					// 给最多 300ms 宽限期以区分「等待 GPU 管线就绪」与「真实无硬件加速环境」。
					if !p.Accelerated() {
						if accelWaitStart.IsZero() {
							accelWaitStart = time.Now()
							accelWakeTimer = time.AfterFunc(320*time.Millisecond, func() {
								if c.IsActive() && !c.firstPainted.Load() {
									if ov := c.overlay.Load(); ov != nil && !ov.IsDestroyed() {
										ov.Update(func() {})
									}
								}
							})
						}
						accelWaitCnt++
						if time.Since(accelWaitStart) >= 300*time.Millisecond {
							if accelWakeTimer != nil {
								accelWakeTimer.Stop()
								accelWakeTimer = nil
							}
							log.Printf("fox intro disabled: GPU acceleration unavailable after %v (%d checks)",
								time.Since(accelWaitStart), accelWaitCnt)
							c.finish(FoxIntroResult{
								Fallback: true,
								Reason:   "no_gpu_acceleration",
							}, true)
							return
						}
						p.AnimationFrame()
						return
					}
					if accelWakeTimer != nil {
						accelWakeTimer.Stop()
						accelWakeTimer = nil
					}
					if opts.FollowSystemReduceMotion && p.ReduceMotion() {
						log.Printf("fox intro disabled: system reduce motion enabled")
						c.finish(FoxIntroResult{
							Fallback: true,
							Reason:   "reduce_motion",
						}, true)
						return
					}
					actualLayer := rectFromMyGo(overlay.Bounds())
					if actualLayer.Empty() {
						actualLayer = planned.LayerRect
					}
					actualMain := windowContentOrOuterRect(opts.MainWindow)
					adapted := AdaptFoxIntroLayoutToActualBounds(planned, actualLayer, actualMain)

					c.result.ActualLayer = rectToArr4(actualLayer)
					c.result.MainBounds = rectToArr4(actualMain)
					c.result.TargetWindowLocal = rectToArr4(adapted.TargetWindowLocal)

					if !adapted.Playable {
						log.Printf("fox intro aborted after bounds check: reason=%s layer=%v main=%v",
							adapted.Reason, actualLayer, actualMain)
						c.finish(FoxIntroResult{
							Fallback: true,
							Reason:   adapted.Reason,
						}, true)
						return
					}

					targetW := float64(adapted.TargetWindowLocal.Dx())
					targetH := float64(adapted.TargetWindowLocal.Dy())
					winVisual := foxintro.DefaultWindowVisualConfig(!opts.IsDark, targetW, targetH)
					if runtime.GOOS == "windows" {
						winVisual.TrafficLights.WindowsStyle = true
					} else if opts.MainWindow != nil && targetW > 0 && targetH > 0 {
						if tl, ok := platform.QueryWindowTrafficLights(opts.MainWindow.NativeHandle()); ok && tl.Valid {
							winVisual.TrafficLights.Enabled = true
							winVisual.TrafficLights.WindowsStyle = false
							winVisual.TrafficLights.CenterXNorm = [3]float32{
								float32(tl.CenterX[0] / targetW),
								float32(tl.CenterX[1] / targetW),
								float32(tl.CenterX[2] / targetW),
							}
							winVisual.TrafficLights.CenterYNorm = float32(tl.CenterY / targetH)
							winVisual.TrafficLights.RadiusNormH = float32(tl.Radius / targetH)
						}
					}

					plCfg := foxintro.PlayerConfig{
						LogicalW: float64(adapted.LayerRect.Dx()),
						LogicalH: float64(adapted.LayerRect.Dy()),
						GroundPt: adapted.GroundPt,
						TargetWindowPt: [4]float64{
							float64(adapted.TargetWindowLocal.Min.X),
							float64(adapted.TargetWindowLocal.Min.Y),
							targetW,
							targetH,
						},
						LandingCellPt: pixelfox.DefaultCellSize,
						BlankColor:    blankColor,
						WindowVisual:  winVisual,
						Radius:        10,
						Quality: foxintro.QualityConfig{
							InitialScale:    scaleFactor,
							InitialFoxScale: defaultFoxIntroInitFoxScale,
						},
					}
					pl, err := opts.PlayerFactory(plCfg)
					if err != nil {
						log.Printf("fox intro player init failed: %v", err)
						c.finish(FoxIntroResult{
							Fallback: true,
							Reason:   "shader_init_failed",
							ErrText:  err.Error(),
						}, true)
						return
					}
					player = pl
					adaptedTargetLoc = adapted.TargetWindowLocal
					c.player = pl
				}

				// 在输出第一帧可见画面、变暗桌面之前先在 4×4 离屏画布预热全部 9 个着色器的 GPU PSO，
				// 本帧保持 100% 全透明且不推进时间线，确保正式首帧起即为流畅 60fps 且受首帧看门狗保护。
				if !warmedUp {
					player.Warmup(p)
					warmedUp = true
					p.AnimationFrame()
					return
				}

				if !seatApplied {
					if snap := c.seatSnap.Load(); snap != nil && snap.Valid {
						player.SetSeatWindowPt(snap.SeatXPt, snap.SeatYPt, snap.CellPt)
						player.SetFeatherPt(snap.LogoPt, snap.Logo)
						seatApplied = true
						appliedSeat = *snap
						c.result.SeatAligned = true
						c.result.SeatXPt = snap.SeatXPt
						c.result.SeatYPt = snap.SeatYPt
						c.result.SeatCellPt = snap.CellPt
					}
				}

				now := time.Now()
				dtMS := 16.6667
				if !lastFrameAt.IsZero() {
					dtMS = pacer.step(float64(now.Sub(lastFrameAt).Microseconds()) / 1000.0)
				}
				lastFrameAt = now

				holdFrame := false
				if opts.FrameStepOverride != nil {
					overrideMS, hold := opts.FrameStepOverride(player.Scene().Time(), c.handedOff.Load())
					holdFrame = hold
					if overrideMS > 0 {
						dtMS = overrideMS
					}
				}

				if lastMousePoll.IsZero() || now.Sub(lastMousePoll) >= foxIntroMousePollInterval {
					lastMousePoll = now
					cur := mygo.Screen.CursorScreenPoint()
					wb := overlay.Bounds()
					player.SetMouseScreen(float64(cur.X), float64(cur.Y), float64(wb.X), float64(wb.Y))
				}

				// 在界面对焦到 100% 匹配真首页底色与布局后（12.582s），在透明层正下方无焦点就位真主窗口（此时首页狐狸仍受抑制）；
				// 待底层 GPU 首帧提交后，在 12.595s..12.660s 将透明层玻璃窗口与投影平滑溶解至 0，使真实 GPU 主窗口在落地前无缝接管，
				// 消除 CPU 截图与 GPU 窗口（交通灯/圆角/字形抗锯齿）在交接淡出期的色差，且避免透明层内底图与 settleFox 双层半透明重影。
				curBeforeStep := player.Scene().Time()
				if !c.handedOff.Load() && curBeforeStep >= foxIntroPreShowMainSec && c.mainPreShown.CompareAndSwap(false, true) {
					c.preShowMainWindowBehindOverlay()
				}
				if !c.handedOff.Load() && c.mainPreShown.Load() && !c.mainSurfaceReady.Load() && curBeforeStep >= foxIntroWinDissolveEndSec-0.02 {
					holdFrame = true
				}
				if c.mainSurfaceReady.Load() {
					if curBeforeStep >= foxIntroWinDissolveEndSec {
						player.SetWindowAlpha(0)
					} else if curBeforeStep > foxIntroWinDissolveStartSec {
						u := (curBeforeStep - foxIntroWinDissolveStartSec) / (foxIntroWinDissolveEndSec - foxIntroWinDissolveStartSec)
						if u < 0 {
							u = 0
						} else if u > 1 {
							u = 1
						}
						smooth := u * u * (3 - 2*u)
						player.SetWindowAlpha(1 - smooth)
					}
				}

				buildWinAndRipplesPt := func() ([4]float64, [3][4]float64, float64) {
					scScale := player.Quality().Scale()
					if scScale <= 0 {
						scScale = scaleFactor
					}
					sc := player.Scene().Frame().CompSc
					wn := sc.Win
					winPt := [4]float64{
						float64(wn[0]) / scScale,
						float64(wn[1]) / scScale,
						float64(wn[2]) / scScale,
						float64(wn[3]) / scScale,
					}
					var rips [3][4]float64
					for i := 0; i < 3; i++ {
						rips[i] = [4]float64{
							float64(sc.Rip[i*4]) / scScale,
							float64(sc.Rip[i*4+1]) / scScale,
							float64(sc.Rip[i*4+2]),
							float64(sc.Rip[i*4+3]),
						}
					}
					return winPt, rips, float64(sc.WinA)
				}

				if holdFrame || (c.handedOff.Load() && !c.mainRevealed.Load()) {
					if opts.OnBeforeRender != nil {
						opts.OnBeforeRender(frameCount)
					}
					if !c.IsActive() {
						return
					}
					player.Render(p, r, c.uiBitmap.Load())
					if c.firstPainted.CompareAndSwap(false, true) {
						c.markFirstFrame()
					}
					settleFox.draw(p, opts.IsDark)
					if opts.OnFrameTick != nil {
						curWinPt, curRipsPt, curWinA := buildWinAndRipplesPt()
						opts.OnFrameTick(FoxIntroFrameInfo{
							Frame:       frameCount,
							TimeSec:     player.Scene().Time(),
							HandoffDone: c.handedOff.Load() && c.mainRevealed.Load(),
							FadeAlpha:   fadeSig.Peek(),
							OverlayRect: rectFromMyGo(overlay.Bounds()),
							MainRect:    windowContentOrOuterRect(opts.MainWindow),
							WinRectPt:   curWinPt,
							WinA:        curWinA,
							RipplesPt:   curRipsPt,
							UICaptured:  c.uiBitmap.Load() != nil,
							SeatAligned: seatApplied,
						})
					}
					p.AnimationFrame()
					return
				}

				// 即将跨越落地时刻前先钳位到落地末帧（此时 settleFox 已稳停在 RestPose），再触发底层主窗显现。
				triggerHandoffNow := false
				if !c.handedOff.Load() {
					prevT := player.Scene().Time()
					if prevT+dtMS/1000.0 >= foxintro.LandTimeSec {
						const preLandEps = 0.002
						if prevT < foxintro.LandTimeSec-preLandEps {
							dtMS = (foxintro.LandTimeSec - preLandEps - prevT) * 1000.0
						} else {
							dtMS = 0
						}
						triggerHandoffNow = true
					}
				}

				prevSceneT := player.Scene().Time()
				if opts.OnBeforeRender != nil {
					opts.OnBeforeRender(frameCount)
				}
				if !c.IsActive() {
					return
				}
				drawStart := time.Now()
				if dtMS > 0 {
					player.AdvanceAndRender(p, r, dtMS, c.uiBitmap.Load())
				} else {
					player.Render(p, r, c.uiBitmap.Load())
				}
				drawCPUMS := float64(time.Since(drawStart).Microseconds()) / 1000.0
				if opts.FrameLogPath != "" {
					if frameLogStart.IsZero() {
						frameLogStart = now
					}
					elapsedMS := float64(now.Sub(frameLogStart).Microseconds()) / 1000.0
					q := player.Quality()
					c.frameLogLines = append(c.frameLogLines,
						fmt.Sprintf("F %.1f %.2f %.3f %.3f %.2f", elapsedMS, dtMS, player.Scene().Time(), q.FoxScale(), q.Scale()),
						fmt.Sprintf("D %.2f", drawCPUMS),
					)
				}
				if c.firstPainted.CompareAndSwap(false, true) {
					c.markFirstFrame()
				}
				curT := player.Scene().Time()
				settleStartT := foxintro.LandTimeSec - foxintro.HandoffSettleLeadSec
				if seatApplied && curT >= settleStartT {
					if !settleFox.started {
						settleFox.start(appliedSeat, scaleFactor, adaptedTargetLoc)
						if overshoot := curT - settleStartT; overshoot > 0 {
							settleFox.step(overshoot)
						}
					} else if dtMS > 0 {
						stepSec := curT - prevSceneT
						if stepSec <= 0 {
							stepSec = dtMS / 1000.0
						}
						settleFox.step(stepSec)
					}
					settleFox.draw(p, opts.IsDark)
				}
				frameCount++

				var (
					curWinRectPt [4]float64
					curRipplesPt [3][4]float64
					curWinA      float64
				)
				if opts.OnFrameTick != nil {
					curWinRectPt, curRipplesPt, curWinA = buildWinAndRipplesPt()
				}

				c.result.Frames = frameCount
				c.result.FinalTimeSec = curT

				if (triggerHandoffNow || curT >= foxintro.LandTimeSec) && c.handedOff.CompareAndSwap(false, true) {
					handoffAt = now
					handoffSimSec = 0
					c.result.HandoffDone = true
					c.triggerMainWindowHandoff()
				}

				curFade := float32(1)
				if c.handedOff.Load() && c.mainRevealed.Load() {
					elapsed := now.Sub(handoffAt).Seconds()
					if opts.FrameStepOverride != nil {
						handoffSimSec += dtMS / 1000.0
						elapsed = handoffSimSec
					}
					if elapsed >= opts.HandoffHoldSec {
						fadeProg := (elapsed - opts.HandoffHoldSec) / math.Max(opts.FadeOutSec, 0.05)
						if fadeProg >= 1 {
							curFade = 0
							fadeSig.Set(0)
							if opts.OnFrameTick != nil {
								opts.OnFrameTick(FoxIntroFrameInfo{
									Frame:       frameCount,
									TimeSec:     curT,
									HandoffDone: true,
									FadeAlpha:   0,
									OverlayRect: rectFromMyGo(overlay.Bounds()),
									MainRect:    windowContentOrOuterRect(opts.MainWindow),
									WinRectPt:   curWinRectPt,
									WinA:        curWinA,
									RipplesPt:   curRipplesPt,
									UICaptured:  c.uiBitmap.Load() != nil,
									SeatAligned: seatApplied,
								})
							}
							c.finish(FoxIntroResult{Completed: true}, false)
							return
						}
						curFade = float32(1 - fadeProg)
						fadeSig.Set(curFade)
					}
				} else if !c.handedOff.Load() && curT >= opts.DurationSec {
					c.triggerMainWindowHandoff()
					c.finish(FoxIntroResult{Completed: true}, false)
					return
				}

				if opts.OnFrameTick != nil {
					opts.OnFrameTick(FoxIntroFrameInfo{
						Frame:       frameCount,
						TimeSec:     curT,
						HandoffDone: c.handedOff.Load() && c.mainRevealed.Load(),
						FadeAlpha:   curFade,
						OverlayRect: rectFromMyGo(overlay.Bounds()),
						MainRect:    windowContentOrOuterRect(opts.MainWindow),
						WinRectPt:   curWinRectPt,
						WinA:        curWinA,
						RipplesPt:   curRipplesPt,
						UICaptured:  c.uiBitmap.Load() != nil,
						SeatAligned: seatApplied,
					})
				}

				p.AnimationFrame()
			})
		}),
	}
	if opts.OverlayFactory != nil {
		overlay, retErr = opts.OverlayFactory(winOpts)
		return overlay, retErr
	}
	overlay = mygo.NewWindow(winOpts)
	return overlay, nil
}

func (c *FoxIntroController) scheduleHomeUICapture(mainWin *mygo.Window) {
	if mainWin == nil || !c.uiCaptureReq.CompareAndSwap(false, true) {
		return
	}
	go func() {
		// 延迟 40ms 让透明层先无阻塞完成首帧提交，再离屏抓取隐藏主窗口真实首页 PNG。
		time.Sleep(40 * time.Millisecond)
		if !c.IsActive() {
			return
		}
		rawPNG, err := mainWin.CapturePage()
		if err != nil {
			log.Printf("fox intro home UI capture skipped: %v", err)
		} else if img, decErr := png.Decode(bytes.NewReader(rawPNG)); decErr == nil {
			nrgba := toNRGBA(img)
			c.uiBitmap.Store(ui.NewBitmap(nrgba))
			c.uiCaptured.Store(true)
		}
		// 抓取首页后主窗口首帧布局已就绪，回主线程读取真实输入框右上角狐狸座位坐标。
		if c.opts.CaptureSeat != nil && c.IsActive() {
			mainWin.Update(func() {
				if !c.IsActive() {
					return
				}
				snap := c.opts.CaptureSeat()
				if snap.Valid {
					cp := snap
					c.seatSnap.Store(&cp)
				}
			})
		}
	}()
}

func (c *FoxIntroController) preShowMainWindowBehindOverlay() {
	opts := c.opts
	if opts.MainWindow == nil {
		c.mainSurfaceReady.Store(true)
		return
	}
	opts.MainWindow.Update(func() {
		if !c.IsActive() {
			return
		}
		c.revealMainWindow(false)
		time.AfterFunc(28*time.Millisecond, func() {
			c.mainSurfaceReady.Store(true)
			if ov := c.overlay.Load(); ov != nil && !ov.IsDestroyed() {
				ov.Update(func() {})
			}
		})
	})
}

func (c *FoxIntroController) triggerMainWindowHandoff() {
	opts := c.opts
	if opts.MainWindow == nil {
		return
	}
	var revealed atomic.Bool
	markMainRevealed := func() {
		if !revealed.CompareAndSwap(false, true) {
			return
		}
		c.mainRevealed.Store(true)
		if ov := c.overlay.Load(); ov != nil && !ov.IsDestroyed() {
			ov.Update(func() {})
		}
	}
	// 解除首页狐狸抑制并锁定为与透明层最后一帧完全一致的 RestPose（100% 不透明），
	// 并严格等待首页 pixelfox.Draw 真实绘出至少一帧提交到 GPU 后才允许透明层开始淡出。
	opts.MainWindow.Update(func() {
		if opts.SuppressHomeFox != nil {
			opts.SuppressHomeFox(false)
		}
		if opts.OnHandoff != nil {
			opts.OnHandoff()
		}
		// 留 1 帧（16ms）让响应式 Watch 同步落定 RestPose 与 100% 不透明度后注册绘出监听。
		time.AfterFunc(16*time.Millisecond, func() {
			if opts.MainWindow == nil || opts.MainWindow.IsDestroyed() {
				markMainRevealed()
				return
			}
			opts.MainWindow.Update(func() {
				if opts.OnRegisterHomeFoxPainted != nil {
					opts.OnRegisterHomeFoxPainted(func() {
						// 首页狐狸已执行 Draw，再留 1 帧（20ms）确保 GPU 帧提交到系统合成器。
						time.AfterFunc(20*time.Millisecond, markMainRevealed)
					})
				}
				if !c.mainPreShown.Load() {
					c.revealMainWindow(false)
				}
				// 兜底定时器：若极端环境（如主窗被完全遮挡）未触发 Draw 也不阻塞透明层收尾。
				fallbackDelay := 240 * time.Millisecond
				if opts.OnRegisterHomeFoxPainted == nil {
					fallbackDelay = 35 * time.Millisecond
				}
				time.AfterFunc(fallbackDelay, markMainRevealed)
			})
		})
	})
}

func (c *FoxIntroController) revealMainWindow(focus bool) {
	opts := c.opts
	if opts.OnRevealMain != nil {
		opts.OnRevealMain(focus)
		return
	}
	if opts.MainWindow == nil {
		return
	}
	pinOrigin := func() {
		if c.plannedMainRect.Empty() {
			return
		}
		cur := opts.MainWindow.Bounds()
		if cur.X != c.plannedMainRect.Min.X || cur.Y != c.plannedMainRect.Min.Y {
			platform.SetWindowOriginUnconstrained(
				opts.MainWindow.NativeHandle(),
				c.plannedMainRect.Min.X,
				c.plannedMainRect.Min.Y,
			)
		}
	}
	// 显示前先锁定计划坐标；在 macOS 台前调度开启时，orderFront 可能把主窗临时向右推偏，
	// 由于此刻透明层仍完全覆盖在主窗上方，紧随其后在同一主线程调用内立即校正即可保证主窗露面首帧零偏移。
	pinOrigin()
	if focus {
		opts.MainWindow.Show()
		pinOrigin()
		opts.MainWindow.Focus()
	} else {
		opts.MainWindow.ShowInactive()
		pinOrigin()
	}
}
