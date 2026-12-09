// overlays_popovers.go 渲染活动栏通知菜单、引用预览及各类危险确认弹窗（上下文弹层位于 overlays_context_popover.go）。
package overlays

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// NotificationEntry 描述活动栏通知菜单中的单条状态或提醒项。
type NotificationEntry struct {
	ID        string
	SessionID string
	Title     string
	Status    string
	Color     s.Color
	Priority  int
	Unread    bool
	OnClick   func()
}

// isSessionVisibleOnScreen 判断会话是否正在主窗单屏、双分屏或独立会话窗中可见，避免对当前可见会话误报未读结果。
func (a *view) isSessionVisibleOnScreen(sid string) bool {
	if sid == "" {
		return false
	}
	if a.host.IsSessionVisible != nil && a.host.IsSessionVisible(sid) {
		return true
	}
	if a.CurrentID == sid {
		return true
	}
	if a.RT != nil && a.RT.Plugins != nil {
		if sl := a.RT.Plugins.ActiveStageLayout(); sl != nil {
			return slices.Contains(sl.VisibleSessionIDs(), sid)
		}
	}
	return !a.IsCompactWindow() && a.Composer.Panes.HasSession(sid)
}

func (a *view) notificationEntries(m locales.Messages, p theme.Palette) []NotificationEntry {
	var out []NotificationEntry
	bySession := map[string]int{}
	for _, sess := range a.Sessions {
		if sess.Archived {
			continue
		}
		target, ok := a.resolveNotificationTarget(sess)
		if !ok {
			continue
		}
		title := target.Title
		if title == "" {
			title = m.TrayNewSessionFallback()
		}
		visible := a.isSessionVisibleOnScreen(target.ID)
		var cand NotificationEntry
		hasCand := false
		switch {
		case a.host.HasPendingApprovalForSession != nil && a.host.HasPendingApprovalForSession(sess.ID):
			cand = NotificationEntry{SessionID: target.ID, Title: title, Status: m.NotifyStatusApproval(), Color: p.Warning, Priority: -1, Unread: true}
			hasCand = true
		case !visible && a.SessionActivity(sess.ID) == state.ActivityFailed:
			cand = NotificationEntry{SessionID: target.ID, Title: title, Status: m.NotifyStatusFailed(), Color: p.Danger, Priority: 0, Unread: true}
			hasCand = true
		case !visible && a.SessionActivity(sess.ID) == state.ActivityDone:
			cand = NotificationEntry{SessionID: target.ID, Title: title, Status: m.NotifyStatusDone(), Color: p.Ok, Priority: 1, Unread: true}
			hasCand = true
		case a.IsRunning(sess.ID):
			cand = NotificationEntry{SessionID: target.ID, Title: title, Status: m.NotifyStatusRunning(), Color: p.Accent, Priority: 2}
			hasCand = true
		}
		if !hasCand {
			continue
		}
		if idx, exists := bySession[target.ID]; exists {
			if cand.Priority < out[idx].Priority {
				out[idx] = cand
			}
		} else {
			bySession[target.ID] = len(out)
			out = append(out, cand)
		}
	}
	if a.RT != nil && a.RT.Plugins != nil {
		for _, item := range a.RT.Plugins.NotificationItems(p, m) {
			targetSID := strings.TrimSpace(item.SessionID)
			if targetSID != "" {
				if sum, ok := a.FindSession(targetSID); ok && isHiddenSubsessionSummary(sum) {
					if parent, ok := a.resolveNotificationTarget(sum); ok {
						targetSID = parent.ID
					} else if item.OnClick == nil {
						targetSID = ""
					}
				}
			}
			col := item.Color
			if !col.IsSet() {
				col = p.Accent
			}
			out = append(out, NotificationEntry{
				ID:        item.ID,
				SessionID: targetSID,
				Title:     item.Title,
				Status:    item.Status,
				Color:     col,
				Priority:  item.Priority,
				Unread:    item.Unread,
				OnClick:   item.OnClick,
			})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Priority < out[j].Priority })
	return out
}

func (a *view) unreadNotificationCount() int {
	seenSessions := map[string]bool{}
	for _, sess := range a.Sessions {
		if sess.Archived {
			continue
		}
		target, ok := a.resolveNotificationTarget(sess)
		if !ok || seenSessions[target.ID] {
			continue
		}
		if a.host.HasPendingApprovalForSession != nil && a.host.HasPendingApprovalForSession(sess.ID) {
			seenSessions[target.ID] = true
			continue
		}
		if a.isSessionVisibleOnScreen(target.ID) {
			continue
		}
		if act := a.SessionActivity(sess.ID); act == state.ActivityDone || act == state.ActivityFailed {
			seenSessions[target.ID] = true
		}
	}
	n := len(seenSessions)
	if a.RT != nil && a.RT.Plugins != nil {
		loc := ""
		if a.Host.ChosenLocale != nil {
			loc = a.Host.ChosenLocale()
		}
		seenPlugin := map[string]bool{}
		for i, item := range a.RT.Plugins.NotificationItems(theme.Palette{}, locales.In(loc)) {
			if !item.Unread {
				continue
			}
			key := item.ID
			if key == "" {
				key = fmt.Sprintf("idx:%d", i)
			}
			if !seenPlugin[key] {
				seenPlugin[key] = true
				n++
			}
		}
	}
	return n
}

func (a *view) buildNotifyMenu(p theme.Palette) {
	kit.PopoverHost(p, func() bool {
		a.Signals.Watch(kit.DomainOverlays)
		return a.Overlays.NotifyMenuOpen
	}, kit.PopoverHostOptions{}, func() {
		c := ui.Current()
		m := locales.In(c.Locale())
		entries := a.notificationEntries(m, p)
		rowRadius := kit.PopoverRowRadius(p)

		spec := kit.PopoverSpec{
			Key:       "notify-menu",
			Anchor:    a.Overlays.NotifyBtnHandle,
			Placement: kit.PopoverTop,
			Align:     kit.PopoverAlignStart,
			Width:     kit.PopoverWidthPanel,
			MaxHeight: kit.PopoverMaxHeight,
			Role:      ui.RoleMenu,
			Label:     m.RailNotifications(),
			OnClose: func() {
				a.Overlays.NotifyMenuOpen = false
				a.Overlays.NotifyClosedAt = c.Now()
				a.Signals.Notify(kit.DomainOverlays)
			},
		}
		if !a.Overlays.NotifyBtnHandle.Valid() {
			spec.Anchor = ui.Element{}
			spec.FromPoint = true
			spec.Point = ui.Point{X: 16, Y: kit.MainToolbarHeight + 8}
			spec.Placement = kit.PopoverBottom
		}
		spec.Body = func(_ ui.Element) {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Padding(4, 8, 6, 8), s.Align(s.Center)).Children(func() {
					ui.Text(m.RailNotifications()).Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(p.InkMuted))
					ui.Spacer()
					if len(entries) > 0 {
						ui.Text(m.NotifyItemCount(len(entries))).Style(s.FontSize(11.5), s.TextColor(p.InkFaint))
					}
				})
				if len(entries) == 0 {
					kit.PopoverMenuEmpty(m.NotifyEmpty(), p)
					return
				}
				for idx, item := range entries {
					e := item
					rowKey := fmt.Sprintf("notif-%d-%s-%s", idx, e.ID, e.SessionID)
					row := ui.ButtonBase().Key(rowKey).Style(
						s.Width(s.Fill), s.Padding(8, 8), s.Radius(rowRadius),
						s.Cursor(s.CursorPointer), s.Hover(s.Background(p.CardHover)),
					).Role(ui.RoleMenuItem).Label(e.Title + " · " + e.Status)
					p.Hover(row).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
							kit.StatusDot(7, e.Color, false)
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
								ui.Text(e.Title).Style(s.FontSize(13), s.TextColor(p.Ink), s.SingleLine(true))
								ui.Text(e.Status).Style(s.FontSize(11.5), s.TextColor(e.Color), s.SingleLine(true))
							})
							ui.Icon(icons.ArrowUpRight).Style(s.Width(13), s.Height(13), s.TextColor(p.InkFaint), s.NoShrink(true))
						})
					})
					row.OnClick(func() {
						a.Overlays.NotifyMenuOpen = false
						a.Signals.Notify(kit.DomainOverlays)
						if e.OnClick != nil {
							e.OnClick()
							return
						}
						if e.SessionID != "" && a.host.OpenSession != nil {
							a.host.OpenSession(e.SessionID)
						}
					})
				}
			})
		}
		kit.Popover(p, spec)
	})
}

func (a *view) buildRevertConfirmDialog(p theme.Palette) {
	if a.Overlays.RevertConfirm == nil {
		return
	}
	m := locales.In(ui.Current().Locale())
	kit.ConfirmDialog(p, kit.ConfirmDialogSpec{
		BackdropKey: "revert-backdrop", DialogKey: "revert-dialog", Width: 400, EstHeight: 168,
		Title: m.RevertConfirmTitle(), Detail: m.RevertConfirmDetail(),
		CancelKey: "revert-cancel", ConfirmKey: "revert-ok", ConfirmLabel: m.RevertConfirmButton(), ConfirmTone: kit.DialogToneDanger,
		OnCancel: func() { a.Overlays.RevertConfirm = nil; a.ClearConfirmTarget(); a.Signals.Notify(kit.DomainOverlays) },
		OnConfirm: func() {
			a.ClearConfirmTarget()
			a.Signals.Notify(kit.DomainOverlays)
			if a.host.ConfirmRevertMessage != nil {
				a.host.ConfirmRevertMessage()
			}
		},
	})
}

// buildRetryConfirmDialog 对齐旧 Plume ResumeRow.tsx 的「重新生成这次回答？」确认框，避免误丢长回合工作。
func (a *view) buildRetryConfirmDialog(p theme.Palette) {
	if !a.Overlays.RetryConfirm {
		return
	}
	m := locales.In(ui.Current().Locale())
	kit.ConfirmDialog(p, kit.ConfirmDialogSpec{
		BackdropKey: "retry-backdrop", DialogKey: "retry-dialog", Width: 420, EstHeight: 190,
		Title: m.RetryConfirmTitle(), Detail: m.RetryConfirmDetail(),
		CancelKey: "retry-cancel", ConfirmKey: "retry-ok", ConfirmLabel: m.RetryConfirmButton(), ConfirmTone: kit.DialogToneDanger,
		OnCancel: func() { a.Overlays.RetryConfirm = false; a.ClearConfirmTarget(); a.Signals.Notify(kit.DomainOverlays) },
		OnConfirm: func() {
			targetSID := a.Overlays.TargetSessionID
			a.Overlays.RetryConfirm = false
			a.ClearConfirmTarget()
			a.Signals.Notify(kit.DomainOverlays)
			if targetSID != "" && a.host.RetryLastTurnFor != nil {
				a.host.RetryLastTurnFor(targetSID)
			} else if a.host.RetryLastTurn != nil {
				a.host.RetryLastTurn()
			}
		},
	})
}

// buildQuotePreviewPopover 点开行内引文芯片后在其正上方弹出 6 行完整引文及右上角移除图标按钮。
func (a *view) buildQuotePreviewPopover(p theme.Palette) {
	kit.PopoverHostKeyed(p, func() string {
		a.Signals.Watch(kit.DomainOverlays)
		a.Signals.Watch(kit.DomainComposer)
		cp := state.AnchorPane(a.App)
		if cp != nil && !a.IsLegacyPrimaryPane(cp) && cp.Composer.QuotePreviewID != "" {
			return cp.Composer.QuotePreviewID
		}
		return a.Composer.QuotePreviewID
	}, kit.PopoverHostOptions{}, func(quoteID string) {
		cp := state.AnchorPane(a.App)
		draft := &a.Composer.ComposerDraftState
		if cp != nil && !a.IsLegacyPrimaryPane(cp) && cp.Composer.QuotePreviewID != "" {
			draft = &cp.Composer.ComposerDraftState
		}
		current, ok := draft.FindQuoteByID(quoteID)
		if !ok {
			draft.QuotePreviewID = ""
			draft.QuoteChips.AnchorRect = ui.Rect{}
			a.ClearAnchorPane()
			return
		}
		anchorRect := draft.QuoteChipRect(current.Id)
		m := locales.In(ui.Current().Locale())
		kit.Popover(p, kit.PopoverSpec{
			Key:        "quote-preview-popover",
			Anchor:     current.Handle,
			AnchorRect: anchorRect,
			Column:     state.AnchorPaneHandle(a.App),
			Placement:  kit.PopoverTop,
			Align:      kit.PopoverAlignStart,
			Width:      kit.PopoverWidthPanel,
			MaxHeight:  360,
			Surface:    kit.PopoverSurfacePanel,
			Role:       ui.RoleDialog,
			Label:      m.QuotePopoverLabel(),
			OnClose: func() {
				draft.QuotePreviewID = ""
				draft.QuoteChips.AnchorRect = ui.Rect{}
				draft.QuoteChips.Version++
				a.ClearAnchorPane()
				a.Signals.Notify(kit.DomainOverlays, kit.DomainComposer)
			},
			Body: func(_ ui.Element) {
				ui.Row().Style(s.Width(s.Fill), s.Padding(8, 8, 8, 12), s.Gap(8), s.Align(s.Start)).Children(func() {
					ui.Box().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Padding(1, 0)).Children(func() {
						ui.Text(current.Text).Style(
							s.FontSize(13), s.LineHeight(1.5), s.TextColor(p.Ink), s.MaxLines(6),
						).Selectable()
					})
					rm := ui.ButtonBase().Key("quote-preview-rm").Style(
						s.Width(22), s.Height(22), s.Radius(p.RXS),
						s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
						s.Cursor(s.CursorPointer), s.TextColor(p.InkFaint),
						s.Hover(s.Background(p.CardHover), s.TextColor(p.Ink)),
					).Group().Label(m.ChatRemoveQuote())
					p.Hover(rm)
					theme.AttachTooltip(rm, m.ChatRemoveQuote(), theme.TooltipTop)
					rm.Children(func() {
						kit.AnimatedIconGroup("quote-preview-rm-ic", icons.Close, 12, s.Color{}, a.ReduceMotion() || p.Reduced)
					})
					rm.OnClick(func() {
						draft.RemoveQuoteByID(current.Id)
						a.ClearAnchorPane()
						a.Signals.Notify(kit.DomainOverlays, kit.DomainComposer)
					})
				})
			},
		})
	})
}

func (a *view) buildArchivedClearDialog(p theme.Palette) {
	if !a.Settings.ArchivedClearConfirm {
		return
	}
	m := locales.In(ui.Current().Locale())
	kit.ConfirmDialog(p, kit.ConfirmDialogSpec{
		BackdropKey: "arch-clear-backdrop", DialogKey: "arch-clear-dialog", Width: 400, EstHeight: 168,
		Title: m.ArchivedClearConfirmTitle(), Detail: m.ArchivedClearConfirmDetail(),
		CancelKey: "arch-clear-cancel", ConfirmKey: "arch-clear-ok", ConfirmLabel: m.ArchivedClearConfirmButton(), ConfirmTone: kit.DialogToneDanger,
		OnCancel: func() {
			a.Settings.ArchivedClearConfirm = false
			a.Signals.Notify(kit.DomainOverlays, kit.DomainSettings)
		},
		OnConfirm: func() {
			a.Settings.ArchivedClearConfirm = false
			a.Signals.Notify(kit.DomainOverlays, kit.DomainSettings)
			if a.host.DeleteAllArchivedSessions != nil {
				a.host.DeleteAllArchivedSessions()
			}
		},
	})
}
