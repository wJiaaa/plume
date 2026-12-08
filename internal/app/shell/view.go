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
	slide                                                                                                                      panelframe.PanelSlideLayout
	geom                                                                                                                       panelframe.PanelHorizontalGeometry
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

	a.scheduleToastFlushEffect(c)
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
	type rootRenderKey struct {
		p   theme.Palette
		loc string
	}
	ui.DynamicOn(func() rootRenderKey {
		p := palRes.Get()
		p.Reduced = false
		return rootRenderKey{p: p, loc: c.Locale()}
	}, func(rk rootRenderKey) {
		p, m := rk.p, locales.In(rk.loc)
		a.buildShellBody(p, m, vs)
		deskoverlays.BuildGlobalOverlays(&a.App, &a.desktop.overlays, p, vs.layoutMemo.Peek().topInsetH)
		deskonboarding.BuildOnboardingLayer(&a.App, &a.desktop.onboarding, &a.onboarding, p)
	})
}

func (a *app) initShellViewState(c *ui.Context, palRes *theme.Resolver, vibrancy ui.Reader[bool]) *shellViewState {
	sidebarDragW, sidebarEdge, panelDragW, panelEdge := ui.NewSignal(float32(0)), ui.NewSignal(false), ui.NewSignal(float32(0)), ui.NewSignal(false)
	winSize, barSig, hasHeaderBar := c.Size(), c.TitleBar(), runtime.GOOS != "darwin"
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
		inExtensions, railPage, railPageID := a.AgentRuntime.SidebarNav.IsExtensions(), a.resolveActiveRailPage(locales.In(c.Locale())), ""
		if railPage != nil {
			railPageID = a.Overlays.ActivePluginRailPage
		}
		topBase, navStartX := kit.MainToolbarHeight, float32(86)
		if hasHeaderBar {
			topBase = kit.NativeHeaderHeight
		}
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
	wasMax := false
	panelMaxAnim := theme.AnimateToOrJump(func() float32 {
		ls := layoutMemo.Get()
		if ls.wantPanelMax {
			wasMax = true
			return 1
		}
		openP, _ := snapSplitProgress(sidebarOpenAnim.Peek(), ls.inlineSidebarOpen)
		if !ls.panelOpen && wasMax && !baseStackedAt(ls, openP) && panelOpenAnim.Get() > panelframe.SplitProgressSnapEps {
			return 1
		}
		wasMax = false
		return 0
	}, slideAnim, func() bool {
		ls := layoutMemo.Get()
		openP, _ := snapSplitProgress(sidebarOpenAnim.Peek(), ls.inlineSidebarOpen)
		return reducedFn() || (!ls.panelOpen && (baseStackedAt(ls, openP) || panelOpenAnim.Peek() <= panelframe.SplitProgressSnapEps))
	})

	geomMemo := ui.NewMemo(func() shellFrameGeom {
		ls := layoutMemo.Get()
		openP, _ := snapSplitProgress(sidebarOpenAnim.Get(), ls.inlineSidebarOpen)
		panelP, _ := snapSplitProgress(panelOpenAnim.Get(), ls.panelOpen)
		maxP, maxMoving := snapSplitProgress(panelMaxAnim.Get(), ls.wantPanelMax)
		fullyMax := ls.wantPanelMax && maxP >= 1 && panelP >= 1
		stacked := baseStackedAt(ls, openP) && !fullyMax
		slide := panelframe.PanelSlideLayout{Open: ls.panelOpen, WantMax: ls.wantPanelMax, PanelProgress: panelP, MaxProgress: maxP, MaxMoving: maxMoving, FullyMaximized: fullyMax, SingleStacked: stacked}
		inlineOpen, curSidebarW, leftInset := inlineMetrics(ls, openP)
		var frameInnerW, stageW, stageH float32
		if ls.winW > 0 {
			frameInnerW = max(float32(1), ls.winW-curSidebarW-leftInset-kit.CardInset-2)
		}
		geom := slide.HorizontalGeometry(frameInnerW, 0, ls.panelW)
		if !fullyMax && ls.winW > 0 {
			stageW = a.computeStageWidth(ls.winW, curSidebarW, geom.BasePanelW, leftInset)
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
			panelTopLeftPad = max(float32(10), titlePadLeft-geom.ChatRemainingW)
		}
		return shellFrameGeom{
			openProgress: openP, inlineOpen: inlineOpen, leftInset: leftInset, curSidebarW: curSidebarW,
			frameInnerW: frameInnerW, stageW: stageW, stageH: stageH, slide: slide, geom: geom,
			chatPadRight: chatPadRight, titlePadLeft: titlePadLeft, panelTopLeftPad: panelTopLeftPad,
		}
	})
	ui.Effect(func() {
		a.watchDomains(kit.DomainLayout, kit.DomainPlugins)
		ls, g := layoutMemo.Get(), geomMemo.Get()
		stageActive := a.RT != nil && a.RT.Plugins != nil && a.RT.Plugins.ActiveStageLayout() != nil
		a.ChatSplit.ColumnSig = [6]float32{ls.winW, ls.sidebarW, g.curSidebarW, ls.panelW, g.geom.CurPanelW, a.stageColumnSigSlot(stageActive)}
		if g.stageW > 0 && !a.Composer.Panes.IsSplit() {
			prevDocked, prevOverlay := a.Overlays.EnvCard.DockedActive, a.Overlays.EnvCard.OverlayOpen
			a.Overlays.EnvCard.SyncStageWidth(g.stageW)
			if a.Overlays.EnvCard.DockedActive != prevDocked || a.Overlays.EnvCard.OverlayOpen != prevOverlay {
				c.Post(func() { a.Signals.Notify(kit.DomainOverlays) })
			}
		}
	})
	return &shellViewState{
		hasHeaderBar: hasHeaderBar, vibrancy: vibrancy, layoutMemo: layoutMemo, geomMemo: geomMemo,
		sidebarDragW: sidebarDragW, sidebarEdge: sidebarEdge, panelDragW: panelDragW, panelEdge: panelEdge,
		sidebarEdgeAlpha: theme.AnimateToOrJump(func() float32 { return boolToFloat32(sidebarEdge.Get()) }, anim.HoverFadeAnimation(), reducedFn),
		panelEdgeAlpha: theme.AnimateToOrJump(func() float32 {
			g := geomMemo.Get()
			return boolToFloat32(panelEdge.Get() && !g.slide.WantMax && g.slide.MaxProgress <= 0.01 && !g.slide.SingleStacked)
		}, anim.HoverFadeAnimation(), reducedFn),
	}
}

func (a *app) buildShellBody(p theme.Palette, m locales.Messages, vs *shellViewState) {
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
			return !ls.inStandalonePage && !g.slide.SingleStacked && a.Panels.PanelOpen && !a.Panels.PanelHeader.Maximized && g.slide.PanelProgress >= 0.99 && g.slide.MaxProgress <= 0.01 && ls.panelW >= 1 && ls.maxPanelW > ls.minPanelW
		}, func() {
			ls, g := vs.layoutMemo.Peek(), vs.geomMemo.Peek()
			panelframe.BuildPanelResizer(&a.App, &a.panels.frame, ls.winW, ls.sidebarW*boolToFloat32(ls.inlineSidebarOpen), ls.panelW, ls.minPanelW, ls.maxPanelW, g.slide.PanelProgress, g.slide.MaxProgress, topInset, vs.panelDragW, vs.panelEdge)
		})
		ui.Show(func() bool { return !vs.layoutMemo.Get().narrowDrawer }, func() {
			sidebarrail.BuildSidebarLive(&a.App, &a.sidebar.rail, p, sidebarrail.SidebarLiveLayout{
				SidebarW:     func() float32 { return vs.layoutMemo.Get().sidebarW },
				OpenProgress: func() float32 { return vs.geomMemo.Get().inlineOpen },
				TopSpacerH:   topInset,
			})
		})
	}
	outerBackdrop := func() {
		if a.buildBackdropLayer != nil {
			ui.Box().Key("backdrop-host-outer").Style(s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0), s.Left(0), s.ZIndex(-1)).IgnoreInput(true).Children(func() {
				ui.Dynamic(func() {
					a.watchDomains(kit.DomainPlugins, kit.DomainSettings, kit.DomainTheme)
					a.buildBackdropLayer(p, "outer")
				})
			})
		}
	}
	framePad := s.Padding(func() s.Edges { return s.Pad(0, kit.CardInset, kit.CardInset, vs.geomMemo.Get().leftInset) })
	buildPanelToggle := func() {
		ui.Show(func() bool { return !vs.layoutMemo.Get().inStandalonePage }, func() {
			ui.DynamicOn(func() [2]float32 {
				ls := vs.layoutMemo.Get()
				if vs.hasHeaderBar {
					return [2]float32{ls.topInsetH + (kit.MainToolbarHeight-28)/2, kit.CardInset + 8}
				}
				return [2]float32{(ls.topInsetH - 28) / 2, ls.panelToggleRight}
			}, func(pos [2]float32) { panelframe.BuildPanelToggle(&a.App, &a.panels.frame, p, pos[0], pos[1]) })
		})
	}
	if vs.hasHeaderBar {
		ui.Column().Key("app-root").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			outerBackdrop()
			type headerKey struct {
				topH, start, end float32
				railID           string
				inExt            bool
			}
			ui.DynamicOn(func() headerKey {
				ls := vs.layoutMemo.Get()
				return headerKey{ls.topInsetH, ls.headerStart, ls.headerEnd, ls.railPageID, ls.inExtensions}
			}, func(hk headerKey) {
				ui.Row().Key("window-header").Style(s.Height(hk.topH), s.NoShrink(true), s.Width(s.Fill), s.Align(s.Center), s.Gap(2), s.Padding(0, hk.end, 0, hk.start)).DragWindow().Children(func() {
					sidebarrail.BuildTopToolbarControlsForPage(&a.App, &a.sidebar.rail, p, true, a.resolvePageToolbarFn(p, m, a.resolveActiveRailPage(m)))
					if runtime.GOOS == "windows" {
						ui.Spacer()
						deskbridge.BuildWindowsCaptionButtons(&a.App, &a.desktop.bridge, p, hk.topH)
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
		ui.DynamicOn(func() [2]float32 { ls := vs.layoutMemo.Get(); return [2]float32{ls.navStartX, ls.topInsetH} }, func(pos [2]float32) {
			sidebarrail.BuildTopToolbarForPage(&a.App, &a.sidebar.rail, p, pos[0], pos[1], true, nil)
		})
		buildPanelToggle()
	})
}

func (a *app) buildMainFrame(p theme.Palette, m locales.Messages, vs *shellViewState, inCardChatTop bool) {
	mainFrame := ui.Row().Key("main-frame").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Stretch), s.Radius(p.RCard), s.BorderWidth(1), s.BorderColor(p.LineFloat), s.Background(p.Shell), s.Overflow(s.Clip))
	mainFrame.DrawOver(func(painter *ui.Painter, r ui.Rect) {
		g, sAlpha, pAlpha := vs.geomMemo.Peek(), vs.sidebarEdgeAlpha.Peek(), vs.panelEdgeAlpha.Peek()
		showSide := sAlpha > 0.005 && g.curSidebarW >= 1
		showPanel := !g.slide.WantMax && g.slide.MaxProgress <= 0.01 && !g.slide.SingleStacked && pAlpha > 0.005 && g.geom.CurPanelW >= 1
		if !showSide && !showPanel {
			return
		}
		maxAlpha := kit.LerpFloat32(0.14, 0.16, p.DarkMix)
		painter.Clip(r, p.RCard, func() {
			if showSide {
				painter.Fill(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: 2, H: r.H - 2}, p.Ink.Alpha(maxAlpha*sAlpha), 0)
			}
			if showPanel {
				painter.Fill(ui.Rect{X: r.X + r.W - 2 - g.geom.CurPanelW, Y: r.Y + 1, W: 2, H: r.H - 2}, p.Ink.Alpha(maxAlpha*pAlpha), 0)
			}
		})
	})
	ui.Watch(func() [4]float32 {
		sA, pA, g := vs.sidebarEdgeAlpha.Get(), vs.panelEdgeAlpha.Get(), vs.geomMemo.Get()
		var sw, pw float32
		if sA > 0.005 {
			sw = g.curSidebarW
		}
		if pA > 0.005 {
			pw = g.geom.CurPanelW
		}
		return [4]float32{sA, pA, sw, pw}
	}, func(_, _ [4]float32) { mainFrame.Repaint() })

	type pageKey struct{ mode, railID string }
	pageMemo := ui.NewMemo(func() pageKey {
		if ls := vs.layoutMemo.Get(); ls.inExtensions {
			return pageKey{mode: "ext"}
		} else if ls.railPageID != "" {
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
				ui.Show(func() bool { return !vs.geomMemo.Get().slide.FullyMaximized }, func() {
					a.buildStageBodySlot(p, func() float32 { return vs.geomMemo.Get().stageW }, func() bool { g := vs.geomMemo.Get(); return !g.slide.SingleStacked && g.slide.MaxProgress > 0 }, func() float32 { return vs.geomMemo.Get().slide.MaxProgress }, func() {
						panelframe.BuildMainStageLayout(&a.App, &a.panels.frame, p, panelframe.MainStageLayout{
							StageH: func() float32 { return vs.geomMemo.Get().stageH }, PanelProgress: func() float32 { return vs.geomMemo.Get().slide.PanelProgress },
							MaxProgress: func() float32 { return vs.geomMemo.Get().slide.MaxProgress }, Stacked: func() bool { return vs.geomMemo.Get().slide.SingleStacked },
							Compact: func() bool { return vs.layoutMemo.Get().narrowDrawer },
						}, func() { a.buildChatStageContent(p, m, inCardChatTop, vs.geomMemo) })
					})
				})
				ui.Show(func() bool { return !vs.geomMemo.Get().slide.SingleStacked }, func() {
					panelframe.BuildPanelLive(&a.App, &a.panels.frame, p, panelframe.PanelLiveLayout{
						InnerPanelW:    func() float32 { return vs.geomMemo.Get().geom.TargetInnerW },
						PanelProgress:  func() float32 { return vs.geomMemo.Get().slide.PanelProgress },
						MaxProgress:    func() float32 { return vs.geomMemo.Get().slide.MaxProgress },
						InCardHeader:   vs.hasHeaderBar,
						Compact:        func() bool { return vs.layoutMemo.Get().narrowDrawer },
						ToggleRightPad: func() float32 { return vs.layoutMemo.Get().panelTogglePad },
					})
				})
			}
		})
	})
}
