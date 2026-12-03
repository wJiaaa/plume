// sidebar_rows.go 渲染侧栏会话树节点、活动状态点、拖拽排序计算与单条会话行。
package main

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/session"
)

// buildSessionTreeNodes 按已缓存的父子嵌套树渲染一组会话，项目分组内支持顶层会话拖拽排序。
func (a *app) buildSessionTreeNodes(
	c *ui.Context,
	keyPrefix string,
	projectID string,
	nodes []sessionTreeNode,
	rootIDs []string,
	draggable bool,
	now time.Time,
	p palette,
) {
	canDrag := draggable && projectID != "" && len(nodes) > 1
	ui.Column(c).FillWidth().Gap(2).Children(func() {
		for idx, node := range nodes {
			n := node
			i := idx
			dragTargetBefore := canDrag && a.sessionList.sessDrag.started &&
				a.sessionList.sessDrag.projectID == projectID &&
				a.sessionList.sessDrag.to == i && a.sessionList.sessDrag.from > i
			dragTargetAfter := canDrag && a.sessionList.sessDrag.started &&
				a.sessionList.sessDrag.projectID == projectID &&
				a.sessionList.sessDrag.to == i && a.sessionList.sessDrag.from < i

			if dragTargetBefore {
				ui.Box(c.Key(keyPrefix + "drop-before-" + n.summary.ID)).FillWidth().Height(2).Radius(1).Background(p.accent)
			}

			nodeWrap := ui.Column(c.Key(keyPrefix + "node-" + n.summary.ID)).FillWidth()
			if canDrag {
				if r := nodeWrap.Bounds(); r.H > 0 {
					a.sessionList.sessRects[projectID+":"+n.summary.ID] = r
				}
			}
			reduced := a.reduceMotion(c)
			nodeWrap.Children(func() {
				a.sessionRow(c, keyPrefix, n.summary, now, p, sessionRowOpts{
					children:  n.children,
					projectID: projectID,
					dragIndex: i,
					canDrag:   canDrag,
					rootIDs:   rootIDs,
				})
				if len(n.children) > 0 {
					plumeCollapse(c, keyPrefix+"children-"+n.summary.ID, !a.isParentSessionCollapsed(n.summary.ID), reduced, func() {
						ui.Column(c).FillWidth().Padding(2, 0, 0, 0).Gap(2).Children(func() {
							for _, child := range n.children {
								a.sessionRow(c, keyPrefix+"child-", child, now, p, sessionRowOpts{
									nested: true,
								})
							}
						})
					})
				}
			})

			if dragTargetAfter {
				ui.Box(c.Key(keyPrefix + "drop-after-" + n.summary.ID)).FillWidth().Height(2).Radius(1).Background(p.accent)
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

func computeDropTargetIndex(ids []string, rects map[string]ui.Rect, keyPrefix string, from int, pointerY float32) int {
	target := from
	for idx, id := range ids {
		r, ok := rects[keyPrefix+id]
		if !ok || r.H <= 0 {
			continue
		}
		mid := r.Y + r.H/2
		if pointerY < mid {
			if idx < from {
				return idx
			}
			if idx > from {
				return idx - 1
			}
			return from
		}
		target = idx
	}
	return target
}

// sessionRow 对齐旧 Plume SessionRow.tsx + HoverRow.tsx：
// 外层行承载悬停与底色（含按下 p.elevated）；标题 14px 常规字重满色（选中不加粗），悬停时右侧浮出置顶、归档、更多三颗图标按钮，
// 行尾时间淡出、标题右缘自动清空让位并在读不全时延迟 300ms 滚两遍；支持右键打开会话菜单与项目内拖拽排序。
func (a *app) sessionRow(c *ui.Context, keyPrefix string, summary session.Summary, now time.Time, p palette, opts sessionRowOpts) {
	m := locales.In(c.Locale())
	selected := a.isSessionHighlightedInSidebar(summary.ID)
	title := summary.Title
	if title == "" {
		title = m.TrayNewSessionFallback()
	}
	rowKey := keyPrefix + summary.ID
	shell := ui.Box(c.Key(rowKey)).FillWidth().Height(32).Radius(p.rBtn)
	hovered := shell.Hovered()
	focusWithin := shell.FocusWithin()
	rowKBMode := ui.Local(shell, "row-kb-focus", func() bool { return false })
	if !focusWithin {
		*rowKBMode = false
	}
	menuOpen := a.sessionList.menu != nil && a.sessionList.menu.sessionID == summary.ID &&
		!a.sessionList.menu.belowAnchor &&
		(a.sessionList.menu.anchorKey == "" || a.sessionList.menu.anchorKey == rowKey)
	hasChildren := len(opts.children) > 0
	collapsed := hasChildren && a.isParentSessionCollapsed(summary.ID)

	// 3 颗 22px 按钮 + 2 处 2px 间距 + 6px 右内距 + 8px 左侧呼吸缝 = 84px；
	// reveal 时行尾时间与折起条数已卸载，标题容器右缘恒贴 mainBtn 右内距（6px），固定让位 78px 零滞后防叠字。
	const controlsReserve float32 = 22*3 + 2*2 + 6 + 8

	openContextMenu := func(src ui.Element) {
		a.dismissSidebarHoverCard()
		px, py, _ := src.PointerPosition()
		b := src.Bounds()
		a.openSessionMenuAtPointForRow(summary.ID, rowKey, ui.Point{X: b.X + px, Y: b.Y + py})
	}

	draggingThis := opts.canDrag && a.sessionList.sessDrag.started && a.sessionList.sessDrag.sessionID == summary.ID
	if draggingThis {
		shell.Opacity(0.4)
	}
	if hovered && !menuOpen && !draggingThis && !a.isSidebarDragging() {
		a.trackSidebarHoverCard(c, hoverCardSession, summary.ID, shell.Bounds())
	}

	pressed := false
	reveal := hovered || menuOpen
	shell.Children(func() {
		mainBtn := ui.ButtonBase(c.Key(rowKey+"-btn")).FillWidth().Height(32).Padding(0, 6, 0, 10).Radius(p.rBtn).
			Cursor(ui.CursorPointer).Label(title)
		pressed = mainBtn.Pressed()
		if pressed {
			*rowKBMode = false
			a.dismissSidebarHoverCard()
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
			a.openSessionMenuAtPointForRow(summary.ID, rowKey, ui.Point{X: b.X + 12, Y: b.Y + b.H})
		}
		dragSuppressed := false
		if opts.canDrag {
			dx, dy, held := mainBtn.Dragged()
			if held {
				sd := &a.sessionList.sessDrag
				if !sd.active {
					b := shell.Bounds()
					px, py, ok := mainBtn.PointerPosition()
					startX, startY := b.X+b.W/2, b.Y+b.H/2
					if ok {
						startX, startY = b.X+px, b.Y+py
					}
					sd.active = true
					sd.started = false
					sd.projectID = opts.projectID
					sd.sessionID = summary.ID
					sd.title = title
					sd.from = opts.dragIndex
					sd.to = opts.dragIndex
					sd.startX = startX
					sd.startY = startY
					sd.deltaX = 0
					sd.deltaY = 0
					sd.pointerX = startX
					sd.pointerY = startY
					sd.rootIDs = opts.rootIDs
				}
				if sd.sessionID == summary.ID {
					sd.deltaX += dx
					sd.deltaY += dy
					sd.pointerX = sd.startX + sd.deltaX
					sd.pointerY = sd.startY + sd.deltaY
					if !sd.started && float32(math.Abs(float64(sd.deltaY))) >= sidebarDragThreshold {
						sd.started = true
					}
					if sd.started {
						sd.to = computeDropTargetIndex(opts.rootIDs, a.sessionList.sessRects, opts.projectID+":", sd.from, sd.pointerY)
					}
				}
			} else if a.sessionList.sessDrag.active && a.sessionList.sessDrag.sessionID == summary.ID {
				sd := a.sessionList.sessDrag
				a.sessionList.sessDrag = sidebarSessionDragState{}
				if _, _, ended := mainBtn.DragEnded(); ended && sd.started {
					dragSuppressed = true
					if sd.from != sd.to {
						a.reorderProjectSession(sd.projectID, sd.rootIDs, sd.from, sd.to)
					}
				}
			}
			if mainBtn.PressCanceled() && a.sessionList.sessDrag.active && a.sessionList.sessDrag.sessionID == summary.ID {
				a.sessionList.sessDrag = sidebarSessionDragState{}
			}
		}
		reduced := a.reduceMotion(c)
		mainBtn.Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				if opts.nested {
					drawThreadBranchConnector(c, p.inkFaint)
				}
				statusWrap := ui.Box(c.Key(rowKey + "-status-wrap")).Shrink(0)
				if hasChildren {
					targetAlpha := float32(1)
					if showFold {
						targetAlpha = 0
					}
					alpha := animateToOrJump(statusWrap, "status-alpha", targetAlpha, hoverFadeAnimation(), reduced)
					statusWrap.Opacity(alpha)
				}
				statusWrap.Children(func() {
					a.sessionStatusMark(c, summary, p)
				})
				plumeScrollTextWithClear(c, rowKey+"-title", title, 14, 400, p.ink, hovered && !menuOpen, reveal, hoverClear, reduced)
				if hasChildren && collapsed && !reveal {
					a.buildThreadFoldedBadge(c, opts.children, p, reduced)
				}
				if !reveal && summary.UpdatedAt > 0 {
					at := time.UnixMilli(summary.UpdatedAt)
					ui.Text(c, sessionAgeFor(m, at, now)).FontSize(12).TextColor(p.inkMuted).SingleLine().Shrink(0).Tooltip(sessionExactTime(at))
				}
			})
		})
		sessionID := summary.ID
		if !dragSuppressed && mainBtn.Clicked() {
			a.dismissSidebarHoverCard()
			a.openSession(sessionID)
		}

		if showFold {
			fv, pr := a.buildThreadFoldButton(c, rowKey+"-fold", sessionID, title, collapsed, reduced, p, openContextMenu)
			if fv {
				*rowKBMode = true
			}
			if pr {
				*rowKBMode = false
			}
		}

		if reveal {
			p.motion(
				ui.Row(c.Key(rowKey+"-actions")).Absolute().Right(6).Top(5).Height(22).Gap(2).AlignItems(ui.Center),
				hoverRevealTransition(),
			).Children(func() {
				pinIcon := iconPin
				pinTip := m.SidebarPinSession()
				pinLabel := m.SidebarPinSessionLabel(title)
				if summary.Pinned {
					pinIcon = iconPinOff
					pinTip = m.SessionMenuUnpin()
					pinLabel = m.SidebarUnpinSessionLabel(title)
				}
				pinBtn := a.sidebarSmallIconButton(c, rowKey+"-pin", pinLabel, pinTip, pinIcon, false, p, func() {
					a.setSessionPinned(sessionID, !summary.Pinned)
				}, openContextMenu)
				archiveBtn := a.sidebarSmallIconButton(c, rowKey+"-archive", m.SidebarArchiveSessionLabel(title), m.SidebarArchiveSession(), iconArchive, false, p, func() {
					a.setSessionArchived(sessionID, true)
				}, openContextMenu)
				moreBtn := a.sidebarSmallIconButton(c, rowKey+"-more", m.SidebarSessionActionsLabel(title), m.SidebarSessionActions(), iconMoreHorizontal, menuOpen, p, nil, openContextMenu)
				if pinBtn.FocusVisible() || archiveBtn.FocusVisible() || moreBtn.FocusVisible() {
					*rowKBMode = true
				}
				if pinBtn.Pressed() || archiveBtn.Pressed() || moreBtn.Pressed() {
					*rowKBMode = false
				}
				if menuOpen && !a.sessionList.menu.fromPoint {
					moreBtn.Bind(&a.sessionMenuAnchorHandle)
				}
				moreBtn.OnClick(func() {
					if a.sessionList.menu != nil && a.sessionList.menu.sessionID == sessionID &&
						a.sessionList.menu.anchorKey == rowKey && !a.sessionList.menu.belowAnchor && !a.sessionList.menu.fromPoint {
						a.closeSessionMenu()
						return
					}
					a.openSessionMenuAtAnchor(sessionID, rowKey)
				})
			})
		}
	})

	background := ui.Transparent
	if pressed {
		background = p.elevated
	} else if selected || reveal {
		background = p.cardHover
	}
	p.hover(shell.Background(background))
}

// sessionStatusMark 画对齐旧 Plume SessionStatus 的 14×14 状态槽：
// 在跑是 12px 呼吸点；跑完没看是 7px 绿点；出错没看是 7px 红点；手动未读是 7px 强调色点；空闲是 7px lineFloat 空心圈。
func (a *app) sessionStatusMark(c *ui.Context, summary session.Summary, p palette) {
	m := locales.In(c.Locale())
	waitingApproval := a.hasPendingApprovalForSession(summary.ID)
	running := a.isRunning(summary.ID)
	act := a.sessionActivity(summary.ID)
	slot := ui.Box(c).Size(14, 14).Shrink(0).Center()
	switch {
	case waitingApproval:
		slot.Tooltip(m.SidebarStatusApproval()).Children(func() { statusDot(c, 7, p.warning, false) })
	case running:
		reduced := a.reduceMotion(c)
		slot.Tooltip(m.SidebarStatusRunning()).Children(func() {
			if a.prefs.runningIndicatorStyle() == "spinner" {
				drawActionSpinner(c, 12, p.accent, reduced)
				return
			}
			drawPlumeBreathe(c, 12, p.accent, p.violet, reduced)
		})
	case act == activityDone:
		slot.Tooltip(m.SidebarStatusDoneUnread()).Children(func() { statusDot(c, 7, p.ok, false) })
	case act == activityFailed:
		slot.Tooltip(m.SidebarStatusFailedUnread()).Children(func() { statusDot(c, 7, p.danger, false) })
	case summary.Unread:
		slot.Tooltip(m.SidebarStatusUnread()).Children(func() { statusDot(c, 7, p.accent, false) })
	default:
		slot.Children(func() { statusDot(c, 7, p.lineFloat, true) })
	}
}

// sidebarSmallIconButton 对齐旧 Plume IconButton size="sm"（22×22、rounded-lg、13px 图标、按下 p.elevated）。
func (a *app) sidebarSmallIconButton(
	c *ui.Context,
	key, label, tip string,
	icon *ui.SVG,
	active bool,
	p palette,
	onClick func(),
	onRightClick func(ui.Element),
) ui.Element {
	return iconButton(c, p, iconButtonSpec{
		key:          key,
		icon:         icon,
		label:        label,
		tooltip:      tip,
		size:         22,
		iconSize:     13,
		radius:       p.rBtn,
		active:       active,
		onClick:      onClick,
		onRightClick: onRightClick,
	})
}
