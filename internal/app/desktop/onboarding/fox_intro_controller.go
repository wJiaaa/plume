// fox_intro_controller.go 承载正式 3D 像素狐狸开场透明层播放控制器生命周期管理与全场景异常兜底。
package onboarding

import (
	"fmt"
	"image"
	"log"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/platform"
	"plume/internal/ui/engines/backdrop/foxintro"
)

// FoxIntroController 管理单次原生透明浮层 3D 开场的完整生命周期，确保任何失败或外部打断都能立刻安全显示主窗口。
// 所有可变 UI 状态（player、result）仅在 MyGo UI 主线程读写，跨协程仅通过原子标志与窗口 Update 投递协调。
type FoxIntroController struct {
	active           atomic.Bool
	finishing        atomic.Bool
	startedAt        time.Time
	opts             FoxIntroStartOptions
	overlay          atomic.Pointer[mygo.Window]
	player           *foxintro.Player
	offDisplays      atomic.Pointer[func()]
	watchdog         atomic.Pointer[time.Timer]
	firstPainted     atomic.Bool
	mainPreShown     atomic.Bool
	mainSurfaceReady atomic.Bool
	handedOff        atomic.Bool
	mainRevealed     atomic.Bool
	uiCaptureReq     atomic.Bool
	uiCaptured       atomic.Bool
	uiBitmap         atomic.Pointer[ui.Bitmap]
	seatSnap         atomic.Pointer[FoxIntroSeatSnapshot]
	plannedMainRect  image.Rectangle
	result           FoxIntroResult
	frameLogLines    []string
}

// NewFoxIntroController 创建一个空闲的 3D 开场控制器；未调用 Start 前不分配任何着色器或画布资源。
func NewFoxIntroController() *FoxIntroController {
	return &FoxIntroController{}
}

// IsActive 报告当前是否正在播放 3D 开场透明层。
func (c *FoxIntroController) IsActive() bool {
	if c == nil {
		return false
	}
	return c.active.Load()
}

// Start 在主窗口所在显示器上启动透明无边框 3D 开场浮层。
// 须在 MyGo 主线程（WhenReady 或 Window.Update 回调）内调用；若当前无法播放会立刻降级显示主窗口。
func (c *FoxIntroController) Start(opts FoxIntroStartOptions) bool {
	if c == nil || (opts.MainWindow == nil && opts.MainRectProvider == nil) {
		return false
	}
	if !c.active.CompareAndSwap(false, true) {
		return false
	}
	c.finishing.Store(false)
	c.startedAt = time.Now()
	c.opts = normalizeFoxIntroOptions(opts)
	c.overlay.Store(nil)
	c.player = nil
	c.offDisplays.Store(nil)
	c.watchdog.Store(nil)
	c.firstPainted.Store(false)
	c.mainPreShown.Store(false)
	c.mainSurfaceReady.Store(false)
	c.handedOff.Store(false)
	c.mainRevealed.Store(false)
	c.uiCaptureReq.Store(false)
	c.uiCaptured.Store(false)
	c.uiBitmap.Store(nil)
	c.seatSnap.Store(nil)
	c.result = FoxIntroResult{
		HeapAllocBefore: sampleHeapAlloc(),
	}
	c.frameLogLines = c.frameLogLines[:0]

	return c.startOnMainThread()
}

// Abort 立即中止正在播放的开场、释放透明层并显示主窗口；支持跨协程与重复幂等调用。
func (c *FoxIntroController) Abort(reason string) {
	if c == nil || !c.active.Load() || c.finishing.Load() {
		return
	}
	c.finish(FoxIntroResult{
		Aborted:  true,
		Fallback: reason != "user_activate" && reason != "app_quit",
		Reason:   reason,
	}, true)
}

func (c *FoxIntroController) startOnMainThread() bool {
	opts := c.opts
	mainWin := opts.MainWindow
	var mainRect image.Rectangle
	if opts.MainRectProvider != nil {
		mainRect = opts.MainRectProvider()
	} else {
		mainRect = windowContentOrOuterRect(mainWin)
	}
	screens := opts.ScreensProvider()
	planned := ResolveFoxIntroLayout(mainRect, screens)

	c.plannedMainRect = mainRect
	c.result.MainBounds = rectToArr4(mainRect)
	c.result.PlannedLayer = rectToArr4(planned.LayerRect)

	if !planned.Playable {
		log.Printf("fox intro skipped before overlay creation: reason=%s main=%v", planned.Reason, mainRect)
		c.finish(FoxIntroResult{
			Fallback: true,
			Reason:   planned.Reason,
		}, true)
		return false
	}

	if opts.SuppressHomeFox != nil {
		opts.SuppressHomeFox(true)
	}
	if opts.ForceReplay && mainWin != nil {
		// 设置页重播时先隐藏当前主窗口，避免旧画面在透明层底部提前露出。
		mainWin.Hide()
	}

	// 订阅显示器插拔/拓扑变化：播放中拓扑变化立即结束开场并显示主窗口，防止跨屏失效或崩溃。
	subscribeDisplays := opts.SubscribeDisplaysChanged
	if subscribeDisplays == nil {
		subscribeDisplays = mygo.Screen.OnDisplaysChanged
	}
	offDisplays := subscribeDisplays(func() {
		log.Printf("fox intro aborted on display topology change")
		c.Abort("displays_changed")
	})
	c.offDisplays.Store(&offDisplays)

	watchdog := time.AfterFunc(opts.FirstFrameTimeout, func() {
		if !c.firstPainted.Load() {
			log.Printf("fox intro first frame timeout (%v), falling back to main window", opts.FirstFrameTimeout)
			c.Abort("first_frame_timeout")
		}
	})
	c.watchdog.Store(watchdog)

	// 后台一次性截取隐藏主窗口的纯净首页画面，并回传输入框右上角真实狐狸座位坐标。
	c.scheduleHomeUICapture(mainWin)

	overlay, err := c.createOverlayWindow(planned)
	if err != nil {
		log.Printf("fox intro overlay window creation failed: %v", err)
		c.finish(FoxIntroResult{
			Fallback: true,
			Reason:   "overlay_create_failed",
			ErrText:  fmt.Sprint(err),
		}, true)
		return false
	}
	if overlay == nil {
		// 仅无头单测通过注入 OverlayFactory 返回 (nil, nil) 验证看门狗超时，生产路径必返回非空窗口。
		if opts.OverlayFactory != nil {
			return true
		}
		log.Printf("fox intro overlay window creation failed: nil window")
		c.finish(FoxIntroResult{
			Fallback: true,
			Reason:   "overlay_create_failed",
			ErrText:  "nil overlay window",
		}, true)
		return false
	}

	c.overlay.Store(overlay)

	// 在显示前将本进程透明浮层设为纯无边框非激活面板并设定整块目标屏幕坐标，
	// 防止 macOS 台前调度对带标题栏样式窗口挤窄或添加圆角。
	platform.ConfigureBorderlessOverlayWindow(
		overlay.NativeHandle(),
		planned.LayerRect.Min.X,
		planned.LayerRect.Min.Y,
		planned.LayerRect.Dx(),
		planned.LayerRect.Dy(),
	)
	if opts.OnOverlayCreated != nil {
		opts.OnOverlayCreated(overlay)
	}
	overlay.ShowInactive()
	return true
}

// PrewarmFoxIntro 在进程启动早期按同一套判定预先编译开场着色器：首次启动时这一步最慢，
// 放到后台与其他启动工作并行，避免用户点开后好几秒什么都看不到。不播开场时什么也不做。
func PrewarmFoxIntro(in FoxIntroLaunchInput) {
	if !DecideFoxIntroLaunch(in).ShouldPlay {
		return
	}
	go func() {
		if err := foxintro.PrecompileResources(); err != nil {
			log.Printf("fox intro prewarm failed: %v", err)
		}
	}()
}

// markFirstFrame 在第一帧画出后停掉看门狗，并记下等了多久，便于排查首次启动过慢。
func (c *FoxIntroController) markFirstFrame() {
	c.stopWatchdog()
	log.Printf("fox intro first frame after %v", time.Since(c.startedAt).Round(time.Millisecond))
}

func (c *FoxIntroController) stopWatchdog() {
	if wd := c.watchdog.Swap(nil); wd != nil {
		wd.Stop()
	}
}

func (c *FoxIntroController) finish(patch FoxIntroResult, ensureReveal bool) {
	if !c.finishing.CompareAndSwap(false, true) {
		return
	}
	c.active.Store(false)
	opts := c.opts

	c.stopWatchdog()
	if offPtr := c.offDisplays.Swap(nil); offPtr != nil && *offPtr != nil {
		(*offPtr)()
	}

	cleanup := func() {
		overlay := c.overlay.Swap(nil)
		player := c.player
		c.player = nil

		res := c.result
		res.UICaptured = res.UICaptured || c.uiCaptured.Load()
		res.Completed = patch.Completed
		res.Aborted = patch.Aborted
		res.Fallback = patch.Fallback
		if patch.Reason != "" {
			res.Reason = patch.Reason
		}
		if patch.ErrText != "" {
			res.ErrText = patch.ErrText
		}

		if ensureReveal {
			if opts.SuppressHomeFox != nil {
				opts.SuppressHomeFox(false)
			}
			c.revealMainWindow(!opts.Quiet)
		} else if !opts.Quiet {
			// 正常播完并销毁透明层后，将系统前台焦点正式交给真主窗口。
			c.revealMainWindow(true)
		}
		if overlay != nil && !overlay.IsDestroyed() {
			overlay.Destroy()
		}
		if player != nil {
			player.Close()
		}
		c.uiBitmap.Store(nil)
		foxintro.ReleaseCachedResources()

		if opts.MainWindow != nil {
			res.RemainingWindows = len(mygo.Windows())
		}
		res.CacheReleased = !foxintro.HasCachedResources()
		res.HeapAllocAfter = sampleHeapAlloc()

		if opts.OnFadeDone != nil {
			opts.OnFadeDone()
		}
		writeFoxIntroDiagReport(opts.DiagReportPath, res)
		writeFoxIntroFrameLog(opts.FrameLogPath, c.frameLogLines)
		c.frameLogLines = nil
		if opts.OnFinished != nil {
			opts.OnFinished(res)
		}
	}

	// 将窗口销毁、主窗显现与资源回收统一切回主窗口 UI 线程执行，避免跨线程调用 Cocoa/Win32 API。
	if opts.MainWindow != nil && !opts.MainWindow.IsDestroyed() {
		opts.MainWindow.Update(cleanup)
		return
	}
	cleanup()
}
