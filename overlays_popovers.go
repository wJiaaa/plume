// overlays_popovers.go 渲染活动栏通知菜单、上下文用量弹层、引用预览及各类危险确认弹窗。
package main

import (
	"fmt"
	"math"
	"sort"

	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
)

type notificationEntry struct {
	sessionID string
	title     string
	status    string
	color     ui.Color
	priority  int
}

func (a *app) notificationEntries(m locales.Messages, p palette) []notificationEntry {
	var out []notificationEntry
	for _, s := range a.sessions {
		if s.Archived {
			continue
		}
		title := s.Title
		if title == "" {
			title = m.TrayNewSessionFallback()
		}
		switch {
		case a.hasPendingApprovalForSession(s.ID):
			out = append(out, notificationEntry{sessionID: s.ID, title: title, status: m.NotifyStatusApproval(), color: p.warning, priority: -1})
		case a.sessionActivity(s.ID) == activityFailed:
			out = append(out, notificationEntry{sessionID: s.ID, title: title, status: m.NotifyStatusFailed(), color: p.danger, priority: 0})
		case a.sessionActivity(s.ID) == activityDone:
			out = append(out, notificationEntry{sessionID: s.ID, title: title, status: m.NotifyStatusDone(), color: p.ok, priority: 1})
		case a.isRunning(s.ID):
			out = append(out, notificationEntry{sessionID: s.ID, title: title, status: m.NotifyStatusRunning(), color: p.accent, priority: 2})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].priority < out[j].priority })
	return out
}

func (a *app) unreadNotificationCount() int {
	n := 0
	for _, s := range a.sessions {
		if s.Archived {
			continue
		}
		if a.hasPendingApprovalForSession(s.ID) {
			n++
			continue
		}
		if act := a.sessionActivity(s.ID); act == activityDone || act == activityFailed {
			n++
		}
	}
	return n
}

func (a *app) buildNotifyMenu(c *ui.Context, p palette) {
	if !a.notifyMenuOpen {
		return
	}
	m := locales.In(c.Locale())
	entries := a.notificationEntries(m, p)
	rowRadius := popoverRowRadius(p)

	a.buildPopover(c, p, popoverSpec{
		key:          "notify-menu",
		anchorHandle: a.notifyBtnHandle,
		placement:    popoverRight,
		align:        popoverAlignStart,
		width:        popoverWidthPanel,
		maxHeight:    popoverMaxHeight,
		role:         ui.RoleMenu,
		label:        m.RailNotifications(),
		onClose:      func() { a.notifyMenuOpen = false },
		body: func(_ ui.Element) {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				ui.Row(c).FillWidth().Padding(4, 8, 6, 8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, m.RailNotifications()).FontSize(12.5).FontWeight(500).TextColor(p.inkMuted)
					ui.Spacer(c)
					if len(entries) > 0 {
						ui.Text(c, m.NotifyItemCount(len(entries))).FontSize(11.5).TextColor(p.inkFaint)
					}
				})
				if len(entries) == 0 {
					popoverMenuEmpty(c, m.NotifyEmpty(), p)
					return
				}
				for _, item := range entries {
					e := item
					row := ui.ButtonBase(c.Key("notif-"+e.sessionID)).FillWidth().Padding(8, 8).Radius(rowRadius).
						Cursor(ui.CursorPointer).Role(ui.RoleMenuItem).Label(e.title + " · " + e.status)
					if row.Hovered() {
						row.Background(p.cardHover)
					}
					p.hover(row).Children(func() {
						ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
							statusDot(c, 7, e.color, false)
							ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
								ui.Text(c, e.title).FontSize(13).TextColor(p.ink).SingleLine()
								ui.Text(c, e.status).FontSize(11.5).TextColor(e.color).SingleLine()
							})
							ui.Icon(c, iconArrowUpRight).Size(13, 13).TextColor(p.inkFaint).Shrink(0)
						})
					})
					row.OnClick(func() {
						a.notifyMenuOpen = false
						a.openSession(e.sessionID)
					})
				}
			})
		},
	})
}

func (a *app) buildContextPopover(c *ui.Context, p palette) {
	if !a.contextMenuOpen {
		return
	}
	info, ok := a.currentContextUsage()
	if !ok {
		a.contextMenuOpen = false
		return
	}
	m := locales.In(c.Locale())

	pct := int(math.Round(min(max(info.ratio, 0), 1) * 100))
	barCol := p.accent
	if info.ratio >= 0.80 {
		barCol = p.danger
	}
	remaining := max(0, info.windowTotal-info.usedTokens)
	ratioPct := float32(min(max(info.ratio, 0), 1) * 100)

	a.buildPopover(c, p, popoverSpec{
		key:          "context-popover",
		anchorHandle: a.contextBtnHandle,
		columnHandle: a.chatPaneHandle,
		placement:    popoverTop,
		align:        popoverAlignCenter,
		width:        popoverWidthPanel,
		surface:      popoverSurfacePanel,
		role:         ui.RoleDialog,
		label:        m.ContextMenuLabel(),
		onClose:      func() { a.contextMenuOpen = false },
		body: func(_ ui.Element) {
			ui.Column(c).FillWidth().Padding(14).Gap(10).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
					ui.Text(c, m.ContextWindowTitle()).FontSize(13).FontWeight(500).TextColor(p.ink)
					ui.Spacer(c)
					ui.Text(c, m.ContextUsedPercent(pct)).FontSize(12.5).FontWeight(500).TextColor(barCol).FontFeatures("tnum")
				})
				// 进度条
				ui.Box(c).FillWidth().Height(6).Radius(3).Background(p.ink.Alpha(0.10)).Clip().Children(func() {
					ui.Box(c).WidthPercent(ratioPct).Height(6).Radius(3).Background(barCol)
				})
				ui.Text(c, fmt.Sprintf("%s / %s tokens", formatTokens(info.usedTokens), formatTokens(info.windowTotal))).
					FontSize(12).TextColor(p.inkMuted).FontFeatures("tnum")
				ui.Column(c).FillWidth().Gap(4).Padding(4, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft).Children(func() {
					ctxRow := func(k, v string) {
						ui.Row(c).FillWidth().Children(func() {
							ui.Text(c, k).FontSize(12).TextColor(p.inkFaint)
							ui.Spacer(c)
							ui.Text(c, v).FontSize(12).TextColor(p.inkMuted).FontFeatures("tnum")
						})
					}
					ctxRow(m.ContextInput(), formatTokens(info.input))
					ctxRow(m.ContextOutput(), formatTokens(info.output))
					if info.cacheRead > 0 || info.cacheWrite > 0 {
						ctxRow(m.ContextCacheReadWrite(), fmt.Sprintf("%s / %s", formatTokens(info.cacheRead), formatTokens(info.cacheWrite)))
					}
					ctxRow(m.ContextRemaining(), formatTokens(remaining))
				})
				if info.ratio >= 0.80 {
					ui.Text(c, m.ContextNearLimit()).FontSize(11.5).TextColor(p.danger)
				}
			})
		},
	})
}

func (a *app) buildRevertConfirmDialog(c *ui.Context, p palette) {
	if a.revertConfirm == nil {
		return
	}
	m := locales.In(c.Locale())
	a.buildConfirmDialog(c, p, confirmDialogSpec{
		backdropKey:  "revert-backdrop",
		dialogKey:    "revert-dialog",
		width:        400,
		estHeight:    168,
		title:        m.RevertConfirmTitle(),
		detail:       m.RevertConfirmDetail(),
		cancelKey:    "revert-cancel",
		confirmKey:   "revert-ok",
		confirmLabel: m.RevertConfirmButton(),
		confirmTone:  dialogToneDanger,
		onCancel:     func() { a.revertConfirm = nil },
		onConfirm:    func() { a.confirmRevertMessage(c) },
	})
}

// buildRetryConfirmDialog 对齐旧 Plume ResumeRow.tsx 的「重新生成这次回答？」确认框，避免误丢长回合工作。
func (a *app) buildRetryConfirmDialog(c *ui.Context, p palette) {
	if !a.retryConfirm {
		return
	}
	m := locales.In(c.Locale())
	a.buildConfirmDialog(c, p, confirmDialogSpec{
		backdropKey:  "retry-backdrop",
		dialogKey:    "retry-dialog",
		width:        420,
		estHeight:    190,
		title:        m.RetryConfirmTitle(),
		detail:       m.RetryConfirmDetail(),
		cancelKey:    "retry-cancel",
		confirmKey:   "retry-ok",
		confirmLabel: m.RetryConfirmButton(),
		confirmTone:  dialogToneDanger,
		onCancel:     func() { a.retryConfirm = false },
		onConfirm: func() {
			a.retryConfirm = false
			a.retryLastTurn()
		},
	})
}

// buildQuotePreviewPopover 对齐旧 Plume QuoteChip.tsx：点开引用签后弹出 6 行完整引文和来源说明。
func (a *app) buildQuotePreviewPopover(c *ui.Context, p palette) {
	if a.quotePreviewID == "" {
		return
	}
	var current *draftQuote
	for i := range a.quotes {
		if a.quotes[i].id == a.quotePreviewID {
			current = &a.quotes[i]
			break
		}
	}
	if current == nil {
		a.quotePreviewID = ""
		return
	}
	m := locales.In(c.Locale())
	sourceLabel := m.QuoteSourceAssistant()
	if current.from == "user" {
		sourceLabel = m.QuoteSourceUser()
	}

	a.buildPopover(c, p, popoverSpec{
		key:          "quote-preview-popover",
		anchorHandle: current.handle,
		columnHandle: a.chatPaneHandle,
		placement:    popoverTop,
		align:        popoverAlignStart,
		width:        popoverWidthPanel,
		maxHeight:    360,
		surface:      popoverSurfacePanel,
		role:         ui.RoleDialog,
		label:        m.QuotePopoverLabel(),
		onClose:      func() { a.quotePreviewID = "" },
		body: func(_ ui.Element) {
			ui.Column(c).FillWidth().Padding(10, 12).Gap(4).Children(func() {
				ui.Text(c, current.text).FontSize(13).LineHeight(1.5).TextColor(p.ink).MaxLines(6).Selectable()
				ui.Text(c, sourceLabel).FontSize(12).TextColor(p.inkFaint)
			})
		},
	})
}

func (a *app) buildArchivedClearDialog(c *ui.Context, p palette) {
	if !a.archivedClearConfirm {
		return
	}
	m := locales.In(c.Locale())
	a.buildConfirmDialog(c, p, confirmDialogSpec{
		backdropKey:  "arch-clear-backdrop",
		dialogKey:    "arch-clear-dialog",
		width:        400,
		estHeight:    168,
		title:        m.ArchivedClearConfirmTitle(),
		detail:       m.ArchivedClearConfirmDetail(),
		cancelKey:    "arch-clear-cancel",
		confirmKey:   "arch-clear-ok",
		confirmLabel: m.ArchivedClearConfirmButton(),
		confirmTone:  dialogToneDanger,
		onCancel:     func() { a.archivedClearConfirm = false },
		onConfirm: func() {
			a.archivedClearConfirm = false
			a.deleteAllArchivedSessions()
		},
	})
}
