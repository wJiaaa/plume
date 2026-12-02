// app_view.go 负责主窗口根视图装配，协调活动栏、侧栏、对话主区、右侧面板与全局浮层。
package main

import (
	"math"
	"runtime"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	pluginSurfaceDockWidth float32 = 308
	splitProgressSnapEps   float32 = 0.002
)

// chatSplitState 跟踪分栏开合动画的列宽缓存以及当前帧对话列净宽。
type chatSplitState struct {
	columnSig [6]float32
	// stageW 是当前帧对话主区的实际布局宽（主区扣除侧栏、面板与插件停靠区后的净宽），
	// 让消息流和输入框当帧就拿到准确留白，不必滞后一帧读 Bounds()。
	stageW float32
}

// snapSplitProgress 钳制弹簧滑行进度并吸附极小尾帧，消除回弹亚像素抖动导致的尾帧重排。
func snapSplitProgress(raw float32, open bool) (progress float32, moving bool) {
	progress = min(float32(1), max(float32(0), raw))
	if open {
		if progress >= 1-splitProgressSnapEps {
			return 1, false
		}
		return progress, true
	}
	if progress <= splitProgressSnapEps {
		return 0, false
	}
	return progress, true
}

// splitShellWidth 把侧栏/面板滑行宽度吸附到整逻辑像素，保证顶栏与卡片内 1px 分隔线对齐。
func splitShellWidth(fullW, progress float32) float32 {
	if fullW <= 0 || progress <= 0 {
		return 0
	}
	if progress >= 1 {
		return fullW
	}
	return float32(math.Round(float64(fullW * progress)))
}

func (a *app) view(c *ui.Context) {
	a.flushPendingPanelHeaderActions(c)

	// 把后台或事件里排队的 Toast 冲进 MyGo 原生 Toast 管理器。
	if len(a.pendingToasts) > 0 {
		for _, t := range a.pendingToasts {
			c.AddToast(t)
		}
		a.pendingToasts = a.pendingToasts[:0]
	}

	p := a.resolvedThemePalette(c)
	applyPlumeThemeContext(c, p)

	// 全局快捷键：⌘K 命令面板，⌘, 设置，⌘B 侧栏，⌘N 新对话，⌃` 终端面板，⌘P 项目文件，⌥⌘P 文件预览，⇧⌘G Git 面板，⌘[/⌘] 后退/前进，Esc 停止。
	if !a.settingsOpen && !a.hasSessionDialog() && !a.hasProjectDialog() && !a.hasSkinStudioDialog() && !a.hasGitDialog() && !a.fullAccessConfirm && a.revertConfirm == nil && !a.retryConfirm && a.lightbox == nil {
		if c.Shortcut(ui.Cmd, ui.KeyK) {
			a.toggleCmdK(c)
		}
		if c.Shortcut(ui.Cmd, ui.KeyComma) {
			a.closeTransientPopovers()
			a.cmdKOpen = false
			a.settingsOpen = true
		}
		if c.Shortcut(ui.Cmd, ui.KeyB) && !a.cmdKOpen {
			a.closeTransientPopovers()
			a.sidebarOpen = !a.sidebarOpen
		}
		if c.Shortcut(ui.Cmd, ui.KeyN) && !a.cmdKOpen {
			a.openSession("")
		}
		if c.Shortcut(ui.Ctrl, ui.KeyBackquote) && !a.cmdKOpen {
			a.closeTransientPopovers()
			a.togglePanelKindShortcut(c, panelTerminal)
		}
		if c.Shortcut(ui.Cmd|ui.Alt, ui.KeyP) && !a.cmdKOpen {
			a.closeTransientPopovers()
			a.focusPreviewPanel(c)
		} else if c.Shortcut(ui.Cmd, ui.KeyP) && !a.cmdKOpen {
			a.closeTransientPopovers()
			a.togglePanelKindShortcut(c, panelFiles)
		}
		if c.Shortcut(ui.Cmd|ui.Shift, ui.KeyG) && !a.cmdKOpen {
			a.closeTransientPopovers()
			a.togglePanelKindShortcut(c, panelGit)
		}
		if !a.hasAnyOverlayOpen() {
			escapeHandled := false
			if a.panelOpen && a.panelHeader.maximized && !a.panelConsumesEscape(c) && c.Shortcut(0, ui.KeyEscape) {
				a.setPanelMaximized(c, false)
				escapeHandled = true
			}
			if !a.panelFocusWithin(c) {
				if c.Shortcut(0, ui.KeyBack) || (runtime.GOOS == "darwin" && c.Shortcut(ui.Cmd, ui.KeyBracketLeft)) || (runtime.GOOS != "darwin" && c.Shortcut(ui.Alt, ui.KeyLeft)) {
					a.stepHistory(-1)
				}
				if c.Shortcut(0, ui.KeyForward) || (runtime.GOOS == "darwin" && c.Shortcut(ui.Cmd, ui.KeyBracketRight)) || (runtime.GOOS != "darwin" && c.Shortcut(ui.Alt, ui.KeyRight)) {
					a.stepHistory(1)
				}
				if !escapeHandled && a.inputHistoryCursor < 0 && c.Shortcut(0, ui.KeyEscape) {
					a.stopCurrent()
				}
			}
		}
	}

	// 窗口启用系统材质时外圈铺半透明 windowTint（过渡期柔和缓冲系统毛玻璃切换），避免在 app-root 上重复铺底把透明度叠深；
	// 合体圆角卡片（sidebar + chat + panel）保持不透明。
	outerBg := p.windowOuterColor(c.Vibrancy())
	rootEl := c.Root().Background(outerBg).ObserveInput(func(ev ui.InputEvent) {
		a.observeSelectionQuoteRootInput(ev)
	})
	if p.backdropAlpha > themeTransitionSnapEpsilon {
		rootEl.Draw(func(painter *ui.Painter, r ui.Rect) {
			p.core.DrawWindowBackdrop(painter, r)
		})
	}
	bar := c.TitleBar()
	hasHeaderBar := runtime.GOOS != "darwin"
	winW, _ := c.Size()
	narrowDrawer := winW > 0 && winW < compactWindowWidth
	inlineSidebarOpen := a.sidebarOpen && !narrowDrawer
	target := float32(0)
	if inlineSidebarOpen {
		target = 1
	}
	panelTarget := float32(0)
	if a.panelOpen {
		panelTarget = 1
	}
	panelFull := a.panelOpen && a.panelHeader.maximized
	sidebarW, maxSidebarW := a.sidebarWidthFor(winW)
	panelToggleRight := max(cardInset+8, bar.Right+8)
	panelTogglePad := max(panelToggleRoom, bar.Right+8+28+6-cardInset)

	// 合体圆角卡片（sidebar + chat + panel）：外框画 1px 描边和四角圆角，左中右三段之间用 1px 分隔线隔开。
	buildUnifiedFrame := func(sidebarWidth, openProgress float32, sidebarEdgeActive bool, panelWidth, panelProgress float32, panelEdgeActive bool, chatContent func()) {
		inlineOpen := openProgress
		if narrowDrawer {
			inlineOpen = 0
		}
		innerSidebarW := max(float32(0), sidebarWidth-1)
		innerPanelW := max(float32(0), panelWidth-1)
		curSidebarW := splitShellWidth(innerSidebarW, inlineOpen)
		curPanelW := splitShellWidth(innerPanelW, panelProgress)
		var stageW float32
		if !panelFull && winW > 0 {
			frameInnerW := max(float32(0), winW-railWidth-cardInset-2)
			if a.pluginSurfaces != nil && a.pluginSurfaces.HasSurfaces() {
				frameInnerW = max(float32(0), frameInnerW-pluginSurfaceDockWidth)
			}
			actualSideW := curSidebarW
			if actualSideW < 0.5 {
				actualSideW = 0
			}
			actualPanelW := curPanelW
			if actualPanelW < 0.5 && !a.panelOpen {
				actualPanelW = 0
			}
			stageW = max(float32(1), frameInnerW-actualSideW-actualPanelW)
		}
		// 尺寸或滑行宽度变化后补请求一帧，让依赖上一帧 Bounds() 的滚动条、划词浮条与选区对齐最终列宽。
		columnSig := [6]float32{winW, sidebarWidth, curSidebarW, panelWidth, curPanelW, a.chatMaxWidth()}
		if columnSig != a.chatSplit.columnSig {
			a.chatSplit.columnSig = columnSig
			c.AnimationFrame()
		}
		mainFrame := ui.Row(c.Key("main-frame")).Grow(1).MinHeight(0).FillWidth().AlignItems(ui.Stretch).
			Radius(p.rCard).Border(1, p.lineFloat).Background(p.shell).Clip()
		sidebarEdgeTarget := float32(0)
		if sidebarEdgeActive {
			sidebarEdgeTarget = 1
		}
		panelEdgeTarget := float32(0)
		if panelEdgeActive && !panelFull {
			panelEdgeTarget = 1
		}
		edgeAnim := hoverFadeAnimation(a.reduceMotion(c))
		sidebarEdgeAlpha := mainFrame.AnimateTo("sidebar-resize-edge", sidebarEdgeTarget, edgeAnim)
		panelEdgeAlpha := mainFrame.AnimateTo("panel-resize-edge", panelEdgeTarget, edgeAnim)
		showSidebarEdge := sidebarEdgeAlpha > 0.005 && curSidebarW >= 1
		showPanelEdge := !panelFull && panelEdgeAlpha > 0.005 && curPanelW >= 1
		if showSidebarEdge || showPanelEdge {
			maxAlpha := lerpFloat32(0.14, 0.16, p.darkMix)
			mainFrame.DrawOver(func(painter *ui.Painter, r ui.Rect) {
				painter.Clip(r, p.rCard, func() {
					if showSidebarEdge {
						painter.Fill(ui.Rect{X: r.X + curSidebarW, Y: r.Y + 1, W: 2, H: r.H - 2}, p.ink.Alpha(maxAlpha*sidebarEdgeAlpha), 0)
					}
					if showPanelEdge {
						painter.Fill(ui.Rect{X: r.X + r.W - 2 - curPanelW, Y: r.Y + 1, W: 2, H: r.H - 2}, p.ink.Alpha(maxAlpha*panelEdgeAlpha), 0)
					}
				})
			})
		}
		mainFrame.Children(func() {
			a.buildSidebar(c, p, innerSidebarW, inlineOpen)
			if !panelFull {
				a.chatSplit.stageW = stageW
				chatContent()
				a.chatSplit.stageW = 0
			}
			a.buildPanel(c, p, innerPanelW, panelProgress, hasHeaderBar, panelFull, narrowDrawer, panelTogglePad)
			a.buildPluginSurfaces(c, p)
		})
	}

	slideAnim := ui.Animation{Spring: ui.SpringOptions{Duration: 320 * time.Millisecond, Bounce: 0.06}}
	if a.reduceMotion(c) {
		slideAnim = ui.Animation{}
	}
	if hasHeaderBar {
		headerH := max(bar.Height, nativeHeaderHeight)
		headerStart := max(bar.Left, float32(12))
		headerEnd := bar.Right

		root := ui.Column(c.Key("app-root")).Fill()
		openProgress, _ := snapSplitProgress(root.AnimateTo("sidebar-open", target, slideAnim), inlineSidebarOpen)
		panelProgress, _ := snapSplitProgress(root.AnimateTo("panel-open", panelTarget, slideAnim), a.panelOpen)

		root.Children(func() {
			ui.Row(c.Key("window-header")).Height(headerH).Shrink(0).FillWidth().AlignItems(ui.Center).Gap(2).
				Padding(0, headerEnd, 0, headerStart).DragWindow().Children(func() {
				a.buildTopToolbarControls(c, p)
			})
			ui.Row(c.Key("shell-body")).Grow(1).MinHeight(0).FillWidth().AlignItems(ui.Stretch).Children(func() {
				var resizeEdgeActive, panelEdgeActive bool
				sidebarW, resizeEdgeActive = a.buildSidebarResizer(c, winW, sidebarW, maxSidebarW, openProgress, 0)
				targetSidebarW := float32(0)
				if inlineSidebarOpen {
					targetSidebarW = sidebarW
				}
				panelW, minPanelW, maxPanelW := a.panelWidthFor(winW, targetSidebarW)
				panelW, panelEdgeActive = a.buildPanelResizer(c, winW, targetSidebarW, panelW, minPanelW, maxPanelW, panelProgress, 0)

				a.buildRail(c, p, 0)
				ui.Column(c.Key("workspace-col")).Grow(1).MinWidth(0).FillHeight().
					Padding(0, cardInset, cardInset, 0).Children(func() {
					chatPadRight := 14 + (1-panelProgress)*(panelTogglePad-14)
					buildUnifiedFrame(sidebarW, openProgress, resizeEdgeActive, panelW, panelProgress, panelEdgeActive, func() {
						showTitle := a.hasActiveChatTitle()
						ui.Column(c.Key("chat-col")).Grow(1).MinWidth(0).FillHeight().Background(p.shell).Children(func() {
							topRow := ui.Row(c.Key("chat-top-row")).Height(mainToolbarHeight).Shrink(0).FillWidth().AlignItems(ui.Center).Gap(6).
								Padding(0, chatPadRight, 0, 10)
							if showTitle {
								topRow.BorderWidth(0, 0, 1, 0).BorderColor(p.lineFloat)
							}
							topRow.Children(func() {
								if showTitle {
									a.buildChatTitleControl(c, p)
								}
							})
							ui.Box(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
								a.buildChatPane(c, p)
							})
						})
					})
				})
			})
			a.buildPanelToggle(c, p, headerH+(mainToolbarHeight-28)/2, cardInset+8)
		})
	} else {
		topBarH := max(bar.Height, mainToolbarHeight)
		var navStartX float32
		if bar.Left > 0 {
			navStartX = bar.Left + 10
		} else {
			navStartX = 86
		}
		collapsedPad := max(float32(10), navStartX+topToolbarWidth+10-railWidth)

		root := ui.Row(c.Key("app-root")).Fill().AlignItems(ui.Stretch)
		openProgress, _ := snapSplitProgress(root.AnimateTo("sidebar-open", target, slideAnim), inlineSidebarOpen)
		panelProgress, _ := snapSplitProgress(root.AnimateTo("panel-open", panelTarget, slideAnim), a.panelOpen)

		root.Children(func() {
			var resizeEdgeActive, panelEdgeActive bool
			sidebarW, resizeEdgeActive = a.buildSidebarResizer(c, winW, sidebarW, maxSidebarW, openProgress, topBarH)
			targetSidebarW := float32(0)
			if inlineSidebarOpen {
				targetSidebarW = sidebarW
			}
			panelW, minPanelW, maxPanelW := a.panelWidthFor(winW, targetSidebarW)
			panelW, panelEdgeActive = a.buildPanelResizer(c, winW, targetSidebarW, panelW, minPanelW, maxPanelW, panelProgress, topBarH)

			a.buildRail(c, p, topBarH)

			ui.Column(c.Key("workspace-col")).Grow(1).MinWidth(0).FillHeight().Children(func() {
				titlePadLeft := 10 + (1-openProgress)*(collapsedPad-10)
				titlePadRight := 14 + (1-panelProgress)*(panelTogglePad-14)
				ui.Row(c.Key("shell-top-row")).Height(topBarH).Shrink(0).FillWidth().
					Padding(0, cardInset, 0, 0).AlignItems(ui.Stretch).Children(func() {
					showTitle := a.hasActiveChatTitle()
					a.buildSidebarTopRow(c, p, topBarH, sidebarW, openProgress, navStartX+topToolbarWidth, showTitle || panelFull)
					if !panelFull {
						ui.Row(c.Key("chat-top-row")).Grow(1).MinWidth(0).FillHeight().AlignItems(ui.Center).Gap(6).
							Padding(0, titlePadRight, 0, titlePadLeft).DragWindow().Children(func() {
							if showTitle {
								a.buildChatTitleControl(c, p)
							}
						})
					}
					panelTopLeftPad := float32(10)
					if panelFull {
						panelTopLeftPad = titlePadLeft
					}
					a.buildPanelTopRow(c, p, panelW, panelProgress, panelTopLeftPad, panelTogglePad, panelFull, narrowDrawer)
				})
				ui.Column(c.Key("frame-wrap")).Grow(1).MinHeight(0).FillWidth().
					Padding(0, cardInset, cardInset, 0).Children(func() {
					buildUnifiedFrame(sidebarW, openProgress, resizeEdgeActive, panelW, panelProgress, panelEdgeActive, func() {
						a.buildChatPane(c, p)
					})
				})
			})

			a.buildTopToolbar(c, p, navStartX, topBarH)
			a.buildPanelToggle(c, p, (topBarH-28)/2, panelToggleRight)
		})
	}

	// 常驻 Overlay 节点以保证退场动画播完。
	ui.Overlay(c, func() {})
	drawerTop := max(bar.Height, mainToolbarHeight)
	if hasHeaderBar {
		drawerTop = max(bar.Height, nativeHeaderHeight)
	}
	a.buildSidebarDrawer(c, p, drawerTop)
	a.buildSessionMenu(c, p)
	a.buildProjectMenu(c, p)
	a.buildProjectSortMenu(c, p)
	a.buildProjectPickerPopover(c, p)
	a.buildBranchMenuPopover(c, p)
	a.buildPermissionMenu(c, p)
	a.buildNotifyMenu(c, p)
	a.buildContextPopover(c, p)
	a.buildQuotePreviewPopover(c, p)
	a.buildComposerAutocompletePopover(c, p)
	a.buildThinkingMenu(c, p)
	a.buildPanelAddMenu(c, p)
	a.buildModelMenu(c, p)
	a.buildCmdKOverlay(c, p)
	a.buildSettingsOverlay(c, p)
	a.buildSettingsModelsOverlays(c, p)
	a.buildSessionRenameDialog(c, p)
	a.buildSessionDeleteDialog(c, p)
	a.buildProjectFoldersDialog(c, p)
	a.buildProjectRemoveDialog(c, p)
	a.buildProjectCreateDialog(c, p)
	a.buildFullAccessConfirmDialog(c, p)
	a.buildRevertConfirmDialog(c, p)
	a.buildRetryConfirmDialog(c, p)
	a.buildArchivedClearDialog(c, p)
	a.buildSkinStudioDialogs(c, p)
	a.buildImageLightbox(c, p)
	a.buildToastViewport(c, p)
}
