// app_actions.go 在主壳组合根收口跨垂直业务域高频复用的单点编排方法，消除 wire*.go 重复匿名闭包，
// 并以编译期断言守护 sessionctl.Controller 完整满足 state/workflow.SessionActions 契约。
package shell

import (
	"log"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chatrun "plume/internal/app/chat/running"
	deskbridge "plume/internal/app/desktop/bridge"
	deskweb "plume/internal/app/desktop/bridge/web"
	"plume/internal/app/desktop/bridge/web/chromesync"
	panelctrl "plume/internal/app/desktop/bridge/web/panelctrl"
	webtools "plume/internal/app/desktop/bridge/web/tools"
	deskonboarding "plume/internal/app/desktop/onboarding"
	deskwin "plume/internal/app/desktop/windows"
	panelbrowser "plume/internal/app/panel/browser"
	panelframe "plume/internal/app/panel/frame"
	panelpreview "plume/internal/app/panel/preview"
	panelwebpreview "plume/internal/app/panel/webpreview"
	"plume/internal/app/shell/appearancehost"
	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/shell/turnhost"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/infra/platform/ota"
	"plume/internal/ui/tokens/icons"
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

func (a *app) wireWebRuntime() {
	a.webSettingsRev = ui.NewSignal(uint64(0))
	a.webExternal = &deskWebExternalBackend{app: a}
	a.webPanelCtrl = panelctrl.New(panelctrl.Deps{
		PanelCtrl:       a.panelCtrl,
		SessionStore:    a.RT.Data.Store,
		LifeCtx:         a.lifecycleCtx,
		MainWindow:      a.mainWin.Load,
		Spawn:           a.RT.Spawn,
		PostUI:          a.RT.PostUI,
		CallUI:          a.RT.CallUI,
		ActiveSessionID: a.ActiveSessionID,
		ResolveSessionCWD: func(sid string) string {
			return a.resolveSessionCWDSafe(a.lifecycleCtx(), sid)
		},
		IsSessionReadOnly:  a.isSessionReadOnly,
		SendSessionMessage: a.sendNativeWebSessionMessage,
		WriteClipboardPNG:  a.writeClipboardPNG,
		HasWindowFocused:   a.hasAnyWindowFocused,
		ModalBackdrop: func(popout bool) ui.Reader[bool] {
			if popout {
				return ui.NewSignal(false)
			}
			return ui.NewMemo(a.watchModalBackdropOpen)
		},
		NotifyPanelMeta: func() { a.PanelSignals().BumpTabMeta() },
		OpenBrowserTab: func(scope statewf.PanelOwnerKey, background bool) (statewf.PanelTabRef, bool) {
			return a.panelCtrl.Open(panelframe.OpenRequest{
				Kind:       state.PanelBrowser,
				Scope:      scope,
				Title:      locales.In("").BrowserPanelTitle(),
				Icon:       icons.Compass,
				Multiple:   true,
				OpenPanel:  !background,
				Background: background,
			})
		},
		FocusBrowserTab: func(tabID int) bool { return a.panelCtrl.RevealOrFocusTab(tabID) },
		PopoutPanelTab:  func(tabID int) { deskwin.PopoutPanelTab(&a.App, &a.desktop.windows, tabID) },
		OpenBackgroundTab: func(kind state.PanelTabKind, title string, icon *ui.SVG, scope statewf.PanelOwnerKey) {
			_, _ = a.panelCtrl.Open(panelframe.OpenRequest{Kind: kind, Title: title, Icon: icon, Background: true, Scope: scope})
		},
		OnNewBlankTab: func(_ string, _ string) {
			if ref, ok := a.panelCtrl.ActiveTab(); ok && ref.Kind == string(state.PanelBrowser) {
				panelbrowser.OpenNewBlankTab(&a.panels.browser, ref.ID)
			}
		},
	})
	homeDir, _ := os.UserHomeDir()
	a.webTools = webtools.New(webtools.Options{
		DataDir:        a.DataDir,
		HomeDir:        homeDir,
		BrowserLease:   a.webPanelCtrl.BrowserLease,
		PreviewLease:   a.webPanelCtrl.PreviewLease,
		BrowserEnabled: a.webPanelCtrl.BrowserEnabled,
		PreviewEnabled: a.webPanelCtrl.PreviewEnabled,
		ResolveSurfaceID: func(_ string) string {
			if ref, ok := a.panelCtrl.ActiveTab(); ok && ref.Kind == string(state.PanelBrowser) {
				return a.webPanelCtrl.BrowserSurfaceID(ref.ID)
			}
			if ids := a.panelCtrl.MainTabIDsByKind(state.PanelBrowser); len(ids) > 0 {
				return a.webPanelCtrl.BrowserSurfaceID(ids[len(ids)-1])
			}
			return string(state.PanelBrowser)
		},
		ResolveSessionCWD: func(sid string) string {
			return a.resolveSessionCWDSafe(a.lifecycleCtx(), sid)
		},
		OnStopInspectForAgent: a.webPanelCtrl.StopInspectForAgent,
		OnRevealBrowserPanel:  func(sid string) { a.RT.PostUI(func() { a.webPanelCtrl.RevealBrowserPanelPolite(sid) }) },
		OnOpenBrowserSettings: func() { a.RT.PostUI(func() { a.OpenSettings(state.SecBrowser) }) },
		OnBrowserMutated:      func(sid, tabID string) { a.webPanelCtrl.NotifyBrowserPageMeta(sid, tabID) },
		OnPreviewMutated:      func(_, _ string) { a.webPanelCtrl.NotifyPreview() },
		OnPendingChanged:      func(_ string) { a.webPanelCtrl.NotifyLocal() },
	})
	a.webPanelCtrl.SetBrowserEnabled(a.Prefs.PluginEnabled(panelbrowser.PluginID, true))
	a.webPanelCtrl.SetPreviewEnabled(a.Prefs.PluginEnabled(panelwebpreview.PluginID, true))
	a.webTools.SetBrowserEnabled(a.Prefs.PluginEnabled(panelbrowser.PluginID, true))
	a.webTools.SetPreviewEnabled(a.Prefs.PluginEnabled(panelwebpreview.PluginID, true))
	a.wireNativeWebPanelHosts()
}

func (a *app) ensureWebService() *deskweb.Service {
	return a.ensureWebServiceWithDriver(nil)
}

func (a *app) ensureWebServiceWithDriver(drv deskweb.PageDriver) *deskweb.Service {
	if a == nil || a.closing.Load() {
		return nil
	}
	if svc := a.webSvc.Load(); svc != nil {
		return svc
	}
	svc := deskweb.NewService(deskweb.ServiceOptions{
		DataDir:             a.DataDir,
		LifeCtx:             a.lifecycleCtx,
		MainWindow:          a.mainWin.Load,
		PageDriver:          drv,
		HasAnyWindowFocused: a.hasAnyWindowFocused,
		ResolveSessionCWD:   a.SessionCWD,
		ActiveSessionID:     a.ActiveSessionID,
		IsSessionReadOnly:   a.isSessionReadOnly,
		SendSessionMessage:  a.sendNativeWebSessionMessage,
		OpenExternalURL:     a.actions.DefaultOpenExternalURL,
		WriteClipboardImage: a.writeClipboardPNG,
		CallUI:              a.RT.CallUI,
		PostUI:              a.RT.PostUI,
		OnPreviewChange: func(_, _ string) {
			if a.webPanelCtrl != nil {
				a.webPanelCtrl.NotifyPreview()
			}
		},
		OnPreviewPublished: func(_ deskweb.PreviewSnapshot) {
			if a.webPanelCtrl != nil {
				a.webPanelCtrl.NotifyPreview()
			}
		},
		OnPreviewPage: func(_, snapshotID string, ev deskweb.PreviewPageEvent) {
			if a.webPanelCtrl != nil {
				a.webPanelCtrl.NotifyPreviewPage(snapshotID, ev)
			}
		},
		PreviewTheme: func() deskweb.PageTheme {
			if a.webPanelCtrl == nil {
				return deskweb.DefaultPageTheme()
			}
			return a.webPanelCtrl.PageTheme()
		},
		NewCheckWebView: func(opts mygo.WebViewOptions, width, height int) (deskweb.CheckWindow, error) {
			if a.webPanelCtrl == nil {
				return deskweb.CheckWindow{}, deskweb.ErrDriverUnavailable
			}
			return a.webPanelCtrl.NewCheckWindow(opts, width, height)
		},
		OnBrowserChange: func() {
			if a.webPanelCtrl != nil {
				a.webPanelCtrl.NotifyBrowserPageMeta("", "")
			}
		},
		OnBrowserPageMeta: func(sid, tabID string) {
			if a.webPanelCtrl != nil {
				a.webPanelCtrl.NotifyBrowserPageMeta(sid, tabID)
			}
		},
		OnBrowserPopupLogin: func(_, _ string, _ deskweb.PopupLoginResult) {
			if a.webPanelCtrl != nil {
				a.webPanelCtrl.NotifyLocal()
			}
		},
		OnOpenVerificationTab: func(sid string, target deskweb.ResolvedTarget) {
			if a.webPanelCtrl != nil {
				a.webPanelCtrl.OpenVerificationTab(sid, target)
			}
		},
		OnChromeSyncStatus: func(_ chromesync.ChromeSyncStatus) { a.bumpWebSettingsRev() },
	})
	if !a.webSvc.CompareAndSwap(nil, svc) {
		svc.Close()
		return a.webSvc.Load()
	}
	if a.closing.Load() {
		if swapped := a.webSvc.Swap(nil); swapped != nil {
			swapped.Close()
		}
		return nil
	}
	svc.BrowserManager().SetSessionPoolResolver(func(sid string) (string, deskweb.AgentActor) {
		return panelctrl.ResolveBrowserWorkspacePool(a.RT.Data.Store, sid)
	})
	svc.BrowserSettings().SetOnChange(func(_ deskweb.BrowserSettings) {
		if a.webPanelCtrl != nil {
			a.webPanelCtrl.NotifyLocal()
		}
		a.bumpWebSettingsRev()
	})
	if a.webPanelCtrl != nil {
		a.webPanelCtrl.BindService(svc)
	}
	if a.webTools != nil {
		a.webTools.BindService(svc)
	}
	deskweb.BindActiveService(svc)
	a.syncBrowserSearchRunner()
	if reconcile := svc.ReconcileChromeSyncOnStartup(); reconcile != nil && a.RT != nil {
		a.RT.Spawn(func() { _ = reconcile(a.lifecycleCtx()) })
	}
	return svc
}

func (a *app) attachWebRuntimeStore(store *session.Store) func() {
	if a == nil {
		return func() {}
	}
	if prev := a.detachWebStore.Swap(nil); prev != nil && *prev != nil {
		(*prev)()
	}
	a.syncBrowserSearchRunner()
	if store == nil {
		return func() {}
	}
	var unsubbed atomic.Bool
	rawUnsub := store.OnDeleted(func(sessionID string) { a.onWebSessionDeleted(sessionID) })
	unsubOnce := func() {
		if unsubbed.CompareAndSwap(false, true) && rawUnsub != nil {
			rawUnsub()
		}
	}
	var detachFn func()
	detachFn = func() {
		a.detachWebStore.CompareAndSwap(&detachFn, nil)
		unsubOnce()
	}
	a.detachWebStore.Store(&detachFn)
	return detachFn
}

func (a *app) closeWebRuntime() {
	if a == nil {
		return
	}
	if prev := a.detachWebStore.Swap(nil); prev != nil && *prev != nil {
		(*prev)()
	}
	if a.RT != nil && a.RT.Ext != nil && a.RT.Ext.ExtBundle != nil {
		if a.RT.Ext.ExtBundle.SearchEngine != nil {
			a.RT.Ext.ExtBundle.SearchEngine.SetBrowserBackend(nil)
		}
		if a.RT.Ext.ExtBundle.Fetcher != nil {
			a.RT.Ext.ExtBundle.Fetcher.SetBrowserRenderer(nil)
		}
	}
	if a.webPanelCtrl != nil {
		a.webPanelCtrl.Close()
	}
	if svc := a.webSvc.Swap(nil); svc != nil {
		svc.Close()
	}
}

func (a *app) freezeBrowserTabsPersistence() {
	if a == nil {
		return
	}
	if svc := a.webSvc.Load(); svc != nil && svc.BrowserManager() != nil {
		svc.BrowserManager().FlushAndStopTabsPersistence()
	}
}

func (a *app) syncBrowserSearchRunner() {
	if a == nil || a.RT == nil || a.RT.Ext == nil || a.RT.Ext.ExtBundle == nil {
		return
	}
	enabled := a.webPanelCtrl != nil && a.webPanelCtrl.BrowserEnabled()
	svc := a.webSvc.Load()
	if svc == nil || !enabled {
		if a.RT.Ext.ExtBundle.SearchEngine != nil {
			a.RT.Ext.ExtBundle.SearchEngine.SetBrowserBackend(nil)
		}
		if a.RT.Ext.ExtBundle.Fetcher != nil {
			a.RT.Ext.ExtBundle.Fetcher.SetBrowserRenderer(nil)
		}
		if svc != nil {
			svc.SearchRunner().SetEnabled(false)
		}
		return
	}
	runner := svc.SearchRunner()
	runner.SetEnabled(true)
	if a.RT.Ext.ExtBundle.SearchEngine != nil {
		a.RT.Ext.ExtBundle.SearchEngine.SetBrowserBackend(runner)
	}
	if a.RT.Ext.ExtBundle.Fetcher != nil {
		a.RT.Ext.ExtBundle.Fetcher.SetBrowserRenderer(runner)
	}
}
