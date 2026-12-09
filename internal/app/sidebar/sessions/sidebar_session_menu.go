// sidebar_session_menu.go 渲染会话右键/更多操作菜单。
package sessions

import (
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// sessionMenuRenderKey 含语言：菜单文案经 Popover 浮层体显示、m 还要交给插件菜单项，切语言须按键重建。
type sessionMenuRenderKey struct {
	menu   *state.SessionMenuState
	mode   string
	anchor ui.Element
	locale string
}

// buildSessionMenu 画对齐旧 Plume SessionMenu.tsx + Popover.tsx 的 190px 动作菜单。
func (a *view) buildSessionMenu() {
	c := ui.Current()
	ui.DynamicOn(func() sessionMenuRenderKey {
		_ = a.Signals.Watch(kit.DomainOverlays)
		_ = a.Signals.Watch(kit.DomainSidebar)
		menu := a.SessionList.Menu
		if menu == nil {
			return sessionMenuRenderKey{}
		}
		anchor, _ := a.resolveSessionMenuAnchor(menu)
		return sessionMenuRenderKey{menu: menu, mode: menu.Mode, anchor: anchor, locale: c.Locale()}
	}, func(k sessionMenuRenderKey) {
		if k.menu == nil {
			return
		}
		if !k.menu.FromPoint && !k.anchor.Valid() {
			// 允许同帧侧栏行 revealMemo 挂载 moreBtn 并回填锚点，次帧若仍无锚点则自动收起。
			menu := k.menu
			ui.Current().Post(func() {
				if a.SessionList.Menu != menu {
					return
				}
				if anc, _ := a.resolveSessionMenuAnchor(menu); !anc.Valid() {
					a.CloseSessionMenu()
					a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
				}
			})
			return
		}
		a.renderActiveSessionMenu(k.menu, k.anchor, k.locale)
	})
}

func (a *view) renderActiveSessionMenu(menu *state.SessionMenuState, anchor ui.Element, locale string) {
	summary, ok := a.FindSession(menu.SessionID)
	if !ok {
		a.CloseSessionMenu()
		return
	}
	c := ui.Current()
	m := locales.In(locale)
	popoutPaneID := a.WindowPopoutPaneID()
	closeMenu := func() {
		a.CloseSessionMenu()
		a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
	}

	var (
		disposed         bool
		openInRowHovered bool
		submenuHovered   bool
		cancelLeave      func()
	)
	stopLeaveTimer := func() {
		if cancelLeave != nil {
			cancelLeave()
			cancelLeave = nil
		}
	}
	ui.OnCleanup(func() {
		disposed = true
		stopLeaveTimer()
	})

	scheduleSubmenuLeave := func() {
		if disposed || !menu.OpenInSubmenu || openInRowHovered || submenuHovered {
			return
		}
		stopLeaveTimer()
		expectedLeave := c.Now()
		menu.OpenInLeaveAt = expectedLeave
		cancelLeave = c.After(sessionSubmenuLeaveDelay, func() {
			cancelLeave = nil
			if disposed || a.SessionList.Menu != menu || openInRowHovered || submenuHovered || !menu.OpenInLeaveAt.Equal(expectedLeave) {
				return
			}
			menu.OpenInSubmenu = false
			menu.OpenInLeaveAt = time.Time{}
			menu.OpenInPointerInside = false
			a.Signals.Notify(kit.DomainOverlays)
		})
	}

	menuLabel := m.SessionMenuLabel()
	if menu.Mode == "projects" {
		menuLabel = m.SessionMoveTargetLabel()
	}
	spec := kit.PopoverSpec{
		Key:       "session-menu-" + summary.ID,
		Placement: kit.PopoverRight,
		Align:     kit.PopoverAlignStart,
		Width:     SessionMenuWidth,
		Role:      ui.RoleMenu,
		Label:     menuLabel,
		OnClose:   closeMenu,
	}
	switch {
	case menu.FromPoint:
		spec.FromPoint = true
		spec.Point = menu.Point
		spec.Placement = kit.PopoverBottom
	case menu.BelowAnchor:
		anchorHandle, colHandle := a.resolveSessionMenuAnchor(menu)
		spec.Anchor = anchorHandle
		spec.Column = colHandle
		spec.Placement = kit.PopoverBottom
		spec.HandleEscape = true
		spec.OnCard = func(card ui.Element) {
			card.OverlayShortcut(0, ui.KeyEscape, func() {
				closeMenu()
				if anchorHandle != (ui.Element{}) {
					anchorHandle.Focus()
				}
			})
		}
	default:
		spec.Anchor = anchor
	}

	r := theme.Reader()
	isRunning := a.hasRunningSessionOrSubsessions(summary.ID)
	var mainPluginItems, openInPluginItems []stateplugins.SidebarMenuItem
	if a.RT != nil && a.RT.Plugins != nil {
		req := SidebarSessionReq(a.App, summary, menu.BelowAnchor)
		for _, item := range a.RT.Plugins.SidebarMenuItems(req, m) {
			if item.Placement == stateplugins.SidebarMenuOpenIn {
				openInPluginItems = append(openInPluginItems, item)
			} else {
				mainPluginItems = append(mainPluginItems, item)
			}
		}
	}

	spec.Body = func(_ ui.Element) {
		if menu.Mode == "projects" {
			a.buildSessionMenuProjectsPage(menu, summary, m)
			return
		}
		if !summary.Archived {
			pinIcon, pinLabel := icons.Pin, m.SessionMenuPin()
			if summary.Pinned {
				pinIcon, pinLabel = icons.PinOff, m.SessionMenuUnpin()
			}
			a.sessionMenuItem("smenu-pin", pinIcon, pinLabel, false, 0, func() {
				closeMenu()
				a.setSessionPinned(summary.ID, !summary.Pinned)
			})
		}
		a.sessionMenuItem("smenu-rename", icons.Pencil, locales.SessionMenuRename(), false, 0, func() {
			a.openSessionRenameFor(summary, popoutPaneID)
		})
		archiveIcon, archiveLabel := icons.Archive, m.SessionMenuArchive()
		if summary.Archived {
			archiveIcon, archiveLabel = icons.ArchiveRestore, m.SettingsArchivedRestore()
		}
		a.sessionMenuItem("smenu-archive", archiveIcon, archiveLabel, false, 0, func() {
			closeMenu()
			a.setSessionArchived(summary.ID, !summary.Archived)
		})
		if !summary.Archived {
			readIcon, readLabel := icons.Mail, m.SessionMenuMarkUnread()
			if summary.Unread {
				readIcon, readLabel = icons.MailOpen, m.SessionMenuMarkRead()
			}
			a.sessionMenuItem("smenu-unread", readIcon, readLabel, false, 0, func() {
				closeMenu()
				a.setSessionUnreadWithToast(summary.ID, !summary.Unread, true)
			})
		}

		kit.PopoverMenuSeparator()
		kit.PopoverMenuItem(kit.PopoverMenuItemSpec{
			Key:      "smenu-project",
			Icon:     icons.Folder,
			IconSize: 13,
			Title:    locales.SessionMenuProject(),
			Disabled: isRunning,
			OnClick: func() {
				stopLeaveTimer()
				menu.Mode = "projects"
				menu.OpenInSubmenu = false
				a.Signals.Notify(kit.DomainOverlays)
			},
		})
		openInBtn := kit.PopoverMenuItem(kit.PopoverMenuItemSpec{
			Key:          "smenu-open-in",
			Icon:         icons.ExternalLink,
			IconSize:     13,
			Title:        locales.SessionMenuOpenIn(),
			TrailingIcon: icons.Chevron,
			TrailingSize: 13,
			Ref:          &menu.OpenInAnchorHandle,
			OnClick: func() {
				stopLeaveTimer()
				menu.OpenInSubmenu = true
				menu.OpenInLeaveAt = time.Time{}
				menu.OpenInPointerInside = openInRowHovered
				a.Signals.Notify(kit.DomainOverlays)
			},
		})
		openInBtn.Style(theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			_ = a.Signals.Watch(kit.DomainOverlays)
			bg := s.Transparent
			if a.SessionList.Menu == menu && menu.OpenInSubmenu {
				bg = cur.CardHover
			}
			return s.Of(
				s.Background(bg),
				s.Hover(s.Background(cur.CardHover)),
				s.Pressed(s.Background(cur.Elevated)),
				theme.HoverAttr(cur.Animating),
			)
		}))
		openInBtn.OnHover(func(in bool) {
			if disposed {
				return
			}
			openInRowHovered = in
			menu.OpenInRowWasHovered = in
			if in {
				stopLeaveTimer()
				menu.OpenInPointerInside = true
				menu.OpenInLeaveAt = time.Time{}
				if !menu.OpenInSubmenu {
					menu.OpenInSubmenu = true
					a.Signals.Notify(kit.DomainOverlays)
				}
				return
			}
			scheduleSubmenuLeave()
		})
		if len(mainPluginItems) > 0 {
			kit.PopoverMenuSeparator()
			a.renderSidebarPluginMenuItems("smenu-main-plugin", mainPluginItems)
		}

		kit.PopoverMenuSeparator()
		if cwd := a.SessionCWD(summary.ID); cwd != "" {
			dir := cwd
			a.sessionMenuItem("smenu-reveal-cwd", icons.CornerUpRight, locales.SettingsRevealInFinder(), false, 0, func() {
				closeMenu()
				mygo.Shell.ShowItemInFolder(dir)
			})
			a.sessionMenuItem("smenu-copy-cwd", icons.Copy, locales.SessionMenuCopyCWD(), false, 0, func() {
				c.WriteClipboard(dir)
				closeMenu()
				a.PushToast(ui.Toast{Title: locales.SessionMenuCopiedCWDToast(), Type: "success"})
			})
		}
		a.sessionMenuItem("smenu-export-db", icons.FileDown, locales.SessionMenuExportSQLite(), false, 0, func() {
			closeMenu()
			if a.host.ExportSessionSQLite != nil {
				a.host.ExportSessionSQLite(summary.ID)
			}
		})
		a.sessionMenuItem("smenu-export-md", icons.FileDown, locales.SessionMenuExportMarkdown(), false, 0, func() {
			closeMenu()
			if a.host.ExportSessionMarkdown != nil {
				a.host.ExportSessionMarkdown(summary.ID)
			}
		})
		a.sessionMenuItem("smenu-view-trace", icons.History, locales.SessionMenuViewTrace(), false, 0, func() {
			closeMenu()
			if a.host.OpenTracePanel != nil {
				a.host.OpenTracePanel(summary.ID)
				if popoutPaneID != "" {
					if a.RT != nil && a.RT.HasDispatch() {
						a.RT.Dispatch(func() {})
					}
					if a.Host.FocusMainWindow != nil {
						a.Host.FocusMainWindow()
					}
				}
			}
		})
		a.sessionMenuItem("smenu-copy-id", icons.Copy, locales.SessionMenuCopyID(), false, 0, func() {
			c.WriteClipboard(summary.ID)
			closeMenu()
			a.PushToast(ui.Toast{Title: locales.SessionMenuCopiedIDToast(), Type: "success"})
		})

		kit.PopoverMenuSeparator()
		a.sessionMenuItem("smenu-delete", icons.Trash2, locales.CommonDelete(), true, 0, func() {
			a.openSessionDeleteConfirmFor(summary, popoutPaneID)
		})
	}
	kit.Popover(spec)

	kit.PopoverHost(func() bool {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.SessionList.Menu == menu && menu.Mode == "" && menu.OpenInSubmenu
	}, kit.PopoverHostOptions{}, func() {
		a.buildSessionOpenInSubmenu(menu, summary, openInPluginItems, func(in bool) {
			if disposed {
				return
			}
			submenuHovered = in
			if in {
				stopLeaveTimer()
				menu.OpenInPointerInside = true
				menu.OpenInLeaveAt = time.Time{}
				return
			}
			scheduleSubmenuLeave()
		})
	})
}

func (a *view) sessionMenuItem(key string, icon *ui.SVG, label string, danger bool, _ float32, onClick func()) {
	kit.PopoverMenuItem(kit.PopoverMenuItemSpec{
		Key:      key,
		Icon:     icon,
		IconSize: 13,
		Title:    label,
		Danger:   danger,
		OnClick:  onClick,
	})
}
