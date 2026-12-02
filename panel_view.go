// panel_view.go 渲染右侧面板外框、顶部标签条、窗格路由与开始页入口卡片。
package main

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
)

// buildPanelToggle 画钉在工作区右上角的单颗面板开关，开合时留在原处，图标右侧那格随开合淡入淡出。
func (a *app) buildPanelToggle(c *ui.Context, p palette, top, right float32) {
	m := locales.In(c.Locale())
	label := m.PanelToggleOpen()
	if a.panelOpen {
		label = m.PanelToggleClose()
	}
	splitPaneToggleButton(c, "panel-toggle", label, label, a.panelOpen, true, a.reduceMotion(c), p, func() {
		a.togglePanel(c)
	}).Absolute().Top(top).Right(right).ZIndex(30)
}

// buildPanelTopRow 画 macOS 顶行里右侧面板上方的那一段：左端 20px 竖向分隔线与下方卡片内 1px 分隔线
// 始终落在同一像素列；里面放标签条与快捷入口，空白处保留拖窗口。
func (a *app) buildPanelTopRow(c *ui.Context, p palette, panelW, panelProgress, rightPad float32) {
	innerW := max(float32(0), (panelW-1)*panelProgress)
	if innerW < 0.5 && !a.panelOpen {
		ui.Box(c.Key("panel-top-row")).Width(0).Shrink(0).FillHeight().Clip()
		return
	}
	topRow := ui.Row(c.Key("panel-top-row")).Width(1 + innerW).Shrink(0).FillHeight().AlignItems(ui.Stretch).Clip()
	fadeEnd := min(panelW-1, rightPad+48)
	var dividerAlpha float32
	if innerW > rightPad {
		if span := fadeEnd - rightPad; span > 0 {
			dividerAlpha = min(float32(1), (innerW-rightPad)/span)
		} else {
			dividerAlpha = 1
		}
	}
	if dividerAlpha > 0.005 {
		dividerColor := p.lineFloat.Alpha(dividerAlpha)
		topRow.DrawOver(func(painter *ui.Painter, r ui.Rect) {
			painter.Fill(ui.Rect{X: r.X, Y: r.Y + (r.H-20)/2, W: 1, H: 20}, dividerColor, 0)
		})
	}
	topRow.Children(func() {
		inner := ui.Row(c.Key("panel-top-inner")).Width(panelW).Shrink(0).FillHeight().AlignItems(ui.Center).
			Padding(0, rightPad, 0, 10).Gap(4).DragWindow()
		if panelProgress < 0.999 {
			inner.Opacity(panelProgress)
		}
		if !a.panelOpen {
			inner.IgnoreInput(true)
		}
		inner.Children(func() {
			a.buildPanelHeaderControls(c, p)
		})
	})
}

// buildPanelHeaderControls 画多类型面板标签条和「+」添加面板菜单按钮（对齐旧 Plume PanelArea.tsx）。
func (a *app) buildPanelHeaderControls(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	active := a.activePanelTab()
	activeID := 0
	if active != nil {
		activeID = active.id
	}
	scrollEl := ui.ScrollHorizontal(c.Key("panel-tabs-scroll")).Scrollbars(false).TrackScroll(&a.panelTabScroll).
		Role(ui.RoleTabList).Label(m.PanelTabListLabel()).
		Shrink(1).MinWidth(0).AlignItems(ui.Center).Gap(2)
	scrollBounds := scrollEl.Bounds()
	var activeBounds ui.Rect
	scrollEl.Children(func() {
		for _, tab := range a.panelTabs {
			b := a.buildPanelTabChip(c, tab, tab.id == activeID, p)
			if tab.id == activeID {
				activeBounds = b
			}
		}
	})
	// 使用 GPU 原生 Alpha 羽化遮罩柔化左右溢出标签边缘，不向毛玻璃顶栏叠加底色（浅/深双态零矩形色块）。
	fadeL := a.panelTabScroll.X > 1
	fadeR := a.panelTabScroll.MaxX > 1 && a.panelTabScroll.X < a.panelTabScroll.MaxX-1
	if (fadeL || fadeR) && scrollBounds.W > 24 {
		solid := ui.RGB(0, 0, 0)
		lf := float32(0)
		if fadeL {
			lf = min(float32(0.20), min(float32(22), a.panelTabScroll.X)/scrollBounds.W)
		}
		rf := float32(0)
		if fadeR {
			rf = min(float32(0.20), min(float32(22), a.panelTabScroll.MaxX-a.panelTabScroll.X)/scrollBounds.W)
		}
		var stops []ui.GradientStop
		if lf > 0.001 {
			stops = append(stops, ui.GradientStop{Color: ui.Transparent, At: 0}, ui.GradientStop{Color: solid, At: lf})
		} else {
			stops = append(stops, ui.GradientStop{Color: solid, At: 0})
		}
		if rf > 0.001 {
			stops = append(stops, ui.GradientStop{Color: solid, At: 1 - rf}, ui.GradientStop{Color: ui.Transparent, At: 1})
		} else {
			stops = append(stops, ui.GradientStop{Color: solid, At: 1})
		}
		scrollEl.MaskLinearGradient(ui.LinearGradient{Angle: 90, Stops: stops})
	}
	// 切换或新建面板标签时若激活标签（含关闭钮）超出横向视口，自动滚动至完整可见，避免末尾标签文字半截被切。
	if activeID != 0 && a.panelTabScrollToID != activeID && scrollBounds.W > 0 && activeBounds.W > 0 {
		prevX := a.panelTabScroll.X
		nextX := prevX
		if activeBounds.X+activeBounds.W > scrollBounds.X+scrollBounds.W {
			delta := (activeBounds.X + activeBounds.W) - (scrollBounds.X + scrollBounds.W) + 4
			nextX = prevX + delta
			if a.panelTabScroll.MaxX > 0 && nextX > a.panelTabScroll.MaxX {
				nextX = a.panelTabScroll.MaxX
			}
		} else if activeBounds.X < scrollBounds.X {
			delta := scrollBounds.X - activeBounds.X + 4
			nextX = max(float32(0), prevX-delta)
		}
		if nextX-prevX > 0.5 || prevX-nextX > 0.5 {
			a.panelTabScroll.X = nextX
			c.Invalidate()
		} else {
			a.panelTabScrollToID = activeID
		}
	}

	iconButton(c, p, iconButtonSpec{
		key:        "panel-add-tab",
		icon:       iconPlus,
		label:      m.PanelAddLabel(),
		size:       24,
		iconSize:   13,
		radius:     p.rSM,
		active:     a.panelAddMenuOpen,
		shrinkZero: true,
		handle:     &a.panelAddBtnHandle,
		onClick: func() {
			next := !a.panelAddMenuOpen
			a.closeTransientPopovers()
			a.panelAddMenuOpen = next
			a.panelAddMenuIdx = -1
			if next {
				a.panelAddMenuHandle.Focus(c)
			}
		},
	})

	if active != nil && active.kind != panelStart {
		popID := active.id
		a.panelHeaderIconButton(c, "panel-popout-tab", m.PanelPopoutLabel(), m.PanelPopoutLabel(), iconExternalLink, p, func() {
			a.popoutPanelTab(c, popID)
		})
	}
}

func (a *app) panelHeaderIconButton(c *ui.Context, key, label, tip string, icon *ui.SVG, p palette, onClick func()) {
	iconButton(c, p, iconButtonSpec{
		key:        key,
		icon:       icon,
		label:      label,
		tooltip:    tip,
		size:       24,
		iconSize:   13,
		radius:     p.rSM,
		shrinkZero: true,
		onClick:    onClick,
	})
}

// buildPanelTabChip 对齐旧 Plume 的 ClosableTab：图标 + 名字 + 仅当前/悬停显露的关闭按钮。
func (a *app) buildPanelTabChip(c *ui.Context, tab *panelTab, current bool, p palette) ui.Rect {
	m := locales.In(c.Locale())
	label := tab.labelFor(m)
	chip := ui.Row(c.Key(fmt.Sprintf("panel-tab-%d", tab.id))).Height(26).Shrink(0).AlignItems(ui.Center).
		Padding(0, 3, 0, 8).Gap(2).Radius(p.rBtn)
	chipHovered := chip.Hovered()

	bg := ui.Transparent
	fg := p.inkFaint
	if current {
		bg = p.cardHover
		fg = p.ink
	} else if chipHovered {
		bg = p.cardHover.Alpha(0.6)
		fg = p.ink
	}
	p.hover(chip.Background(bg))

	tabID := tab.id
	chip.Children(func() {
		sel := ui.ButtonBase(c.Key(fmt.Sprintf("panel-tab-sel-%d", tabID))).FillHeight().AlignItems(ui.Center).
			Cursor(ui.CursorPointer).Role(ui.RoleTab).AccessSelected(current).Label(label)
		if tip := tab.tooltip(m); tip != "" {
			sel.Tooltip(tip)
		}
		sel.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Icon(c, tab.icon()).Size(13, 13).TextColor(fg)
				ui.Text(c, label).FontSize(12.5).FontWeight(500).TextColor(fg).MaxWidth(104).SingleLine()
			})
		})
		sel.OnClick(func() { a.selectPanelTab(c, tabID) })
		if tab.kind == panelTerminal {
			termTab := tab
			sel.ContextMenu(func(menu *ui.Menu) {
				if menu.Item(m.TerminalRenameAction()).Chosen() {
					a.openTerminalRenameDialog(c, termTab)
				}
			})
		}

		closeLabel := m.PanelCloseTabLabel(label)
		closeBtn := ui.ButtonBase(c.Key(fmt.Sprintf("panel-tab-close-%d", tabID))).Size(18, 18).Shrink(0).Radius(p.rSM).
			Center().Cursor(ui.CursorPointer).Label(closeLabel).Tooltip(closeLabel)
		closeHovered := closeBtn.Hovered()
		closeBg := ui.Transparent
		closeFg := p.inkMuted
		if closeHovered {
			closeBg = p.elevated
			closeFg = p.ink
		}
		opacity := float32(0)
		switch {
		case closeHovered:
			opacity = 1
		case current || chipHovered:
			opacity = 0.65
		}
		p.hover(closeBtn.Background(closeBg).Opacity(opacity))
		closeBtn.Children(func() {
			ui.Icon(c, iconClose).Size(11, 11).TextColor(closeFg)
		})
		closeBtn.OnClick(func() { a.closePanelTab(c, tabID) })
	})
	return chip.Bounds()
}

// buildPanel 画合体圆角卡片右半边的侧边面板：外壳按动画进度裁宽度并画左侧 1px 分隔线，
// 里面保持目标定宽，使终端/编辑器在开合动画期间不触发反复重排；拖拽分界线时进一步冻结终端宽度，松手后一次性重排。
func (a *app) buildPanel(c *ui.Context, p palette, innerPanelW, panelProgress float32, inCardHeader bool, toggleRightPad float32) {
	width := max(float32(0), innerPanelW*panelProgress)
	if width < 0.5 && !a.panelOpen {
		a.panelLastBodyW = 0
		ui.Box(c.Key("panel-shell")).Width(0).Shrink(0).FillHeight().Clip().Bind(&a.panelHandle)
		return
	}
	bodyW := max(float32(0), innerPanelW-1)
	frozenTermW := float32(0)
	if a.panelResizer.Dragging || a.sidebarResizer.Dragging {
		frozenTermW = a.panelLastBodyW
	} else {
		a.panelLastBodyW = bodyW
	}
	panelShell := ui.Row(c.Key("panel-shell")).Width(width).Shrink(0).FillHeight().AlignItems(ui.Stretch).
		Background(p.shell).BorderWidth(0, 0, 0, 1).BorderColor(p.lineFloat).Clip().Bind(&a.panelHandle)
	a.panelRect = panelShell.Bounds()
	panelShell.Children(func() {
		body := ui.Column(c.Key("panel-body")).Width(bodyW).Shrink(0).FillHeight().Background(p.shell)
		if panelProgress < 0.999 {
			body.Opacity(panelProgress)
		}
		if !a.panelOpen {
			body.IgnoreInput(true)
		}
		body.Children(func() {
			if inCardHeader {
				ui.Row(c.Key("panel-top-row")).Height(mainToolbarHeight).Shrink(0).FillWidth().AlignItems(ui.Center).
					Padding(0, toggleRightPad, 0, 10).Gap(4).BorderWidth(0, 0, 1, 0).BorderColor(p.lineFloat).Children(func() {
					a.buildPanelHeaderControls(c, p)
				})
			}
			a.buildPanelPane(c, p, frozenTermW)
		})
	})
}

func (a *app) buildPanelPane(c *ui.Context, p palette, frozenTermW float32) {
	tab := a.activePanelTab()
	if tab == nil {
		if !a.panelOpen {
			ui.Box(c.Key("panel-empty")).Grow(1).MinHeight(0).FillWidth()
			return
		}
		a.buildPanelStartPane(c, nil, p)
		return
	}
	a.buildSinglePanelTabContent(c, tab, p, frozenTermW)
}

func (a *app) buildSinglePanelTabContent(c *ui.Context, tab *panelTab, p palette, frozenTermW float32) {
	switch tab.kind {
	case panelStart:
		a.buildPanelStartPane(c, tab, p)
	case panelFiles:
		a.buildFilesPane(c, tab, p)
	case panelPreview:
		a.buildPreviewPane(c, tab, p)
	case panelGit:
		a.buildGitPane(c, tab, p)
	default:
		a.buildTerminalPane(c, tab, p, frozenTermW)
	}
}

// buildPanelStartPane 画对齐旧 Plume PanelStart 的开始页：
// 居中展示所有可用面板卡片，含主题浅底图标块、标题与说明、右侧键帽式快捷键；点击一项即在当前标签启动该面板。
func (a *app) buildPanelStartPane(c *ui.Context, tab *panelTab, p palette) {
	m := locales.In(c.Locale())
	entries := listedPanelCatalog(m)
	key := "panel-start-scroll"
	if tab != nil {
		key = fmt.Sprintf("panel-start-scroll-%d", tab.id)
	}
	scroll := ui.Scroll(c.Key(key)).Grow(1).MinHeight(0).FillWidth()
	if tab != nil {
		scroll.TrackScroll(&tab.startScroll)
	}
	viewportH := scroll.Bounds().H
	if viewportH <= 0 {
		_, winH := c.Size()
		if winH > mainToolbarHeight+cardInset*2 {
			viewportH = winH - mainToolbarHeight - cardInset*2
		}
	}
	scroll.Children(func() {
		// 用 MinHeight(viewportH) + 上下 Spacer 复刻 CSS my-auto：放得下时上下居中，溢出时贴顶往下滚。
		ui.Column(c).FillWidth().MinHeight(viewportH).AlignItems(ui.Center).Padding(32, 20).Children(func() {
			ui.Spacer(c)
			ui.Column(c.Key("panel-start-inner")).FillWidth().MaxWidth(400).AlignItems(ui.Center).Gap(14).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Icon(c, iconCompass).Size(14, 14).TextColor(p.inkFaint)
					ui.Text(c, m.PanelToggleOpen()).FontSize(13).TextColor(p.inkFaint).SingleLine()
				})
				ui.Column(c.Key("panel-start-card")).FillWidth().Radius(p.rCard).Border(1, p.line).Background(p.card).Clip().Children(func() {
					for i, item := range entries {
						entry := item
						row := ui.ButtonBase(c.Key("panel-start-item-"+string(entry.kind))).FillWidth().
							Padding(8, 12).Cursor(ui.CursorPointer).Label(entry.title)
						if entry.description != "" {
							row.Tooltip(entry.title + "\n" + entry.description)
						} else {
							row.Tooltip(entry.title)
						}
						if i > 0 {
							row.BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft)
						}
						bg := ui.Transparent
						if row.Pressed() {
							bg = p.elevated
						} else if row.Hovered() {
							bg = p.cardHover
						}
						p.hover(row.Background(bg))
						row.Children(func() {
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
								ui.Box(c).Size(28, 28).Shrink(0).Radius(p.rBtn).Background(p.accentDim).Center().Children(func() {
									ui.Icon(c, entry.icon).Size(16, 16).TextColor(p.accent)
								})
								ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
									ui.Text(c, entry.title).FontSize(14).TextColor(p.ink).SingleLine()
									if entry.description != "" {
										ui.Text(c, entry.description).FontSize(12).TextColor(p.inkMuted).SingleLine()
									}
								})
								if len(entry.shortcutKeys) > 0 {
									ui.Row(c).Shrink(0).Gap(2).AlignItems(ui.Center).Children(func() {
										for _, k := range entry.shortcutKeys {
											ui.Box(c).MinWidth(20).Height(20).Padding(0, 4).Radius(p.rSM).
												BorderWidth(1, 1, 2, 1).BorderColor(p.line).Center().Children(func() {
												ui.Text(c, k).FontSize(12).TextColor(p.inkMuted).SingleLine()
											})
										}
									})
								}
							})
						})
						row.OnClick(func() { a.launchPanelKind(c, entry.kind) })
					}
				})
			})
			ui.Spacer(c)
		})
	})
}

func (a *app) panelActionButton(c *ui.Context, key, label string, p palette, onClick func()) {
	actionButton(c, p, actionButtonSpec{
		key:     key,
		label:   label,
		tone:    actionToneCard,
		size:    actionSizeMD,
		onClick: onClick,
	})
}
