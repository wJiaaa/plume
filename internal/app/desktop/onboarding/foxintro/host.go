// Package foxintro 实现桌面端原生 3D 像素狐狸开场透明浮层的启动判定、播放控制器、帧节拍与主窗无闪烁交接。
// 本包与父包 internal/app/desktop/onboarding 严格互不导入；跨垂直域资源（彩色羽毛图标、外观调色板）仅通过窄回调注入。
// host.go 封装供主壳调用的预热、启动判定、同步落盘、减弱动效、外圈毛玻璃恢复、座位抓取与起停入口。
package foxintro

import (
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateprefs "plume/internal/app/state/prefs"
	"plume/internal/infra/platform/ota"
	"plume/internal/ui/tokens/theme"
)

const introOuterVibrancyRestoreDuration = 300 * time.Millisecond

// ReadSystemReduceMotion 读取系统级「减少动态效果」偏好（不依赖活跃 UI 上下文，供测试注入替换）。
var ReadSystemReduceMotion = func() bool {
	return mygo.Theme.Preferences().ReduceMotion
}

// ReadOpenedAtLogin 读取本次是否由系统在登录时自动拉起（须在主循环启动后调用，供测试注入替换）。
var ReadOpenedAtLogin = func() bool {
	return mygo.App.WasOpenedAtLogin()
}

// HostStartOptions 描述宿主启动原生 3D 开场透明浮层时的参数与跨域回调。
type HostStartOptions struct {
	Replay            bool
	Quiet             bool
	ResolveAppearance func() (dark bool, blankColor [3]float32)
	WelcomeColorLogo  func(dark bool) *ui.Bitmap
	// MainAreaLeft 返回主区域左沿在主窗口内的横坐标；侧栏可以拖宽、拖窄或收起，开场要照真实位置避开它。
	MainAreaLeft func() float64
}

// IsReduceMotionActive 结合应用内偏好与系统「减少动态效果」设置判断是否应跳过开场动画。
func IsReduceMotionActive(app *state.App) bool {
	if app == nil {
		return false
	}
	if app.ReduceMotion() {
		return true
	}
	if app.Prefs.ReduceMotionMode() == "system" {
		return ReadSystemReduceMotion()
	}
	return false
}

// MarkCompletedSync 将 3D 开场与旧欢迎页完成标记同步原子落盘，确保开场露面后即使中途强退，下次也不再重播。
func MarkCompletedSync(app *state.App) {
	if app == nil || (app.Prefs.FoxIntroCompleted() && app.Prefs.OnboardingCompleted()) {
		return
	}
	app.Prefs.SetFoxIntroCompleted(true)
	app.Prefs.SetOnboardingCompleted(true)
	if err := app.SavePreferencesSync(); err != nil {
		log.Printf("save fox intro completion warning: %v", err)
	}
}

// recordAttemptSync 在开播前先记下「又试了一次」：开场若让应用崩溃或一直等不到画面，几次之后就不再尝试。
func recordAttemptSync(app *state.App) {
	if app.Prefs.FoxIntroCompleted() {
		return
	}
	app.Prefs.SetFoxIntroAttempts(app.Prefs.FoxIntroAttempts() + 1)
	if err := app.SavePreferencesSync(); err != nil {
		log.Printf("save fox intro attempt warning: %v", err)
	}
}

// SuppressHomeFox 在开场占着屏幕时藏起首页狐狸，结束或放弃时放开。
// 开场就是小狐狸的登场：放开时它还从没露过面、下次启动又会再播的，本次运行都不让它先出现。
func SuppressHomeFox(app *state.App, suppress bool) {
	intro := &app.MainWindow().Intro
	if !suppress {
		intro.SetDebutPending(!app.Prefs.FoxIntroCompleted() && app.Prefs.FoxIntroAttempts() < MaxFoxIntroAttempts)
	}
	intro.SetFoxSuppressed(suppress)
}

// Prewarm 在打开数据库前提前准备开场着色器资源，缩短首次启动等待。
func Prewarm(prefs stateprefs.Preferences) {
	force, skip, hidden := FoxIntroEnvFlags()
	PrewarmFoxIntro(FoxIntroLaunchInput{
		FoxIntroCompleted:   prefs.FoxIntroCompleted,
		OnboardingCompleted: prefs.OnboardingCompleted,
		ForceShowEnv:        force,
		SkipEnv:             skip,
		E2EHiddenEnv:        hidden,
		HasDeepLink:         HasDeepLinkArg(os.Args[1:]),
		Attempts:            prefs.FoxIntroAttempts,
	})
}

// DecideAndPrepare 判断本次启动是否播放开场；要播时先落盘尝试次数，并让隐藏首页进入不透明静止态。
func DecideAndPrepare(app *state.App, pendingDeepLink bool) bool {
	if app == nil {
		return false
	}
	force, skip, hidden := FoxIntroEnvFlags()
	otaRelaunch := ota.ConsumeRelaunchMarker(filepath.Join(app.DataDir, "ota-cache"), time.Now())
	decision := DecideFoxIntroLaunch(FoxIntroLaunchInput{
		FoxIntroCompleted:   app.Prefs.FoxIntroCompleted(),
		OnboardingCompleted: app.Prefs.OnboardingCompleted(),
		ForceShowEnv:        force,
		SkipEnv:             skip,
		E2EHiddenEnv:        hidden,
		HasDeepLink:         pendingDeepLink || HasDeepLinkArg(os.Args[1:]),
		IsOTARelaunch:       otaRelaunch,
		OpenedAtLogin:       ReadOpenedAtLogin(),
		ReduceMotion:        IsReduceMotionActive(app),
		Attempts:            app.Prefs.FoxIntroAttempts(),
	})
	if !app.Prefs.FoxIntroCompleted() {
		// 首次启动没看到开场时，日志里能直接查到原因。
		log.Printf("fox intro launch decision: play=%v reason=%s", decision.ShouldPlay, decision.Reason)
	}
	if decision.ShouldMarkCompleted {
		MarkCompletedSync(app)
	}
	if decision.ShouldPlay {
		recordAttemptSync(app)
		// 隐藏主窗口首帧先抑制首页像素狐狸与外圈毛玻璃，使截出的首页图与换窗时真窗口外圈同为不透明 WindowBg。
		intro := &app.MainWindow().Intro
		intro.SetFoxSuppressed(true)
		intro.SetOuterOpaque(true)
	}
	return decision.ShouldPlay
}

// Abort 在用户点 Dock、托盘、二次拉起、深链或退出时立即结束开场透明层并交回主窗口。
func Abort(ctrl *FoxIntroController, reason string) {
	if ctrl != nil {
		ctrl.Abort(reason)
	}
}

// BindOuterVibrancy 在 3D 开场期间把主窗口外圈暂时锁成不透明 WindowBg（与首页离屏截图完全一致），
// 待透明层淡出完成后用 300ms smoothstep 平滑恢复至正常毛玻璃 WindowTint，避免换窗与恢复期跳色。
func BindOuterVibrancy(
	c *ui.Context,
	mainWin *state.WindowScope,
	palRes *theme.Resolver,
	isReduceMotion func() bool,
) (ui.Reader[bool], func() s.Color) {
	rawVibrancy := c.Vibrancy()
	initMix := float32(0)
	if mainWin.Intro.OuterOpaque() {
		initMix = 1
	}
	opaqueMix := ui.NewSignal(initMix)
	var (
		startMix float32
		startAt  time.Time
		animOn   bool
	)
	frameLoop := ui.OnFrame(func(f ui.Frame) bool {
		if !animOn {
			return false
		}
		elapsed := f.Now.Sub(startAt)
		if elapsed <= 0 {
			return true
		}
		u := float32(elapsed) / float32(introOuterVibrancyRestoreDuration)
		if u >= 1 {
			animOn = false
			opaqueMix.Set(0)
			return false
		}
		smooth := u * u * (3 - 2*u)
		opaqueMix.Set(startMix * (1 - smooth))
		return true
	})
	frameLoop.Stop()
	cancelAnim := func() {
		animOn = false
		frameLoop.Stop()
	}
	ui.OnCleanup(cancelAnim)

	ui.Watch(mainWin.Intro.WatchOuterOpaque, func(suppressed, prev bool) {
		if suppressed {
			cancelAnim()
			opaqueMix.Set(1)
			return
		}
		if !prev {
			return
		}
		cancelAnim()
		if !rawVibrancy.Peek() || (isReduceMotion != nil && isReduceMotion()) || opaqueMix.Peek() <= 0.001 {
			opaqueMix.Set(0)
			return
		}
		startMix = opaqueMix.Peek()
		startAt = c.Now()
		animOn = true
		frameLoop.Start()
	})

	effectiveVibrancy := ui.NewMemo(func() bool {
		return rawVibrancy.Get() && opaqueMix.Get() < 0.5
	})
	outerColor := func() s.Color {
		p := palRes.Get()
		base := p.WindowOuterColor(rawVibrancy.Get())
		mix := opaqueMix.Get()
		if mix <= 0.001 {
			return base
		}
		if mix >= 0.999 {
			return p.WindowBg
		}
		return base.MixOklab(p.WindowBg, mix)
	}
	return effectiveVibrancy, outerColor
}

// CaptureSeat 在首页截图完成后读取狐狸座位与羽毛标志的真实位置；
// 通过 welcomeColorLogo 与 resolveDark 窄回调取得彩色羽毛位图，避免依赖 chat 垂直域。
func CaptureSeat(
	app *state.App,
	welcomeColorLogo func(dark bool) *ui.Bitmap,
	resolveDark func() bool,
) FoxIntroSeatSnapshot {
	if app == nil {
		return FoxIntroSeatSnapshot{}
	}
	if cp := app.ActivePane(); cp != nil {
		cp.EnsureComposer().PendingFocus = true
		if cp.Composer.InputHandle.Valid() {
			cp.Composer.InputHandle.Focus()
		}
	}
	ps := app.PaneScopeFor(app.ActivePane())
	if ps == nil || !ps.WelcomeFoxSeatValid {
		return FoxIntroSeatSnapshot{}
	}
	snap := FoxIntroSeatSnapshot{
		SeatXPt: ps.WelcomeFoxSeatX,
		SeatYPt: ps.WelcomeFoxSeatY,
		CellPt:  ps.WelcomeFoxCellSize,
		Valid:   true,
	}
	if ps.WelcomeLogoEl.Valid() {
		if b := ps.WelcomeLogoEl.Bounds(); b.W > 0 && b.H > 0 {
			snap.LogoPt = [4]float64{float64(b.X), float64(b.Y), float64(b.W), float64(b.H)}
			if welcomeColorLogo != nil && resolveDark != nil {
				snap.Logo = welcomeColorLogo(resolveDark())
			}
			app.MainWindow().Intro.SetLogoPainted(true)
		}
	}
	return snap
}

// Start 启动 3D 透明浮层开场，并绑定首页像素狐狸抑制、真实落点对齐、落地交接与输入框聚焦。
func Start(ctrl *FoxIntroController, app *state.App, win *mygo.Window, opts HostStartOptions) bool {
	if ctrl == nil || app == nil || win == nil || IsReduceMotionActive(app) {
		return false
	}
	mw := app.MainWindow()
	mw.Intro.SetOuterOpaque(true)
	var (
		isDark     bool
		blankColor [3]float32
	)
	if opts.ResolveAppearance != nil {
		isDark, blankColor = opts.ResolveAppearance()
	}
	resolveDark := func() bool {
		if opts.ResolveAppearance != nil {
			dark, _ := opts.ResolveAppearance()
			return dark
		}
		return isDark
	}
	started := ctrl.Start(FoxIntroStartOptions{
		MainWindow:               win,
		IsDark:                   isDark,
		BlankColor:               blankColor,
		FollowSystemReduceMotion: app.Prefs.ReduceMotionMode() == "system",
		Quiet:                    opts.Quiet,
		ForceReplay:              opts.Replay,
		CaptureSeat: func() FoxIntroSeatSnapshot {
			snap := CaptureSeat(app, opts.WelcomeColorLogo, resolveDark)
			if opts.MainAreaLeft != nil {
				snap.MainLeftPt = opts.MainAreaLeft()
			}
			return snap
		},
		OnPresented: func() {
			// 这时正在画第一帧，写盘放到这一帧之后，免得开头就卡一下。
			app.RT.PostUI(func() {
				MarkCompletedSync(app)
				mw.Intro.SetDebutPending(false)
			})
		},
		SuppressHomeFox: func(suppress bool) { SuppressHomeFox(app, suppress) },
		OnHandoff: func() {
			mw.Intro.SetFoxSuppressed(false)
			if cp := app.ActivePane(); cp != nil {
				cp.EnsureComposer().PendingFocus = true
				if cp.Composer.InputHandle.Valid() {
					cp.Composer.InputHandle.Focus()
				}
			}
			mw.Intro.BumpLanding()
		},
		OnRegisterHomeFoxPainted: func(cb func()) {
			mw.Intro.OnHomeFoxPainted = cb
		},
		OnFadeDone: func() {
			mw.Intro.OnHomeFoxPainted = nil
			mw.Intro.SetOuterOpaque(false)
			mw.Intro.BumpFadeDone()
		},
		DiagReportPath: os.Getenv("PLUME_FOX_INTRO_DIAG_REPORT"),
	})
	if !started {
		mw.Intro.SetOuterOpaque(false)
	}
	return started
}
