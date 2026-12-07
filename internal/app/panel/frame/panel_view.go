// panel_view.go 渲染右侧面板外框、窗格路由、极简开始页入口列表与面板内二级工具栏按钮。
package frame

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/panel/files"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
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

// defaultSessionPanelWidth 基于与侧栏开合/拖拽无关的窗口基准宽计算未拖过宽度时的默认面板宽：
// 宽窗（>= CompactWindowWidth）按默认侧栏宽折算参考工作区，避免收起或拖动侧栏时右侧面板跳宽；
// 窄窗（无常驻侧栏）直接按窗口净宽计算。
func defaultSessionPanelWidth(windowWidth float32, splitActive bool) float32 {
	if windowWidth <= 0 {
		return kit.PanelDefaultWidth
	}
	var refAvail float32
	if windowWidth < kit.CompactWindowWidth {
		refAvail = max(float32(0), windowWidth-2*kit.CardInset)
	} else {
		refAvail = max(float32(0), windowWidth-kit.SidebarDefaultWidth-kit.CardInset)
	}
	if refAvail <= 0 {
		return kit.PanelDefaultWidth
	}
	if splitActive {
		return min(kit.PanelDefaultWidth, float32(math.Round(float64(refAvail*splitPanelDefaultShare))))
	}
	return float32(math.Round(float64(refAvail * paneDefaultShare)))
}

// sessionPanelPreferredWidth 严格按当前会话解析面板宽度，不再读写全局 Prefs.PanelWidth 互相覆盖；
// 已建会话未拖过宽度时按窗口基准宽取单屏 40% / 双分屏 30%（上限 420px）；空白页（sid == ""）沿用 Prefs.PanelWidth。
func (a *view) sessionPanelPreferredWidth(sid string, windowWidth float32, splitActive bool) float32 {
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
	return defaultSessionPanelWidth(windowWidth, splitActive)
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

// buildPanelStartPane 渲染极简无底框单行开始页列表：贴顶排开全部可用面板入口，
// 左侧纯中性线形图标与标题平齐，右侧极淡纯文字快捷键提示，详细说明收纳进悬停 Tooltip。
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
	reduced := p.Reduced || a.ReduceMotion(c)
	colorAnim := ui.Animation{Duration: 160 * time.Millisecond, Ease: ui.EaseOut, NonMotion: true}

	layout.NativeScroll(c, p, key, startScroll, layout.NativeScrollOptions{
		Reduced:     reduced,
		TopInset:    6,
		BottomInset: 6,
	}, func() {
		ui.Column(c).FillWidth().AlignItems(ui.Start).Children(func() {
			ui.Column(c.Key(keyPrefix+"panel-start-inner")).FillWidth().MaxWidth(420).
				Padding(theme.Space12, theme.Space12, theme.Space16, theme.Space12).Gap(theme.Space2).Children(func() {
				for _, item := range entries {
					entry := item
					rowKey := keyPrefix + "panel-start-item-" + string(entry.kind)
					row := ui.ButtonBase(c.Key(rowKey)).FillWidth().Height(theme.HeightLG).
						Padding(0, theme.Space10).Radius(p.RBtn).Cursor(ui.CursorPointer).Label(entry.title)
					if entry.description != "" {
						theme.AttachTooltip(c, row, entry.description, theme.TooltipLeft)
					}
					hovered := row.Hovered()
					pressed := row.Pressed()
					bg := ui.Transparent
					if pressed {
						bg = p.Elevated
					} else if hovered {
						bg = p.CardHover
					}
					p.Hover(row.Background(bg))
					theme.ApplyPressMotion(row, pressed, reduced)

					targetIconFg := p.Icon
					targetHintFg := p.InkFaint
					if hovered || pressed {
						targetIconFg = p.Ink
						targetHintFg = p.InkMuted
					}
					iconFg := p.AnimateColor(row, "icon-fg", targetIconFg, colorAnim)
					hintFg := p.AnimateColor(row, "hint-fg", targetHintFg, colorAnim)

					row.Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space10).Children(func() {
							ui.Box(c).Width(18).Shrink(0).Center().Children(func() {
								kit.AnimatedIcon(c, keyPrefix+"panel-start-ic-"+string(entry.kind), entry.icon, 15, iconFg, hovered, reduced)
							})
							ui.Text(c, entry.title).FontSize(theme.FontBody).FontWeight(theme.WeightRegular).
								TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
							if entry.shortcutHint != "" {
								ui.Text(c, entry.shortcutHint).FontSize(theme.FontLabel).FontFeatures("tnum").
									TextColor(hintFg).SingleLine().Shrink(0)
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
	})
}
