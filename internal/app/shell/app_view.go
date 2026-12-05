// app_view.go 负责主窗口根视图装配，协调活动栏、侧栏、对话主区、右侧面板与全局浮层。
package shell

import (
	"runtime"
	"time"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"

	"github.com/egoist/mygo/ui"
	chattranscript "plume/internal/app/chat/transcript"
	deskbridge "plume/internal/app/desktop/bridge"

	deskoverlays "plume/internal/app/desktop/overlays"
	panelframe "plume/internal/app/panel/frame"
	panelskinstudio "plume/internal/app/panel/skinstudio"
	sidebarrail "plume/internal/app/sidebar/rail"
)

const (
	pluginSurfaceDockWidth float32 = 308
	splitProgressSnapEps   float32 = 0.002
)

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

func (a *app) view(c *ui.Context) {
	a.ensureBus()
	panelframe.FlushPendingPanelHeaderActions(&a.App, c)

	// 把后台或事件里排队的 Toast 冲进 MyGo 原生 Toast 管理器。
	if len(a.PendingToasts) > 0 {
		for _, t := range a.PendingToasts {
			c.AddToast(t)
		}
		a.PendingToasts = a.PendingToasts[:0]
	}

	p := panelskinstudio.ResolvedThemePalette(&a.App, c)
	anim.ApplyPlumeThemeContextWithFont(c, p, a.Prefs.UiFontStack())

	a.handleGlobalShortcuts(c)

	// 窗口启用系统材质时外圈铺半透明 windowTint（过渡期柔和缓冲系统毛玻璃切换），避免在 app-root 上重复铺底把透明度叠深；
	// 合体圆角卡片（sidebar + chat + panel）保持不透明。
	outerBg := p.WindowOuterColor(c.Vibrancy())
	rootEl := c.Root().Background(outerBg).ObserveInput(func(ev ui.InputEvent) {
		a.ShiftHeld = ev.Mods&ui.Shift != 0
		chattranscript.ObserveSelectionQuoteRootInput(&a.App, ev)
	})
	if p.BackdropAlpha > kit.ThemeTransitionSnapEpsilon {
		rootEl.Draw(func(painter *ui.Painter, r ui.Rect) {
			p.DrawWindowBackdrop(painter, r)
		})
	}
	bar := c.TitleBar()
	hasHeaderBar := runtime.GOOS != "darwin"
	winW, _ := c.Size()
	a.LastWinW = winW
	narrowDrawer := winW > 0 && winW < kit.CompactWindowWidth
	inlineSidebarOpen := a.SidebarOpen && !narrowDrawer
	target := float32(0)
	if inlineSidebarOpen {
		target = 1
	}
	panelTarget := float32(0)
	if a.PanelOpen {
		panelTarget = 1
	}
	panelFull := a.PanelOpen && a.PanelHeader.Maximized
	sidebarW, maxSidebarW := sidebarrail.SidebarWidthFor(&a.App, winW)
	panelToggleRight := max(kit.CardInset+8, bar.Right+8)
	panelTogglePad := max(kit.PanelToggleRoom, bar.Right+8+28+6-kit.CardInset)

	// 合体圆角卡片（sidebar + chat + panel）：外框画 1px 描边和四角圆角，左中右三段之间用 1px 分隔线隔开。
	buildUnifiedFrame := func(sidebarWidth, openProgress float32, sidebarEdgeActive bool, panelWidth, panelProgress float32, panelEdgeActive bool, chatContent func()) {
		inlineOpen := openProgress
		if narrowDrawer {
			inlineOpen = 0
		}
		innerSidebarW := max(float32(0), sidebarWidth-1)
		innerPanelW := max(float32(0), panelWidth-1)
		curSidebarW := kit.SplitShellWidth(innerSidebarW, inlineOpen)
		curPanelW := kit.SplitShellWidth(innerPanelW, panelProgress)
		var stageW float32
		if !panelFull && winW > 0 {
			frameInnerW := max(float32(0), winW-kit.RailWidth-kit.CardInset-2)
			if a.PluginSurfaces != nil && a.PluginSurfaces.HasSurfaces() {
				frameInnerW = max(float32(0), frameInnerW-pluginSurfaceDockWidth)
			}
			actualSideW := curSidebarW
			if actualSideW < 0.5 {
				actualSideW = 0
			}
			actualPanelW := curPanelW
			if actualPanelW < 0.5 && !a.PanelOpen {
				actualPanelW = 0
			}
			stageW = max(float32(1), frameInnerW-actualSideW-actualPanelW)
		}
		// 尺寸或滑行宽度变化后补请求一帧，让依赖上一帧 Bounds() 的滚动条、划词浮条与选区对齐最终列宽。
		columnSig := [6]float32{winW, sidebarWidth, curSidebarW, panelWidth, curPanelW, a.ChatMaxWidth()}
		if columnSig != a.ChatSplit.ColumnSig {
			a.ChatSplit.ColumnSig = columnSig
			c.AnimationFrame()
		}
		mainFrame := ui.Row(c.Key("main-frame")).Grow(1).MinHeight(0).FillWidth().AlignItems(ui.Stretch).
			Radius(p.RCard).Border(1, p.LineFloat).Background(p.Shell).Clip()
		sidebarEdgeTarget := float32(0)
		if sidebarEdgeActive {
			sidebarEdgeTarget = 1
		}
		panelEdgeTarget := float32(0)
		if panelEdgeActive && !panelFull {
			panelEdgeTarget = 1
		}
		edgeAnim := anim.HoverFadeAnimation()
		reduced := a.ReduceMotion(c)
		sidebarEdgeAlpha := anim.AnimateToOrJump(mainFrame, "sidebar-resize-edge", sidebarEdgeTarget, edgeAnim, reduced)
		panelEdgeAlpha := anim.AnimateToOrJump(mainFrame, "panel-resize-edge", panelEdgeTarget, edgeAnim, reduced)
		showSidebarEdge := sidebarEdgeAlpha > 0.005 && curSidebarW >= 1
		showPanelEdge := !panelFull && panelEdgeAlpha > 0.005 && curPanelW >= 1
		if showSidebarEdge || showPanelEdge {
			maxAlpha := kit.LerpFloat32(0.14, 0.16, p.DarkMix)
			mainFrame.DrawOver(func(painter *ui.Painter, r ui.Rect) {
				painter.Clip(r, p.RCard, func() {
					if showSidebarEdge {
						painter.Fill(ui.Rect{X: r.X + curSidebarW, Y: r.Y + 1, W: 2, H: r.H - 2}, p.Ink.Alpha(maxAlpha*sidebarEdgeAlpha), 0)
					}
					if showPanelEdge {
						painter.Fill(ui.Rect{X: r.X + r.W - 2 - curPanelW, Y: r.Y + 1, W: 2, H: r.H - 2}, p.Ink.Alpha(maxAlpha*panelEdgeAlpha), 0)
					}
				})
			})
		}
		mainFrame.Children(func() {
			if a.AgentRuntime.SidebarNav.IsExtensions() && a.Bus.BuildExtensionsHubPage != nil {
				a.Bus.BuildExtensionsHubPage(c, p)
				return
			}
			sidebarrail.BuildSidebar(&a.App, c, p, innerSidebarW, inlineOpen)
			if !panelFull {
				a.ChatSplit.StageW = stageW
				chatContent()
				a.ChatSplit.StageW = 0
			}
			panelframe.BuildPanel(&a.App, c, p, innerPanelW, panelProgress, hasHeaderBar, panelFull, narrowDrawer, panelTogglePad)
			a.buildPluginSurfaces(c, p)
		})
	}

	reduced := a.ReduceMotion(c)
	inExtensions := a.AgentRuntime.SidebarNav.IsExtensions()
	slideAnim := ui.Animation{Spring: ui.SpringOptions{Duration: 320 * time.Millisecond, Bounce: 0.06}}
	if hasHeaderBar {
		headerH := max(bar.Height, kit.NativeHeaderHeight)
		headerStart := max(bar.Left, float32(12))
		headerEnd := bar.Right

		root := ui.Column(c.Key("app-root")).Fill()
		openProgress, _ := snapSplitProgress(anim.AnimateToOrJump(root, "sidebar-open", target, slideAnim, reduced), inlineSidebarOpen)
		panelProgress, _ := snapSplitProgress(anim.AnimateToOrJump(root, "panel-open", panelTarget, slideAnim, reduced), a.PanelOpen)

		root.Children(func() {
			ui.Row(c.Key("window-header")).Height(headerH).Shrink(0).FillWidth().AlignItems(ui.Center).Gap(2).
				Padding(0, headerEnd, 0, headerStart).DragWindow().Children(func() {
				if !inExtensions {
					sidebarrail.BuildTopToolbarControls(&a.App, c, p)
				} else if a.Bus.BuildExtensionsTopBar != nil {
					a.Bus.BuildExtensionsTopBar(c, p)
				}
				if runtime.GOOS == "windows" {
					ui.Spacer(c)
					deskbridge.BuildWindowsCaptionButtons(&a.App, c, p, headerH)
				}
			})
			ui.Row(c.Key("shell-body")).Grow(1).MinHeight(0).FillWidth().AlignItems(ui.Stretch).Children(func() {
				var resizeEdgeActive, panelEdgeActive bool
				targetSidebarW := float32(0)
				if inlineSidebarOpen {
					targetSidebarW = sidebarW
				}
				panelW, minPanelW, maxPanelW := panelframe.PanelWidthFor(&a.App, winW, targetSidebarW)
				if !inExtensions {
					sidebarW, resizeEdgeActive = sidebarrail.BuildSidebarResizer(&a.App, c, winW, sidebarW, maxSidebarW, openProgress, 0)
					targetSidebarW = 0
					if inlineSidebarOpen {
						targetSidebarW = sidebarW
					}
					panelW, minPanelW, maxPanelW = panelframe.PanelWidthFor(&a.App, winW, targetSidebarW)
					panelW, panelEdgeActive = panelframe.BuildPanelResizer(&a.App, c, winW, targetSidebarW, panelW, minPanelW, maxPanelW, panelProgress, 0)
				}
				sidebarrail.BuildRail(&a.App, c, p, 0)
				ui.Column(c.Key("workspace-col")).Grow(1).MinWidth(0).FillHeight().
					Padding(0, kit.CardInset, kit.CardInset, 0).Children(func() {
					chatPadRight := 14 + (1-panelProgress)*(panelTogglePad-14)
					buildUnifiedFrame(sidebarW, openProgress, resizeEdgeActive, panelW, panelProgress, panelEdgeActive, func() {
						showTitle := a.hasActiveChatTitle()
						ui.Column(c.Key("chat-col")).Grow(1).MinWidth(0).FillHeight().Background(p.Shell).Children(func() {
							topRow := ui.Row(c.Key("chat-top-row")).Height(kit.MainToolbarHeight).Shrink(0).FillWidth().AlignItems(ui.Center).Gap(6).
								Padding(0, chatPadRight, 0, 10)
							if showTitle {
								topRow.BorderWidth(0, 0, 1, 0).BorderColor(p.LineFloat)
							}
							topRow.Children(func() {
								if showTitle {
									a.buildChatTitleControl(c, p)
									ui.Spacer(c).MinWidth(4)
									deskoverlays.BuildEnvironmentToggle(&a.App, c, p)
								}
							})
							ui.Box(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
								chattranscript.BuildChatPane(&a.App, c, p)
							})
						})
					})
				})
			})
			if !inExtensions {
				panelframe.BuildPanelToggle(&a.App, c, p, headerH+(kit.MainToolbarHeight-28)/2, kit.CardInset+8)
			}
		})
	} else {
		topBarH := max(bar.Height, kit.MainToolbarHeight)
		var navStartX float32
		if bar.Left > 0 {
			navStartX = bar.Left + 10
		} else {
			navStartX = 86
		}
		collapsedPad := max(float32(10), navStartX+sidebarrail.TopToolbarWidth+10-kit.RailWidth)

		root := ui.Row(c.Key("app-root")).Fill().AlignItems(ui.Stretch)
		openProgress, _ := snapSplitProgress(anim.AnimateToOrJump(root, "sidebar-open", target, slideAnim, reduced), inlineSidebarOpen)
		panelProgress, _ := snapSplitProgress(anim.AnimateToOrJump(root, "panel-open", panelTarget, slideAnim, reduced), a.PanelOpen)

		root.Children(func() {
			var resizeEdgeActive, panelEdgeActive bool
			targetSidebarW := float32(0)
			if inlineSidebarOpen {
				targetSidebarW = sidebarW
			}
			panelW, minPanelW, maxPanelW := panelframe.PanelWidthFor(&a.App, winW, targetSidebarW)
			if !inExtensions {
				sidebarW, resizeEdgeActive = sidebarrail.BuildSidebarResizer(&a.App, c, winW, sidebarW, maxSidebarW, openProgress, topBarH)
				targetSidebarW = 0
				if inlineSidebarOpen {
					targetSidebarW = sidebarW
				}
				panelW, minPanelW, maxPanelW = panelframe.PanelWidthFor(&a.App, winW, targetSidebarW)
				panelW, panelEdgeActive = panelframe.BuildPanelResizer(&a.App, c, winW, targetSidebarW, panelW, minPanelW, maxPanelW, panelProgress, topBarH)
			}
			sidebarrail.BuildRail(&a.App, c, p, topBarH)

			ui.Column(c.Key("workspace-col")).Grow(1).MinWidth(0).FillHeight().Children(func() {
				titlePadLeft := 10 + (1-openProgress)*(collapsedPad-10)
				titlePadRight := 14 + (1-panelProgress)*(panelTogglePad-14)
				ui.Row(c.Key("shell-top-row")).Height(topBarH).Shrink(0).FillWidth().
					Padding(0, kit.CardInset, 0, 0).AlignItems(ui.Stretch).Children(func() {
					if inExtensions {
						padL := max(float32(12), navStartX-kit.RailWidth)
						ui.Row(c.Key("ext-top-drag")).Grow(1).FillHeight().AlignItems(ui.Center).
							Padding(0, 12, 0, padL).DragWindow().Children(func() {
							if a.Bus.BuildExtensionsTopBar != nil {
								a.Bus.BuildExtensionsTopBar(c, p)
							}
						})
						return
					}
					showTitle := a.hasActiveChatTitle()
					sidebarrail.BuildSidebarTopRow(&a.App, c, p, topBarH, sidebarW, openProgress, navStartX+sidebarrail.TopToolbarWidth, showTitle || panelFull)
					if !panelFull {
						ui.Row(c.Key("chat-top-row")).Grow(1).MinWidth(0).FillHeight().AlignItems(ui.Center).Gap(6).
							Padding(0, titlePadRight, 0, titlePadLeft).DragWindow().Children(func() {
							if showTitle {
								a.buildChatTitleControl(c, p)
								ui.Spacer(c).MinWidth(4)
								deskoverlays.BuildEnvironmentToggle(&a.App, c, p)
							}
						})
					}
					panelTopLeftPad := float32(10)
					if panelFull {
						panelTopLeftPad = titlePadLeft
					}
					panelframe.BuildPanelTopRow(&a.App, c, p, panelW, panelProgress, panelTopLeftPad, panelTogglePad, panelFull, narrowDrawer)
				})
				ui.Column(c.Key("frame-wrap")).Grow(1).MinHeight(0).FillWidth().
					Padding(0, kit.CardInset, kit.CardInset, 0).Children(func() {
					buildUnifiedFrame(sidebarW, openProgress, resizeEdgeActive, panelW, panelProgress, panelEdgeActive, func() {
						chattranscript.BuildChatPane(&a.App, c, p)
					})
				})
			})
			if !inExtensions {
				sidebarrail.BuildTopToolbar(&a.App, c, p, navStartX, topBarH)
				panelframe.BuildPanelToggle(&a.App, c, p, (topBarH-28)/2, panelToggleRight)
			}
		})
	}

	drawerTop := max(bar.Height, kit.MainToolbarHeight)
	if hasHeaderBar {
		drawerTop = max(bar.Height, kit.NativeHeaderHeight)
	}
	deskoverlays.BuildGlobalOverlays(&a.App, c, p, drawerTop)
}
