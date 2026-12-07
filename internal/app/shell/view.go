// view.go 负责主窗口根视图一次挂载装配，协调活动栏、侧栏、对话主区、插件舞台布局、右侧面板与全局浮层。
package shell

import (
	"runtime"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chattranscript "plume/internal/app/chat/transcript"
	deskbridge "plume/internal/app/desktop/bridge"
	deskonboarding "plume/internal/app/desktop/onboarding"
	deskoverlays "plume/internal/app/desktop/overlays"
	panelframe "plume/internal/app/panel/frame"
	panelskinstudio "plume/internal/app/panel/skinstudio"
	"plume/internal/app/shell/turnhost"
	sidebarrail "plume/internal/app/sidebar/rail"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

type shellLayoutSnap struct {
	winW, winH, sidebarW, maxSidebarW, panelW, minPanelW, maxPanelW, panelToggleRight, panelTogglePad, topInsetH, headerStart, headerEnd, navStartX, collapsedPad float32
	bar                                                                                                                                                           ui.TitleBar
	narrowDrawer, inlineSidebarOpen, panelOpen, wantPanelMax, inExtensions, inStandalonePage                                                                      bool
	railPageID                                                                                                                                                    string
}

type shellFrameGeom struct {
	openProgress, inlineOpen, leftInset, curSidebarW, frameInnerW, stageW, stageH, chatPadRight, titlePadLeft, panelTopLeftPad float32
	slide                                                                                                                      panelSlideLayout
	geom                                                                                                                       panelHorizontalGeometry
}

type shellViewState struct {
	hasHeaderBar                     bool
	vibrancy                         ui.Reader[bool]
	layoutMemo                       *ui.Memo[shellLayoutSnap]
	geomMemo                         *ui.Memo[shellFrameGeom]
	sidebarDragW, panelDragW         *ui.Signal[float32]
	sidebarEdge, panelEdge           *ui.Signal[bool]
	sidebarEdgeAlpha, panelEdgeAlpha ui.Reader[float32]
}

func (a *app) view() {
	c := ui.Current()
	palRes := panelskinstudio.NewThemeResolver(&a.App, &a.panels.skinstudio)

	ui.Effect(func() {
		a.watchDomains(kit.DomainOverlays)
		if !a.Overlays.OnboardingOpen && len(a.PendingToasts) > 0 {
			for _, t := range a.PendingToasts {
				c.AddToast(t)
			}
			a.PendingToasts = a.PendingToasts[:0]
		}
	})
	ui.Effect(func() {
		a.watchDomains(kit.DomainPanel, kit.DomainPlugins)
		panelframe.FlushPendingPanelHeaderActions(&a.App, &a.panels.frame)
	})
	ui.Effect(func() {
		a.watchDomains(kit.DomainOverlays, kit.DomainSettings, kit.DomainPlugins, kit.DomainLayout)
		a.syncPluginUIFrame(palRes.Get())
	})
	a.registerGlobalShortcuts()

	vibrancy := c.Vibrancy()
	rootEl := c.Root().Style(s.Background(func() s.Color { return palRes.Get().WindowOuterColor(vibrancy.Get()) })).ObserveInput(func(ev ui.InputEvent) {
		a.Overlays.ShiftHeld = ev.Mods&ui.Shift != 0
		chattranscript.ObserveSelectionQuoteRootInput(&a.App, ev)
	})
	rootEl.Draw(func(painter *ui.Painter, r ui.Rect) {
		if p := palRes.Peek(); p.BackdropAlpha > kit.ThemeTransitionSnapEpsilon {
			p.DrawWindowBackdrop(painter, r)
		}
	})
	ui.Watch(func() float32 { return palRes.Get().BackdropAlpha }, func(_, _ float32) { rootEl.Repaint() })

	vs := a.initShellViewState(c, palRes, vibrancy)
	ui.Dynamic(func() {
		p, m := palRes.Get(), locales.In(c.Locale())
		a.buildShellBody(p, m, vs)
		deskoverlays.BuildGlobalOverlays(&a.App, &a.desktop.overlays, p, vs.layoutMemo.Peek().topInsetH)
		deskonboarding.BuildOnboardingLayer(&a.App, &a.desktop.onboarding, &a.onboarding, p)
	})
}

func (a *app) initShellViewState(c *ui.Context, palRes *theme.Resolver, vibrancy ui.Reader[bool]) *shellViewState {
	hasHeaderBar := runtime.GOOS != "darwin"
	winSize, barSig := c.Size(), c.TitleBar()
	sidebarDragW, sidebarEdge := ui.NewSignal(float32(0)), ui.NewSignal(false)
	panelDragW, panelEdge := ui.NewSignal(float32(0)), ui.NewSignal(false)
	inlineMetrics := func(ls shellLayoutSnap, openP float32) (inlineOpen, curSideW, leftInset float32) {
		if !ls.narrowDrawer {
			inlineOpen = openP
		}
		return inlineOpen, kit.SplitShellWidth(ls.sidebarW, inlineOpen), kit.CardInset * (1 - inlineOpen)
	}

	layoutMemo := ui.NewMemo(func() shellLayoutSnap {
		a.watchDomains(kit.DomainLayout, kit.DomainSidebar, kit.DomainPanel, kit.DomainPlugins)
		_, _ = sidebarDragW.Get(), panelDragW.Get()
		sz, bar := winSize.Get(), barSig.Get()
		winW, winH := sz.Width, sz.Height
		narrowDrawer := winW > 0 && winW < kit.CompactWindowWidth
		inlineOpen := a.SidebarOpen && !narrowDrawer
		sidebarW, maxSidebarW := sidebarrail.SidebarWidthFor(&a.App, winW)
		panelW, minPanelW, maxPanelW := panelframe.PanelWidthFor(&a.App, winW, sidebarW*boolToFloat32(inlineOpen))
		inExtensions := a.AgentRuntime.SidebarNav.IsExtensions()
		railPage, railPageID := a.resolveActiveRailPage(locales.In(c.Locale())), ""
		if railPage != nil {
			railPageID = a.Overlays.ActivePluginRailPage
		}
		topBase := kit.MainToolbarHeight
		if hasHeaderBar {
			topBase = kit.NativeHeaderHeight
		}
		navStartX := float32(86)
		if bar.Left > 0 {
			navStartX = bar.Left + 10
		}
		return shellLayoutSnap{
			winW: winW, winH: winH, bar: bar, narrowDrawer: narrowDrawer, inlineSidebarOpen: inlineOpen,
			sidebarW: sidebarW, maxSidebarW: maxSidebarW, panelW: panelW, minPanelW: minPanelW, maxPanelW: maxPanelW,
			panelOpen: a.Panels.PanelOpen, wantPanelMax: a.Panels.PanelOpen && a.Panels.PanelHeader.Maximized,
			inExtensions: inExtensions, railPageID: railPageID, inStandalonePage: inExtensions || railPage != nil,
			panelToggleRight: max(kit.CardInset+8, bar.Right+8), panelTogglePad: max(kit.PanelToggleRoom, bar.Right+8+28+6-kit.CardInset),
			topInsetH: max(bar.Height, topBase), headerStart: max(bar.Left, float32(12)), headerEnd: bar.Right,
			navStartX: navStartX, collapsedPad: max(float32(10), navStartX+sidebarrail.TopToolbarWidth+10),
		}
	})

	var prevStandalone, prevNarrow bool
	ui.Effect(func() {
		ls := layoutMemo.Get()
		a.Overlays.LastWinW = ls.winW
		if ls.inStandalonePage && ls.narrowDrawer && (!prevStandalone || !prevNarrow) && a.SidebarOpen {
			a.SidebarOpen = false
			a.Signals.Notify(kit.DomainSidebar, kit.DomainLayout)
		}
		prevStandalone, prevNarrow = ls.inStandalonePage, ls.narrowDrawer
	})

	reducedFn := func() bool { return a.ReduceMotion() || palRes.Get().Reduced }
	slideAnim := ui.Animation{Spring: ui.SpringOptions{Duration: 320 * time.Millisecond, Bounce: 0.06}}
	sidebarOpenAnim := theme.AnimateToOrJump(func() float32 { return boolToFloat32(layoutMemo.Get().inlineSidebarOpen) }, slideAnim, reducedFn)
	panelOpenAnim := theme.AnimateToOrJump(func() float32 { return boolToFloat32(layoutMemo.Get().panelOpen) }, slideAnim, reducedFn)
	baseStackedAt := func(ls shellLayoutSnap, openP float32) bool {
		if ls.inStandalonePage || ls.winW <= 0 {
			return false
		}
		_, curSideW, leftInset := inlineMetrics(ls, openP)
		return panelframe.ShouldStackSinglePanel(&a.App, max(float32(0), ls.winW-curSideW-leftInset-kit.CardInset), max(float32(0), ls.winH-ls.topInsetH-kit.CardInset-2), false)
	}
	panelMaxAnim := theme.AnimateToOrJump(func() float32 { return boolToFloat32(layoutMemo.Get().wantPanelMax) }, slideAnim, func() bool {
		ls := layoutMemo.Get()
		openP, _ := snapSplitProgress(sidebarOpenAnim.Peek(), ls.inlineSidebarOpen)
		return reducedFn() || (!ls.panelOpen && baseStackedAt(ls, openP))
	})

	geomMemo := ui.NewMemo(func() shellFrameGeom {
		ls := layoutMemo.Get()
		openP, _ := snapSplitProgress(sidebarOpenAnim.Get(), ls.inlineSidebarOpen)
		panelP, _ := snapSplitProgress(panelOpenAnim.Get(), ls.panelOpen)
		maxP, maxMoving := snapSplitProgress(panelMaxAnim.Get(), ls.wantPanelMax)
		fullyMax := ls.wantPanelMax && maxP >= 1 && panelP >= 1
		stacked := baseStackedAt(ls, openP) && !fullyMax
		slide := panelSlideLayout{open: ls.panelOpen, wantMax: ls.wantPanelMax, panelProgress: panelP, maxProgress: maxP, maxMoving: maxMoving, fullyMaximized: fullyMax, singleStacked: stacked}
		inlineOpen, curSidebarW, leftInset := inlineMetrics(ls, openP)
		var frameInnerW, stageW, stageH float32
		if ls.winW > 0 {
			frameInnerW = max(float32(1), ls.winW-curSidebarW-leftInset-kit.CardInset-2)
		}
		geom := slide.horizontalGeometry(frameInnerW, 0, ls.panelW)
		if !fullyMax && ls.winW > 0 {
			stageW = a.computeStageWidth(ls.winW, curSidebarW, geom.basePanelW, leftInset)
		}
		if ls.winH > 0 {
			stageH = max(float32(1), ls.winH-ls.topInsetH-kit.CardInset-2)
		}
		chatPadRight, titlePadLeft, panelTopLeftPad := 14+(1-panelP)*(ls.panelTogglePad-14), 10+(1-inlineOpen)*(ls.collapsedPad-10), float32(10)
		if stacked {
			chatPadRight = ls.panelTogglePad
		}
		if fullyMax {
			panelTopLeftPad = titlePadLeft
		} else if maxP > 0 {
			panelTopLeftPad = max(float32(10), titlePadLeft-geom.chatRemainingW)
		}
		return shellFrameGeom{
			openProgress: openP, inlineOpen: inlineOpen, leftInset: leftInset, curSidebarW: curSidebarW,
			frameInnerW: frameInnerW, stageW: stageW, stageH: stageH, slide: slide, geom: geom,
			chatPadRight: chatPadRight, titlePadLeft: titlePadLeft, panelTopLeftPad: panelTopLeftPad,
		}
	})
	return &shellViewState{
		hasHeaderBar: hasHeaderBar, vibrancy: vibrancy, layoutMemo: layoutMemo, geomMemo: geomMemo,
		sidebarDragW: sidebarDragW, sidebarEdge: sidebarEdge, panelDragW: panelDragW, panelEdge: panelEdge,
		sidebarEdgeAlpha: theme.AnimateToOrJump(func() float32 { return boolToFloat32(sidebarEdge.Get()) }, anim.HoverFadeAnimation(), reducedFn),
		panelEdgeAlpha: theme.AnimateToOrJump(func() float32 {
			g := geomMemo.Get()
			return boolToFloat32(panelEdge.Get() && !g.slide.wantMax && g.slide.maxProgress <= 0.01 && !g.slide.singleStacked)
		}, anim.HoverFadeAnimation(), reducedFn),
	}
}

func (a *app) buildShellBody(p theme.Palette, m locales.Messages, vs *shellViewState) {
	buildResizersAndSidebar := func(topInset float32) {
		ui.Dynamic(func() {
			ls, g := vs.layoutMemo.Get(), vs.geomMemo.Get()
			sidebarrail.BuildSidebarResizer(&a.App, ls.winW, ls.sidebarW, ls.maxSidebarW, g.openProgress, topInset, vs.sidebarDragW, vs.sidebarEdge)
			if !ls.inStandalonePage && !g.slide.singleStacked {
				panelframe.BuildPanelResizer(&a.App, &a.panels.frame, ls.winW, ls.sidebarW*boolToFloat32(ls.inlineSidebarOpen), ls.panelW, ls.minPanelW, ls.maxPanelW, g.slide.panelProgress, g.slide.maxProgress, topInset, vs.panelDragW, vs.panelEdge)
			}
		})
		ui.Dynamic(func() {
			if ls, g := vs.layoutMemo.Get(), vs.geomMemo.Get(); !ls.narrowDrawer {
				sidebarrail.BuildSidebar(&a.App, &a.sidebar.rail, p, ls.sidebarW, g.inlineOpen, topInset)
			}
		})
	}
	outerBackdrop := func() {
		if a.buildBackdropLayer != nil {
			ui.Box().Key("backdrop-host-outer").Style(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0), s.ZIndex(-1)).IgnoreInput(true).Children(func() { a.buildBackdropLayer(p, "outer") })
		}
	}
	framePad := s.Padding(func() s.Edges { return s.Pad(0, kit.CardInset, kit.CardInset, vs.geomMemo.Get().leftInset) })
	buildPanelToggle := func() {
		ui.Show(func() bool { return !vs.layoutMemo.Get().inStandalonePage }, func() {
			ui.Dynamic(func() {
				ls := vs.layoutMemo.Get()
				top, right := (ls.topInsetH-28)/2, ls.panelToggleRight
				if vs.hasHeaderBar {
					top, right = ls.topInsetH+(kit.MainToolbarHeight-28)/2, kit.CardInset+8
				}
				panelframe.BuildPanelToggle(&a.App, &a.panels.frame, p, top, right)
			})
		})
	}
	if vs.hasHeaderBar {
		ui.Column().Key("app-root").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			outerBackdrop()
			ui.Dynamic(func() {
				ls := vs.layoutMemo.Get()
				ui.Row().Key("window-header").Style(
					s.Height(ls.topInsetH), s.NoShrink(true), s.Width(s.Fill), s.Align(s.Center), s.Gap(2), s.Padding(0, ls.headerEnd, 0, ls.headerStart),
				).DragWindow().Children(func() {
					sidebarrail.BuildTopToolbarControlsForPage(&a.App, &a.sidebar.rail, p, true, a.resolvePageToolbarFn(p, m, a.resolveActiveRailPage(m)))
					if runtime.GOOS == "windows" {
						ui.Spacer()
						deskbridge.BuildWindowsCaptionButtons(&a.App, &a.desktop.bridge, p, ls.topInsetH)
					}
				})
			})
			ui.Row().Key("shell-body").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Stretch)).Children(func() {
				buildResizersAndSidebar(0)
				ui.Column().Key("workspace-col").Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), framePad).Children(func() { a.buildMainFrame(p, m, vs, true) })
			})
			buildPanelToggle()
		})
		return
	}
	ui.Row().Key("app-root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)).Children(func() {
		outerBackdrop()
		buildResizersAndSidebar(vs.layoutMemo.Peek().topInsetH)
		ui.Column().Key("workspace-col").Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
			a.buildMacTopRow(p, m, vs)
			ui.Column().Key("frame-wrap").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), framePad).Children(func() { a.buildMainFrame(p, m, vs, false) })
		})
		ui.Dynamic(func() {
			ls := vs.layoutMemo.Get()
			sidebarrail.BuildTopToolbarForPage(&a.App, &a.sidebar.rail, p, ls.navStartX, ls.topInsetH, true, nil)
		})
		buildPanelToggle()
	})
}

func (a *app) buildMainFrame(p theme.Palette, m locales.Messages, vs *shellViewState, inCardChatTop bool) {
	mainFrame := ui.Row().Key("main-frame").Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Stretch),
		s.Radius(p.RCard), s.BorderWidth(1), s.BorderColor(p.LineFloat), s.Background(p.Shell), s.Overflow(s.Clip),
	)
	mainFrame.DrawOver(func(painter *ui.Painter, r ui.Rect) {
		g, sAlpha, pAlpha := vs.geomMemo.Peek(), vs.sidebarEdgeAlpha.Peek(), vs.panelEdgeAlpha.Peek()
		showSide := sAlpha > 0.005 && g.curSidebarW >= 1
		showPanel := !g.slide.wantMax && g.slide.maxProgress <= 0.01 && !g.slide.singleStacked && pAlpha > 0.005 && g.geom.curPanelW >= 1
		if !showSide && !showPanel {
			return
		}
		maxAlpha := kit.LerpFloat32(0.14, 0.16, p.DarkMix)
		painter.Clip(r, p.RCard, func() {
			if showSide {
				painter.Fill(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: 2, H: r.H - 2}, p.Ink.Alpha(maxAlpha*sAlpha), 0)
			}
			if showPanel {
				painter.Fill(ui.Rect{X: r.X + r.W - 2 - g.geom.curPanelW, Y: r.Y + 1, W: 2, H: r.H - 2}, p.Ink.Alpha(maxAlpha*pAlpha), 0)
			}
		})
	})
	ui.Watch(func() [2]float32 { return [2]float32{vs.sidebarEdgeAlpha.Get(), vs.panelEdgeAlpha.Get()} }, func(_, _ [2]float32) { mainFrame.Repaint() })

	type pageKey struct{ mode, railID string }
	pageMemo := ui.NewMemo(func() pageKey {
		ls := vs.layoutMemo.Get()
		if ls.inExtensions {
			return pageKey{mode: "ext"}
		}
		if ls.railPageID != "" {
			return pageKey{mode: "rail", railID: ls.railPageID}
		}
		return pageKey{mode: "chat"}
	})
	mainFrame.Children(func() {
		ui.DynamicOn(pageMemo.Get, func(pk pageKey) {
			switch pk.mode {
			case "ext":
				turnhost.BuildExtensionsHubPage(&a.App, &a.turnHost, p)
			case "rail":
				ui.Dynamic(func() {
					if g, rc := vs.geomMemo.Get(), a.resolveActiveRailPage(m); rc != nil {
						ui.Box().Key("plugin-rail-page-"+pk.railID).Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Background(p.Shell)).Children(func() { rc.BuildRailPage(p, m, pk.railID, g.frameInnerW, g.stageH) })
					}
				})
			default:
				ui.Show(func() bool { return !vs.geomMemo.Get().slide.fullyMaximized }, func() {
					a.buildStageBodySlot(p, func() float32 { return vs.geomMemo.Get().stageW }, func() bool { g := vs.geomMemo.Get(); return !g.slide.singleStacked && g.slide.maxProgress > 0 }, func() float32 { return vs.geomMemo.Get().slide.maxProgress }, func() {
						panelframe.BuildMainStageLayout(&a.App, &a.panels.frame, p, panelframe.MainStageLayout{
							StageH:        func() float32 { return vs.geomMemo.Get().stageH },
							PanelProgress: func() float32 { return vs.geomMemo.Get().slide.panelProgress },
							MaxProgress:   func() float32 { return vs.geomMemo.Get().slide.maxProgress },
							Stacked:       func() bool { return vs.geomMemo.Get().slide.singleStacked },
							Compact:       func() bool { return vs.layoutMemo.Get().narrowDrawer },
						}, func() { a.buildChatStageContent(p, m, inCardChatTop, vs.geomMemo) })
					})
				})
				ui.Show(func() bool { return !vs.geomMemo.Get().slide.singleStacked }, func() {
					ui.Dynamic(func() {
						ls, g := vs.layoutMemo.Get(), vs.geomMemo.Get()
						panelframe.BuildPanel(&a.App, &a.panels.frame, p, g.geom.targetInnerW, g.slide.panelProgress, g.slide.maxProgress, vs.hasHeaderBar, ls.narrowDrawer, ls.panelTogglePad)
					})
				})
			}
		})
	})
}

func (a *app) buildChatStageContent(p theme.Palette, m locales.Messages, inCardChatTop bool, geomMemo *ui.Memo[shellFrameGeom]) {
	singleChat := func() {
		if !inCardChatTop {
			chattranscript.BuildChatPane(&a.App, &a.chat.transcript, p)
			return
		}
		ui.Column().Key("chat-col").Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
			showTitleMemo := ui.NewMemo(func() bool {
				a.watchDomains(kit.DomainChat, kit.DomainSidebar, kit.DomainOverlays, kit.DomainPlugins)
				return a.sessions.HasActiveChatTitle()
			})
			ui.Row().Key("chat-top-row").Style(
				s.Height(kit.MainToolbarHeight), s.NoShrink(true), s.Width(s.Fill), s.Align(s.Center), s.Gap(6),
				s.Padding(func() s.Edges { return s.Pad(0, geomMemo.Get().chatPadRight, 0, 10) }),
				s.When(showTitleMemo.Get, s.Of(s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineFloat))),
			).Children(func() {
				ui.Show(showTitleMemo.Get, func() {
					ui.Dynamic(func() {
						a.watchDomains(kit.DomainChat, kit.DomainSidebar, kit.DomainOverlays, kit.DomainPlugins)
						a.Overlays.EnvCard.SyncStageWidth(geomMemo.Peek().stageW)
						a.sessions.BuildChatTitleControl(p)
						ui.Spacer().Style(s.MinWidth(4))
						a.buildMainSessionToolbar(p, m)
					})
				})
			})
			ui.Box().Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() { chattranscript.BuildChatPane(&a.App, &a.chat.transcript, p) })
		})
	}
	stageActiveMemo := ui.NewMemo(func() bool {
		a.watchDomains(kit.DomainLayout, kit.DomainPlugins)
		return a.RT != nil && a.RT.Plugins != nil && a.RT.Plugins.ActiveStageLayout() != nil
	})
	ui.DynamicOn(stageActiveMemo.Get, func(active bool) {
		if active && a.RT != nil && a.RT.Plugins != nil {
			if sl := a.RT.Plugins.ActiveStageLayout(); sl != nil {
				g := geomMemo.Peek()
				a.ChatSplit.StageW = g.stageW
				ok := sl.BuildStageBody(p, g.stageW, g.stageH, a.makeStagePaneRenderer(p, g.chatPadRight))
				a.ChatSplit.StageW = 0
				if ok {
					return
				}
			}
		}
		singleChat()
	})
}
