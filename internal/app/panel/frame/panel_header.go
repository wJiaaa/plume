// panel_header.go 渲染右侧面板顶栏、横滚标签条交互（滚轮横滚、GPU 边缘渐隐、自动滚入视野、中键关闭）与右端操作按钮。
package frame

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/panel/terminal"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	panelTabFadeWidth       float32 = 20
	panelTabNativeWheelSpan         = 250 * time.Millisecond
)

// buildPanelToggle 画钉在工作区右上角的单颗面板开关，开合时留在原处，图标右侧那格随开合淡入淡出。
func (a *view) buildPanelToggle(c *ui.Context, p theme.Palette, top, right float32) {
	m := locales.In(c.Locale())
	label := m.PanelToggleOpen()
	if a.Panels.PanelOpen {
		label = m.PanelToggleClose()
	}
	kit.SplitPaneToggleButton(c, "panel-toggle", label, label, a.Panels.PanelOpen, true, a.ReduceMotion(c), p, func() {
		a.togglePanel(c)
	}).Absolute().Top(top).Right(right).ZIndex(30)
}

// buildPanelTopRow 画 macOS 顶行里右侧面板上方的那一段：
// 常规并排时左端画 20px 竖向分隔线与下方卡片内 1px 分隔线对齐；全屏展开/还原期间按 maxProgress 平滑插值宽度与分隔线透明度，
// 完全落位全屏态时撑满工作区顶行并按 leftPad 避让左上角红绿灯与导航按钮。
func (a *view) buildPanelTopRow(c *ui.Context, p theme.Palette, panelW, panelProgress, maxProgress, leftPad, rightPad float32, compact bool) {
	fadeBg := p.WindowOuterColor(c.Vibrancy())
	fullyMaximized := maxProgress >= 1 && panelProgress >= 1 && a.Panels.PanelOpen && a.Panels.PanelHeader.Maximized
	if fullyMaximized {
		topRow := ui.Row(c.Key("panel-top-row")).Grow(1).MinWidth(0).FillHeight().AlignItems(ui.Stretch).Clip()
		topRow.Children(func() {
			inner := ui.Row(c.Key("panel-top-inner")).Grow(1).MinWidth(0).FillHeight().AlignItems(ui.Center).
				Padding(0, rightPad, 0, leftPad).DragWindow()
			inner.Children(func() {
				a.buildPanelHeaderControls(c, p, compact, fadeBg, false)
			})
		})
		return
	}
	fullInnerW := kit.SplitShellWidth(max(float32(0), panelW-1), 1)
	innerW := kit.SplitShellWidth(max(float32(0), panelW-1), panelProgress)
	if innerW < 0.5 && !a.Panels.PanelOpen {
		ui.Box(c.Key("panel-top-row")).Width(0).Shrink(0).FillHeight().Clip()
		return
	}
	topRow := ui.Row(c.Key("panel-top-row")).Width(1 + innerW).Shrink(0).FillHeight().AlignItems(ui.Stretch).Clip()
	fadeEnd := min(fullInnerW, rightPad+48)
	var dividerAlpha float32
	if innerW > rightPad {
		if span := fadeEnd - rightPad; span > 0 {
			dividerAlpha = min(float32(1), (innerW-rightPad)/span)
		} else {
			dividerAlpha = 1
		}
	}
	dividerAlpha *= max(float32(0), 1-maxProgress)
	if dividerAlpha > 0.005 {
		dividerColor := p.LineFloat.Alpha(dividerAlpha)
		topRow.DrawOver(func(painter *ui.Painter, r ui.Rect) {
			painter.Fill(ui.Rect{X: r.X, Y: r.Y + (r.H-20)/2, W: 1, H: 20}, dividerColor, 0)
		})
	}
	maxMoving := maxProgress > 0
	topRow.Children(func() {
		inner := ui.Row(c.Key("panel-top-inner")).Width(1+fullInnerW).Shrink(0).FillHeight().AlignItems(ui.Center).
			Padding(0, rightPad, 0, leftPad).DragWindow()
		// 避免整行 Opacity 触发离屏组纹理重建：非毛玻璃外框用同色 DrawOver 遮罩淡入，毛玻璃外框直接依赖外层裁剪滑出。
		if !c.Vibrancy() && panelProgress < 0.999 {
			scrim := fadeBg.Alpha(1 - panelProgress)
			inner.DrawOver(func(painter *ui.Painter, r ui.Rect) {
				painter.Fill(r, scrim, 0)
			})
		}
		if !a.Panels.PanelOpen {
			inner.IgnoreInput(true)
		}
		inner.Children(func() {
			a.buildPanelHeaderControls(c, p, compact, fadeBg, maxMoving)
		})
	})
}

func (a *view) hasAddablePanel(m locales.Messages) bool {
	for _, entry := range a.availablePanelCatalog(a.currentPanelSessionID(), m) {
		if entry.multiple || a.FindPanelTabByKind(entry.kind) == nil {
			return true
		}
	}
	return false
}

// buildPanelHeaderControls 按旧版 Electron PanelArea.tsx 对齐顶栏分区：
// 左侧 [横滚标签条 + 加号按钮]，中间可拖窗口留白，右侧靠右固定 [弹出独立窗口, 全屏/退出全屏]。
func (a *view) buildPanelHeaderControls(c *ui.Context, p theme.Palette, compact bool, fadeBg ui.Color, maxMoving bool) {
	m := locales.In(c.Locale())
	active := a.ActivePanelTab()
	activeID := 0
	activeLabel := ""
	if active != nil {
		activeID = active.Id
		activeLabel = a.panelTabLabelFor(active, m)
	}
	needReveal := a.Panels.PanelHeader.RevealActiveTab ||
		activeID != a.Panels.PanelHeader.LastActiveTabID ||
		len(a.Panels.PanelTabs) != a.Panels.PanelHeader.LastTabCount ||
		activeLabel != a.Panels.PanelHeader.LastActiveLabel ||
		(a.Panels.PanelOpen && !a.Panels.PanelHeader.LastPanelOpen) ||
		a.Panels.PanelHeader.Maximized != a.Panels.PanelHeader.LastMaximized ||
		(a.Panels.PanelHeader.LastMaxMoving && !maxMoving)
	if a.Panels.PanelOpen {
		a.Panels.PanelHeader.RevealActiveTab = false
		a.Panels.PanelHeader.LastActiveTabID = activeID
		a.Panels.PanelHeader.LastTabCount = len(a.Panels.PanelTabs)
		a.Panels.PanelHeader.LastActiveLabel = activeLabel
		a.Panels.PanelHeader.LastPanelOpen = true
		a.Panels.PanelHeader.LastMaximized = a.Panels.PanelHeader.Maximized
		a.Panels.PanelHeader.LastMaxMoving = maxMoving
	} else {
		a.Panels.PanelHeader.LastPanelOpen = false
		a.Panels.PanelHeader.LastMaxMoving = false
	}

	reduced := a.ReduceMotion(c)
	hasAddable := a.hasAddablePanel(m)
	ui.Row(c.Key("panel-heading")).Shrink(1).MinWidth(0).AlignItems(ui.Center).Gap(2).Children(func() {
		scroll := ui.ScrollHorizontal(c.Key("panel-tabs-scroll")).Scrollbars(false).TrackScroll(&a.Panels.PanelTabScroll).
			Role(ui.RoleTabList).Label(m.PanelTabListLabel()).Shrink(1).MinWidth(0).AlignItems(ui.Center)
		overX := layout.AttachNativeHorizontalPhysics(c, scroll, &a.Panels.PanelTabScroll, layout.NativeScrollHorizontalOptions{
			Reduced: reduced,
			OnInput: func(ev ui.InputEvent) bool { return a.handlePanelTabScrollInput(ev, reduced) },
		})
		a.applyPanelTabFadeEdge(c, scroll, fadeBg)
		scroll.Children(func() {
			inner := ui.Row(c.Key("panel-tabs-inner")).AlignItems(ui.Center).Gap(2).Shrink(0)
			if overX != 0 {
				inner.Translate(-overX, 0)
			}
			inner.Children(func() {
				for _, tab := range a.Panels.PanelTabs {
					current := tab.Id == activeID
					a.buildPanelTabChip(c, tab, current, current && needReveal, p)
				}
			})
		})

		if hasAddable {
			kit.IconButton(c, p, kit.IconButtonSpec{
				Key:              "panel-add-tab",
				Icon:             icons.Plus,
				Label:            m.PanelAddLabel(),
				Tooltip:          m.PanelAddLabel(),
				TooltipPlacement: kit.TooltipBottom,
				Size:             22,
				IconSize:         13,
				Radius:           p.RBtn,
				Active:           a.Panels.PanelAddMenuOpen,
				HasExpanded:      true,
				Expanded:         a.Panels.PanelAddMenuOpen,
				ShrinkZero:       true,
				Handle:           &a.Panels.PanelAddBtnHandle,
				OnClick: func() {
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

	ui.Spacer(c).MinWidth(4)

	showPopout := active != nil && active.Kind != state.PanelStart
	showFullScreen := !compact || a.Panels.PanelHeader.Maximized
	if showPopout || showFullScreen {
		ui.Row(c.Key("panel-top-actions")).Shrink(0).AlignItems(ui.Center).Gap(2).Children(func() {
			if showPopout {
				popID := active.Id
				a.panelTopActionButton(c, "panel-popout-tab", m.PanelPopoutLabel(), icons.ExternalLink, p, func() {
					a.host.PopoutPanelTab(c, popID)
				})
			}
			if showFullScreen {
				fullLabel := m.PanelFullScreenLabel()
				fullIcon := icons.Maximize2
				if a.Panels.PanelHeader.Maximized {
					fullLabel = m.PanelExitFullScreenLabel()
					fullIcon = icons.Minimize2
				}
				a.panelTopActionButton(c, "panel-maximize-tab", fullLabel, fullIcon, p, func() {
					a.togglePanelMaximized(c)
				})
			}
		})
	}
}

// panelTopActionButton 绘制面板顶栏右端 20×20（xs）辅助图标按钮，对齐 Electron IconButton size="xs"。
func (a *view) panelTopActionButton(c *ui.Context, key, label string, icon *ui.SVG, p theme.Palette, onClick func()) {
	kit.IconButton(c, p, kit.IconButtonSpec{
		Key:              key,
		Icon:             icon,
		Label:            label,
		Tooltip:          label,
		TooltipPlacement: kit.TooltipBottom,
		Size:             20,
		IconSize:         12,
		Radius:           p.RSM,
		ShrinkZero:       true,
		OnClick:          onClick,
	})
}

// handlePanelTabScrollInput 对齐旧版 Sideways(plainWheel: true)：
// 普通鼠标垂直滚轮直接横滚标签条，忽略 Ctrl+滚轮（缩放），触摸板原生横划 250ms 内防抖不叠加垂直量，Shift+滚轮留给 MyGo 原生横滚。
func (a *view) handlePanelTabScrollInput(ev ui.InputEvent, reduced bool) bool {
	if ev.Kind != ui.InputScroll || ev.Mods&ui.Ctrl != 0 {
		return false
	}
	if !a.Panels.PanelHeader.LastWheelAt.IsZero() && ev.Time.Sub(a.Panels.PanelHeader.LastWheelAt) > panelTabNativeWheelSpan {
		a.Panels.PanelHeader.NativeSideways = false
	}
	a.Panels.PanelHeader.LastWheelAt = ev.Time
	if ev.DX != 0 {
		a.Panels.PanelHeader.NativeSideways = true
		a.Panels.PanelHeader.WheelActive = false
		return false
	}
	if a.Panels.PanelHeader.NativeSideways || ev.DY == 0 || a.Panels.PanelTabScroll.MaxX <= 0.5 {
		return false
	}
	if ev.Mods&ui.Shift != 0 {
		a.Panels.PanelHeader.WheelActive = false
		return false
	}
	if ev.Precise || reduced {
		a.Panels.PanelHeader.WheelActive = false
		a.Panels.PanelTabScroll.X = min(a.Panels.PanelTabScroll.MaxX, max(0, a.Panels.PanelTabScroll.X+ev.DY))
		return true
	}
	base := a.Panels.PanelTabScroll.X
	if a.Panels.PanelHeader.WheelActive && a.Panels.PanelTabScroll.Scrolling() {
		curDir := a.Panels.PanelHeader.WheelTargetX - a.Panels.PanelTabScroll.X
		if (ev.DY > 0 && curDir >= 0) || (ev.DY < 0 && curDir <= 0) {
			base = a.Panels.PanelHeader.WheelTargetX
		}
	}
	targetX := min(a.Panels.PanelTabScroll.MaxX, max(0, base+ev.DY))
	a.Panels.PanelHeader.WheelTargetX = targetX
	a.Panels.PanelHeader.WheelActive = true
	a.Panels.PanelTabScroll.ScrollTo(targetX, 0, ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut})
	return true
}

// applyPanelTabFadeEdge 用纯 GPU 渐变叠加条为溢出的标签条左右两端绘制最多 20px 的柔和渐隐，避免 CPU ClipMask 开销。
func (a *view) applyPanelTabFadeEdge(c *ui.Context, scroll ui.Element, fadeBg ui.Color) {
	viewW := a.Panels.PanelTabScroll.Bounds(c).W
	maxX := a.Panels.PanelTabScroll.MaxX
	if viewW != a.Panels.PanelHeader.LastScrollViewW || maxX != a.Panels.PanelHeader.LastScrollMaxX {
		a.Panels.PanelHeader.LastScrollViewW = viewW
		a.Panels.PanelHeader.LastScrollMaxX = maxX
		c.AnimationFrame()
	}
	if viewW <= 1 || maxX <= 1 {
		return
	}
	leftW := min(panelTabFadeWidth, max(float32(0), a.Panels.PanelTabScroll.X))
	rightW := min(panelTabFadeWidth, max(float32(0), maxX-a.Panels.PanelTabScroll.X))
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
func (a *view) buildPanelTabChip(c *ui.Context, tab *state.PanelTab, current, reveal bool, p theme.Palette) {
	m := locales.In(c.Locale())
	label := a.panelTabLabelFor(tab, m)
	chip := ui.Row(c.Key(fmt.Sprintf("panel-tab-%d", tab.Id))).Height(26).Shrink(0).AlignItems(ui.Center).
		Padding(0, 2, 0, 0).Radius(p.RBtn)
	if reveal {
		chip.ScrollIntoView(ui.ScrollIntoViewOptions{Inline: ui.ScrollNearest})
	}
	chipHovered := chip.Hovered()

	bg := ui.Transparent
	fg := p.Icon
	if current {
		bg = p.CardHover
		fg = p.Ink
	} else if chipHovered {
		bg = p.CardHover.Alpha(0.6)
		fg = p.Ink
	}
	p.Hover(chip.Background(bg))

	tabID := tab.Id
	chipRect := chip.Bounds()
	chip.HandleInput(func(ev ui.InputEvent) bool {
		switch ev.Kind {
		case ui.InputPointerDown:
			if ev.Button != 2 {
				return false
			}
			a.Panels.PanelHeader.MiddleDownTabID = tabID
			return true
		case ui.InputPointerMove:
			return ev.Button == 2 && a.Panels.PanelHeader.MiddleDownTabID == tabID
		case ui.InputPointerUp:
			if ev.Button != 2 {
				return false
			}
			matched := a.Panels.PanelHeader.MiddleDownTabID == tabID
			a.Panels.PanelHeader.MiddleDownTabID = 0
			if matched && !ev.Canceled && chipRect.W > 0 && chipRect.H > 0 &&
				ev.X >= 0 && ev.Y >= 0 && ev.X <= chipRect.W && ev.Y <= chipRect.H {
				a.Panels.PanelHeader.PendingCloseTabID = tabID
			}
			return true
		}
		return false
	})

	chip.Children(func() {
		sel := ui.ButtonBase(c.Key(fmt.Sprintf("panel-tab-sel-%d", tabID))).FillHeight().
			Padding(0, 4, 0, 8).AlignItems(ui.Center).
			Cursor(ui.CursorPointer).Role(ui.RoleTab).AccessSelected(current).Label(label)
		if tip := a.panelTabTooltipFor(tab, m); tip != "" {
			theme.AttachTooltip(c, sel, tip, theme.TooltipBottom)
		}
		sel.Children(func() {
			unread := a.panelTabUnread(tab, m)
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				a.buildPanelTabIconWithBadge(c, tab, fg, unread, chipHovered, p)
				ui.Text(c, label).FontSize(13).TextColor(fg).MaxWidth(160).SingleLine()
			})
		})
		sel.OnClick(func() { a.selectPanelTab(c, tabID) })
		if tab.Kind == state.PanelTerminal {
			termTab := tab
			sel.ContextMenu(func(menu *ui.Menu) {
				if menu.Item(m.TerminalRenameAction()).Chosen() {
					terminal.OpenTerminalRenameDialog(a.App, a.host.Terminal, c, termTab)
				}
			})
		}

		closeLabel := m.PanelCloseTabLabel(label)
		closeBtn := ui.ButtonBase(c.Key(fmt.Sprintf("panel-tab-close-%d", tabID))).Size(16, 16).Shrink(0).Radius(p.RSM).
			Center().Cursor(ui.CursorPointer).Label(closeLabel)
		theme.AttachTooltip(c, closeBtn, closeLabel, theme.TooltipBottom)
		closeHovered := closeBtn.Hovered()
		closeBg := ui.Transparent
		if closeHovered {
			closeBg = p.Elevated
		}
		opacity := float32(0)
		switch {
		case closeHovered:
			opacity = 1
		case current || chipHovered:
			opacity = 0.60
		}
		p.Hover(closeBtn.Background(closeBg).Opacity(opacity))
		closeBtn.Children(func() {
			kit.AnimatedIcon(c, fmt.Sprintf("panel-tab-close-ico-%d", tabID), icons.Close, 11, fg, closeHovered, a.ReduceMotion(c))
		})
		closeBtn.OnClick(func() { a.closePanelTab(c, tabID) })
	})
}
