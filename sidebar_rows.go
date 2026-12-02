// sidebar_rows.go 渲染侧栏会话树节点、活动状态点、拖拽排序计算与单条会话行。
package main

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/session"
)

func (a *app) buildGroupActivity(c *ui.Context, sessions []session.Summary, countColor ui.Color, p palette) {
	m := locales.In(c.Locale())
	mark, activeCount := a.groupActivityOf(sessions)
	switch mark {
	case groupMarkApproval:
		a.groupActivityDot(c, m.SidebarGroupApproval(activeCount), p.warning)
	case groupMarkRunning:
		tip := m.SidebarGroupRunning(activeCount)
		ui.Box(c).Size(14, 14).Center().Label(tip).Tooltip(tip).Children(func() {
			drawActionSpinner(c, 14, p.accent, a.reduceMotion(c))
		})
	case groupMarkFailed:
		a.groupActivityDot(c, m.SidebarStatusFailedUnread(), p.danger)
	case groupMarkDone:
		a.groupActivityDot(c, m.SidebarStatusDoneUnread(), p.ok)
	default:
		if len(sessions) > 0 {
			ui.Text(c, fmt.Sprintf("%d", len(sessions))).FontSize(12).TextColor(countColor).SingleLine()
		}
	}
}

func (a *app) groupActivityDot(c *ui.Context, tip string, col ui.Color) {
	ui.Box(c).Size(14, 14).Center().Label(tip).Tooltip(tip).Children(func() {
		statusDot(c, 7, col, false)
	})
}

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

			nodeWrap := ui.Column(c.Key(keyPrefix + "node-" + n.summary.ID)).FillWidth().Gap(2)
			if canDrag {
				if r := nodeWrap.Bounds(); r.H > 0 {
					a.sessionList.sessRects[projectID+":"+n.summary.ID] = r
				}
			}
			nodeWrap.Children(func() {
				a.sessionRow(c, keyPrefix, n.summary, now, p, sessionRowOpts{
					childCount: len(n.children),
					projectID:  projectID,
					dragIndex:  i,
					canDrag:    canDrag,
					rootIDs:    rootIDs,
				})
				if len(n.children) > 0 && !a.isParentSessionCollapsed(n.summary.ID) {
					ui.Column(c.Key(keyPrefix+"children-"+n.summary.ID)).FillWidth().
						Padding(0, 0, 2, 14).Gap(2).
						BorderWidth(0, 0, 0, 1).BorderColor(p.lineSoft).Children(func() {
						for _, child := range n.children {
							a.sessionRow(c, keyPrefix+"child-", child, now, p, sessionRowOpts{
								nested: true,
							})
						}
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
	nested      bool
	childCount  int
	projectID   string
	dragIndex   int
	canDrag     bool
	rootIDs     []string
	trailingTag string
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
	menuOpen := a.sessionList.menu != nil && a.sessionList.menu.sessionID == summary.ID &&
		!a.sessionList.menu.belowAnchor &&
		(a.sessionList.menu.anchorKey == "" || a.sessionList.menu.anchorKey == rowKey)
	reveal := hovered || menuOpen
	shellBounds := shell.Bounds()
	prevTitleRight := ui.Local(shell, "title-r", func() float32 { return 0 })

	// 3 颗 22px 按钮 + 2 处 2px 间距 + 6px 右内距 + 8px 左侧呼吸缝 = 84px。
	const controlsReserve float32 = 22*3 + 2*2 + 6 + 8
	hoverClear := float32(0)
	if shellBounds.W > 0 && *prevTitleRight > 0 {
		controlsLeft := shellBounds.X + shellBounds.W - controlsReserve
		hoverClear = max(float32(0), *prevTitleRight-controlsLeft)
	}

	openContextMenu := func(src ui.Element) {
		px, py, _ := src.PointerPosition()
		b := src.Bounds()
		a.openSessionMenuAtPointForRow(summary.ID, rowKey, ui.Point{X: b.X + px, Y: b.Y + py})
	}

	draggingThis := opts.canDrag && a.sessionList.sessDrag.started && a.sessionList.sessDrag.sessionID == summary.ID
	if draggingThis {
		shell.Opacity(0.55)
	}

	pressed := false
	shell.Children(func() {
		mainBtn := ui.ButtonBase(c.Key(rowKey+"-btn")).FillWidth().Height(32).Padding(0, 6, 0, 10).Radius(p.rBtn).
			Cursor(ui.CursorPointer).Label(title).Tooltip(a.sessionHoverDetail(m, summary))
		pressed = mainBtn.Pressed()
		if mainBtn.RightClicked() {
			openContextMenu(mainBtn)
		}
		if opts.canDrag {
			if _, dy, ok := mainBtn.Dragged(); ok {
				sd := &a.sessionList.sessDrag
				if !sd.active {
					b := shell.Bounds()
					sd.active = true
					sd.started = false
					sd.projectID = opts.projectID
					sd.sessionID = summary.ID
					sd.from = opts.dragIndex
					sd.to = opts.dragIndex
					sd.startY = b.Y + b.H/2
					sd.deltaY = 0
					sd.rootIDs = opts.rootIDs
				}
				if sd.sessionID == summary.ID {
					sd.deltaY += dy
					if !sd.started && float32(math.Abs(float64(sd.deltaY))) >= sidebarDragThreshold {
						sd.started = true
					}
					if sd.started {
						sd.to = computeDropTargetIndex(opts.rootIDs, a.sessionList.sessRects, opts.projectID+":", sd.from, sd.startY+sd.deltaY)
					}
				}
			}
			if _, _, ended := mainBtn.DragEnded(); ended && a.sessionList.sessDrag.active && a.sessionList.sessDrag.sessionID == summary.ID {
				sd := a.sessionList.sessDrag
				a.sessionList.sessDrag = sidebarSessionDragState{}
				if sd.started {
					a.sessionList.suppressNextClick = true
					if sd.from != sd.to {
						a.reorderProjectSession(sd.projectID, sd.rootIDs, sd.from, sd.to)
					}
				}
			}
		}
		reduced := a.reduceMotion(c)
		mainBtn.Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				a.sessionStatusMark(c, summary, p)
				fontSize := float32(14)
				if opts.nested {
					fontSize = 13.5
				}
				tb := plumeScrollTextWithClear(c, rowKey+"-title", title, fontSize, 400, p.ink, hovered && !menuOpen, reveal, hoverClear, reduced)
				if tb.W > 0 {
					*prevTitleRight = tb.X + tb.W
				}
				if opts.childCount > 0 && !reveal {
					collapsed := a.isParentSessionCollapsed(summary.ID)
					tip := m.SidebarCollapseChildren(opts.childCount)
					if collapsed {
						tip = m.SidebarExpandChildren(opts.childCount)
					}
					badge := ui.ButtonBase(c.Key(rowKey+"-children-toggle")).Height(18).Padding(0, 5).Radius(p.rSM).
						Center().Cursor(ui.CursorPointer).Background(p.card).Border(1, p.lineSoft).
						Label(tip).Tooltip(tip).Shrink(0)
					badge.Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(2).Children(func() {
							ui.Icon(c, iconGitFork).Size(10.5, 10.5).TextColor(p.inkFaint)
							ui.Text(c, fmt.Sprintf("%d", opts.childCount)).FontSize(11).TextColor(p.inkFaint).SingleLine()
						})
					})
					sid := summary.ID
					badge.OnClick(func() { a.toggleParentSessionCollapsed(sid) })
				}
				tailTarget := float32(1)
				if reveal {
					tailTarget = 0
				}
				tailBox := ui.Box(c.Key(rowKey + "-tail")).Shrink(0)
				tailAlpha := tailBox.AnimateTo("op", tailTarget, hoverFadeAnimation(reduced))
				tailBox.Opacity(tailAlpha).Children(func() {
					if opts.trailingTag != "" {
						ui.Text(c, opts.trailingTag).FontSize(11).TextColor(p.inkFaint).SingleLine().MaxWidth(76)
						return
					}
					at := time.UnixMilli(summary.UpdatedAt)
					ui.Text(c, sessionAgeFor(m, at, now)).FontSize(12).TextColor(p.inkMuted).SingleLine().Tooltip(sessionExactTime(at))
				})
			})
		})
		sessionID := summary.ID
		mainBtn.OnClick(func() {
			if a.sessionList.suppressNextClick {
				return
			}
			a.openSession(sessionID)
		})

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
				a.sidebarSmallIconButton(c, rowKey+"-pin", pinLabel, pinTip, pinIcon, false, p, func() {
					a.setSessionPinned(sessionID, !summary.Pinned)
				}, openContextMenu)

				a.sidebarSmallIconButton(c, rowKey+"-archive", m.SidebarArchiveSessionLabel(title), m.SidebarArchiveSession(), iconArchive, false, p, func() {
					a.setSessionArchived(sessionID, true)
				}, openContextMenu)

				moreBtn := a.sidebarSmallIconButton(c, rowKey+"-more", m.SidebarSessionActionsLabel(title), m.SidebarSessionActions(), iconMoreHorizontal, menuOpen, p, nil, openContextMenu)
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
