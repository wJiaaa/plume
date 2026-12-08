// panel_header.go 渲染右侧面板折叠开关、macOS 顶行外框、顶栏控制分区与右端操作按钮。
package frame

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildPanelToggle 画钉在工作区右上角的单颗面板开关，开合时留在原处，图标右侧那格随开合淡入淡出。
func (a *view) buildPanelToggle(p theme.Palette, top, right float32) {
	m := locales.In(currentLocale())
	reduced := p.Reduced || a.ReduceMotion()
	openFn := func() bool {
		_ = a.Signals.Watch(kit.DomainPanel)
		return a.Panels.PanelOpen
	}
	labelFn := func() string {
		if openFn() {
			return m.PanelToggleClose()
		}
		return m.PanelToggleOpen()
	}
	kit.SplitPaneToggleButton("panel-toggle", labelFn, labelFn, openFn, true, reduced, p, func() {
		a.togglePanel()
	}).Style(s.Position(s.Absolute), s.Top(top), s.Right(right), s.ZIndex(30))
}

// buildPanelTopRow 画 macOS 顶行里右侧面板上方的那一段：
// 常规并排时左端画 20px 竖向分隔线与下方卡片内 1px 分隔线对齐；全屏展开/还原期间按 maxProgress 平滑插值宽度与分隔线透明度，
// 完全落位全屏态时撑满工作区顶行并按 leftPad 避让左上角红绿灯与导航按钮。
func (a *view) buildPanelTopRow(p theme.Palette, panelW, panelProgress, maxProgress, leftPad, rightPad float32, compact bool) {
	vibrant := false
	if c := currentUIContext(); c != nil {
		vibrant = c.Vibrancy().Peek()
	}
	fadeBg := p.WindowOuterColor(vibrant)
	fullyMaximized := maxProgress >= 1 && panelProgress >= 1 && a.Panels.PanelOpen && a.Panels.PanelHeader.Maximized
	if fullyMaximized {
		topRow := ui.Row().Key("panel-top-row").Style(
			s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Stretch), s.Overflow(s.Clip),
		)
		topRow.Children(func() {
			inner := ui.Row().Key("panel-top-inner").Style(
				s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Center),
				s.Padding(0, rightPad, 0, leftPad),
			).DragWindow()
			inner.Children(func() {
				a.buildPanelHeaderControls(p, compact, fadeBg, false)
			})
		})
		return
	}
	fullInnerW := kit.SplitShellWidth(max(float32(0), panelW-1), 1)
	innerW := kit.SplitShellWidth(max(float32(0), panelW-1), panelProgress)
	if innerW < 0.5 && !a.Panels.PanelOpen {
		ui.Box().Key("panel-top-row").Style(s.Width(0), s.NoShrink(true), s.Height(s.Fill), s.Overflow(s.Clip))
		return
	}
	topRow := ui.Row().Key("panel-top-row").Style(
		s.Width(1+innerW), s.NoShrink(true), s.Height(s.Fill), s.Align(s.Stretch), s.Overflow(s.Clip),
	).DragWindow()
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
	animating := panelProgress < 1 || maxProgress > 0
	// 顶栏内容裁剪边界严格止步于右上角 panel-toggle 保护区（rightPad）左侧，
	// 展开/收起全过程零滑入开关图标下方；动画期统一用平滑透明度淡入淡出（兼容毛玻璃与非毛玻璃）。
	fullClipW := max(float32(0), 1+fullInnerW-rightPad)
	clipW := max(float32(0), 1+innerW-rightPad)
	topRow.Children(func() {
		clipAttrs := []s.Attr{
			s.Width(clipW), s.NoShrink(true), s.Height(s.Fill), s.Align(s.Stretch), s.Overflow(s.Clip),
		}
		if panelProgress < 0.999 {
			fadeSpan := min(fullClipW, float32(72))
			availAlpha := float32(0)
			if fadeSpan > 0 && clipW > 0 {
				availAlpha = min(float32(1), clipW/fadeSpan)
			}
			clipAttrs = append(clipAttrs, s.Opacity(min(panelProgress, availAlpha)))
		}
		clip := ui.Row().Key("panel-top-clip").Style(clipAttrs...)
		clip.Children(func() {
			if clipW <= 0.5 && !a.Panels.PanelOpen {
				return
			}
			inner := ui.Row().Key("panel-top-inner").Style(
				s.Width(fullClipW), s.NoShrink(true), s.Height(s.Fill), s.Align(s.Center),
				s.Padding(0, 0, 0, leftPad),
			).DragWindow().IgnoreInput(!a.Panels.PanelOpen)
			inner.Children(func() {
				a.buildPanelHeaderControls(p, compact, fadeBg, animating)
			})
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
func (a *view) buildPanelHeaderControls(p theme.Palette, compact bool, fadeBg s.Color, maxMoving bool) {
	m := locales.In(currentLocale())
	reduced := p.Reduced || a.ReduceMotion()
	scrollSt := kit.EnsureScroll(&a.Panels.PanelTabScroll)

	ui.Row().Key("panel-heading").Style(s.MinWidth(0), s.Align(s.Center), s.Gap(2)).Children(func() {
		wrap := ui.Box().Key("panel-tabs-wrap").Style(s.MinWidth(0), s.Align(s.Center))
		wrapSize := wrap.Size()
		wrap.Children(func() {
			scroll := ui.ScrollView().Key("panel-tabs-scroll").Scrollbars(false).TrackScroll(scrollSt).
				Role(ui.RoleTabList).Label(m.PanelTabListLabel()).
				Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.MinWidth(0), s.Align(s.Center))
			overX := layout.AttachNativeHorizontalPhysics(scroll, scrollSt, layout.NativeScrollHorizontalOptions{
				Reduced: reduced,
				OnScroll: func(ev ui.ScrollEvent) bool {
					return a.handlePanelTabScrollInput(ev, reduced)
				},
			})
			scroll.Children(func() {
				inner := ui.Row().Key("panel-tabs-inner").Style(
					s.Align(s.Center), s.Gap(2), s.NoShrink(true),
					ui.LivePose(func() s.Transform {
						ox := overX.Get()
						if ox == 0 {
							return s.Transform{}
						}
						return s.Transform{X: -ox}
					}),
				)
				inner.Children(func() {
					ui.Dynamic(func() {
						_ = a.Signals.Watch(kit.DomainPanel)
						_ = a.Signals.Watch(kit.DomainPlugins)
						activeID, needReveal := a.syncPanelHeaderRevealState(m, maxMoving)
						for _, tab := range a.Panels.PanelTabs {
							current := tab.Id == activeID
							a.buildPanelTabChip(tab, current, current && needReveal, p)
						}
					})
				})
			})
			a.buildPanelTabFadeEdges(scrollSt, wrapSize, fadeBg)
		})

		ui.Dynamic(func() {
			_ = a.Signals.Watch(kit.DomainPanel)
			_ = a.Signals.Watch(kit.DomainPlugins)
			if !a.hasAddablePanel(m) {
				return
			}
			kit.IconButton(p, kit.IconButtonSpec{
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
				Ref:              &a.Panels.PanelAddBtnHandle,
				OnClick: func() {
					next := !a.Panels.PanelAddMenuOpen
					a.CloseTransientPopovers()
					a.Panels.PanelAddMenuOpen = next
					a.Panels.PanelAddMenuIdx = -1
					a.Signals.Notify(kit.DomainPanel)
					if !next {
						a.Signals.Notify(kit.DomainOverlays)
						return
					}
					// 延后到同帧 Post 通知浮层域，确保「+」按钮因 Active 态重建写回新 Ref 后再挂载 Popover 锚点。
					if c := currentUIContext(); c != nil {
						c.Post(func() {
							a.Signals.Notify(kit.DomainOverlays)
							focusElementDeferred(&a.Panels.PanelAddMenuHandle)
						})
					} else {
						a.Signals.Notify(kit.DomainOverlays)
					}
				},
			})
		})
	})

	ui.Spacer().Style(s.MinWidth(4))

	ui.Dynamic(func() {
		_ = a.Signals.Watch(kit.DomainPanel)
		_ = a.Signals.Watch(kit.DomainLayout)
		active := a.ActivePanelTab()
		showPopout := active != nil && active.Kind != state.PanelStart
		showFullScreen := !compact || a.Panels.PanelHeader.Maximized
		if !showPopout && !showFullScreen {
			return
		}
		ui.Row().Key("panel-top-actions").Style(s.NoShrink(true), s.Align(s.Center), s.Gap(2)).Children(func() {
			if showPopout {
				popID := active.Id
				a.panelTopActionButton("panel-popout-tab", m.PanelPopoutLabel(), icons.ExternalLink, p, func() {
					if a.host.PopoutPanelTab != nil {
						a.host.PopoutPanelTab(popID)
					}
				})
			}
			if showFullScreen {
				fullLabel := m.PanelFullScreenLabel()
				fullIcon := icons.Maximize2
				if a.Panels.PanelHeader.Maximized {
					fullLabel = m.PanelExitFullScreenLabel()
					fullIcon = icons.Minimize2
				}
				a.panelTopActionButton("panel-maximize-tab", fullLabel, fullIcon, p, func() {
					a.togglePanelMaximized()
				})
			}
		})
	})
}

func (a *view) syncPanelHeaderRevealState(m locales.Messages, animating bool) (activeID int, needReveal bool) {
	active := a.ActivePanelTab()
	activeLabel := ""
	if active != nil {
		activeID = active.Id
		activeLabel = a.panelTabLabelFor(active, m)
	}
	changed := a.Panels.PanelHeader.RevealActiveTab ||
		activeID != a.Panels.PanelHeader.LastActiveTabID ||
		len(a.Panels.PanelTabs) != a.Panels.PanelHeader.LastTabCount ||
		activeLabel != a.Panels.PanelHeader.LastActiveLabel ||
		(a.Panels.PanelOpen && !a.Panels.PanelHeader.LastPanelOpen) ||
		a.Panels.PanelHeader.Maximized != a.Panels.PanelHeader.LastMaximized ||
		(a.Panels.PanelHeader.LastMaxMoving && !animating)
	if a.Panels.PanelOpen {
		if animating {
			if changed {
				a.Panels.PanelHeader.RevealActiveTab = true
			}
			a.Panels.PanelHeader.LastMaxMoving = true
			return activeID, false
		}
		a.Panels.PanelHeader.RevealActiveTab = false
		a.Panels.PanelHeader.LastActiveTabID = activeID
		a.Panels.PanelHeader.LastTabCount = len(a.Panels.PanelTabs)
		a.Panels.PanelHeader.LastActiveLabel = activeLabel
		a.Panels.PanelHeader.LastPanelOpen = true
		a.Panels.PanelHeader.LastMaximized = a.Panels.PanelHeader.Maximized
		a.Panels.PanelHeader.LastMaxMoving = false
		return activeID, changed
	}
	a.Panels.PanelHeader.LastPanelOpen = false
	a.Panels.PanelHeader.LastMaxMoving = false
	return activeID, false
}

// panelTopActionButton 绘制面板顶栏右端 20×20（xs）辅助图标按钮，对齐 Electron IconButton size="xs"。
func (a *view) panelTopActionButton(key, label string, icon *ui.SVG, p theme.Palette, onClick func()) {
	kit.IconButton(p, kit.IconButtonSpec{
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
