// sidebar_session_menu_sub.go 渲染项目排序菜单、会话菜单「项目」原地切换页与「打开方式」悬停子菜单。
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
)

func (a *view) resolveSessionMenuAnchor(menu *state.SessionMenuState) (anchor, col ui.Element) {
	if menu == nil || menu.FromPoint {
		return ui.Element{}, ui.Element{}
	}
	if menu.BelowAnchor {
		anchor, col = a.ChatTitleMenuHandle, a.ChatPaneHandle
		if cp := state.AnchorPane(a.App); cp != nil && cp.IsPopout() {
			anchor, col = cp.TitleMenuHandle, cp.PaneHandle
		} else if a.Composer.Panes.IsSplit() {
			if cp := a.Composer.Panes.PaneForSession(menu.SessionID); cp != nil {
				anchor, col = cp.TitleMenuHandle, cp.PaneHandle
			}
		}
		return anchor, col
	}
	if a.SessionMenuAnchorHandle.Valid() {
		return a.SessionMenuAnchorHandle, ui.Element{}
	}
	return ui.Element{}, ui.Element{}
}

type projectSortMenuKey struct {
	open   bool
	anchor ui.Element
}

// buildProjectSortMenu 画「项目」标题右侧的列表排序与展开/收起菜单（对齐旧版 ListMenu.tsx）。
func (a *view) buildProjectSortMenu() {
	ui.DynamicOn(func() projectSortMenuKey {
		_ = a.Signals.Watch(kit.DomainOverlays)
		_ = a.Signals.Watch(kit.DomainSidebar)
		if !a.SessionList.ProjectSortMenuOpen {
			return projectSortMenuKey{}
		}
		return projectSortMenuKey{open: true, anchor: a.SessionList.ProjectSortBtnHandle}
	}, func(k projectSortMenuKey) {
		if !k.open || !k.anchor.Valid() {
			return
		}
		m := locales.In(ui.Current().Locale())
		closeMenu := func() {
			a.SessionList.ProjectSortMenuOpen = false
			a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
		}
		kit.Popover(kit.PopoverSpec{
			Key: "project-sort-menu", Anchor: k.anchor, Placement: kit.PopoverBottom, Align: kit.PopoverAlignEnd,
			Width: kit.PopoverWidthCompact, Role: ui.RoleMenu, Label: m.ProjectSortMenuLabel(), OnClose: closeMenu,
			Body: func(_ ui.Element) {
				c := ui.Current()
				type sortBodyKey struct {
					mode         string
					allCollapsed bool
					projCount    int
					locale       string
				}
				ui.DynamicOn(func() sortBodyKey {
					_ = a.Signals.Watch(kit.DomainSidebar)
					_ = a.Signals.Watch(kit.DomainSettings)
					allCollapsed := len(a.Projects) > 0
					for _, proj := range a.Projects {
						if !a.isSectionCollapsed(state.ProjectKeyPrefix + proj.ID) {
							allCollapsed = false
							break
						}
					}
					return sortBodyKey{
						mode:         a.Prefs.ResolvedProjectSortMode(),
						allCollapsed: allCollapsed,
						projCount:    len(a.Projects),
						locale:       c.Locale(),
					}
				}, func(sk sortBodyKey) {
					curM := locales.In(sk.locale)
					kit.PopoverMenuSectionLabel("psort-label", curM.ProjectSortBy(), 4)
					sortOpts := []struct {
						mode, label string
						icon        *ui.SVG
					}{
						{"manual", curM.ProjectSortManual(), icons.GripVertical},
						{"updated", curM.ProjectSortUpdated(), icons.Clock},
						{"created", curM.ProjectSortCreated(), icons.CalendarPlus},
					}
					for _, opt := range sortOpts {
						mode := opt.mode
						kit.PopoverMenuItem(kit.PopoverMenuItemSpec{
							Key: "psort-" + mode, Icon: opt.icon, IconSize: 14, Title: opt.label, Selected: sk.mode == mode,
							OnClick: func() {
								closeMenu()
								if a.host.SetGlobalProjectSortMode != nil {
									a.host.SetGlobalProjectSortMode(mode)
								}
							},
						})
					}
					if sk.projCount > 0 {
						kit.PopoverMenuSeparator()
						foldKey, foldIcon, foldTitle, nextCollapsed := "psort-collapse-all", icons.ChevronsDownUp, curM.ProjectCollapseAll(), true
						if sk.allCollapsed {
							foldKey, foldIcon, foldTitle, nextCollapsed = "psort-expand-all", icons.ChevronsUpDown, curM.ProjectExpandAll(), false
						}
						kit.PopoverMenuItem(kit.PopoverMenuItemSpec{
							Key: foldKey, Icon: foldIcon, IconSize: 14, Title: foldTitle,
							OnClick: func() {
								closeMenu()
								if a.host.SetAllProjectsCollapsed != nil {
									a.host.SetAllProjectsCollapsed(nextCollapsed)
								}
							},
						})
					}
				})
			},
		})
	})
}

// buildSessionMenuProjectsPage 在同一菜单卡片内渲染「返回 / 项目列表 / 从 X 中移除」页面（对齐旧版 SessionMenu mode="projects"）。
func (a *view) buildSessionMenuProjectsPage(menu *state.SessionMenuState, summary session.Summary) {
	m := locales.In(ui.Current().Locale())
	isRunning := a.hasRunningSessionOrSubsessions(summary.ID)
	curProj, _ := a.FindProject(summary.ProjectID)
	closeMenu := func() {
		a.CloseSessionMenu()
		a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
	}

	kit.PopoverMenuItem(kit.PopoverMenuItemSpec{
		Key:      "smenu-proj-back",
		Icon:     icons.FolderInput,
		IconSize: 13,
		Title:    m.CommonBack(),
		OnClick: func() {
			menu.Mode = ""
			a.Signals.Notify(kit.DomainOverlays)
		},
	})
	kit.PopoverMenuSeparator()

	for _, proj := range a.Projects {
		prj := proj
		isCurrent := summary.ProjectID == prj.ID
		trailing := ""
		if isCurrent {
			trailing = m.SessionMenuCurrentProject()
		}
		kit.PopoverMenuItem(kit.PopoverMenuItemSpec{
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
		kit.PopoverMenuSeparator()
		kit.PopoverMenuItem(kit.PopoverMenuItemSpec{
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
func (a *view) renderSidebarPluginMenuItems(keyPrefix string, items []stateplugins.SidebarMenuItem) {
	for idx, item := range items {
		if item.Title == "" {
			continue
		}
		key := item.Key
		if key == "" {
			key = fmt.Sprintf("%d", idx)
		}
		onClick := item.OnClick
		kit.PopoverMenuItem(kit.PopoverMenuItemSpec{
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
) {
	if a.SessionList.Menu != menu || menu.Mode != "" || !menu.OpenInSubmenu {
		return
	}
	m := locales.In(ui.Current().Locale())
	kit.Popover(kit.PopoverSpec{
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
			kit.PopoverMenuItem(kit.PopoverMenuItemSpec{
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
			a.renderSidebarPluginMenuItems("smenu-openin-plugin", openInItems)
		},
	})
}
