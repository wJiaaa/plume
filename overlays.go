// overlays.go 渲染全局 Toast 通知视口与 Cmd+K 快速命令面板。
package main

import (
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/locales"
	"plume/internal/session"
)

// overlays.go 承载全局交互浮层：
// - MyGo 原生 ToastViewportBase（顶部居中提示条，带自动消失、悬停暂停、操作按钮）
// - Cmd+K 命令面板（搜索会话、快捷操作、主题切换、设置直达）
// - 活动栏通知铃菜单（运行中、后台已完成/失败未查看）
// - 输入框上下文用量详情弹层、消息撤回确认框

func (a *app) buildToastViewport(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	ui.ToastViewportBase(c, func(viewport ui.Element, toasts []ui.Toast) {
		viewport.Padding(mainToolbarHeight+10, 16, 16, 16).Justify(ui.Start).AlignItems(ui.Center).Gap(8)
		for _, t := range toasts {
			toast := ui.ToastBase(c, t)
			p.motion(
				toast.Root.Row().AlignItems(ui.Center).Gap(8).Padding(8, 8, 8, 12).Radius(p.rCard).
					Background(p.float).Border(1, p.lineFloat).MaxWidth(480),
				motion.Toast(),
			)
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
						Center().Cursor(ui.CursorPointer).Background(p.accentDim)
					p.hover(actBtn)
					actBtn.Children(func() {
						ui.Text(c, t.Action).FontSize(12).FontWeight(500).TextColor(p.accent).SingleLine()
					})
				}
				closeBtn := toast.CloseButton().Size(22, 22).Radius(p.rSM).Center().Cursor(ui.CursorPointer).Label(m.CommonDismissToast())
				if closeBtn.Hovered() {
					closeBtn.Background(p.cardHover)
				}
				p.hover(closeBtn).Children(func() {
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

func (a *app) cmdKEntries(m locales.Messages, query string) []cmdKEntry {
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
		id: "act-new", group: m.CmdKGroupAction(), title: m.MenuNewChat(), subtitle: shortcutLabel("N"), icon: iconSquarePen,
		run: func(_ *ui.Context) { a.openSession("") },
	}, "new chat")
	if cur, ok := a.findSession(a.currentID); ok && !cur.Archived {
		pinLabel := m.CmdKPinCurrent()
		if cur.Pinned {
			pinLabel = m.CmdKUnpinCurrent()
		}
		add(cmdKEntry{
			id: "act-pin", group: m.CmdKGroupAction(), title: pinLabel, subtitle: cur.Title, icon: iconPin,
			run: func(_ *ui.Context) { a.setSessionPinned(cur.ID, !cur.Pinned) },
		}, "pin")
		add(cmdKEntry{
			id: "act-archive", group: m.CmdKGroupAction(), title: m.CmdKArchiveCurrent(), subtitle: cur.Title, icon: iconArchive,
			run: func(_ *ui.Context) { a.setSessionArchived(cur.ID, true) },
		}, "archive")
	}
	panelLabel := m.CmdKOpenTerminal()
	if cur := a.activePanelTab(); a.panelOpen && cur != nil && cur.kind == panelTerminal {
		panelLabel = m.CmdKCloseTerminal()
	}
	add(cmdKEntry{
		id: "act-panel", group: m.CmdKGroupPanel(), title: panelLabel, subtitle: ctrlShortcutLabel("`"), icon: iconSquareTerminal,
		run: func(c *ui.Context) { a.togglePanelKindShortcut(c, panelTerminal) },
	}, "terminal")
	add(cmdKEntry{
		id: "act-files-panel", group: m.CmdKGroupPanel(), title: m.ProjectMenuOpenFiles(), subtitle: shortcutLabel("P"), icon: iconFolderOpen,
		run: func(c *ui.Context) { a.openFilesPanel(c) },
	}, "files", "tree", "explorer")
	add(cmdKEntry{
		id: "act-git-panel", group: m.CmdKGroupPanel(), title: m.ProjectMenuOpenGit(), subtitle: shiftShortcutLabel("G"), icon: iconGitBranch,
		run: func(c *ui.Context) { a.openGitPanel(c) },
	}, "git", "diff", "commit")
	add(cmdKEntry{
		id: "act-skin-studio", group: m.CmdKGroupPanel(), title: m.SkinStudioTitle(), subtitle: m.SkinStudioDesc(), icon: iconPalette,
		run: func(c *ui.Context) { a.openSkinStudioPanel(c) },
	}, "skin", "studio", "theme", "palette", "换肤", "皮肤")
	add(cmdKEntry{
		id: "act-add-project", group: m.CmdKGroupProject(), title: m.CmdKAddProject(), icon: iconFolderPlus,
		run: func(_ *ui.Context) { a.addProjectFromDialog() },
	}, "project", "folder")
	for _, proj := range a.projects {
		prj := proj
		add(cmdKEntry{
			id: "proj-" + prj.ID, group: m.CmdKGroupProject(), title: m.SidebarProjectNewSessionLabel(prj.Name), subtitle: shortenHomePath(prj.Path), icon: iconFolderOpen,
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
			title = m.TrayNewSessionFallback()
		}
		sub := m.CmdKMessageCount(sess.MessageCount)
		if sess.Pinned {
			sub = m.CmdKPinnedPrefix(sub)
		}
		add(cmdKEntry{
			id: "sess-" + sess.ID, group: m.CmdKGroupSession(), title: title, subtitle: sub, icon: iconMessagesSquare,
			run: func(_ *ui.Context) { a.openSession(sess.ID) },
		})
	}

	// 主题切换
	themeLabels := themeOptionLabels(m)
	for i, src := range themeSources {
		source := src
		label := themeLabels[i]
		add(cmdKEntry{
			id: "theme-" + string(source), group: m.CmdKGroupTheme(), title: m.CmdKThemePrefix(label), icon: iconPalette,
			run: func(_ *ui.Context) {
				a.chooseSkinStudioSystemTheme(source)
			},
		}, "theme", string(source))
	}

	// 设置直达
	for _, grp := range settingsNavGroups {
		for _, item := range grp.items {
			sec := item
			add(cmdKEntry{
				id: "set-" + string(sec.id), group: m.CmdKGroupSettings(), title: m.CmdKSettingsPrefix(sec.label(m)), icon: sec.icon,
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
	m := locales.In(c.Locale())
	winW, winH := c.Size()
	panelW := min(float32(560), max(float32(320), winW-40))
	maxListH := min(float32(380), max(float32(180), winH*0.55))

	if a.cmdKQuery != a.cmdKPrevQuery {
		a.cmdKPrevQuery = a.cmdKQuery
		a.cmdKActive = 0
	}
	entries := a.cmdKEntries(m, a.cmdKQuery)
	if len(entries) == 0 {
		a.cmdKActive = 0
	} else if a.cmdKActive >= len(entries) {
		a.cmdKActive = len(entries) - 1
	} else if a.cmdKActive < 0 {
		a.cmdKActive = 0
	}

	scrimAlpha := lerpFloat32(0.28, 0.44, p.darkMix)

	ui.Overlay(c, func() {
		p.motion(
			ui.Box(c.Key("cmdk-backdrop")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
				Background(ui.RGBA(0, 0, 0, scrimAlpha)),
			motion.BackdropFade(),
		)

		card := ui.Column(c.Key("cmdk-card")).Absolute().Left((winW-panelW)/2).Top(max(float32(56), winH*0.14)).
			Width(panelW).Radius(p.rDialog).Background(p.float).Border(1, p.lineFloat).Clip().
			Modal().Role(ui.RoleDialog).Label(m.MenuCommandPalette())
		p.motion(card, motion.CmdK())
		p.cacheLayer(card)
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
					Label(m.CmdKSearchLabel()).Placeholder(m.CmdKSearchPlaceholder()).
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
							ui.Text(c, m.CmdKEmpty()).FontSize(13).TextColor(p.inkFaint)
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
						p.hover(row.Background(bg)).Children(func() {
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
