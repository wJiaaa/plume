// panel_header.go 渲染右侧面板折叠开关、macOS 顶行外框、顶栏控制分区与右端操作按钮。
package frame

import (
	"math"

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
func (a *view) buildPanelToggle(top, right float32) {
	c := currentUIContext()
	openFn := func() bool {
		_ = a.Signals.Watch(kit.DomainPanel)
		return a.Panels.PanelOpen
	}
	labelFn := func() string {
		m := locales.In("")
		if c != nil {
			m = locales.In(c.Locale())
		}
		if openFn() {
			return m.PanelToggleClose()
		}
		return m.PanelToggleOpen()
	}
	kit.SplitPaneToggleButton("panel-toggle", labelFn, labelFn, openFn, true, a.ReduceMotion(), func() {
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
func (a *view) buildPanelTopRowLive(live PanelTopRowLiveLayout) {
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
				).Children(func() {
					a.buildPanelHeaderControls(mode.compact, false, func() bool { return false })
				})
			})
			return
		}
		pal := theme.Reader()
		topRow := ui.Row().Key("panel-top-row").Style(
			s.Width(func() s.Length { return s.Px(1 + metricsMemo.Get().innerW) }),
			s.NoShrink(true), s.Height(s.Fill), s.Align(s.Stretch), s.Overflow(s.Clip),
		)
		topRow.DrawOver(func(painter *ui.Painter, r ui.Rect) {
			if a := metricsMemo.Peek().dividerAlpha; a > 0.005 {
				painter.Fill(ui.Rect{X: r.X, Y: r.Y + (r.H-20)/2, W: 1, H: 20}, pal.Peek().LineFloat.Alpha(a), 0)
			}
		})
		firstDiv := true
		ui.Watch(func() float32 { return metricsMemo.Get().dividerAlpha }, func(_, _ float32) {
			if firstDiv {
				firstDiv = false
				return
			}
			topRow.Repaint()
		})
		theme.RepaintOn(topRow, pal)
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
				).IgnoreInput(func() bool {
					_ = a.Signals.Watch(kit.DomainPanel)
					return !a.Panels.PanelOpen
				}).Children(func() {
					a.buildPanelHeaderControls(mode.compact, false, animatingFn)
				})
			})
		})
	})
}

// buildPanelHeaderControls 按旧版 Electron PanelArea.tsx 对齐顶栏分区：
// 左侧 [横滚标签条 + 加号按钮]，中间可拖窗口留白，右侧靠右固定 [弹出独立窗口, 全屏/退出全屏]。
func (a *view) buildPanelHeaderControls(compact, inCardHeader bool, maxMoving func() bool) {
	a.buildPanelHeaderControlsLive(func() bool { return compact }, inCardHeader, maxMoving)
}

func (a *view) buildPanelHeaderControlsLive(compactFn func() bool, inCardHeader bool, maxMoving func() bool) {
	c := currentUIContext()
	pal := theme.Reader()
	reducedFn := theme.ReducedOf(pal)
	isReduced := func() bool { return reducedFn() || a.ReduceMotion() }
	msgsFn := func() locales.Messages {
		if c != nil {
			return locales.In(c.Locale())
		}
		return locales.In("")
	}
	scrollSt := kit.EnsureScroll(&a.Panels.PanelTabScroll)
	animatingMemo := ui.NewMemo(func() bool { return maxMoving != nil && maxMoving() })

	ui.Row().Key("panel-heading").Style(s.MinWidth(0), s.Align(s.Center), s.Gap(2)).Children(func() {
		wrap := ui.Box().Key("panel-tabs-wrap").Style(s.MinWidth(0), s.Align(s.Center))
		wrapSize := wrap.Size()
		wrap.Children(func() {
			scroll := ui.ScrollView().Key("panel-tabs-scroll").Scrollbars(false).TrackScroll(scrollSt).
				Role(ui.RoleTabList).Label(func() string { return msgsFn().PanelTabListLabel() }).
				Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.MinWidth(0), s.Align(s.Center))
			overX := layout.AttachNativeHorizontalPhysics(scroll, scrollSt, layout.NativeScrollHorizontalOptions{
				ReducedFn: isReduced,
				OnScroll: func(ev ui.ScrollEvent) bool {
					return a.handlePanelTabScrollInput(ev, ui.Untrack(isReduced))
				},
			})
			scroll.Children(func() {
				inner := ui.Row().Key("panel-tabs-inner").Style(
					s.Align(s.Center), s.Gap(2), s.NoShrink(true),
					ui.LivePose(func() s.Transform {
						if rx := float32(math.Round(float64(-overX.Get()))); rx != 0 {
							return s.Transform{X: rx}
						}
						return s.Transform{}
					}),
				)
				inner.Children(func() {
					ui.Dynamic(func() {
						_ = a.Signals.Watch(kit.DomainPanel)
						_ = a.Signals.Watch(kit.DomainPlugins)
						m := msgsFn()
						activeID, needReveal := a.syncPanelHeaderRevealState(m, animatingMemo.Get())
						multiTab := len(a.Panels.PanelTabs) > 1
						for idx, tab := range a.Panels.PanelTabs {
							current := tab.Id == activeID
							isFirst, isLast := idx == 0, idx == len(a.Panels.PanelTabs)-1
							a.buildPanelTabChip(tab, current, current && needReveal, multiTab, isFirst, isLast, scroll, scrollSt, wrapSize)
						}
					})
				})
			})
			a.buildPanelTabEdgeFades(inCardHeader, scrollSt, wrapSize)
		})

		addLabelFn := func() string { return msgsFn().PanelAddLabel() }
		kit.IconButton(kit.IconButtonSpec{
			Key:              "panel-add-tab",
			Icon:             icons.Plus,
			LabelFunc:        addLabelFn,
			TooltipFunc:      addLabelFn,
			TooltipPlacement: kit.TooltipBottom,
			Size:             22,
			IconSize:         13,
			ShrinkZero:       true,
			Ref:              &a.Panels.PanelAddBtnHandle,
			OnClick:          func() { a.openNewStartTab() },
		}).Style(theme.StyleOf(pal, func(cur theme.Palette) s.Attr { return s.Radius(cur.RBtn) }))
	})

	ui.Spacer().Style(s.MinWidth(4), s.Height(s.Fill)).DragWindow()

	showPopout := ui.NewMemo(func() bool {
		_ = a.Signals.Watch(kit.DomainPanel)
		active := a.ActivePanelTab()
		return active != nil && active.Kind != state.PanelStart
	})
	showFullScreen := ui.NewMemo(func() bool {
		_ = a.Signals.Watch(kit.DomainPanel)
		_ = a.Signals.Watch(kit.DomainLayout)
		return (compactFn == nil || !compactFn()) || a.Panels.PanelHeader.Maximized
	})
	maximizedMemo := ui.NewMemo(func() bool {
		_ = a.Signals.Watch(kit.DomainPanel)
		return a.Panels.PanelHeader.Maximized
	})
	ui.Show(func() bool { return showPopout.Get() || showFullScreen.Get() }, func() {
		ui.Row().Key("panel-top-actions").Style(s.NoShrink(true), s.Align(s.Center), s.Gap(2)).Children(func() {
			ui.Show(showPopout, func() {
				popLabelFn := func() string { return msgsFn().PanelPopoutLabel() }
				kit.IconButton(kit.IconButtonSpec{
					Key:              "panel-popout-tab",
					Icon:             icons.ExternalLink,
					LabelFunc:        popLabelFn,
					TooltipFunc:      popLabelFn,
					TooltipPlacement: kit.TooltipBottom,
					Size:             20,
					IconSize:         12,
					ShrinkZero:       true,
					OnClick: func() {
						if active := a.ActivePanelTab(); active != nil && a.host.PopoutPanelTab != nil {
							a.host.PopoutPanelTab(active.Id)
						}
					},
				})
			})
			ui.Show(showFullScreen, func() {
				fullLabelFn := func() string {
					if maximizedMemo.Get() {
						return msgsFn().PanelExitFullScreenLabel()
					}
					return msgsFn().PanelFullScreenLabel()
				}
				hoverSig := ui.NewSignal(false)
				btn := ui.ButtonBase().Key("panel-maximize-tab").Label(fullLabelFn).Style(
					s.Width(20), s.Height(20), s.NoShrink(true),
					s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
					theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
						return s.Of(
							s.Radius(cur.RSM), s.Background(s.Transparent), s.TextColor(cur.Icon),
							s.Hover(s.Background(cur.CardHover), s.TextColor(cur.Ink)),
							s.Pressed(s.Background(cur.Elevated), s.TextColor(cur.Ink)),
							theme.HoverAttr(cur.Animating),
						)
					}),
				)
				btn.OnHover(func(in bool) { hoverSig.Set(in) })
				theme.AttachTooltip(btn, fullLabelFn, theme.TooltipBottom)
				btn.Children(func() {
					ui.Show(maximizedMemo, func() {
						kit.AnimatedIcon("panel-max-ico-min", icons.Minimize2, 12, s.Color{}, hoverSig, a.ReduceMotion())
					}, func() {
						kit.AnimatedIcon("panel-max-ico-max", icons.Maximize2, 12, s.Color{}, hoverSig, a.ReduceMotion())
					})
				})
				btn.OnClick(func() { a.togglePanelMaximized() })
			})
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
