// overlays_cmdk.go 渲染 Cmd+K 快速命令面板，动效与交互对齐旧版 Plume CommandPalette（Overlay 原地微缩放、退场卸 Modal、AutoFocus 与 ui.For 零重建列表）。
package overlays

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// cmdKSearchTimeout 是一次消息搜索最多花的时间，到点就停下并说明没搜完。
const cmdKSearchTimeout = 2 * time.Second

type cmdKSearchStatus uint8

const (
	cmdKSearchDone cmdKSearchStatus = iota // 没在搜，或已经搜完
	cmdKSearchRunning
	cmdKSearchUnfinished // 到时间或出错，没搜完；此时没有命中不等于不存在
)

// cmdKMessageSearch 是消息搜索目前的命中与进度。
type cmdKMessageSearch struct {
	hits   []session.SessionMessageHit
	status cmdKSearchStatus
}

func (m cmdKMessageSearch) equal(other cmdKMessageSearch) bool {
	return m.status == other.status && slices.Equal(m.hits, other.hits)
}

// cmdKMessageSearcher 与 session.Store.SearchAllSessions 同签名。
type cmdKMessageSearcher func(
	ctx context.Context, query string, limit int, onHits func([]session.SessionMessageHit),
) (hits []session.SessionMessageHit, complete bool, err error)

func (a *view) messageSearcher() cmdKMessageSearcher {
	if a.host.searchMessages != nil {
		return a.host.searchMessages
	}
	if a.app.RT == nil || a.app.RT.Data == nil || a.app.RT.Data.Store == nil {
		return nil
	}
	return a.app.RT.Data.Store.SearchAllSessions
}

func bindCmdKMessageSearch(
	c *ui.Context, win *state.WindowScope, search cmdKMessageSearcher,
) (*ui.Signal[cmdKMessageSearch], func(string), func()) {
	resultSig := ui.NewSignalFunc(cmdKMessageSearch{}, cmdKMessageSearch.equal)
	var (
		gen    uint64
		timer  *time.Timer
		cancel context.CancelFunc
	)
	stop := func() {
		gen++
		if timer != nil {
			timer.Stop()
			timer = nil
		}
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	schedule := func(raw string) {
		stop()
		q := strings.TrimSpace(raw)
		if search == nil || len([]rune(q)) < 2 {
			resultSig.Set(cmdKMessageSearch{})
			return
		}
		curGen := gen
		publish := func(next cmdKMessageSearch) {
			c.Post(func() {
				if curGen == gen && win.CmdK.IsOpen() {
					resultSig.Set(next)
				}
			})
		}
		resultSig.Set(cmdKMessageSearch{hits: resultSig.Peek().hits, status: cmdKSearchRunning})
		timer = time.AfterFunc(100*time.Millisecond, func() {
			c.Post(func() {
				if curGen != gen || !win.CmdK.IsOpen() {
					return
				}
				sctx, scancel := context.WithTimeout(context.Background(), cmdKSearchTimeout)
				cancel = scancel
				go func() {
					defer scancel()
					// 先搜到的先显示，不等全部搜完。
					hits, complete, err := search(sctx, q, 8, func(found []session.SessionMessageHit) {
						publish(cmdKMessageSearch{hits: found, status: cmdKSearchRunning})
					})
					if err != nil && !errors.Is(err, context.Canceled) {
						log.Printf("plume: search messages failed: %v", err)
					}
					status := cmdKSearchDone
					if !complete {
						status = cmdKSearchUnfinished
					}
					publish(cmdKMessageSearch{hits: hits, status: status})
				}()
			})
		})
	}
	ui.OnCleanup(stop)
	return resultSig, schedule, stop
}

func (a *view) buildCmdKOverlay(win *state.WindowScope) {
	if win == nil {
		win = a.app.MainWindow()
	}
	r := theme.Reader()
	reducedOf := theme.ReducedOf(r)
	reducedFn := func() bool { return a.app.WatchReduceMotion() || reducedOf() }
	openReader := win.CmdK.WatchOpen
	var localTrack theme.DialogMotionTrack
	track := &localTrack
	if !win.Popout {
		track = &a.host.cmdKTrack
	}
	dialog := overlay.BindDialogHost(track, openReader, reducedFn)
	ui.Show(dialog.Mounted.Get, func() {
		a.buildCmdKOverlayBody(win, r, dialog)
	})
}

func (a *view) buildCmdKOverlayBody(
	win *state.WindowScope, r ui.Reader[theme.Palette], dialog *overlay.DialogHost,
) {
	c := ui.Current()
	openReader := dialog.Open
	animating := dialog.Animating
	winSize := c.Size()
	leavingReader := func() bool { return !openReader() }
	inkFaintCol := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })

	querySig := win.CmdK.QuerySignal()
	activeSig := win.CmdK.ActiveSignal()
	scrollSt := kit.EnsureScroll(&win.CmdK.Scroll)
	msgSearchSig, scheduleMsgSearch, stopMsgSearch := bindCmdKMessageSearch(c, win, a.messageSearcher())

	closeCmdK := func() {
		if !win.CmdK.IsOpen() {
			return
		}
		stopMsgSearch()
		msgSearchSig.Set(cmdKMessageSearch{})
		win.CmdK.Close()
	}

	snapMemo := ui.NewMemoFunc(func() cmdKViewSnap {
		sb := a.app.SidebarSignals()
		_, _, _ = sb.WatchSessions(), sb.WatchProjects(), sb.WatchGroups()
		_ = a.app.WatchStageNav()
		_ = a.app.PanelSignals().WatchFrame()
		_ = a.app.Appearance.SkinRev()
		ps := a.app.PluginsSignals()
		_, _, _ = ps.WatchCatalog(), ps.WatchRules(), ps.WatchExtHub()
		return a.buildCmdKSnap(locales.In(c.Locale()), querySig.Get(), msgSearchSig.Get())
	}, nil)
	keysMemo := ui.NewMemoFunc(func() []string { return snapMemo.Get().keys }, slices.Equal)

	execEntry := func(e CmdKEntry) {
		if !win.CmdK.IsOpen() {
			return
		}
		win.CmdK.Close()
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
	pointerGate := overlay.NewPointerHoverGate()
	firstOpenWatch := true
	ui.Watch(openReader, func(nextOpen, _ bool) {
		if firstOpenWatch {
			firstOpenWatch = false
			if nextOpen {
				c.Post(func() {
					if win.CmdK.IsOpen() {
						if a.host.OnCmdKOpened != nil {
							a.host.OnCmdKOpened()
						}
						if searchInput != nil && searchInput.Valid() {
							searchInput.Focus()
						}
					}
				})
			}
			return
		}
		if !nextOpen {
			stopMsgSearch()
			msgSearchSig.Set(cmdKMessageSearch{})
			return
		}
		pointerGate.Reset()
		c.Post(func() {
			if win.CmdK.IsOpen() {
				if a.host.OnCmdKOpened != nil {
					a.host.OnCmdKOpened()
				}
				if searchInput != nil && searchInput.Valid() {
					searchInput.Focus()
				}
			}
		})
	})

	dialog.Build(overlay.DialogHostSpec{
		BackdropKey: "cmdk-backdrop", HostKey: "cmdk-host",
		OnBackdropPress: func(down bool) {
			if down && win.CmdK.IsOpen() {
				closeCmdK()
			}
		},
	}, func() {
		card := ui.Column().Key("cmdk-card").Style(
			s.Width(panelWFn), s.MaxHeight(maxCardHFn), s.BorderWidth(1), s.Overflow(s.Clip),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(
					s.Radius(cur.RDialog), s.Background(cur.Float),
					s.BorderColor(cur.LineFloat), theme.DialogShadowAttr(cur.DarkMix),
				)
			}),
		).Role(ui.RoleDialog).Label(locales.MenuCommandPalette)

		dialog.BindCard(card)
		ui.Show(openReader, func() {
			card.OverlayShortcut(0, ui.KeyEscape, closeCmdK)
			card.OverlayShortcut(ui.Cmd, ui.KeyK, closeCmdK)
		})
		card.OnPointerMove(func(px, py float32) {
			if !win.CmdK.IsOpen() || animating.Peek() {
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
				searchInput.Placeholder(locales.CmdKSearchPlaceholder)
				searchInput.Key("cmdk-input").
					Label(locales.CmdKSearchLabel).
					Ref(&win.CmdK.InputHandle).
					AutoFocus().
					Style(s.FontSize(14), s.TextColor(s.Palette.Text), s.PlaceholderColor(inkFaintCol), s.Grow(1), s.MinWidth(0))
				searchInput.OnChange(func() {
					q := querySig.Peek()
					win.CmdK.SetQuery(q)
					if q != win.CmdK.PrevQuery {
						win.CmdK.PrevQuery = q
						win.CmdK.SetActive(0)
						pointerGate.LockKeyboard()
						scrollSt.ScrollTo(0, 0)
						scheduleMsgSearch(q)
					}
				})
				moveActive := func(entries []CmdKEntry, delta int) {
					if len(entries) == 0 {
						return
					}
					next := (activeSig.Peek() + delta + len(entries)) % len(entries)
					win.CmdK.SetActive(next)
					pointerGate.LockKeyboard()
					scrollActiveIntoView(next)
				}
				searchInput.OnTextKey(func(k ui.TextKey) bool {
					if !win.CmdK.IsOpen() {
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
				layout.NativeScroll("cmdk-scroll", scrollSt, layout.NativeScrollOptions{
					TopInset: 4, BottomInset: func() float32 { return 4 },
				}, func() {
					ui.Column().Style(s.Width(s.Fill), s.Padding(6, 6, 14, 6), s.Gap(2)).Children(func() {
						ui.Show(func() bool { return len(keysMemo.Get()) == 0 }, func() {
							ui.Box().Style(s.Width(s.Fill), s.Padding(24, 12), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
								ui.Text(func() string {
									switch msgSearchSig.Get().status {
									case cmdKSearchRunning:
										return locales.CmdKSearching()
									case cmdKSearchUnfinished:
										return locales.CmdKSearchUnfinished()
									default:
										return locales.CmdKEmpty()
									}
								}).Style(s.FontSize(13), s.TextColor(inkFaintCol))
							})
						})
						ui.For(keysMemo, func(k string) string { return k }, func(rowKey string) {
							a.buildCmdKRow(win, rowKey, snapMemo, activeSig, r, inkFaintCol, leavingReader, animating, pointerGate, execEntry)
						})
						// 列表里还有命令、设置等条目时，也要说明消息没搜完，免得以为没有。
						ui.Show(func() bool {
							res := msgSearchSig.Get()
							return res.status == cmdKSearchUnfinished && len(res.hits) == 0 && len(keysMemo.Get()) > 0
						}, func() {
							ui.Text(locales.CmdKSearchUnfinished).Style(
								s.FontSize(theme.FontCaption), s.TextColor(inkFaintCol), s.Padding(theme.Space8, theme.Space10),
							)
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
}

func (a *view) buildCmdKRow(
	win *state.WindowScope,
	rowKey string, snapMemo ui.Reader[cmdKViewSnap], activeSig *ui.Signal[int],
	r ui.Reader[theme.Palette], inkFaintCol func() s.Color,
	leavingReader func() bool, animating ui.Reader[bool], pointerGate *overlay.PointerHoverGate,
	execEntry func(CmdKEntry),
) {
	initEntry, _, _ := snapMemo.Peek().lookup(rowKey)
	hoveredSig := ui.NewSignal(false)
	curEntry := func() CmdKEntry {
		e, _, _ := snapMemo.Get().lookup(rowKey)
		return e
	}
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
			ui.Text(func() string { return curEntry().Group }).Style(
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

		var row ui.Element
		row = action.RowSurface(primitive.ClickableBoxSpec{
			Key:      "cmdk-row-" + rowKey,
			Label:    func() string { return curEntry().Title },
			Tone:     primitive.ToneBare,
			Radius:   primitive.RadiusBtn,
			Height:   34,
			Padding:  s.Padding(0, 10),
			Selected: isSelected,
			ExtraStyle: []s.Attr{
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					bg, fg := s.Transparent, cur.Icon
					if isSelected() {
						bg, fg = cur.CardHover, cur.Ink
					}
					return s.Of(s.Background(bg), s.TextColor(fg), theme.HoverAttr(cur.Animating))
				}),
			},
			OnHover: func(in bool) {
				hoveredSig.Set(in)
				if !in || !win.CmdK.IsOpen() || animating.Peek() || !pointerGate.CanHoverSelect() {
					return
				}
				if _, idx, ok := snapMemo.Peek().lookup(rowKey); ok && activeSig.Peek() != idx {
					win.CmdK.SetActive(idx)
				}
			},
			OnClick: func() {
				if e, _, ok := snapMemo.Peek().lookup(rowKey); ok {
					execEntry(e)
				}
			},
			Children: func(_ primitive.InteractiveState) {
				ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
					action.AnimatedIcon("cmdk-ic-"+rowKey, initEntry.Icon, 15, s.Color{}, func() bool {
						return isSelected() || hoveredSig.Get()
					})
					ui.Text(func() string { return curEntry().Title }).Style(
						s.FontSize(13.5), s.TextColor(s.Palette.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
					)
					ui.Show(func() bool { return curEntry().Subtitle != "" }, func() {
						ui.Text(func() string { return curEntry().Subtitle }).Style(
							s.FontSize(12), s.TextColor(inkFaintCol), s.SingleLine(true), s.NoShrink(true), s.MaxWidth(s.Px(260)),
						)
					})
				})
			},
		})
		row.OnPointerMove(func(lx, ly float32) {
			if !win.CmdK.IsOpen() || animating.Peek() {
				return
			}
			if pointerGate.OnPointerMove(row, lx, ly) {
				if _, idx, ok := snapMemo.Peek().lookup(rowKey); ok && activeSig.Peek() != idx {
					win.CmdK.SetActive(idx)
				}
			}
		})
	})
}
