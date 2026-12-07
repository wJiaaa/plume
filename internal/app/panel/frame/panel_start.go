// panel_start.go 将右侧面板框架状态与宿主回调装配进 startpane 子包，驱动居中开始页及其浮层渲染。
package frame

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/panel/frame/startpane"
	"plume/internal/app/panel/git"
	"plume/internal/app/panel/plan"
	"plume/internal/app/panel/preview"
	"plume/internal/app/state"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// isCoreFlatPanelKind 判定平铺在开始页顶部的核心快捷面板，其余第三方/扩展面板自动收纳进「插件 >」子菜单。
func isCoreFlatPanelKind(kind state.PanelTabKind) bool {
	switch kind {
	case state.PanelGit, state.PanelFiles, state.PanelTerminal, state.PanelTasks, state.PanelTrace,
		state.PanelTabKind("browser"), state.PanelTabKind("side-chat"),
		state.PanelTabKind("subagents"), state.PanelTabKind("preview"):
		return true
	default:
		return false
	}
}

func (a *view) buildPanelStartPane(c *ui.Context, tab *state.PanelTab, p theme.Palette) {
	a.buildPanelStartPaneScoped(c, tab, a.currentPanelSessionID(), "", p, nil)
}

func (a *view) buildPanelStartPaneScoped(
	c *ui.Context,
	tab *state.PanelTab,
	sid, keyPrefix string,
	p theme.Palette,
	onLaunch func(state.PanelTabKind),
) {
	a.Panels.StartPane.SyncSession(sid)
	data, host := a.prepareStartPaneView(c, tab, sid, keyPrefix, p, onLaunch)
	startpane.Build(c, p, &a.Panels.StartPane, data, host)
}

func (a *view) buildStartPaneOverlays(c *ui.Context, p theme.Palette) {
	if !a.Panels.StartPane.HasOpenMenu() {
		return
	}
	if !a.Panels.PanelOpen {
		a.Panels.StartPane.CloseMenus()
		return
	}
	tab := a.ActivePanelTab()
	if tab != nil && tab.Kind != state.PanelStart {
		a.Panels.StartPane.CloseMenus()
		return
	}
	sid := a.currentPanelSessionID()
	data, host := a.prepareStartPaneView(c, tab, sid, "", p, nil)
	startpane.BuildOverlays(c, p, &a.Panels.StartPane, data, host)
}

func (a *view) prepareStartPaneView(
	c *ui.Context,
	tab *state.PanelTab,
	sid, keyPrefix string,
	p theme.Palette,
	onLaunch func(state.PanelTabKind),
) (startpane.ViewData, startpane.Host) {
	loc := ""
	if c != nil {
		loc = c.Locale()
	}
	m := locales.In(loc)
	cwd := strings.TrimSpace(a.SessionCWD(sid))
	var pluginSnap state.StartPanePluginSnapshot
	if a.host.CollectStartPanePlugins != nil {
		pluginSnap = a.host.CollectStartPanePlugins(sid, cwd, m)
	}

	entries := a.availablePanelCatalog(sid, m)
	quick := make([]startpane.QuickEntry, 0, len(entries))
	plugins := make([]startpane.PluginMenuItem, 0, len(pluginSnap.RailPages)+2)
	for _, raw := range entries {
		entry := raw
		run := func(ctx *ui.Context) {
			if onLaunch != nil {
				onLaunch(entry.kind)
				return
			}
			a.launchPanelKind(ctx, entry.kind)
		}
		if isCoreFlatPanelKind(entry.kind) {
			quick = append(quick, startpane.QuickEntry{
				Key:          string(entry.kind),
				Title:        entry.title,
				Description:  entry.description,
				Icon:         entry.icon,
				ShortcutHint: entry.shortcutHint,
				OnClick:      run,
			})
		} else {
			plugins = append(plugins, startpane.PluginMenuItem{
				Key:          string(entry.kind),
				Title:        entry.title,
				Description:  entry.description,
				Icon:         entry.icon,
				ShortcutHint: entry.shortcutHint,
				Group:        "panel",
				OnClick:      run,
			})
		}
	}
	for _, rawPage := range pluginSnap.RailPages {
		pg := rawPage
		plugins = append(plugins, startpane.PluginMenuItem{
			Key:   "page-" + pg.ID,
			Title: pg.Title,
			Icon:  pg.Icon,
			Group: "page",
			OnClick: func(ctx *ui.Context) {
				if a.host.OpenRailPage != nil {
					a.host.OpenRailPage(ctx, pg.ID)
				}
			},
		})
	}

	scrollKey := keyPrefix + "panel-start-scroll"
	var startScroll *ui.ScrollState
	if tab != nil {
		scrollKey = fmt.Sprintf("%spanel-start-scroll-%d", keyPrefix, tab.Id)
		startScroll = &tab.StartScroll
	}
	openFile := func(ctx *ui.Context, path string) {
		if a.host.OpenFilePreview != nil {
			a.host.OpenFilePreview(ctx, path)
			return
		}
		preview.OpenFilePreview(a.App, a.host.Preview, ctx, path)
	}
	openPlan := func(ctx *ui.Context, targetSID, reqID, title, filePath, md string) {
		if a.host.OpenPlanPanel != nil {
			a.host.OpenPlanPanel(ctx, targetSID, reqID, title, filePath, md)
			return
		}
		plan.OpenPlanPanel(a.App, a.host.Plan, ctx, targetSID, reqID, title, filePath, md)
	}
	sections := startpane.CollectAllSections(a.App, p, sid, cwd, pluginSnap, startpane.CollectCallbacks{
		LaunchKind: func(ctx *ui.Context, kind state.PanelTabKind) {
			if onLaunch != nil {
				onLaunch(kind)
				return
			}
			a.launchPanelKind(ctx, kind)
		},
		OpenTasksPanel:      a.openTasksPanel,
		OpenGitPanel:        func(ctx *ui.Context) { git.OpenGitPanel(a.App, a.host.Git, ctx) },
		OpenFilePreview:     openFile,
		OpenPlanPanel:       openPlan,
		OpenImagesLightbox:  a.host.OpenImagesLightbox,
		OpenURL:             a.host.OpenURL,
		OpenBrowserOmnibox:  a.host.OpenBrowserOmnibox,
		OpenPullRequest:     a.host.OpenPullRequest,
		OpenSubagentTask:    a.host.OpenSubagentTask,
		OpenSideChatSession: a.host.OpenSideChatSession,
		OpenPreviewArtifact: a.host.OpenPreviewArtifact,
		CanOpenGitPanel:     cwd != "" && !a.isChatWorkspaceWithoutGit(cwd),
	})

	data := startpane.ViewData{
		KeyPrefix:   keyPrefix,
		ScrollKey:   scrollKey,
		Scroll:      startScroll,
		Quick:       quick,
		PluginItems: plugins,
		Sections:    sections,
		Reduced:     a.ReduceMotion(c),
	}
	host := startpane.Host{
		IsSectionHidden: func(id startpane.SectionID) bool {
			return a.Prefs.StartPanePrefs().IsSectionHidden(string(id))
		},
		ToggleSectionHidden: func(id startpane.SectionID) {
			next := a.Prefs.StartPanePrefs().ToggleSectionHidden(string(id))
			a.Prefs.StartPane = &next
			a.SavePreferences()
			if c != nil {
				c.Invalidate()
			}
		},
		ShowAllSections: func() {
			next := a.Prefs.StartPanePrefs().ShowAllSections()
			a.Prefs.StartPane = &next
			a.SavePreferences()
			if c != nil {
				c.Invalidate()
			}
		},
		HiddenCount: func() int {
			return a.Prefs.StartPanePrefs().HiddenCount()
		},
		OpenBrowserOmnibox: func(ctx *ui.Context, raw string) {
			if a.host.OpenBrowserOmnibox != nil {
				a.host.OpenBrowserOmnibox(ctx, sid, cwd, raw)
				return
			}
			a.launchPanelKind(ctx, state.PanelTabKind("browser"))
		},
		OpenPluginMarket: a.host.OpenPluginMarket,
	}
	return data, host
}
