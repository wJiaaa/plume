// desktop_tray.go 负责系统托盘图标初始化、左键显隐切换与动态「最近会话」托盘菜单构建。
package bridge

import (
	"runtime"
	"sort"
	"strings"

	"github.com/egoist/mygo"

	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/infra/assets"
	"plume/internal/infra/locales"
)

// recentSessionsForTray 返回最多 limit 条未归档会话（按最近更新倒序），供系统托盘「最近会话」子菜单使用。
func RecentSessionsForTray(sessions []session.Summary, limit int) []session.Summary {
	if limit <= 0 {
		limit = 8
	}
	out := make([]session.Summary, 0, min(len(sessions), limit))
	for _, s := range sessions {
		if s.Archived {
			continue
		}
		out = append(out, s)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func (b *DesktopBridge) toggleMainWindow(showMain func()) {
	if runtime.GOOS == "windows" {
		// Windows 点击托盘图标时任务栏会先抢走焦点，按可见且未最小化判定显隐切换。
		if b.window.IsVisible() && !b.window.IsMinimized() {
			b.window.Hide()
			return
		}
		showMain()
		return
	}
	if b.window.IsVisible() && b.window.IsFocused() {
		b.window.Hide()
		return
	}
	showMain()
}

func (b *DesktopBridge) setupTray(showMain func()) {
	trayIcon := assets.TrayPNG()
	isTemplate := false
	if runtime.GOOS == "darwin" {
		trayIcon = assets.TrayTemplatePNG()
		isTemplate = true
	}
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:             "plume-tray",
		Icon:           trayIcon,
		IconIsTemplate: isTemplate,
		ToolTip:        "Plume",
		Menu:           b.buildTrayMenu(showMain),
	})
	if err != nil {
		return
	}
	b.tray = tray
	// 按 MyGo Tray.OnClick 契约，托盘已挂 Menu 时不注册 OnClick（避免 Linux 降级为双击超时或 macOS 无效注册）。
	b.App.Host.RefreshTray = func() {
		if b.tray != nil {
			b.tray.SetMenu(b.buildTrayMenu(showMain))
		}
	}
}

func (b *DesktopBridge) buildTrayMenu(showMain func()) *mygo.Menu {
	return b.BuildTrayMenuFor(locales.In(mygo.App.Locale()), showMain)
}

func (b *DesktopBridge) BuildTrayMenuFor(m locales.Messages, showMain func()) *mygo.Menu {
	host := b.host.orEmpty()
	v := &view{App: b.App, host: host}
	recent := RecentSessionsForTray(b.App.Sessions, 8)
	var recentItems []*mygo.MenuItem
	if len(recent) == 0 {
		recentItems = []*mygo.MenuItem{{
			Label:    m.TrayNoSessions(),
			Disabled: true,
		}}
	} else {
		for _, s := range recent {
			sid := s.ID
			title := strings.TrimSpace(s.Title)
			if title == "" {
				title = m.TrayNewSessionFallback()
			}
			if r := []rune(title); len(r) > 32 {
				title = string(r[:32]) + "…"
			}
			recentItems = append(recentItems, &mygo.MenuItem{
				Label: title,
				Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					showMain()
					b.window.Update(func() {
						if v.hasBlockingNavModal(true, true) {
							return
						}
						b.App.Settings.SettingsOpen = false
						b.App.Overlays.CmdK.Open = false
						b.App.CloseTransientPopovers()
						b.App.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
						host.OpenSession(sid)
					})
				},
			})
		}
	}

	return mygo.NewMenu([]*mygo.MenuItem{
		{
			Label: m.TrayToggleWindow(),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				b.toggleMainWindow(showMain)
			},
		},
		mygo.Separator(),
		{
			Label:       m.MenuNewChat(),
			Accelerator: "CmdOrCtrl+N",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				showMain()
				b.window.Update(func() {
					if v.hasBlockingNavModal(true, true) {
						return
					}
					b.App.Settings.SettingsOpen = false
					b.App.Overlays.CmdK.Open = false
					b.App.CloseTransientPopovers()
					b.App.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
					host.OpenSession("")
				})
			},
		},
		{
			Label:   m.TrayRecentSessions(),
			Type:    mygo.MenuItemSubmenu,
			Submenu: recentItems,
		},
		{
			Label:       m.MenuCommandPalette(),
			Accelerator: "CmdOrCtrl+K",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				showMain()
				b.window.Update(func() {
					if b.App.Overlays.CmdK.Open {
						b.App.Overlays.CmdK.Open = false
						b.App.Signals.Notify(kit.DomainOverlays)
						return
					}
					if v.hasBlockingNavModal(true, false) {
						return
					}
					b.App.Settings.SettingsOpen = false
					b.App.CloseTransientPopovers()
					b.App.Overlays.CmdK.Open = true
					b.App.Overlays.CmdK.Query = ""
					b.App.Overlays.CmdK.Active = 0
					b.App.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
				})
			},
		},
		{
			Label:       m.MenuSettings(),
			Accelerator: "CmdOrCtrl+,",
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				showMain()
				b.window.Update(func() {
					if v.hasBlockingNavModal(true, true) {
						return
					}
					b.App.Overlays.CmdK.Open = false
					b.App.CloseTransientPopovers()
					b.App.Settings.SettingsOpen = true
					b.App.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
				})
			},
		},
		{
			Label: m.TrayCheckUpdates(),
			Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
				showMain()
				b.window.Update(func() {
					if v.hasBlockingNavModal(true, true) {
						return
					}
					host.OpenAboutAndCheckUpdates()
				})
			},
		},
		mygo.Separator(),
		{
			Label:   m.TrayLaunchAtLogin(),
			Type:    mygo.MenuItemCheckbox,
			Checked: callBool(host.IsOpenAtLogin),
			Click: func(item *mygo.MenuItem, _ *mygo.Window) {
				next := item.Checked
				b.window.Update(func() { host.ToggleOpenAtLogin(next) })
			},
		},
		mygo.Separator(),
		{
			Label: m.TrayQuitApp(),
			Role:  mygo.RoleQuit,
		},
	})
}
