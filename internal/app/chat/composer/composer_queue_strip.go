// composer_queue_strip.go 渲染输入框上方的待发送队列条：支持插话（Steer）徽标、禁拖保护、一键「插进这一轮」与普通项拖拽排序。
package composer

import (
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/app/chat/modelmenu"
	chatrun "plume/internal/app/chat/running"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/commands"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/engines/nativeui"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// Host 声明 composer 包对跨业务域与外层控制器的显式回调依赖，取代隐式 state.Bus 访问。
type Host struct {
	ModelMenu *modelmenu.Host
	Running   *chatrun.Host
	Tools     *chattools.Host
	Cards     *cards.Host

	BuildSetupStatusBar           func(c *ui.Context, p theme.Palette)
	BuildComposerExtWidgets       func(c *ui.Context, p theme.Palette)
	BuildComposerWorkspaceBar     func(c *ui.Context, p theme.Palette)
	EffectivePermissionLabelFor   func(m locales.Messages, cwd string) string
	AddAttachmentsFromDialogFor   func(cp *pane.ChatPane)
	AddAttachmentsFromDialog      func()
	TryPasteClipboardImageFor     func(cp *pane.ChatPane) bool
	TryPasteClipboardImage        func() bool
	RemoveQuote                   func(id string)
	MediaThumbBitmapState         func(path string, maxSide int) (*ui.Bitmap, bool)
	OpenFilePreview               func(c *ui.Context, path string)
	CopyImageToClipboard          func(svc ui.Services, path string) error
	CurrentScopeRoots             func() []string
	OpenGlobalScreenshot          func()
	SelectSettingsProvider        func(id string)
	OpenCommandsSettings          func()
	DisposeSessionView            func(v *state.SessionView)
	ShowSession                   func(id string)
	OpenSession                   func(id string)
	SyncSessionWindowDraft        func(sessionID string)
	PushDraftToSessionWindow      func(sessionID, text string)
	NotifyPopoutWindows           func()
	SubmitComposer                func(raw string, later bool, setText func(string))
	SubmitPopoutComposer          func(sessionID, raw string, later bool, setText func(string))
	SendMessageToViewWithDelivery func(v *state.SessionView, allowCreate bool, raw string, atts []state.PendingAttachment, qs []state.DraftQuote, deliver commands.Delivery, later bool)
	StopSession                   func(sessionID string)
	StopCurrent                   func()
	TogglePlanModeFor             func(c *ui.Context, sessionID string)
	TogglePlanMode                func(c *ui.Context)
	MoveQueueItem                 func(v *state.SessionView, itemID string, delta int)
	PromoteQueueItemToSteer       func(v *state.SessionView, itemID string)
	SendQueueItemNow              func(v *state.SessionView, itemID string)
	RemoveQueueItem               func(v *state.SessionView, itemID string)
	EditQueueItem                 func(c *ui.Context, v *state.SessionView, itemID string)
	EngineSlashCommands           func(providerID, managedBy string) []commands.Entry
}

func (h *Host) sendMessage(v *state.SessionView, allowCreate bool, raw string, atts []state.PendingAttachment, qs []state.DraftQuote, deliver commands.Delivery, later bool) {
	if h.SendMessageToViewWithDelivery != nil {
		h.SendMessageToViewWithDelivery(v, allowCreate, raw, atts, qs, deliver, later)
	}
}

func (h *Host) disposeView(v *state.SessionView) {
	if h.DisposeSessionView != nil {
		h.DisposeSessionView(v)
	}
}

func (h *Host) showSession(id string) {
	if h.ShowSession != nil {
		h.ShowSession(id)
	}
}

func (h *Host) openSession(id string) {
	if h.OpenSession != nil {
		h.OpenSession(id)
	}
}

func (h *Host) openCommandsSettings() {
	if h.OpenCommandsSettings != nil {
		h.OpenCommandsSettings()
	}
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

// buildQueueStripFor 为指定 ChatPane 渲染待发送队列条并接入插件 QueueActions 扩展槽。
func (a *view) buildQueueStripFor(c *ui.Context, view *state.SessionView, pc paneComposer, p theme.Palette) {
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
		ui.Column(pc.key(c, "queue-strip")).FillWidth().Radius(p.RCard).Background(p.Card.Alpha(0.65)).
			Border(1, p.LineSoft).Clip().Role(ui.RoleList).Label(m.ChatQueueListLabel()),
		motion.Collapse(),
	).Children(func() {
		for idx, item := range view.Queue {
			a.buildQueueItemRow(c, view, pc, idx, item, steeredCount, normalSortable, running, statusText, nowTip, m, p)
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
		clean, _ := nativeui.StripInterfaceValues(q.Text)
		preview = strings.TrimSpace(clean)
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

func (a *view) buildQueueItemRow(c *ui.Context, view *state.SessionView, pc paneComposer, idx int, q session.QueueItem, steeredCount int, normalSortable, running bool, statusText, nowTip string, m locales.Messages, p theme.Palette) {
	const rowH float32 = 32
	rowSortable := normalSortable && !q.Steered
	preview := queueItemPreview(q, m)
	offsetY := queueRowDragOffset(view, idx, q.Steered, rowH)
	draggingThis := view.QueueDragging && view.QueueDragID == q.ID

	row := ui.Row(pc.key(c, "qitem-"+q.ID)).FillWidth().Height(rowH).Padding(0, 8).AlignItems(ui.Center).Gap(8)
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
		a.buildQueueGrip(c, view, pc, idx, q, steeredCount, rowSortable, rowH, m, p)
		if q.Steered {
			ui.Row(pc.key(c, "qsteer-badge-"+q.ID)).Shrink(0).Padding(2, 6).Radius(p.RSM).
				Background(p.Accent.Alpha(0.14)).AlignItems(ui.Center).Children(func() {
				ui.Text(c, m.QueueSteerBadge()).FontSize(11).FontWeight(theme.WeightMedium).TextColor(p.Accent).SingleLine()
			})
		}
		ui.Text(c, preview).FontSize(13.5).TextColor(p.InkMuted).SingleLine().Grow(1).MinWidth(0).
			Tooltip(preview + "\n\n" + statusText)
		a.buildQueueRowActions(c, view, pc, q, running, nowTip, m, p)
	})
}

func (a *view) buildQueueGrip(c *ui.Context, view *state.SessionView, pc paneComposer, idx int, q session.QueueItem, steeredCount int, rowSortable bool, rowH float32, m locales.Messages, p theme.Palette) {
	grip := ui.ButtonBase(pc.key(c, "qgrip-"+q.ID)).Size(16, 24).Center().Disabled(!rowSortable).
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
		if _, _, ended := grip.DragEnded(); ended && from != to && from >= steeredCount && from < len(view.Queue) && a.host.MoveQueueItem != nil {
			a.host.MoveQueueItem(view, itemID, to-from)
		}
	}
	if grip.PressCanceled() && view.QueueDragging && view.QueueDragID == itemID {
		resetQueueDrag(view)
	}
	if grip.Shortcut(0, ui.KeyUp) && idx > steeredCount && a.host.MoveQueueItem != nil {
		a.host.MoveQueueItem(view, itemID, -1)
	}
	if grip.Shortcut(0, ui.KeyDown) && idx+1 < len(view.Queue) && a.host.MoveQueueItem != nil {
		a.host.MoveQueueItem(view, itemID, 1)
	}
}

func (a *view) buildQueueRowActions(c *ui.Context, view *state.SessionView, pc paneComposer, q session.QueueItem, running bool, nowTip string, m locales.Messages, p theme.Palette) {
	var pluginActs []stateplugins.QueueActionItem
	if a.RT != nil && a.RT.Plugins != nil {
		pluginActs = a.RT.Plugins.QueueActions(stateplugins.QueueActionReq{
			PaneID:    pc.cp.ID,
			SessionID: pc.sid,
			ItemID:    q.ID,
			ItemText:  q.Text,
			IsChild:   pc.cp.IsChild(),
		}, m)
	}
	row := ui.Row(pc.key(c, "qacts-"+q.ID)).Shrink(0).AlignItems(ui.Center).Gap(4)
	moreOpen := ui.Local(row, "qmore-open", func() bool { return false })
	moreHandle := ui.Local(row, "qmore-handle", func() ui.Handle { return ui.Handle{} })
	row.Children(func() {
		if running && !q.Steered && a.host.PromoteQueueItemToSteer != nil {
			a.queueIconButton(c, pc.scoped("qsteer-"+q.ID), icons.CornerUpRight, m.QueuePromoteSteer(), m.QueuePromoteSteer(), false, false, p, func() {
				a.host.PromoteQueueItemToSteer(view, q.ID)
			})
		}
		a.queueIconButton(c, pc.scoped("qnow-"+q.ID), icons.CornerDownLeft, m.ChatQueueSendNow(), nowTip, false, false, p, func() {
			if a.host.SendQueueItemNow != nil {
				a.host.SendQueueItemNow(view, q.ID)
			}
		})
		a.queueIconButton(c, pc.scoped("qdel-"+q.ID), icons.Trash2, m.ChatQueueDeleteItem(), m.ChatQueueDeleteItem(), true, false, p, func() {
			if a.host.RemoveQueueItem != nil {
				a.host.RemoveQueueItem(view, q.ID)
			}
		})
		if len(pluginActs) == 0 {
			a.queueIconButton(c, pc.scoped("qedit-"+q.ID), icons.Pencil, m.ChatEditMessageLabel(), m.ChatEditMessageLabel(), false, false, p, func() {
				if a.host.EditQueueItem != nil {
					a.host.EditQueueItem(c, view, q.ID)
				}
			})
			return
		}
		kit.IconButton(c, p, kit.IconButtonSpec{
			Key:         pc.scoped("qmore-" + q.ID),
			Icon:        icons.MoreHorizontal,
			Label:       "更多操作",
			Tooltip:     "更多操作",
			Size:        22,
			IconSize:    13.5,
			Radius:      p.RSM,
			Active:      *moreOpen,
			Expanded:    *moreOpen,
			HasExpanded: true,
			NoTooltip:   *moreOpen,
			Handle:      moreHandle,
			OnClick: func() {
				*moreOpen = !*moreOpen
			},
		})
	})
	if len(pluginActs) > 0 && *moreOpen {
		kit.Popover(c, p, kit.PopoverSpec{
			Key:          pc.scoped("qmore-pop-" + q.ID),
			AnchorHandle: *moreHandle,
			Placement:    kit.PopoverTop,
			Align:        kit.PopoverAlignEnd,
			Width:        180,
			Role:         ui.RoleMenu,
			Label:        "更多操作",
			OnClose:      func() { *moreOpen = false },
			Body: func(_ ui.Element) {
				kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
					Key:   pc.scoped("qmore-edit-" + q.ID),
					Icon:  icons.Pencil,
					Label: m.ChatEditMessageLabel(),
					OnClick: func() {
						*moreOpen = false
						if a.host.EditQueueItem != nil {
							a.host.EditQueueItem(c, view, q.ID)
						}
					},
				})
				for _, item := range pluginActs {
					act := item
					kit.PopoverMenuItem(c, p, kit.PopoverMenuItemSpec{
						Key:      pc.scoped("qplug-" + q.ID + "-" + act.Key),
						Icon:     act.Icon,
						Label:    act.Label,
						Disabled: act.Disabled,
						OnClick: func() {
							*moreOpen = false
							if act.OnClick != nil {
								act.OnClick(c)
							}
						},
					})
				}
			},
		})
	}
}

func (a *view) queueIconButton(c *ui.Context, key string, icon *ui.SVG, label, tip string, danger, disabled bool, p theme.Palette, onClick func()) {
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
		Disabled: disabled,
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
