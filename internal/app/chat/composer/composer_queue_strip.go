// composer_queue_strip.go 渲染输入框上方的待发送队列条：支持插话（Steer）徽标、禁拖保护、一键「插进这一轮」与普通项拖拽排序。
package composer

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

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
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// Host 声明 composer 包对跨业务域与外层控制器的显式回调依赖，取代隐式 state.Bus 访问。
type Host struct {
	ModelMenu *modelmenu.Host
	Running   *chatrun.Host
	Tools     *chattools.Host
	Cards     *cards.Host

	BuildSetupStatusBar, BuildComposerExtWidgets, BuildComposerWorkspaceBar func()
	EffectivePermissionLabelFor                                             func(m locales.Messages, cwd string) string
	AddAttachmentsFromDialogFor                                             func(cp *pane.ChatPane)
	AddAttachmentsFromDialog, OpenCommandsSettings                          func()
	NotifyPopoutWindows, StopCurrent                                        func()
	TryPasteClipboardImageFor                                               func(cp *pane.ChatPane) bool
	TryPasteClipboardImage                                                  func() bool
	RemoveQuote, SelectSettingsProvider, ShowSession, OpenSession           func(id string)
	SyncSessionWindowDraft, StopSession                                     func(sessionID string)
	MediaThumbBitmapState                                                   func(path string, maxSide int) (*ui.Bitmap, bool)
	OpenFilePreview                                                         func(path string)
	CopyImageToClipboard                                                    func(path string) error
	CurrentScopeRoots                                                       func() []string
	DisposeSessionView                                                      func(v *state.SessionView)
	PushDraftToSessionWindow                                                func(sessionID, text string)
	SubmitComposer                                                          func(raw string, later bool, setText func(string))
	SubmitPopoutComposer                                                    func(sessionID, raw string, later bool, setText func(string))
	SendMessageToViewWithDelivery                                           func(
		v *state.SessionView, allowCreate bool, raw string,
		atts []state.PendingAttachment, qs []state.DraftQuote,
		deliver commands.Delivery, later bool,
	)
	TogglePlanModeFor                                                         func(sessionID string)
	TogglePlanMode                                                            func()
	MoveQueueItem                                                             func(v *state.SessionView, itemID string, delta int)
	PromoteQueueItemToSteer, SendQueueItemNow, RemoveQueueItem, EditQueueItem func(v *state.SessionView, itemID string)
	EngineSlashCommands                                                       func(agentID, cwd string) []commands.Entry
	HandleGlobalKey                                                           func(mods ui.Modifiers, key ui.Key) bool
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

type queueRowSnap struct {
	exists, steered, sortable, running bool
	idx, steeredCount                  int
	preview, text                      string
}

// buildQueueStripFor 复刻现代极简排队卡片：独立圆角浮层白卡 + 可折叠顶栏 + 极净消息列表与 1.0 OnPointer 拖拽排序。
func (a *view) buildQueueStripFor(view *state.SessionView, pc paneComposer) {
	c, pal := ui.Current(), theme.Reader()
	readRed, readMsgs := a.reducedReader(pal), func() locales.Messages { return locales.In(c.Locale()) }
	inkMutedCol, inkFaintCol := palMuted(pal), palFaint(pal)
	openSig, dragRev := ui.NewSignal(true), ui.NewSignal(0)
	bumpDrag := func() { dragRev.Set(dragRev.Peek() + 1) }

	// 排队 ID 列表用 slices.Equal 短路：流式吐 token 期间队列 ID 列表未变时零重建、零 OnCleanup、不断拖拽。
	queueIDsMemo := ui.NewMemoFunc(func() []string {
		a.watchDomains(kit.DomainChat, kit.DomainComposer)
		ids := make([]string, len(view.Queue))
		for i, it := range view.Queue {
			ids[i] = it.ID
		}
		return ids
	}, slices.Equal)
	ui.Watch(func() uint64 {
		var h uint64 = 1
		for _, id := range queueIDsMemo.Get() {
			h = kit.FnvMixString(h, id)
		}
		return h
	}, func(_, _ uint64) {
		if view.QueueDragging && (len(view.Queue)-countSteeredQueueItems(view.Queue) <= 1 || !queueHasDragTarget(view)) {
			resetQueueDrag(view)
			bumpDrag()
		}
	})

	ui.Column().Key(pc.scoped("queue-strip")).Style(
		s.Width(s.Fill), s.Padding(8, 12, 8, 14), s.Gap(2), s.BorderWidth(1), s.Overflow(s.Clip),
		theme.MotionAttr(motion.CollapseSpec()),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			shadowCol := s.RGBA(0, 0, 0, kit.LerpFloat32(0.06, 0.28, cur.DarkMix))
			return s.Of(
				s.Radius(cur.RCard),
				s.Background(cur.Float),
				s.BorderColor(cur.LineSoft),
				s.Shadow(s.BoxShadow{Y: 3, Blur: 12, Spread: -5, Color: shadowCol}),
			)
		}),
	).Role(ui.RoleList).Label(func() string { return readMsgs().ChatQueueListLabel() }).Children(func() {
		ui.ButtonBase().Key(pc.scoped("queue-head")).Style(
			s.Width(s.Fill), s.Height(26), s.Padding(0, 2), s.Align(s.Center), s.Cursor(s.CursorPointer), theme.HoverOf(pal),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr { return s.Radius(cur.RSM) }),
		).Label(func() string {
			return fmt.Sprintf("%s (%d)", readMsgs().ChatQueueListLabel(), len(queueIDsMemo.Get()))
		}).Expanded(openSig).OnClick(func() { openSig.Set(!openSig.Peek()) }).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(7), s.Align(s.Center)).Children(func() {
				ui.Text(func() string { return readMsgs().ChatQueueListLabel() }).Style(
					s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium),
					s.TextColor(inkMutedCol), s.SingleLine(true), s.NoShrink(true),
				)
				buildQueuePillBadge(
					"", pal, 1, 7,
					func(cur theme.Palette) s.Color { return cur.CardHover },
					func() string { return fmt.Sprintf("%d", len(queueIDsMemo.Get())) },
					inkMutedCol, true,
				)
				ui.Text(func() string {
					a.watchDomains(kit.DomainChat)
					if view.Cancel != nil {
						return readMsgs().ChatQueueWaitingStatus()
					}
					return readMsgs().ChatQueuePausedStatus()
				}).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaintCol), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				anim.RotatingDropdownChevron(openSig, 13, palIconMuted(pal), ui.Untrack(readRed))
			})
		})
		anim.PlumeCollapseDynamic(pc.scoped("queue-list-body"), openSig, readRed, func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(2, 0, 0, 0), s.Gap(1)).Children(func() {
				ui.For(queueIDsMemo, func(id string) string { return id }, func(itemID string) {
					a.buildQueueItemRow(view, pc, itemID, pal, readRed, readMsgs, dragRev, bumpDrag)
				})
			})
		})
	})
}

func countSteeredQueueItems(items []session.QueueItem) (n int) {
	for _, it := range items {
		if it.Steered {
			n++
		}
	}
	return n
}
func buildQueuePillBadge(
	key string,
	pal ui.Reader[theme.Palette],
	padV, padH float32,
	bgOf func(theme.Palette) s.Color,
	textFn func() string,
	fgCol func() s.Color,
	tabular bool,
) {
	box := ui.Row()
	if key != "" {
		box.Key(key)
	}
	box.Style(
		s.Padding(padV, padH), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RPill), s.Background(bgOf(cur)))
		}),
	).Children(func() {
		attrs := []s.Attr{
			s.FontSize(11), s.FontWeight(theme.WeightMedium),
			s.TextColor(fgCol), s.SingleLine(true),
		}
		if tabular {
			attrs = append(attrs, s.FontFeatures("tnum"))
		}
		ui.Text(textFn).Style(attrs...)
	})
}

func beginQueueDrag(view *state.SessionView, itemID string, idx int, startY float32) {
	view.QueueDragID = itemID
	view.QueueDragFrom = idx
	view.QueueDragTo = idx
	view.QueueDragStartY = startY
	view.QueueDragDeltaY = 0
	view.QueueDragging = false
}

func resetQueueDrag(view *state.SessionView) {
	view.QueueDragging = false
	view.QueueDragID = ""
	view.QueueDragDeltaY = 0
}
func queueItemPreview(q session.QueueItem, m locales.Messages) string {
	preview := cmp.Or(strings.TrimSpace(q.Preview), strings.TrimSpace(q.DisplayText))
	if preview == "" {
		clean, _ := nativeui.StripInterfaceValues(q.Text)
		preview = strings.TrimSpace(clean)
	}
	if nl := strings.IndexAny(preview, "\r\n"); nl >= 0 {
		preview = preview[:nl]
	}
	if preview == "" && len(q.Attachments) > 0 {
		return m.ChatQueueAttachmentsPreview(len(q.Attachments))
	}
	return preview
}
func queueRowDragOffset(view *state.SessionView, idx int, steered bool, rowH float32) float32 {
	if !view.QueueDragging || steered {
		return 0
	}
	if idx == view.QueueDragFrom {
		return view.QueueDragDeltaY
	}
	if view.QueueDragFrom < view.QueueDragTo && idx > view.QueueDragFrom && idx <= view.QueueDragTo {
		return -rowH
	}
	if view.QueueDragFrom > view.QueueDragTo && idx >= view.QueueDragTo && idx < view.QueueDragFrom {
		return rowH
	}
	return 0
}
func (a *view) buildQueueItemRow(
	view *state.SessionView,
	pc paneComposer,
	itemID string,
	pal ui.Reader[theme.Palette],
	readRed func() bool,
	readMsgs func() locales.Messages,
	dragRev *ui.Signal[int],
	bumpDrag func(),
) {
	const rowH float32 = 32
	snapMemo := ui.NewMemo(func() queueRowSnap {
		a.watchDomains(kit.DomainChat, kit.DomainComposer)
		steeredCount := countSteeredQueueItems(view.Queue)
		normalSortable := len(view.Queue)-steeredCount > 1
		for idx, q := range view.Queue {
			if q.ID == itemID {
				return queueRowSnap{
					exists:       true,
					steered:      q.Steered,
					sortable:     normalSortable && !q.Steered,
					running:      view.Cancel != nil,
					idx:          idx,
					steeredCount: steeredCount,
					preview:      queueItemPreview(q, readMsgs()),
					text:         q.Text,
				}
			}
		}
		return queueRowSnap{}
	})

	rowHovered := ui.NewSignal(false)
	draggingThis := func() bool {
		_ = dragRev.Get()
		return view.QueueDragging && view.QueueDragID == itemID
	}
	shiftAnim := anim.AnimateToOrJump(func() float32 {
		_ = dragRev.Get()
		sn := snapMemo.Get()
		if !sn.exists || (view.QueueDragging && view.QueueDragID == itemID) {
			return 0
		}
		return queueRowDragOffset(view, sn.idx, sn.steered, rowH)
	}, ui.Animation{Duration: 180 * time.Millisecond, Ease: anim.EasePlumeOut}, readRed)

	row := ui.Row().Key(pc.scoped("qitem-"+itemID)).Style(
		s.Width(s.Fill), s.Height(rowH), s.Padding(0, 2), s.Align(s.Center), s.Gap(8), theme.HoverOf(pal),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			if draggingThis() {
				return s.Of(s.Radius(cur.RSM), s.Background(cur.CardHover), s.ZIndex(2))
			}
			bg := s.Transparent
			if rowHovered.Get() {
				bg = cur.CardHover
			}
			return s.Of(s.Radius(cur.RSM), s.Background(bg))
		}),
		ui.LivePose(func() s.Transform {
			if draggingThis() {
				sn := snapMemo.Get()
				return s.Transform{Y: queueRowDragOffset(view, sn.idx, sn.steered, rowH)}
			}
			if y := shiftAnim.Get(); y != 0 {
				return s.Transform{Y: y}
			}
			return s.Transform{}
		}),
	).OnHover(rowHovered.Set)

	bindDrag := func(el ui.Element) { a.bindQueueRowDrag(el, view, itemID, snapMemo, rowH, bumpDrag) }
	row.Children(func() {
		ui.Show(func() bool { return snapMemo.Get().sortable && (rowHovered.Get() || draggingThis()) }, func() {
			gripHovered := ui.NewSignal(false)
			dragTip := func() string { return readMsgs().ChatQueueDragTooltip() }
			grip := ui.ButtonBase().Key(pc.scoped("qgrip-"+itemID)).Style(
				s.Width(14), s.Height(24), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorGrab),
			).Label(dragTip).Tooltip(dragTip).OnHover(gripHovered.Set)
			grip.Children(func() {
				ui.Icon(icons.GripVertical).Style(s.Width(12.5), s.Height(12.5), s.TextColor(func() s.Color {
					if gripHovered.Get() {
						return pal.Get().Ink
					}
					return pal.Get().IconMuted
				}))
			})
			bindDrag(grip)
		})
		ui.Show(func() bool { return snapMemo.Get().steered }, func() {
			buildQueuePillBadge(
				pc.scoped("qsteer-badge-"+itemID), pal, 2, 6,
				func(cur theme.Palette) s.Color { return cur.Accent.Alpha(0.14) },
				func() string { return readMsgs().QueueSteerBadge() },
				palAccent(pal), false,
			)
		})
		ui.Text(func() string { return snapMemo.Get().preview }).Style(
			s.FontSize(theme.FontBody), s.FontWeight(theme.WeightMedium),
			s.TextColor(palInk(pal)), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
		)
		a.buildQueueRowActions(view, pc, itemID, snapMemo, readMsgs, pal)
	})
	bindDrag(row)
}

func (a *view) bindQueueRowDrag(
	el ui.Element,
	view *state.SessionView,
	itemID string,
	snapMemo *ui.Memo[queueRowSnap],
	rowH float32,
	bumpDrag func(),
) {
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
		sn := snapMemo.Peek()
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 0 && sn.sortable {
				beginQueueDrag(view, itemID, sn.idx, ev.Window.Y)
			}
		case ui.PointerMove:
			if view.QueueDragID != itemID {
				return
			}
			if !sn.sortable || view.QueueDragFrom != sn.idx {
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
			minDelta, maxDelta := -float32(view.QueueDragFrom-sn.steeredCount)*rowH, float32(len(view.Queue)-1-view.QueueDragFrom)*rowH
			view.QueueDragDeltaY = min(max(rawDY, minDelta), maxDelta)
			view.QueueDragTo = min(max(view.QueueDragFrom+int(math.Round(float64(view.QueueDragDeltaY/rowH))), sn.steeredCount), len(view.Queue)-1)
			bumpDrag()
		case ui.PointerRelease:
			if view.QueueDragID != itemID {
				return
			}
			dragging, from, to := view.QueueDragging, view.QueueDragFrom, view.QueueDragTo
			resetQueueDrag(view)
			if dragging {
				bumpDrag()
				if from != to && from >= sn.steeredCount && from < len(view.Queue) && a.host.MoveQueueItem != nil {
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
		if sn := snapMemo.Peek(); sn.sortable && sn.idx > sn.steeredCount {
			moveBy(-1)
		}
	}).OnShortcut(0, ui.KeyDown, func() {
		if sn := snapMemo.Peek(); sn.sortable && sn.idx+1 < len(view.Queue) {
			moveBy(1)
		}
	})
	ui.OnCleanup(func() { clearDrag(false) })
}

func (a *view) buildQueueRowActions(
	view *state.SessionView,
	pc paneComposer,
	itemID string,
	snapMemo *ui.Memo[queueRowSnap],
	readMsgs func() locales.Messages,
	pal ui.Reader[theme.Palette],
) {
	runItem := func(fn func(*state.SessionView, string)) func() {
		return func() {
			if fn != nil {
				fn(view, itemID)
				a.Signals.Notify(kit.DomainChat, kit.DomainComposer)
			}
		}
	}
	pluginActsMemo := ui.NewMemoFunc(func() []stateplugins.QueueActionItem {
		a.watchDomains(kit.DomainPlugins)
		if a.RT == nil || a.RT.Plugins == nil {
			return nil
		}
		req := stateplugins.QueueActionReq{
			PaneID:    pc.cp.ID,
			SessionID: pc.sid(),
			ItemID:    itemID,
			ItemText:  snapMemo.Get().text,
			IsChild:   pc.cp.IsChild(),
		}
		return a.RT.Plugins.QueueActions(req, readMsgs())
	}, nil)

	hasPluginActs := ui.NewMemo(func() bool { return len(pluginActsMemo.Get()) > 0 })
	moreOpen := ui.NewSignal(false)
	var moreEl ui.Element
	p := pal.Peek()
	msgFn := func(f func(locales.Messages) string) func() string {
		return func() string { return f(readMsgs()) }
	}
	actionBtn := func(prefix string, icon *ui.SVG, label func(locales.Messages) string, danger bool, fn func(*state.SessionView, string)) {
		lbl := msgFn(label)
		a.queueIconButton(pc.scoped(prefix+itemID), icon, lbl, lbl, danger, runItem(fn))
	}

	ui.Row().Key(pc.scoped("qacts-"+itemID)).Style(s.NoShrink(true), s.Align(s.Center), s.Gap(2)).Children(func() {
		ui.Show(func() bool {
			sn := snapMemo.Get()
			return sn.running && !sn.steered && a.host.PromoteQueueItemToSteer != nil
		}, func() {
			actionBtn("qsteer-", icons.Zap, locales.Messages.QueuePromoteSteer, false, a.host.PromoteQueueItemToSteer)
		})
		a.queueIconButton(
			pc.scoped("qnow-"+itemID),
			icons.ArrowRight,
			msgFn(locales.Messages.ChatQueueSendNow),
			func() string {
				if snapMemo.Get().running {
					return readMsgs().ChatQueueSendNowBusyTooltip()
				}
				return readMsgs().ChatQueueSendNow()
			},
			false,
			runItem(a.host.SendQueueItemNow),
		)
		ui.Show(func() bool { return !hasPluginActs.Get() }, func() {
			actionBtn("qedit-", icons.Pencil, locales.Messages.ChatEditMessageLabel, false, a.host.EditQueueItem)
		})
		actionBtn("qdel-", icons.Trash2, locales.Messages.ChatQueueDeleteItem, true, a.host.RemoveQueueItem)
		ui.Show(hasPluginActs, func() {
			kit.IconButton(kit.IconButtonSpec{
				Key:      pc.scoped("qmore-" + itemID),
				Icon:     icons.MoreHorizontal,
				Label:    func() string { return "更多操作" },
				Tooltip:  func() string { return "更多操作" },
				Size:     26,
				IconSize: 14,
				Radius:   p.RSM,
				Ref:      &moreEl,
				OnClick:  func() { moreOpen.Set(!moreOpen.Peek()) },
			})
		})
	})

	ui.Show(hasPluginActs, func() {
		kit.Popover(kit.PopoverSpec{
			Key:       pc.scoped("qmore-pop-" + itemID),
			Open:      moreOpen.Get,
			Anchor:    moreEl,
			Placement: kit.PopoverTop,
			Align:     kit.PopoverAlignEnd,
			Width:     180,
			Role:      ui.RoleMenu,
			Label:     func() string { return "更多操作" },
			OnClose:   func() { moreOpen.Set(false) },
			Body: func(_ ui.Element) {
				kit.PopoverMenuItem(kit.PopoverMenuItemSpec{
					Key:   pc.scoped("qmore-edit-" + itemID),
					Icon:  icons.Pencil,
					Label: ui.Untrack(readMsgs).ChatEditMessageLabel(),
					OnClick: func() {
						moreOpen.Set(false)
						runItem(a.host.EditQueueItem)()
					},
				})
				for _, item := range ui.Untrack(pluginActsMemo.Get) {
					act := item
					kit.PopoverMenuItem(kit.PopoverMenuItemSpec{
						Key:      pc.scoped("qplug-" + itemID + "-" + act.Key),
						Icon:     act.Icon,
						Label:    act.Label,
						Disabled: act.Disabled,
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

func (a *view) queueIconButton(key string, icon *ui.SVG, label, tip func() string, danger bool, onClick func()) {
	tone := kit.IconToneGhost
	if danger {
		tone = kit.IconToneDangerHover
	}
	kit.IconButton(kit.IconButtonSpec{
		Key:      key,
		Icon:     icon,
		Label:    label,
		Tooltip:  tip,
		Size:     26,
		IconSize: 14,
		Radius:   theme.Peek().RSM,
		Tone:     tone,
		OnClick:  onClick,
	})
}
func queueHasDragTarget(view *state.SessionView) bool {
	return slices.ContainsFunc(view.Queue, func(it session.QueueItem) bool { return it.ID == view.QueueDragID && !it.Steered })
}
