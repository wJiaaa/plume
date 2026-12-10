// sidebar_rows.go 渲染侧栏会话树节点、活动状态点、1.0 拖拽排序绑定（SessEls 活体元素）与单条会话行。
package rail

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func sessionDropLine(key string, r ui.Reader[theme.Palette]) {
	ui.Box().Key(key).Style(s.Width(s.Fill), s.Height(2), s.Radius(1), s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Accent })))
}

// buildSessionTreeNodes 按已缓存的父子嵌套树渲染一组会话，项目分组内支持顶层会话拖拽排序。
func (a *view) buildSessionTreeNodes(keyPrefix, projectID string, nodes []state.SessionTreeNode, rootIDs []string, draggable bool, now time.Time) {
	r := theme.Reader()
	canDrag := draggable && projectID != "" && len(nodes) > 1
	reducedFn := func() bool { return a.ReduceMotion() || r.Get().Reduced }
	ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
		for idx, node := range nodes {
			n, i := node, idx
			if canDrag {
				ui.Show(func() bool {
					_ = a.Signals.Watch(kit.DomainSidebar)
					d := a.SessionList.SessDrag
					return d.Started && d.ProjectID == projectID && d.To == i && d.From > i
				}, func() { sessionDropLine(keyPrefix+"drop-before-"+n.Summary.ID, r) })
			}
			nodeWrap := ui.Column().Key(keyPrefix + "node-" + n.Summary.ID).Style(s.Width(s.Fill))
			nodeWrap.Children(func() {
				a.sessionRow(keyPrefix, n.Summary, now, sessionRowOpts{children: n.Children, projectID: projectID, dragIndex: i, canDrag: canDrag, rootIDs: rootIDs, dragHost: nodeWrap})
				if len(n.Children) > 0 {
					anim.PlumeCollapseDynamic(keyPrefix+"children-"+n.Summary.ID, func() bool {
						_ = a.Signals.Watch(kit.DomainSidebar)
						return !sidebarsess.IsParentSessionCollapsed(a.App, n.Summary.ID)
					}, reducedFn, func() {
						ui.Column().Style(s.Width(s.Fill), s.Padding(2, 0, 0, 0), s.Gap(2)).Children(func() {
							for _, child := range n.Children {
								a.sessionRow(keyPrefix+"child-", child, now, sessionRowOpts{nested: true})
							}
						})
					})
				}
			})

			if canDrag {
				ui.Show(func() bool {
					_ = a.Signals.Watch(kit.DomainSidebar)
					d := a.SessionList.SessDrag
					return d.Started && d.ProjectID == projectID && d.To == i && d.From < i
				}, func() { sessionDropLine(keyPrefix+"drop-after-"+n.Summary.ID, r) })
			}
		}
	})
}

type sessionRowOpts struct {
	nested    bool
	children  []session.Summary
	projectID string
	dragIndex int
	canDrag   bool
	rootIDs   []string
	dragHost  ui.Element
}

func bindSessionRowKbFocus(el ui.Element, kbModeSig *ui.Signal[bool]) {
	el.OnFocus(func(focused bool) {
		if focused && el.FocusVisible() {
			kbModeSig.Set(true)
		}
	})
	el.OnPress(func(down bool) {
		if down {
			kbModeSig.Set(false)
		}
	})
}

// sessionRow 对齐旧 Plume SessionRow.tsx + HoverRow.tsx：
// 外层行承载悬停与底色；标题 14px 常规字重满色，悬停时右侧浮出置顶、归档、更多三颗图标按钮，支持右键菜单与项目内拖拽排序。
func (a *view) sessionRow(keyPrefix string, summary session.Summary, now time.Time, opts sessionRowOpts) {
	c := ui.Current()
	r := theme.Reader()
	title := summary.Title
	if title == "" {
		title = ui.Untrack(locales.TrayNewSessionFallback)
	}
	rowKey, sessionID := keyPrefix+summary.ID, summary.ID
	hasChildren := len(opts.children) > 0
	reducedFn := func() bool { return a.ReduceMotion() || r.Get().Reduced }

	const controlsReserve float32 = 22*3 + 2*2 + 6 + 8

	hoveredSig := ui.NewSignal(false)
	pressedSig := ui.NewSignal(false)
	kbModeSig := ui.NewSignal(false)

	menuOpenRaw := func() bool {
		mn := a.SessionList.Menu
		return mn != nil && mn.SessionID == sessionID && !mn.BelowAnchor && (mn.AnchorKey == "" || mn.AnchorKey == rowKey)
	}
	menuOpen := func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return menuOpenRaw()
	}
	collapsed := func() bool {
		_ = a.Signals.Watch(kit.DomainSidebar)
		return hasChildren && sidebarsess.IsParentSessionCollapsed(a.App, sessionID)
	}
	selected := func() bool {
		_ = a.Signals.Watch(kit.DomainSidebar)
		return a.isSessionHighlighted(sessionID)
	}

	openContextMenuAt := func(pt ui.Point) {
		a.DismissSidebarHoverCard()
		sidebarsess.OpenSessionMenuAtPointForRow(a.App, sessionID, rowKey, pt)
	}
	openContextMenuFromEl := func(src ui.Element) {
		b := src.Bounds()
		openContextMenuAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H})
	}

	var shell ui.Element
	kbFocused := ui.NewMemo(func() bool { return kbModeSig.Get() && shell != (ui.Element{}) && shell.FocusWithin() })
	revealMemo := ui.NewMemo(func() bool { return hoveredSig.Get() || kbFocused.Get() || menuOpen() })
	showFoldMemo := ui.NewMemo(func() bool { return hasChildren && (hoveredSig.Get() || kbFocused.Get()) })
	refreshTick := ui.NewSignal[uint64](0)

	decMemo := ui.NewMemoFunc(func() stateplugins.SidebarRowDecoration {
		_ = refreshTick.Get()
		_ = a.Signals.Watch(kit.DomainSidebar)
		_ = a.Signals.Watch(kit.DomainPlugins)
		_ = a.Signals.Watch(kit.DomainOverlays)
		curP := r.Get()
		return a.resolveSidebarRowDecoration(
			summary, opts, selected(), hoveredSig.Get(), pressedSig.Get(), revealMemo.Get(), a.ReduceMotion() || curP.Reduced, now, locales.In(c.Locale()),
		)
	}, nil)

	var cancelRefresh func()
	stopRefresh := func() {
		if cancelRefresh != nil {
			cancelRefresh()
			cancelRefresh = nil
		}
	}
	var armRefresh func(d time.Duration)
	armRefresh = func(d time.Duration) {
		stopRefresh()
		if d <= 0 {
			return
		}
		cancelRefresh = c.After(d, func() {
			cancelRefresh = nil
			refreshTick.Set(refreshTick.Peek() + 1)
			if cur := decMemo.Peek(); cur.Active && cur.RefreshAfter > 0 {
				armRefresh(cur.RefreshAfter)
			}
		})
	}
	ui.OnCleanup(stopRefresh)
	refreshDurMemo := ui.NewMemo(func() time.Duration {
		d := decMemo.Get()
		if !d.Active {
			return 0
		}
		return d.RefreshAfter
	})
	armRefresh(ui.Untrack(refreshDurMemo.Get))
	ui.Watch(refreshDurMemo.Get, func(next, _ time.Duration) { armRefresh(next) })

	shellAttrs := []s.Attr{
		s.Width(s.Fill), s.Height(32),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(sidebarRowShellAttr(decMemo.Get(), selected(), revealMemo.Get(), pressedSig.Get(), cur), theme.HoverAttr(cur.Animating))
		}),
	}
	if opts.canDrag {
		shellAttrs = append(shellAttrs, s.Opacity(func() float32 {
			_ = a.Signals.Watch(kit.DomainSidebar)
			if a.SessionList.SessDrag.Started && a.SessionList.SessDrag.SessionID == sessionID {
				return 0.4
			}
			return 1
		}))
	}
	shell = ui.Box().Key(rowKey).Style(shellAttrs...)
	shell.OnHover(func(in bool) {
		hoveredSig.Set(in)
		if in {
			if !menuOpenRaw() && !sidebarsess.IsSidebarDragging(a.App) {
				sidebarsess.TrackSidebarHoverCard(a.App, a.host.Sessions, state.HoverCardSession, sessionID, shell.Bounds())
			}
			return
		}
		sidebarsess.LeaveSidebarHoverCard(a.App, a.host.Sessions, state.HoverCardSession, sessionID)
	})
	shell.OnPointerMove(func(x, y float32) {
		if !menuOpenRaw() && !sidebarsess.IsSidebarDragging(a.App) {
			b := shell.Bounds()
			sidebarsess.MoveSidebarHoverCard(
				a.App, a.host.Sessions, state.HoverCardSession, sessionID, b, ui.Point{X: b.X + x, Y: b.Y + y},
			)
		}
	})
	shell.OnFocusLeave(func() { kbModeSig.Set(false) })

	shell.Children(func() {
		mainBtn := ui.ButtonBase().Key(rowKey+"-btn").Style(
			s.Width(s.Fill), s.Height(32), s.Padding(0, 8, 0, 10), s.Cursor(s.CursorPointer),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				if d := decMemo.Get(); d.Active && d.Radius > 0 {
					return s.Radius(d.Radius)
				}
				return s.Radius(cur.RBtn)
			}),
		).Label(title)
		mainBtn.OnPress(func(down bool) {
			pressedSig.Set(down)
			if down {
				kbModeSig.Set(false)
				a.Overlays.ComposerFocusedLast = false
				sidebarsess.PressSidebarHoverCard(a.App, a.host.Sessions, state.HoverCardSession, sessionID, false, ui.Point{})
			}
		})
		mainBtn.OnFocus(func(focused bool) {
			if focused && mainBtn.FocusVisible() {
				kbModeSig.Set(true)
			}
		})
		openMenuByKey := func() {
			b := shell.Bounds()
			sidebarsess.OpenSessionMenuAtPointForRow(a.App, sessionID, rowKey, ui.Point{X: b.X + 12, Y: b.Y + b.H})
		}
		mainBtn.OnShortcut(0, ui.KeyContextMenu, openMenuByKey)
		mainBtn.OnShortcut(ui.Shift, ui.KeyF10, openMenuByKey)

		consumeDrag := func() bool { return false }
		if opts.canDrag {
			dragEl := opts.dragHost
			if dragEl == (ui.Element{}) {
				dragEl = shell
			}
			consumeDrag = sidebarsess.BindSessionRowDrag(a.App, mainBtn, sidebarsess.SessionRowDragSpec{
				ProjectID: opts.projectID, SessionID: sessionID, Title: title, Index: opts.dragIndex, RootIDs: opts.rootIDs,
				Shell: func() ui.Element { return dragEl },
				OnReorder: func(pid string, rids []string, from, to int) {
					projects.ReorderProjectSession(a.App, a.host.Projects, pid, rids, from, to)
				},
			})
		}
		mainBtn.OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind != ui.PointerPress {
				return
			}
			if ev.Button == 1 {
				openContextMenuAt(ev.Window)
				return
			}
			if ev.Button == 0 {
				sidebarsess.PressSidebarHoverCard(a.App, a.host.Sessions, state.HoverCardSession, sessionID, true, ev.Window)
			}
		})

		mainBtn.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				if opts.nested {
					sidebarsess.DrawThreadBranchConnector(r.Peek().InkFaint)
				}
				ui.Show(func() bool {
					d := decMemo.Get()
					return !d.Active || !d.HideLeadingStatus || hasChildren
				}, func() {
					statusWrap := ui.Box().Key(rowKey + "-status-wrap").Style(s.NoShrink(true))
					if hasChildren {
						alpha := anim.AnimateToOrJump(func() float32 {
							if showFoldMemo.Get() {
								return 0
							}
							return 1
						}, anim.HoverFadeAnimation(), reducedFn)
						statusWrap.Style(ui.LiveOpacity(alpha))
					}
					statusWrap.Children(func() {
						ui.DynamicOn(func() statusMarkKey {
							_ = a.Signals.Watch(kit.DomainSidebar)
							_ = a.Signals.Watch(kit.DomainSettings)
							return a.computeStatusMarkKey(summary, c.Locale())
						}, func(_ statusMarkKey) {
							a.sessionStatusMark(summary, r)
						})
					})
				})

				anim.PlumeScrollTextWithClear(
					rowKey+"-title", title, 14, theme.WeightRegular,
					func() s.Color { return sidebarRowTitleColor(decMemo.Get(), r.Get()) },
					func() bool { return hoveredSig.Get() && !menuOpen() },
					revealMemo, controlsReserve-6, false,
				)
				ui.Show(func() bool { return !revealMemo.Get() }, func() {
					type trailKey struct {
						sbVer, compVer, plugVer uint64
						sel, col                bool
						decTick                 uint64
						locale                  string
					}
					ui.DynamicOn(func() trailKey {
						return trailKey{
							sbVer: a.Signals.Watch(kit.DomainSidebar), compVer: a.Signals.Watch(kit.DomainComposer),
							plugVer: a.Signals.Watch(kit.DomainPlugins), sel: selected(), col: collapsed(),
							decTick: refreshTick.Get(), locale: c.Locale(),
						}
					}, func(tk trailKey) {
						a.buildSidebarRowTrailing(rowKey, summary, opts, tk.sel, tk.col, decMemo.Peek(), a.ReduceMotion() || r.Peek().Reduced, now, r, locales.In(tk.locale))
					})
				})
			})
		})

		mainBtn.OnClick(func() {
			if consumeDrag() {
				return
			}
			a.SessionList.Shortcuts.ExitAllEditModes()
			sidebarsess.PressSidebarHoverCard(a.App, a.host.Sessions, state.HoverCardSession, sessionID, false, ui.Point{})
			mods := c.Modifiers()
			if (a.RT == nil || a.RT.Plugins == nil) || !a.RT.Plugins.InterceptSidebarClick(sessionID, mods) {
				if a.host.OpenSession != nil {
					a.host.OpenSession(sessionID)
				}
			}
			a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
		})

		ui.Show(showFoldMemo, func() {
			ui.DynamicOn(collapsed, func(isCollapsed bool) {
				foldBtn := sidebarsess.BuildThreadFoldButton(a.App, rowKey+"-fold", sessionID, title, isCollapsed, a.ReduceMotion() || r.Peek().Reduced, openContextMenuFromEl)
				bindSessionRowKbFocus(foldBtn, kbModeSig)
			})
		})

		ui.Show(revealMemo, func() {
			theme.ApplyMotion(
				ui.Row().Key(rowKey+"-actions").Style(
					s.Position(s.Absolute), s.Right(6), s.Top(5), s.Height(22), s.Gap(2), s.Align(s.Center),
				),
				anim.HoverRevealTransition(),
			).Children(func() {
				pinIcon := icons.Pin
				pinTip := locales.SidebarPinSession
				pinLabel := func() string { return locales.SidebarPinSessionLabel(title) }
				if summary.Pinned {
					pinIcon = icons.PinOff
					pinTip = locales.SessionMenuUnpin
					pinLabel = func() string { return locales.SidebarUnpinSessionLabel(title) }
				}
				pinBtn := kit.SidebarSmallIconButton(rowKey+"-pin", pinLabel, pinTip, pinIcon, false, func() {
					sidebarsess.SetSessionPinned(a.App, a.host.Sessions, sessionID, !summary.Pinned)
				}, openContextMenuFromEl)
				archiveBtn := kit.SidebarSmallIconButton(
					rowKey+"-archive",
					func() string { return locales.SidebarArchiveSessionLabel(title) },
					locales.SidebarArchiveSession,
					icons.Archive,
					false,
					func() {
						sidebarsess.SetSessionArchived(a.App, a.host.Sessions, sessionID, true)
					},
					openContextMenuFromEl,
				)
				var moreBtn ui.Element
				moreBtn = kit.SidebarSmallIconButton(
					rowKey+"-more",
					func() string { return locales.SidebarSessionActionsLabel(title) },
					locales.SidebarSessionActions,
					icons.MoreHorizontal,
					menuOpenRaw(),
					func() {
						mn := a.SessionList.Menu
						if mn != nil && mn.SessionID == sessionID && mn.AnchorKey == rowKey && !mn.BelowAnchor && !mn.FromPoint {
							a.CloseSessionMenu()
							a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
							return
						}
						a.SessionMenuAnchorHandle = moreBtn
						sidebarsess.OpenSessionMenuAtAnchor(a.App, sessionID, rowKey)
					},
					openContextMenuFromEl,
				)
				bindSessionRowKbFocus(pinBtn, kbModeSig)
				bindSessionRowKbFocus(archiveBtn, kbModeSig)
				bindSessionRowKbFocus(moreBtn, kbModeSig)
				ui.Effect(func() {
					if menuOpen() && a.SessionList.Menu != nil && !a.SessionList.Menu.FromPoint && a.SessionMenuAnchorHandle != moreBtn {
						a.SessionMenuAnchorHandle = moreBtn
						c.Post(func() { a.Signals.Notify(kit.DomainOverlays) })
					}
				})
				ui.OnCleanup(func() {
					if a.SessionMenuAnchorHandle == moreBtn {
						a.SessionMenuAnchorHandle = ui.Element{}
					}
				})
			})
		})
	})
}
