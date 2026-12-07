// settings_extensions.go 承载 Phase 6 设置子页（钩子、网页搜索、索引库与 LSP、长期记忆与命令增强诊断）的宿主接线。
package dialog

import (
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	commandsview "plume/internal/app/settings/commands"
	hooksset "plume/internal/app/settings/dialog/hooks"
	memset "plume/internal/app/settings/dialog/memory"
	pluginsview "plume/internal/app/settings/dialog/plugins"
	searchset "plume/internal/app/settings/dialog/searchindex"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/commands"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) hooksSettingsState() *hooksset.State {
	return hooksset.StateFor(&a.AgentRuntime.SettingsHooks)
}

func (a *view) webSearchSettingsState() *searchset.WebSearchState {
	return searchset.WebSearchStateFor(&a.AgentRuntime.SettingsWebSearch)
}

func (a *view) indexSettingsState() *searchset.IndexState {
	return searchset.IndexStateFor(&a.AgentRuntime.SettingsIndex)
}

func (a *view) memorySettingsState() *memset.State {
	return memset.StateFor(&a.AgentRuntime.SettingsMemory)
}

func (a *view) deactivateExtSettings() {
	a.hooksSettingsState().ResetOverlays()
	a.webSearchSettingsState().ResetOverlays()
	a.indexSettingsState().ResetOverlays()
	a.memorySettingsState().ResetOverlays()
}

func isPluginSettingsSection(sec state.SettingsSectionID) bool {
	if strings.HasPrefix(string(sec), externalSettingsSectionPrefix) {
		return true
	}
	switch sec {
	case state.SecAgents, state.SecPlugins, state.SecWorktree, state.SecHosting, state.SecBrowser, state.SecUsage:
		return true
	default:
		return false
	}
}

func (a *view) hasExtSettingsChildOverlay() bool {
	switch a.Settings.SettingsSection {
	case state.SecDefaultModels:
		return a.defaultModelsState().HasChildOverlay()
	case state.SecHooks:
		return a.hooksSettingsState().HasChildOverlay()
	case state.SecWebSearch:
		return a.webSearchSettingsState().HasChildOverlay()
	case state.SecIndex:
		return a.indexSettingsState().HasChildOverlay()
	case state.SecMemory:
		return a.memorySettingsState().HasChildOverlay()
	default:
		if isPluginSettingsSection(a.Settings.SettingsSection) {
			return a.hasPluginSettingsChildOverlay()
		}
		return false
	}
}

func (a *view) hasPluginSettingsChildOverlay() bool {
	if a.RT == nil || a.RT.Plugins == nil {
		return false
	}
	for _, soc := range a.RT.Plugins.AllSettingsOverlayContributors() {
		if soc.HasSettingsOverlay() {
			return true
		}
	}
	return false
}

func (a *view) hooksSettingsHost(c *ui.Context) hooksset.Host {
	b := a.RT.ExtBundle
	projects := make([]hooksset.ProjectChoice, 0, len(a.Projects))
	for _, pr := range a.Projects {
		projects = append(projects, hooksset.ProjectChoice{ID: pr.ID, Name: pr.Name, RootPath: pr.Path})
	}
	h := hooksset.Host{
		Projects: projects,
		Reduced:  a.ReduceMotion(c),
		OnViewRecords: func() {
			if a.host.OpenHookRunsModal != nil {
				// 设置页为全局运行记录入口，传空 sessionID 展示全部会话记录。
				a.host.OpenHookRunsModal("")
			}
		},
		OnChanged: func() {
			if a.host.RefreshPendingHooks != nil {
				a.host.RefreshPendingHooks(a.CurrentSessionCWD())
			}
			if a.RT.HasDispatch() {
				a.RT.Dispatch(func() {})
			}
		},
	}
	if b != nil {
		h.Store = b.HooksStore
		if b.Hooks != nil && b.Hooks.Records() != nil {
			h.RecentRecordsCount = len(b.Hooks.Records().RecentAll())
		}
	}
	return h
}

func (a *view) webSearchSettingsHost(c *ui.Context) searchset.WebSearchHost {
	h := searchset.WebSearchHost{
		Reduced: a.ReduceMotion(c),
		OnOpenURL: func(rawURL string) {
			if err := mygo.Shell.OpenExternal(rawURL); err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
		},
	}
	if b := a.RT.ExtBundle; b != nil {
		h.Store = b.WebSearchStore
	}
	return h
}

func (a *view) indexSettingsHost(c *ui.Context) searchset.IndexHost {
	projects := make([]searchset.ProjectChoice, 0, len(a.Projects))
	for _, pr := range a.Projects {
		projects = append(projects, searchset.ProjectChoice{ID: pr.ID, Name: pr.Name, RootPath: pr.Path})
	}
	h := searchset.IndexHost{
		WorkspaceRoot: a.CurrentSessionCWD(),
		Projects:      projects,
		Reduced:       a.ReduceMotion(c),
		LifeCtx:       a.RT.LifeCtx,
		Update:        a.RT.DispatchFn(),
		OnOpenFileAtLine: func(filePath string, line int) {
			a.Settings.SettingsOpen = false
			a.AgentRuntime.LeaveExtensions()
			if a.host.OpenFilePreviewAtLine != nil {
				a.host.OpenFilePreviewAtLine(c, filePath, line)
				return
			}
			if err := mygo.Shell.OpenPath(filePath); err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
		},
		OnCopyText: func(text, toastMsg string) {
			c.WriteClipboard(text)
			if toastMsg != "" {
				a.PushToast(ui.Toast{Title: toastMsg, Type: "success"})
			}
		},
	}
	if b := a.RT.ExtBundle; b != nil {
		h.Indexer = b.Symbols
		if b.LSP != nil {
			h.ActiveLSPServers = b.LSP.ActiveServers
		}
	}
	return h
}

func (a *view) memorySettingsHost(c *ui.Context) memset.Host {
	projects := make([]memset.ProjectChoice, 0, len(a.Projects))
	for _, pr := range a.Projects {
		projects = append(projects, memset.ProjectChoice{ID: pr.ID, Name: pr.Name, RootPath: pr.Path})
	}
	h := memset.Host{
		WorkspaceDir: a.CurrentSessionCWD(),
		Projects:     projects,
		Reduced:      a.ReduceMotion(c),
		OnOpenPath: func(path string) {
			if err := mygo.Shell.OpenPath(path); err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
		},
		OnChanged: func() {
			if a.RT.HasDispatch() {
				a.RT.Dispatch(func() {})
			}
		},
	}
	if a.RT != nil && a.RT.ExtBundle != nil {
		h.Store = a.RT.ExtBundle.Memory
	}
	return h
}

func (a *view) buildHooksSettingsPage(c *ui.Context, p theme.Palette) {
	hooksset.BuildPage(c, p, a.hooksSettingsState(), a.hooksSettingsHost(c))
}

func (a *view) buildWebSearchSettingsPage(c *ui.Context, p theme.Palette) {
	searchset.BuildWebSearchPage(c, p, a.webSearchSettingsState(), a.webSearchSettingsHost(c))
}

func (a *view) buildIndexSettingsPage(c *ui.Context, p theme.Palette) {
	searchset.BuildIndexPage(c, p, a.indexSettingsState(), a.indexSettingsHost(c))
}

func (a *view) buildMemorySettingsPage(c *ui.Context, p theme.Palette) {
	memset.BuildMemoryPage(c, p, a.memorySettingsState(), a.memorySettingsHost(c))
}

func (a *view) buildExtSettingsOverlays(c *ui.Context, p theme.Palette) {
	if !a.Settings.SettingsOpen {
		return
	}
	switch a.Settings.SettingsSection {
	case state.SecDefaultModels:
		a.buildDefaultModelsSettingsOverlays(c, p)
	case state.SecHooks:
		if st := a.hooksSettingsState(); st.HasChildOverlay() {
			hooksset.BuildOverlays(c, p, st, a.hooksSettingsHost(c))
		}
	case state.SecWebSearch:
		if st := a.webSearchSettingsState(); st.HasChildOverlay() {
			searchset.BuildWebSearchOverlays(c, p, st, a.webSearchSettingsHost(c))
		}
	case state.SecIndex:
		if st := a.indexSettingsState(); st.HasChildOverlay() {
			searchset.BuildIndexOverlays(c, p, st, a.indexSettingsHost(c))
		}
	case state.SecMemory:
		if st := a.memorySettingsState(); st.HasChildOverlay() {
			memset.BuildMemoryOverlays(c, p, st, a.memorySettingsHost(c))
		}
	default:
		if isPluginSettingsSection(a.Settings.SettingsSection) && a.RT != nil && a.RT.Plugins != nil {
			m := locales.In(c.Locale())
			for _, soc := range a.RT.Plugins.AllSettingsOverlayContributors() {
				if soc.HasSettingsOverlay() {
					soc.BuildSettingsOverlays(c, p, m)
				}
			}
		}
	}
}

func (a *view) buildCommandDiagnosticsExtras(c *ui.Context, p theme.Palette, st *commandsview.State, host commandsview.Host) {
	if (a.RT == nil || a.RT.ExtBundle == nil) || a.RT.ExtBundle.Commands == nil {
		return
	}
	cwd := commands.IsAbsoluteProject(st.ActiveCWD(host.Projects))
	memset.BuildCommandDiagnosticsSection(c, p, memset.CommandDiagnosticsHost{
		Manager:      a.RT.ExtBundle.Commands,
		AppDataDir:   a.DataDir,
		WorkspaceDir: strings.TrimSpace(cwd),
		OnOpenDir: func(dir string) {
			if err := mygo.Shell.OpenPath(dir); err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
		},
	})
}

func (a *view) pluginsState() *pluginsview.State {
	return pluginsview.StateFor(&a.AgentRuntime.SettingsPlugins)
}

func (a *view) openPluginSettings(pluginID string) {
	a.Settings.SettingsOpen = true
	a.Settings.SettingsSection = state.SecPlugins
	a.Settings.SettingsScroll = ui.ScrollState{}
	a.AgentRuntime.SettingsPluginsActive = true
	st := a.pluginsState()
	st.ResetTransient()
	a.resetPluginSettingsOverlays()
	if id := strings.TrimSpace(pluginID); id != "" {
		st.OpenDetail(id)
	}
}

func (a *view) deactivatePluginsSettings() {
	a.AgentRuntime.SettingsPluginsActive = false
	a.pluginsState().ResetTransient()
	a.resetPluginSettingsOverlays()
}

func (a *view) pluginsHost(c *ui.Context) pluginsview.Host {
	return pluginsview.Host{
		Reduced: a.ReduceMotion(c),
		Catalog: func(m locales.Messages) []stateplugins.PluginOverview {
			if a.RT == nil || a.RT.Plugins == nil {
				return nil
			}
			return a.RT.Plugins.Catalog(m)
		},
		SetEnabled: func(pluginID string, enabled bool) error {
			if a.AgentRuntime.PluginToggleFn != nil {
				return a.AgentRuntime.PluginToggleFn(pluginID, enabled)
			}
			if a.RT == nil || a.RT.Plugins == nil {
				return stateplugins.ErrPluginNotFound
			}
			if err := a.RT.Plugins.SetEnabled(pluginID, enabled, nil); err != nil {
				return err
			}
			a.Prefs.SetPluginEnabled(pluginID, enabled)
			a.SavePreferences()
			return nil
		},
		BuildSettingsBody: func(pluginID string, ctx *ui.Context, p theme.Palette, m locales.Messages) bool {
			if a.RT == nil || a.RT.Plugins == nil {
				return false
			}
			sc := a.RT.Plugins.SettingsContributorFor(pluginID)
			if sc == nil {
				return false
			}
			sc.BuildSettingsBody(ctx, p, m)
			return true
		},
		OnOpenDetail: func(string) {
			a.Settings.SettingsScroll = ui.ScrollState{}
			a.resetPluginSettingsOverlays()
		},
		OnCloseDetail: func() {
			a.closePluginDetail()
		},
	}
}

func (a *view) buildPluginsSettingsPage(c *ui.Context, p theme.Palette, m locales.Messages) {
	st := a.pluginsState()
	if a.Settings.SettingsOpen && a.Settings.SettingsSection == state.SecPlugins && !a.AgentRuntime.SettingsPluginsActive {
		a.AgentRuntime.SettingsPluginsActive = true
		st.ResetTransient()
	}
	pluginsview.BuildPage(c, p, m, st, a.pluginsHost(c))
}

func (a *view) buildAgentsSettingsPage(c *ui.Context, p theme.Palette, m locales.Messages) {
	a.buildPluginDrivenSettingsPageWithDisabled(c, p, m, "plume.subagents", m.SettingsNavAgents(), m.SettingsAgentsIntro(), m.SettingsAgentsPluginDisabled(), icons.Bot)
}

func (a *view) buildPluginDrivenSettingsPage(c *ui.Context, p theme.Palette, m locales.Messages, pluginID, title, intro string, icon *ui.SVG) {
	a.buildPluginDrivenSettingsPageWithDisabled(c, p, m, pluginID, title, intro, m.SettingsPluginDisabledGeneric(), icon)
}

func (a *view) buildPluginDrivenSettingsPageWithDisabled(c *ui.Context, p theme.Palette, m locales.Messages, pluginID, title, intro, disabledMsg string, icon *ui.SVG) {
	ui.Column(c.Key("plugin-settings-page-" + pluginID)).FillWidth().Gap(theme.Space24).Children(func() {
		ui.Column(c.Key("plugin-settings-header-" + pluginID)).FillWidth().Gap(theme.Space4).Children(func() {
			ui.Text(c, title).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			ui.Text(c, intro).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.InkMuted)
		})
		if a.RT != nil && a.RT.Plugins != nil && a.RT.Plugins.IsEnabled(pluginID) {
			if sc := a.RT.Plugins.SettingsContributorFor(pluginID); sc != nil {
				sc.BuildSettingsBody(c, p, m)
				return
			}
		}
		ui.Row(c.Key("plugin-settings-disabled-"+pluginID)).FillWidth().Padding(theme.Space16).Gap(theme.Space12).
			Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icon).Size(18, 18).TextColor(p.InkFaint).Shrink(0)
			ui.Text(c, disabledMsg).FontSize(theme.FontCaption).LineHeight(1.45).
				TextColor(p.InkMuted).Grow(1).MinWidth(0)
			action.Button(c, p, action.ButtonSpec{
				Key:   "plugin-open-plugins-" + pluginID,
				Label: m.SettingsAgentsOpenPlugins(),
				Tone:  action.ToneOutline,
				Size:  action.SizeSM,
				OnClick: func() {
					a.switchSettingsSection(state.SecPlugins)
				},
			})
		})
	})
}
