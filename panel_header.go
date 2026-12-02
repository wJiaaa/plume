// panel_header.go 渲染右侧面板顶栏、横滚标签条交互（滚轮横滚、GPU 边缘渐隐、自动滚入视野、中键关闭）与右端操作按钮。
package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/ui/layout"
)

const (
	panelTabFadeWidth       float32 = 20
	panelTabNativeWheelSpan         = 250 * time.Millisecond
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

// buildPanelTopRow 画 macOS 顶行里右侧面板上方的那一段：
// 常规并排时左端画 20px 竖向分隔线与下方卡片内 1px 分隔线对齐；全屏模式时撑满工作区顶行并按 leftPad 避让左上角红绿灯与导航按钮。
func (a *app) buildPanelTopRow(c *ui.Context, p palette, panelW, panelProgress, leftPad, rightPad float32, maximized, compact bool) {
	fadeBg := p.windowOuterColor(c.Vibrancy())
	if maximized {
		topRow := ui.Row(c.Key("panel-top-row")).Grow(1).MinWidth(0).FillHeight().AlignItems(ui.Stretch).Clip()
		topRow.Children(func() {
			inner := ui.Row(c.Key("panel-top-inner")).Grow(1).MinWidth(0).FillHeight().AlignItems(ui.Center).
				Padding(0, rightPad, 0, leftPad).DragWindow()
			inner.Children(func() {
				a.buildPanelHeaderControls(c, p, compact, fadeBg)
			})
		})
		return
	}
	innerW := splitShellWidth(max(float32(0), panelW-1), panelProgress)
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
			Padding(0, rightPad, 0, leftPad).DragWindow()
		// 避免整行 Opacity 触发离屏组纹理重建：非毛玻璃外框用同色 DrawOver 遮罩淡入，毛玻璃外框直接依赖外层裁剪滑出。
		if !c.Vibrancy() && panelProgress < 0.999 {
			scrim := fadeBg.Alpha(1 - panelProgress)
			inner.DrawOver(func(painter *ui.Painter, r ui.Rect) {
				painter.Fill(r, scrim, 0)
			})
		}
		if !a.panelOpen {
			inner.IgnoreInput(true)
		}
		inner.Children(func() {
			a.buildPanelHeaderControls(c, p, compact, fadeBg)
		})
	})
}

func (a *app) hasAddablePanel(m locales.Messages) bool {
	for _, entry := range listedPanelCatalog(m) {
		if entry.multiple || a.findPanelTabByKind(entry.kind) == nil {
			return true
		}
	}
	return false
}

// buildPanelHeaderControls 按旧版 Electron PanelArea.tsx 对齐顶栏分区：
// 左侧 [横滚标签条 + 加号按钮]，中间可拖窗口留白，右侧靠右固定 [弹出独立窗口, 全屏/退出全屏]。
func (a *app) buildPanelHeaderControls(c *ui.Context, p palette, compact bool, fadeBg ui.Color) {
	m := locales.In(c.Locale())
	active := a.activePanelTab()
	activeID := 0
	activeLabel := ""
	if active != nil {
		activeID = active.id
		activeLabel = active.labelFor(m)
	}
	needReveal := a.panelHeader.revealActiveTab ||
		activeID != a.panelHeader.lastActiveTabID ||
		len(a.panelTabs) != a.panelHeader.lastTabCount ||
		activeLabel != a.panelHeader.lastActiveLabel ||
		(a.panelOpen && !a.panelHeader.lastPanelOpen) ||
		a.panelHeader.maximized != a.panelHeader.lastMaximized
	if a.panelOpen {
		a.panelHeader.revealActiveTab = false
		a.panelHeader.lastActiveTabID = activeID
		a.panelHeader.lastTabCount = len(a.panelTabs)
		a.panelHeader.lastActiveLabel = activeLabel
		a.panelHeader.lastPanelOpen = true
		a.panelHeader.lastMaximized = a.panelHeader.maximized
	} else {
		a.panelHeader.lastPanelOpen = false
	}

	reduced := a.reduceMotion(c)
	hasAddable := a.hasAddablePanel(m)
	ui.Row(c.Key("panel-heading")).Shrink(1).MinWidth(0).AlignItems(ui.Center).Gap(2).Children(func() {
		scroll := ui.ScrollHorizontal(c.Key("panel-tabs-scroll")).Scrollbars(false).TrackScroll(&a.panelTabScroll).
			Role(ui.RoleTabList).Label(m.PanelTabListLabel()).
			Shrink(1).MinWidth(0).AlignItems(ui.Center).Gap(2)
		a.bindPanelTabScrollWheel(scroll, reduced)
		a.applyPanelTabFadeEdge(c, scroll, fadeBg)
		scroll.Children(func() {
			for _, tab := range a.panelTabs {
				current := tab.id == activeID
				a.buildPanelTabChip(c, tab, current, current && needReveal, p)
			}
		})

		if hasAddable {
			iconButton(c, p, iconButtonSpec{
				key:         "panel-add-tab",
				icon:        iconPlus,
				label:       m.PanelAddLabel(),
				tooltip:     m.PanelAddLabel(),
				size:        22,
				iconSize:    13,
				radius:      p.rBtn,
				active:      a.panelAddMenuOpen,
				hasExpanded: true,
				expanded:    a.panelAddMenuOpen,
				shrinkZero:  true,
				handle:      &a.panelAddBtnHandle,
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
		}
	})

	ui.Spacer(c).MinWidth(4)

	showPopout := active != nil && active.kind != panelStart
	showFullScreen := !compact || a.panelHeader.maximized
	if showPopout || showFullScreen {
		ui.Row(c.Key("panel-top-actions")).Shrink(0).AlignItems(ui.Center).Gap(2).Children(func() {
			if showPopout {
				popID := active.id
				a.panelTopActionButton(c, "panel-popout-tab", m.PanelPopoutLabel(), iconExternalLink, p, func() {
					a.popoutPanelTab(c, popID)
				})
			}
			if showFullScreen {
				fullLabel := m.PanelFullScreenLabel()
				fullIcon := iconMaximize2
				if a.panelHeader.maximized {
					fullLabel = m.PanelExitFullScreenLabel()
					fullIcon = iconMinimize2
				}
				a.panelTopActionButton(c, "panel-maximize-tab", fullLabel, fullIcon, p, func() {
					a.togglePanelMaximized(c)
				})
			}
		})
	}
}

// panelTopActionButton 绘制面板顶栏右端 20×20（xs）辅助图标按钮，对齐 Electron IconButton size="xs"。
func (a *app) panelTopActionButton(c *ui.Context, key, label string, icon *ui.SVG, p palette, onClick func()) {
	iconButton(c, p, iconButtonSpec{
		key:        key,
		icon:       icon,
		label:      label,
		tooltip:    label,
		size:       20,
		iconSize:   12,
		radius:     p.rSM,
		shrinkZero: true,
		onClick:    onClick,
	})
}

// bindPanelTabScrollWheel 对齐旧版 Sideways(plainWheel: true)：
// 普通鼠标垂直滚轮直接横滚标签条，忽略 Ctrl+滚轮（缩放），触摸板原生横划 250ms 内防抖不叠加垂直量，Shift+滚轮留给 MyGo 原生横滚。
func (a *app) bindPanelTabScrollWheel(scroll ui.Element, reduced bool) {
	scroll.HandleInput(func(ev ui.InputEvent) bool {
		return a.handlePanelTabScrollInput(ev, reduced)
	})
}

func (a *app) handlePanelTabScrollInput(ev ui.InputEvent, reduced bool) bool {
	if ev.Kind != ui.InputScroll || ev.Mods&ui.Ctrl != 0 {
		return false
	}
	if !a.panelHeader.lastWheelAt.IsZero() && ev.Time.Sub(a.panelHeader.lastWheelAt) > panelTabNativeWheelSpan {
		a.panelHeader.nativeSideways = false
	}
	a.panelHeader.lastWheelAt = ev.Time
	if ev.DX != 0 {
		a.panelHeader.nativeSideways = true
		a.panelHeader.wheelActive = false
		return false
	}
	if a.panelHeader.nativeSideways || ev.DY == 0 || a.panelTabScroll.MaxX <= 0.5 {
		return false
	}
	if ev.Mods&ui.Shift != 0 {
		a.panelHeader.wheelActive = false
		return false
	}
	if ev.Precise || reduced {
		a.panelHeader.wheelActive = false
		a.panelTabScroll.X = min(a.panelTabScroll.MaxX, max(0, a.panelTabScroll.X+ev.DY))
		return true
	}
	base := a.panelTabScroll.X
	if a.panelHeader.wheelActive && a.panelTabScroll.Scrolling() {
		curDir := a.panelHeader.wheelTargetX - a.panelTabScroll.X
		if (ev.DY > 0 && curDir >= 0) || (ev.DY < 0 && curDir <= 0) {
			base = a.panelHeader.wheelTargetX
		}
	}
	targetX := min(a.panelTabScroll.MaxX, max(0, base+ev.DY))
	a.panelHeader.wheelTargetX = targetX
	a.panelHeader.wheelActive = true
	a.panelTabScroll.ScrollTo(targetX, 0, ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut})
	return true
}

// applyPanelTabFadeEdge 用纯 GPU 渐变叠加条为溢出的标签条左右两端绘制最多 20px 的柔和渐隐，避免 CPU ClipMask 开销。
func (a *app) applyPanelTabFadeEdge(c *ui.Context, scroll ui.Element, fadeBg ui.Color) {
	viewW := a.panelTabScroll.Bounds(c).W
	maxX := a.panelTabScroll.MaxX
	if viewW != a.panelHeader.lastScrollViewW || maxX != a.panelHeader.lastScrollMaxX {
		a.panelHeader.lastScrollViewW = viewW
		a.panelHeader.lastScrollMaxX = maxX
		c.AnimationFrame()
	}
	if viewW <= 1 || maxX <= 1 {
		return
	}
	leftW := min(panelTabFadeWidth, max(float32(0), a.panelTabScroll.X))
	rightW := min(panelTabFadeWidth, max(float32(0), maxX-a.panelTabScroll.X))
	if leftW <= 0.5 && rightW <= 0.5 {
		return
	}
	scroll.DrawOver(func(painter *ui.Painter, r ui.Rect) {
		if leftW > 0.5 {
			w := min(leftW, r.W/2)
			painter.FillGradient(ui.Rect{X: r.X, Y: r.Y, W: w, H: r.H}, layout.EdgeFadeGradient(fadeBg, 90), 0)
		}
		if rightW > 0.5 {
			w := min(rightW, r.W/2)
			painter.FillGradient(ui.Rect{X: r.X + r.W - w, Y: r.Y, W: w, H: r.H}, layout.EdgeFadeGradient(fadeBg, 270), 0)
		}
	})
}

// buildPanelTabChip 对齐旧版 ClosableTab：图标 + 名称（最多 160px）+ 仅当前/悬停显露的关闭按钮 + 中键关闭标签。
func (a *app) buildPanelTabChip(c *ui.Context, tab *panelTab, current, reveal bool, p palette) {
	m := locales.In(c.Locale())
	label := tab.labelFor(m)
	chip := ui.Row(c.Key(fmt.Sprintf("panel-tab-%d", tab.id))).Height(26).Shrink(0).AlignItems(ui.Center).
		Padding(0, 2, 0, 0).Radius(p.rBtn)
	if reveal {
		chip.ScrollIntoView(ui.ScrollIntoViewOptions{Inline: ui.ScrollNearest})
	}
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
	chipRect := chip.Bounds()
	chip.HandleInput(func(ev ui.InputEvent) bool {
		switch ev.Kind {
		case ui.InputPointerDown:
			if ev.Button != 2 {
				return false
			}
			a.panelHeader.middleDownTabID = tabID
			return true
		case ui.InputPointerMove:
			return ev.Button == 2 && a.panelHeader.middleDownTabID == tabID
		case ui.InputPointerUp:
			if ev.Button != 2 {
				return false
			}
			matched := a.panelHeader.middleDownTabID == tabID
			a.panelHeader.middleDownTabID = 0
			if matched && !ev.Canceled && chipRect.W > 0 && chipRect.H > 0 &&
				ev.X >= 0 && ev.Y >= 0 && ev.X <= chipRect.W && ev.Y <= chipRect.H {
				a.panelHeader.pendingCloseTabID = tabID
			}
			return true
		}
		return false
	})

	chip.Children(func() {
		sel := ui.ButtonBase(c.Key(fmt.Sprintf("panel-tab-sel-%d", tabID))).FillHeight().
			Padding(0, 4, 0, 8).AlignItems(ui.Center).
			Cursor(ui.CursorPointer).Role(ui.RoleTab).AccessSelected(current).Label(label)
		if tip := tab.tooltip(m); tip != "" {
			sel.Tooltip(tip)
		}
		sel.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Icon(c, tab.icon()).Size(13, 13).TextColor(fg)
				ui.Text(c, label).FontSize(13).TextColor(fg).MaxWidth(160).SingleLine()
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
		closeBtn := ui.ButtonBase(c.Key(fmt.Sprintf("panel-tab-close-%d", tabID))).Size(16, 16).Shrink(0).Radius(p.rSM).
			Center().Cursor(ui.CursorPointer).Label(closeLabel).Tooltip(closeLabel)
		closeHovered := closeBtn.Hovered()
		closeBg := ui.Transparent
		if closeHovered {
			closeBg = p.elevated
		}
		opacity := float32(0)
		switch {
		case closeHovered:
			opacity = 1
		case current || chipHovered:
			opacity = 0.60
		}
		p.hover(closeBtn.Background(closeBg).Opacity(opacity))
		closeBtn.Children(func() {
			ui.Icon(c, iconClose).Size(11, 11).TextColor(fg)
		})
		closeBtn.OnClick(func() { a.closePanelTab(c, tabID) })
	})
}
