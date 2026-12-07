// sidebar_session_menu_sub.go 渲染会话菜单的「项目」原地切换页与「打开方式」悬停子菜单。
package sessions

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// buildSessionMenuProjectsPage 在同一菜单卡片内渲染「返回 / 项目列表 / 从 X 中移除」页面（对齐旧版 SessionMenu mode="projects"）。
func (a *view) buildSessionMenuProjectsPage(menu *state.SessionMenuState, summary session.Summary, p theme.Palette) {
	m := locales.In(ui.Current().Locale())
	isRunning := a.hasRunningSessionOrSubsessions(summary.ID)
	curProj, _ := a.FindProject(summary.ProjectID)
	closeMenu := func() {
		a.CloseSessionMenu()
		a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
	}

	kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
		Key:      "smenu-proj-back",
		Icon:     icons.FolderInput,
		IconSize: 13,
		Title:    m.CommonBack(),
		OnClick: func() {
			menu.Mode = ""
			a.Signals.Notify(kit.DomainOverlays)
		},
	})
	kit.PopoverMenuSeparator(p)

	for _, proj := range a.Projects {
		prj := proj
		isCurrent := summary.ProjectID == prj.ID
		trailing := ""
		if isCurrent {
			trailing = m.SessionMenuCurrentProject()
		}
		kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
			Key:          "smenu-proj-" + prj.ID,
			Icon:         icons.Folder,
			IconSize:     13,
			Title:        prj.Name,
			TrailingText: trailing,
			Disabled:     isRunning || isCurrent,
			OnClick: func() {
				closeMenu()
				if a.host.MoveSessionToProject != nil {
					a.host.MoveSessionToProject(summary.ID, prj.ID)
				}
			},
		})
	}

	if summary.ProjectID != "" {
		removeName := m.SessionMenuProject()
		if curProj != nil && curProj.Name != "" {
			removeName = curProj.Name
		}
		kit.PopoverMenuSeparator(p)
		kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
			Key:      "smenu-proj-remove",
			Icon:     icons.FolderInput,
			IconSize: 13,
			Title:    m.SessionMenuRemoveFrom(removeName),
			Disabled: isRunning,
			OnClick: func() {
				closeMenu()
				if a.host.MoveSessionToProject != nil {
					a.host.MoveSessionToProject(summary.ID, "")
				}
			},
		})
	}
}

// renderSidebarPluginMenuItems 渲染由侧栏插件贡献的上下文或「打开方式」子菜单条目。
func (a *view) renderSidebarPluginMenuItems(p theme.Palette, keyPrefix string, items []stateplugins.SidebarMenuItem) {
	for idx, item := range items {
		if item.Title == "" {
			continue
		}
		key := item.Key
		if key == "" {
			key = fmt.Sprintf("%d", idx)
		}
		onClick := item.OnClick
		kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
			Key:          keyPrefix + "-" + key,
			Icon:         item.Icon,
			IconSize:     13,
			Title:        item.Title,
			TrailingText: item.TrailingText,
			Disabled:     item.Disabled,
			Danger:       item.Danger,
			OnClick: func() {
				a.CloseSessionMenu()
				a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
				if onClick != nil {
					onClick()
				}
			},
		})
	}
}

// buildSessionOpenInSubmenu 渲染「打开方式 ›」右侧悬停子菜单，并经 onHover 协同 160ms 离开宽限计时。
func (a *view) buildSessionOpenInSubmenu(
	menu *state.SessionMenuState,
	summary session.Summary,
	openInItems []stateplugins.SidebarMenuItem,
	onHover func(bool),
	p theme.Palette,
) {
	if a.SessionList.Menu != menu || menu.Mode != "" || !menu.OpenInSubmenu {
		return
	}
	m := locales.In(ui.Current().Locale())
	kit.Popover(p, kit.PopoverSpec{
		Key:       "session-openin-submenu-" + summary.ID,
		Anchor:    menu.OpenInAnchorHandle,
		Placement: kit.PopoverRight,
		Align:     kit.PopoverAlignStart,
		Width:     SessionMenuWidth,
		MaxHeight: kit.PopoverMaxHeight,
		Role:      ui.RoleMenu,
		Label:     m.SessionMenuOpenIn(),
		OnClose: func() {
			menu.OpenInSubmenu = false
			menu.OpenInLeaveAt = time.Time{}
			menu.OpenInPointerInside = false
			a.Signals.Notify(kit.DomainOverlays)
		},
		OnCard: func(card ui.Element) {
			if onHover != nil {
				card.OnHover(onHover)
			}
		},
		Body: func(_ ui.Element) {
			kit.PopoverMenuItem(p, kit.PopoverMenuItemSpec{
				Key:      "smenu-open-window",
				Icon:     icons.ExternalLink,
				IconSize: 13,
				Title:    m.SessionMenuNewWindow(),
				OnClick: func() {
					a.CloseSessionMenu()
					a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
					if a.host.OpenSessionWindow != nil {
						a.host.OpenSessionWindow(summary.ID)
					}
				},
			})
			a.renderSidebarPluginMenuItems(p, "smenu-openin-plugin", openInItems)
		},
	})
}
