// panel_header_tabs.go 实现右侧面板顶栏标签条的横向滚轮物理映射、GPU 边缘渐隐遮罩与单个可关闭标签芯片。
package frame

import (
	"fmt"
	"time"

	s "github.com/egoist/mygo/style"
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
	panelTabFadeWidth       float32 = 16
	panelTabNativeWheelSpan         = 250 * time.Millisecond
)

// handlePanelTabScrollInput 对齐旧版 Sideways(plainWheel: true)：
// 普通鼠标垂直滚轮直接横滚标签条，忽略 Ctrl+滚轮（缩放），触摸板原生横划 250ms 内防抖不叠加垂直量，Shift+滚轮留给 MyGo 原生横滚。
func (a *view) handlePanelTabScrollInput(ev ui.ScrollEvent, reduced bool) bool {
	if ev.Mods&ui.Ctrl != 0 {
		return false
	}
	now := time.Now()
	if c := currentUIContext(); c != nil {
		now = c.Now()
	}
	if !a.Panels.PanelHeader.LastWheelAt.IsZero() && now.Sub(a.Panels.PanelHeader.LastWheelAt) > panelTabNativeWheelSpan {
		a.Panels.PanelHeader.NativeSideways = false
	}
	a.Panels.PanelHeader.LastWheelAt = now
	if ev.DX != 0 {
		a.Panels.PanelHeader.NativeSideways = true
		a.Panels.PanelHeader.WheelActive = false
		return false
	}
	scrollSt := kit.EnsureScroll(&a.Panels.PanelTabScroll)
	curX, maxX, scrolling := ui.Untrack(scrollSt.X), ui.Untrack(scrollSt.MaxX), ui.Untrack(scrollSt.Scrolling)
	if a.Panels.PanelHeader.NativeSideways || ev.DY == 0 || maxX <= 0.5 {
		return false
	}
	if ev.Mods&ui.Shift != 0 {
		a.Panels.PanelHeader.WheelActive = false
		return false
	}
	if ev.Precise || reduced {
		a.Panels.PanelHeader.WheelActive = false
		scrollSt.ScrollTo(min(maxX, max(0, curX+ev.DY)), 0)
		return true
	}
	base := curX
	if a.Panels.PanelHeader.WheelActive && scrolling {
		curDir := a.Panels.PanelHeader.WheelTargetX - curX
		if (ev.DY > 0 && curDir >= 0) || (ev.DY < 0 && curDir <= 0) {
			base = a.Panels.PanelHeader.WheelTargetX
		}
	}
	targetX := min(maxX, max(0, base+ev.DY))
	a.Panels.PanelHeader.WheelTargetX = targetX
	a.Panels.PanelHeader.WheelActive = true
	scrollSt.ScrollTo(targetX, 0, ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut})
	return true
}

// buildPanelTabEdgeFades 在不透明顶栏的横向滚动标签条左右两端绘制纯 GPU FillGradient 渐隐条（IgnoreInput(true)），
// 零 Element.Mask（杜绝拖拽改宽与横向滚动触发 CPU ClipMask + Metal waitLast()）；
// macOS 动态毛玻璃顶栏下跳过实色补丁保持零白块色差与干净硬件裁切。
func (a *view) buildPanelTabEdgeFades(inCardHeader bool, scrollSt *ui.ScrollState, wrapSize ui.Reader[ui.Size]) {
	pal := theme.Reader()
	var vibrancy ui.Reader[bool]
	if !inCardHeader {
		if c := currentUIContext(); c != nil {
			vibrancy = c.Vibrancy()
		}
	}
	fadeColor := func() s.Color {
		cur := pal.Peek()
		if !inCardHeader {
			return cur.WindowBg
		}
		return cur.Shell
	}
	fadeMemo := ui.NewMemo(func() [2]float32 {
		if !inCardHeader && vibrancy != nil && vibrancy.Get() {
			return [2]float32{}
		}
		viewW, maxX, curX := wrapSize.Get().Width, scrollSt.MaxX(), scrollSt.X()
		if viewW <= 1 || maxX <= 1 {
			return [2]float32{}
		}
		var leftPx, rightPx float32
		if curX > 0.5 {
			leftPx = min(panelTabFadeWidth, min(viewW/2, curX))
		}
		if rem := maxX - curX; maxX > 2 && rem > 2 {
			rightPx = min(panelTabFadeWidth, min(viewW/2, rem))
		}
		return [2]float32{leftPx, rightPx}
	})
	paintSide := func(suffix string, pos s.Attr, angle float32, idx int) {
		ui.Show(func() bool { return fadeMemo.Get()[idx] > 0.5 }, func() {
			el := ui.Box().Key("panel-tabs-edge"+suffix).Style(
				s.Position(s.Absolute), pos, s.Top(0), s.Bottom(0), s.ZIndex(10),
				s.Width(func() s.Length { return s.Px(fadeMemo.Get()[idx]) }),
			).IgnoreInput(true).Draw(func(painter *ui.Painter, r ui.Rect) {
				if bg := fadeColor(); bg.IsSet() && bg.A > 0 {
					painter.FillGradient(r, layout.EdgeFadeGradient(bg, angle), 0)
				}
			})
			theme.RepaintOn(el, pal)
		})
	}
	paintSide("-left", s.Left(0), 90, 0)
	paintSide("-right", s.Right(0), 270, 1)
}

// revealPanelTabInScroll 确保激活标签页在横向滚动容器内完整可见，并避开左右缘渐隐羽化区避免切成半截残影。
// 返回 false 表示当前尚未完成有效布局测量，调用方可回落到原生 ScrollIntoView。
func revealPanelTabInScroll(chip, scroll ui.Element, scrollSt *ui.ScrollState, isFirst, isLast bool) bool {
	if !chip.Valid() || !scroll.Valid() || scrollSt == nil {
		return false
	}
	sr, cr := scroll.Bounds(), chip.Bounds()
	if sr.W <= 1 || cr.W <= 1 {
		return false
	}
	curX, maxX := ui.Untrack(scrollSt.X), ui.Untrack(scrollSt.MaxX)
	if maxX <= 1 {
		return true
	}
	if isFirst {
		if curX > 0.5 {
			scrollSt.ScrollTo(0, 0)
		}
		return true
	}
	if isLast {
		if maxX-curX > 0.5 {
			scrollSt.ScrollTo(maxX, 0)
		}
		return true
	}
	rightPad := panelTabFadeWidth + 4
	if cr.X+cr.W > sr.X+sr.W-rightPad {
		delta := (cr.X + cr.W) - (sr.X + sr.W - rightPad)
		scrollSt.ScrollTo(min(maxX, curX+delta), 0)
		return true
	}
	leftPad := panelTabFadeWidth + 4
	if curX > 0.5 && cr.X < sr.X+leftPad {
		delta := (sr.X + leftPad) - cr.X
		scrollSt.ScrollTo(max(float32(0), curX-delta), 0)
	}
	return true
}

// buildPanelTabChip 对齐旧版 ClosableTab：图标 + 名称（窄面板下非激活标签适度收窄优先保障激活标签完整展示）+ 关闭按钮 + 中键关闭。
func (a *view) buildPanelTabChip(tab *state.PanelTab, current, reveal, multiTab, isFirst, isLast bool, scroll ui.Element, scrollSt *ui.ScrollState, wrapSize ui.Reader[ui.Size]) {
	c := currentUIContext()
	pal := theme.Reader()
	msgsFn := func() locales.Messages {
		if c != nil {
			return locales.In(c.Locale())
		}
		return locales.In("")
	}
	labelFn := func() string { return a.panelTabLabelFor(tab, msgsFn()) }
	tabID := tab.Id
	chipHoverSig := ui.NewSignal(false)

	chip := ui.Row().Key(fmt.Sprintf("panel-tab-%d", tabID)).Group().Style(
		s.Height(26), s.NoShrink(true), s.Align(s.Center), s.Padding(0, 2, 0, 0),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			bg, hoverBg := s.Transparent, cur.CardHover.Alpha(0.6)
			if current {
				bg, hoverBg = cur.CardHover, cur.CardHover
			}
			return s.Of(s.Radius(cur.RBtn), s.Background(bg), s.Hover(s.Background(hoverBg)), theme.HoverAttr(cur.Animating))
		}),
	)
	chip.OnHover(func(in bool) { chipHoverSig.Set(in) })
	if current {
		chipSize := chip.Size()
		var lastWrapW, lastMaxX float32
		didReveal := !reveal
		ui.Effect(func() {
			cw := chipSize.Get().Width
			ww, maxX := float32(0), float32(0)
			if wrapSize != nil {
				ww = wrapSize.Get().Width
			}
			if scrollSt != nil {
				maxX = scrollSt.MaxX()
			}
			if cw <= 0 {
				return
			}
			resized := ww > 0 && lastWrapW > 0 && (ww < lastWrapW-1 || ww > lastWrapW+1)
			maxXGrew := maxX > 1 && lastMaxX <= 1
			if ww > 0 {
				lastWrapW = ww
			}
			if maxX > 0 {
				lastMaxX = maxX
			}
			if didReveal && !resized && !maxXGrew {
				return
			}
			if maxX > 1 {
				didReveal = true
			}
			runReveal := func() {
				if chip.Valid() && !revealPanelTabInScroll(chip, scroll, scrollSt, isFirst, isLast) {
					chip.ScrollIntoView(ui.ScrollIntoViewOptions{})
				}
			}
			if c != nil {
				c.Post(runReveal)
			} else {
				runReveal()
			}
		})
	}
	attachMiddleClose := func(el ui.Element) {
		el.OnPointer(func(ev ui.PointerEvent) {
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button == 2 {
					a.Panels.PanelHeader.MiddleDownTabID = tabID
				}
			case ui.PointerCancel:
				if a.Panels.PanelHeader.MiddleDownTabID == tabID {
					a.Panels.PanelHeader.MiddleDownTabID = 0
				}
			case ui.PointerRelease:
				if ev.Button != 2 {
					return
				}
				matched := a.Panels.PanelHeader.MiddleDownTabID == tabID
				a.Panels.PanelHeader.MiddleDownTabID = 0
				r := chip.Bounds()
				if matched && r.W > 0 && r.H > 0 &&
					ev.Window.X >= r.X && ev.Window.Y >= r.Y &&
					ev.Window.X <= r.X+r.W && ev.Window.Y <= r.Y+r.H {
					a.closePanelTab(tabID)
				}
			}
		})
	}
	attachMiddleClose(chip)

	chip.Children(func() {
		sel := ui.ButtonBase().Key(fmt.Sprintf("panel-tab-sel-%d", tabID)).
			Role(ui.RoleTab).AccessSelected(current).Label(labelFn).Style(
			s.Height(s.Fill), s.Padding(0, 4, 0, 8), s.Align(s.Center), s.Cursor(s.CursorPointer),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				fg := cur.Icon
				if current {
					fg = cur.Ink
				}
				return s.Of(s.TextColor(fg), s.GroupHover(s.TextColor(cur.Ink)), theme.HoverAttr(cur.Animating))
			}),
		)
		if a.panelTabTooltipFor(tab, msgsFn()) != "" {
			theme.AttachTooltip(sel, func() string { return a.panelTabTooltipFor(tab, msgsFn()) }, theme.TooltipBottom)
		}
		sel.Children(func() {
			unread := a.panelTabUnread(tab, msgsFn())
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				a.buildPanelTabIconWithBadge(tab, s.Color{}, unread, chipHoverSig)
				maxLabelW := float32(160)
				if multiTab && !current {
					maxLabelW = 116
				}
				ui.Text(labelFn).Style(s.FontSize(13), s.MaxWidth(maxLabelW), s.SingleLine(true), s.Ellipsis("…"))
			})
		})
		sel.OnClick(func() { a.selectPanelTab(tabID) })
		attachMiddleClose(sel)
		if tab.Kind == state.PanelTerminal {
			termTab := tab
			sel.ContextMenu(func(menu *ui.Menu) {
				menu.Item(msgsFn().TerminalRenameAction()).OnClick(func() {
					terminal.OpenTerminalRenameDialog(a.App, a.host.Terminal, termTab)
				})
			})
		}

		closeLabelFn := func() string { return msgsFn().PanelCloseTabLabel(labelFn()) }
		closeHoverSig := ui.NewSignal(false)
		closeBtn := ui.ButtonBase().Key(fmt.Sprintf("panel-tab-close-%d", tabID)).Label(closeLabelFn).Style(
			s.Width(16), s.Height(16), s.NoShrink(true),
			s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				ch := closeHoverSig.Get()
				bgCol := s.Transparent
				if ch {
					bgCol = cur.Elevated
				}
				fg := cur.Icon
				if current {
					fg = cur.Ink
				}
				opacity := float32(0)
				switch {
				case ch:
					opacity = 1
				case current || chipHoverSig.Get():
					opacity = 0.60
				}
				return s.Of(s.Radius(cur.RSM), s.Background(bgCol), s.TextColor(fg), s.Opacity(opacity), theme.HoverAttr(cur.Animating))
			}),
		)
		closeBtn.OnHover(func(in bool) { closeHoverSig.Set(in) })
		theme.AttachTooltip(closeBtn, closeLabelFn, theme.TooltipBottom)
		closeBtn.Children(func() {
			kit.AnimatedIcon(fmt.Sprintf("panel-tab-close-ico-%d", tabID), icons.Close, 11, s.Color{}, closeHoverSig, a.ReduceMotion())
		})
		closeBtn.OnClick(func() { a.closePanelTab(tabID) })
		attachMiddleClose(closeBtn)
	})
}
