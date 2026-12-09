// overlays_cmdk.go 渲染 Cmd+K 快速命令面板，动效与交互对齐旧版 Plume CommandPalette（Overlay 原地微缩放、退场卸 Modal、AutoFocus 与 ui.For 零重建列表）。
package overlays

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildCmdKOverlay() {
	r := theme.Reader()
	reducedOf := theme.ReducedOf(r)
	reducedFn := func() bool { return a.WatchReduceMotion() || reducedOf() }
	openReader := func() bool {
		a.Signals.Watch(kit.DomainOverlays)
		return a.Overlays.CmdKOpen
	}
	track := &a.host.cmdKTrack
	mounted, animating := theme.BindDialogMotion(track, openReader, reducedFn)
	reopenGen := theme.DialogReopenGen(openReader, mounted)
	ui.Show(mounted.Get, func() {
		ui.DynamicOn(reopenGen.Get, func(_ int) {
			a.buildCmdKOverlayBody(r, track, openReader, animating, reducedFn)
		})
	})
}

func (a *view) buildCmdKOverlayBody(
	r ui.Reader[theme.Palette], track *theme.DialogMotionTrack,
	openReader func() bool, animating ui.Reader[bool], reducedFn func() bool,
) {
	c := ui.Current()
	winSize := c.Size()
	leavingReader := func() bool { return !openReader() }
	staticReduced := !theme.IsBound() && ui.Untrack(reducedFn)
	inkCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkFaintCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })

	querySig := ui.NewSignal(a.Overlays.CmdKQuery)
	activeSig := ui.NewSignal(a.Overlays.CmdKActive)
	scrollSt := kit.EnsureScroll(&a.Overlays.CmdKScroll)

	// 同步外部直接改写 CmdKQuery（如 toggleCmdK 清空或测试注入检索词），避免重挂载重建输入框。
	ui.Watch(func() string {
		a.Signals.Watch(kit.DomainOverlays)
		return a.Overlays.CmdKQuery
	}, func(nextQ, _ string) {
		if querySig.Peek() != nextQ {
			querySig.Set(nextQ)
		}
	})

	closeCmdK := func() {
		if !a.Overlays.CmdKOpen {
			return
		}
		a.Overlays.CmdKOpen = false
		a.Signals.Notify(kit.DomainOverlays)
	}

	snapMemo := ui.NewMemoFunc(func() cmdKViewSnap {
		a.Signals.Watch(kit.DomainOverlays)
		a.Signals.Watch(kit.DomainSidebar)
		a.Signals.Watch(kit.DomainPanel)
		a.Signals.Watch(kit.DomainSettings)
		return a.buildCmdKSnap(locales.In(c.Locale()), querySig.Get())
	}, nil)
	keysMemo := ui.NewMemoFunc(func() []string { return snapMemo.Get().keys }, slices.Equal)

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

	panelWFn := func() s.Length { return s.Px(min(float32(560), max(float32(320), winSize.Get().Width-40))) }
	maxCardHFn := func() s.Length { return s.Px(max(float32(220), winSize.Get().Height-32)) }
	maxListHVal := func() float32 { return min(float32(420), max(float32(180), winSize.Peek().Height*0.55)) }
	maxListHFn := func() s.Length { return s.Px(min(float32(420), max(float32(180), winSize.Get().Height*0.55))) }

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

	var searchInput *ui.TextInputElement
	pointerGate := kit.NewPointerHoverGate()
	ui.Watch(openReader, func(nextOpen, _ bool) {
		if !nextOpen {
			return
		}
		pointerGate.Reset()
		activeSig.Set(a.Overlays.CmdKActive)
		if querySig.Peek() != a.Overlays.CmdKQuery {
			querySig.Set(a.Overlays.CmdKQuery)
		}
		c.Post(func() {
			if a.Overlays.CmdKOpen && searchInput != nil && searchInput.Valid() {
				searchInput.Focus()
			}
		})
	})

	releaseModal := theme.MountModalGuardLayer("cmdk-modal-guard", ui.Untrack(openReader))

	ui.Overlay(func() {
		backdrop := ui.Box().Key("cmdk-backdrop").Style(
			s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
		).IgnoreInput(leavingReader).AccessHidden(leavingReader)
		backdrop.OnPress(func(down bool) {
			if down && a.Overlays.CmdKOpen {
				closeCmdK()
			}
		})
		backdrop.Draw(func(painter *ui.Painter, rect ui.Rect) {
			cur, moving, _ := track.Sample(painter.Now())
			if moving {
				painter.RepaintNext()
			}
			if cur <= kit.DialogOverlayEpsilon {
				return
			}
			scrimAlpha := kit.LerpFloat32(0.40, 0.50, r.Peek().DarkMix)
			painter.Fill(rect, s.RGBA(0, 0, 0, scrimAlpha*cur), 0)
		})
		theme.RepaintOn(backdrop, r)

		host := ui.Box().Key("cmdk-host").Style(
			s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
			s.Align(s.Center), s.Justify(s.Center),
		).PassThrough(true).IgnoreInput(leavingReader).AccessHidden(leavingReader)

		host.Children(func() {
			card := ui.Column().Key("cmdk-card").Style(
				s.Width(panelWFn), s.MaxHeight(maxCardHFn), s.BorderWidth(1), s.Overflow(s.Clip),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(
						s.Radius(cur.RDialog), s.Background(cur.Float),
						s.BorderColor(cur.LineFloat), theme.DialogShadowAttr(cur.DarkMix),
					)
				}),
			).Role(ui.RoleDialog).Label(func() string {
				return locales.In(c.Locale()).MenuCommandPalette()
			}).IgnoreInput(leavingReader).AccessHidden(leavingReader)
			ui.Watch(openReader, func(open, _ bool) {
				if !open {
					releaseModal()
				}
			})

			ui.Effect(func() {
				if animating.Get() || !openReader() {
					card.Effect(theme.DialogScaleFadeEffect(track, theme.DialogEffectMargin))
				} else {
					card.Effect(nil)
				}
			})
			ui.Show(openReader, func() {
				card.OverlayShortcut(0, ui.KeyEscape, closeCmdK)
				card.OverlayShortcut(ui.Cmd, ui.KeyK, closeCmdK)
			})
			card.OnPointerMove(func(px, py float32) {
				if !a.Overlays.CmdKOpen || animating.Peek() {
					return
				}
				pointerGate.ObserveMove(card, px, py)
			})

			card.Children(func() {
				ui.Row().Key("cmdk-search-row").Style(
					s.Width(s.Fill), s.Height(46), s.Padding(0, 14), s.Gap(10), s.Align(s.Center),
					s.BorderWidth(0, 0, 1, 0),
					s.BorderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })),
				).Children(func() {
					ui.Icon(icons.Search).Style(s.Width(15), s.Height(15), s.TextColor(inkFaintCol), s.NoShrink(true))
					searchInput = ui.TextInputBase(querySig)
					searchInput.Placeholder(func() string { return locales.In(c.Locale()).CmdKSearchPlaceholder() })
					searchInput.Key("cmdk-input").
						Label(func() string { return locales.In(c.Locale()).CmdKSearchLabel() }).
						Ref(&a.Overlays.CmdKInputHandle).
						AutoFocus().
						Style(s.FontSize(14), s.TextColor(inkCol), s.PlaceholderColor(inkFaintCol), s.Grow(1), s.MinWidth(0))
					searchInput.OnChange(func() {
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
					moveActive := func(entries []CmdKEntry, delta int) {
						if len(entries) == 0 {
							return
						}
						next := (activeSig.Peek() + delta + len(entries)) % len(entries)
						a.Overlays.CmdKActive = next
						activeSig.Set(next)
						pointerGate.LockKeyboard()
						scrollActiveIntoView(next)
					}
					searchInput.OnTextKey(func(k ui.TextKey) bool {
						if !a.Overlays.CmdKOpen {
							return false
						}
						entries := snapMemo.Peek().entries
						switch k.Key {
						case ui.KeyDown:
							moveActive(entries, 1)
							return true
						case ui.KeyUp:
							moveActive(entries, -1)
							return true
						case ui.KeyEnter:
							if idx := activeSig.Peek(); idx >= 0 && idx < len(entries) {
								execEntry(entries[idx])
							}
							return true
						case ui.KeyEscape:
							closeCmdK()
							return true
						}
						return false
					})
					ui.Text("Esc").Style(
						s.FontSize(11), s.TextColor(inkFaintCol), s.Padding(2, 5), s.BorderWidth(1), s.NoShrink(true),
						theme.StyleOf(r, func(cur theme.Palette) s.Attr {
							return s.Of(s.Radius(cur.RXS), s.BorderColor(cur.LineSoft))
						}),
					)
				})

				ui.Column().Key("cmdk-list-wrap").Style(s.Width(s.Fill), s.Height(maxListHFn)).Children(func() {
					anim.NativeScroll("cmdk-scroll", scrollSt, anim.NativeScrollOptions{
						ReducedFn: reducedFn, TopInset: 4, BottomInset: 4,
					}, func() {
						ui.Column().Style(s.Width(s.Fill), s.Padding(6, 6, 14, 6), s.Gap(2)).Children(func() {
							ui.Show(func() bool { return len(keysMemo.Get()) == 0 }, func() {
								ui.Box().Style(s.Width(s.Fill), s.Padding(24, 12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
									ui.Text(func() string { return locales.In(c.Locale()).CmdKEmpty() }).Style(s.FontSize(13), s.TextColor(inkFaintCol))
								})
							})
							ui.For(keysMemo, func(k string) string { return k }, func(rowKey string) {
								a.buildCmdKRow(rowKey, snapMemo, activeSig, r, inkCol, inkFaintCol, leavingReader, animating, pointerGate, staticReduced, execEntry)
							})
						})
					})
					ui.Show(func() bool { return scrollSt.MaxY() > 2 && scrollSt.Y() < scrollSt.MaxY()-2 }, func() {
						fade := ui.Box().Key("cmdk-fade-bottom").Style(
							s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(0), s.Height(22),
						).PassThrough(true).Draw(func(painter *ui.Painter, rect ui.Rect) {
							curFloat := r.Peek().Float
							painter.FillGradient(rect, ui.LinearGradient{From: curFloat.Alpha(0), To: curFloat, Angle: 180}, 0)
						})
						theme.RepaintOn(fade, r)
					})
				})
			})
		})
	})
}

func (a *view) buildCmdKRow(
	rowKey string, snapMemo ui.Reader[cmdKViewSnap], activeSig *ui.Signal[int],
	r ui.Reader[theme.Palette], inkCol, inkFaintCol func() s.Color,
	leavingReader func() bool, animating ui.Reader[bool], pointerGate *kit.PointerHoverGate,
	staticReduced bool, execEntry func(CmdKEntry),
) {
	initEntry, _, _ := snapMemo.Peek().lookup(rowKey)
	hoveredSig := ui.NewSignal(false)
	isSelected := func() bool {
		snap := snapMemo.Get()
		_, idx, ok := snap.lookup(rowKey)
		if !ok || len(snap.entries) == 0 {
			return false
		}
		return idx == min(max(0, activeSig.Get()), len(snap.entries)-1)
	}

	ui.Column().Key("cmdk-item-"+rowKey).Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
		ui.Show(func() bool {
			snap := snapMemo.Get()
			e, idx, ok := snap.lookup(rowKey)
			return ok && e.Group != "" && (idx == 0 || snap.entries[idx-1].Group != e.Group)
		}, func() {
			ui.Text(func() string { e, _, _ := snapMemo.Get().lookup(rowKey); return e.Group }).Style(
				s.FontSize(11.5), s.FontWeight(500), s.TextColor(inkFaintCol),
				s.Dynamic(func() s.Attr {
					_, idx, _ := snapMemo.Get().lookup(rowKey)
					topPad := float32(6)
					if idx == 0 {
						topPad = 2
					}
					return s.Padding(topPad, 8, 2, 8)
				}),
			)
		})

		row := ui.ButtonBase().Key("cmdk-row-"+rowKey).Style(
			s.Width(s.Fill), s.Height(34), s.Padding(0, 10),
			s.Align(s.Center), s.Cursor(s.CursorPointer),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				bg, fg := s.Transparent, cur.Icon
				if isSelected() {
					bg, fg = cur.CardHover, cur.Ink
				}
				return s.Of(s.Radius(cur.RBtn), s.Background(bg), s.TextColor(fg), theme.HoverAttr(cur.Animating))
			}),
		).Label(func() string { e, _, _ := snapMemo.Get().lookup(rowKey); return e.Title })

		row.OnHover(func(in bool) {
			hoveredSig.Set(in)
			if !in || !a.Overlays.CmdKOpen || animating.Peek() || !pointerGate.CanHoverSelect() {
				return
			}
			if _, idx, ok := snapMemo.Peek().lookup(rowKey); ok && activeSig.Peek() != idx {
				a.Overlays.CmdKActive = idx
				activeSig.Set(idx)
			}
		})
		row.OnPointerMove(func(lx, ly float32) {
			if !a.Overlays.CmdKOpen || animating.Peek() {
				return
			}
			if pointerGate.OnPointerMove(row, lx, ly) {
				if _, idx, ok := snapMemo.Peek().lookup(rowKey); ok && activeSig.Peek() != idx {
					a.Overlays.CmdKActive = idx
					activeSig.Set(idx)
				}
			}
		})
		row.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
				kit.AnimatedIcon("cmdk-ic-"+rowKey, initEntry.Icon, 15, s.Color{}, func() bool {
					return !leavingReader() && (isSelected() || hoveredSig.Get())
				}, staticReduced)
				ui.Text(func() string { e, _, _ := snapMemo.Get().lookup(rowKey); return e.Title }).Style(
					s.FontSize(13.5), s.TextColor(inkCol), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				)
				ui.Show(func() bool { e, _, _ := snapMemo.Get().lookup(rowKey); return e.Subtitle != "" }, func() {
					ui.Text(func() string { e, _, _ := snapMemo.Get().lookup(rowKey); return e.Subtitle }).Style(
						s.FontSize(12), s.TextColor(inkFaintCol), s.SingleLine(true), s.NoShrink(true),
					)
				})
			})
		})
		row.OnClick(func() {
			if e, _, ok := snapMemo.Peek().lookup(rowKey); ok {
				execEntry(e)
			}
		})
	})
}
