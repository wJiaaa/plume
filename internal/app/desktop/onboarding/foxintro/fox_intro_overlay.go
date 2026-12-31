// fox_intro_overlay.go 负责创建透明无边框 3D 开场窗口、离屏抓取首页及与真实主窗口的无闪烁交接。
package foxintro

import (
	"bytes"
	"fmt"
	"image/png"
	"log"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/platform"
)

func (c *FoxIntroController) createOverlayWindow(planned FoxIntroLayout) (overlay *mygo.Window, retErr error) {
	defer func() {
		if rec := recover(); rec != nil {
			retErr = fmt.Errorf("overlay window panic: %v", rec)
		}
	}()

	run := newIntroOverlayRun(c, planned)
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
			run.fade = ui.NewSignal(float32(1))
			ui.Box().Style(
				style.Width(style.Fill),
				style.Height(style.Fill),
				style.Background(style.Transparent),
				ui.LiveOpacity(run.fade),
			).Draw(run.draw)
		}),
	}
	if c.opts.OverlayFactory != nil {
		run.overlay, retErr = c.opts.OverlayFactory(winOpts)
	} else {
		run.overlay = mygo.NewWindow(winOpts)
	}
	return run.overlay, retErr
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
				if snap.Valid || snap.MainLeftPt > 0 {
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
