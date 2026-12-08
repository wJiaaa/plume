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

type panelTopRowMetrics struct {
	panelW, panelProgress, maxProgress, leftPad, rightPad float32
	fullInnerW, innerW, fullClipW, clipW, dividerAlpha    float32
	fullyMaximized, collapsed, compact, animating         bool
}

// buildPanelTopRowLive 响应式渲染 macOS 顶行里右侧面板上方的标签条与右端操作区：
// 拖拽调宽与滑行期间仅更新宽度/内边距/透明度和分隔线重绘，零重建保留横向滚动位置与动画连续性。
func (a *view) buildPanelTopRowLive(p theme.Palette, live PanelTopRowLiveLayout) {
	vibrant := false
	if c := currentUIContext(); c != nil {
		vibrant = c.Vibrancy().Peek()
	}
	fadeBg := p.WindowOuterColor(vibrant)
	readF := func(fn func() float32) float32 {
		if fn != nil {
			return fn()
		}
		return 0
	}
	readB := func(fn func() bool) bool {
		return fn != nil && fn()
	}
	metricsMemo := ui.NewMemo(func() panelTopRowMetrics {
		_ = a.Signals.Watch(kit.DomainPanel)
		pw, pp, mp, lp, rp := readF(live.PanelW), readF(live.PanelProgress), readF(live.MaxProgress), readF(live.LeftPad), readF(live.RightPad)
		fullyMax := mp >= 1 && pp >= 1 && a.Panels.PanelOpen && a.Panels.PanelHeader.Maximized
		fullInnerW := kit.SplitShellWidth(max(float32(0), pw-1), 1)
		innerW := kit.SplitShellWidth(max(float32(0), pw-1), pp)
		collapsed := !fullyMax && innerW < 0.5 && !a.Panels.PanelOpen
		fadeEnd := min(fullInnerW, rp+48)
		var divA float32
		if innerW > rp {
			if span := fadeEnd - rp; span > 0 {
				divA = min(float32(1), (innerW-rp)/span)
			} else {
				divA = 1
			}
		}
		divA *= max(float32(0), 1-mp)
		return panelTopRowMetrics{
			panelW: pw, panelProgress: pp, maxProgress: mp, leftPad: lp, rightPad: rp,
			fullInnerW: fullInnerW, innerW: innerW,
			fullClipW: max(float32(0), 1+fullInnerW-rp), clipW: max(float32(0), 1+innerW-rp),
			dividerAlpha: divA, fullyMaximized: fullyMax, collapsed: collapsed,
			compact: readB(live.Compact), animating: pp < 1 || mp > 0,
		}
	})
	modeMemo := ui.NewMemo(func() panelShellMode {
		m := metricsMemo.Get()
		return panelShellMode{collapsed: m.collapsed, fullyMaximized: m.fullyMaximized, compact: m.compact}
	})
	animatingFn := func() bool { return metricsMemo.Get().animating }

	ui.DynamicOn(modeMemo.Get, func(mode panelShellMode) {
		if mode.collapsed {
			ui.Box().Key("panel-top-row").Style(s.Width(0), s.NoShrink(true), s.Height(s.Fill), s.Overflow(s.Clip))
			return
		}
		if mode.fullyMaximized {
			ui.Row().Key("panel-top-row").Style(
				s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Stretch), s.Overflow(s.Clip),
			).Children(func() {
				ui.Row().Key("panel-top-inner").Style(
					s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Align(s.Center),
					s.Padding(func() s.Edges { m := metricsMemo.Get(); return s.Pad(0, m.rightPad, 0, m.leftPad) }),
				).DragWindow().Children(func() {
					a.buildPanelHeaderControls(p, mode.compact, fadeBg, func() bool { return false })
				})
			})
			return
		}
		topRow := ui.Row().Key("panel-top-row").Style(
			s.Width(func() s.Length { return s.Px(1 + metricsMemo.Get().innerW) }),
			s.NoShrink(true), s.Height(s.Fill), s.Align(s.Stretch), s.Overflow(s.Clip),
		).DragWindow()
		topRow.DrawOver(func(painter *ui.Painter, r ui.Rect) {
			if a := metricsMemo.Peek().dividerAlpha; a > 0.005 {
				painter.Fill(ui.Rect{X: r.X, Y: r.Y + (r.H-20)/2, W: 1, H: 20}, p.LineFloat.Alpha(a), 0)
			}
		})
		ui.Watch(func() float32 { return metricsMemo.Get().dividerAlpha }, func(_, _ float32) { topRow.Repaint() })
		topRow.Children(func() {
			clip := ui.Row().Key("panel-top-clip").Style(
				s.Width(func() s.Length { return s.Px(metricsMemo.Get().clipW) }),
				s.NoShrink(true), s.Height(s.Fill), s.Align(s.Stretch), s.Overflow(s.Clip),
				ui.LiveOpacity(func() float32 {
					m := metricsMemo.Get()
					if m.panelProgress >= 0.999 {
						return 1
					}
					fadeSpan := min(m.fullClipW, float32(72))
					availAlpha := float32(0)
					if fadeSpan > 0 && m.clipW > 0 {
						availAlpha = min(float32(1), m.clipW/fadeSpan)
					}
					return min(m.panelProgress, availAlpha)
				}),
			)
			clip.Children(func() {
				ui.Row().Key("panel-top-inner").Style(
					s.Width(func() s.Length { return s.Px(metricsMemo.Get().fullClipW) }),
					s.NoShrink(true), s.Height(s.Fill), s.Align(s.Center),
					s.Padding(func() s.Edges { return s.Pad(0, 0, 0, metricsMemo.Get().leftPad) }),
				).DragWindow().IgnoreInput(func() bool {
					_ = a.Signals.Watch(kit.DomainPanel)
					return !a.Panels.PanelOpen
				}).Children(func() {
					a.buildPanelHeaderControls(p, mode.compact, fadeBg, animatingFn)
				})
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
func (a *view) buildPanelHeaderControls(p theme.Palette, compact bool, fadeBg s.Color, maxMoving func() bool) {
	m := locales.In(currentLocale())
	reduced := p.Reduced || a.ReduceMotion()
	scrollSt := kit.EnsureScroll(&a.Panels.PanelTabScroll)
	animatingMemo := ui.NewMemo(func() bool { return maxMoving != nil && maxMoving() })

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
						activeID, needReveal := a.syncPanelHeaderRevealState(m, animatingMemo.Get())
						multiTab := len(a.Panels.PanelTabs) > 1
						for idx, tab := range a.Panels.PanelTabs {
							current := tab.Id == activeID
							isLast := idx == len(a.Panels.PanelTabs)-1
							a.buildPanelTabChip(tab, current, current && needReveal, multiTab, isLast, scroll, scrollSt, wrapSize, p)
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
