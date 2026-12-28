// app_actions.go 在主壳组合根收口跨垂直业务域高频复用的单点编排方法，消除 wire*.go 重复匿名闭包，
// 并以编译期断言守护 sessionctl.Controller 完整满足 state/workflow.SessionActions 契约。
package shell

import (
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chatrun "plume/internal/app/chat/running"
	deskbridge "plume/internal/app/desktop/bridge"
	deskonboarding "plume/internal/app/desktop/onboarding"
	deskwin "plume/internal/app/desktop/windows"
	panelpreview "plume/internal/app/panel/preview"
	"plume/internal/app/shell/appearancehost"
	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/platform/ota"
	"plume/internal/ui/tokens/theme"
)

var _ statewf.SessionActions = (*sessionctl.Controller)(nil)

func (a *app) notifyPopoutWindows() {
	deskwin.NotifyPopoutWindowsWithHost(&a.App, &a.desktop.windows)
}

func (a *app) mainModalState() deskbridge.MainModalState {
	return deskbridge.ResolveMainModalState(&a.App, &a.desktop.bridge)
}

func (a *app) watchMainModalState() deskbridge.MainModalState {
	return deskbridge.WatchMainModalState(&a.App, &a.desktop.bridge)
}

func (a *app) hasModalBackdropOpen() bool {
	return deskbridge.HasModalBackdropOpen(&a.App, &a.desktop.bridge)
}

func (a *app) watchModalBackdropOpen() bool {
	return deskbridge.WatchMainModalState(&a.App, &a.desktop.bridge).HasBackdrop()
}

func (a *app) openFilePreview(path string) {
	panelpreview.OpenFilePreview(&a.App, &a.panels.preview, path)
}

func (a *app) openFilePreviewAtLine(path string, line int) {
	panelpreview.OpenFilePreviewAtLine(&a.App, &a.panels.preview, path, line)
}

// openChatFilePreviewAtLine 专供聊天区文件链接与代码块预览使用：
// 当插件独立页借用右侧面板时，先将面板切换至文件所在项目，保证预览与文件树/Git 处于同一项目作用域。
func (a *app) openChatFilePreviewAtLine(path string, line int) {
	a.followRailPanelToFile(path)
	panelpreview.OpenFilePreviewAtLine(&a.App, &a.panels.preview, path, line)
}

// openChatVideoPreviewAt 将对话内联或全屏视频无缝交接至右侧文件预览面板，在对应项目作用域下从 startPos 继续播放。
func (a *app) openChatVideoPreviewAt(path string, startPos time.Duration, autoplay bool) {
	a.followRailPanelToFile(path)
	panelpreview.OpenFilePreviewAtTime(&a.App, &a.panels.preview, path, startPos, autoplay)
}

func (a *app) openPlanPanel(sid, reqID, title, filePath, md string) {
	turnhost.OpenPlanPanel(&a.App, a.panelCtrl, &a.panels.plan, sid, reqID, title, filePath, md)
}

// markFoxIntroCompletedSync 将 3D 开场与旧欢迎页完成标记同步原子落盘，确保播到一半强退后下次不再重播。
func (a *app) markFoxIntroCompletedSync() {
	if a.Prefs.FoxIntroCompleted() && a.Prefs.OnboardingCompleted() {
		return
	}
	a.Prefs.SetFoxIntroCompleted(true)
	a.Prefs.SetOnboardingCompleted(true)
	if err := a.SavePreferencesSync(); err != nil {
		log.Printf("save fox intro completion warning: %v", err)
	}
}

// prewarmFoxIntro 在打开数据库前提前准备开场资源，缩短首次启动的等待。
func prewarmFoxIntro(prefs state.Preferences) {
	force, skip, hidden := deskonboarding.FoxIntroEnvFlags()
	deskonboarding.PrewarmFoxIntro(deskonboarding.FoxIntroLaunchInput{
		FoxIntroCompleted:   prefs.FoxIntroCompleted,
		OnboardingCompleted: prefs.OnboardingCompleted,
		ForceShowEnv:        force,
		SkipEnv:             skip,
		E2EHiddenEnv:        hidden,
		HasDeepLink:         deskonboarding.HasDeepLinkArg(os.Args[1:]),
		GPUAccelerated:      true,
	})
}

// decideFoxIntro 判断这次启动要不要播放开场，并在开播前落盘完成标记、让首页先以静止状态截图。
func (a *app) decideFoxIntro(pendingDeepLink bool) bool {
	force, skip, hidden := deskonboarding.FoxIntroEnvFlags()
	otaRelaunch := ota.ConsumeRelaunchMarker(filepath.Join(a.DataDir, "ota-cache"), time.Now())
	decision := deskonboarding.DecideFoxIntroLaunch(deskonboarding.FoxIntroLaunchInput{
		FoxIntroCompleted:   a.Prefs.FoxIntroCompleted(),
		OnboardingCompleted: a.Prefs.OnboardingCompleted(),
		ForceShowEnv:        force,
		SkipEnv:             skip,
		E2EHiddenEnv:        hidden,
		HasDeepLink:         pendingDeepLink || deskonboarding.HasDeepLinkArg(os.Args[1:]),
		IsOTARelaunch:       otaRelaunch,
		OpenedAtLogin:       mygo.App.WasOpenedAtLogin(),
		ReduceMotion:        a.isReduceMotionActive(),
		GPUAccelerated:      true,
	})
	if decision.ShouldMarkCompleted {
		// 开播前或因减弱动效跳过时先同步原子落盘，保证中途强退下次直接进首页不再重播。
		a.markFoxIntroCompletedSync()
	}
	if decision.ShouldPlay {
		// 隐藏主窗口首帧先抑制首页像素狐狸与外圈毛玻璃，使截出的首页图与换窗时真窗口外圈同为不透明 WindowBg。
		intro := &a.MainWindow().Intro
		intro.SetFoxSuppressed(true)
		intro.SetOuterOpaque(true)
	}
	return decision.ShouldPlay
}

// abortFoxIntro 在用户点 Dock、托盘、二次拉起、深链或退出时立即结束开场透明层并交回主窗口。
func (a *app) abortFoxIntro(reason string) {
	if a.foxIntro != nil {
		a.foxIntro.Abort(reason)
	}
}

// replayFoxIntro 响应设置页原有的「重看引导」按钮：关闭设置与浮层并重播原生 3D 开场，不再弹出旧玻璃开始页。
// 开场会截取当前首页当画面，主窗口随即隐藏、动画停走，所以必须等设置弹窗完全退场后再开始。
func (a *app) replayFoxIntro() {
	a.CloseSettings()
	mainWin := a.MainWindow()
	mainWin.CloseTransientPopovers()
	mainWin.CmdK.SetOpen(false)
	a.settings.dialog.AfterClosed(func() { a.RT.PostUI(a.playReplayedFoxIntro) })
}

func (a *app) playReplayedFoxIntro() {
	if a.replayFoxIntroHook != nil {
		a.replayFoxIntroHook()
		return
	}
	win := a.mainWin.Load()
	if win == nil {
		return
	}
	a.startFoxIntro(win, true, envTruthyShell(os.Getenv("PLUME_FOX_INTRO_QUIET")))
}

// readSystemReduceMotion 读取系统级「减少动态效果」偏好（不依赖活跃 UI 上下文，供测试注入替换）。
var readSystemReduceMotion = func() bool {
	return mygo.Theme.Preferences().ReduceMotion
}

func (a *app) isReduceMotionActive() bool {
	if a.ReduceMotion() {
		return true
	}
	if a.Prefs.ReduceMotionMode() == "system" {
		return readSystemReduceMotion()
	}
	return false
}

const introOuterVibrancyRestoreDuration = 300 * time.Millisecond

// bindIntroOuterVibrancy 在 3D 开场期间把主窗口外圈暂时锁成不透明 WindowBg（与首页离屏截图完全一致），
// 待透明层淡出完成后用 300ms smoothstep 平滑恢复至正常毛玻璃 WindowTint，避免换窗与恢复期跳色。
func (a *app) bindIntroOuterVibrancy(c *ui.Context, mainWin *state.WindowScope, palRes *theme.Resolver) (ui.Reader[bool], func() s.Color) {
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
		if !rawVibrancy.Peek() || a.isReduceMotionActive() || opaqueMix.Peek() <= 0.001 {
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

// captureFoxIntroSeat 在首页截图完成后读取狐狸座位与羽毛标志的真实位置。
// 截图里的羽毛是灰色的，所以截完才把藏在后面的首页羽毛换成彩色，交接时与开场最后一帧一致。
func (a *app) captureFoxIntroSeat() deskonboarding.FoxIntroSeatSnapshot {
	if cp := a.ActivePane(); cp != nil {
		cp.EnsureComposer().PendingFocus = true
		if cp.Composer.InputHandle.Valid() {
			cp.Composer.InputHandle.Focus()
		}
	}
	ps := a.PaneScopeFor(a.ActivePane())
	if ps == nil || !ps.WelcomeFoxSeatValid {
		return deskonboarding.FoxIntroSeatSnapshot{}
	}
	snap := deskonboarding.FoxIntroSeatSnapshot{
		SeatXPt: ps.WelcomeFoxSeatX,
		SeatYPt: ps.WelcomeFoxSeatY,
		CellPt:  ps.WelcomeFoxCellSize,
		Valid:   true,
	}
	if ps.WelcomeLogoEl.Valid() {
		if b := ps.WelcomeLogoEl.Bounds(); b.W > 0 && b.H > 0 {
			snap.LogoPt = [4]float64{float64(b.X), float64(b.Y), float64(b.W), float64(b.H)}
			snap.Logo = chatrun.WelcomeColorLogo(appearancehost.ResolvedDarkTarget(&a.App))
			a.MainWindow().Intro.SetLogoPainted(true)
		}
	}
	return snap
}

// startFoxIntro 启动 3D 透明浮层开场，并绑定首页像素狐狸抑制、真实落点对齐、落地交接与输入框聚焦。
func (a *app) startFoxIntro(win *mygo.Window, replay, quiet bool) bool {
	if win == nil || a.isReduceMotionActive() {
		return false
	}
	if a.foxIntro == nil {
		a.foxIntro = deskonboarding.NewFoxIntroController()
	}
	mw := a.MainWindow()
	mw.Intro.SetOuterOpaque(true)
	pal := appearancehost.ResolvedThemePalette(&a.App, &a.appearanceHost)
	started := a.foxIntro.Start(deskonboarding.FoxIntroStartOptions{
		MainWindow: win,
		IsDark:     appearancehost.ResolvedDarkTarget(&a.App),
		BlankColor: [3]float32{
			float32(pal.Shell.R) / 255.0,
			float32(pal.Shell.G) / 255.0,
			float32(pal.Shell.B) / 255.0,
		},
		FollowSystemReduceMotion: a.Prefs.ReduceMotionMode() == "system",
		Quiet:                    quiet,
		ForceReplay:              replay,
		CaptureSeat:              a.captureFoxIntroSeat,
		SuppressHomeFox:          mw.Intro.SetFoxSuppressed,
		OnHandoff: func() {
			mw.Intro.SetFoxSuppressed(false)
			if cp := a.ActivePane(); cp != nil {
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

func envTruthyShell(raw string) bool {
	switch raw {
	case "1", "true", "TRUE", "yes", "YES", "on", "ON":
		return true
	default:
		return false
	}
}
