// overlays.go 渲染 Cmd+K 快速命令面板（Toast 通知视口见 overlays_toast.go）。
package overlays

import (
	"fmt"
	"plume/internal/app/state"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

func (a *view) toggleCmdK(c *ui.Context) {
	if a.Overlays.CmdKOpen {
		a.Overlays.CmdKOpen = false
		return
	}
	a.CloseTransientPopovers()
	a.SkinStudio.DialogOpen = false
	a.Overlays.CmdKOpen = true
	a.Overlays.CmdKQuery = ""
	a.Overlays.CmdKPrevQuery = ""
	a.Overlays.CmdKActive = 0
	a.Overlays.CmdKScroll = ui.ScrollState{}
	a.Overlays.CmdKInputHandle.Focus(c)
}

type CmdKEntry struct {
	ID       string
	Group    string
	Title    string
	Subtitle string
	Icon     *ui.SVG
	Run      func(c *ui.Context)
}

func (a *view) cmdKEntries(m locales.Messages, query string) []CmdKEntry {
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

	var entries []CmdKEntry
	add := func(e CmdKEntry, keywords ...string) {
		all := append([]string{e.Title, e.Subtitle, e.Group}, keywords...)
		if match(all...) {
			entries = append(entries, e)
		}
	}

	leaveStandalonePages := func() {
		a.AgentRuntime.LeaveExtensions()
		a.LeavePluginRailPage()
	}

	// 常用动作
	add(CmdKEntry{
		ID: "act-new", Group: m.CmdKGroupAction(), Title: m.MenuNewChat(), Subtitle: kit.ShortcutLabel("N"), Icon: icons.SquarePen,
		Run: func(_ *ui.Context) {
			leaveStandalonePages()
			if a.host.OpenSession != nil {
				a.host.OpenSession("")
			}
		},
	}, "new chat")
	if cur, ok := a.FindSession(a.CurrentID); ok && !cur.Archived {
		pinLabel := m.CmdKPinCurrent()
		if cur.Pinned {
			pinLabel = m.CmdKUnpinCurrent()
		}
		add(CmdKEntry{
			ID: "act-pin", Group: m.CmdKGroupAction(), Title: pinLabel, Subtitle: cur.Title, Icon: icons.Pin,
			Run: func(_ *ui.Context) { a.host.SetSessionPinned(cur.ID, !cur.Pinned) },
		}, "pin")
		add(CmdKEntry{
			ID: "act-archive", Group: m.CmdKGroupAction(), Title: m.CmdKArchiveCurrent(), Subtitle: cur.Title, Icon: icons.Archive,
			Run: func(_ *ui.Context) { a.host.SetSessionArchived(cur.ID, true) },
		}, "archive")
	}
	if a.RT != nil && a.RT.Plugins != nil {
		for idx, pe := range a.RT.Plugins.CmdKEntries(a.ActiveSessionID(), m) {
			if pe.Title == "" {
				continue
			}
			id := pe.ID
			if id == "" {
				id = fmt.Sprintf("plugin-%d", idx)
			} else {
				id = "plugin-" + id
			}
			group := pe.Group
			if group == "" {
				group = m.CmdKGroupAction()
			}
			icon := pe.Icon
			if icon == nil {
				icon = icons.Box
			}
			run := pe.Run
			add(CmdKEntry{
				ID:       id,
				Group:    group,
				Title:    pe.Title,
				Subtitle: pe.Subtitle,
				Icon:     icon,
				Run: func(c *ui.Context) {
					if run != nil {
						run(c)
					}
				},
			}, pe.Keywords...)
		}
	}
	panelLabel := m.CmdKOpenTerminal()
	if cur := a.ActivePanelTab(); a.Panels.PanelOpen && cur != nil && cur.Kind == state.PanelTerminal {
		panelLabel = m.CmdKCloseTerminal()
	}
	add(CmdKEntry{
		ID: "act-panel", Group: m.CmdKGroupPanel(), Title: panelLabel, Subtitle: kit.CtrlShortcutLabel("`"), Icon: icons.SquareTerminal,
		Run: func(c *ui.Context) {
			leaveStandalonePages()
			if a.host.TogglePanelKindShortcut != nil {
				a.host.TogglePanelKindShortcut(c, state.PanelTerminal)
			}
		},
	}, "terminal")
	hasSession := strings.TrimSpace(a.ActiveSessionID()) != ""
	hasCWD := strings.TrimSpace(a.CurrentSessionCWD()) != ""
	if hasSession && hasCWD {
		add(CmdKEntry{
			ID: "act-files-panel", Group: m.CmdKGroupPanel(), Title: m.ProjectMenuOpenFiles(), Subtitle: kit.ShortcutLabel("P"), Icon: icons.FolderOpen,
			Run: func(c *ui.Context) {
				leaveStandalonePages()
				if a.host.OpenFilesPanel != nil {
					a.host.OpenFilesPanel(c)
				}
			},
		}, "files", "tree", "explorer")
	}
	if hasCWD {
		add(CmdKEntry{
			ID: "act-git-panel", Group: m.CmdKGroupPanel(), Title: m.ProjectMenuOpenGit(), Subtitle: kit.ShiftShortcutLabel("R"), Icon: icons.GitBranch,
			Run: func(c *ui.Context) {
				leaveStandalonePages()
				if a.host.OpenGitPanel != nil {
					a.host.OpenGitPanel(c)
				}
			},
		}, "git", "diff", "commit")
	}

	// 去处：独立页面、换肤工坊与设置总入口
	placesGroup := "去处"
	add(CmdKEntry{
		ID: "place-extensions", Group: placesGroup, Title: "扩展", Subtitle: "技能、连接器与插件市场", Icon: icons.Puzzle,
		Run: func(_ *ui.Context) {
			a.Settings.SettingsOpen = false
			a.LeavePluginRailPage()
			a.CloseTransientPopovers()
			// 使用无类型常量字面量 "extensions"，遵守 overlays 不导入 state/extensions 的分层白名单。
			a.AgentRuntime.SidebarNav.SwitchTo("extensions")
		},
	}, "extensions", "plugins", "skills", "connectors", "mcp", "扩展", "插件市场")
	if a.RT != nil && a.RT.Plugins != nil {
		seenPages := map[string]struct{}{}
		for _, spec := range a.RT.Plugins.RailPages(m) {
			pageID := strings.TrimSpace(spec.ID)
			if pageID == "" {
				continue
			}
			if _, dup := seenPages[pageID]; dup {
				continue
			}
			seenPages[pageID] = struct{}{}
			title := strings.TrimSpace(spec.Title)
			if title == "" {
				title = pageID
			}
			sub := strings.TrimSpace(spec.Tooltip)
			if sub == title {
				sub = ""
			}
			ic := spec.Icon
			if ic == nil {
				ic = icons.Layers
			}
			pid := pageID
			add(CmdKEntry{
				ID: "place-rail-" + pid, Group: placesGroup, Title: title, Subtitle: sub, Icon: ic,
				Run: func(_ *ui.Context) {
					a.OpenPluginRailPage(pid)
				},
			}, "page", pid, title, sub)
		}
	}
	add(CmdKEntry{
		ID: "act-skin-studio", Group: placesGroup, Title: m.SkinStudioTitle(), Subtitle: m.SkinStudioDesc(), Icon: icons.Palette,
		Run: func(c *ui.Context) {
			if a.host.OpenSkinStudio != nil {
				a.host.OpenSkinStudio(c)
			}
		},
	}, "skin", "studio", "theme", "palette", "换肤", "皮肤")
	add(CmdKEntry{
		ID: "place-settings", Group: placesGroup, Title: m.SettingsTitle(), Subtitle: kit.ShortcutLabel(","), Icon: icons.Settings,
		Run: func(_ *ui.Context) {
			a.CloseTransientPopovers()
			a.SkinStudio.DialogOpen = false
			a.Settings.SettingsOpen = true
		},
	}, "settings", "preferences", "设置")
	add(CmdKEntry{
		ID: "act-add-project", Group: m.CmdKGroupProject(), Title: m.CmdKAddProject(), Icon: icons.FolderPlus,
		Run: func(_ *ui.Context) { a.host.AddProjectFromDialog() },
	}, "project", "folder")
	for _, proj := range a.Projects {
		prj := proj
		add(CmdKEntry{
			ID: "proj-" + prj.ID, Group: m.CmdKGroupProject(), Title: m.SidebarProjectNewSessionLabel(prj.Name), Subtitle: kit.ShortenHomePath(prj.Path), Icon: icons.FolderOpen,
			Run: func(_ *ui.Context) { a.host.NewChatInProject(prj.ID) },
		}, prj.Name, prj.Path)
	}

	// 最近会话（未归档，按更新时间排）
	var recent []session.Summary
	for _, s := range a.Sessions {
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
		if projName := a.host.ProjectNameForSession(sess); projName != "" {
			sub = projName + " · " + sub
		}
		if sess.Pinned {
			sub = m.CmdKPinnedPrefix(sub)
		}
		add(CmdKEntry{
			ID: "sess-" + sess.ID, Group: m.CmdKGroupSession(), Title: title, Subtitle: sub, Icon: icons.MessagesSquare,
			Run: func(_ *ui.Context) { a.host.OpenSession(sess.ID) },
		})
	}

	// 主题切换（工坊皮肤已接管配色时隐藏系统浅色/深色/跟随系统三项）
	hasStudioSkin := a.host.HasActiveStudioSkin != nil && a.host.HasActiveStudioSkin()
	if !hasStudioSkin {
		themeLabels := kit.ThemeOptionLabels(m)
		for i, src := range kit.ThemeSources {
			source := src
			label := themeLabels[i]
			add(CmdKEntry{
				ID: "theme-" + string(source), Group: m.CmdKGroupTheme(), Title: m.CmdKThemePrefix(label), Icon: icons.Palette,
				Run: func(_ *ui.Context) {
					a.host.ChooseSkinStudioSystemTheme(source)
				},
			}, "theme", string(source))
		}
	}

	// 设置直达
	for _, grp := range state.SettingsNavGroups {
		for _, item := range grp.Items {
			sec := item
			add(CmdKEntry{
				ID: "set-" + string(sec.ID), Group: m.CmdKGroupSettings(), Title: m.CmdKSettingsPrefix(sec.Label(m)), Icon: sec.Icon,
				Run: func(_ *ui.Context) {
					a.SkinStudio.DialogOpen = false
					a.Settings.SettingsSection = sec.ID
					a.Settings.SettingsOpen = true
				},
			}, "settings")
		}
	}
	if a.RT != nil && a.RT.Plugins != nil {
		for _, dyn := range a.RT.Plugins.SettingsNavEntries(m) {
			entry := dyn
			add(CmdKEntry{
				ID: "set-" + entry.SectionID, Group: m.CmdKGroupSettings(), Title: m.CmdKSettingsPrefix(entry.Title), Icon: entry.Icon,
				Run: func(_ *ui.Context) {
					a.SkinStudio.DialogOpen = false
					a.Settings.SettingsSection = state.SettingsSectionID(entry.SectionID)
					a.Settings.SettingsOpen = true
				},
			}, "settings", entry.PluginID, entry.Title)
		}
	}

	return entries
}
