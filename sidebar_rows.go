// 侧栏单条会话行渲染、状态点、悬停操作小图标与拖拽落点计算。
package main

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/session"
)

type sessionRowOpts struct {
	nested     bool
	childCount int
	projectID  string
	dragIndex  int
	canDrag    bool
	rootIDs    []string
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
	selected := a.isSessionHighlightedInSidebar(summary.ID)
	title := summary.Title
	if title == "" {
		title = "新会话"
	}
	rowKey := keyPrefix + summary.ID
	shell := ui.Box(c.Key(rowKey)).FillWidth().Height(32).Radius(p.rBtn)
	hovered := shell.Hovered()
	menuOpen := a.sessionList.menu != nil && a.sessionList.menu.sessionID == summary.ID && !a.sessionList.menu.belowAnchor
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
		a.openSessionMenuAtPoint(summary.ID, ui.Point{X: b.X + px, Y: b.Y + py})
	}

	draggingThis := opts.canDrag && a.sessionList.sessDrag.started && a.sessionList.sessDrag.sessionID == summary.ID
	if draggingThis {
		shell.Opacity(0.55)
	}

	pressed := false
	shell.Children(func() {
		mainBtn := ui.ButtonBase(c.Key(rowKey+"-btn")).FillWidth().Height(32).Padding(0, 6, 0, 10).Radius(p.rBtn).
			Cursor(ui.CursorPointer).Label(title)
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
					tip := fmt.Sprintf("收起 %d 个衍生会话", opts.childCount)
					if collapsed {
						tip = fmt.Sprintf("展开 %d 个衍生会话", opts.childCount)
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
					at := time.UnixMilli(summary.UpdatedAt)
					ui.Text(c, sessionAge(at, now)).FontSize(12).TextColor(p.inkMuted).SingleLine().Tooltip(sessionExactTime(at))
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
				pinTip := "置顶会话"
				pinLabel := fmt.Sprintf("置顶会话「%s」", title)
				if summary.Pinned {
					pinIcon = iconPinOff
					pinTip = "取消置顶"
					pinLabel = fmt.Sprintf("取消置顶「%s」", title)
				}
				a.sidebarSmallIconButton(c, rowKey+"-pin", pinLabel, pinTip, pinIcon, false, p, func() {
					a.setSessionPinned(sessionID, !summary.Pinned)
				}, openContextMenu)

				a.sidebarSmallIconButton(c, rowKey+"-archive", fmt.Sprintf("归档会话「%s」", title), "归档会话", iconArchive, false, p, func() {
					a.setSessionArchived(sessionID, true)
				}, openContextMenu)

				moreBtn := a.sidebarSmallIconButton(c, rowKey+"-more", fmt.Sprintf("「%s」的会话操作", title), "会话操作", iconMoreHorizontal, menuOpen, p, nil, openContextMenu)
				if menuOpen && !a.sessionList.menu.fromPoint {
					moreBtn.Bind(&a.sessionMenuAnchorHandle)
				}
				moreBtn.OnClick(func() {
					if a.sessionList.menu != nil && a.sessionList.menu.sessionID == sessionID && !a.sessionList.menu.belowAnchor && !a.sessionList.menu.fromPoint {
						a.closeSessionMenu()
						return
					}
					a.openSessionMenuAtAnchor(sessionID)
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
	running := a.isRunning(summary.ID)
	act := a.sessionActivity(summary.ID)
	slot := ui.Box(c).Size(14, 14).Shrink(0).Center()
	switch {
	case running:
		reduced := a.reduceMotion(c)
		slot.Tooltip("正在执行").Children(func() {
			if a.prefs.runningIndicatorStyle() == "spinner" {
				drawActionSpinner(c, 12, p.accent, reduced)
				return
			}
			drawPlumeBreathe(c, 12, p.accent, p.violet, reduced)
		})
	case act == activityDone:
		slot.Tooltip("已完成 · 未查看").Children(func() { statusDot(c, 7, p.ok, false) })
	case act == activityFailed:
		slot.Tooltip("执行失败 · 未查看").Children(func() { statusDot(c, 7, p.danger, false) })
	case summary.Unread:
		slot.Tooltip("未读").Children(func() { statusDot(c, 7, p.accent, false) })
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
