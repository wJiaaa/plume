// view.go 负责主窗口根视图装配，协调活动栏、侧栏、对话主区、插件舞台布局、右侧面板与全局浮层。
package shell

import (
	"runtime"
	"time"

	"github.com/egoist/mygo/ui"

	chattranscript "plume/internal/app/chat/transcript"
	deskbridge "plume/internal/app/desktop/bridge"
	deskonboarding "plume/internal/app/desktop/onboarding"
	deskoverlays "plume/internal/app/desktop/overlays"
	panelframe "plume/internal/app/panel/frame"
	"plume/internal/app/shell/turnhost"
	sidebarrail "plume/internal/app/sidebar/rail"
	"plume/internal/app/state/anim"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
)

func (a *app) view(c *ui.Context) {
	a.ResetVisibleChildPanes()
	panelframe.FlushPendingPanelHeaderActions(&a.App, &a.panels.frame, c)

	// 把后台或事件里排队的 Toast 冲进 MyGo 原生 Toast 管理器；首次欢迎引导期间暂缓展示后台告警 Toast。
	if !a.Overlays.OnboardingOpen && len(a.PendingToasts) > 0 {
		for _, t := range a.PendingToasts {
			c.AddToast(t)
		}
		a.PendingToasts = a.PendingToasts[:0]
	}

	p, uiFont := a.resolveWindowPaletteAndFont(c)
	anim.ApplyPlumeThemeContextWithFont(c, p, uiFont)

	m := locales.In(c.Locale())
	railPage := a.resolveActiveRailPage(m)
	prevRailPage := a.Overlays.ActivePluginRailPage
	a.handleGlobalShortcuts(c)
	if a.Overlays.ActivePluginRailPage != prevRailPage || a.AgentRuntime.SidebarNav.IsExtensions() {
		railPage = a.resolveActiveRailPage(m)
	}
	// 先于所有页面分支（扩展中心/插件独立页/聊天/面板）同步主题与分层模态遮挡，避免首帧穿透与独立页漏同步。
	a.syncPluginUIFrame(p)

	// 窗口启用系统材质时外圈铺半透明 windowTint（过渡期柔和缓冲系统毛玻璃切换），避免在 app-root 上重复铺底把透明度叠深；
	// 合体圆角卡片（sidebar + chat + panel）保持不透明。
	outerBg := p.WindowOuterColor(c.Vibrancy())
	rootEl := c.Root().Background(outerBg).ObserveInput(func(ev ui.InputEvent) {
		a.Overlays.ShiftHeld = ev.Mods&ui.Shift != 0
		chattranscript.ObserveSelectionQuoteRootInput(&a.App, ev)
	})
	if p.BackdropAlpha > kit.ThemeTransitionSnapEpsilon {
		rootEl.Draw(func(painter *ui.Painter, r ui.Rect) {
			p.DrawWindowBackdrop(painter, r)
		})
	}
	bar := c.TitleBar()
	hasHeaderBar := runtime.GOOS != "darwin"
	winW, winH := c.Size()
	a.Overlays.LastWinW = winW
	var stage stateplugins.StageLayoutContributor
	if a.RT.Plugins != nil {
		stage = a.RT.Plugins.ActiveStageLayout()
	}
	narrowDrawer := winW > 0 && winW < kit.CompactWindowWidth
	inlineSidebarOpen := a.SidebarOpen && !narrowDrawer
	target := float32(0)
	if inlineSidebarOpen {
		target = 1
	}
	panelTarget := float32(0)
	if a.Panels.PanelOpen {
		panelTarget = 1
	}
	wantPanelMax := a.Panels.PanelOpen && a.Panels.PanelHeader.Maximized
	maxTarget := float32(0)
	if wantPanelMax {
		maxTarget = 1
	}
	sidebarW, maxSidebarW := sidebarrail.SidebarWidthFor(&a.App, winW)
	panelToggleRight := max(kit.CardInset+8, bar.Right+8)
	panelTogglePad := max(kit.PanelToggleRoom, bar.Right+8+28+6-kit.CardInset)
	inExtensions := a.AgentRuntime.SidebarNav.IsExtensions()
	inStandalonePage := inExtensions || railPage != nil
	type standaloneDrawerGuard struct{ standalone, narrow bool }
	guard := ui.Local(c.Root(), "standalone-drawer-guard", func() standaloneDrawerGuard { return standaloneDrawerGuard{} })
	if inStandalonePage && narrowDrawer && (!guard.standalone || !guard.narrow) && a.SidebarOpen {
		a.SidebarOpen = false
	}
	*guard = standaloneDrawerGuard{standalone: inStandalonePage, narrow: narrowDrawer}
	pageToolbarFn := a.resolvePageToolbarFn(c, p, m, railPage)
	effectiveInlineOpen := func(openProgress float32) float32 {
		if narrowDrawer {
			return 0
		}
		return openProgress
	}
	leftCardInset := func(inlineOpen float32) float32 {
		return kit.CardInset * (1 - inlineOpen)
	}
	isSingleStacked := func(topInsetH, openProgress float32, maximized bool) bool {
		if inStandalonePage || winW <= 0 {
			return false
		}
		inlineOpen := effectiveInlineOpen(openProgress)
		curSideW := kit.SplitShellWidth(sidebarW, inlineOpen)
		leftInset := leftCardInset(inlineOpen)
		return panelframe.ShouldStackSinglePanel(&a.App, max(float32(0), winW-curSideW-leftInset-kit.CardInset), max(float32(0), winH-topInsetH-kit.CardInset-2), maximized)
	}

	buildUnifiedFrame := func(topInsetH, sidebarWidth, openProgress float32, sidebarEdgeActive bool, panelWidth float32, slide panelSlideLayout, panelEdgeActive bool, chatPadRight float32, chatContent func()) {
		inlineOpen := effectiveInlineOpen(openProgress)
		leftInset := leftCardInset(inlineOpen)
		curSidebarW := kit.SplitShellWidth(sidebarWidth, inlineOpen)
		var frameInnerW, stageW, stageH float32
		if winW > 0 {
			frameInnerW = max(float32(1), winW-curSidebarW-leftInset-kit.CardInset-2)
		}
		if slide.singleStacked {
			panelEdgeActive = false
		}
		geom := slide.horizontalGeometry(frameInnerW, 0, panelWidth)
		curPanelW := geom.curPanelW
		if !slide.fullyMaximized && winW > 0 {
			stageW = a.computeStageWidth(winW, curSidebarW, geom.basePanelW, leftInset)
		}
		if winH > 0 {
			stageH = max(float32(1), winH-topInsetH-kit.CardInset-2)
		}
		columnSig := [6]float32{winW, sidebarWidth, curSidebarW, panelWidth, curPanelW, a.stageColumnSigSlot(stage != nil)}
		if columnSig != a.ChatSplit.ColumnSig {
			a.ChatSplit.ColumnSig = columnSig
			c.AnimationFrame()
		}
		mainFrame := ui.Row(c.Key("main-frame")).Grow(1).MinHeight(0).FillWidth().AlignItems(ui.Stretch).
			Radius(p.RCard).Border(1, p.LineFloat).Background(p.Shell).Clip()
		sidebarEdgeTarget, panelEdgeTarget := float32(0), float32(0)
		if sidebarEdgeActive {
			sidebarEdgeTarget = 1
		}
		if panelEdgeActive && !slide.wantMax && slide.maxProgress <= 0.01 && !slide.singleStacked {
			panelEdgeTarget = 1
		}
		edgeAnim, reduced := anim.HoverFadeAnimation(), a.ReduceMotion(c)
		sidebarEdgeAlpha := anim.AnimateToOrJump(mainFrame, "sidebar-resize-edge", sidebarEdgeTarget, edgeAnim, reduced)
		panelEdgeAlpha := anim.AnimateToOrJump(mainFrame, "panel-resize-edge", panelEdgeTarget, edgeAnim, reduced)
		showSidebarEdge := sidebarEdgeAlpha > 0.005 && curSidebarW >= 1
		showPanelEdge := !slide.wantMax && slide.maxProgress <= 0.01 && !slide.singleStacked && panelEdgeAlpha > 0.005 && curPanelW >= 1
		if showSidebarEdge || showPanelEdge {
			maxAlpha := kit.LerpFloat32(0.14, 0.16, p.DarkMix)
			mainFrame.DrawOver(func(painter *ui.Painter, r ui.Rect) {
				painter.Clip(r, p.RCard, func() {
					if showSidebarEdge {
						painter.Fill(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: 2, H: r.H - 2}, p.Ink.Alpha(maxAlpha*sidebarEdgeAlpha), 0)
					}
					if showPanelEdge {
						painter.Fill(ui.Rect{X: r.X + r.W - 2 - curPanelW, Y: r.Y + 1, W: 2, H: r.H - 2}, p.Ink.Alpha(maxAlpha*panelEdgeAlpha), 0)
					}
				})
			})
		}
		mainFrame.Children(func() {
			if inExtensions {
				turnhost.BuildExtensionsHubPage(&a.App, &a.turnHost, c, p)
				return
			}
			if railPage != nil {
				ui.Box(c.Key("plugin-rail-page-" + a.Overlays.ActivePluginRailPage)).Grow(1).MinWidth(0).FillHeight().Background(p.Shell).Children(func() {
					railPage.BuildRailPage(c, p, m, a.Overlays.ActivePluginRailPage, frameInnerW, stageH)
				})
				return
			}
			if !slide.fullyMaximized {
				freezeStage := !slide.singleStacked && slide.maxProgress > 0
				a.buildStageBodySlot(c, p, stageW, freezeStage, slide.maxProgress, func() {
					panelframe.BuildMainStageLayout(&a.App, &a.panels.frame, c, p, stageH, slide.panelProgress, slide.maxProgress, slide.singleStacked, narrowDrawer, func() {
						a.ChatSplit.StageW = stageW
						if stage == nil || !stage.BuildStageBody(c, p, stageW, a.ChatSplit.StageH, a.makeStagePaneRenderer(c, p, chatPadRight)) {
							chatContent()
						}
						a.ChatSplit.StageW = 0
					})
				})
			}
			if !slide.singleStacked {
				panelframe.BuildPanel(&a.App, &a.panels.frame, c, p, geom.targetInnerW, slide.panelProgress, slide.maxProgress, hasHeaderBar, narrowDrawer, panelTogglePad)
			}
		})
	}

	reduced := a.ReduceMotion(c)
	slideAnim := ui.Animation{Spring: ui.SpringOptions{Duration: 320 * time.Millisecond, Bounce: 0.06}}
	resolvePanelSlide := func(root ui.Element, topInsetH, openProgress float32) panelSlideLayout {
		return a.resolvePanelSlideLayout(root, panelTarget, maxTarget, wantPanelMax, isSingleStacked(topInsetH, openProgress, false), slideAnim, reduced)
	}
	buildEdgeResizers := func(topInset, openProgress float32, slide panelSlideLayout) (panelW float32, resizeEdgeActive, panelEdgeActive bool) {
		targetSidebarW := float32(0)
		if inlineSidebarOpen {
			targetSidebarW = sidebarW
		}
		var minPanelW, maxPanelW float32
		panelW, minPanelW, maxPanelW = panelframe.PanelWidthFor(&a.App, winW, targetSidebarW)
		sidebarW, resizeEdgeActive = sidebarrail.BuildSidebarResizer(&a.App, c, winW, sidebarW, maxSidebarW, openProgress, topInset)
		if inStandalonePage {
			return panelW, resizeEdgeActive, false
		}
		if slide.singleStacked {
			return 0, resizeEdgeActive, false
		}
		targetSidebarW = 0
		if inlineSidebarOpen {
			targetSidebarW = sidebarW
		}
		panelW, minPanelW, maxPanelW = panelframe.PanelWidthFor(&a.App, winW, targetSidebarW)
		panelW, panelEdgeActive = panelframe.BuildPanelResizer(&a.App, &a.panels.frame, c, winW, targetSidebarW, panelW, minPanelW, maxPanelW, slide.panelProgress, slide.maxProgress, topInset)
		return panelW, resizeEdgeActive, panelEdgeActive
	}
	if hasHeaderBar {
		headerH := max(bar.Height, kit.NativeHeaderHeight)
		headerStart := max(bar.Left, float32(12))
		headerEnd := bar.Right

		root := ui.Column(c.Key("app-root")).Fill()
		openProgress, _ := snapSplitProgress(anim.AnimateToOrJump(root, "sidebar-open", target, slideAnim, reduced), inlineSidebarOpen)
		panelSlide := resolvePanelSlide(root, headerH, openProgress)

		root.Children(func() {
			if a.buildBackdropLayer != nil {
				ui.Box(c.Key("backdrop-host-outer")).Absolute().Fill().ZIndex(-1).IgnoreInput(true).Children(func() {
					a.buildBackdropLayer(c, p, "outer")
				})
			}
			ui.Row(c.Key("window-header")).Height(headerH).Shrink(0).FillWidth().AlignItems(ui.Center).Gap(2).
				Padding(0, headerEnd, 0, headerStart).DragWindow().Children(func() {
				sidebarrail.BuildTopToolbarControlsForPage(&a.App, &a.sidebar.rail, c, p, true, pageToolbarFn)
				if runtime.GOOS == "windows" {
					ui.Spacer(c)
					deskbridge.BuildWindowsCaptionButtons(&a.App, &a.desktop.bridge, c, p, headerH)
				}
			})
			ui.Row(c.Key("shell-body")).Grow(1).MinHeight(0).FillWidth().AlignItems(ui.Stretch).Children(func() {
				panelW, resizeEdgeActive, panelEdgeActive := buildEdgeResizers(0, openProgress, panelSlide)
				inlineOpen := effectiveInlineOpen(openProgress)
				leftInset := leftCardInset(inlineOpen)
				if !narrowDrawer {
					sidebarrail.BuildSidebar(&a.App, &a.sidebar.rail, c, p, sidebarW, inlineOpen, 0)
				}
				ui.Column(c.Key("workspace-col")).Grow(1).MinWidth(0).FillHeight().
					Padding(0, kit.CardInset, kit.CardInset, leftInset).Children(func() {
					chatPadRight := 14 + (1-panelSlide.panelProgress)*(panelTogglePad-14)
					if panelSlide.singleStacked {
						chatPadRight = panelTogglePad
					}
					buildUnifiedFrame(headerH, sidebarW, openProgress, resizeEdgeActive, panelW, panelSlide, panelEdgeActive, chatPadRight, func() {
						showTitle := a.sessions.HasActiveChatTitle()
						ui.Column(c.Key("chat-col")).Grow(1).MinWidth(0).FillHeight().Children(func() {
							topRow := ui.Row(c.Key("chat-top-row")).Height(kit.MainToolbarHeight).Shrink(0).FillWidth().AlignItems(ui.Center).Gap(6).
								Padding(0, chatPadRight, 0, 10)
							if showTitle {
								topRow.BorderWidth(0, 0, 1, 0).BorderColor(p.LineFloat)
							}
							topRow.Children(func() {
								if showTitle {
									a.Overlays.EnvCard.SyncStageWidth(a.ChatSplit.StageW)
									a.sessions.BuildChatTitleControl(c, p)
									ui.Spacer(c).MinWidth(4)
									a.buildMainSessionToolbar(c, p, m, a.ChatSplit.StageW)
								} else {
									ui.Spacer(c)
									sidebarrail.BuildTopRightMetersInline(&a.App, &a.sidebar.rail, c, p, a.ChatSplit.StageW, false)
								}
							})
							ui.Box(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
								a.ChatSplit.StageH = max(float32(0), a.ChatSplit.StageH-kit.MainToolbarHeight)
								chattranscript.BuildChatPane(&a.App, &a.chat.transcript, c, p)
							})
						})
					})
				})
			})
			if !inStandalonePage {
				panelframe.BuildPanelToggle(&a.App, &a.panels.frame, c, p, headerH+(kit.MainToolbarHeight-28)/2, kit.CardInset+8)
			}
		})
	} else {
		topBarH := max(bar.Height, kit.MainToolbarHeight)
		navStartX := float32(86)
		if bar.Left > 0 {
			navStartX = bar.Left + 10
		}
		collapsedPad := max(float32(10), navStartX+sidebarrail.TopToolbarWidth+10)

		root := ui.Row(c.Key("app-root")).Fill().AlignItems(ui.Stretch)
		openProgress, _ := snapSplitProgress(anim.AnimateToOrJump(root, "sidebar-open", target, slideAnim, reduced), inlineSidebarOpen)
		panelSlide := resolvePanelSlide(root, topBarH, openProgress)
		stageH := max(float32(1), winH-topBarH-kit.CardInset-2)

		root.Children(func() {
			if a.buildBackdropLayer != nil {
				ui.Box(c.Key("backdrop-host-outer")).Absolute().Fill().ZIndex(-1).IgnoreInput(true).Children(func() {
					a.buildBackdropLayer(c, p, "outer")
				})
			}
			panelW, resizeEdgeActive, panelEdgeActive := buildEdgeResizers(topBarH, openProgress, panelSlide)
			inlineOpen := effectiveInlineOpen(openProgress)
			leftInset := leftCardInset(inlineOpen)
			if !narrowDrawer {
				sidebarrail.BuildSidebar(&a.App, &a.sidebar.rail, c, p, sidebarW, inlineOpen, topBarH)
			}

			ui.Column(c.Key("workspace-col")).Grow(1).MinWidth(0).FillHeight().Children(func() {
				titlePadLeft := 10 + (1-inlineOpen)*(collapsedPad-10)
				titlePadRight := 14 + (1-panelSlide.panelProgress)*(panelTogglePad-14)
				if panelSlide.singleStacked {
					titlePadRight = panelTogglePad
				}
				ui.Row(c.Key("shell-top-row")).Height(topBarH).Shrink(0).FillWidth().
					Padding(0, kit.CardInset, 0, 0).AlignItems(ui.Stretch).Children(func() {
					if inStandalonePage {
						ui.Row(c.Key("ext-top-drag")).Grow(1).MinWidth(0).FillHeight().AlignItems(ui.Center).
							Padding(0, 14, 0, titlePadLeft).DragWindow().Children(func() {
							if pageToolbarFn != nil {
								ui.Row(c.Key("page-toolbar-slot")).Height(28).AlignItems(ui.Center).Gap(4).Children(pageToolbarFn)
							}
							ui.Spacer(c)
							sidebarrail.BuildTopRightMetersInline(&a.App, &a.sidebar.rail, c, p, winW, false)
						})
						return
					}
					curSidebarW := kit.SplitShellWidth(sidebarW, inlineOpen)
					var frameInnerW float32
					if winW > 0 {
						frameInnerW = max(float32(1), winW-curSidebarW-leftInset-kit.CardInset-2)
					}
					topGeom := panelSlide.horizontalGeometry(frameInnerW, 0, panelW)
					topStageW := a.computeStageWidth(winW, curSidebarW, topGeom.basePanelW, leftInset)
					topStage, hasTopStage := stage.(stateplugins.StageTopRowContributor)
					splitRendered := hasTopStage && topStage.IsSplitRendered(winW, topStageW)
					showTitle := a.sessions.HasActiveChatTitle() && (stage == nil || hasTopStage)
					if !panelSlide.fullyMaximized {
						freezeTop := !panelSlide.singleStacked && panelSlide.maxProgress > 0
						baseTopW := topStageW
						if curSidebarW < 0.5 {
							baseTopW++
						}
						a.buildStageTopSlot(c, p, baseTopW, freezeTop, panelSlide.maxProgress, func() {
							renderedSplitTop := false
							if splitRendered {
								renderedSplitTop = topStage.BuildStageTopRow(c, p, topStageW, stageH, titlePadLeft, titlePadRight, a.makeStageTitleRenderer(c, p))
							}
							if !renderedSplitTop {
								ui.Row(c.Key("chat-top-row")).Grow(1).MinWidth(0).FillHeight().AlignItems(ui.Center).Gap(6).
									Padding(0, titlePadRight, 0, titlePadLeft).DragWindow().Children(func() {
									if showTitle {
										a.Overlays.EnvCard.SyncStageWidth(topStageW)
										a.sessions.BuildChatTitleControl(c, p)
										ui.Spacer(c).MinWidth(4)
										a.buildMainSessionToolbar(c, p, m, topStageW)
									} else {
										ui.Spacer(c)
										sidebarrail.BuildTopRightMetersInline(&a.App, &a.sidebar.rail, c, p, topStageW, false)
									}
								})
							}
						})
					}
					if !panelSlide.singleStacked {
						panelTopLeftPad := float32(10)
						if panelSlide.fullyMaximized {
							panelTopLeftPad = titlePadLeft
						} else if panelSlide.maxProgress > 0 {
							panelTopLeftPad = max(float32(10), titlePadLeft-topGeom.chatRemainingW)
						}
						panelframe.BuildPanelTopRow(&a.App, &a.panels.frame, c, p, 1+topGeom.targetInnerW, panelSlide.panelProgress, panelSlide.maxProgress, panelTopLeftPad, panelTogglePad, narrowDrawer)
					}
				})
				ui.Column(c.Key("frame-wrap")).Grow(1).MinHeight(0).FillWidth().
					Padding(0, kit.CardInset, kit.CardInset, leftInset).Children(func() {
					buildUnifiedFrame(topBarH, sidebarW, openProgress, resizeEdgeActive, panelW, panelSlide, panelEdgeActive, titlePadRight, func() {
						chattranscript.BuildChatPane(&a.App, &a.chat.transcript, c, p)
					})
				})
			})
			sidebarrail.BuildTopToolbarForPage(&a.App, &a.sidebar.rail, c, p, navStartX, topBarH, true, nil)
			if !inStandalonePage {
				panelframe.BuildPanelToggle(&a.App, &a.panels.frame, c, p, (topBarH-28)/2, panelToggleRight)
			}
		})
	}

	drawerTop := max(bar.Height, kit.MainToolbarHeight)
	if hasHeaderBar {
		drawerTop = max(bar.Height, kit.NativeHeaderHeight)
	}
	deskoverlays.BuildGlobalOverlays(&a.App, &a.desktop.overlays, c, p, drawerTop)
	deskonboarding.BuildOnboardingLayer(&a.App, &a.desktop.onboarding, &a.onboarding, c, p)
}
