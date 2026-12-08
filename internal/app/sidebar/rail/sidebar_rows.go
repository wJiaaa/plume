// sidebar_rows.go 渲染侧栏会话树节点、活动状态点、1.0 拖拽排序绑定与单条会话行。
package rail

import (
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/sidebar/projects"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func sessionDropLine(key string, accent s.Color) {
	ui.Box().Key(key).Style(s.Width(s.Fill), s.Height(2), s.Radius(1), s.Background(accent))
}

// buildSessionTreeNodes 按已缓存的父子嵌套树渲染一组会话，项目分组内支持顶层会话拖拽排序。
func (a *view) buildSessionTreeNodes(keyPrefix, projectID string, nodes []state.SessionTreeNode, rootIDs []string, draggable bool, now time.Time, p theme.Palette) {
	canDrag, reduced := draggable && projectID != "" && len(nodes) > 1, a.ReduceMotion() || p.Reduced
	ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
		for idx, node := range nodes {
			n, i := node, idx
			if canDrag {
				ui.Show(func() bool {
					_ = a.Signals.Watch(kit.DomainSidebar)
					d := a.SessionList.SessDrag
					return d.Started && d.ProjectID == projectID && d.To == i && d.From > i
				}, func() { sessionDropLine(keyPrefix+"drop-before-"+n.Summary.ID, p.Accent) })
			}
			nodeWrap := ui.Column().Key(keyPrefix + "node-" + n.Summary.ID).Style(s.Width(s.Fill))
			if canDrag {
				nodeWrap.Draw(func(_ *ui.Painter, r ui.Rect) {
					if r.H > 0 {
						if a.SessionList.SessRects == nil {
							a.SessionList.SessRects = map[string]ui.Rect{}
						}
						a.SessionList.SessRects[projectID+":"+n.Summary.ID] = r
					}
				})
			}
			nodeWrap.Children(func() {
				a.sessionRow(keyPrefix, n.Summary, now, p, sessionRowOpts{children: n.Children, projectID: projectID, dragIndex: i, canDrag: canDrag, rootIDs: rootIDs})
				if len(n.Children) > 0 {
					anim.PlumeCollapse(keyPrefix+"children-"+n.Summary.ID, func() bool {
						_ = a.Signals.Watch(kit.DomainSidebar)
						return !sidebarsess.IsParentSessionCollapsed(a.App, n.Summary.ID)
					}, reduced, func() {
						ui.Column().Style(s.Width(s.Fill), s.Padding(2, 0, 0, 0), s.Gap(2)).Children(func() {
							for _, child := range n.Children {
								a.sessionRow(keyPrefix+"child-", child, now, p, sessionRowOpts{nested: true})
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
				}, func() { sessionDropLine(keyPrefix+"drop-after-"+n.Summary.ID, p.Accent) })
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
// 外层行承载悬停与底色（含按下 p.Elevated）；标题 14px 常规字重满色（选中不加粗），悬停时右侧浮出置顶、归档、更多三颗图标按钮，
// 行尾时间淡出、标题右缘自动清空让位并在读不全时延迟 300ms 滚两遍；支持右键打开会话菜单与项目内拖拽排序。
func (a *view) sessionRow(keyPrefix string, summary session.Summary, now time.Time, p theme.Palette, opts sessionRowOpts) {
	m := locales.In(ui.Current().Locale())
	title := summary.Title
	if title == "" {
		title = m.TrayNewSessionFallback()
	}
	rowKey, sessionID := keyPrefix+summary.ID, summary.ID
	hasChildren := len(opts.children) > 0
	reduced := a.ReduceMotion() || p.Reduced

	// 3 颗 22px 按钮 + 2 处 2px 间距 + 6px 右内距 + 8px 左侧呼吸缝 = 84px；固定让位 78px 零滞后防叠字。
	const controlsReserve float32 = 22*3 + 2*2 + 6 + 8

	hoveredSig := ui.NewSignal(false)
	pressedSig := ui.NewSignal(false)
	kbModeSig := ui.NewSignal(false)

	menuOpenRaw := func() bool {
		mn := a.SessionList.Menu
		return mn != nil && mn.SessionID == sessionID && !mn.BelowAnchor && (mn.AnchorKey == "" || mn.AnchorKey == rowKey)
	}
	menuOpen := func() bool { _ = a.Signals.Watch(kit.DomainOverlays); return menuOpenRaw() }
	collapsed := func() bool {
		_ = a.Signals.Watch(kit.DomainSidebar)
		return hasChildren && sidebarsess.IsParentSessionCollapsed(a.App, sessionID)
	}
	selected := func() bool { _ = a.Signals.Watch(kit.DomainSidebar); return a.isSessionHighlighted(sessionID) }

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

	shellAttrs := []s.Attr{
		s.Width(s.Fill), s.Height(32), s.Radius(p.RBtn),
		s.Background(func() s.Color {
			if pressedSig.Get() {
				return p.Elevated
			}
			if selected() || revealMemo.Get() {
				return p.CardHover
			}
			return s.Transparent
		}),
		theme.HoverAttr(p.Animating),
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
	shell.OnFocusLeave(func() { kbModeSig.Set(false) })

	shell.Children(func() {
		mainBtn := ui.ButtonBase().Key(rowKey+"-btn").Style(
			s.Width(s.Fill), s.Height(32), s.Padding(0, 8, 0, 10), s.Radius(p.RBtn), s.Cursor(s.CursorPointer),
		).Label(title)
		mainBtn.OnPress(func(down bool) {
			pressedSig.Set(down)
			if down {
				kbModeSig.Set(false)
				a.Overlays.ComposerFocusedLast = false
				a.DismissSidebarHoverCard()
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
			consumeDrag = sidebarsess.BindSessionRowDrag(a.App, mainBtn, sidebarsess.SessionRowDragSpec{
				ProjectID: opts.projectID, SessionID: sessionID, Title: title, Index: opts.dragIndex, RootIDs: opts.rootIDs,
				Shell: func() ui.Element { return shell },
				OnReorder: func(pid string, rids []string, from, to int) {
					projects.ReorderProjectSession(a.App, a.host.Projects, pid, rids, from, to)
				},
			})
		}
		mainBtn.OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress && ev.Button == 1 {
				openContextMenuAt(ev.Window)
			}
		})

		mainBtn.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				if opts.nested {
					sidebarsess.DrawThreadBranchConnector(p.InkFaint)
				}
				statusWrap := ui.Box().Key(rowKey + "-status-wrap").Style(s.NoShrink(true))
				if hasChildren {
					alpha := anim.AnimateToOrJump(func() float32 {
						if showFoldMemo.Get() {
							return 0
						}
						return 1
					}, anim.HoverFadeAnimation(), func() bool { return reduced })
					statusWrap.Style(ui.LiveOpacity(alpha))
				}
				statusWrap.Children(func() {
					ui.Dynamic(func() {
						_ = a.Signals.Watch(kit.DomainSidebar)
						a.sessionStatusMark(summary, p)
					})
				})

				anim.PlumeScrollTextWithClear(
					rowKey+"-title", title, 14, theme.WeightRegular, p.Ink,
					func() bool { return hoveredSig.Get() && !menuOpen() },
					revealMemo, controlsReserve-6, reduced,
				)
				ui.Show(func() bool { return hasChildren && collapsed() && !revealMemo.Get() }, func() {
					sidebarsess.BuildThreadFoldedBadge(a.App, a.host.Sessions, opts.children, p, reduced)
				})
				ui.Show(func() bool { return !revealMemo.Get() }, func() {
					ui.Dynamic(func() {
						_ = a.Signals.Watch(kit.DomainSidebar)
						_ = a.Signals.Watch(kit.DomainPlugins)
						if a.RT != nil && a.RT.Plugins != nil {
							if badges := a.RT.Plugins.SidebarBadges(sidebarsess.SidebarSessionReq(a.App, summary, false), p, m); len(badges) > 0 {
								sidebarsess.BuildSidebarBadges(rowKey, badges, p)
							}
						}
					})
				})
				if summary.UpdatedAt > 0 {
					at := time.UnixMilli(summary.UpdatedAt)
					ui.Show(func() bool { return !revealMemo.Get() }, func() {
						ui.Text(kit.SessionAgeFor(m, at, now)).Style(
							s.FontSize(12), s.TextColor(p.InkMuted), s.Margin(0, 0, 0, 4), s.SingleLine(true), s.NoShrink(true),
						).Tooltip(sidebarsess.SessionExactTime(at))
					})
				}
			})
		})

		mainBtn.OnClick(func() {
			if consumeDrag() {
				return
			}
			a.SessionList.Shortcuts.ExitAllEditModes()
			a.DismissSidebarHoverCard()
			mods := ui.Current().Modifiers()
			if (a.RT == nil || a.RT.Plugins == nil) || !a.RT.Plugins.InterceptSidebarClick(sessionID, mods) {
				if a.host.OpenSession != nil {
					a.host.OpenSession(sessionID)
				}
			}
			a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
		})

		ui.Show(showFoldMemo, func() {
			ui.Dynamic(func() {
				foldBtn := sidebarsess.BuildThreadFoldButton(a.App, rowKey+"-fold", sessionID, title, collapsed(), reduced, p, openContextMenuFromEl)
				bindSessionRowKbFocus(foldBtn, kbModeSig)
			})
		})

		ui.Show(revealMemo, func() {
			p.Motion(
				ui.Row().Key(rowKey+"-actions").Style(
					s.Position(s.Absolute), s.Right(6), s.Top(5), s.Height(22), s.Gap(2), s.Align(s.Center),
				),
				anim.HoverRevealTransition(),
			).Children(func() {
				pinIcon, pinTip, pinLabel := icons.Pin, m.SidebarPinSession(), m.SidebarPinSessionLabel(title)
				if summary.Pinned {
					pinIcon, pinTip, pinLabel = icons.PinOff, m.SessionMenuUnpin(), m.SidebarUnpinSessionLabel(title)
				}
				pinBtn := kit.SidebarSmallIconButton(rowKey+"-pin", pinLabel, pinTip, pinIcon, false, p, func() {
					sidebarsess.SetSessionPinned(a.App, a.host.Sessions, sessionID, !summary.Pinned)
				}, openContextMenuFromEl)
				archiveBtn := kit.SidebarSmallIconButton(rowKey+"-archive", m.SidebarArchiveSessionLabel(title), m.SidebarArchiveSession(), icons.Archive, false, p, func() {
					sidebarsess.SetSessionArchived(a.App, a.host.Sessions, sessionID, true)
				}, openContextMenuFromEl)
				var moreBtn ui.Element
				moreBtn = kit.SidebarSmallIconButton(rowKey+"-more", m.SidebarSessionActionsLabel(title), m.SidebarSessionActions(), icons.MoreHorizontal, menuOpenRaw(), p, func() {
					mn := a.SessionList.Menu
					if mn != nil && mn.SessionID == sessionID && mn.AnchorKey == rowKey && !mn.BelowAnchor && !mn.FromPoint {
						a.CloseSessionMenu()
						a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
						return
					}
					a.SessionMenuAnchorHandle = moreBtn
					sidebarsess.OpenSessionMenuAtAnchor(a.App, sessionID, rowKey)
				}, openContextMenuFromEl)
				bindSessionRowKbFocus(pinBtn, kbModeSig)
				bindSessionRowKbFocus(archiveBtn, kbModeSig)
				bindSessionRowKbFocus(moreBtn, kbModeSig)
				ui.Effect(func() {
					if menuOpen() && a.SessionList.Menu != nil && !a.SessionList.Menu.FromPoint && a.SessionMenuAnchorHandle != moreBtn {
						a.SessionMenuAnchorHandle = moreBtn
						ui.Current().Post(func() { a.Signals.Notify(kit.DomainOverlays) })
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

// sessionStatusMark 画对齐旧 Plume SessionStatus 的 14×14 状态槽，并聚合隐藏子会话树冒泡状态。
func (a *view) sessionStatusMark(summary session.Summary, p theme.Palette) {
	m, rollup, visible := locales.In(ui.Current().Locale()), sidebarsess.SessionStatusRollup(a.App, a.host.Sessions, summary.ID), a.isSessionHighlighted(summary.ID)
	slot := ui.Box().Style(s.Width(14), s.Height(14), s.NoShrink(true), s.Justify(s.Center), s.Align(s.Center))
	switch {
	case rollup.WaitingCount > 0:
		slot.Tooltip(m.SidebarStatusApproval()).Children(func() { kit.StatusDot(7, p.Warning, false) })
	case rollup.RunningCount > 0:
		reduced, tip := a.ReduceMotion() || p.Reduced, m.SidebarStatusRunning()
		if rollup.ActiveRunCount == 0 && rollup.BackgroundCount > 0 {
			tip = "等待后台任务"
		}
		slot.Label(tip).Tooltip(tip).Children(func() {
			if a.Prefs.RunningIndicatorStyle() == "spinner" {
				anim.DrawActionSpinner(12, p.Accent, reduced)
				return
			}
			anim.DrawPlumeBreathe(12, p.Accent, p.Violet, reduced)
		})
	case !visible && rollup.HasFailed:
		slot.Tooltip(m.SidebarStatusFailedUnread()).Children(func() { kit.StatusDot(7, p.Danger, false) })
	case !visible && rollup.HasDone:
		slot.Tooltip(m.SidebarStatusDoneUnread()).Children(func() { kit.StatusDot(7, p.Ok, false) })
	case summary.Unread:
		slot.Tooltip(m.SidebarStatusUnread()).Children(func() { kit.StatusDot(7, p.Accent, false) })
	default:
		if a.host.SessionWorktreeMark != nil {
			if branch, detached, conflict, ok := a.host.SessionWorktreeMark(summary.ID); ok {
				tip, col := m.WtSidebarTip(branch), p.InkMuted
				if conflict {
					tip, col = m.WtSidebarConflictTip(branch), p.Warning
				} else if detached {
					tip, col = m.WtSidebarDetachedTip(branch), p.InkFaint
				}
				slot.Tooltip(tip).Children(func() {
					attrs := []s.Attr{s.Width(12), s.Height(12), s.TextColor(col)}
					if detached {
						attrs = append(attrs, s.Opacity(0.45))
					}
					ui.Icon(icons.GitFork).Style(attrs...)
				})
				return
			}
		}
		slot.Children(func() { kit.StatusDot(7, p.LineFloat, true) })
	}
}

func (a *view) isSessionHighlighted(sid string) bool {
	if sid == "" {
		return false
	}
	if a.host.IsSessionHighlightedInSidebar != nil {
		if a.host.IsSessionHighlightedInSidebar(sid) {
			return true
		}
	} else if a.CurrentID == sid {
		return true
	}
	return a.RT != nil && a.RT.Plugins != nil && slices.Contains(a.RT.Plugins.VisibleStageSessionIDs(), sid)
}
