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
	"plume/internal/app/panel/terminal"
	"plume/internal/app/state"
)

// buildPanel 画合体圆角卡片右半边的侧边面板：常规与展开/折叠过渡期间按动画进度裁宽度并平滑淡隐左侧 1px 分隔线，
// 拖拽或展开滑行期间冻结终端宽度以避免反复触发 SIGWINCH；完全落位全屏态后撑满工作区且隐藏左侧分隔线。
func (a *view) buildPanel(c *ui.Context, p theme.Palette, innerPanelW, panelProgress, maxProgress float32, inCardHeader, compact bool, toggleRightPad float32) {
	a.pruneDisabledPluginTabs(c)
	fullyMaximized := maxProgress >= 1 && panelProgress >= 1 && a.Panels.PanelOpen && a.Panels.PanelHeader.Maximized
	maxMoving := maxProgress > 0 && !fullyMaximized
	fullInnerW := kit.SplitShellWidth(innerPanelW, 1)
	width := kit.SplitShellWidth(innerPanelW, panelProgress)
	if !fullyMaximized && width < 0.5 && !a.Panels.PanelOpen {
		a.Panels.PanelLastBodyW = 0
		ui.Box(c.Key("panel-shell")).Width(0).Shrink(0).FillHeight().Clip().Bind(&a.Panels.PanelHandle)
		return
	}
	bodyW := max(float32(0), fullInnerW-1)
	if fullyMaximized {
		bodyW = max(float32(0), fullInnerW)
	}
	shell := ui.Row(c.Key("panel-shell")).FillHeight().AlignItems(ui.Stretch).
		Background(p.Shell).Clip().Bind(&a.Panels.PanelHandle)
	if fullyMaximized {
		shell.Grow(1).MinWidth(0)
	} else {
		borderAlpha := max(float32(0), 1-maxProgress)
		shell.Width(width).Shrink(0).BorderWidth(0, 0, 0, 1).BorderColor(p.LineFloat.Alpha(borderAlpha))
	}
	a.Panels.PanelRect = shell.Bounds()
	frozenTermW := float32(0)
	if fullyMaximized {
		if a.Panels.PanelRect.W > 0 {
			a.Panels.PanelLastBodyW = a.Panels.PanelRect.W
		} else {
			a.Panels.PanelLastBodyW = bodyW
		}
	} else if a.Panels.PanelResizer.Dragging || a.SidebarResizer.Dragging || maxMoving {
		frozenTermW = a.Panels.PanelLastBodyW
	} else {
		a.Panels.PanelLastBodyW = bodyW
	}
	shell.Children(func() {
		body := ui.Column(c.Key("panel-body")).FillHeight().Background(p.Shell)
		if fullyMaximized {
			body.Grow(1).MinWidth(0).FillWidth()
		} else {
			body.Width(bodyW).Shrink(0)
		}
		// 面板底色是不透明的 p.shell：用 DrawOver 盖同色半透明遮罩与整组 Opacity 视觉等价，
		// 同时彻底消除滑行期间每帧重建离屏 Canvas/Metal 纹理的显存与内存抖动。
		if !fullyMaximized && panelProgress < 0.999 {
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
					a.buildPanelHeaderControls(c, p, compact, p.Shell, maxMoving)
				})
			}
			a.buildPanelPane(c, p, bodyW, frozenTermW)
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

func (a *view) buildPanelPane(c *ui.Context, p theme.Palette, bodyW, frozenTermW float32) {
	tab := a.ActivePanelTab()
	if tab == nil {
		if !a.Panels.PanelOpen {
			ui.Box(c.Key("panel-empty")).Grow(1).MinHeight(0).FillWidth()
			return
		}
		a.buildPanelStartPane(c, nil, p)
		return
	}
	a.buildSinglePanelTabContent(c, tab, p, bodyW, frozenTermW)
}

func (a *view) buildSinglePanelTabContent(c *ui.Context, tab *state.PanelTab, p theme.Palette, bodyW, frozenTermW float32) {
	switch tab.Kind {
	case state.PanelStart:
		a.buildPanelStartPane(c, tab, p)
	case state.PanelFiles:
		files.BuildFilesPane(a.App, a.host.Files, c, tab, p)
	case state.PanelPreview:
		preview.BuildPreviewPane(a.App, a.host.Preview, c, tab, p)
	case state.PanelGit:
		git.BuildGitPane(a.App, a.host.Git, c, tab, p)
	case state.PanelReview:
		preview.BuildReviewPane(a.App, a.host.Preview, c, tab, p)
	case state.PanelPlan:
		plan.BuildPlanPane(a.App, a.host.Plan, c, tab, p)
	case state.PanelTasks:
		a.buildTasksPane(c, p)
	case state.PanelTrace:
		a.buildTracePane(c, p, bodyW)
	case state.PanelTerminal, "":
		terminal.BuildTerminalPane(a.App, a.host.Terminal, c, tab, p, frozenTermW)
	default:
		a.buildPluginPanelTabContent(c, tab, p, bodyW)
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
