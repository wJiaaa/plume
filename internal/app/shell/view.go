// view.go 负责主窗口根视图一次挂载装配，协调活动栏、侧栏、对话主区、插件舞台布局、右侧面板与全局浮层。
package shell

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chattools "plume/internal/app/chat/tools"
	deskbridge "plume/internal/app/desktop/bridge"
	deskonboarding "plume/internal/app/desktop/onboarding"
	deskoverlays "plume/internal/app/desktop/overlays"
	deskupdater "plume/internal/app/desktop/updater"
	panelframe "plume/internal/app/panel/frame"
	"plume/internal/app/shell/appearancehost"
	"plume/internal/app/shell/turnhost"
	sidebarrail "plume/internal/app/sidebar/rail"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/prefs"
	"plume/internal/infra/locales"
	collabsubagents "plume/internal/plugin/builtin/collab/subagents"
	webbrowser "plume/internal/plugin/builtin/web/browser"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

type shellLayoutSnap struct {
	winW, winH, sidebarW, maxSidebarW, panelW, minPanelW, maxPanelW float32
	panelToggleRight, panelTogglePad, togglePillPad, chromeEndPad   float32
	topInsetH, collapsedPad                                         float32
	chrome                                                          kit.WindowChrome
	bar                                                             ui.TitleBar
	narrowDrawer, inlineSidebarOpen, panelOpen, wantPanelMax        bool
	inExtensions, inStandalonePage, railPanel                       bool
	railPageID, sessionID                                           string
}

type shellFrameGeom struct {
	openProgress, inlineOpen, leftInset, curSidebarW float32
	frameInnerW, stageW, targetStageW, fullPanelW    float32
	stageH, titlePadLeft                             float32
	panelTopLeftPad                                  float32
	slide                                            panelframe.PanelSlideLayout
	geom                                             panelframe.PanelHorizontalGeometry
}

type shellViewState struct {
	vibrancy                         ui.Reader[bool]
	layoutMemo                       *ui.Memo[shellLayoutSnap]
	geomMemo                         *ui.Memo[shellFrameGeom]
	sidebarDragW, panelDragW         *ui.Signal[float32]
	sidebarEdge, panelEdge           *ui.Signal[bool]
	sidebarEdgeAlpha, panelEdgeAlpha ui.Reader[float32]
	pillWidthAnim, pillPresenceAnim  *ui.Animated
	pillTargetW                      ui.Reader[float32]
	navStartXAnim                    *ui.Animated
	swipeNav                         *anim.SwipeNavController
}

func (vs *shellViewState) stageFrozen() bool {
	g := vs.geomMemo.Get()
	return !g.slide.SingleStacked && g.slide.MaxProgress > 0
}

func (vs *shellViewState) stageW() float32        { return vs.geomMemo.Get().stageW }
func (vs *shellViewState) stageH() float32        { return vs.geomMemo.Get().stageH }
func (vs *shellViewState) panelProgress() float32 { return vs.geomMemo.Get().slide.PanelProgress }
func (vs *shellViewState) maxProgress() float32   { return vs.geomMemo.Get().slide.MaxProgress }

func (vs *shellViewState) stageVeilProgress() float32 {
	if !vs.layoutMemo.Get().panelOpen || vs.singleStacked() {
		return 0
	}
	return vs.maxProgress()
}
func (vs *shellViewState) singleStacked() bool { return vs.geomMemo.Get().slide.SingleStacked }
func (vs *shellViewState) narrowDrawer() bool  { return vs.layoutMemo.Get().narrowDrawer }
func (vs *shellViewState) cornerPillEligible() bool {
	ls, g := vs.layoutMemo.Get(), vs.geomMemo.Get()
	return (!ls.inStandalonePage || ls.railPanel) && !g.slide.SingleStacked && (ls.panelOpen || g.slide.PanelProgress > 0)
}

func (a *app) view() {
	c := ui.Current()
	mainWin := a.MainWindow()
	mainWin.BindOverlaysDomainBridge()
	anim.BindWindowScrollClaim(c)
	palRes := appearancehost.NewThemeResolver(&a.App, &a.appearanceHost)
	a.BindWindowAppearance(palRes)
	theme.BindPointerCursor(ui.NewMemo(func() bool {
		a.Signals.Watch(kit.DomainSettings)
		return a.Prefs.UsePointerCursorEnabled()
	}))

	a.MountPendingToastConsumer(c, nil, &a.PendingToasts, func() bool { return !mainWin.OnboardingOpen })
	firstFlushPanel := true
	ui.Watch(func() [2]uint64 {
		return [2]uint64{a.Signals.Watch(kit.DomainPanel), a.Signals.Watch(kit.DomainPlugins)}
	}, func(_, _ [2]uint64) {
		if firstFlushPanel {
			firstFlushPanel = false
			return
		}
		panelframe.FlushPendingPanelHeaderActions(&a.panels.frame)
	})
	ui.Effect(func() {
		a.watchDomains(kit.DomainOverlays, kit.DomainSettings, kit.DomainPlugins, kit.DomainLayout)
		mainWin.OverlaySignals().WatchAllOverlaySignals()
		a.syncPluginUIFrame()
	})
	a.registerGlobalShortcuts()

	vibrancy := c.Vibrancy()
	rootEl := c.Root().Style(s.Background(func() s.Color { return palRes.Get().WindowOuterColor(vibrancy.Get()) })).ObserveInput(func(ev ui.InputEvent) {
		mainWin.ObserveRootInput(ev, c.Now())
	}).OnFileDrop(a.handleRootFileDrop)
	rootEl.Draw(func(painter *ui.Painter, r ui.Rect) {
		if p := palRes.Peek(); p.BackdropAlpha > kit.ThemeTransitionSnapEpsilon {
			p.DrawWindowBackdrop(painter, r)
		}
	})
	ui.Watch(func() float32 { return palRes.Get().BackdropAlpha }, func(_, _ float32) { rootEl.Repaint() })

	vs := a.initShellViewState(c, palRes, vibrancy)
	vs.swipeNav = a.initMainSwipeNav(c, palRes, vs)
	rootEl.OnScroll(vs.swipeNav.HandleScroll)
	a.buildShellBody(palRes, vs)
	deskoverlays.BuildGlobalOverlaysLive(&a.App, &a.desktop.overlays, func() float32 { return vs.layoutMemo.Get().topInsetH })
	deskonboarding.BuildOnboardingLayer(&a.desktop.onboarding, &a.onboarding)
}

func (a *app) initShellViewState(c *ui.Context, palRes *theme.Resolver, vibrancy ui.Reader[bool]) *shellViewState {
	mainWin := a.MainWindow()
	sidebarDragW, panelDragW := ui.NewSignal(float32(0)), ui.NewSignal(float32(0))
	sidebarEdge, panelEdge := ui.NewSignal(false), ui.NewSignal(false)
	winSize, barSig := c.Size(), c.TitleBar()
	inlineMetrics := func(ls shellLayoutSnap, openP float32) (inlineOpen, curSideW, leftInset float32) {
		if !ls.narrowDrawer {
			inlineOpen = openP
		}
		return inlineOpen, kit.SplitShellWidth(ls.sidebarW, inlineOpen), kit.CardInset * (1 - inlineOpen)
	}

	layoutMemo := ui.NewMemo(func() shellLayoutSnap {
		a.watchDomains(kit.DomainLayout, kit.DomainSidebar, kit.DomainPanel, kit.DomainPlugins, kit.DomainOverlays)
		_, _ = sidebarDragW.Get(), panelDragW.Get()
		sz, bar := winSize.Get(), barSig.Get()
		winW, winH := sz.Width, sz.Height
		narrowDrawer := winW > 0 && winW < kit.CompactWindowWidth
		inlineOpen := a.SidebarOpen && !narrowDrawer
		sidebarW, maxSidebarW := sidebarrail.SidebarWidthFor(&a.App, winW)
		chrome := kit.ResolveWindowChrome(a.platformOS, bar)
		panelW, minPanelW, maxPanelW := panelframe.PanelWidthFor(&a.panels.frame, winW, sidebarW*boolToFloat32(inlineOpen), chrome.RightInset)
		inExtensions, railPageID := a.AgentRuntime.SidebarNav.IsExtensions(), a.actions.ResolveActiveRailPageID()
		chromeEndPad := max(float32(8), chrome.RightInset+8-kit.CardInset)
		panelToggleRight := max(kit.CardInset+8, chrome.RightInset+8)
		togglePillPad := panelToggleRight - kit.CardInset + 36
		panelTogglePad := max(kit.PanelToggleRoom, panelToggleRight-kit.CardInset+34)
		return shellLayoutSnap{
			winW: winW, winH: winH, bar: bar, chrome: chrome, narrowDrawer: narrowDrawer, inlineSidebarOpen: inlineOpen,
			sidebarW: sidebarW, maxSidebarW: maxSidebarW, panelW: panelW, minPanelW: minPanelW, maxPanelW: maxPanelW,
			panelOpen: a.panelCtrl.IsPanelOpen(), wantPanelMax: a.panelCtrl.IsPanelOpen() && a.panelCtrl.IsMaximized(),
			inExtensions: inExtensions, railPageID: railPageID, sessionID: a.PanelSessionID(), inStandalonePage: inExtensions || railPageID != "",
			railPanel:        !inExtensions && a.railPanelFor(railPageID) != "",
			panelToggleRight: panelToggleRight, panelTogglePad: panelTogglePad, togglePillPad: togglePillPad, chromeEndPad: chromeEndPad,
			topInsetH: max(bar.Height, kit.MainToolbarHeight), collapsedPad: max(float32(10), chrome.NavStartX+sidebarrail.TopToolbarWidth+10),
		}
	})

	a.watchRailPanelScope(layoutMemo)
	var prevStandalone, prevNarrow bool
	ui.Watch(func() [4]float32 {
		ls := layoutMemo.Get()
		return [4]float32{ls.winW, boolToFloat32(ls.inStandalonePage), boolToFloat32(ls.narrowDrawer), ls.chrome.RightInset}
	}, func(cur, _ [4]float32) {
		mainWin.LastWinW = cur[0]
		a.lastChromeRight = cur[3]
		inStandalone, narrow := cur[1] > 0.5, cur[2] > 0.5
		if inStandalone && narrow && (!prevStandalone || !prevNarrow) && a.SidebarOpen {
			a.SidebarOpen = false
			c.Post(func() { a.Signals.Notify(kit.DomainSidebar, kit.DomainLayout) })
		}
		prevStandalone, prevNarrow = inStandalone, narrow
	})

	reducedFn := func() bool { return a.ReduceMotion() || palRes.Get().Reduced }
	navStartXAnim := anim.NewNavStartXAnimated(func() float32 { return layoutMemo.Get().chrome.NavStartX }, reducedFn)
	// 临界阻尼弹簧（Bounce=0）确保面板开合滑行全程单调零过冲，与右侧停靠栏交接严格平滑无回弹。
	slideAnim := ui.Animation{Spring: ui.SpringOptions{Duration: 300 * time.Millisecond, Bounce: 0}}
	sidebarOpenAnim := theme.AnimateToOrJump(func() float32 { return boolToFloat32(layoutMemo.Get().inlineSidebarOpen) }, slideAnim, reducedFn)
	initLS := ui.Untrack(layoutMemo.Get)
	panelOpenAnim := ui.NewAnimated(boolToFloat32(initLS.panelOpen), slideAnim)
	type panelOpenWatchKey struct {
		sid  string
		open bool
	}
	lastPanelOpenSID, firstPanelOpenWatch := initLS.sessionID, true
	ui.Watch(func() panelOpenWatchKey {
		ls := layoutMemo.Get()
		return panelOpenWatchKey{sid: ls.sessionID, open: ls.panelOpen}
	}, func(cur, _ panelOpenWatchKey) {
		if firstPanelOpenWatch {
			firstPanelOpenWatch = false
			return
		}
		switched := cur.sid != lastPanelOpenSID
		lastPanelOpenSID = cur.sid
		anim.JumpOrAnimate(panelOpenAnim, boolToFloat32(cur.open), slideAnim, switched || ui.Untrack(reducedFn))
	})
	baseStackedAt := func(ls shellLayoutSnap, openP float32) bool {
		if ls.inStandalonePage || ls.winW <= 0 {
			return false
		}
		_, curSideW, leftInset := inlineMetrics(ls, openP)
		availW := max(float32(0), ls.winW-curSideW-leftInset-kit.CardInset)
		availH := max(float32(0), ls.winH-ls.topInsetH-kit.CardInset-2*kit.MainFrameBorder)
		return panelframe.ShouldStackSinglePanel(&a.App, availW, availH, false, ls.chrome.RightInset)
	}
	wasMax, panelMaxAnim := initLS.wantPanelMax, ui.NewAnimated(boolToFloat32(initLS.wantPanelMax), slideAnim)
	type panelMaxWatchKey struct {
		sid                        string
		wantMax, panelOpen, moving bool
	}
	lastPanelMaxSID, firstPanelMaxWatch := initLS.sessionID, true
	ui.Watch(func() panelMaxWatchKey {
		ls := layoutMemo.Get()
		return panelMaxWatchKey{ls.sessionID, ls.wantPanelMax, ls.panelOpen, !ls.panelOpen && panelOpenAnim.Get() > panelframe.SplitProgressSnapEps}
	}, func(cur, _ panelMaxWatchKey) {
		if firstPanelMaxWatch {
			firstPanelMaxWatch = false
			return
		}
		switched := cur.sid != lastPanelMaxSID
		lastPanelMaxSID = cur.sid
		if switched {
			wasMax = cur.wantMax
			panelMaxAnim.Jump(boolToFloat32(cur.wantMax))
			return
		}
		ls := layoutMemo.Peek()
		openP, _ := snapSplitProgress(sidebarOpenAnim.Peek(), ls.inlineSidebarOpen)
		stacked := baseStackedAt(ls, openP)
		var target float32
		if cur.wantMax {
			wasMax, target = true, 1
		} else if !cur.panelOpen && wasMax && !stacked && cur.moving {
			target = 1
		} else {
			wasMax, target = false, 0
		}
		instant := ui.Untrack(reducedFn) || (!cur.panelOpen && (stacked || panelOpenAnim.Peek() <= panelframe.SplitProgressSnapEps))
		anim.JumpOrAnimate(panelMaxAnim, target, slideAnim, instant)
	})

	geomMemo := ui.NewMemo(func() shellFrameGeom {
		ls := layoutMemo.Get()
		openP, _ := snapSplitProgress(sidebarOpenAnim.Get(), ls.inlineSidebarOpen)
		panelP, _ := snapSplitProgress(panelOpenAnim.Get(), ls.panelOpen)
		maxP, maxMoving := snapSplitProgress(panelMaxAnim.Get(), ls.wantPanelMax)
		fullyMax, stacked := ls.wantPanelMax && maxP >= 1 && panelP >= 1, baseStackedAt(ls, openP)
		slide := panelframe.PanelSlideLayout{
			Open: ls.panelOpen, WantMax: ls.wantPanelMax, PanelProgress: panelP,
			MaxProgress: maxP, MaxMoving: maxMoving, FullyMaximized: fullyMax, SingleStacked: stacked,
		}
		inlineOpen, curSidebarW, leftInset := inlineMetrics(ls, openP)
		frameBorders := 2 * kit.MainFrameBorder
		var frameInnerW, topRowFullW, stageW, targetStageW, fullPanelW, stageH float32
		if ls.winW > 0 {
			topRowFullW = max(float32(0), ls.winW-curSidebarW-kit.CardInset)
			frameInnerW = max(float32(1), topRowFullW-leftInset-frameBorders)
		}
		geom := slide.HorizontalGeometry(frameInnerW, topRowFullW, ls.panelW)
		if ls.winW > 0 {
			stageW = a.computeStageWidth(ls.winW, curSidebarW, geom.BasePanelW, leftInset)
			// 终态目标舞台宽仅由目标开关态与窗宽/拖拽宽决定，不随 panelOpenAnim/sidebarOpenAnim 中间帧波动，
			// 使右侧停靠栏资格（canDock）在点击 ◧ 首帧即锁定终态，彻底消除滑行半路翻阈值与双弹簧对撞。
			_, targetSideW, targetLeftInset := inlineMetrics(ls, boolToFloat32(ls.inlineSidebarOpen))
			targetTopFullW := max(float32(0), ls.winW-targetSideW-kit.CardInset)
			targetFrameInnerW := max(float32(1), targetTopFullW-targetLeftInset-frameBorders)
			targetStacked := baseStackedAt(ls, boolToFloat32(ls.inlineSidebarOpen))
			targetSlide := panelframe.PanelSlideLayout{
				Open:           ls.panelOpen,
				WantMax:        ls.wantPanelMax,
				PanelProgress:  boolToFloat32(ls.panelOpen),
				MaxProgress:    boolToFloat32(ls.wantPanelMax),
				FullyMaximized: ls.wantPanelMax,
				SingleStacked:  targetStacked,
			}
			targetGeom := targetSlide.HorizontalGeometry(targetFrameInnerW, targetTopFullW, ls.panelW)
			targetStageW = a.computeStageWidth(ls.winW, targetSideW, targetGeom.BasePanelW, targetLeftInset)
			openRefSlide := panelframe.PanelSlideLayout{Open: true, PanelProgress: 1, SingleStacked: stacked}
			fullPanelW = openRefSlide.HorizontalGeometry(frameInnerW, topRowFullW, ls.panelW).BasePanelW
		}
		if ls.winH > 0 {
			stageH = max(float32(1), ls.winH-ls.topInsetH-kit.CardInset-frameBorders)
		}
		titlePadLeft, panelTopLeftPad := float32(10), float32(10)
		// 因为侧栏宽 curSidebarW 已吸附到整像素，若直接叠加未取整左边距会产生 1px 颤动，
		// 所以先用同一进度算出标题绝对 X 并取整，再减去已取整起点得到左边距。
		curNavStartX := navStartXAnim.Get()
		curCollapsedPad := max(float32(10), curNavStartX+sidebarrail.TopToolbarWidth+10)
		titleAbsX := float32(math.Round(float64(ls.sidebarW*inlineOpen + 10 + (1-inlineOpen)*(curCollapsedPad-10))))
		if inlineOpen < 1 {
			titlePadLeft = max(float32(0), titleAbsX-curSidebarW)
		} else {
			titleAbsX = curSidebarW + 10
		}
		if maxP > 0 {
			panelAbsX := curSidebarW + geom.TopRowRemainingW
			panelTopLeftPad = max(float32(10), float32(math.Round(float64(titleAbsX-panelAbsX))))
		}
		return shellFrameGeom{
			openProgress: openP, inlineOpen: inlineOpen, leftInset: leftInset, curSidebarW: curSidebarW,
			frameInnerW: frameInnerW, stageW: stageW, targetStageW: targetStageW, fullPanelW: fullPanelW, stageH: stageH, slide: slide, geom: geom,
			titlePadLeft: titlePadLeft, panelTopLeftPad: panelTopLeftPad,
		}
	})
	firstGeomSync := true
	type geomSyncKey struct {
		colSig        [6]float32
		stageW        float32
		targetStageW  float32
		basePanelW    float32
		fullPanelW    float32
		panelProgress float32
		stageH        float32
		panelOpen     bool
		handoverOn    bool
	}
	ui.Watch(func() geomSyncKey {
		a.watchDomains(kit.DomainLayout, kit.DomainPlugins)
		ls, g := layoutMemo.Get(), geomMemo.Get()
		stageActive := a.IsSplitStageActive()
		return geomSyncKey{
			colSig:        [6]float32{ls.winW, ls.sidebarW, g.curSidebarW, ls.panelW, g.geom.CurPanelW, a.stageColumnSigSlot(stageActive)},
			stageW:        g.stageW,
			targetStageW:  g.targetStageW,
			basePanelW:    g.geom.BasePanelW,
			fullPanelW:    g.fullPanelW,
			panelProgress: g.slide.PanelProgress,
			stageH:        g.stageH,
			panelOpen:     ls.panelOpen,
			handoverOn:    !g.slide.SingleStacked && !g.slide.FullyMaximized && !ls.inStandalonePage,
		}
	}, func(cur, _ geomSyncKey) {
		a.ChatSplit.ColumnSig = cur.colSig
		if cur.stageW > 0 && !a.Composer.Panes.IsSplit() {
			a.ChatSplit.StageW = cur.stageW
			if cur.stageH > 0 {
				a.ChatSplit.StageH = cur.stageH
			}
			judgeW := cur.targetStageW
			if judgeW <= 0 {
				judgeW = cur.stageW
			}
			ho := pane.PanelHandoverState{
				TargetStageW:  judgeW,
				CurPanelW:     cur.basePanelW,
				TargetPanelW:  cur.fullPanelW,
				PanelProgress: cur.panelProgress,
				PanelOpen:     cur.panelOpen,
				Active:        cur.handoverOn,
			}
			prevDocked, prevOverlay := mainWin.EnvCard.DockedActive, mainWin.EnvCard.OverlayOpen
			if firstGeomSync {
				if p := a.Composer.Panes.Primary; p != nil {
					p.StageW = cur.stageW
					if cur.stageH > 0 {
						p.StageH = cur.stageH
					}
					if p.PanelHandoverSig == nil {
						p.PanelHandoverSig = ui.NewSignal(ho)
					} else {
						p.SetPanelHandover(ho)
					}
				}
				if _, changed := mainWin.EnvCard.SyncStageWidthQuiet(judgeW); changed {
					c.Post(mainWin.EnvCard.Touch)
				}
			} else {
				if p := a.PrimaryPane(); p != nil {
					p.SetStageW(cur.stageW)
					p.SetPanelHandover(ho)
					if cur.stageH > 0 {
						p.StageH = cur.stageH
					}
				}
				mainWin.EnvCard.SyncStageWidth(judgeW)
			}
			if mainWin.EnvCard.DockedActive != prevDocked || mainWin.EnvCard.OverlayOpen != prevOverlay {
				c.Post(func() { a.Signals.Notify(kit.DomainOverlays) })
			}
		}
		firstGeomSync = false
	})
	type pillWatchKey struct {
		has     bool
		status  state.UpdateStatus
		targetW float32
	}
	// cubic EaseInOut 峰值斜率偏陡（180ms 下中段单帧约 24.5%），改用平滑 smoothstep（峰值斜率 1.5）确保单帧位移 <= 24%。
	pillAnim := ui.Animation{Duration: 180 * time.Millisecond, Ease: func(t float32) float32 { return t * t * (3 - 2*t) }}
	pillKeyMemo := ui.NewMemo(func() pillWatchKey {
		a.watchDomains(kit.DomainOverlays)
		_ = c.Locale()
		has := deskupdater.HasHeaderUpdatePill(&a.App)
		w := deskupdater.MeasureHeaderUpdatePillWidth(&a.App, c)
		return pillWatchKey{has: has, status: a.HostRuntime.Upd.Status, targetW: w}
	})
	initPill := ui.Untrack(pillKeyMemo.Get)
	pillWidthAnim := ui.NewAnimated(initPill.targetW, pillAnim)
	pillPresenceAnim := ui.NewAnimated(boolToFloat32(initPill.has), pillAnim)
	firstPillWatch := true
	ui.Watch(pillKeyMemo.Get, func(cur, prev pillWatchKey) {
		if firstPillWatch {
			firstPillWatch = false
			return
		}
		if cur == prev {
			return
		}
		instant := ui.Untrack(reducedFn)
		anim.JumpOrAnimate(pillWidthAnim, cur.targetW, pillAnim, instant)
		anim.JumpOrAnimate(pillPresenceAnim, boolToFloat32(cur.has), pillAnim, instant)
	})
	pillTargetW := ui.NewMemo(func() float32 { return pillKeyMemo.Get().targetW })

	return &shellViewState{
		vibrancy: vibrancy, layoutMemo: layoutMemo, geomMemo: geomMemo,
		sidebarDragW: sidebarDragW, sidebarEdge: sidebarEdge, panelDragW: panelDragW, panelEdge: panelEdge,
		sidebarEdgeAlpha: theme.AnimateToOrJump(func() float32 { return boolToFloat32(sidebarEdge.Get()) }, anim.HoverFadeAnimation(), reducedFn),
		panelEdgeAlpha: theme.AnimateToOrJump(func() float32 {
			g := geomMemo.Get()
			return boolToFloat32(panelEdge.Get() && !g.slide.WantMax && g.slide.MaxProgress <= 0.01 && !g.slide.SingleStacked)
		}, anim.HoverFadeAnimation(), reducedFn),
		pillWidthAnim: pillWidthAnim, pillPresenceAnim: pillPresenceAnim, pillTargetW: pillTargetW,
		navStartXAnim: navStartXAnim,
	}
}

func (a *app) buildShellBody(palRes ui.Reader[theme.Palette], vs *shellViewState) {
	buildResizersAndSidebar := func(topInset float32) {
		ui.Show(func() bool {
			ls, g := vs.layoutMemo.Get(), vs.geomMemo.Get()
			return !ls.narrowDrawer && a.SidebarOpen && g.openProgress >= 0.99
		}, func() {
			ls, g := vs.layoutMemo.Peek(), vs.geomMemo.Peek()
			sidebarrail.BuildSidebarResizer(&a.App, ls.winW, ls.sidebarW, ls.maxSidebarW, g.openProgress, topInset, vs.sidebarDragW, vs.sidebarEdge)
		})
		ui.Show(func() bool {
			ls, g := vs.layoutMemo.Get(), vs.geomMemo.Get()
			return (!ls.inStandalonePage || ls.railPanel) && !g.slide.SingleStacked &&
				a.panelCtrl.IsPanelOpen() && !a.panelCtrl.IsMaximized() &&
				g.slide.PanelProgress >= 0.99 && g.slide.MaxProgress <= 0.01 &&
				ls.panelW >= 1 && ls.maxPanelW > ls.minPanelW
		}, func() {
			ls, g := vs.layoutMemo.Peek(), vs.geomMemo.Peek()
			panelframe.BuildPanelResizer(
				&a.panels.frame, ls.winW, ls.sidebarW*boolToFloat32(ls.inlineSidebarOpen),
				ls.panelW, ls.minPanelW, ls.maxPanelW, g.slide.PanelProgress, g.slide.MaxProgress,
				topInset, ls.chrome.RightInset, vs.panelDragW, vs.panelEdge,
			)
		})
		ui.Show(func() bool { return !vs.layoutMemo.Get().narrowDrawer }, func() {
			sidebarrail.BuildSidebarLive(&a.App, &a.sidebar.rail, sidebarrail.SidebarLiveLayout{
				SidebarW:     func() float32 { return vs.layoutMemo.Get().sidebarW },
				OpenProgress: func() float32 { return vs.geomMemo.Get().inlineOpen }, TopSpacerH: topInset,
			})
		})
	}
	outerBackdrop := func() {
		ui.Box().Key("backdrop-host-outer").Style(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0), s.ZIndex(-1)).IgnoreInput(true).Children(func() {
			appearancehost.BuildBackdropLayer(&a.App, &a.appearanceHost, "outer")
		})
	}
	framePad := s.Padding(func() s.Edges { return s.Pad(0, kit.CardInset, kit.CardInset, vs.geomMemo.Get().leftInset) })
	buildPanelToggle := func() {
		ui.Show(func() bool { return !vs.layoutMemo.Get().inStandalonePage || vs.layoutMemo.Get().railPanel }, func() {
			ui.DynamicOn(func() [2]float32 {
				ls := vs.layoutMemo.Get()
				return [2]float32{(ls.topInsetH - 28) / 2, ls.panelToggleRight}
			}, func(pos [2]float32) { panelframe.BuildPanelToggle(&a.panels.frame, pos[0], pos[1]) })
		})
	}
	ui.Row().Key("app-root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
		outerBackdrop()
		buildResizersAndSidebar(vs.layoutMemo.Peek().topInsetH)
		ui.Column().Key("workspace-col").Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
			a.buildMainTopRow(palRes, vs)
			ui.Column().Key("frame-wrap").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), framePad).Children(func() { a.buildMainFrame(palRes, vs) })
		})
		sidebarrail.BuildTopToolbarForPageLive(&a.App, &a.sidebar.rail, vs.navStartXAnim.Get, func() float32 { return vs.layoutMemo.Get().topInsetH }, true, nil)
		buildPanelToggle()
		ui.Show(func() bool { return vs.layoutMemo.Get().chrome.CustomButtons }, func() {
			ui.DynamicOn(func() float32 { return vs.layoutMemo.Get().topInsetH }, func(topH float32) {
				ui.Box().Key("win-caption-host").Style(
					s.Position(s.Absolute), s.Top(0), s.Right(0), s.Height(topH), s.ZIndex(30),
				).Children(func() {
					deskbridge.BuildWindowsCaptionButtons(&a.App, &a.desktop.bridge, topH)
				})
			})
		})
	})
}

func (a *app) watchHeaderUpdatePopoverAnchor(vs *shellViewState) {
	first := true
	ui.Watch(func() [5]float32 {
		ls, g := vs.layoutMemo.Get(), vs.geomMemo.Get()
		return [5]float32{boolToFloat32(ls.panelOpen), boolToFloat32(ls.wantPanelMax), ls.panelW, boolToFloat32(g.slide.SingleStacked), boolToFloat32(ls.inStandalonePage)}
	}, func(_, _ [5]float32) {
		if !first {
			deskupdater.CloseHeaderUpdatePopover(&a.App)
		}
		first = false
	})
}

func (a *app) buildMainFrame(palRes ui.Reader[theme.Palette], vs *shellViewState) {
	mainFrame := ui.Row().Key("main-frame").Ref(&a.mainFrameHandle).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Stretch), s.BorderWidth(kit.MainFrameBorder), s.Overflow(s.Clip),
		theme.StyleOf(palRes, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RCard), s.BorderColor(cur.LineFloat.Alpha(0.75)), s.Background(cur.Shell))
		}),
	)
	mainFrame.DrawOver(func(painter *ui.Painter, r ui.Rect) {
		g, sAlpha, pAlpha := vs.geomMemo.Peek(), vs.sidebarEdgeAlpha.Peek(), vs.panelEdgeAlpha.Peek()
		showSide := sAlpha > 0.005 && g.curSidebarW >= 1
		showPanel := !g.slide.WantMax && g.slide.MaxProgress <= 0.01 && !g.slide.SingleStacked && pAlpha > 0.005 && g.geom.CurPanelW >= 1
		if !showSide && !showPanel {
			return
		}
		cur := palRes.Peek()
		maxAlpha := kit.LerpFloat32(0.14, 0.16, cur.DarkMix)
		painter.Clip(r, cur.RCard, func() {
			if showSide {
				painter.Fill(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: 2, H: r.H - 2}, cur.Ink.Alpha(maxAlpha*sAlpha), 0)
			}
			if showPanel {
				painter.Fill(ui.Rect{X: r.X + r.W - 2 - g.geom.CurPanelW, Y: r.Y + 1, W: 2, H: r.H - 2}, cur.Ink.Alpha(maxAlpha*pAlpha), 0)
			}
		})
	})
	theme.RepaintOn(mainFrame, palRes)
	ui.Watch(func() [4]float32 {
		sA, pA, g := vs.sidebarEdgeAlpha.Get(), vs.panelEdgeAlpha.Get(), vs.geomMemo.Get()
		return [4]float32{sA, pA, g.curSidebarW * boolToFloat32(sA > 0.005), g.geom.CurPanelW * boolToFloat32(pA > 0.005)}
	}, func(_, _ [4]float32) { mainFrame.Repaint() })

	pageMemo := ui.NewMemo(func() mainPageKey {
		ls := vs.layoutMemo.Get()
		if ls.inExtensions {
			return mainPageKey{mode: "ext"}
		}
		if ls.railPageID != "" {
			return mainPageKey{mode: "rail", railID: ls.railPageID}
		}
		return mainPageKey{mode: "chat"}
	})
	pageReveal := motion.NewContentReveal(motion.RevealContent)
	firstPage := true
	ui.Watch(pageMemo.Get, func(next, prev mainPageKey) {
		if firstPage || next == prev {
			firstPage = false
			return
		}
		// 仅对原生插件独立页（如拉取请求/画廊/拍档）触发柔和入场微升；
		// 切回对话/欢迎页严守首帧输入框零垂直跳变契约，插件市场与 WebView 页各自托管过渡，均直接归零。
		if next.mode != "rail" || a.extUI == nil || !a.extUI.IsNativeRailPage(next.railID) {
			pageReveal.Reset()
			return
		}
		pageReveal.Trigger(1, a.ReduceMotion())
	})
	activeTSXPageMemo, stageMemo := a.buildTSXRailStageMemos(pageMemo)
	mainFrame.Children(func() {
		ui.Row().Key("main-stage-reveal-host").Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0), s.Justify(s.End), pageReveal.Attr()).Children(func() {
			a.buildTSXRailKeepAliveHost(palRes, vs, activeTSXPageMemo)
			ui.DynamicOn(stageMemo.Get, func(pk mainPageKey) {
				switch pk.mode {
				case "tsx-rail":
					a.buildRailBorrowedPanel(vs)
				case "ext":
					turnhost.BuildExtensionsHubPage(&a.App, &a.turnHost)
				case "rail":
					a.buildRailPage(palRes, vs, pk.railID)
				default:
					a.buildStageBodySlot(palRes, vs.stageW, vs.stageFrozen, vs.stageVeilProgress, func() {
						panelframe.BuildMainStageLayout(&a.App, &a.panels.frame, panelframe.MainStageLayout{
							StageH: vs.stageH, PanelProgress: vs.panelProgress, MaxProgress: vs.maxProgress,
							Stacked: vs.singleStacked, Compact: vs.narrowDrawer,
						}, func() {
							a.buildChatStageContent(palRes, vs.geomMemo)
							a.buildMainSwipeNavOverlay(vs)
						})
					})
					ui.Show(func() bool { return !vs.singleStacked() }, func() {
						panelframe.BuildPanelLive(&a.panels.frame, panelframe.PanelLiveLayout{
							InnerPanelW:   func() float32 { return vs.geomMemo.Get().geom.TargetInnerW },
							PanelProgress: vs.panelProgress, MaxProgress: vs.maxProgress,
							Compact:        vs.narrowDrawer,
							ToggleRightPad: func() float32 { return vs.layoutMemo.Get().panelTogglePad },
						})
					})
				}
			})
		})
		ui.Show(func() bool { return pageMemo.Get().mode != "chat" }, func() {
			ui.Row().Key("non-chat-approval-float").Style(
				s.Position(s.Absolute), s.Left(16), s.Right(16), s.Bottom(16), s.ZIndex(35), s.Justify(s.Center),
			).PassThrough(true).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.MaxWidth(680)).PassThrough(true).Children(func() {
					chattools.BuildNonChatApprovalBanner(&a.App, &a.chat.tools)
				})
			})
		})
	})
}

func (a *app) panelTabMeta(tabID int, kind string, m locales.Messages) (stateplugins.PanelTabMeta, bool) {
	if a == nil {
		return stateplugins.PanelTabMeta{}, false
	}
	if kind == prefs.CanonicalPanelKindSubagents && a.actions.IsPluginEnabled(collabsubagents.PluginID) {
		return turnhost.SubagentPanelTabMeta(&a.App, a.panelCtrl, a.panels.subagentTabs, tabID, m), true
	}
	if a.web != nil && kind == a.web.PanelSurfaceID(webbrowser.PluginID, webbrowser.PanelSlotID) && a.actions.IsPluginEnabled(webbrowser.PluginID) {
		return a.web.BrowserPanelTabMeta(tabID, m), true
	}
	if a.extUI != nil {
		return a.extUI.PanelTabMeta(tabID, kind, m)
	}
	return stateplugins.PanelTabMeta{}, false
}

func (a *app) snapshotWorkspacePanelState(sessionID string) turnhost.WorkspacePanelStateSnapshot {
	if a == nil {
		return turnhost.WorkspacePanelStateSnapshot{}
	}
	return turnhost.SnapshotWorkspacePanelState(sessionID, turnhost.PanelSnapshotHosts{
		Frame: a.panelCtrl, Files: &a.panels.files, Git: &a.panels.git, Preview: &a.panels.preview, Terminal: &a.panels.terminal, Windows: &a.desktop.windows,
	})
}
