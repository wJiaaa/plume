// 全局轻量浮层与确认弹窗：通知铃菜单、上下文用量弹层、引文预览及撤回/重试/清空确认框。
package main

import (
	"fmt"
	"math"
	"sort"

	"github.com/egoist/mygo/ui"
)

type notificationEntry struct {
	sessionID string
	title     string
	status    string
	color     ui.Color
	priority  int
}

func (a *app) notificationEntries(p palette) []notificationEntry {
	var out []notificationEntry
	for _, s := range a.sessions {
		if s.Archived {
			continue
		}
		title := s.Title
		if title == "" {
			title = "新会话"
		}
		switch {
		case a.sessionActivity(s.ID) == activityFailed:
			out = append(out, notificationEntry{sessionID: s.ID, title: title, status: "执行失败", color: p.danger, priority: 0})
		case a.sessionActivity(s.ID) == activityDone:
			out = append(out, notificationEntry{sessionID: s.ID, title: title, status: "已完成", color: p.ok, priority: 1})
		case a.isRunning(s.ID):
			out = append(out, notificationEntry{sessionID: s.ID, title: title, status: "正在运行", color: p.accent, priority: 2})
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
	entries := a.notificationEntries(p)
	rowRadius := popoverRowRadius(p)

	a.buildPopover(c, p, popoverSpec{
		key:          "notify-menu",
		anchorHandle: a.notifyBtnHandle,
		placement:    popoverRight,
		align:        popoverAlignStart,
		width:        popoverWidthPanel,
		maxHeight:    popoverMaxHeight,
		role:         ui.RoleMenu,
		label:        "通知",
		onClose:      func() { a.notifyMenuOpen = false },
		body: func(_ ui.Element) {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				ui.Row(c).FillWidth().Padding(4, 8, 6, 8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "通知").FontSize(12.5).FontWeight(500).TextColor(p.inkMuted)
					ui.Spacer(c)
					if len(entries) > 0 {
						ui.Text(c, fmt.Sprintf("%d 项", len(entries))).FontSize(11.5).TextColor(p.inkFaint)
					}
				})
				if len(entries) == 0 {
					popoverMenuEmpty(c, "暂无待查看通知", p)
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
		label:        "上下文窗口用量",
		onClose:      func() { a.contextMenuOpen = false },
		body: func(_ ui.Element) {
			ui.Column(c).FillWidth().Padding(14).Gap(10).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
					ui.Text(c, "上下文窗口").FontSize(13).FontWeight(500).TextColor(p.ink)
					ui.Spacer(c)
					ui.Text(c, fmt.Sprintf("已用 %d%%", pct)).FontSize(12.5).FontWeight(500).TextColor(barCol).FontFeatures("tnum")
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
					ctxRow("输入", formatTokens(info.input))
					ctxRow("输出", formatTokens(info.output))
					if info.cacheRead > 0 || info.cacheWrite > 0 {
						ctxRow("缓存读取 / 写入", fmt.Sprintf("%s / %s", formatTokens(info.cacheRead), formatTokens(info.cacheWrite)))
					}
					ctxRow("剩余空间", formatTokens(remaining))
				})
				if info.ratio >= 0.80 {
					ui.Text(c, "已接近上下文窗口上限，建议开新对话继续。").FontSize(11.5).TextColor(p.danger)
				}
			})
		},
	})
}

func (a *app) buildRevertConfirmDialog(c *ui.Context, p palette) {
	if a.revertConfirm == nil {
		return
	}
	a.buildConfirmDialog(c, p, confirmDialogSpec{
		backdropKey:  "revert-backdrop",
		dialogKey:    "revert-dialog",
		width:        400,
		estHeight:    168,
		title:        "撤销这轮对话？",
		detail:       "撤销此消息将同时清除该消息之后的所有回复与操作记录。",
		cancelKey:    "revert-cancel",
		confirmKey:   "revert-ok",
		confirmLabel: "撤销",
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
	a.buildConfirmDialog(c, p, confirmDialogSpec{
		backdropKey:  "retry-backdrop",
		dialogKey:    "retry-dialog",
		width:        420,
		estHeight:    190,
		title:        "重新生成这次回答？",
		detail:       "这会丢掉本轮已经做过的工作——读过的文件、跑过的命令、写到一半的回答——并从你最后一条消息重新开始，重新消耗一次 token。\n想保留这些、只把没做完的做完，请选「继续」。",
		cancelKey:    "retry-cancel",
		confirmKey:   "retry-ok",
		confirmLabel: "重新生成",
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
	sourceLabel := "助手消息"
	if current.from == "user" {
		sourceLabel = "你的消息"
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
		label:        "对话引用",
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
	a.buildConfirmDialog(c, p, confirmDialogSpec{
		backdropKey:  "arch-clear-backdrop",
		dialogKey:    "arch-clear-dialog",
		width:        400,
		estHeight:    168,
		title:        "清空全部已归档聊天？",
		detail:       "这会永久删除所有已归档会话及其消息，无法恢复。",
		cancelKey:    "arch-clear-cancel",
		confirmKey:   "arch-clear-ok",
		confirmLabel: "永久清空",
		confirmTone:  dialogToneDanger,
		onCancel:     func() { a.archivedClearConfirm = false },
		onConfirm: func() {
			a.archivedClearConfirm = false
			a.deleteAllArchivedSessions()
		},
	})
}
