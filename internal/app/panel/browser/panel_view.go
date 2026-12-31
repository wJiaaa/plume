// panel_view.go 导出原生内置浏览器主面板渲染入口 BuildBrowserPane：
// 承载单行一体化顶栏适配、Chrome Modern 工具栏、重定向循环熔断横幅、持久 WebView 栈、
// 休眠标签自动唤醒占位、单轨起始页、崩溃与加载错误恢复态及安全审批/验证墙提示条。
package browser

import (
	"fmt"
	"runtime"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/browserdata"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// PaneOptions 可选传入外层面板框架提供的响应式显隐与宽高读口，用于窄栏自动收纳与隐藏态静音。
type PaneOptions struct {
	Shown  ui.Reader[bool]
	Width  ui.Reader[float32]
	Height ui.Reader[float32]
}

type browserViewportOverlayKey struct {
	mode                 string // "" | "empty" | "crashed" | "loaderr" | "unopened" | "loading" | "fallback" | "live"
	tabID, fallbackTitle string
	fallbackURL          string
	loadErr, loadErrURL  string
	certHost, certFP     string
	vpPreset             browserdata.ViewportPreset
	vpW, vpH             int
	mountSeq             uint64
}

type browserBarsKey struct {
	tabID       string
	approvalSig string
	certSig     string
	authSig     string
	permSig     string
	wallSig     string
	errText     string
}

// BuildBrowserPane 渲染指定标签引用的原生内置浏览器面板或独立弹出窗正文（须在 MyGo UI 主线程调用）。
func BuildBrowserPane(a *state.App, h *Host, ref statewf.PanelTabRef, opts ...PaneOptions) {
	var opt PaneOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	c := ui.Current()
	r := theme.Reader()
	st := newBrowserPanelState(a, h, ref, opt, c, r)
	st.tab.onStartNewBlank = st.startNewBlankTab

	var unsubLocal func()
	if st.host.WatchLocal != nil && c != nil {
		unsubLocal = st.host.WatchLocal(c, st.refreshFromHost)
	}
	var unsubStartPage func()
	if st.host.StartPage != nil && st.host.StartPage.WatchSettings != nil && c != nil {
		unsubStartPage = st.host.StartPage.WatchSettings(c, func() {
			if st.startPage != nil {
				st.startPage.bumpLocal()
			}
		})
	}
	if st.host.OnVisibilityChange != nil {
		st.host.OnVisibilityChange(st.tab.ID, st.peekShown())
	}

	ui.OnCleanup(func() {
		st.disposed = true
		st.viewportMenuOpen = false
		st.moreMenuOpen = false
		if st.tab != nil {
			st.tab.onStartNewBlank = nil
		}
		if st.startPage != nil {
			st.startPage.resetTransient()
		}
		if unsubLocal != nil {
			unsubLocal()
		}
		if unsubStartPage != nil {
			unsubStartPage()
		}
		if st.host.OnVisibilityChange != nil {
			st.host.OnVisibilityChange(st.tab.ID, false)
		}
		clear(st.wakingTabs)
		if st.authPassSig != nil {
			st.authPassSig.Set("")
		}
		st.ctx = nil
	})

	st.bindVisibilityAndInit(c)
	stateMemo := ui.NewMemo(func() *browserPanelSnap {
		_ = st.panelRev.Get()
		_ = st.localRev.Get()
		return st.samplePanelSnap()
	})
	st.bindShortcuts(stateMemo)
	st.buildRootLayout(c, stateMemo)
}

func (st *browserPanelState) bindVisibilityAndInit(c *ui.Context) {
	firstVisSync := true
	ui.Watch(func() [2]bool {
		vis := st.readShown()
		winActive := true
		if c != nil {
			if c.WindowHidden().Get() {
				vis = false
			}
			winActive = c.WindowActive().Get()
		}
		return [2]bool{vis, vis && winActive}
	}, func(cur, prev [2]bool) {
		if firstVisSync {
			firstVisSync = false
			return
		}
		if st.disposed {
			return
		}
		if cur[0] != prev[0] && st.host.OnVisibilityChange != nil {
			st.host.OnVisibilityChange(st.tab.ID, cur[0])
		}
		st.syncMount(cur[0], cur[1] && st.isFocused())
		if cur[0] && !prev[0] {
			st.ensureDormantActiveTabWakeup()
		}
	})

	// 因为视图构建期内直接写 Signal 会触发 OwnedWrites，所以挂载后经 c.Post 发起 syncMount 与休眠唤醒。
	st.postUI(func() {
		vis := st.peekShown()
		st.syncMount(vis, vis && st.isFocused())
		st.ensureDormantActiveTabWakeup()
	})
}

func (st *browserPanelState) bindShortcuts(stateMemo *ui.Memo[*browserPanelSnap]) {
	mod := ui.Cmd
	if runtime.GOOS != "darwin" {
		mod = ui.Ctrl
	}
	onNewTab := func() {
		if st.disposed || !st.isFocused() || st.isLocked() {
			return
		}
		if st.host.OnNewTab != nil && st.host.OnNewTab(st.tab.ID, st.sessionID()) {
			return
		}
		st.startNewBlankTab()
	}
	onNewWin := func() {
		if st.disposed || !st.isFocused() || st.host.OnNewWindow == nil {
			return
		}
		st.host.OnNewWindow(st.sessionID())
	}
	if st.shownReader != nil {
		ui.Show(st.shownReader.Get, func() {
			ui.Shortcut(mod, ui.KeyT, onNewTab)
			if st.host.OnNewWindow != nil {
				ui.Shortcut(mod|ui.Shift, ui.KeyN, onNewWin)
			}
		})
	} else {
		ui.Shortcut(mod, ui.KeyT, onNewTab)
		if st.host.OnNewWindow != nil {
			ui.Shortcut(mod|ui.Shift, ui.KeyN, onNewWin)
		}
	}

	inspectEscMemo := ui.NewMemo(func() bool {
		_ = st.inspectRev.Get()
		_ = st.overlayRev.Get()
		snap := stateMemo.Get()
		locked := snap.activeTabLock.Locked || (snap.activeTab == nil && snap.agentLock.Locked)
		return !locked && !st.viewportMenuOpen && !st.moreMenuOpen && snap.inspectActive && st.readShown()
	})
	ui.Show(inspectEscMemo.Get, func() {
		ui.Shortcut(0, ui.KeyEscape, func() {
			if st.disposed || st.isLocked() {
				return
			}
			off := false
			st.toggleInspect(&off)
		})
	})
}

func (st *browserPanelState) buildRootLayout(c *ui.Context, stateMemo *ui.Memo[*browserPanelSnap]) {
	r := st.r
	overlayMemo := ui.NewMemo(func() browserViewportOverlayKey {
		return st.computeViewportOverlayKey(stateMemo.Get(), st.readShown())
	})
	activeTabIDMemo := ui.NewMemo(func() string {
		snap := stateMemo.Get()
		if snap.activeTab == nil || snap.crashed || snap.loadErr != "" {
			return ""
		}
		return snap.activeTab.ID
	})
	stackSuppressedMemo := ui.NewMemo(func() bool {
		return !st.readShown() || (c != nil && c.WindowHidden().Get())
	})

	ui.Column().Key(st.kp).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		s.Background(s.Palette.Background),
		s.Overflow(s.Clip),
	).Children(func() {
		if !st.host.InlineHeaderTabs {
			st.buildInnerTabStrip(stateMemo)
		}
		st.buildToolbar(stateMemo)
		st.buildRedirectLoopBanner(r, stateMemo)
		st.buildApprovalAndNoticeBars(stateMemo)

		viewportHost := ui.Box().Key(st.kp+"-viewport-host").Style(
			s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Overflow(s.Clip),
		)
		stageSize := viewportHost.Size()
		viewportHost.Children(func() {
			if st.host.BuildViewportStack != nil {
				st.host.BuildViewportStack(st.tab.ID, stageSize, activeTabIDMemo, stackSuppressedMemo)
			}
			ui.DynamicOn(overlayMemo.Get, func(ok browserViewportOverlayKey) {
				if ok.mode == "" {
					return
				}
				if ok.mode == "live" {
					st.buildFallbackSingleViewport(ok)
					return
				}
				ui.Column().Key(st.kp+"-viewport-overlay-"+ok.mode).Style(
					s.Position(s.Absolute), s.Top(0), s.Left(0), s.Width(s.Fill), s.Height(s.Fill), s.ZIndex(3),
					s.Background(s.Palette.Background),
				).Children(func() {
					if ok.mode == "empty" {
						st.buildEmptyStartView()
						return
					}
					st.buildViewportStateOverlay(ok)
				})
			})
		})
		st.buildBottomActionDock(stateMemo)
	})
}

func (st *browserPanelState) computeViewportOverlayKey(snap *browserPanelSnap, shown bool) browserViewportOverlayKey {
	if snap.activeTab == nil {
		return browserViewportOverlayKey{mode: "empty"}
	}
	if snap.crashed {
		return browserViewportOverlayKey{mode: "crashed", tabID: snap.activeTab.ID}
	}
	if snap.awaitsUserLoad {
		return browserViewportOverlayKey{mode: "unopened", tabID: snap.activeTab.ID, loadErr: snap.loadErr}
	}
	if snap.loadErr != "" {
		certHost, certFP := "", ""
		if snap.certErr != nil {
			certHost = snap.certErr.Host
			certFP = snap.certErr.Fingerprint
		}
		return browserViewportOverlayKey{
			mode: "loaderr", tabID: snap.activeTab.ID,
			loadErr: snap.loadErr, loadErrURL: snap.loadErrURL,
			certHost: certHost, certFP: certFP,
		}
	}
	wvAvail := (st.host.BuildViewportStack != nil || st.host.BuildViewport != nil) &&
		(st.host.WebViewAvailable == nil || st.host.WebViewAvailable())
	if st.host.BuildViewportStack != nil {
		if wvAvail && snap.hasLiveWebView && shown {
			return browserViewportOverlayKey{}
		}
	} else if wvAvail && snap.loaded && shown {
		return browserViewportOverlayKey{
			mode: "live", tabID: snap.activeTab.ID,
			vpPreset: snap.curVP.Preset, vpW: snap.curVP.Width, vpH: snap.curVP.Height,
			mountSeq: snap.mountSeq,
		}
	}
	mode := "fallback"
	if wvAvail && (snap.creating || snap.sleeping || (!snap.loaded && shown)) {
		mode = "loading"
	}
	return browserViewportOverlayKey{
		mode: mode, tabID: snap.activeTab.ID,
		fallbackTitle: snap.activeTab.Title, fallbackURL: snap.activeTab.URL,
	}
}

func (st *browserPanelState) buildRedirectLoopBanner(r ui.Reader[theme.Palette], stateMemo *ui.Memo[*browserPanelSnap]) {
	ui.Show(func() bool { return stateMemo.Get().redirectLoopBlocked }, func() {
		ui.Row().Key(st.kp+"-loop-banner").Style(
			s.Width(s.Fill), s.NoShrink(true),
			s.Margin(theme.Space4, theme.Space10, theme.Space4, theme.Space10),
			s.Padding(theme.Space6, theme.Space10), s.Gap(theme.Space8), s.Align(s.Center),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(
					s.Radius(cur.RSM), s.BorderWidth(0.5),
					s.Background(cur.Card), s.BorderColor(cur.Warning.Alpha(0.45)),
				)
			}),
		).Children(func() {
			ui.Icon(icons.TriangleAlert).Style(s.Width(14), s.Height(14), s.NoShrink(true), s.TextColor(s.Palette.Warning))
			ui.Text(locales.BrowserRedirectLoopNotice).Style(
				s.FontSize(theme.FontCaption), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"),
				s.TextColor(s.Palette.Text),
			)
			action.Button(action.ButtonSpec{
				Key:     st.kp + "-loop-retry",
				Label:   locales.BrowserRedirectLoopRetry,
				Tone:    action.ToneOutline,
				Size:    action.SizeXS,
				OnClick: func() { st.navigate("reload", "") },
			})
		})
	})
}

func (st *browserPanelState) buildEmptyStartView() {
	autoFocus := st.addrFocused
	if autoFocus {
		st.addrFocused = false
	}
	firstEmptyFocus := true
	ui.Watch(st.focusRev.Get, func(_, _ uint64) {
		if firstEmptyFocus {
			firstEmptyFocus = false
			return
		}
		if !st.addrFocused {
			return
		}
		st.addrFocused = false
		st.postUI(func() {
			if st.emptyAddrEl != nil && st.emptyAddrEl.Valid() {
				st.emptyAddrEl.Focus()
			}
		})
	})

	st.startPage.build(st.r, st.ctx, startPageBuildParams{
		PanelKey:   st.kp,
		InitPanelH: float32(st.peekHeight()),
		InputEl:    st.emptyAddrEl,
		AutoFocus:  autoFocus,
		OnSubmit: func(query string) {
			st.consumePendingNewTab()
			st.navigateFromOmnibox(query, true)
		},
	})
}

func (st *browserPanelState) buildFallbackSingleViewport(ok browserViewportOverlayKey) {
	if st.host.BuildViewport == nil {
		return
	}
	r := st.r
	seg := panelSanitizeKey(ok.tabID)
	ui.Column().Key(st.kp+"-wv-stage-"+seg).Style(
		s.Position(s.Absolute), s.Top(0), s.Left(0), s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center),
		s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Sidebar })),
	).Children(func() {
		frame := ui.Column().Key(st.kp + "-wv-frame-" + seg)
		if ok.vpPreset != "" && ok.vpPreset != browserdata.ViewportResponsive && ok.vpW > 0 && ok.vpH > 0 {
			frame.Style(
				s.Width(float32(ok.vpW)), s.Height(float32(ok.vpH)), s.BorderWidth(0.5),
				s.BorderColor(s.Palette.BorderStrong.Alpha(0.75)), s.Overflow(s.Clip),
			)
		} else {
			frame.Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
		}
		frame.Children(func() {
			st.host.BuildViewport(st.tab.ID, ok.tabID)
		})
	})
}

func (st *browserPanelState) buildViewportStateOverlay(ok browserViewportOverlayKey) {
	seg := panelSanitizeKey(ok.tabID)
	if ok.mode == "crashed" {
		ui.Column().Key(st.kp+"-crash-"+seg).Style(
			s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
			s.Justify(s.Center), s.Align(s.Center), s.Gap(theme.Space12), s.Padding(theme.Space24),
		).Children(func() {
			ui.Icon(icons.TriangleAlert).Style(s.Width(24), s.Height(24), s.TextColor(s.Palette.Danger))
			ui.Text(locales.BrowserCrashTitle).Style(
				s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text),
			)
			action.Button(action.ButtonSpec{
				Key:     st.kp + "-crash-reload-" + seg,
				Label:   locales.BrowserCrashReload,
				Icon:    icons.RefreshCw,
				Tone:    action.TonePrimary,
				Size:    action.SizeSM,
				OnClick: st.recoverCrash,
			})
		})
		return
	}
	if ok.mode == "loaderr" {
		ui.Column().Key(st.kp+"-loaderr-"+seg).Style(
			s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
			s.Justify(s.Center), s.Align(s.Center), s.Gap(theme.Space8), s.Padding(theme.Space24),
		).Children(func() {
			ui.Icon(icons.TriangleAlert).Style(s.Width(24), s.Height(24), s.TextColor(s.Palette.Warning))
			if ok.certHost != "" {
				host := ok.certHost
				ui.Text(func() string {
					return locales.BrowserCertErrorTitle(host)
				}).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text))
			} else {
				ui.Text(locales.BrowserLoadErrorTitle).Style(
					s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text),
				)
			}
			detail := ok.loadErr
			if ok.loadErrURL != "" {
				detail = ok.loadErrURL + "\n" + ok.loadErr
			}
			ui.Text(detail).Style(s.FontSize(theme.FontCaption), s.TextColor(s.Palette.TextMuted))
			st.buildLoadErrorActions(ok, seg)
		})
		return
	}

	colKey := st.kp + "-fallback-" + seg
	spec := feedback.EmptySpec{
		Key:      st.kp + "-fallback-empty-" + seg,
		Icon:     icons.Compass,
		Title:    func() string { return ok.fallbackTitle },
		Subtitle: func() string { return ok.fallbackURL + "\n" + locales.BrowserWebViewUnavailable() },
	}
	if ok.mode == "loading" {
		colKey = st.kp + "-loading-stage-" + seg
		spec = feedback.EmptySpec{
			Key:      st.kp + "-loading-empty-" + seg,
			Icon:     icons.Compass,
			Title:    func() string { return panelFirstNonEmpty(ok.fallbackTitle, ok.fallbackURL) },
			Subtitle: locales.CommonLoading,
		}
	}
	if ok.mode == "unopened" {
		colKey = st.kp + "-unopened-stage-" + seg
		spec = st.unopenedTabSpec(ok, seg)
	}
	ui.Column().Key(colKey).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		s.Justify(s.Center), s.Align(s.Center), s.Padding(theme.Space24),
	).Children(func() { feedback.EmptyState(spec) })
}

func (st *browserPanelState) buildApprovalAndNoticeBars(stateMemo *ui.Memo[*browserPanelSnap]) {
	r := st.r
	barsMemo := ui.NewMemo(func() browserBarsKey {
		return computeBrowserBarsKey(stateMemo.Get())
	})
	lineSoft := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })

	ui.DynamicOn(barsMemo.Get, func(bk browserBarsKey) {
		if bk.approvalSig == "" && bk.certSig == "" && bk.authSig == "" && bk.permSig == "" && bk.wallSig == "" && bk.errText == "" {
			return
		}
		snap := stateMemo.Peek()
		st.buildSecurityPromptBars(snap, bk)
		st.buildApprovalRows(snap.approvals, lineSoft)
		st.buildWallNoticeRow(r, snap.wall, lineSoft)
		if bk.errText != "" {
			st.buildErrorBannerRow(bk.errText, lineSoft)
		}
	})
}

func computeBrowserBarsKey(snap *browserPanelSnap) browserBarsKey {
	var ab strings.Builder
	for _, apr := range snap.approvals {
		fmt.Fprintf(&ab, "%s|%s|%s|%t;", apr.ID, apr.Kind, apr.Title, apr.AllowAlways)
	}
	wallSig := ""
	if snap.wall != nil {
		wallSig = string(snap.wall.Wall) + "|" + snap.wall.Provider + "|" + snap.wall.Reason + "|" + snap.wall.Hint
	}
	tabID := ""
	if snap.activeTab != nil {
		tabID = snap.activeTab.ID
	}
	certSig := ""
	if snap.certErr != nil && snap.loadErr == "" {
		certSig = snap.certErr.Host + "|" + snap.certErr.Fingerprint
	}
	authSig := ""
	if snap.authPrompt != nil {
		authSig = fmt.Sprintf("%s|%d|%s|%t", snap.authPrompt.Host, snap.authPrompt.Port, snap.authPrompt.Realm, snap.authPrompt.FailedOnce)
	}
	permSig := ""
	if snap.permPrompt != nil {
		permSig = snap.permPrompt.Origin + "|" + strings.Join(snap.permPrompt.Permissions, ",")
	}
	return browserBarsKey{
		tabID: tabID, approvalSig: ab.String(),
		certSig: certSig, authSig: authSig, permSig: permSig,
		wallSig: wallSig, errText: snap.lastErr,
	}
}

func (st *browserPanelState) buildApprovalRows(approvals []Approval, lineSoft func() s.Color) {
	for _, apr := range approvals {
		item := apr
		seg := panelSanitizeKey(item.ID)
		ui.Row().Key(st.kp+"-apr-"+seg).Style(
			s.Width(s.Fill), s.MinHeight(38), s.NoShrink(true),
			s.Padding(theme.Space6, theme.Space10), s.Gap(theme.Space8), s.Align(s.Center),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(lineSoft),
			s.Background(s.Palette.Warning.Alpha(0.10)),
		).Children(func() {
			ui.Icon(icons.TriangleAlert).Style(s.Width(14), s.Height(14), s.NoShrink(true), s.TextColor(s.Palette.Warning))
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(panelFirstNonEmpty(item.Title, item.Origin)).Style(
					s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text),
					s.SingleLine(true), s.Ellipsis("…"),
				)
				if sub := panelFirstNonEmpty(item.Summary, item.Origin); sub != "" && sub != item.Title {
					ui.Text(sub).Style(
						s.FontSize(theme.FontLabel), s.TextColor(s.Palette.TextMuted),
						s.SingleLine(true), s.Ellipsis("…"),
					)
				}
			})
			action.Button(action.ButtonSpec{
				Key:     st.kp + "-apr-allow-" + seg,
				Label:   locales.ApprovalAllowOnce,
				Tone:    action.TonePrimary,
				Size:    action.SizeXS,
				OnClick: func() { st.resolveApproval(item, true, false) },
			})
			if item.AllowAlways {
				action.Button(action.ButtonSpec{
					Key:     st.kp + "-apr-always-" + seg,
					Label:   locales.ApprovalAllowAlways,
					Tone:    action.ToneOutline,
					Size:    action.SizeXS,
					OnClick: func() { st.resolveApproval(item, true, true) },
				})
			}
			action.Button(action.ButtonSpec{
				Key:     st.kp + "-apr-deny-" + seg,
				Label:   locales.ApprovalDeny,
				Tone:    action.ToneGhost,
				Size:    action.SizeXS,
				OnClick: func() { st.resolveApproval(item, false, false) },
			})
		})
	}
}

func (st *browserPanelState) buildWallNoticeRow(r ui.Reader[theme.Palette], wall *browserdata.WallResult, lineSoft func() s.Color) {
	if wall == nil {
		return
	}
	wallMsg := panelFirstNonEmpty(wall.Hint, wall.Reason, wall.Provider)
	if wallMsg == "" {
		return
	}
	ui.Row().Key(st.kp+"-wall").Style(
		s.Width(s.Fill), s.MinHeight(30), s.NoShrink(true),
		s.Padding(theme.Space4, theme.Space10), s.Gap(theme.Space6), s.Align(s.Center),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(lineSoft),
		s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Sidebar })),
	).Children(func() {
		ui.Icon(icons.Compass).Style(s.Width(13), s.Height(13), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
		ui.Text(wallMsg).Style(
			s.FontSize(theme.FontCaption), s.TextColor(s.Palette.TextMuted),
			s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
		)
	})
}

func (st *browserPanelState) buildErrorBannerRow(errText string, lineSoft func() s.Color) {
	ui.Row().Key(st.kp+"-err").Style(
		s.Width(s.Fill), s.MinHeight(28), s.NoShrink(true),
		s.Padding(theme.Space4, theme.Space10), s.Gap(theme.Space6), s.Align(s.Center),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(lineSoft),
		s.Background(s.Palette.Danger.Alpha(0.10)),
	).Children(func() {
		ui.Text(errText).Style(
			s.FontSize(theme.FontCaption), s.TextColor(s.Palette.Danger),
			s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
		)
		action.IconButton(action.IconSpec{
			Key:        st.kp + "-err-dismiss",
			Icon:       icons.Close,
			Label:      locales.CommonDismissToast,
			Size:       20,
			IconSize:   11,
			NoTooltip:  true,
			ShrinkZero: true,
			OnClick: func() {
				st.lastErr = ""
				st.bumpPanel()
			},
		})
	})
}
