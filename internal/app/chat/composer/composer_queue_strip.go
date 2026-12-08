// composer_queue_strip.go 渲染输入框上方的待发送队列条：支持插话（Steer）徽标、禁拖保护、一键「插进这一轮」与普通项拖拽排序。
package composer

import (
	"fmt"
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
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

	BuildSetupStatusBar, BuildComposerExtWidgets, BuildComposerWorkspaceBar   func(p theme.Palette)
	EffectivePermissionLabelFor                                               func(m locales.Messages, cwd string) string
	AddAttachmentsFromDialogFor                                               func(cp *pane.ChatPane)
	AddAttachmentsFromDialog, OpenCommandsSettings                            func()
	NotifyPopoutWindows, StopCurrent                                          func()
	TryPasteClipboardImageFor                                                 func(cp *pane.ChatPane) bool
	TryPasteClipboardImage                                                    func() bool
	RemoveQuote, SelectSettingsProvider, ShowSession, OpenSession             func(id string)
	SyncSessionWindowDraft, StopSession                                       func(sessionID string)
	MediaThumbBitmapState                                                     func(path string, maxSide int) (*ui.Bitmap, bool)
	OpenFilePreview                                                           func(path string)
	CopyImageToClipboard                                                      func(path string) error
	CurrentScopeRoots                                                         func() []string
	DisposeSessionView                                                        func(v *state.SessionView)
	PushDraftToSessionWindow                                                  func(sessionID, text string)
	SubmitComposer                                                            func(raw string, later bool, setText func(string))
	SubmitPopoutComposer                                                      func(sessionID, raw string, later bool, setText func(string))
	SendMessageToViewWithDelivery                                             func(v *state.SessionView, allowCreate bool, raw string, atts []state.PendingAttachment, qs []state.DraftQuote, deliver commands.Delivery, later bool)
	TogglePlanModeFor                                                         func(sessionID string)
	TogglePlanMode                                                            func()
	MoveQueueItem                                                             func(v *state.SessionView, itemID string, delta int)
	PromoteQueueItemToSteer, SendQueueItemNow, RemoveQueueItem, EditQueueItem func(v *state.SessionView, itemID string)
	EngineSlashCommands                                                       func(sessionID, providerID, managedBy string) []commands.Entry
	HandleGlobalKey                                                           func(mods ui.Modifiers, key ui.Key) bool
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

// buildQueueStripFor 复刻现代极简排队卡片：独立圆角浮层白卡 + 可折叠顶栏 + 极净消息列表与 1.0 OnPointer 拖拽排序。
func (a *view) buildQueueStripFor(view *state.SessionView, pc paneComposer, p theme.Palette) {
	m, reduced := locales.In(ui.Current().Locale()), a.ReduceMotion() || p.Reduced
	openSig, dragRev := ui.NewSignal(true), ui.NewSignal(0)
	bumpDrag := func() { dragRev.Set(dragRev.Peek() + 1) }

	strip := ui.Column().Key(pc.scoped("queue-strip")).Style(
		s.Width(s.Fill), s.Padding(8, 12, 8, 14), s.Gap(2), s.Radius(p.RCard),
		s.Background(p.Float), s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Overflow(s.Clip),
		s.Shadow(s.BoxShadow{Y: 3, Blur: 12, Spread: -5, Color: s.RGBA(0, 0, 0, kit.LerpFloat32(0.06, 0.28, p.DarkMix))}),
		theme.MotionAttr(motion.CollapseSpec()),
	).Role(ui.RoleList).Label(m.ChatQueueListLabel())
	strip.Children(func() {
		head := ui.ButtonBase().Key(pc.scoped("queue-head")).Style(
			s.Width(s.Fill), s.Height(26), s.Padding(0, 2), s.Radius(p.RSM), s.Align(s.Center), s.Cursor(s.CursorPointer), theme.HoverAttr(p.Animating),
		).Label(func() string {
			a.watchDomains(kit.DomainChat, kit.DomainComposer)
			return fmt.Sprintf("%s (%d)", m.ChatQueueListLabel(), len(view.Queue))
		}).Expanded(openSig).OnClick(func() { openSig.Set(!openSig.Peek()) })
		head.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(7), s.Align(s.Center)).Children(func() {
				ui.Text(m.ChatQueueListLabel()).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(p.InkMuted), s.SingleLine(true), s.NoShrink(true))
				ui.Box().Style(s.Padding(1, 7), s.Radius(p.RPill), s.Background(p.CardHover), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Text(func() string {
						a.watchDomains(kit.DomainChat, kit.DomainComposer)
						return fmt.Sprintf("%d", len(view.Queue))
					}).
						Style(s.FontSize(11), s.FontWeight(theme.WeightMedium), s.TextColor(p.InkMuted), s.FontFeatures("tnum"), s.SingleLine(true))
				})
				ui.Text(func() string {
					a.watchDomains(kit.DomainChat)
					if view.Cancel != nil {
						return m.ChatQueueWaitingStatus()
					}
					return m.ChatQueuePausedStatus()
				}).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				anim.RotatingDropdownChevron(openSig, 13, p.IconMuted, reduced)
			})
		})
		anim.PlumeCollapse(pc.scoped("queue-list-body"), openSig, reduced, func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(2, 0, 0, 0), s.Gap(1)).Children(func() {
				ui.Dynamic(func() {
					a.watchDomains(kit.DomainChat, kit.DomainComposer, kit.DomainPlugins)
					running, nowTip := view.Cancel != nil, m.ChatQueueSendNow()
					if running {
						nowTip = m.ChatQueueSendNowBusyTooltip()
					}
					steeredCount := countSteeredQueueItems(view.Queue)
					normalSortable := len(view.Queue)-steeredCount > 1
					if view.QueueDragging && (!normalSortable || !queueHasDragTarget(view)) {
						resetQueueDrag(view)
					}
					for idx, item := range view.Queue {
						a.buildQueueItemRow(view, pc, idx, item, steeredCount, normalSortable, running, nowTip, m, p, reduced, dragRev, bumpDrag)
					}
				})
			})
		})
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

func (a *view) buildQueueItemRow(view *state.SessionView, pc paneComposer, idx int, q session.QueueItem, steeredCount int, normalSortable, running bool, nowTip string, m locales.Messages, p theme.Palette, reduced bool, dragRev *ui.Signal[int], bumpDrag func()) {
	const rowH float32 = 32
	rowSortable := normalSortable && !q.Steered
	preview := queueItemPreview(q, m)
	rowHovered := ui.NewSignal(false)
	draggingThis := func() bool {
		_ = dragRev.Get()
		return view.QueueDragging && view.QueueDragID == q.ID
	}
	shiftAnim := anim.AnimateToOrJump(func() float32 {
		_ = dragRev.Get()
		if view.QueueDragging && view.QueueDragID == q.ID {
			return 0
		}
		return queueRowDragOffset(view, idx, q.Steered, rowH)
	}, ui.Animation{Duration: 180 * time.Millisecond, Ease: anim.EasePlumeOut}, func() bool { return reduced })

	row := ui.Row().Key(pc.scoped("qitem-"+q.ID)).Style(
		s.Width(s.Fill), s.Height(rowH), s.Padding(0, 2), s.Radius(p.RSM), s.Align(s.Center), s.Gap(8),
		theme.HoverAttr(p.Animating),
		s.Dynamic(func() s.Attr {
			if draggingThis() {
				return s.Of(s.Background(p.CardHover), s.ZIndex(2))
			}
			if rowHovered.Get() {
				return s.Background(p.CardHover)
			}
			return s.Background(s.Transparent)
		}),
		ui.LivePose(func() s.Transform {
			if draggingThis() {
				return s.Transform{Y: queueRowDragOffset(view, idx, q.Steered, rowH)}
			}
			if y := shiftAnim.Get(); y != 0 {
				return s.Transform{Y: y}
			}
			return s.Transform{}
		}),
	).OnHover(rowHovered.Set)

	bindDrag := func(el ui.Element) {
		if rowSortable {
			a.bindQueueRowDrag(el, view, idx, q.ID, steeredCount, rowH, bumpDrag)
		}
	}
	row.Children(func() {
		if rowSortable {
			ui.Show(func() bool { return rowHovered.Get() || draggingThis() }, func() {
				gripHovered := ui.NewSignal(false)
				grip := ui.ButtonBase().Key(pc.scoped("qgrip-"+q.ID)).Style(s.Width(14), s.Height(24), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorGrab)).
					Label(m.ChatQueueDragTooltip()).Tooltip(m.ChatQueueDragTooltip()).OnHover(gripHovered.Set)
				grip.Children(func() {
					ui.Icon(icons.GripVertical).Style(s.Width(12.5), s.Height(12.5), s.TextColor(func() s.Color {
						if gripHovered.Get() {
							return p.Ink
						}
						return p.IconMuted
					}))
				})
				bindDrag(grip)
			})
		}
		if q.Steered {
			ui.Row().Key(pc.scoped("qsteer-badge-"+q.ID)).Style(s.NoShrink(true), s.Padding(2, 6), s.Radius(p.RPill), s.Background(p.Accent.Alpha(0.14)), s.Align(s.Center)).Children(func() {
				ui.Text(m.QueueSteerBadge()).Style(s.FontSize(11), s.FontWeight(theme.WeightMedium), s.TextColor(p.Accent), s.SingleLine(true))
			})
		}
		ui.Text(preview).Style(s.FontSize(theme.FontBody), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		a.buildQueueRowActions(view, pc, q, running, nowTip, m, p)
	})
	bindDrag(row)
}

func (a *view) bindQueueRowDrag(el ui.Element, view *state.SessionView, idx int, itemID string, steeredCount int, rowH float32, bumpDrag func()) {
	const dragThreshold float32 = 4
	clearDrag := func(notify bool) {
		if view.QueueDragID == itemID {
			wasDragging := view.QueueDragging
			resetQueueDrag(view)
			if notify && wasDragging {
				bumpDrag()
			}
		}
	}
	el.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 0 {
				view.QueueDragID, view.QueueDragFrom, view.QueueDragTo = itemID, idx, idx
				view.QueueDragStartY, view.QueueDragDeltaY, view.QueueDragging = ev.Window.Y, 0, false
			}
		case ui.PointerMove:
			if view.QueueDragID != itemID {
				return
			}
			if view.QueueDragFrom != idx {
				clearDrag(true)
				return
			}
			rawDY := ev.Window.Y - view.QueueDragStartY
			if !view.QueueDragging && float32(math.Abs(float64(rawDY))) >= dragThreshold {
				view.QueueDragging = true
			}
			if !view.QueueDragging {
				return
			}
			minDelta, maxDelta := -float32(view.QueueDragFrom-steeredCount)*rowH, float32(len(view.Queue)-1-view.QueueDragFrom)*rowH
			view.QueueDragDeltaY = min(max(rawDY, minDelta), maxDelta)
			view.QueueDragTo = min(max(view.QueueDragFrom+int(math.Round(float64(view.QueueDragDeltaY/rowH))), steeredCount), len(view.Queue)-1)
			bumpDrag()
		case ui.PointerRelease:
			if view.QueueDragID != itemID {
				return
			}
			dragging, from, to := view.QueueDragging, view.QueueDragFrom, view.QueueDragTo
			resetQueueDrag(view)
			if dragging {
				bumpDrag()
				if from != to && from >= steeredCount && from < len(view.Queue) && a.host.MoveQueueItem != nil {
					a.host.MoveQueueItem(view, itemID, to-from)
					a.Signals.Notify(kit.DomainChat, kit.DomainComposer)
				}
			}
		case ui.PointerCancel:
			clearDrag(true)
		}
	})
	moveBy := func(delta int) {
		if a.host.MoveQueueItem != nil {
			a.host.MoveQueueItem(view, itemID, delta)
			a.Signals.Notify(kit.DomainChat, kit.DomainComposer)
		}
	}
	el.OnShortcut(0, ui.KeyUp, func() {
		if idx > steeredCount {
			moveBy(-1)
		}
	}).OnShortcut(0, ui.KeyDown, func() {
		if idx+1 < len(view.Queue) {
			moveBy(1)
		}
	})
	ui.OnCleanup(func() { clearDrag(false) })
}

func (a *view) buildQueueRowActions(view *state.SessionView, pc paneComposer, q session.QueueItem, running bool, nowTip string, m locales.Messages, p theme.Palette) {
	var pluginActs []stateplugins.QueueActionItem
	if a.RT != nil && a.RT.Plugins != nil {
		pluginActs = a.RT.Plugins.QueueActions(stateplugins.QueueActionReq{PaneID: pc.cp.ID, SessionID: pc.sid(), ItemID: q.ID, ItemText: q.Text, IsChild: pc.cp.IsChild()}, m)
	}
	runItem := func(fn func(*state.SessionView, string)) func() {
		return func() {
			if fn != nil {
				fn(view, q.ID)
				a.Signals.Notify(kit.DomainChat, kit.DomainComposer)
			}
		}
	}
	moreOpen := ui.NewSignal(false)
	var moreEl ui.Element
	ui.Row().Key(pc.scoped("qacts-"+q.ID)).Style(s.NoShrink(true), s.Align(s.Center), s.Gap(2)).Children(func() {
		if running && !q.Steered && a.host.PromoteQueueItemToSteer != nil {
			a.queueIconButton(pc.scoped("qsteer-"+q.ID), icons.Zap, m.QueuePromoteSteer(), m.QueuePromoteSteer(), false, false, p, runItem(a.host.PromoteQueueItemToSteer))
		}
		a.queueIconButton(pc.scoped("qnow-"+q.ID), icons.ArrowRight, m.ChatQueueSendNow(), nowTip, false, false, p, runItem(a.host.SendQueueItemNow))
		if len(pluginActs) == 0 {
			a.queueIconButton(pc.scoped("qedit-"+q.ID), icons.Pencil, m.ChatEditMessageLabel(), m.ChatEditMessageLabel(), false, false, p, runItem(a.host.EditQueueItem))
		}
		a.queueIconButton(pc.scoped("qdel-"+q.ID), icons.Trash2, m.ChatQueueDeleteItem(), m.ChatQueueDeleteItem(), true, false, p, runItem(a.host.RemoveQueueItem))
		if len(pluginActs) > 0 {
			kit.IconButton(p, kit.IconButtonSpec{
				Key: pc.scoped("qmore-" + q.ID), Icon: icons.MoreHorizontal, Label: "更多操作", Tooltip: "更多操作",
				Size: 26, IconSize: 14, Radius: p.RSM, Ref: &moreEl, OnClick: func() { moreOpen.Set(!moreOpen.Peek()) },
			})
		}
	})
	if len(pluginActs) > 0 {
		ui.Show(moreOpen, func() {
			kit.Popover(p, kit.PopoverSpec{
				Key: pc.scoped("qmore-pop-" + q.ID), Anchor: moreEl, Placement: kit.PopoverTop, Align: kit.PopoverAlignEnd,
				Width: 180, Role: ui.RoleMenu, Label: "更多操作", OnClose: func() { moreOpen.Set(false) },
				Body: func(_ ui.Element) {
					kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
						Key: pc.scoped("qmore-edit-" + q.ID), Icon: icons.Pencil, Label: m.ChatEditMessageLabel(),
						OnClick: func() { moreOpen.Set(false); runItem(a.host.EditQueueItem)() },
					})
					for _, item := range pluginActs {
						act := item
						kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
							Key: pc.scoped("qplug-" + q.ID + "-" + act.Key), Icon: act.Icon, Label: act.Label, Disabled: act.Disabled,
							OnClick: func() {
								moreOpen.Set(false)
								if act.OnClick != nil {
									act.OnClick()
								}
							},
						})
					}
				},
			})
		})
	}
}

func (a *view) queueIconButton(key string, icon *ui.SVG, label, tip string, danger, disabled bool, p theme.Palette, onClick func()) {
	tone := kit.IconToneGhost
	if danger {
		tone = kit.IconToneDangerHover
	}
	kit.IconButton(p, kit.IconButtonSpec{Key: key, Icon: icon, Label: label, Tooltip: tip, Size: 26, IconSize: 14, Radius: p.RSM, Tone: tone, Disabled: disabled, OnClick: onClick})
}

func queueHasDragTarget(view *state.SessionView) bool {
	for _, it := range view.Queue {
		if it.ID == view.QueueDragID && !it.Steered {
			return true
		}
	}
	return false
}
