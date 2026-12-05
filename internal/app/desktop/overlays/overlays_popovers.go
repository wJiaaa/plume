// overlays_popovers.go 渲染活动栏通知菜单、引用预览及各类危险确认弹窗（上下文弹层位于 overlays_context_popover.go）。
package overlays

import (
	"slices"
	"sort"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type NotificationEntry struct {
	SessionID string
	Title     string
	Status    string
	Color     ui.Color
	Priority  int
}

// isSessionVisibleOnScreen 判断会话是否正在主窗单屏、双分屏或独立会话窗中可见，避免对当前可见会话误报未读结果。
func (a *view) isSessionVisibleOnScreen(sid string) bool {
	if sid == "" {
		return false
	}
	if a.Bus.IsSessionVisible != nil && a.Bus.IsSessionVisible(sid) {
		return true
	}
	if a.CurrentID == sid {
		return true
	}
	if a.AgentRuntime.Plugins != nil {
		if sl := a.AgentRuntime.Plugins.ActiveStageLayout(); sl != nil {
			return slices.Contains(sl.VisibleSessionIDs(), sid)
		}
	}
	return !a.IsCompactWindow() && a.Panes.HasSession(sid)
}

func (a *view) notificationEntries(m locales.Messages, p theme.Palette) []NotificationEntry {
	var out []NotificationEntry
	for _, s := range a.Sessions {
		if s.Archived {
			continue
		}
		title := s.Title
		if title == "" {
			title = m.TrayNewSessionFallback()
		}
		visible := a.isSessionVisibleOnScreen(s.ID)
		switch {
		case a.Bus.HasPendingApprovalForSession != nil && a.Bus.HasPendingApprovalForSession(s.ID):
			out = append(out, NotificationEntry{SessionID: s.ID, Title: title, Status: m.NotifyStatusApproval(), Color: p.Warning, Priority: -1})
		case !visible && a.SessionActivity(s.ID) == state.ActivityFailed:
			out = append(out, NotificationEntry{SessionID: s.ID, Title: title, Status: m.NotifyStatusFailed(), Color: p.Danger, Priority: 0})
		case !visible && a.SessionActivity(s.ID) == state.ActivityDone:
			out = append(out, NotificationEntry{SessionID: s.ID, Title: title, Status: m.NotifyStatusDone(), Color: p.Ok, Priority: 1})
		case a.IsRunning(s.ID):
			out = append(out, NotificationEntry{SessionID: s.ID, Title: title, Status: m.NotifyStatusRunning(), Color: p.Accent, Priority: 2})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Priority < out[j].Priority })
	return out
}

func (a *view) unreadNotificationCount() int {
	n := 0
	for _, s := range a.Sessions {
		if s.Archived {
			continue
		}
		if a.Bus.HasPendingApprovalForSession != nil && a.Bus.HasPendingApprovalForSession(s.ID) {
			n++
			continue
		}
		if a.isSessionVisibleOnScreen(s.ID) {
			continue
		}
		if act := a.SessionActivity(s.ID); act == state.ActivityDone || act == state.ActivityFailed {
			n++
		}
	}
	return n
}

func (a *view) buildNotifyMenu(c *ui.Context, p theme.Palette) {
	if !a.NotifyMenuOpen {
		return
	}
	m := locales.In(c.Locale())
	entries := a.notificationEntries(m, p)
	rowRadius := kit.PopoverRowRadius(p)

	kit.Popover(c, p, kit.PopoverSpec{
		Key:          "notify-menu",
		AnchorHandle: a.NotifyBtnHandle,
		Placement:    kit.PopoverRight,
		Align:        kit.PopoverAlignStart,
		Width:        kit.PopoverWidthPanel,
		MaxHeight:    kit.PopoverMaxHeight,
		Role:         ui.RoleMenu,
		Label:        m.RailNotifications(),
		OnClose:      func() { a.NotifyMenuOpen = false },
		Body: func(_ ui.Element) {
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
				for _, item := range entries {
					e := item
					row := ui.ButtonBase(c.Key("notif-"+e.SessionID)).FillWidth().Padding(8, 8).Radius(rowRadius).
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
						a.NotifyMenuOpen = false
						a.Bus.OpenSession(e.SessionID)
					})
				}
			})
		},
	})
}

func (a *view) buildRevertConfirmDialog(c *ui.Context, p theme.Palette) {
	if a.RevertConfirm == nil {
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
			a.RevertConfirm = nil
			a.ClearConfirmTarget()
		},
		OnConfirm: func() {
			a.ClearConfirmTarget()
			if a.Bus.ConfirmRevertMessage != nil {
				a.Bus.ConfirmRevertMessage(c)
			}
		},
	})
}

// buildRetryConfirmDialog 对齐旧 Plume ResumeRow.tsx 的「重新生成这次回答？」确认框，避免误丢长回合工作。
func (a *view) buildRetryConfirmDialog(c *ui.Context, p theme.Palette) {
	if !a.RetryConfirm {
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
			a.RetryConfirm = false
			a.ClearConfirmTarget()
		},
		OnConfirm: func() {
			targetSID := a.TargetSessionID
			a.RetryConfirm = false
			a.ClearConfirmTarget()
			if targetSID != "" && a.Bus.RetryLastTurnFor != nil {
				a.Bus.RetryLastTurnFor(targetSID)
			} else if a.Bus.RetryLastTurn != nil {
				a.Bus.RetryLastTurn()
			}
		},
	})
}

// buildQuotePreviewPopover 对齐旧 Plume QuoteChip.tsx：点开引用签后弹出 6 行完整引文和来源说明。
func (a *view) buildQuotePreviewPopover(c *ui.Context, p theme.Palette) {
	cp := state.AnchorPane(a.App)
	draft := &a.ComposerDraftState
	if cp != nil && !a.IsLegacyPrimaryPane(cp) && cp.Composer.QuotePreviewID != "" {
		draft = &cp.Composer.ComposerDraftState
	}
	if draft.QuotePreviewID == "" {
		return
	}
	var current *state.DraftQuote
	for i := range draft.Quotes {
		if draft.Quotes[i].Id == draft.QuotePreviewID {
			current = &draft.Quotes[i]
			break
		}
	}
	if current == nil {
		draft.QuotePreviewID = ""
		a.ClearAnchorPane()
		return
	}
	m := locales.In(c.Locale())
	sourceLabel := m.QuoteSourceAssistant()
	if current.From == "user" {
		sourceLabel = m.QuoteSourceUser()
	}

	kit.Popover(c, p, kit.PopoverSpec{
		Key:          "quote-preview-popover",
		AnchorHandle: current.Handle,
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
			a.ClearAnchorPane()
		},
		Body: func(_ ui.Element) {
			ui.Column(c).FillWidth().Padding(10, 12).Gap(4).Children(func() {
				ui.Text(c, current.Text).FontSize(13).LineHeight(1.5).TextColor(p.Ink).MaxLines(6).Selectable()
				ui.Text(c, sourceLabel).FontSize(12).TextColor(p.InkFaint)
			})
		},
	})
}

func (a *view) buildArchivedClearDialog(c *ui.Context, p theme.Palette) {
	if !a.ArchivedClearConfirm {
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
		OnCancel:     func() { a.ArchivedClearConfirm = false },
		OnConfirm: func() {
			a.ArchivedClearConfirm = false
			a.Bus.DeleteAllArchivedSessions()
		},
	})
}
