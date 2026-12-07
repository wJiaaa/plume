// overlays_popovers.go 渲染活动栏通知菜单、引用预览及各类危险确认弹窗（上下文弹层位于 overlays_context_popover.go）。
package overlays

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type NotificationEntry struct {
	ID        string
	SessionID string
	Title     string
	Status    string
	Color     ui.Color
	Priority  int
	Unread    bool
	OnClick   func(c *ui.Context)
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
	for _, s := range a.Sessions {
		if s.Archived {
			continue
		}
		target, ok := a.resolveNotificationTarget(s)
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
		case a.host.HasPendingApprovalForSession != nil && a.host.HasPendingApprovalForSession(s.ID):
			cand = NotificationEntry{SessionID: target.ID, Title: title, Status: m.NotifyStatusApproval(), Color: p.Warning, Priority: -1, Unread: true}
			hasCand = true
		case !visible && a.SessionActivity(s.ID) == state.ActivityFailed:
			cand = NotificationEntry{SessionID: target.ID, Title: title, Status: m.NotifyStatusFailed(), Color: p.Danger, Priority: 0, Unread: true}
			hasCand = true
		case !visible && a.SessionActivity(s.ID) == state.ActivityDone:
			cand = NotificationEntry{SessionID: target.ID, Title: title, Status: m.NotifyStatusDone(), Color: p.Ok, Priority: 1, Unread: true}
			hasCand = true
		case a.IsRunning(s.ID):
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
			if col == (ui.Color{}) {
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
	for _, s := range a.Sessions {
		if s.Archived {
			continue
		}
		target, ok := a.resolveNotificationTarget(s)
		if !ok || seenSessions[target.ID] {
			continue
		}
		if a.host.HasPendingApprovalForSession != nil && a.host.HasPendingApprovalForSession(s.ID) {
			seenSessions[target.ID] = true
			continue
		}
		if a.isSessionVisibleOnScreen(target.ID) {
			continue
		}
		if act := a.SessionActivity(s.ID); act == state.ActivityDone || act == state.ActivityFailed {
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

func (a *view) buildNotifyMenu(c *ui.Context, p theme.Palette) {
	if !a.Overlays.NotifyMenuOpen {
		return
	}
	m := locales.In(c.Locale())
	entries := a.notificationEntries(m, p)
	rowRadius := kit.PopoverRowRadius(p)

	spec := kit.PopoverSpec{
		Key:          "notify-menu",
		AnchorHandle: a.Overlays.NotifyBtnHandle,
		Placement:    kit.PopoverTop,
		Align:        kit.PopoverAlignStart,
		Width:        kit.PopoverWidthPanel,
		MaxHeight:    kit.PopoverMaxHeight,
		Role:         ui.RoleMenu,
		Label:        m.RailNotifications(),
		OnClose: func() {
			a.Overlays.NotifyMenuOpen = false
			a.Overlays.NotifyClosedAt = c.Now()
		},
	}
	if !c.Resolve(a.Overlays.NotifyBtnHandle).Valid() {
		spec.AnchorHandle = ui.Handle{}
		spec.FromPoint = true
		spec.Point = ui.Point{X: 16, Y: kit.MainToolbarHeight + 8}
		spec.Placement = kit.PopoverBottom
	}
	spec.Body = func(_ ui.Element) {
		ui.Column(c).FillWidth().Gap(2).Children(func() {
			ui.Row(c).FillWidth().Padding(4, 8, 6, 8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, m.RailNotifications()).FontSize(12.5).FontWeight(500).TextColor(p.InkMuted)
				ui.Spacer(c)
				if len(entries) > 0 {
					ui.Text(c, m.NotifyItemCount(len(entries))).FontSize(11.5).TextColor(p.InkFaint)
				}
			})
			if len(entries) == 0 {
				kit.PopoverMenuEmpty(c, m.NotifyEmpty(), p)
				return
			}
			for idx, item := range entries {
				e := item
				rowKey := fmt.Sprintf("notif-%d-%s-%s", idx, e.ID, e.SessionID)
				row := ui.ButtonBase(c.Key(rowKey)).FillWidth().Padding(8, 8).Radius(rowRadius).
					Cursor(ui.CursorPointer).Role(ui.RoleMenuItem).Label(e.Title + " · " + e.Status)
				if row.Hovered() {
					row.Background(p.CardHover)
				}
				p.Hover(row).Children(func() {
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						kit.StatusDot(c, 7, e.Color, false)
						ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
							ui.Text(c, e.Title).FontSize(13).TextColor(p.Ink).SingleLine()
							ui.Text(c, e.Status).FontSize(11.5).TextColor(e.Color).SingleLine()
						})
						ui.Icon(c, icons.ArrowUpRight).Size(13, 13).TextColor(p.InkFaint).Shrink(0)
					})
				})
				row.OnClick(func() {
					a.Overlays.NotifyMenuOpen = false
					if e.OnClick != nil {
						e.OnClick(c)
						return
					}
					if e.SessionID != "" && a.host.OpenSession != nil {
						a.host.OpenSession(e.SessionID)
					}
				})
			}
		})
	}
	kit.Popover(c, p, spec)
}

func (a *view) buildRevertConfirmDialog(c *ui.Context, p theme.Palette) {
	if a.Overlays.RevertConfirm == nil {
		return
	}
	m := locales.In(c.Locale())
	kit.ConfirmDialog(c, p, kit.ConfirmDialogSpec{
		BackdropKey:  "revert-backdrop",
		DialogKey:    "revert-dialog",
		Width:        400,
		EstHeight:    168,
		Title:        m.RevertConfirmTitle(),
		Detail:       m.RevertConfirmDetail(),
		CancelKey:    "revert-cancel",
		ConfirmKey:   "revert-ok",
		ConfirmLabel: m.RevertConfirmButton(),
		ConfirmTone:  kit.DialogToneDanger,
		OnCancel: func() {
			a.Overlays.RevertConfirm = nil
			a.ClearConfirmTarget()
		},
		OnConfirm: func() {
			a.ClearConfirmTarget()
			if a.host.ConfirmRevertMessage != nil {
				a.host.ConfirmRevertMessage(c)
			}
		},
	})
}

// buildRetryConfirmDialog 对齐旧 Plume ResumeRow.tsx 的「重新生成这次回答？」确认框，避免误丢长回合工作。
func (a *view) buildRetryConfirmDialog(c *ui.Context, p theme.Palette) {
	if !a.Overlays.RetryConfirm {
		return
	}
	m := locales.In(c.Locale())
	kit.ConfirmDialog(c, p, kit.ConfirmDialogSpec{
		BackdropKey:  "retry-backdrop",
		DialogKey:    "retry-dialog",
		Width:        420,
		EstHeight:    190,
		Title:        m.RetryConfirmTitle(),
		Detail:       m.RetryConfirmDetail(),
		CancelKey:    "retry-cancel",
		ConfirmKey:   "retry-ok",
		ConfirmLabel: m.RetryConfirmButton(),
		ConfirmTone:  kit.DialogToneDanger,
		OnCancel: func() {
			a.Overlays.RetryConfirm = false
			a.ClearConfirmTarget()
		},
		OnConfirm: func() {
			targetSID := a.Overlays.TargetSessionID
			a.Overlays.RetryConfirm = false
			a.ClearConfirmTarget()
			if targetSID != "" && a.host.RetryLastTurnFor != nil {
				a.host.RetryLastTurnFor(targetSID)
			} else if a.host.RetryLastTurn != nil {
				a.host.RetryLastTurn()
			}
		},
	})
}

// buildQuotePreviewPopover 点开行内引文芯片后在其正上方弹出 6 行完整引文及右上角移除图标按钮。
func (a *view) buildQuotePreviewPopover(c *ui.Context, p theme.Palette) {
	cp := state.AnchorPane(a.App)
	draft := &a.Composer.ComposerDraftState
	if cp != nil && !a.IsLegacyPrimaryPane(cp) && cp.Composer.QuotePreviewID != "" {
		draft = &cp.Composer.ComposerDraftState
	}
	if draft.QuotePreviewID == "" {
		return
	}
	current, ok := draft.FindQuoteByID(draft.QuotePreviewID)
	if !ok {
		draft.QuotePreviewID = ""
		draft.QuoteChips.AnchorRect = ui.Rect{}
		a.ClearAnchorPane()
		return
	}
	anchorRect := draft.QuoteChipRect(current.Id)
	m := locales.In(c.Locale())
	kit.Popover(c, p, kit.PopoverSpec{
		Key:          "quote-preview-popover",
		AnchorHandle: current.Handle,
		AnchorRect:   anchorRect,
		ColumnHandle: state.AnchorPaneHandle(a.App),
		Placement:    kit.PopoverTop,
		Align:        kit.PopoverAlignStart,
		Width:        kit.PopoverWidthPanel,
		MaxHeight:    360,
		Surface:      kit.PopoverSurfacePanel,
		Role:         ui.RoleDialog,
		Label:        m.QuotePopoverLabel(),
		OnClose: func() {
			draft.QuotePreviewID = ""
			draft.QuoteChips.AnchorRect = ui.Rect{}
			draft.QuoteChips.Version++
			a.ClearAnchorPane()
		},
		Body: func(_ ui.Element) {
			ui.Row(c).FillWidth().Padding(8, 8, 8, 12).Gap(8).AlignItems(ui.Start).Children(func() {
				ui.Box(c).Grow(1).Shrink(1).MinWidth(0).Padding(1, 0).Children(func() {
					ui.Text(c, current.Text).FontSize(13).LineHeight(1.5).TextColor(p.Ink).MaxLines(6).Selectable()
				})
				rm := ui.ButtonBase(c.Key("quote-preview-rm")).Size(22, 22).Radius(p.RXS).
					Center().Shrink(0).Cursor(ui.CursorPointer).Label(m.ChatRemoveQuote()).Tooltip(m.ChatRemoveQuote())
				p.Hover(rm)
				rmFg := p.InkFaint
				if rm.Hovered() {
					rm.Background(p.CardHover)
					rmFg = p.Ink
				}
				rm.Children(func() {
					ui.Icon(c, icons.Close).Size(12, 12).TextColor(rmFg)
				})
				rm.OnClick(func() {
					draft.RemoveQuoteByID(current.Id)
					a.ClearAnchorPane()
				})
			})
		},
	})
}

func (a *view) buildArchivedClearDialog(c *ui.Context, p theme.Palette) {
	if !a.Settings.ArchivedClearConfirm {
		return
	}
	m := locales.In(c.Locale())
	kit.ConfirmDialog(c, p, kit.ConfirmDialogSpec{
		BackdropKey:  "arch-clear-backdrop",
		DialogKey:    "arch-clear-dialog",
		Width:        400,
		EstHeight:    168,
		Title:        m.ArchivedClearConfirmTitle(),
		Detail:       m.ArchivedClearConfirmDetail(),
		CancelKey:    "arch-clear-cancel",
		ConfirmKey:   "arch-clear-ok",
		ConfirmLabel: m.ArchivedClearConfirmButton(),
		ConfirmTone:  kit.DialogToneDanger,
		OnCancel:     func() { a.Settings.ArchivedClearConfirm = false },
		OnConfirm: func() {
			a.Settings.ArchivedClearConfirm = false
			a.host.DeleteAllArchivedSessions()
		},
	})
}
