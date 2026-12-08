// panel_view.go 渲染右侧面板外框、窗格路由、会话默认宽度计算与激活标签响应式切换。
package frame

import (
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/panel/files"
	"plume/internal/app/panel/git"
	"plume/internal/app/panel/plan"
	"plume/internal/app/panel/preview"
	"plume/internal/app/panel/terminal"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

type panelPaneIdentity struct {
	open       bool
	tabID      int
	kind       state.PanelTabKind
	pluginOK   bool
	startSID   string
	startCWD   string
	catalogSig string
}

// buildPanel 画合体圆角卡片右半边的侧边面板：常规与展开/折叠过渡期间按动画进度裁宽度并平滑淡隐左侧 1px 分隔线，
// 拖拽或展开滑行期间冻结终端宽度以避免反复触发 SIGWINCH；完全落位全屏态后撑满工作区且隐藏左侧分隔线。
func (a *view) buildPanel(p theme.Palette, innerPanelW, panelProgress, maxProgress float32, inCardHeader, compact bool, toggleRightPad float32) {
	a.pruneDisabledPluginTabs(false)
	fullyMaximized := maxProgress >= 1 && panelProgress >= 1 && a.Panels.PanelOpen && a.Panels.PanelHeader.Maximized
	maxMoving := maxProgress > 0 && !fullyMaximized
	fullInnerW := kit.SplitShellWidth(innerPanelW, 1)
	width := kit.SplitShellWidth(innerPanelW, panelProgress)
	if !fullyMaximized && width < 0.5 && !a.Panels.PanelOpen {
		a.Panels.PanelLastBodyW = 0
		a.Panels.PanelRect = ui.Rect{}
		ui.Box().Key("panel-shell").Ref(&a.Panels.PanelHandle).Style(
			s.Width(0), s.NoShrink(true), s.Height(s.Fill), s.Overflow(s.Clip),
		)
		return
	}
	bodyW := max(float32(0), fullInnerW-1)
	if fullyMaximized {
		bodyW = max(float32(0), fullInnerW)
	}
	shellAttrs := []s.Attr{
		s.Height(s.Fill), s.Align(s.Stretch), s.Background(p.Shell), s.Overflow(s.Clip),
	}
	if fullyMaximized {
		shellAttrs = append(shellAttrs, s.Grow(1), s.MinWidth(0))
	} else {
		borderAlpha := max(float32(0), 1-maxProgress)
		shellAttrs = append(shellAttrs,
			s.Width(width), s.NoShrink(true),
			s.BorderWidth(0, 0, 0, 1), s.BorderColor(p.LineFloat.Alpha(borderAlpha)),
		)
	}
	shell := ui.Row().Key("panel-shell").Ref(&a.Panels.PanelHandle).Style(shellAttrs...)
	shellSize := shell.Size()
	layoutRev := a.Signals.Signal(kit.DomainLayout)
	ui.Effect(func() {
		_ = shellSize.Get()
		_ = layoutRev.Get()
		if shell.Valid() {
			a.Panels.PanelRect = shell.Bounds()
			if a.Panels.PanelRect.W > 0 && !a.Panels.PanelResizer.Dragging && !a.SidebarResizer.Dragging && !maxMoving {
				if fullyMaximized {
					a.Panels.PanelLastBodyW = a.Panels.PanelRect.W
				} else {
					a.Panels.PanelLastBodyW = max(float32(0), a.Panels.PanelRect.W-1)
				}
			}
		}
	})

	frozenTermW := float32(0)
	if fullyMaximized {
		if a.Panels.PanelRect.W > 0 {
			a.Panels.PanelLastBodyW = a.Panels.PanelRect.W
		} else {
			a.Panels.PanelLastBodyW = bodyW
		}
	} else if a.Panels.PanelResizer.Dragging || a.SidebarResizer.Dragging || maxMoving {
		if maxMoving {
			frozenTermW = a.Panels.PanelLastBodyW
		}
	} else {
		a.Panels.PanelLastBodyW = bodyW
	}

	shell.Children(func() {
		bodyAttrs := []s.Attr{s.Height(s.Fill), s.Background(p.Shell)}
		if fullyMaximized {
			bodyAttrs = append(bodyAttrs, s.Grow(1), s.MinWidth(0), s.Width(s.Fill))
		} else {
			bodyAttrs = append(bodyAttrs, s.Width(bodyW), s.NoShrink(true))
		}
		body := ui.Column().Key("panel-body").Style(bodyAttrs...).IgnoreInput(func() bool {
			_ = a.Signals.Watch(kit.DomainPanel)
			return !a.Panels.PanelOpen
		})
		// 面板底色是不透明的 p.Shell：用 DrawOver 盖同色半透明遮罩与整组 Opacity 视觉等价，
		// 同时彻底消除滑行期间每帧重建离屏 Canvas/Metal 纹理的显存与内存抖动。
		if !fullyMaximized && panelProgress < 0.999 {
			scrim := p.Shell.Alpha(1 - panelProgress)
			body.DrawOver(func(painter *ui.Painter, r ui.Rect) {
				painter.Fill(r, scrim, 0)
			})
		}
		body.Children(func() {
			if inCardHeader {
				topRow := ui.Row().Key("panel-top-row").Style(
					s.Height(kit.MainToolbarHeight), s.NoShrink(true), s.Width(s.Fill),
					s.Align(s.Stretch), s.Overflow(s.Clip),
					s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineFloat),
				)
				topRow.Children(func() {
					if fullyMaximized {
						ui.Row().Key("panel-top-inner").Style(
							s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Center),
							s.Padding(0, toggleRightPad, 0, 10),
						).Children(func() {
							a.buildPanelHeaderControls(p, compact, p.Shell, panelProgress < 1 || maxMoving)
						})
						return
					}
					fullClipW := max(float32(0), bodyW-toggleRightPad)
					clipW := max(float32(0), max(float32(0), width-1)-toggleRightPad)
					ui.Row().Key("panel-top-clip").Style(
						s.Width(clipW), s.NoShrink(true), s.Height(s.Fill), s.Align(s.Stretch), s.Overflow(s.Clip),
					).Children(func() {
						ui.Row().Key("panel-top-inner").Style(
							s.Width(fullClipW), s.NoShrink(true), s.Height(s.Fill), s.Align(s.Center),
							s.Padding(0, 0, 0, 10),
						).Children(func() {
							a.buildPanelHeaderControls(p, compact, p.Shell, panelProgress < 1 || maxMoving)
						})
					})
				})
			}
			a.buildPanelPane(p, bodyW, frozenTermW)
			if panelProgress >= 1 && !maxMoving && a.Panels.PanelOpen && a.host.pendingTermFocusID != 0 {
				if tab := a.ActivePanelTab(); tab != nil && tab.Id == a.host.pendingTermFocusID && tab.Kind == state.PanelTerminal && tab.Term != nil {
					a.host.pendingTermFocusID = 0
					if c := currentUIContext(); c != nil {
						t := tab
						c.Post(func() {
							if t.Handle.Valid() {
								t.Handle.Focus()
							}
						})
					} else if tab.Handle.Valid() {
						tab.Handle.Focus()
					}
				}
			}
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

func (a *view) startCatalogSignature(sid string) string {
	entries := a.availablePanelCatalog(sid, locales.In(currentLocale()))
	var sb strings.Builder
	for i, e := range entries {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(string(e.kind))
	}
	return sb.String()
}

func (a *view) buildPanelPane(p theme.Palette, bodyW, frozenTermW float32) {
	ui.DynamicOn(func() panelPaneIdentity {
		_ = a.Signals.Watch(kit.DomainPanel)
		_ = a.Signals.Watch(kit.DomainPlugins)
		a.pruneDisabledPluginTabs(false)
		tab := a.ActivePanelTab()
		if tab == nil {
			if !a.Panels.PanelOpen {
				return panelPaneIdentity{open: false}
			}
			sid := a.currentPanelSessionID()
			return panelPaneIdentity{
				open:       true,
				kind:       state.PanelStart,
				startSID:   sid,
				startCWD:   a.SessionCWD(sid),
				catalogSig: a.startCatalogSignature(sid),
			}
		}
		id := panelPaneIdentity{
			open:     a.Panels.PanelOpen,
			tabID:    tab.Id,
			kind:     tab.Kind,
			pluginOK: true,
		}
		if tab.Kind == state.PanelStart {
			sid := a.currentPanelSessionID()
			id.startSID = sid
			id.startCWD = a.SessionCWD(sid)
			id.catalogSig = a.startCatalogSignature(sid)
		} else if !isBuiltinPanelKind(tab.Kind) {
			id.pluginOK = a.RT != nil && a.RT.Plugins != nil && a.RT.Plugins.PanelTabContributorFor(string(tab.Kind), locales.Messages{}) != nil
		}
		return id
	}, func(id panelPaneIdentity) {
		if !id.open && id.tabID == 0 {
			ui.Box().Key("panel-empty").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
			return
		}
		tab := a.ActivePanelTab()
		if tab == nil {
			if !a.Panels.PanelOpen {
				ui.Box().Key("panel-empty").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
				return
			}
			a.buildPanelStartPane(nil, p)
			return
		}
		a.buildSinglePanelTabContent(tab, p, bodyW, frozenTermW)
	})
}

func (a *view) buildSinglePanelTabContent(tab *state.PanelTab, p theme.Palette, bodyW, frozenTermW float32) {
	switch tab.Kind {
	case state.PanelStart:
		a.buildPanelStartPane(tab, p)
	case state.PanelFiles:
		files.BuildFilesPane(a.App, a.host.Files, tab, p)
	case state.PanelPreview:
		preview.BuildPreviewPane(a.App, a.host.Preview, tab, p)
	case state.PanelGit:
		git.BuildGitPane(a.App, a.host.Git, tab, p)
	case state.PanelReview:
		preview.BuildReviewPane(a.App, a.host.Preview, tab, p)
	case state.PanelPlan:
		plan.BuildPlanPane(a.App, a.host.Plan, tab, p)
	case state.PanelTasks:
		a.buildTasksPane(p)
	case state.PanelTrace:
		a.buildTracePane(p, bodyW)
	case state.PanelTerminal, "":
		a.ensureTerminalToggleWiring()
		terminal.BuildTerminalPane(a.App, a.host.Terminal, tab, p, frozenTermW)
	default:
		a.buildPluginPanelTabContent(tab, p, bodyW)
	}
}
