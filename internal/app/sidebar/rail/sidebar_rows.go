// sidebar_rows.go 渲染侧栏会话树节点、活动状态点、拖拽排序计算与单条会话行。
package rail

import (
	"math"
	"plume/internal/app/state"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/sidebar/projects"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"

	sidebarsess "plume/internal/app/sidebar/sessions"
)

// buildSessionTreeNodes 按已缓存的父子嵌套树渲染一组会话，项目分组内支持顶层会话拖拽排序。
func (a *view) buildSessionTreeNodes(
	c *ui.Context,
	keyPrefix string,
	projectID string,
	nodes []state.SessionTreeNode,
	rootIDs []string,
	draggable bool,
	now time.Time,
	p theme.Palette,
) {
	canDrag := draggable && projectID != "" && len(nodes) > 1
	ui.Column(c).FillWidth().Gap(2).Children(func() {
		for idx, node := range nodes {
			n := node
			i := idx
			dragTargetBefore := canDrag && a.SessionList.SessDrag.Started &&
				a.SessionList.SessDrag.ProjectID == projectID &&
				a.SessionList.SessDrag.To == i && a.SessionList.SessDrag.From > i
			dragTargetAfter := canDrag && a.SessionList.SessDrag.Started &&
				a.SessionList.SessDrag.ProjectID == projectID &&
				a.SessionList.SessDrag.To == i && a.SessionList.SessDrag.From < i

			if dragTargetBefore {
				ui.Box(c.Key(keyPrefix + "drop-before-" + n.Summary.ID)).FillWidth().Height(2).Radius(1).Background(p.Accent)
			}

			nodeWrap := ui.Column(c.Key(keyPrefix + "node-" + n.Summary.ID)).FillWidth()
			if canDrag {
				if r := nodeWrap.Bounds(); r.H > 0 {
					a.SessionList.SessRects[projectID+":"+n.Summary.ID] = r
				}
			}
			reduced := a.ReduceMotion(c)
			nodeWrap.Children(func() {
				a.sessionRow(c, keyPrefix, n.Summary, now, p, sessionRowOpts{
					children:  n.Children,
					projectID: projectID,
					dragIndex: i,
					canDrag:   canDrag,
					rootIDs:   rootIDs,
				})
				if len(n.Children) > 0 {
					anim.PlumeCollapse(c, keyPrefix+"children-"+n.Summary.ID, !sidebarsess.IsParentSessionCollapsed(a.App, n.Summary.ID), reduced, func() {
						ui.Column(c).FillWidth().Padding(2, 0, 0, 0).Gap(2).Children(func() {
							for _, child := range n.Children {
								a.sessionRow(c, keyPrefix+"child-", child, now, p, sessionRowOpts{
									nested: true,
								})
							}
						})
					})
				}
			})

			if dragTargetAfter {
				ui.Box(c.Key(keyPrefix + "drop-after-" + n.Summary.ID)).FillWidth().Height(2).Radius(1).Background(p.Accent)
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

// sessionRow 对齐旧 Plume SessionRow.tsx + HoverRow.tsx：
// 外层行承载悬停与底色（含按下 p.elevated）；标题 14px 常规字重满色（选中不加粗），悬停时右侧浮出置顶、归档、更多三颗图标按钮，
// 行尾时间淡出、标题右缘自动清空让位并在读不全时延迟 300ms 滚两遍；支持右键打开会话菜单与项目内拖拽排序。
func (a *view) sessionRow(c *ui.Context, keyPrefix string, summary session.Summary, now time.Time, p theme.Palette, opts sessionRowOpts) {
	m := locales.In(c.Locale())
	selected := a.isSessionHighlighted(summary.ID)
	title := summary.Title
	if title == "" {
		title = m.TrayNewSessionFallback()
	}
	rowKey := keyPrefix + summary.ID
	shell := ui.Box(c.Key(rowKey)).FillWidth().Height(32).Radius(p.RBtn)
	hovered := shell.Hovered()
	focusWithin := shell.FocusWithin()
	rowKBMode := ui.Local(shell, "row-kb-focus", func() bool { return false })
	if !focusWithin {
		*rowKBMode = false
	}
	menuOpen := a.SessionList.Menu != nil && a.SessionList.Menu.SessionID == summary.ID &&
		!a.SessionList.Menu.BelowAnchor &&
		(a.SessionList.Menu.AnchorKey == "" || a.SessionList.Menu.AnchorKey == rowKey)
	hasChildren := len(opts.children) > 0
	collapsed := hasChildren && sidebarsess.IsParentSessionCollapsed(a.App, summary.ID)

	// 3 颗 22px 按钮 + 2 处 2px 间距 + 6px 右内距 + 8px 左侧呼吸缝 = 84px；
	// reveal 时行尾时间与折起条数已卸载，标题容器右缘恒贴 mainBtn 右内距（6px），固定让位 78px 零滞后防叠字。
	const controlsReserve float32 = 22*3 + 2*2 + 6 + 8

	openContextMenu := func(src ui.Element) {
		a.DismissSidebarHoverCard()
		px, py, _ := src.PointerPosition()
		b := src.Bounds()
		sidebarsess.OpenSessionMenuAtPointForRow(a.App, summary.ID, rowKey, ui.Point{X: b.X + px, Y: b.Y + py})
	}

	draggingThis := opts.canDrag && a.SessionList.SessDrag.Started && a.SessionList.SessDrag.SessionID == summary.ID
	if draggingThis {
		shell.Opacity(0.4)
	}
	if hovered && !menuOpen && !draggingThis && !sidebarsess.IsSidebarDragging(a.App) {
		sidebarsess.TrackSidebarHoverCard(a.App, a.host.Sessions, c, state.HoverCardSession, summary.ID, shell.Bounds())
	}

	pressed := false
	reveal := hovered || menuOpen
	shell.Children(func() {
		mainBtn := ui.ButtonBase(c.Key(rowKey+"-btn")).FillWidth().Height(32).Padding(0, 6, 0, 10).Radius(p.RBtn).
			Cursor(ui.CursorPointer).Label(title)
		pressed = mainBtn.Pressed()
		if pressed {
			*rowKBMode = false
			a.DismissSidebarHoverCard()
		}
		if mainBtn.FocusVisible() {
			*rowKBMode = true
		}
		kbFocused := mainBtn.FocusVisible() || (focusWithin && *rowKBMode)
		reveal = hovered || kbFocused || menuOpen
		showFold := hasChildren && (hovered || kbFocused)
		hoverClear := float32(0)
		if reveal {
			hoverClear = controlsReserve - 6
		}
		if mainBtn.RightClicked() {
			openContextMenu(mainBtn)
		}
		if mainBtn.Shortcut(0, ui.KeyContextMenu) || mainBtn.Shortcut(ui.Shift, ui.KeyF10) {
			b := shell.Bounds()
			sidebarsess.OpenSessionMenuAtPointForRow(a.App, summary.ID, rowKey, ui.Point{X: b.X + 12, Y: b.Y + b.H})
		}
		dragSuppressed := false
		if opts.canDrag {
			dx, dy, held := mainBtn.Dragged()
			if held {
				sd := &a.SessionList.SessDrag
				if !sd.Active {
					b := shell.Bounds()
					px, py, ok := mainBtn.PointerPosition()
					startX, startY := b.X+b.W/2, b.Y+b.H/2
					if ok {
						startX, startY = b.X+px, b.Y+py
					}
					sd.Active = true
					sd.Started = false
					sd.ProjectID = opts.projectID
					sd.SessionID = summary.ID
					sd.Title = title
					sd.From = opts.dragIndex
					sd.To = opts.dragIndex
					sd.StartX = startX
					sd.StartY = startY
					sd.DeltaX = 0
					sd.DeltaY = 0
					sd.PointerX = startX
					sd.PointerY = startY
					sd.RootIDs = opts.rootIDs
				}
				if sd.SessionID == summary.ID {
					sd.DeltaX += dx
					sd.DeltaY += dy
					sd.PointerX = sd.StartX + sd.DeltaX
					sd.PointerY = sd.StartY + sd.DeltaY
					if !sd.Started && float32(math.Abs(float64(sd.DeltaY))) >= state.SidebarDragThreshold {
						sd.Started = true
					}
					if sd.Started {
						sd.To = kit.ComputeDropTargetIndex(opts.rootIDs, a.SessionList.SessRects, opts.projectID+":", sd.From, sd.PointerY)
					}
				}
			} else if a.SessionList.SessDrag.Active && a.SessionList.SessDrag.SessionID == summary.ID {
				sd := a.SessionList.SessDrag
				a.SessionList.SessDrag = state.SidebarSessionDragState{}
				if _, _, ended := mainBtn.DragEnded(); ended && sd.Started {
					dragSuppressed = true
					if sd.From != sd.To {
						projects.ReorderProjectSession(a.App, a.host.Projects, sd.ProjectID, sd.RootIDs, sd.From, sd.To)
					}
				}
			}
			if mainBtn.PressCanceled() && a.SessionList.SessDrag.Active && a.SessionList.SessDrag.SessionID == summary.ID {
				a.SessionList.SessDrag = state.SidebarSessionDragState{}
			}
		}
		reduced := a.ReduceMotion(c)
		mainBtn.Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				if opts.nested {
					sidebarsess.DrawThreadBranchConnector(c, p.InkFaint)
				}
				statusWrap := ui.Box(c.Key(rowKey + "-status-wrap")).Shrink(0)
				if hasChildren {
					targetAlpha := float32(1)
					if showFold {
						targetAlpha = 0
					}
					alpha := anim.AnimateToOrJump(statusWrap, "status-alpha", targetAlpha, anim.HoverFadeAnimation(), reduced)
					statusWrap.Opacity(alpha)
				}
				statusWrap.Children(func() {
					a.sessionStatusMark(c, summary, p)
				})
				anim.PlumeScrollTextWithClear(c, rowKey+"-title", title, 14, 400, p.Ink, hovered && !menuOpen, reveal, hoverClear, reduced)
				if hasChildren && collapsed && !reveal {
					sidebarsess.BuildThreadFoldedBadge(a.App, a.host.Sessions, c, opts.children, p, reduced)
				}
				if !reveal && a.RT != nil && a.RT.Plugins != nil {
					if badges := a.RT.Plugins.SidebarBadges(sidebarsess.SidebarSessionReq(a.App, summary, false), p, m); len(badges) > 0 {
						sidebarsess.BuildSidebarBadges(c, rowKey, badges, p)
					}
				}
				if !reveal && summary.UpdatedAt > 0 {
					at := time.UnixMilli(summary.UpdatedAt)
					ui.Text(c, kit.SessionAgeFor(m, at, now)).FontSize(12).TextColor(p.InkMuted).SingleLine().Shrink(0).Tooltip(sidebarsess.SessionExactTime(at))
				}
			})
		})
		sessionID := summary.ID
		if !dragSuppressed && mainBtn.Clicked() {
			a.SessionList.Shortcuts.ExitAllEditModes()
			a.DismissSidebarHoverCard()
			mods := mainBtn.ClickModifiers()
			if (a.RT == nil || a.RT.Plugins == nil) || !a.RT.Plugins.InterceptSidebarClick(c, sessionID, mods) {
				if a.host.OpenSession != nil {
					a.host.OpenSession(sessionID)
				}
			}
		}

		if showFold {
			fv, pr := sidebarsess.BuildThreadFoldButton(a.App, c, rowKey+"-fold", sessionID, title, collapsed, reduced, p, openContextMenu)
			if fv {
				*rowKBMode = true
			}
			if pr {
				*rowKBMode = false
			}
		}

		if reveal {
			p.Motion(
				ui.Row(c.Key(rowKey+"-actions")).Absolute().Right(6).Top(5).Height(22).Gap(2).AlignItems(ui.Center),
				anim.HoverRevealTransition(),
			).Children(func() {
				pinIcon := icons.Pin
				pinTip := m.SidebarPinSession()
				pinLabel := m.SidebarPinSessionLabel(title)
				if summary.Pinned {
					pinIcon = icons.PinOff
					pinTip = m.SessionMenuUnpin()
					pinLabel = m.SidebarUnpinSessionLabel(title)
				}
				pinBtn := kit.SidebarSmallIconButton(c, rowKey+"-pin", pinLabel, pinTip, pinIcon, false, p, func() {
					sidebarsess.SetSessionPinned(a.App, a.host.Sessions, sessionID, !summary.Pinned)
				}, openContextMenu)
				archiveBtn := kit.SidebarSmallIconButton(c, rowKey+"-archive", m.SidebarArchiveSessionLabel(title), m.SidebarArchiveSession(), icons.Archive, false, p, func() {
					sidebarsess.SetSessionArchived(a.App, a.host.Sessions, sessionID, true)
				}, openContextMenu)
				moreBtn := kit.SidebarSmallIconButton(c, rowKey+"-more", m.SidebarSessionActionsLabel(title), m.SidebarSessionActions(), icons.MoreHorizontal, menuOpen, p, nil, openContextMenu)
				if pinBtn.FocusVisible() || archiveBtn.FocusVisible() || moreBtn.FocusVisible() {
					*rowKBMode = true
				}
				if pinBtn.Pressed() || archiveBtn.Pressed() || moreBtn.Pressed() {
					*rowKBMode = false
				}
				if menuOpen && !a.SessionList.Menu.FromPoint {
					moreBtn.Bind(&a.SessionMenuAnchorHandle)
				}
				moreBtn.OnClick(func() {
					if a.SessionList.Menu != nil && a.SessionList.Menu.SessionID == sessionID &&
						a.SessionList.Menu.AnchorKey == rowKey && !a.SessionList.Menu.BelowAnchor && !a.SessionList.Menu.FromPoint {
						a.CloseSessionMenu()
						return
					}
					sidebarsess.OpenSessionMenuAtAnchor(a.App, sessionID, rowKey)
				})
			})
		}
	})

	background := ui.Transparent
	if pressed {
		background = p.Elevated
	} else if selected || reveal {
		background = p.CardHover
	}
	p.Hover(shell.Background(background))
}

// sessionStatusMark 画对齐旧 Plume SessionStatus 的 14×14 状态槽，并聚合隐藏子会话树冒泡状态：
// 优先级 waiting(待批准) > running(在跑/后台任务) > failed(未看) > done(未看) > 手动未读 > 空闲空心圈。
func (a *view) sessionStatusMark(c *ui.Context, summary session.Summary, p theme.Palette) {
	m := locales.In(c.Locale())
	rollup := sidebarsess.SessionStatusRollup(a.App, a.host.Sessions, summary.ID)
	visible := a.isSessionHighlighted(summary.ID)
	slot := ui.Box(c).Size(14, 14).Shrink(0).Center()
	switch {
	case rollup.WaitingCount > 0:
		slot.Tooltip(m.SidebarStatusApproval()).Children(func() { kit.StatusDot(c, 7, p.Warning, false) })
	case rollup.RunningCount > 0:
		reduced := a.ReduceMotion(c)
		tip := m.SidebarStatusRunning()
		if rollup.ActiveRunCount == 0 && rollup.BackgroundCount > 0 {
			tip = "等待后台任务"
		}
		slot.Label(tip).Tooltip(tip).Children(func() {
			if a.Prefs.RunningIndicatorStyle() == "spinner" {
				anim.DrawActionSpinner(c, 12, p.Accent, reduced)
				return
			}
			anim.DrawPlumeBreathe(c, 12, p.Accent, p.Violet, reduced)
		})
	case !visible && rollup.HasFailed:
		slot.Tooltip(m.SidebarStatusFailedUnread()).Children(func() { kit.StatusDot(c, 7, p.Danger, false) })
	case !visible && rollup.HasDone:
		slot.Tooltip(m.SidebarStatusDoneUnread()).Children(func() { kit.StatusDot(c, 7, p.Ok, false) })
	case summary.Unread:
		slot.Tooltip(m.SidebarStatusUnread()).Children(func() { kit.StatusDot(c, 7, p.Accent, false) })
	default:
		if a.host.SessionWorktreeMark != nil {
			if branch, detached, conflict, ok := a.host.SessionWorktreeMark(summary.ID); ok {
				tip := m.WtSidebarTip(branch)
				col := p.InkMuted
				switch {
				case conflict:
					tip = m.WtSidebarConflictTip(branch)
					col = p.Warning
				case detached:
					tip = m.WtSidebarDetachedTip(branch)
					col = p.InkFaint
				}
				slot.Tooltip(tip).Children(func() {
					ic := ui.Icon(c, icons.GitFork).Size(12, 12).TextColor(col)
					if detached {
						ic.Opacity(0.45)
					}
				})
				return
			}
		}
		slot.Children(func() { kit.StatusDot(c, 7, p.LineFloat, true) })
	}
}

func (a *view) isSessionHighlighted(sid string) bool {
	if sid == "" {
		return false
	}
	if a.host.IsSessionHighlightedInSidebar != nil && a.host.IsSessionHighlightedInSidebar(sid) {
		return true
	}
	if a.host.IsSessionHighlightedInSidebar == nil && a.CurrentID == sid {
		return true
	}
	return a.RT != nil && a.RT.Plugins != nil && slices.Contains(a.RT.Plugins.VisibleStageSessionIDs(), sid)
}
