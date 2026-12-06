// panel_view.go 渲染右侧面板外框、窗格路由、开始页入口卡片与面板内二级工具栏按钮。
package frame

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/panel/files"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"

	"plume/internal/app/panel/git"
	"plume/internal/app/panel/plan"
	"plume/internal/app/panel/preview"
	"plume/internal/app/panel/skinstudio"
	"plume/internal/app/panel/terminal"
	"plume/internal/app/state"
)

// buildPanel 画合体圆角卡片右半边的侧边面板：常规模式下按动画进度裁宽度并画左侧 1px 分隔线，
// 内部保持目标定宽以避免开合或拖拽期间终端反复重排；全屏模式下撑满工作区且隐藏左侧分隔线。
func (a *view) buildPanel(c *ui.Context, p theme.Palette, innerPanelW, panelProgress float32, inCardHeader, maximized, compact bool, toggleRightPad float32) {
	a.pruneDisabledPluginTabs(c)
	width := kit.SplitShellWidth(innerPanelW, panelProgress)
	if !maximized && width < 0.5 && !a.Panels.PanelOpen {
		a.Panels.PanelLastBodyW = 0
		ui.Box(c.Key("panel-shell")).Width(0).Shrink(0).FillHeight().Clip().Bind(&a.Panels.PanelHandle)
		return
	}
	bodyW := max(float32(0), innerPanelW-1)
	frozenTermW := float32(0)
	if maximized {
		a.Panels.PanelLastBodyW = 0
	} else if a.Panels.PanelResizer.Dragging || a.SidebarResizer.Dragging {
		frozenTermW = a.Panels.PanelLastBodyW
	} else {
		a.Panels.PanelLastBodyW = bodyW
	}
	shell := ui.Row(c.Key("panel-shell")).FillHeight().AlignItems(ui.Stretch).
		Background(p.Shell).Clip().Bind(&a.Panels.PanelHandle)
	if maximized {
		shell.Grow(1).MinWidth(0)
	} else {
		shell.Width(width).Shrink(0).BorderWidth(0, 0, 0, 1).BorderColor(p.LineFloat)
	}
	a.Panels.PanelRect = shell.Bounds()
	shell.Children(func() {
		body := ui.Column(c.Key("panel-body")).FillHeight().Background(p.Shell)
		if maximized {
			body.Grow(1).MinWidth(0).FillWidth()
		} else {
			body.Width(bodyW).Shrink(0)
		}
		// 面板底色是不透明的 p.shell：用 DrawOver 盖同色半透明遮罩与整组 Opacity 视觉等价，
		// 同时彻底消除滑行期间每帧重建离屏 Canvas/Metal 纹理的显存与内存抖动。
		if !maximized && panelProgress < 0.999 {
			scrim := p.Shell.Alpha(1 - panelProgress)
			body.DrawOver(func(painter *ui.Painter, r ui.Rect) {
				painter.Fill(r, scrim, 0)
			})
		}
		if !a.Panels.PanelOpen {
			body.IgnoreInput(true)
		}
		body.Children(func() {
			if inCardHeader {
				ui.Row(c.Key("panel-top-row")).Height(kit.MainToolbarHeight).Shrink(0).FillWidth().AlignItems(ui.Center).
					Padding(0, toggleRightPad, 0, 10).BorderWidth(0, 0, 1, 0).BorderColor(p.LineFloat).Children(func() {
					a.buildPanelHeaderControls(c, p, compact, p.Shell)
				})
			}
			a.buildPanelPane(c, p, frozenTermW)
		})
	})
}

// sessionPanelPreferredWidth 严格按当前会话解析面板宽度，不再读写全局 Prefs.PanelWidth 互相覆盖；
// 已建会话未拖过宽度时单屏默认占工作区可用宽 40%，双分屏下默认占 30%（上限 420px）；空白页（sid == ""）沿用 Prefs.PanelWidth。
func (a *view) sessionPanelPreferredWidth(sid string, available float32, splitActive bool) float32 {
	minW := kit.PanelMinWidth
	if splitActive {
		minW = splitPanelMinWidth
	}
	if sid == "" {
		if a.Prefs.PanelWidth > 0 {
			return max(a.Prefs.PanelWidth, minW)
		}
		return kit.PanelDefaultWidth
	}
	if a.Panels.SessionPanels != nil {
		if st := a.Panels.SessionPanels[sid]; st != nil && st.Width > 0 {
			return max(st.Width, minW)
		}
	}
	if a.Prefs.PanelSessions != nil {
		if saved, ok := a.Prefs.PanelSessions[sid]; ok && saved.Width > 0 {
			return max(saved.Width, minW)
		}
	}
	if available > 0 {
		if splitActive {
			return min(kit.PanelDefaultWidth, float32(math.Round(float64(available*splitPanelDefaultShare))))
		}
		return float32(math.Round(float64(available * paneDefaultShare)))
	}
	return kit.PanelDefaultWidth
}

func (a *view) ensureSessionPanelWidthSlot(sid string) *state.SessionPanelState {
	if a.Panels.SessionPanels == nil {
		a.Panels.SessionPanels = map[string]*state.SessionPanelState{}
	}
	st := a.Panels.SessionPanels[sid]
	if st == nil {
		var savedW float32
		if a.Prefs.PanelSessions != nil {
			savedW = a.Prefs.PanelSessions[sid].Width
		}
		st = &state.SessionPanelState{Width: savedW, VerticalShare: paneDefaultShare}
		a.Panels.SessionPanels[sid] = st
	}
	if st.VerticalShare <= 0 {
		st.VerticalShare = paneDefaultShare
	}
	return st
}

// ShouldStackSinglePanel 判断单屏主窗口工作区宽度不足以同时容纳最小对话列与最小面板列时，是否应采用对话在上、面板在下的上下排轴向。
// 判定仅依赖几何尺寸与非全屏态，不绑定 PanelOpen，确保面板在窄窗执行关闭动画期间仍留在底部平滑收起，不会中途跳回右侧并排。
func ShouldStackSinglePanel(a *state.App, availableW, stageH float32, maximized bool) bool {
	if a == nil || maximized {
		return false
	}
	if availableW <= 0 || availableW >= kit.ContentMinWidth+kit.PanelMinWidth {
		return false
	}
	return stageH <= 0 || stageH >= paneStackedChatMin+paneStackedPanelMin+paneStackedGap
}

// SingleStackedPanelHeight 按当前会话 VerticalShare 计算单屏上下排时的面板高度并夹紧到安全上下界。
func SingleStackedPanelHeight(a *state.App, stageH float32) float32 {
	if stageH <= 0 {
		return paneStackedPanelMin
	}
	share := paneDefaultShare
	if a != nil && a.Panels.SessionPanels != nil {
		if st := a.Panels.SessionPanels[a.CurrentID]; st != nil && st.VerticalShare > 0 {
			share = min(paneMaxShare, max(paneMinShare, st.VerticalShare))
		}
	}
	maxH := max(paneStackedPanelMin, stageH-paneStackedChatMin-paneStackedGap)
	return min(maxH, max(paneStackedPanelMin, float32(math.Round(float64(stageH*share)))))
}

// BuildMainStageLayout 在主卡片内维护稳定的「对话舞台 + 可选底部堆叠面板」槽位树：
// 无论横排与上下排切换还是面板开合，chatContent 始终留在同一父节点路径下，避免重挂载导致欢迎页入场动效重播或输入框丢焦。
func BuildMainStageLayout(a *state.App, h *Host, c *ui.Context, p theme.Palette, stageH, panelProgress float32, stacked, compact bool, chatContent func()) {
	v := &view{App: a, host: h.orEmpty()}
	var panelH, shownH float32
	if stacked {
		v.pruneDisabledPluginTabs(c)
		panelH = SingleStackedPanelHeight(a, stageH)
		shownH = kit.SplitShellWidth(panelH, panelProgress)
		a.Panels.PanelLastBodyW = 0
	}
	showPanel := stacked && shownH >= 1
	if stacked && !showPanel && !a.Panels.PanelOpen {
		a.Panels.PanelRect = ui.Rect{}
	}
	canVertResize := stacked && a.Panels.PanelOpen && panelProgress >= 0.99 && stageH >= paneStackedChatMin+paneStackedPanelMin+paneStackedGap
	if !canVertResize && a.Panels.SessionPanels != nil {
		if st := a.Panels.SessionPanels[a.CurrentID]; st != nil {
			st.VertDragActive, st.VertDragDeltaY = false, 0
		}
	}

	host := ui.Box(c.Key("single-stacked-host")).Grow(1).MinWidth(0).FillHeight()
	host.Children(func() {
		col := ui.Column(c.Key("single-stacked-col")).Fill()
		if showPanel {
			col.Gap(paneStackedGap)
		}
		col.Children(func() {
			ui.Row(c.Key("single-stacked-chat")).Grow(1).MinHeight(0).FillWidth().AlignItems(ui.Stretch).Children(chatContent)
			if showPanel {
				bodyH := max(float32(0), panelH-1)
				shell := ui.Column(c.Key("panel-shell")).Height(shownH).Shrink(0).FillWidth().
					Background(p.Shell).BorderWidth(1, 0, 0, 0).BorderColor(p.LineFloat).Clip().Bind(&a.Panels.PanelHandle)
				if !a.Panels.PanelOpen {
					shell.IgnoreInput(true)
				}
				a.Panels.PanelRect = shell.Bounds()
				shell.Children(func() {
					// 内部保持目标定高并由外层按 shownH 裁切，避免开合滑行期间开始页居中抖动或终端逐帧触发 SIGWINCH。
					body := ui.Column(c.Key("panel-body")).Height(bodyH).Shrink(0).FillWidth().Background(p.Shell)
					if panelProgress < 0.999 {
						scrim := p.Shell.Alpha(1 - panelProgress)
						body.DrawOver(func(painter *ui.Painter, r ui.Rect) {
							painter.Fill(r, scrim, 0)
						})
					}
					if !a.Panels.PanelOpen {
						body.IgnoreInput(true)
					}
					body.Children(func() {
						ui.Row(c.Key("panel-stacked-header")).Height(kit.MainToolbarHeight).Shrink(0).FillWidth().
							AlignItems(ui.Center).Padding(0, 8, 0, 10).
							BorderWidth(0, 0, 1, 0).BorderColor(p.LineFloat).Children(func() {
							v.buildPanelHeaderControls(c, p, compact, p.Shell)
						})
						v.buildPanelPane(c, p, 0)
					})
				})
			}
		})

		// 纵向拖拽调高热区：严格遵守 MyGo !held 与 PressCanceled 双路径清态。
		if canVertResize {
			st := v.ensureSessionPanelWidthSlot(a.CurrentID)
			m := locales.In(c.Locale())
			chatH := max(float32(0), stageH-panelH-paneStackedGap)
			hit := ui.Box(c.Key("single-panel-vert-resizer")).Absolute().
				Left(0).Right(0).Top(max(float32(0), chatH-2)).Height(paneSplitterHit).
				ZIndex(20).Cursor(ui.CursorResizeRow).Role(ui.RoleSplitter).Label(m.PanelResizeLabel())
			_, dy, held := hit.Dragged()
			switch {
			case hit.PressCanceled():
				st.VertDragActive, st.VertDragDeltaY = false, 0
			case hit.DoubleClicked():
				st.VertDragActive, st.VertDragDeltaY = false, 0
				st.VerticalShare = paneDefaultShare
			case held:
				if !st.VertDragActive {
					st.VertDragActive = true
					st.VertDragStartH = panelH
					st.VertDragDeltaY = 0
				}
				st.VertDragDeltaY += dy
				if math.Abs(float64(st.VertDragDeltaY)) > 1 && stageH > 0 {
					maxH := max(paneStackedPanelMin, stageH-paneStackedChatMin-paneStackedGap)
					nextH := min(maxH, max(paneStackedPanelMin, st.VertDragStartH-st.VertDragDeltaY))
					st.VerticalShare = min(paneMaxShare, max(paneMinShare, nextH/stageH))
				}
			default:
				if st.VertDragActive {
					st.VertDragActive, st.VertDragDeltaY = false, 0
				}
			}
		}
	})
}

// BuildSingleStackedLayout 在单屏窄窗下渲染「对话在上、面板在下」的上下排容器（4px 间距、自带标签行与纵向拖拽调高）。
func BuildSingleStackedLayout(a *state.App, h *Host, c *ui.Context, p theme.Palette, stageH, panelProgress float32, compact bool, chatContent func()) {
	BuildMainStageLayout(a, h, c, p, stageH, panelProgress, true, compact, chatContent)
}

func (a *view) buildPanelPane(c *ui.Context, p theme.Palette, frozenTermW float32) {
	tab := a.ActivePanelTab()
	if tab == nil {
		if !a.Panels.PanelOpen {
			ui.Box(c.Key("panel-empty")).Grow(1).MinHeight(0).FillWidth()
			return
		}
		a.buildPanelStartPane(c, nil, p)
		return
	}
	a.buildSinglePanelTabContent(c, tab, p, frozenTermW)
}

func (a *view) buildSinglePanelTabContent(c *ui.Context, tab *state.PanelTab, p theme.Palette, frozenTermW float32) {
	switch tab.Kind {
	case state.PanelStart:
		a.buildPanelStartPane(c, tab, p)
	case state.PanelFiles:
		files.BuildFilesPane(a.App, a.host.Files, c, tab, p)
	case state.PanelPreview:
		preview.BuildPreviewPane(a.App, a.host.Preview, c, tab, p)
	case state.PanelGit:
		git.BuildGitPane(a.App, a.host.Git, c, tab, p)
	case state.PanelSkinStudio:
		skinstudio.BuildSkinStudioPane(a.App, a.host.SkinStudio, c, tab, p)
	case state.PanelReview:
		preview.BuildReviewPane(a.App, a.host.Preview, c, tab, p)
	case state.PanelPlan:
		plan.BuildPlanPane(a.App, a.host.Plan, c, tab, p)
	case state.PanelTasks:
		a.buildTasksPane(c, p)
	case state.PanelTrace:
		a.buildTracePane(c, p)
	case state.PanelTerminal, "":
		terminal.BuildTerminalPane(a.App, a.host.Terminal, c, tab, p, frozenTermW)
	default:
		a.buildPluginPanelTabContent(c, tab, p)
	}
}

// buildPanelStartPane 画对齐旧 Plume PanelStart 的开始页：
// 居中展示所有可用面板卡片，含主题浅底图标块、标题与说明、右侧键帽式快捷键；点击一项即在当前标签启动该面板。
func (a *view) buildPanelStartPane(c *ui.Context, tab *state.PanelTab, p theme.Palette) {
	a.buildPanelStartPaneScoped(c, tab, a.currentPanelSessionID(), "", p, nil)
}

func (a *view) buildPanelStartPaneScoped(c *ui.Context, tab *state.PanelTab, sid, keyPrefix string, p theme.Palette, onLaunch func(state.PanelTabKind)) {
	m := locales.In(c.Locale())
	entries := a.availablePanelCatalog(sid, m)
	key := keyPrefix + "panel-start-scroll"
	if tab != nil {
		key = fmt.Sprintf("%spanel-start-scroll-%d", keyPrefix, tab.Id)
	}
	var startScroll *ui.ScrollState
	if tab != nil {
		startScroll = &tab.StartScroll
	}
	var viewportH float32
	layout.NativeScroll(c, p, key, startScroll, layout.NativeScrollOptions{
		Reduced:         a.ReduceMotion(c),
		TopInset:        6,
		BottomInset:     6,
		OnScrollElement: func(sc ui.Element) { viewportH = sc.Bounds().H },
	}, func() {
		if viewportH <= 0 {
			_, winH := c.Size()
			if winH > kit.MainToolbarHeight+kit.CardInset*2 {
				viewportH = winH - kit.MainToolbarHeight - kit.CardInset*2
			}
		}
		// 用 MinHeight(viewportH) + 上下 Spacer 复刻 CSS my-auto：放得下时上下居中，溢出时贴顶往下滚。
		ui.Column(c).FillWidth().MinHeight(viewportH).AlignItems(ui.Center).Padding(32, 20).Children(func() {
			ui.Spacer(c)
			ui.Column(c.Key(keyPrefix + "panel-start-inner")).FillWidth().MaxWidth(400).AlignItems(ui.Center).Gap(14).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Icon(c, icons.Compass).Size(14, 14).TextColor(p.InkFaint)
					ui.Text(c, m.PanelToggleOpen()).FontSize(13).TextColor(p.InkFaint).SingleLine()
				})
				ui.Column(c.Key(keyPrefix+"panel-start-card")).FillWidth().Radius(p.RCard).Border(1, p.Line).Background(p.Card).Clip().Children(func() {
					for i, item := range entries {
						entry := item
						row := ui.ButtonBase(c.Key(keyPrefix+"panel-start-item-"+string(entry.kind))).FillWidth().
							Padding(8, 12).Cursor(ui.CursorPointer).Label(entry.title)
						if entry.description != "" {
							row.Tooltip(entry.title + "\n" + entry.description)
						} else {
							row.Tooltip(entry.title)
						}
						if i > 0 {
							row.BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
						}
						bg := ui.Transparent
						if row.Pressed() {
							bg = p.Elevated
						} else if row.Hovered() {
							bg = p.CardHover
						}
						p.Hover(row.Background(bg))
						row.Children(func() {
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
								ui.Box(c).Size(28, 28).Shrink(0).Radius(p.RBtn).Background(p.AccentDim).Center().Children(func() {
									ui.Icon(c, entry.icon).Size(16, 16).TextColor(p.Accent)
								})
								ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
									ui.Text(c, entry.title).FontSize(14).TextColor(p.Ink).SingleLine()
									if entry.description != "" {
										ui.Text(c, entry.description).FontSize(12).TextColor(p.InkMuted).SingleLine()
									}
								})
								if len(entry.shortcutKeys) > 0 {
									ui.Row(c).Shrink(0).Gap(2).AlignItems(ui.Center).Children(func() {
										for _, k := range entry.shortcutKeys {
											ui.Box(c).MinWidth(20).Height(20).Padding(0, 4).Radius(p.RSM).
												BorderWidth(1, 1, 2, 1).BorderColor(p.Line).Center().Children(func() {
												ui.Text(c, k).FontSize(12).TextColor(p.InkMuted).SingleLine()
											})
										}
									})
								}
							})
						})
						row.OnClick(func() {
							if onLaunch != nil {
								onLaunch(entry.kind)
								return
							}
							a.launchPanelKind(c, entry.kind)
						})
					}
				})
			})
			ui.Spacer(c)
		})
	})
}
