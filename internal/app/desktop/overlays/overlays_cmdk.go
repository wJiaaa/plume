// overlays_cmdk.go 渲染 Cmd+K 快速命令面板，动效与交互对齐旧版 Plume CommandPalette（Overlay 原地微缩放、遮罩防穿透与焦点归还）。
package overlays

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type cmdKOverlayState struct {
	wasOpen    bool
	focusStage uint8
	ptrInit    bool
	lastPtr    ui.Point
}

func (a *view) buildCmdKOverlay(c *ui.Context, p theme.Palette) {
	reduced := a.ReduceMotion(c)
	track, progress, moving := kit.DialogOverlayMotion(c, "cmdk-overlay-open", a.Overlays.CmdKOpen, reduced)
	st := ui.Local(c.Root(), "cmdk-overlay-state", func() cmdKOverlayState { return cmdKOverlayState{} })
	if a.Overlays.CmdKOpen && !st.wasOpen {
		st.wasOpen = true
		st.focusStage = 1
		if reduced {
			c.Invalidate()
		} else {
			// 仅多触发一帧视图重建让 focusStage 从 1 推进到 2 并落焦，其余入场帧走纯重绘。
			c.AnimationFrame()
		}
	} else if a.Overlays.CmdKOpen && st.focusStage == 1 {
		st.focusStage = 2
	} else if !a.Overlays.CmdKOpen {
		st.wasOpen = false
		st.focusStage = 0
		st.ptrInit = false
	}
	if !a.Overlays.CmdKOpen && !moving && progress <= kit.DialogOverlayEpsilon {
		return
	}
	a.buildCmdKOverlayBody(c, p, st, track, progress, moving)
}

func (a *view) buildCmdKOverlayBody(c *ui.Context, p theme.Palette, st *cmdKOverlayState, track *theme.DialogMotionTrack, progress float32, moving bool) {
	leaving := !a.Overlays.CmdKOpen
	m := locales.In(c.Locale())
	winW, winH := c.Size()
	panelW := min(float32(560), max(float32(320), winW-40))
	maxListH := min(float32(420), max(float32(180), winH*0.55))

	if a.Overlays.CmdKQuery != a.Overlays.CmdKPrevQuery {
		a.Overlays.CmdKPrevQuery = a.Overlays.CmdKQuery
		a.Overlays.CmdKActive = 0
	}
	entries := a.cmdKEntries(m, a.Overlays.CmdKQuery)
	if len(entries) == 0 {
		a.Overlays.CmdKActive = 0
	} else if a.Overlays.CmdKActive >= len(entries) {
		a.Overlays.CmdKActive = len(entries) - 1
	} else if a.Overlays.CmdKActive < 0 {
		a.Overlays.CmdKActive = 0
	}

	// 对齐旧版 Overlay 暗幕浓度（浅色 40% / 深色 50%）。
	scrimAlpha := kit.LerpFloat32(0.40, 0.50, p.DarkMix)

	ui.Overlay(c, func() {
		backdrop := ui.Box(c.Key("cmdk-backdrop")).Absolute().Left(0).Top(0).Right(0).Bottom(0)
		backdropPressed := false
		if leaving {
			backdrop.IgnoreInput(true).AccessHidden(true)
		} else {
			backdropPressed = backdrop.Pressed()
		}
		backdrop.Draw(func(painter *ui.Painter, r ui.Rect) {
			cur, anim, _ := track.Sample(painter.Now())
			if anim {
				painter.AnimationFrame()
			}
			if cur <= kit.DialogOverlayEpsilon {
				return
			}
			painter.Fill(r, ui.RGBA(0, 0, 0, scrimAlpha*cur), 0)
		})

		host := ui.Box(c.Key("cmdk-host")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Center().PassThrough()
		if leaving {
			host.IgnoreInput(true).AccessHidden(true)
		}
		var card ui.Element
		host.Children(func() {
			card = ui.Column(c.Key("cmdk-card")).Width(panelW).MaxHeight(max(float32(220), winH-32)).
				Radius(p.RDialog).Background(p.Float).Border(1, p.LineFloat).Clip().
				Role(ui.RoleDialog).Label(m.MenuCommandPalette())
			if leaving {
				card.IgnoreInput(true).AccessHidden(true)
			} else {
				card.Modal()
			}
			fx := kit.DialogOverlayEffect(track, progress, moving)
			p.CacheLayerIf(card, fx != nil)
			kit.ApplyDialogShadow(card, p)
			card.Effect(fx)

			execEntry := func(e CmdKEntry) {
				if leaving {
					return
				}
				a.Overlays.CmdKOpen = false
				e.Run(c)
			}

			pointerMoved := false
			if !leaving && !moving && progress >= 0.99 {
				if px, py, over := card.PointerPosition(); over {
					if !st.ptrInit {
						st.lastPtr = ui.Point{X: px, Y: py}
						st.ptrInit = true
					} else if dx, dy := px-st.lastPtr.X, py-st.lastPtr.Y; dx > 0.5 || dx < -0.5 || dy > 0.5 || dy < -0.5 {
						st.lastPtr = ui.Point{X: px, Y: py}
						pointerMoved = true
					}
				}
			}
			scrollActiveIntoView := func() {
				const estRowH float32 = 38
				top := float32(a.Overlays.CmdKActive) * estRowH
				bot := top + estRowH
				if top < a.Overlays.CmdKScroll.Y {
					a.Overlays.CmdKScroll.Y = top
				} else if bot > a.Overlays.CmdKScroll.Y+maxListH-16 {
					a.Overlays.CmdKScroll.Y = max(float32(0), bot-(maxListH-16))
				}
			}

			card.Children(func() {
				ui.Row(c.Key("cmdk-search-row")).FillWidth().Height(46).Padding(0, 14).Gap(10).AlignItems(ui.Center).
					BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
					ui.Icon(c, icons.Search).Size(15, 15).TextColor(p.InkFaint).Shrink(0)
					in := ui.TextInputBase(c.Key("cmdk-input"), &a.Overlays.CmdKQuery).
						Label(m.CmdKSearchLabel()).Placeholder(m.CmdKSearchPlaceholder()).
						PlaceholderColor(p.InkFaint).FontSize(14).TextColor(p.Ink).
						Grow(1).MinWidth(0).Bind(&a.Overlays.CmdKInputHandle).
						ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
					// 延后一帧聚焦搜索框，让 coreOverlay 先记录打开前焦点（对齐旧版 CommandPalette.tsx），关闭后焦点准确归还。
					if st.focusStage == 2 && !leaving {
						in.Focus()
						st.focusStage = 0
					}
					in.OnTextKey(func(k ui.TextKey) bool {
						if leaving {
							return false
						}
						switch k.Key {
						case ui.KeyDown:
							if len(entries) > 0 {
								a.Overlays.CmdKActive = (a.Overlays.CmdKActive + 1) % len(entries)
								scrollActiveIntoView()
							}
							return true
						case ui.KeyUp:
							if len(entries) > 0 {
								a.Overlays.CmdKActive = (a.Overlays.CmdKActive - 1 + len(entries)) % len(entries)
								scrollActiveIntoView()
							}
							return true
						case ui.KeyEnter:
							if len(entries) > 0 && a.Overlays.CmdKActive >= 0 && a.Overlays.CmdKActive < len(entries) {
								execEntry(entries[a.Overlays.CmdKActive])
							}
							return true
						case ui.KeyEscape:
							a.Overlays.CmdKOpen = false
							return true
						}
						return false
					})
					ui.Text(c, "Esc").FontSize(11).TextColor(p.InkFaint).Padding(2, 5).Radius(p.RXS).Border(1, p.LineSoft)
				})

				ui.Box(c.Key("cmdk-list-wrap")).FillWidth().Height(maxListH).Children(func() {
					anim.NativeScroll(c, p, "cmdk-scroll", &a.Overlays.CmdKScroll, anim.NativeScrollOptions{
						Height:      maxListH,
						Reduced:     a.ReduceMotion(c),
						TopInset:    4,
						BottomInset: 4,
					}, func() {
						ui.Column(c).FillWidth().Padding(6, 6, 14, 6).Gap(2).Children(func() {
							if len(entries) == 0 {
								ui.Box(c).FillWidth().Padding(24, 12).Center().Children(func() {
									ui.Text(c, m.CmdKEmpty()).FontSize(13).TextColor(p.InkFaint)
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
									ui.Text(c, entry.Group).FontSize(11.5).FontWeight(500).TextColor(p.InkFaint).Padding(topPad, 8, 2, 8)
								}
								selected := idx == a.Overlays.CmdKActive
								row := ui.ButtonBase(c.Key("cmdk-row-"+entry.ID)).FillWidth().Height(34).Padding(0, 10).
									Radius(p.RBtn).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(entry.Title)
								if !leaving && pointerMoved && row.Hovered() {
									if a.Overlays.CmdKActive != idx {
										a.Overlays.CmdKActive = idx
										c.Invalidate()
									}
									selected = true
								}
								bg, icCol := ui.Transparent, p.Icon
								if selected {
									bg, icCol = p.CardHover, p.Ink
								}
								p.Hover(row.Background(bg)).Children(func() {
									ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
										kit.AnimatedIcon(c, "cmdk-ic-"+entry.ID, entry.Icon, 15, icCol, !leaving && (selected || row.Hovered()), a.ReduceMotion(c))
										ui.Text(c, entry.Title).FontSize(13.5).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
										if entry.Subtitle != "" {
											ui.Text(c, entry.Subtitle).FontSize(12).TextColor(p.InkFaint).SingleLine().Shrink(0)
										}
									})
								})
								row.OnClick(func() { execEntry(entry) })
							}
						})
					})
					if a.Overlays.CmdKScroll.MaxY > 2 && a.Overlays.CmdKScroll.Y < a.Overlays.CmdKScroll.MaxY-2 {
						ui.Box(c.Key("cmdk-fade-bottom")).Absolute().Left(0).Right(0).Bottom(0).Height(22).PassThrough().
							Draw(func(painter *ui.Painter, r ui.Rect) {
								painter.FillGradient(r, ui.LinearGradient{
									From:  p.Float.Alpha(0),
									To:    p.Float,
									Angle: 180,
								}, 0)
							})
					}
				})
			})
		})

		// backdrop 覆盖整屏拦截卡片外点击；不用 card.PressedOutside()，避免点击上层 Toast 时误关命令面板。
		if !leaving && (backdropPressed || card.OverlayShortcut(0, ui.KeyEscape) || card.OverlayShortcut(ui.Cmd, ui.KeyK)) {
			a.Overlays.CmdKOpen = false
			c.Invalidate()
		}
	})
}
