package main

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/session"
)

// overlays.go 承载全局交互浮层：
// - MyGo 原生 ToastViewportBase（顶部居中提示条，带自动消失、悬停暂停、操作按钮）
// - Cmd+K 命令面板（搜索会话、快捷操作、主题切换、设置直达）
// - 活动栏通知铃菜单（运行中、后台已完成/失败未查看）
// - 输入框上下文用量详情弹层、消息撤回确认框

func (a *app) buildToastViewport(c *ui.Context, p palette) {
	ui.ToastViewportBase(c, func(viewport ui.Element, toasts []ui.Toast) {
		viewport.Padding(mainToolbarHeight+10, 16, 16, 16).Justify(ui.Start).AlignItems(ui.Center).Gap(8)
		for _, t := range toasts {
			toast := ui.ToastBase(c, t)
			toast.Root.Row().AlignItems(ui.Center).Gap(8).Padding(8, 8, 8, 12).Radius(p.rCard).
				Background(p.float).Border(1, p.lineFloat).MaxWidth(480).
				Transition(motion.Toast())
			a.applyDialogShadow(toast.Root, p)

			icon, iconCol := iconInfo, p.inkMuted
			switch t.Type {
			case "success":
				icon, iconCol = iconCheck, p.ok
			case "error":
				icon, iconCol = iconTriangleAlert, p.danger
			}
			toast.Root.Children(func() {
				ui.Icon(c, icon).Size(14, 14).TextColor(iconCol).Shrink(0)
				ui.Column(c).Shrink(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, t.Title).FontSize(13).TextColor(p.ink).SingleLine()
					if t.Description != "" {
						ui.Text(c, t.Description).FontSize(11.5).TextColor(p.inkMuted).SingleLine()
					}
				})
				if t.Action != "" {
					actBtn := toast.ActionButton().Height(24).Padding(0, 8).Radius(p.rSM).
						Center().Cursor(ui.CursorPointer).Background(p.accentDim).Transition(motion.HoverColors())
					actBtn.Children(func() {
						ui.Text(c, t.Action).FontSize(12).FontWeight(500).TextColor(p.accent).SingleLine()
					})
				}
				closeBtn := toast.CloseButton().Size(22, 22).Radius(p.rSM).Center().Cursor(ui.CursorPointer).Label("关闭提示")
				if closeBtn.Hovered() {
					closeBtn.Background(p.cardHover)
				}
				closeBtn.Transition(motion.HoverColors()).Children(func() {
					ui.Icon(c, iconClose).Size(11.5, 11.5).TextColor(p.inkFaint)
				})
			})
		}
	})
}

func (a *app) toggleCmdK(c *ui.Context) {
	if a.cmdKOpen {
		a.cmdKOpen = false
		return
	}
	a.closeTransientPopovers()
	a.cmdKOpen = true
	a.cmdKQuery = ""
	a.cmdKPrevQuery = ""
	a.cmdKActive = 0
	a.cmdKScroll = ui.ScrollState{}
	a.cmdKInputHandle.Focus(c)
}

type cmdKEntry struct {
	id       string
	group    string
	title    string
	subtitle string
	icon     *ui.SVG
	run      func(c *ui.Context)
}

func (a *app) cmdKEntries(query string) []cmdKEntry {
	q := strings.ToLower(strings.TrimSpace(query))
	match := func(parts ...string) bool {
		if q == "" {
			return true
		}
		for _, part := range parts {
			if strings.Contains(strings.ToLower(part), q) {
				return true
			}
		}
		return false
	}

	var entries []cmdKEntry
	add := func(e cmdKEntry, keywords ...string) {
		all := append([]string{e.title, e.subtitle, e.group}, keywords...)
		if match(all...) {
			entries = append(entries, e)
		}
	}

	// 常用动作
	add(cmdKEntry{
		id: "act-new", group: "操作", title: "新对话", subtitle: shortcutLabel("N"), icon: iconSquarePen,
		run: func(_ *ui.Context) { a.openSession("") },
	}, "new chat")
	if cur, ok := a.findSession(a.currentID); ok && !cur.Archived {
		pinLabel := "置顶当前会话"
		if cur.Pinned {
			pinLabel = "取消置顶当前会话"
		}
		add(cmdKEntry{
			id: "act-pin", group: "操作", title: pinLabel, subtitle: cur.Title, icon: iconPin,
			run: func(_ *ui.Context) { a.setSessionPinned(cur.ID, !cur.Pinned) },
		}, "pin")
		add(cmdKEntry{
			id: "act-archive", group: "操作", title: "归档当前会话", subtitle: cur.Title, icon: iconArchive,
			run: func(_ *ui.Context) { a.setSessionArchived(cur.ID, true) },
		}, "archive")
	}
	panelLabel := "打开终端面板"
	if a.panelOpen {
		panelLabel = "收起终端面板"
	}
	add(cmdKEntry{
		id: "act-panel", group: "面板", title: panelLabel, subtitle: ctrlShortcutLabel("`"), icon: iconSquareTerminal,
		run: func(c *ui.Context) { a.togglePanel(c) },
	}, "terminal")
	add(cmdKEntry{
		id: "act-files-panel", group: "面板", title: "打开项目文件", subtitle: shortcutLabel("P"), icon: iconFolderOpen,
		run: func(c *ui.Context) { a.openFilesPanel(c) },
	}, "files", "tree", "explorer")
	add(cmdKEntry{
		id: "act-git-panel", group: "面板", title: "打开 Git 面板", subtitle: shiftShortcutLabel("G"), icon: iconGitBranch,
		run: func(c *ui.Context) { a.openGitPanel(c) },
	}, "git", "diff", "commit")
	add(cmdKEntry{
		id: "act-add-project", group: "项目", title: "添加项目…", icon: iconFolderPlus,
		run: func(_ *ui.Context) { a.addProjectFromDialog() },
	}, "project", "folder")
	for _, proj := range a.projects {
		prj := proj
		add(cmdKEntry{
			id: "proj-" + prj.ID, group: "项目", title: "在「" + prj.Name + "」新建会话", subtitle: shortenHomePath(prj.Path), icon: iconFolderOpen,
			run: func(_ *ui.Context) { a.newChatInProject(prj.ID) },
		}, prj.Name, prj.Path)
	}

	// 最近会话（未归档，按更新时间排）
	var recent []session.Summary
	for _, s := range a.sessions {
		if !s.Archived {
			recent = append(recent, s)
		}
	}
	sort.SliceStable(recent, func(i, j int) bool { return recent[i].UpdatedAt > recent[j].UpdatedAt })
	limit := len(recent)
	if q == "" && limit > 8 {
		limit = 8
	}
	for _, s := range recent[:limit] {
		sess := s
		title := sess.Title
		if title == "" {
			title = "新会话"
		}
		sub := fmt.Sprintf("%d 条消息", sess.MessageCount)
		if sess.Pinned {
			sub = "置顶 · " + sub
		}
		add(cmdKEntry{
			id: "sess-" + sess.ID, group: "会话", title: title, subtitle: sub, icon: iconMessagesSquare,
			run: func(_ *ui.Context) { a.openSession(sess.ID) },
		})
	}

	// 主题切换
	for i, src := range themeSources {
		source := src
		label := themeLabels[i]
		add(cmdKEntry{
			id: "theme-" + string(source), group: "主题", title: "切换主题：" + label, icon: iconPalette,
			run: func(_ *ui.Context) {
				a.prefs.Theme = string(source)
				mygo.Theme.SetSource(source)
				a.savePreferences()
			},
		}, "theme", string(source))
	}

	// 设置直达
	for _, grp := range settingsNavGroups {
		for _, item := range grp.items {
			sec := item
			add(cmdKEntry{
				id: "set-" + string(sec.id), group: "设置", title: "设置 › " + sec.label, icon: sec.icon,
				run: func(_ *ui.Context) {
					a.settingsSection = sec.id
					a.settingsOpen = true
				},
			}, "settings")
		}
	}

	return entries
}

func (a *app) buildCmdKOverlay(c *ui.Context, p palette) {
	if !a.cmdKOpen {
		return
	}
	winW, winH := c.Size()
	panelW := min(float32(560), max(float32(320), winW-40))
	maxListH := min(float32(380), max(float32(180), winH*0.55))

	if a.cmdKQuery != a.cmdKPrevQuery {
		a.cmdKPrevQuery = a.cmdKQuery
		a.cmdKActive = 0
	}
	entries := a.cmdKEntries(a.cmdKQuery)
	if len(entries) == 0 {
		a.cmdKActive = 0
	} else if a.cmdKActive >= len(entries) {
		a.cmdKActive = len(entries) - 1
	} else if a.cmdKActive < 0 {
		a.cmdKActive = 0
	}

	scrimAlpha := float32(0.28)
	if p.dark {
		scrimAlpha = 0.44
	}

	ui.Overlay(c, func() {
		ui.Box(c.Key("cmdk-backdrop")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Background(ui.RGBA(0, 0, 0, scrimAlpha)).Transition(motion.BackdropFade())

		card := ui.Column(c.Key("cmdk-card")).Absolute().Left((winW-panelW)/2).Top(max(float32(56), winH*0.14)).
			Width(panelW).Radius(p.rDialog).Background(p.float).Border(1, p.lineFloat).Clip().
			Cache().Modal().Transition(motion.CmdK()).Role(ui.RoleDialog).Label("命令面板")
		a.applyDialogShadow(card, p)

		if card.PressedOutside() || card.OverlayShortcut(0, ui.KeyEscape) || card.OverlayShortcut(ui.Cmd, ui.KeyK) {
			a.cmdKOpen = false
		}

		execEntry := func(e cmdKEntry) {
			a.cmdKOpen = false
			e.run(c)
		}

		card.Children(func() {
			ui.Row(c.Key("cmdk-search-row")).FillWidth().Height(46).Padding(0, 14).Gap(10).AlignItems(ui.Center).
				BorderWidth(0, 0, 1, 0).BorderColor(p.lineSoft).Children(func() {
				ui.Icon(c, iconSearch).Size(15, 15).TextColor(p.inkFaint).Shrink(0)
				in := ui.TextInputBase(c.Key("cmdk-input"), &a.cmdKQuery).
					Label("搜索会话或命令").Placeholder("搜索会话、主题、设置或快捷操作…").
					PlaceholderColor(p.inkFaint).FontSize(14).TextColor(p.ink).
					Grow(1).MinWidth(0).AutoFocus().Bind(&a.cmdKInputHandle)
				in.OnTextKey(func(k ui.TextKey) bool {
					switch k.Key {
					case ui.KeyDown:
						if len(entries) > 0 {
							a.cmdKActive = (a.cmdKActive + 1) % len(entries)
						}
						return true
					case ui.KeyUp:
						if len(entries) > 0 {
							a.cmdKActive = (a.cmdKActive - 1 + len(entries)) % len(entries)
						}
						return true
					case ui.KeyEnter:
						if len(entries) > 0 && a.cmdKActive >= 0 && a.cmdKActive < len(entries) {
							execEntry(entries[a.cmdKActive])
						}
						return true
					case ui.KeyEscape:
						a.cmdKOpen = false
						return true
					}
					return false
				})
				ui.Text(c, "Esc").FontSize(11).TextColor(p.inkFaint).Padding(2, 5).Radius(p.rXS).Border(1, p.lineSoft)
			})

			ui.Scroll(c.Key("cmdk-scroll")).FillWidth().MaxHeight(maxListH).TrackScroll(&a.cmdKScroll).Children(func() {
				ui.Column(c).FillWidth().Padding(6).Gap(2).Children(func() {
					if len(entries) == 0 {
						ui.Box(c).FillWidth().Padding(24, 12).Center().Children(func() {
							ui.Text(c, "没有匹配的会话或命令").FontSize(13).TextColor(p.inkFaint)
						})
						return
					}
					lastGroup := ""
					for i, item := range entries {
						entry := item
						idx := i
						if entry.group != lastGroup {
							lastGroup = entry.group
							topPad := float32(6)
							if idx == 0 {
								topPad = 2
							}
							ui.Text(c, entry.group).FontSize(11.5).FontWeight(500).TextColor(p.inkFaint).Padding(topPad, 8, 2, 8)
						}
						selected := idx == a.cmdKActive
						row := ui.ButtonBase(c.Key("cmdk-row-"+entry.id)).FillWidth().Height(34).Padding(0, 10).
							Radius(p.rBtn).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(entry.title)
						if row.Hovered() {
							a.cmdKActive = idx
							selected = true
						}
						bg := ui.Transparent
						if selected {
							bg = p.cardHover
						}
						row.Background(bg).Transition(motion.HoverColors()).Children(func() {
							ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
								ui.Icon(c, entry.icon).Size(15, 15).TextColor(p.inkMuted).Shrink(0)
								ui.Text(c, entry.title).FontSize(13.5).TextColor(p.ink).SingleLine().Grow(1).MinWidth(0)
								if entry.subtitle != "" {
									ui.Text(c, entry.subtitle).FontSize(12).TextColor(p.inkFaint).SingleLine().Shrink(0)
								}
							})
						})
						row.OnClick(func() { execEntry(entry) })
					}
				})
			})
		})
	})
}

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
					ui.Box(c).FillWidth().Padding(20, 8).Center().Children(func() {
						ui.Text(c, "暂无待查看通知").FontSize(12.5).TextColor(p.inkFaint)
					})
					return
				}
				for _, item := range entries {
					e := item
					row := ui.ButtonBase(c.Key("notif-"+e.sessionID)).FillWidth().Padding(8, 8).Radius(rowRadius).
						Cursor(ui.CursorPointer).Role(ui.RoleMenuItem).Label(e.title + " · " + e.status)
					if row.Hovered() {
						row.Background(p.cardHover)
					}
					row.Transition(motion.HoverColors()).Children(func() {
						ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Box(c).Size(7, 7).Radius(3.5).Background(e.color).Shrink(0)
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
	st := a.revertConfirm
	if st == nil {
		return
	}
	winW, winH := c.Size()
	dialogW := min(float32(400), max(float32(300), winW-32))
	scrimAlpha := float32(0.40)
	if p.dark {
		scrimAlpha = 0.50
	}
	ui.Overlay(c, func() {
		ui.Box(c.Key("revert-backdrop")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Background(ui.RGBA(0, 0, 0, scrimAlpha)).Transition(motion.BackdropFade())
		card := ui.Column(c.Key("revert-dialog")).Absolute().Width(dialogW).
			Radius(p.rDialog).Background(p.float).Border(1, p.lineFloat).Clip().
			Cache().Modal().Transition(motion.Dialog()).Role(ui.RoleDialog).Label("撤回这条消息？")
		a.applyDialogShadow(card, p)
		estH := float32(168)
		if h := card.Bounds().H; h > 40 {
			estH = h
		}
		card.Left((winW - dialogW) / 2).Top(max(float32(24), (winH-estH)/2))
		if card.PressedOutside() || card.OverlayShortcut(0, ui.KeyEscape) {
			a.revertConfirm = nil
		}
		card.Children(func() {
			ui.Column(c).FillWidth().Padding(20, 20, 0, 20).Gap(8).Children(func() {
				ui.Text(c, "撤回这条消息？").FontSize(14).FontWeight(500).TextColor(p.ink)
				ui.Text(c, fmt.Sprintf("将删除「%s」及之后的回复，并把原文放回输入框。", st.preview)).
					FontSize(13).LineHeight(1.5).TextColor(p.inkMuted)
			})
			ui.Row(c).FillWidth().Padding(20).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				a.dialogActionButton(c, "revert-cancel", "取消", dialogToneSecondary, false, p, func() {
					a.revertConfirm = nil
				})
				a.dialogActionButton(c, "revert-ok", "撤回", dialogToneDanger, false, p, func() {
					a.confirmRevertMessage(c)
				})
			})
		})
	})
}

func (a *app) buildArchivedClearDialog(c *ui.Context, p palette) {
	if !a.archivedClearConfirm {
		return
	}
	winW, winH := c.Size()
	dialogW := min(float32(400), max(float32(300), winW-32))
	scrimAlpha := float32(0.40)
	if p.dark {
		scrimAlpha = 0.50
	}
	ui.Overlay(c, func() {
		ui.Box(c.Key("arch-clear-backdrop")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Background(ui.RGBA(0, 0, 0, scrimAlpha)).Transition(motion.BackdropFade())
		card := ui.Column(c.Key("arch-clear-dialog")).Absolute().Width(dialogW).
			Radius(p.rDialog).Background(p.float).Border(1, p.lineFloat).Clip().
			Cache().Modal().Transition(motion.Dialog()).Role(ui.RoleDialog).Label("清空全部已归档聊天？")
		a.applyDialogShadow(card, p)
		estH := float32(168)
		if h := card.Bounds().H; h > 40 {
			estH = h
		}
		card.Left((winW - dialogW) / 2).Top(max(float32(24), (winH-estH)/2))
		if card.PressedOutside() || card.OverlayShortcut(0, ui.KeyEscape) {
			a.archivedClearConfirm = false
		}
		card.Children(func() {
			ui.Column(c).FillWidth().Padding(20, 20, 0, 20).Gap(8).Children(func() {
				ui.Text(c, "清空全部已归档聊天？").FontSize(14).FontWeight(500).TextColor(p.ink)
				ui.Text(c, "这会永久删除所有已归档会话及其消息，无法恢复。").FontSize(13).LineHeight(1.5).TextColor(p.inkMuted)
			})
			ui.Row(c).FillWidth().Padding(20).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				a.dialogActionButton(c, "arch-clear-cancel", "取消", dialogToneSecondary, false, p, func() {
					a.archivedClearConfirm = false
				})
				a.dialogActionButton(c, "arch-clear-ok", "永久清空", dialogToneDanger, false, p, func() {
					a.archivedClearConfirm = false
					a.deleteAllArchivedSessions()
				})
			})
		})
	})
}
