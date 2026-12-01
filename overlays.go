package main

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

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
	if cur := a.activePanelTab(); a.panelOpen && cur != nil && cur.kind == panelTerminal {
		panelLabel = "收起终端面板"
	}
	add(cmdKEntry{
		id: "act-panel", group: "面板", title: panelLabel, subtitle: ctrlShortcutLabel("`"), icon: iconSquareTerminal,
		run: func(c *ui.Context) { a.togglePanelKindShortcut(c, panelTerminal) },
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
					row.Transition(motion.HoverColors()).Children(func() {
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

func (a *app) readMediaImageBytes(relOrAbs string) ([]byte, error) {
	if relOrAbs == "" {
		return nil, os.ErrNotExist
	}
	if filepath.IsAbs(relOrAbs) {
		if raw, err := os.ReadFile(relOrAbs); err == nil {
			return raw, nil
		}
	}
	return os.ReadFile(filepath.Join(a.mediaDir(), filepath.Base(relOrAbs)))
}

// buildImageLightbox 对齐旧 Plume ImageViewer.tsx：
// 72% 深色遮罩（刻意不加图片脏边阴影）、连续缩放（双击 1x↔2x / 快捷键 / 左下角毛玻璃缩放条）、
// 放大后拖拽平移、多图底中毛玻璃页码药丸、右上角复制图片/另存为/关闭。
func (a *app) buildImageLightbox(c *ui.Context, p palette) {
	lb := a.lightbox
	if lb == nil || len(lb.images) == 0 {
		return
	}
	if lb.index < 0 || lb.index >= len(lb.images) {
		lb.index = 0
	}
	if lb.scale <= 0 {
		lb.scale = 1
	}
	cur := lb.images[lb.index]
	bmp := a.mediaBitmap(cur.path)
	winW, winH := c.Size()

	resetTransform := func() {
		lb.scale = 1
		lb.offsetX = 0
		lb.offsetY = 0
	}
	setScale := func(next float32) {
		lb.scale = min(float32(5), max(float32(0.25), next))
		if lb.scale <= 1.01 {
			lb.offsetX = 0
			lb.offsetY = 0
		}
	}
	stepIndex := func(delta int) {
		if len(lb.images) <= 1 {
			return
		}
		lb.index = (lb.index + delta + len(lb.images)) % len(lb.images)
		resetTransform()
	}

	copied := c.Now().Before(lb.copiedUntil)
	if copied {
		c.After(lb.copiedUntil.Sub(c.Now()))
	}

	ui.Overlay(c, func() {
		// 底层 72% 深色遮罩：点击空白关闭，不包裹图片与按钮避免误关。
		scrim := ui.ButtonBase(c.Key("lightbox-backdrop")).Absolute().Fill().
			Background(ui.RGBA(0, 0, 0, 0.72)).Modal().
			Transition(motion.BackdropFade()).Role(ui.RoleDialog).Label("图片预览：" + cur.title)

		if scrim.OverlayShortcut(0, ui.KeyEscape) {
			a.closeImageLightbox()
		}
		if scrim.OverlayShortcut(0, ui.KeyEqual) || scrim.OverlayShortcut(ui.Cmd, ui.KeyEqual) {
			setScale(lb.scale * 1.25)
		}
		if scrim.OverlayShortcut(0, ui.KeyMinus) || scrim.OverlayShortcut(ui.Cmd, ui.KeyMinus) {
			setScale(lb.scale / 1.25)
		}
		if scrim.OverlayShortcut(0, ui.Key0) || scrim.OverlayShortcut(ui.Cmd, ui.Key0) {
			resetTransform()
		}
		if len(lb.images) > 1 {
			if scrim.OverlayShortcut(0, ui.KeyLeft) {
				stepIndex(-1)
			}
			if scrim.OverlayShortcut(0, ui.KeyRight) {
				stepIndex(1)
			}
		}
		scrim.OnClick(a.closeImageLightbox)

		maxImgW := max(float32(200), winW-120)
		maxImgH := max(float32(200), winH-140)
		ui.Box(c.Key("lightbox-stage-wrap")).Absolute().Fill().Center().PassThrough().Clip().Children(func() {
			stage := ui.Box(c.Key("lightbox-stage")).MaxWidth(maxImgW).MaxHeight(maxImgH).Radius(p.rCard).Clip()
			// 消费点击避免穿透到遮罩；双击 1x↔2x；放大时可拖拽平移。
			stage.OnClick(func() {})
			if stage.DoubleClicked() {
				if lb.scale > 1.05 {
					resetTransform()
				} else {
					setScale(2.0)
				}
			}
			if lb.scale > 1.01 {
				stage.Cursor(ui.CursorGrab)
				if dx, dy, dragging := stage.Dragged(); dragging {
					lb.offsetX += dx
					lb.offsetY += dy
				}
			}
			stage.AnimatePose(ui.Pose{X: lb.offsetX, Y: lb.offsetY, Scale: lb.scale}, ui.Animation{
				Duration: 140 * time.Millisecond,
				Ease:     easePlumeOut,
			})
			stage.Children(func() {
				if bmp != nil {
					ui.Image(c, bmp).MaxWidth(maxImgW).MaxHeight(maxImgH).Fit(ui.Contain)
				} else {
					ui.Box(c).Padding(24, 32).Background(p.float).Children(func() {
						ui.Text(c, "无法加载图片："+cur.title).FontSize(13).TextColor(p.inkMuted)
					})
				}
			})
		})

		glassPillBg := ui.RGBA(20, 20, 22, 0.72)
		glassPillBorder := ui.RGBA(255, 255, 255, 0.14)
		glassIconBtn := func(key string, ic *ui.SVG, label, tip string, icCol ui.Color, onClick func()) {
			btn := ui.ButtonBase(c.Key(key)).Size(30, 30).Radius(15).Center().
				Cursor(ui.CursorPointer).Label(label).Tooltip(tip).Transition(motion.HoverColors())
			if btn.Hovered() {
				btn.Background(ui.RGBA(255, 255, 255, 0.16))
			}
			btn.Children(func() {
				ui.Icon(c, ic).Size(15, 15).TextColor(icCol).ContentTransition(ui.ContentTransition{})
			})
			btn.OnClick(onClick)
		}

		// 顶栏：左侧文件名，右侧毛玻璃工具条（复制图片、另存为、关闭）。
		ui.Row(c.Key("lightbox-topbar")).Absolute().Top(16).Left(20).Right(20).AlignItems(ui.Center).Gap(12).PassThrough().Children(func() {
			ui.Text(c, cur.title).FontSize(13.5).FontWeight(500).TextColor(ui.RGB(255, 255, 255)).SingleLine().Shrink(1).MinWidth(0)
			ui.Spacer(c)
			ui.Row(c.Key("lightbox-toolbar")).Padding(4).Gap(2).Radius(19).
				Background(glassPillBg).Border(1, glassPillBorder).AlignItems(ui.Center).Children(func() {
				cpIcon, cpCol := iconCopy, ui.RGB(255, 255, 255)
				if copied {
					cpIcon, cpCol = iconCheck, p.ok
				}
				glassIconBtn("lightbox-copy", cpIcon, "复制图片", "复制图片到剪贴板", cpCol, func() {
					raw, err := a.readMediaImageBytes(cur.path)
					if err != nil {
						a.pushToast(ui.Toast{Title: "复制图片失败：" + err.Error(), Type: "error"})
						return
					}
					if err := mygo.Clipboard.WriteImage(raw); err != nil {
						a.pushToast(ui.Toast{Title: "复制图片失败：" + err.Error(), Type: "error"})
						return
					}
					lb.copiedUntil = c.Now().Add(1500 * time.Millisecond)
				})
				glassIconBtn("lightbox-save", iconDownload, "另存为", "保存图片到本地", ui.RGB(255, 255, 255), func() {
					if a.saveFileDialog == nil {
						return
					}
					raw, err := a.readMediaImageBytes(cur.path)
					if err != nil {
						a.pushToast(ui.Toast{Title: "读取原图失败：" + err.Error(), Type: "error"})
						return
					}
					saveDlg, update := a.saveFileDialog, a.update
					defName := cur.title
					if defName == "" {
						defName = "image.png"
					}
					go func() {
						dst, err := saveDlg(mygo.SaveDialogOptions{
							Title:       "保存图片",
							DefaultPath: defName,
						})
						if err != nil || strings.TrimSpace(dst) == "" {
							return
						}
						if wErr := os.WriteFile(dst, raw, 0o644); wErr != nil {
							update(func() {
								a.pushToast(ui.Toast{Title: "保存图片失败：" + wErr.Error(), Type: "error"})
							})
							return
						}
						update(func() {
							a.pushToast(ui.Toast{Title: "已保存图片到 " + filepath.Base(dst)})
						})
					}()
				})
				glassIconBtn("lightbox-close", iconClose, "关闭图片预览", "关闭 (Esc)", ui.RGB(255, 255, 255), a.closeImageLightbox)
			})
		})

		// 左下角毛玻璃缩放条（- / 100% / + / 适应）。
		ui.Row(c.Key("lightbox-zoombar")).Absolute().Left(20).Bottom(20).Padding(4, 6).Gap(2).Radius(19).
			Background(glassPillBg).Border(1, glassPillBorder).AlignItems(ui.Center).Children(func() {
			glassIconBtn("lightbox-zoom-out", iconZoomOut, "缩小", "缩小 (-)", ui.RGB(255, 255, 255), func() {
				setScale(lb.scale / 1.25)
			})
			pctLabel := fmt.Sprintf("%d%%", int(math.Round(float64(lb.scale)*100)))
			pctBtn := ui.ButtonBase(c.Key("lightbox-zoom-pct")).Height(28).Padding(0, 8).Radius(14).Center().
				Cursor(ui.CursorPointer).Label("重置缩放").Tooltip("重置为 100% (0)").Transition(motion.HoverColors())
			if pctBtn.Hovered() {
				pctBtn.Background(ui.RGBA(255, 255, 255, 0.14))
			}
			pctBtn.Children(func() {
				ui.Text(c, pctLabel).FontSize(12).TextColor(ui.RGB(255, 255, 255)).FontFeatures("tnum").SingleLine()
			})
			pctBtn.OnClick(resetTransform)
			glassIconBtn("lightbox-zoom-in", iconZoomIn, "放大", "放大 (+)", ui.RGB(255, 255, 255), func() {
				setScale(lb.scale * 1.25)
			})
			if lb.scale != 1 || lb.offsetX != 0 || lb.offsetY != 0 {
				glassIconBtn("lightbox-zoom-fit", iconMaximize2, "适应窗口", "适应窗口 (0)", ui.RGB(255, 255, 255), resetTransform)
			}
		})

		// 多图时底部居中毛玻璃页码药丸与左右切换按钮。
		if len(lb.images) > 1 {
			ui.Row(c.Key("lightbox-pager-wrap")).Absolute().Left(0).Right(0).Bottom(22).Justify(ui.Center).PassThrough().Children(func() {
				ui.Row(c.Key("lightbox-pager")).Height(30).Padding(0, 12).Radius(15).
					Background(glassPillBg).Border(1, glassPillBorder).Center().Children(func() {
					ui.Text(c, fmt.Sprintf("%d / %d", lb.index+1, len(lb.images))).FontSize(12.5).
						TextColor(ui.RGBA(255, 255, 255, 0.88)).FontFeatures("tnum").SingleLine()
				})
			})

			prevBtn := ui.ButtonBase(c.Key("lightbox-prev")).Absolute().Left(20).Top(max(float32(60), (winH-36)/2)).Size(36, 36).Radius(18).
				Background(glassPillBg).Border(1, glassPillBorder).Center().Cursor(ui.CursorPointer).
				Label("上一张").Transition(motion.HoverColors())
			if prevBtn.Hovered() {
				prevBtn.Background(ui.RGBA(255, 255, 255, 0.24))
			}
			prevBtn.Children(func() {
				ui.Icon(c, iconChevronLeft).Size(18, 18).TextColor(ui.RGB(255, 255, 255))
			})
			prevBtn.OnClick(func() { stepIndex(-1) })

			nextBtn := ui.ButtonBase(c.Key("lightbox-next")).Absolute().Right(20).Top(max(float32(60), (winH-36)/2)).Size(36, 36).Radius(18).
				Background(glassPillBg).Border(1, glassPillBorder).Center().Cursor(ui.CursorPointer).
				Label("下一张").Transition(motion.HoverColors())
			if nextBtn.Hovered() {
				nextBtn.Background(ui.RGBA(255, 255, 255, 0.24))
			}
			nextBtn.Children(func() {
				ui.Icon(c, iconChevron).Size(18, 18).TextColor(ui.RGB(255, 255, 255))
			})
			nextBtn.OnClick(func() { stepIndex(1) })
		}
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
