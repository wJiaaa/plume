// composer_queue_strip.go 渲染输入框上方的待发送队列条：支持插话（Steer）徽标、禁拖保护、一键「插进这一轮」与普通项拖拽排序。
package composer

import (
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildQueueStrip 对齐旧 Plume QueuedMessages.tsx：
// 外圈单层轻描边卡片（rounded-xl bg-card/40 border-line-soft），无多余标题和每行套娃边框；
// Steered 插话项显示「插话」徽标并禁止拖动；非插话项运行中可点击「插进这一轮」在下一步边界汇入当前轮。
func (a *view) buildQueueStrip(c *ui.Context, view *state.SessionView, p theme.Palette) {
	m := locales.In(c.Locale())
	running := view.Cancel != nil
	statusText := m.ChatQueuePausedStatus()
	nowTip := m.ChatQueueSendNow()
	if running {
		statusText = m.ChatQueueWaitingStatus()
		nowTip = m.ChatQueueSendNowBusyTooltip()
	}
	steeredCount := countSteeredQueueItems(view.Queue)
	normalSortable := len(view.Queue)-steeredCount > 1
	if view.QueueDragging && (!normalSortable || !queueHasDragTarget(view)) {
		resetQueueDrag(view)
	}
	p.Motion(
		ui.Column(c.Key("queue-strip")).FillWidth().Radius(p.RCard).Background(p.Card.Alpha(0.65)).
			Border(1, p.LineSoft).Clip().Role(ui.RoleList).Label(m.ChatQueueListLabel()),
		motion.Collapse(),
	).Children(func() {
		for idx, item := range view.Queue {
			a.buildQueueItemRow(c, view, idx, item, steeredCount, normalSortable, running, statusText, nowTip, m, p)
		}
	})
}

func countSteeredQueueItems(items []session.QueueItem) int {
	n := 0
	for _, it := range items {
		if it.Steered {
			n++
		}
	}
	return n
}

func resetQueueDrag(view *state.SessionView) {
	view.QueueDragging, view.QueueDragID, view.QueueDragDeltaY = false, "", 0
}

func queueItemPreview(q session.QueueItem, m locales.Messages) string {
	preview := strings.TrimSpace(q.Preview)
	if preview == "" {
		preview = strings.TrimSpace(q.DisplayText)
	}
	if preview == "" {
		preview = strings.TrimSpace(q.Text)
	}
	if nl := strings.IndexAny(preview, "\r\n"); nl >= 0 {
		preview = preview[:nl]
	}
	if preview == "" && len(q.Attachments) > 0 {
		preview = m.ChatQueueAttachmentsPreview(len(q.Attachments))
	}
	return preview
}

func queueRowDragOffset(view *state.SessionView, idx int, steered bool, rowH float32) float32 {
	if !view.QueueDragging || steered {
		return 0
	}
	switch {
	case idx == view.QueueDragFrom:
		return view.QueueDragDeltaY
	case view.QueueDragFrom < view.QueueDragTo && idx > view.QueueDragFrom && idx <= view.QueueDragTo:
		return -rowH
	case view.QueueDragFrom > view.QueueDragTo && idx >= view.QueueDragTo && idx < view.QueueDragFrom:
		return rowH
	default:
		return 0
	}
}

func (a *view) buildQueueItemRow(c *ui.Context, view *state.SessionView, idx int, q session.QueueItem, steeredCount int, normalSortable, running bool, statusText, nowTip string, m locales.Messages, p theme.Palette) {
	const rowH float32 = 32
	rowSortable := normalSortable && !q.Steered
	preview := queueItemPreview(q, m)
	offsetY := queueRowDragOffset(view, idx, q.Steered, rowH)
	draggingThis := view.QueueDragging && view.QueueDragID == q.ID

	row := ui.Row(c.Key("qitem-"+q.ID)).FillWidth().Height(rowH).Padding(0, 8).AlignItems(ui.Center).Gap(8)
	p.Hover(row)
	if draggingThis {
		row.Background(p.CardHover).ZIndex(2)
		if offsetY != 0 {
			row.Translate(0, offsetY)
		}
	} else {
		if row.Hovered() {
			row.Background(p.CardHover)
		}
		if offsetY != 0 {
			anim.AnimatePoseOrInstant(row, ui.Pose{Y: offsetY}, ui.Animation{Duration: 180 * time.Millisecond, Ease: anim.EasePlumeOut}, a.ReduceMotion(c))
		}
	}

	row.Children(func() {
		a.buildQueueGrip(c, view, idx, q, steeredCount, rowSortable, rowH, m, p)
		if q.Steered {
			ui.Row(c.Key("qsteer-badge-"+q.ID)).Shrink(0).Padding(2, 6).Radius(p.RSM).
				Background(p.Accent.Alpha(0.14)).AlignItems(ui.Center).Children(func() {
				ui.Text(c, m.QueueSteerBadge()).FontSize(11).FontWeight(theme.WeightMedium).TextColor(p.Accent).SingleLine()
			})
		}
		ui.Text(c, preview).FontSize(13.5).TextColor(p.InkMuted).SingleLine().Grow(1).MinWidth(0).
			Tooltip(preview + "\n\n" + statusText)
		a.buildQueueRowActions(c, view, q, running, nowTip, m, p)
	})
}

func (a *view) buildQueueGrip(c *ui.Context, view *state.SessionView, idx int, q session.QueueItem, steeredCount int, rowSortable bool, rowH float32, m locales.Messages, p theme.Palette) {
	grip := ui.ButtonBase(c.Key("qgrip-"+q.ID)).Size(16, 24).Center().Disabled(!rowSortable).
		Label(m.ChatQueueDragTooltip())
	if rowSortable {
		grip.Cursor(ui.CursorGrab).Tooltip(m.ChatQueueDragTooltip())
	}
	gripFg := p.InkFaint
	if rowSortable && grip.Hovered() {
		gripFg = p.InkMuted
	}
	grip.Children(func() {
		ui.Icon(c, icons.GripVertical).Size(13, 13).TextColor(gripFg)
	})
	if !rowSortable {
		return
	}
	a.handleQueueGripDrag(grip, view, idx, q.ID, steeredCount, rowH)
}

func (a *view) handleQueueGripDrag(grip ui.Element, view *state.SessionView, idx int, itemID string, steeredCount int, rowH float32) {
	if _, dy, held := grip.Dragged(); held {
		if !view.QueueDragging {
			view.QueueDragging, view.QueueDragID, view.QueueDragFrom, view.QueueDragDeltaY = true, itemID, idx, 0
		}
		if view.QueueDragID == itemID {
			if view.QueueDragFrom != idx {
				// 拖拽中途队首插话变动导致行位漂移时立即清理拖拽态，防止错行移动。
				resetQueueDrag(view)
			} else {
				minDelta := -float32(view.QueueDragFrom-steeredCount) * rowH
				maxDelta := float32(len(view.Queue)-1-view.QueueDragFrom) * rowH
				view.QueueDragDeltaY = min(max(view.QueueDragDeltaY+dy, minDelta), maxDelta)
				view.QueueDragTo = min(max(view.QueueDragFrom+int(math.Round(float64(view.QueueDragDeltaY/rowH))), steeredCount), len(view.Queue)-1)
			}
		}
	} else if view.QueueDragging && view.QueueDragID == itemID {
		from, to := view.QueueDragFrom, view.QueueDragTo
		resetQueueDrag(view)
		if _, _, ended := grip.DragEnded(); ended && from != to && from >= steeredCount && from < len(view.Queue) {
			a.Bus.MoveQueueItem(view, itemID, to-from)
		}
	}
	if grip.PressCanceled() && view.QueueDragging && view.QueueDragID == itemID {
		resetQueueDrag(view)
	}
	if grip.Shortcut(0, ui.KeyUp) && idx > steeredCount {
		a.Bus.MoveQueueItem(view, itemID, -1)
	}
	if grip.Shortcut(0, ui.KeyDown) && idx+1 < len(view.Queue) {
		a.Bus.MoveQueueItem(view, itemID, 1)
	}
}

func (a *view) buildQueueRowActions(c *ui.Context, view *state.SessionView, q session.QueueItem, running bool, nowTip string, m locales.Messages, p theme.Palette) {
	ui.Row(c).Shrink(0).AlignItems(ui.Center).Gap(4).Children(func() {
		if running && !q.Steered && a.Bus.PromoteQueueItemToSteer != nil {
			a.queueIconButton(c, "qsteer-"+q.ID, icons.CornerUpRight, m.QueuePromoteSteer(), m.QueuePromoteSteer(), false, p, func() {
				a.Bus.PromoteQueueItemToSteer(view, q.ID)
			})
		}
		a.queueIconButton(c, "qnow-"+q.ID, icons.CornerDownLeft, m.ChatQueueSendNow(), nowTip, false, p, func() {
			a.Bus.SendQueueItemNow(view, q.ID)
		})
		a.queueIconButton(c, "qdel-"+q.ID, icons.Trash2, m.ChatQueueDeleteItem(), m.ChatQueueDeleteItem(), true, p, func() {
			a.Bus.RemoveQueueItem(view, q.ID)
		})
		a.queueIconButton(c, "qedit-"+q.ID, icons.Pencil, m.ChatEditMessageLabel(), m.ChatEditMessageLabel(), false, p, func() {
			a.Bus.EditQueueItem(c, view, q.ID)
		})
	})
}

func (a *view) queueIconButton(c *ui.Context, key string, icon *ui.SVG, label, tip string, danger bool, p theme.Palette, onClick func()) {
	tone := kit.IconToneGhost
	if danger {
		tone = kit.IconToneDangerHover
	}
	kit.IconButton(c, p, kit.IconButtonSpec{
		Key:      key,
		Icon:     icon,
		Label:    label,
		Tooltip:  tip,
		Size:     22,
		IconSize: 13.5,
		Radius:   p.RSM,
		Tone:     tone,
		OnClick:  onClick,
	})
}

func queueHasDragTarget(view *state.SessionView) bool {
	for _, it := range view.Queue {
		if it.ID == view.QueueDragID && !it.Steered {
			return true
		}
	}
	return false
}
