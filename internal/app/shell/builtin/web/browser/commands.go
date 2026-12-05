// commands.go 实现 plume.browser 的 CommandContributor（⌘T / Win Ctrl+T 新建浏览器标签页与 Cmd+K 快捷命令）
// 以及展开或切换右侧内置浏览器面板的宿主辅助方法。
package browser

import (
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/web/browser"
	"plume/internal/ui/tokens/icons"
)

// CmdKEntries 向 Cmd+K 命令面板贡献内置浏览器相关快捷动作。
func (p *Plugin) CmdKEntries(sessionID string, m locales.Messages) []stateplugins.PluginCmdKEntry {
	if !p.enabled.Load() {
		return nil
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" && p.app != nil {
		sid = p.app.ActiveSessionID()
	}
	return []stateplugins.PluginCmdKEntry{
		{
			ID:       "browser.open",
			Group:    m.BrowserPanelTitle(),
			Title:    m.BrowserCmdOpen(),
			Keywords: []string{"browser", "web", "url", "浏览器"},
			Icon:     icons.Compass,
			Run: func(c *ui.Context) {
				p.ensurePanelOpen(sid)
				if c != nil {
					c.Invalidate()
				}
			},
		},
		{
			ID:       "browser.new-tab",
			Group:    m.BrowserPanelTitle(),
			Title:    m.BrowserCmdNewTab(),
			Keywords: []string{"browser", "tab", "new tab", "标签页"},
			Icon:     icons.Plus,
			Run: func(c *ui.Context) {
				p.startNewBlankTab(c, sid)
			},
		},
		{
			ID:       "browser.devtools",
			Group:    m.BrowserPanelTitle(),
			Title:    m.BrowserCmdToggleDevTools(),
			Keywords: []string{"devtools", "inspector", "开发者工具"},
			Icon:     icons.Code2,
			Run: func(_ *ui.Context) {
				p.toggleActiveDevTools(sid)
			},
		},
		{
			ID:       "browser.settings",
			Group:    m.BrowserPanelTitle(),
			Title:    m.BrowserCmdOpenSettings(),
			Keywords: []string{"browser", "settings", "bookmarks", "cookies", "浏览器设置"},
			Icon:     icons.Settings,
			Run: func(c *ui.Context) {
				if p.app != nil {
					p.app.Settings.SettingsSection = state.SecBrowser
					p.app.Settings.SettingsOpen = true
					if c != nil {
						c.Invalidate()
					}
				}
			},
		},
	}
}

// SlashCommands 内置浏览器不注册斜杠命令。
func (*Plugin) SlashCommands(locales.Messages) []commands.Entry { return nil }

// HandleGlobalShortcut 拦截 ⌘T（macOS）/ Ctrl+T（Windows/Linux）并在浏览器面板激活时新建空白标签页。
func (p *Plugin) HandleGlobalShortcut(c *ui.Context, activeSessionID string) bool {
	if !p.enabled.Load() || c == nil || p.app == nil {
		return false
	}
	if !p.isBrowserPanelFocusedOrActive() {
		return false
	}
	mod := ui.Cmd
	if runtime.GOOS != "darwin" {
		mod = ui.Ctrl
	}
	if c.Shortcut(mod, ui.KeyT) {
		targetSID := activeSessionID
		if popSID := p.focusedBrowserPopoutSession(); popSID != "" {
			targetSID = popSID
		}
		p.startNewBlankTab(c, targetSID)
		return true
	}
	return false
}

func (p *Plugin) isBrowserPanelFocusedOrActive() bool {
	if p.app == nil {
		return false
	}
	if p.app.Panels.PanelOpen {
		if active := p.app.ActivePanelTab(); active != nil && string(active.Kind) == domain.PanelKind {
			return true
		}
	}
	for _, pw := range p.app.Panels.PanelWindows {
		if pw != nil && !pw.Closing && pw.Tab != nil && string(pw.Tab.Kind) == domain.PanelKind && pw.Win != nil && pw.Win.IsFocused() {
			return true
		}
	}
	return false
}

func (p *Plugin) focusedBrowserPopoutSession() string {
	if p.app == nil {
		return ""
	}
	for _, pw := range p.app.Panels.PanelWindows {
		if pw != nil && !pw.Closing && pw.Tab != nil && string(pw.Tab.Kind) == domain.PanelKind && pw.Win != nil && pw.Win.IsFocused() {
			return strings.TrimSpace(pw.OwnerSessionID)
		}
	}
	return ""
}

func (p *Plugin) startNewBlankTab(c *ui.Context, sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" && p.app != nil {
		sid = p.app.ActiveSessionID()
	}
	p.ensurePanelOpen(sid)
	p.addrDrafts[sid] = ""
	p.addrFocused[sid] = true
	p.pendingNewTab[sid] = true
	if c != nil {
		c.Invalidate()
	}
}

func (p *Plugin) toggleActiveDevTools(sessionID string) {
	tabs := p.mgr.ListTabs(sessionID)
	for _, t := range tabs {
		if t.ActiveForUser {
			if mp, ok := p.mgr.HandleByID(sessionID, t.ID).(*mygoPage); ok {
				mp.ToggleDevTools()
			}
			return
		}
	}
}

func findOpenBrowserPopout(a *state.App, kind state.PanelTabKind, sid string) *state.PanelPopoutWindow {
	if a == nil {
		return nil
	}
	sid = strings.TrimSpace(sid)
	var fallback *state.PanelPopoutWindow
	for _, pw := range a.Panels.PanelWindows {
		if pw == nil || pw.Closing || pw.Tab == nil || pw.Tab.Kind != kind {
			continue
		}
		if sid != "" && strings.TrimSpace(pw.OwnerSessionID) == sid {
			return pw
		}
		if fallback == nil {
			fallback = pw
		}
	}
	return fallback
}

func (p *Plugin) ensurePanelOpen(sessionID string) {
	if p.app == nil {
		return
	}
	a := p.app
	kind := state.PanelTabKind(domain.PanelKind)
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = a.ActiveSessionID()
	}
	// 若同类型浏览器独立弹出窗已存在且未关闭，直接聚焦并刷新该弹出窗，严禁在主窗克隆重复标签引发双窗乒乓。
	if pw := findOpenBrowserPopout(a, kind, sid); pw != nil {
		title := locales.In("").BrowserPanelTitle()
		for _, t := range p.mgr.ListTabs(sid) {
			if t.ActiveForUser && strings.TrimSpace(t.Title) != "" {
				title = t.Title
				break
			}
		}
		pw.Tab.Title = title
		if pw.Win != nil {
			pw.Win.Focus()
			pw.Win.Update(func() {})
		}
		return
	}
	if existing := a.FindPanelTabByKind(kind); existing != nil {
		a.DropActiveStartTab()
		a.Panels.PanelOpen = true
		a.Panels.ActivePanelTabID = existing.Id
		if p.shellHost.SyncCurrentSessionPanelPersistence != nil {
			p.shellHost.SyncCurrentSessionPanelPersistence()
		}
		return
	}
	a.Panels.NextPanelTabID++
	tab := &state.PanelTab{
		Id:    a.Panels.NextPanelTabID,
		Kind:  kind,
		Title: locales.In("").BrowserPanelTitle(),
	}
	a.Panels.PanelOpen = true
	a.InsertPanelTab(tab)
	if p.shellHost.SyncCurrentSessionPanelPersistence != nil {
		p.shellHost.SyncCurrentSessionPanelPersistence()
	}
}
