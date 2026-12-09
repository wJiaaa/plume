// overlays_cmdk.go 渲染 Cmd+K 快速命令面板，动效与交互对齐旧版 Plume CommandPalette（Overlay 原地微缩放、遮罩防穿透与焦点归还）。
package overlays

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildCmdKOverlay(p theme.Palette) {
	reducedFn := a.ReduceMotion
	openReader := func() bool {
		a.Signals.Watch(kit.DomainOverlays)
		return a.Overlays.CmdKOpen
	}
	track := &a.host.cmdKTrack
	mounted, animating := theme.BindDialogMotion(track, openReader, reducedFn)
	ui.Show(mounted.Get, func() {
		a.buildCmdKOverlayBody(p, track, openReader, animating, reducedFn())
	})
}

func (a *view) buildCmdKOverlayBody(p theme.Palette, track *theme.DialogMotionTrack, openReader func() bool, animating ui.Reader[bool], reduced bool) {
	c := ui.Current()
	winSize := c.Size()
	m := locales.In(c.Locale())
	scrimAlpha := kit.LerpFloat32(0.40, 0.50, p.DarkMix)
	leavingReader := func() bool { return !openReader() }

	querySig := ui.NewSignal(a.Overlays.CmdKQuery)
	activeSig := ui.NewSignal(a.Overlays.CmdKActive)
	scrollSt := kit.EnsureScroll(&a.Overlays.CmdKScroll)

	closeCmdK := func() {
		if !a.Overlays.CmdKOpen {
			return
		}
		a.Overlays.CmdKOpen = false
		a.Signals.Notify(kit.DomainOverlays)
	}

	entriesMemo := ui.NewMemoFunc(func() []CmdKEntry {
		a.Signals.Watch(kit.DomainOverlays)
		return a.cmdKEntries(m, querySig.Get())
	}, nil)

	execEntry := func(e CmdKEntry) {
		if !a.Overlays.CmdKOpen {
			return
		}
		a.Overlays.CmdKOpen = false
		a.Signals.Notify(kit.DomainOverlays)
		if e.Run != nil {
			e.Run()
		}
	}

	panelWFn := func() s.Length {
		winW := winSize.Get().Width
		return s.Px(min(float32(560), max(float32(320), winW-40)))
	}
	maxCardHFn := func() s.Length {
		winH := winSize.Get().Height
		return s.Px(max(float32(220), winH-32))
	}
	maxListHVal := func() float32 {
		winH := winSize.Peek().Height
		return min(float32(420), max(float32(180), winH*0.55))
	}
	maxListHFn := func() s.Length {
		winH := winSize.Get().Height
		return s.Px(min(float32(420), max(float32(180), winH*0.55)))
	}

	scrollActiveIntoView := func(idx int) {
		const estRowH float32 = 38
		listH := maxListHVal()
		top := float32(idx) * estRowH
		bot := top + estRowH
		curY := scrollSt.Y()
		if top < curY {
			scrollSt.ScrollTo(0, top)
		} else if bot > curY+listH-16 {
			scrollSt.ScrollTo(0, max(float32(0), bot-(listH-16)))
		}
	}

	pointerGate := kit.NewPointerHoverGate()
	ui.Watch(openReader, func(nextOpen, _ bool) {
		if nextOpen {
			pointerGate.Reset()
		}
	})

	ui.Overlay(func() {
		backdrop := ui.Box().Key("cmdk-backdrop").Style(
			s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
		).IgnoreInput(leavingReader).AccessHidden(leavingReader)
		backdrop.OnPress(func(down bool) {
			if down && a.Overlays.CmdKOpen {
				closeCmdK()
			}
		})
		backdrop.Draw(func(painter *ui.Painter, r ui.Rect) {
			cur, moving, _ := track.Sample(painter.Now())
			if moving {
				painter.RepaintNext()
			}
			if cur <= kit.DialogOverlayEpsilon {
				return
			}
			painter.Fill(r, s.RGBA(0, 0, 0, scrimAlpha*cur), 0)
		})
		theme.BindDialogBackdropRepaint(backdrop, openReader, animating)

		host := ui.Box().Key("cmdk-host").Style(
			s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
			s.Align(s.Center), s.Justify(s.Center),
		).PassThrough(true).IgnoreInput(leavingReader).AccessHidden(leavingReader)
		theme.BindDialogModalGate(leavingReader, backdrop, host)

		host.Children(func() {
			card := ui.Column().Key("cmdk-card").Style(
				s.Width(panelWFn), s.MaxHeight(maxCardHFn),
				s.Radius(p.RDialog), s.Background(p.Float),
				s.BorderWidth(1), s.BorderColor(p.LineFloat), s.Overflow(s.Clip),
				theme.DialogShadowAttr(p.DarkMix),
			).Role(ui.RoleDialog).Label(m.MenuCommandPalette()).
				IgnoreInput(leavingReader).AccessHidden(leavingReader)

			ui.Effect(func() {
				if animating.Get() || !openReader() {
					card.Effect(theme.DialogScaleFadeEffect(track, theme.DialogEffectMargin))
				} else {
					card.Effect(nil)
				}
			})

			// backdrop 覆盖整屏拦截卡片外点击；严禁叠写 card.OnPressOutside，避免点击上层 Toast 时误关命令面板。
			card.OverlayShortcut(0, ui.KeyEscape, closeCmdK)
			card.OverlayShortcut(ui.Cmd, ui.KeyK, closeCmdK)

			card.OnPointerMove(func(px, py float32) {
				if !a.Overlays.CmdKOpen || animating.Peek() {
					return
				}
				pointerGate.ObserveMove(card, px, py)
			})

			card.Children(func() {
				ui.Row().Key("cmdk-search-row").Style(
					s.Width(s.Fill), s.Height(46), s.Padding(0, 14), s.Gap(10), s.Align(s.Center),
					s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.LineSoft),
				).Children(func() {
					ui.Icon(icons.Search).Style(s.Width(15), s.Height(15), s.TextColor(p.InkFaint), s.NoShrink(true))
					in := ui.TextInputBase(querySig)
					in.Placeholder(m.CmdKSearchPlaceholder())
					in.Key("cmdk-input").Label(m.CmdKSearchLabel()).Ref(&a.Overlays.CmdKInputHandle).Style(
						s.FontSize(14), s.TextColor(p.Ink), s.PlaceholderColor(p.InkFaint),
						s.Grow(1), s.MinWidth(0),
					)
					in.OnChange(func() {
						q := querySig.Peek()
						a.Overlays.CmdKQuery = q
						if q != a.Overlays.CmdKPrevQuery {
							a.Overlays.CmdKPrevQuery = q
							a.Overlays.CmdKActive = 0
							activeSig.Set(0)
							pointerGate.LockKeyboard()
							scrollSt.ScrollTo(0, 0)
						}
					})
					in.OnTextKey(func(k ui.TextKey) bool {
						if !a.Overlays.CmdKOpen {
							return false
						}
						entries := entriesMemo.Peek()
						switch k.Key {
						case ui.KeyDown:
							if len(entries) > 0 {
								next := (activeSig.Peek() + 1) % len(entries)
								a.Overlays.CmdKActive = next
								activeSig.Set(next)
								pointerGate.LockKeyboard()
								scrollActiveIntoView(next)
							}
							return true
						case ui.KeyUp:
							if len(entries) > 0 {
								next := (activeSig.Peek() - 1 + len(entries)) % len(entries)
								a.Overlays.CmdKActive = next
								activeSig.Set(next)
								pointerGate.LockKeyboard()
								scrollActiveIntoView(next)
							}
							return true
						case ui.KeyEnter:
							idx := activeSig.Peek()
							if len(entries) > 0 && idx >= 0 && idx < len(entries) {
								execEntry(entries[idx])
							}
							return true
						case ui.KeyEscape:
							closeCmdK()
							return true
						}
						return false
					})
					// 延后一帧聚焦搜索框，让 coreOverlay 先记录打开前焦点（对齐旧版 CommandPalette.tsx），关闭后焦点准确归还。
					if a.Overlays.CmdKOpen {
						focusLoop := ui.OnFrame(func(ui.Frame) bool {
							if a.Overlays.CmdKOpen && in.Valid() {
								in.Focus()
							}
							return false
						})
						ui.OnCleanup(focusLoop.Stop)
					}
					ui.Text("Esc").Style(
						s.FontSize(11), s.TextColor(p.InkFaint), s.Padding(2, 5),
						s.Radius(p.RXS), s.BorderWidth(1), s.BorderColor(p.LineSoft), s.NoShrink(true),
					)
				})

				ui.Box().Key("cmdk-list-wrap").Style(s.Width(s.Fill), s.Height(maxListHFn)).Children(func() {
					anim.NativeScroll(p, "cmdk-scroll", scrollSt, anim.NativeScrollOptions{
						Height:      maxListHVal(),
						Reduced:     reduced,
						TopInset:    4,
						BottomInset: 4,
					}, func() {
						ui.Column().Style(s.Width(s.Fill), s.Padding(6, 6, 14, 6), s.Gap(2)).Children(func() {
							ui.Dynamic(func() {
								entries := entriesMemo.Get()
								if len(entries) == 0 {
									ui.Box().Style(s.Width(s.Fill), s.Padding(24, 12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
										ui.Text(m.CmdKEmpty()).Style(s.FontSize(13), s.TextColor(p.InkFaint))
									})
									return
								}
								lastGroup := ""
								for i, item := range entries {
									entry := item
									idx := i
									if entry.Group != lastGroup {
										lastGroup = entry.Group
										topPad := float32(6)
										if idx == 0 {
											topPad = 2
										}
										ui.Text(entry.Group).Style(
											s.FontSize(11.5), s.FontWeight(500), s.TextColor(p.InkFaint),
											s.Padding(topPad, 8, 2, 8),
										)
									}
									hoveredSig := ui.NewSignal(false)
									isSelected := func() bool {
										cur := activeSig.Get()
										if cur >= len(entries) {
											cur = len(entries) - 1
										}
										if cur < 0 {
											cur = 0
										}
										return idx == cur
									}
									row := ui.ButtonBase().Key("cmdk-row-"+entry.ID).Style(
										s.Width(s.Fill), s.Height(34), s.Padding(0, 10), s.Radius(p.RBtn),
										s.Align(s.Center), s.Cursor(s.CursorPointer),
										s.Background(func() s.Color {
											if isSelected() {
												return p.CardHover
											}
											return s.Transparent
										}),
										s.TextColor(func() s.Color {
											if isSelected() {
												return p.Ink
											}
											return p.Icon
										}),
									).Label(entry.Title)
									row.OnHover(func(in bool) {
										hoveredSig.Set(in)
										if in && a.Overlays.CmdKOpen && !animating.Peek() && pointerGate.CanHoverSelect() && activeSig.Peek() != idx {
											a.Overlays.CmdKActive = idx
											activeSig.Set(idx)
										}
									})
									row.OnPointerMove(func(lx, ly float32) {
										if !a.Overlays.CmdKOpen || animating.Peek() {
											return
										}
										if pointerGate.OnPointerMove(row, lx, ly) && activeSig.Peek() != idx {
											a.Overlays.CmdKActive = idx
											activeSig.Set(idx)
										}
									})
									p.Hover(row).Children(func() {
										ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
											kit.AnimatedIcon("cmdk-ic-"+entry.ID, entry.Icon, 15, s.Color{}, func() bool {
												return !leavingReader() && (isSelected() || hoveredSig.Get())
											}, reduced)
											ui.Text(entry.Title).Style(
												s.FontSize(13.5), s.TextColor(p.Ink),
												s.SingleLine(true), s.Grow(1), s.MinWidth(0),
											)
											if entry.Subtitle != "" {
												ui.Text(entry.Subtitle).Style(
													s.FontSize(12), s.TextColor(p.InkFaint),
													s.SingleLine(true), s.NoShrink(true),
												)
											}
										})
									})
									row.OnClick(func() { execEntry(entry) })
								}
							})
						})
					})
					ui.Show(func() bool {
						return scrollSt.MaxY() > 2 && scrollSt.Y() < scrollSt.MaxY()-2
					}, func() {
						ui.Box().Key("cmdk-fade-bottom").Style(
							s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(0), s.Height(22),
						).PassThrough(true).Draw(func(painter *ui.Painter, r ui.Rect) {
							painter.FillGradient(r, ui.LinearGradient{
								From:  p.Float.Alpha(0),
								To:    p.Float,
								Angle: 180,
							}, 0)
						})
					})
				})
			})
		})
	})
}
