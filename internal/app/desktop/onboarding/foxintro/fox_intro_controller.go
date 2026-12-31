// fox_intro_controller.go 承载正式 3D 像素狐狸开场透明层播放控制器生命周期管理与全场景异常兜底。
package foxintro

import (
	"context"
	"errors"
	"image"
	"log"
	"slices"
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
	cancelPrepare    atomic.Pointer[context.CancelFunc]
	firstPainted     atomic.Bool
	presentedAt      atomic.Pointer[time.Time]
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

// KeepsPlayingOnActivate 报告用户此刻再点一次应用图标时，是否应继续开场而不是切到主窗口。
// 首次启动准备着色器时屏幕上什么都没有，用户多半会再点一下图标；这一下不该把还没露面的开场打断。
func (c *FoxIntroController) KeepsPlayingOnActivate() bool {
	if !c.IsActive() {
		return false
	}
	at := c.presentedAt.Load()
	return at == nil || time.Since(*at) < foxIntroActivateGrace
}

// Start 在主窗口所在显示器上启动透明无边框 3D 开场浮层：先在后台等着色器就绪，再回主线程开窗播放。
// 须在 MyGo 主线程（WhenReady 或 Window.Update 回调）内调用；返回 false 表示当场放弃并已显示主窗口，
// 返回 true 之后的失败同样会显示主窗口，并经 OnFinished 汇报原因。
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
	c.cancelPrepare.Store(nil)
	c.firstPainted.Store(false)
	c.presentedAt.Store(nil)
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
	if _, ok := c.planLayout(); !ok {
		return false
	}
	if opts.SuppressHomeFox != nil {
		opts.SuppressHomeFox(true)
	}
	if opts.ForceReplay && mainWin != nil {
		// 设置页重播时先隐藏当前主窗口，避免旧画面在透明层底部提前露出。
		mainWin.Hide()
	}
	c.armWatchdog(opts.PrepareTimeout, "shaders_not_ready")

	// 后台一次性截取隐藏主窗口的纯净首页画面，并回传输入框右上角真实狐狸座位坐标。
	c.scheduleHomeUICapture(mainWin)

	ctx, cancel := context.WithCancel(context.Background())
	c.cancelPrepare.Store(&cancel)
	prepare := opts.Prepare
	go func() {
		// 因为着色器没编好就开画会在主线程上干等（Windows 没有缓存时长达几分钟），所以先在后台等它就绪。
		err := prepare(ctx)
		c.onMainThread(func() {
			// 等待期间开场可能已放弃，甚至已重新开始过一次，所以按本次的 ctx 判断是否还有效。
			if ctx.Err() == nil {
				c.openOverlay(err)
			}
		})
	}()
	return true
}

// planLayout 按此刻的主窗口与显示器计算透明层位置；放不下时直接收尾并显示主窗口，返回 false。
func (c *FoxIntroController) planLayout() (FoxIntroLayout, bool) {
	var mainRect image.Rectangle
	if c.opts.MainRectProvider != nil {
		mainRect = c.opts.MainRectProvider()
	} else {
		mainRect = windowContentOrOuterRect(c.opts.MainWindow)
	}
	planned := ResolveFoxIntroLayout(mainRect, c.opts.ScreensProvider())
	c.plannedMainRect = mainRect
	c.result.MainBounds = rectToArr4(mainRect)
	c.result.PlannedLayer = rectToArr4(planned.LayerRect)
	if !planned.Playable {
		log.Printf("fox intro skipped before overlay creation: reason=%s main=%v", planned.Reason, mainRect)
		c.finish(FoxIntroResult{Fallback: true, Reason: planned.Reason}, true)
	}
	return planned, planned.Playable
}

// openOverlay 在着色器就绪后回到主线程创建并显示透明层；prepareErr 非空时放弃开场。
func (c *FoxIntroController) openOverlay(prepareErr error) {
	if !c.IsActive() {
		return
	}
	opts := c.opts
	if prepareErr != nil {
		log.Printf("fox intro shaders failed: %v", prepareErr)
		c.finish(FoxIntroResult{Fallback: true, Reason: "shader_init_failed", ErrText: prepareErr.Error()}, true)
		return
	}
	log.Printf("fox intro shaders ready after %v", time.Since(c.startedAt).Round(time.Millisecond))
	// 等待期间应用自己的图标进了 Dock，可用区域可能已经变了，所以按此刻的屏幕重新排位置。
	planned, ok := c.planLayout()
	if !ok {
		return
	}
	c.armWatchdog(opts.FirstFrameTimeout, "first_frame_timeout")
	c.watchDisplays(planned.Display)

	overlay, err := c.createOverlayWindow(planned)
	if err == nil && overlay == nil && opts.OverlayFactory == nil {
		err = errors.New("nil overlay window")
	}
	if err != nil {
		log.Printf("fox intro overlay window creation failed: %v", err)
		c.finish(FoxIntroResult{Fallback: true, Reason: "overlay_create_failed", ErrText: err.Error()}, true)
		return
	}
	if overlay == nil {
		// 仅无头单测通过注入 OverlayFactory 返回 (nil, nil) 验证看门狗超时，生产路径必返回非空窗口。
		return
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
}

// watchDisplays 在透明层打开期间盯着它所在的屏幕：屏幕被拔掉或改了分辨率就立即结束开场，防止跨屏失效或崩溃。
// 因为 macOS 在 Dock 变高变矮时也发同一个通知，而首次启动时应用自己的图标进 Dock 必然会触发它，
// 所以只比较屏幕的完整范围与缩放，不看扣掉 Dock 之后的可用区域。
func (c *FoxIntroController) watchDisplays(display DisplaySpec) {
	subscribe := c.opts.SubscribeDisplaysChanged
	if subscribe == nil {
		subscribe = mygo.Screen.OnDisplaysChanged
	}
	off := subscribe(func() {
		unchanged := slices.ContainsFunc(c.opts.ScreensProvider(), func(s DisplaySpec) bool {
			return s.Bounds == display.Bounds && s.Scale == display.Scale
		})
		if unchanged {
			return
		}
		log.Printf("fox intro aborted on display topology change")
		c.Abort("displays_changed")
	})
	c.offDisplays.Store(&off)
}

// PrewarmFoxIntro 在进程启动早期按同一套判定预先编译开场着色器：首次启动时这一步最慢，
// 放到后台与其他启动工作并行，避免用户点开后好几秒什么都看不到。不播开场时什么也不做。
func PrewarmFoxIntro(in FoxIntroLaunchInput) {
	if !DecideFoxIntroLaunch(in).ShouldPlay {
		return
	}
	go func() {
		if err := foxintro.PrecompileResources(context.Background()); err != nil {
			log.Printf("fox intro prewarm failed: %v", err)
		}
	}()
}

// markFirstFrame 在观众真正看到第一帧时停掉看门狗、通知宿主记下「已播过」，并记录等了多久，便于排查首次启动过慢。
func (c *FoxIntroController) markFirstFrame() {
	if !c.firstPainted.CompareAndSwap(false, true) {
		return
	}
	now := time.Now()
	c.presentedAt.Store(&now)
	c.stopWatchdog()
	log.Printf("fox intro first frame after %v", now.Sub(c.startedAt).Round(time.Millisecond))
	if c.opts.OnPresented != nil {
		c.opts.OnPresented()
	}
}

// armWatchdog 重新计时：timeout 内还没走到下一步就按 reason 放弃开场、显示主窗口。
func (c *FoxIntroController) armWatchdog(timeout time.Duration, reason string) {
	c.stopWatchdog()
	c.watchdog.Store(time.AfterFunc(timeout, func() {
		if !c.firstPainted.Load() {
			log.Printf("fox intro gave up after %v: %s", timeout, reason)
			c.Abort(reason)
		}
	}))
}

// onMainThread 把 fn 送回主窗口的 UI 线程执行，避免跨线程调用 Cocoa/Win32 API；无头测试没有窗口时就地执行。
func (c *FoxIntroController) onMainThread(fn func()) {
	if win := c.opts.MainWindow; win != nil && !win.IsDestroyed() {
		win.Update(fn)
		return
	}
	fn()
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
	if cancel := c.cancelPrepare.Swap(nil); cancel != nil {
		(*cancel)()
	}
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

	c.onMainThread(cleanup)
}
