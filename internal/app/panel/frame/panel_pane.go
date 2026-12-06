// panel_pane.go 实现双会话分屏下的按屏独立面板几何（横排/上下排/独占）、会话态快照与面板开关/顶栏标签控件。
package frame

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// PanePanelArrangement 表示单个分屏窗格内面板区的排布模式（对齐 Electron panelArrangement）。
type PanePanelArrangement uint8

const (
	ArrangeRow    PanePanelArrangement = iota // 左右并排（paneW >= 420 + 300 + 4）
	ArrangeColumn                             // 上下堆叠（paneW < 724 且 paneH >= 260 + 150 + 4）
	ArrangeSingle                             // 单面板独占（全屏或紧凑窄窗）
)

const (
	paneStackedChatMin  float32 = 260
	paneStackedPanelMin float32 = 150
	paneStackedGap      float32 = 4
	paneDefaultShare    float32 = 0.4
	paneMinShare        float32 = 0.15
	paneMaxShare        float32 = 0.85
	paneSplitterHit     float32 = 9
)

// PanePanelGeometry 描述单个分屏窗格内对话区与独立面板区的当帧像素几何。
type PanePanelGeometry struct {
	Shown       bool
	Maximized   bool
	Arrangement PanePanelArrangement
	PanelWidth  float32
	PanelHeight float32
	ChatWidth   float32
	ChatHeight  float32
}

type sessionPanelSnap struct {
	open      bool
	maximized bool
	width     float32
	vertShare float32
	tabs      []*state.PanelTab
	activeID  int
	live      *state.SessionPanelState
}

func (a *view) ensureSessionPanelState(sid string) *state.SessionPanelState {
	if a.Panels.SessionPanels == nil {
		a.Panels.SessionPanels = map[string]*state.SessionPanelState{}
	}
	st := a.Panels.SessionPanels[sid]
	if st == nil {
		st = &state.SessionPanelState{
			Width:         a.Prefs.PanelWidth,
			VerticalShare: paneDefaultShare,
		}
		a.Panels.SessionPanels[sid] = st
	}
	if st.VerticalShare <= 0 {
		st.VerticalShare = paneDefaultShare
	}
	return st
}

func (a *view) snapshotSessionPanel(sid string) sessionPanelSnap {
	if sid == a.CurrentID {
		st := a.ensureSessionPanelState(sid)
		w := st.Width
		if w <= 0 {
			w = a.Prefs.PanelWidth
		}
		return sessionPanelSnap{
			open:      a.Panels.PanelOpen,
			maximized: a.Panels.PanelHeader.Maximized && a.Panels.PanelOpen,
			width:     w,
			vertShare: st.VerticalShare,
			tabs:      a.Panels.PanelTabs,
			activeID:  a.Panels.ActivePanelTabID,
			live:      st,
		}
	}
	if a.Panels.SessionPanels == nil {
		return sessionPanelSnap{vertShare: paneDefaultShare}
	}
	st := a.Panels.SessionPanels[sid]
	if st == nil {
		return sessionPanelSnap{vertShare: paneDefaultShare}
	}
	vs := st.VerticalShare
	if vs <= 0 {
		vs = paneDefaultShare
	}
	return sessionPanelSnap{
		open:      st.Open,
		maximized: st.Maximized && st.Open,
		width:     st.Width,
		vertShare: vs,
		tabs:      st.Tabs,
		activeID:  st.ActiveTabID,
		live:      st,
	}
}

func activeTabInSnap(snap sessionPanelSnap) *state.PanelTab {
	for _, tab := range snap.tabs {
		if tab != nil && tab.Id == snap.activeID {
			return tab
		}
	}
	for _, tab := range snap.tabs {
		if tab != nil {
			return tab
		}
	}
	return nil
}

// computePanePanelGeometry 按 Electron panel-layout.ts 算法计算单个分屏窗格的面板排布与尺寸。
func (a *view) computePanePanelGeometry(sid string, paneW, paneH float32, compact bool) PanePanelGeometry {
	snap := a.snapshotSessionPanel(sid)
	shown := snap.open
	single := compact || snap.maximized
	stacked := !single && paneW < kit.ContentMinWidth+kit.PanelMinWidth+paneStackedGap &&
		paneH >= paneStackedChatMin+paneStackedPanelMin+paneStackedGap

	arr := ArrangeRow
	if single {
		arr = ArrangeSingle
	} else if stacked {
		arr = ArrangeColumn
	}

	var panelW, panelH float32
	switch arr {
	case ArrangeSingle:
		panelW, panelH = paneW, paneH
	case ArrangeColumn:
		panelW = paneW
		share := min(paneMaxShare, max(paneMinShare, snap.vertShare))
		maxH := max(paneStackedPanelMin, paneH-paneStackedChatMin)
		panelH = min(maxH, max(paneStackedPanelMin, paneH*share))
	default:
		panelH = paneH
		desired := snap.width
		if desired <= 0 {
			desired = paneW * paneDefaultShare
		}
		desired = min(paneW*paneMaxShare, max(paneW*paneMinShare, desired))
		maxW := max(kit.PanelMinWidth, paneW-kit.ContentMinWidth)
		panelW = min(maxW, max(kit.PanelMinWidth, desired))
	}

	chatW, chatH := paneW, paneH
	if shown {
		switch arr {
		case ArrangeSingle:
			chatW, chatH = 0, 0
		case ArrangeRow:
			chatW = max(float32(0), paneW-panelW)
		case ArrangeColumn:
			chatH = max(float32(0), paneH-panelH-1)
		}
	}

	return PanePanelGeometry{
		Shown:       shown,
		Maximized:   snap.maximized,
		Arrangement: arr,
		PanelWidth:  panelW,
		PanelHeight: panelH,
		ChatWidth:   chatW,
		ChatHeight:  chatH,
	}
}

// buildPanePanelToggle 渲染归属单个分屏窗格的 28×28 面板开关按钮（点非焦点屏时先切焦再开合）。
func (a *view) buildPanePanelToggle(c *ui.Context, p theme.Palette, sid, keyPrefix string, focused bool, onFocus func()) {
	snap := a.snapshotSessionPanel(sid)
	m := locales.In(c.Locale())
	label := m.PanelToggleOpen()
	if snap.open {
		label = m.PanelToggleClose()
	}
	kit.SplitPaneToggleButton(c, keyPrefix+"panel-toggle", label, label, snap.open, true, a.ReduceMotion(c), p, func() {
		if (!focused || a.CurrentID != sid) && onFocus != nil {
			onFocus()
		}
		a.togglePanel(c)
	})
}

// buildPanePanelHeader 渲染单个分屏窗格内独立面板区的标签条与右端按钮（+、弹出、全屏及上下排收起按钮）。
func (a *view) buildPanePanelHeader(
	c *ui.Context,
	p theme.Palette,
	sid, keyPrefix string,
	focused, compact, stacked bool,
	fadeBg ui.Color,
	onFocus func(),
) {
	m := locales.In(c.Locale())
	snap := a.snapshotSessionPanel(sid)
	active := activeTabInSnap(snap)
	activeID := 0
	if active != nil {
		activeID = active.Id
	}
	ensureFocus := func() {
		if (!focused || a.CurrentID != sid) && onFocus != nil {
			onFocus()
		}
	}

	tabScroll := &a.Panels.PanelTabScroll
	if !focused && snap.live != nil {
		tabScroll = &snap.live.TabScroll
	}
	ui.Row(c.Key(keyPrefix + "panel-heading")).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(2).Children(func() {
		scroll := ui.ScrollHorizontal(c.Key(keyPrefix + "panel-tabs-scroll")).Scrollbars(false).TrackScroll(tabScroll).
			Role(ui.RoleTabList).Label(m.PanelTabListLabel()).
			Shrink(1).MinWidth(0).AlignItems(ui.Center).Gap(2)
		if focused {
			a.bindPanelTabScrollWheel(scroll, a.ReduceMotion(c))
			a.applyPanelTabFadeEdge(c, scroll, fadeBg)
		}
		scroll.Children(func() {
			for _, tab := range snap.tabs {
				if tab == nil {
					continue
				}
				a.buildPaneTabChip(c, p, tab, keyPrefix, tab.Id == activeID, ensureFocus)
			}
		})

		if a.hasAddablePanelInTabs(sid, snap.tabs, m) {
			var btnHandle *ui.Handle
			activeMenu := false
			if focused {
				btnHandle = &a.Panels.PanelAddBtnHandle
				activeMenu = a.Panels.PanelAddMenuOpen
			}
			kit.IconButton(c, p, kit.IconButtonSpec{
				Key:              keyPrefix + "panel-add-tab",
				Icon:             icons.Plus,
				Label:            m.PanelAddLabel(),
				Tooltip:          m.PanelAddLabel(),
				TooltipPlacement: kit.TooltipBottom,
				Size:             22,
				IconSize:         13,
				Radius:           p.RBtn,
				Active:           activeMenu,
				HasExpanded:      true,
				Expanded:         activeMenu,
				ShrinkZero:       true,
				Handle:           btnHandle,
				OnClick: func() {
					ensureFocus()
					next := !a.Panels.PanelAddMenuOpen
					a.CloseTransientPopovers()
					a.Panels.PanelAddMenuOpen = next
					a.Panels.PanelAddMenuIdx = -1
					if next {
						a.Panels.PanelAddMenuHandle.Focus(c)
					}
				},
			})
		}
	})

	showPopout := active != nil && active.Kind != state.PanelStart
	showFullScreen := !compact || snap.maximized
	ui.Row(c.Key(keyPrefix + "panel-top-actions")).Shrink(0).AlignItems(ui.Center).Gap(2).Children(func() {
		if showPopout {
			popID := active.Id
			a.panelTopActionButton(c, keyPrefix+"panel-popout-tab", m.PanelPopoutLabel(), icons.ExternalLink, p, func() {
				ensureFocus()
				a.host.PopoutPanelTab(c, popID)
			})
		}
		if showFullScreen {
			fullLabel := m.PanelFullScreenLabel()
			fullIcon := icons.Maximize2
			if snap.maximized {
				fullLabel = m.PanelExitFullScreenLabel()
				fullIcon = icons.Minimize2
			}
			a.panelTopActionButton(c, keyPrefix+"panel-maximize-tab", fullLabel, fullIcon, p, func() {
				ensureFocus()
				a.togglePanelMaximized(c)
			})
		}
		if stacked {
			a.buildPanePanelToggle(c, p, sid, keyPrefix+"stacked-", focused, onFocus)
		}
	})
}

func (a *view) hasAddablePanelInTabs(sid string, tabs []*state.PanelTab, m locales.Messages) bool {
	for _, entry := range a.availablePanelCatalog(sid, m) {
		if entry.multiple {
			return true
		}
		found := false
		for _, t := range tabs {
			if t != nil && t.Kind == entry.kind {
				found = true
				break
			}
		}
		if !found {
			return true
		}
	}
	return false
}

func (a *view) buildPaneTabChip(c *ui.Context, p theme.Palette, tab *state.PanelTab, keyPrefix string, current bool, ensureFocus func()) {
	m := locales.In(c.Locale())
	label := a.panelTabLabelFor(tab, m)
	chip := ui.Row(c.Key(fmt.Sprintf("%spanel-tab-%d", keyPrefix, tab.Id))).Height(26).Shrink(0).AlignItems(ui.Center).
		Padding(0, 2, 0, 0).Radius(p.RBtn)
	hovered := chip.Hovered()
	bg := ui.Transparent
	fg := p.InkFaint
	if current {
		bg = p.CardHover
		fg = p.Ink
	} else if hovered {
		bg = p.CardHover
		fg = p.InkMuted
	}
	p.Hover(chip.Background(bg))
	tabID := tab.Id
	closeLabel := m.PanelCloseTabLabel(label)
	chip.Children(func() {
		mainBtn := ui.ButtonBase(c.Key(fmt.Sprintf("%spanel-tab-btn-%d", keyPrefix, tabID))).
			Height(26).Padding(0, 4, 0, 8).Cursor(ui.CursorPointer).Label(label)
		if tip := a.panelTabTooltipFor(tab, m); tip != "" {
			theme.AttachTooltip(c, mainBtn, tip, theme.TooltipBottom)
		}
		mainBtn.Children(func() {
			unread := a.panelTabUnread(tab, m)
			ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
				a.buildPanelTabIconWithBadge(c, tab, fg, unread, p)
				ui.Text(c, label).FontSize(12.5).TextColor(fg).SingleLine().MaxWidth(140)
			})
		})
		mainBtn.OnClick(func() {
			ensureFocus()
			a.selectPanelTab(c, tabID)
		})
		if current || hovered {
			kit.IconButton(c, p, kit.IconButtonSpec{
				Key:              fmt.Sprintf("%spanel-tab-close-%d", keyPrefix, tabID),
				Icon:             icons.Close,
				Label:            closeLabel,
				Tooltip:          closeLabel,
				TooltipPlacement: kit.TooltipBottom,
				Size:             18,
				IconSize:         10.5,
				Radius:           p.RXS,
				ShrinkZero:       true,
				OnClick: func() {
					ensureFocus()
					a.closePanelTab(c, tabID)
				},
			})
		}
	})
}
