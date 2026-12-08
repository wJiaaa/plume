// settings_extensions.go 承载 Phase 6 设置子页（钩子、网页搜索、索引库与 LSP、长期记忆与插件详情/外部插件页）的宿主接线。
package dialog

import (
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	hooksset "plume/internal/app/settings/dialog/hooks"
	memset "plume/internal/app/settings/dialog/memory"
	pluginsview "plume/internal/app/settings/dialog/plugins"
	searchset "plume/internal/app/settings/dialog/searchindex"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) memorySettingsState() *memset.State {
	return memset.StateFor(&a.AgentRuntime.SettingsMemory)
}

func (a *view) deactivateExtSettings() {
	hooksset.StateFor(&a.AgentRuntime.SettingsHooks).ResetOverlays()
	searchset.WebSearchStateFor(&a.AgentRuntime.SettingsWebSearch).ResetOverlays()
	searchset.IndexStateFor(&a.AgentRuntime.SettingsIndex).ResetOverlays()
	a.memorySettingsState().ResetOverlays()
}

func isPluginSettingsSection(sec state.SettingsSectionID) bool {
	if strings.HasPrefix(string(sec), externalSettingsSectionPrefix) {
		return true
	}
	switch sec {
	case state.SecAgents, state.SecPlugins, state.SecWorktree, state.SecHosting, state.SecBrowser, state.SecUsage:
		return true
	}
	return false
}

func (a *view) hasExtSettingsChildOverlay() bool {
	switch a.Settings.SettingsSection {
	case state.SecDefaultModels:
		return a.defaultModelsState().HasChildOverlay()
	case state.SecHooks:
		return hooksset.StateFor(&a.AgentRuntime.SettingsHooks).HasChildOverlay()
	case state.SecWebSearch:
		return searchset.WebSearchStateFor(&a.AgentRuntime.SettingsWebSearch).HasChildOverlay()
	case state.SecIndex:
		return searchset.IndexStateFor(&a.AgentRuntime.SettingsIndex).HasChildOverlay()
	case state.SecMemory:
		return a.memorySettingsState().HasChildOverlay()
	default:
		return isPluginSettingsSection(a.Settings.SettingsSection) && a.hasPluginSettingsChildOverlay()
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

func (a *view) hooksSettingsHost() hooksset.Host {
	projects := make([]hooksset.ProjectChoice, 0, len(a.Projects))
	for _, pr := range a.Projects {
		projects = append(projects, hooksset.ProjectChoice{ID: pr.ID, Name: pr.Name, RootPath: pr.Path})
	}
	h := hooksset.Host{
		Projects: projects,
		Reduced:  a.ReduceMotion(),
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
			a.Signals.Notify(kit.DomainSettings)
		},
	}
	if a.RT != nil && a.RT.ExtBundle != nil {
		b := a.RT.ExtBundle
		h.Store = b.HooksStore
		if b.Hooks != nil && b.Hooks.Records() != nil {
			h.RecentRecordsCount = len(b.Hooks.Records().RecentAll())
		}
	}
	return h
}

func (a *view) webSearchSettingsHost() searchset.WebSearchHost {
	h := searchset.WebSearchHost{
		Reduced: a.ReduceMotion(),
		OnOpenURL: func(rawURL string) {
			if err := mygo.Shell.OpenExternal(rawURL); err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
		},
	}
	if a.RT != nil && a.RT.ExtBundle != nil {
		h.Store = a.RT.ExtBundle.WebSearchStore
	}
	return h
}

func (a *view) indexSettingsHost() searchset.IndexHost {
	projects := make([]searchset.ProjectChoice, 0, len(a.Projects))
	for _, pr := range a.Projects {
		projects = append(projects, searchset.ProjectChoice{ID: pr.ID, Name: pr.Name, RootPath: pr.Path})
	}
	h := searchset.IndexHost{
		WorkspaceRoot: a.CurrentSessionCWD(),
		Projects:      projects,
		Reduced:       a.ReduceMotion(),
		OnOpenFileAtLine: func(filePath string, line int) {
			a.Settings.SettingsOpen = false
			a.AgentRuntime.LeaveExtensions()
			a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
			if a.host.OpenFilePreviewAtLine != nil {
				a.host.OpenFilePreviewAtLine(filePath, line)
				return
			}
			if err := mygo.Shell.OpenPath(filePath); err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
		},
		OnCopyText: func(text, toastMsg string) {
			ui.Current().WriteClipboard(text)
			if toastMsg != "" {
				a.PushToast(ui.Toast{Title: toastMsg, Type: "success"})
			}
		},
	}
	if a.RT != nil {
		h.LifeCtx, h.Update = a.RT.LifeCtx, a.RT.DispatchFn()
		if b := a.RT.ExtBundle; b != nil {
			h.Indexer = b.Symbols
			if b.LSP != nil {
				h.ActiveLSPServers = b.LSP.ActiveServers
			}
		}
	}
	return h
}

func (a *view) memorySettingsHost() memset.Host {
	projects := make([]memset.ProjectChoice, 0, len(a.Projects))
	for _, pr := range a.Projects {
		projects = append(projects, memset.ProjectChoice{ID: pr.ID, Name: pr.Name, RootPath: pr.Path})
	}
	disabledReason := ""
	if a.host != nil && a.host.MemorySummarizeDisabledReason != nil {
		disabledReason = a.host.MemorySummarizeDisabledReason()
	} else if a.AgentRuntime.MemoryPreview.SummarizeCap.Tier != "" {
		disabledReason = a.AgentRuntime.MemoryPreview.SummarizeDisabledReason()
	}
	h := memset.Host{
		WorkspaceDir: a.CurrentSessionCWD(), Projects: projects, Reduced: a.ReduceMotion(),
		AutoSummarizeDisabledReason: disabledReason,
		OnOpenPath: func(path string) {
			if err := mygo.Shell.OpenPath(path); err != nil {
				a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
		},
		OnChanged: func() { a.Signals.Notify(kit.DomainSettings) },
	}
	if a.RT != nil && a.RT.ExtBundle != nil {
		h.Store = a.RT.ExtBundle.Memory
	}
	return h
}

func (a *view) buildExtOrPluginSettingsSection(sec state.SettingsSectionID, p theme.Palette, m locales.Messages) {
	switch sec {
	case state.SecHooks:
		hooksset.BuildPage(p, hooksset.StateFor(&a.AgentRuntime.SettingsHooks), a.hooksSettingsHost())
	case state.SecWebSearch:
		searchset.BuildWebSearchPage(p, searchset.WebSearchStateFor(&a.AgentRuntime.SettingsWebSearch), a.webSearchSettingsHost())
	case state.SecIndex:
		searchset.BuildIndexPage(p, searchset.IndexStateFor(&a.AgentRuntime.SettingsIndex), a.indexSettingsHost())
	case state.SecMemory:
		memset.BuildMemoryPage(p, a.memorySettingsState(), a.memorySettingsHost())
	case state.SecPlugins:
		a.buildPluginsSettingsPage(p, m)
	case state.SecAgents:
		a.buildPluginDrivenSettingsPage(p, m, "plume.subagents", m.SettingsNavAgents(), m.SettingsAgentsIntro(), m.SettingsAgentsPluginDisabled(), icons.Bot, true)
	case state.SecWorktree:
		a.buildPluginDrivenSettingsPage(p, m, "plume.worktree", m.SettingsNavWorktree(), m.SettingsWorktreeIntro(), m.SettingsPluginDisabledGeneric(), icons.GitFork, true)
	case state.SecHosting:
		a.buildPluginDrivenSettingsPage(p, m, "plume.pull-requests", m.SettingsNavHosting(), m.SettingsHostingIntro(), m.SettingsPluginDisabledGeneric(), icons.GitPullRequestArrow, true)
	case state.SecBrowser:
		a.buildPluginDrivenSettingsPage(p, m, "plume.browser", m.SettingsNavBrowser(), m.SettingsBrowserIntro(), m.SettingsPluginDisabledGeneric(), icons.Compass, true)
	case state.SecUsage:
		a.buildPluginDrivenSettingsPage(p, m, "plume.usage", m.SettingsNavUsage(), m.SettingsUsageIntro(), m.SettingsPluginDisabledGeneric(), icons.BarChart3, true)
	default:
		if pluginID, ok := strings.CutPrefix(string(sec), externalSettingsSectionPrefix); ok && pluginID != "" {
			title, intro, icon := pluginID, "", icons.Puzzle
			if entry, found := a.findExternalSettingsNavEntry(m, pluginID); found {
				title, intro = entry.Title, entry.Subtitle
				if entry.Icon != nil {
					icon = entry.Icon
				}
			}
			a.buildPluginDrivenSettingsPage(p, m, pluginID, title, intro, m.SettingsPluginDisabledGeneric(), icon, false)
		}
	}
}

func (a *view) buildExtSettingsOverlays(p theme.Palette) {
	c := ui.Current()
	type overlayKey struct {
		open bool
		sec  state.SettingsSectionID
	}
	keyMemo := ui.NewMemo(func() overlayKey {
		_ = a.Signals.Watch(kit.DomainSettings)
		_ = a.Signals.Watch(kit.DomainOverlays)
		return overlayKey{open: a.Settings.SettingsOpen, sec: a.Settings.SettingsSection}
	})
	ui.DynamicOn(keyMemo.Get, func(k overlayKey) {
		if !k.open {
			return
		}
		switch k.sec {
		case state.SecDefaultModels:
			a.buildDefaultModelsSettingsOverlays(p)
		case state.SecHooks:
			hooksset.BuildOverlays(p, hooksset.StateFor(&a.AgentRuntime.SettingsHooks), a.hooksSettingsHost())
		case state.SecWebSearch:
			searchset.BuildWebSearchOverlays(p, searchset.WebSearchStateFor(&a.AgentRuntime.SettingsWebSearch), a.webSearchSettingsHost())
		case state.SecIndex:
			searchset.BuildIndexOverlays(p, searchset.IndexStateFor(&a.AgentRuntime.SettingsIndex), a.indexSettingsHost())
		case state.SecMemory:
			memset.BuildMemoryOverlays(p, a.memorySettingsState(), a.memorySettingsHost())
		default:
			if isPluginSettingsSection(k.sec) && a.RT != nil && a.RT.Plugins != nil {
				ui.Dynamic(func() {
					_ = a.Signals.Watch(kit.DomainSettings)
					_ = a.Signals.Watch(kit.DomainOverlays)
					m := locales.In(c.Locale())
					for _, soc := range a.RT.Plugins.AllSettingsOverlayContributors() {
						if soc.HasSettingsOverlay() {
							soc.BuildSettingsOverlays(p, m)
						}
					}
				})
			}
		}
	})
}

func (a *view) pluginsState() *pluginsview.State {
	return pluginsview.StateFor(&a.AgentRuntime.SettingsPlugins)
}

func (a *view) openPluginSettings(pluginID string) {
	a.Settings.SettingsOpen = true
	a.Settings.SettingsSection = state.SecPlugins
	kit.EnsureScroll(&a.Settings.SettingsScroll).ScrollTo(0, 0)
	a.AgentRuntime.SettingsPluginsActive = true
	st := a.pluginsState()
	st.ResetTransient()
	a.resetPluginSettingsOverlays()
	if id := strings.TrimSpace(pluginID); id != "" {
		st.OpenDetail(id)
	}
	st.Notify()
	a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
}

func (a *view) resetPluginSettingsOverlays() {
	if a.RT == nil || a.RT.Plugins == nil {
		return
	}
	for _, soc := range a.RT.Plugins.AllSettingsOverlayContributors() {
		soc.ResetSettingsOverlays()
	}
}

func (a *view) closePluginDetail() {
	a.pluginsState().CloseDetail()
	kit.EnsureScroll(&a.Settings.SettingsScroll).ScrollTo(0, 0)
	a.resetPluginSettingsOverlays()
	a.Signals.Notify(kit.DomainSettings)
}

func (a *view) activePluginDetailName(m locales.Messages) string {
	if a.Settings.SettingsSection != state.SecPlugins || a.RT == nil || a.RT.Plugins == nil {
		return ""
	}
	if selectedID := a.pluginsState().SelectedID(); selectedID != "" {
		for _, item := range a.RT.Plugins.Catalog(m) {
			if item.ID == selectedID && item.HasSettings {
				return item.Name
			}
		}
	}
	return ""
}

func (a *view) deactivatePluginsSettings() {
	a.AgentRuntime.SettingsPluginsActive = false
	a.pluginsState().ResetTransient()
	a.resetPluginSettingsOverlays()
}

func (a *view) pluginsHost() pluginsview.Host {
	return pluginsview.Host{
		Reduced: a.ReduceMotion(),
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
			a.Signals.Notify(kit.DomainSettings)
			return nil
		},
		BuildSettingsBody: func(pluginID string, p theme.Palette, m locales.Messages) bool {
			if a.RT == nil || a.RT.Plugins == nil {
				return false
			}
			if sc := a.RT.Plugins.SettingsContributorFor(pluginID); sc != nil {
				sc.BuildSettingsBody(p, m)
				return true
			}
			return false
		},
		OnOpenDetail: func(string) {
			kit.EnsureScroll(&a.Settings.SettingsScroll).ScrollTo(0, 0)
			a.resetPluginSettingsOverlays()
			a.Signals.Notify(kit.DomainSettings)
		},
		OnCloseDetail: a.closePluginDetail,
	}
}

func (a *view) buildPluginsSettingsPage(p theme.Palette, m locales.Messages) {
	st := a.pluginsState()
	if a.Settings.SettingsOpen && a.Settings.SettingsSection == state.SecPlugins && !a.AgentRuntime.SettingsPluginsActive {
		a.AgentRuntime.SettingsPluginsActive = true
		st.ResetTransient()
	}
	ui.Watch(func() uint64 { return a.Signals.Watch(kit.DomainPlugins) }, func(_, _ uint64) { st.Notify() })
	pluginsview.BuildPage(p, m, st, a.pluginsHost())
}

func (a *view) buildPluginDrivenSettingsPage(p theme.Palette, m locales.Messages, pluginID, title, intro, disabledMsg string, icon *ui.SVG, requireEnabled bool) {
	ui.Column().Key("plugin-settings-page-"+pluginID).Style(s.Width(s.Fill), s.Gap(theme.Space24)).Children(func() {
		ui.Column().Key("plugin-settings-header-"+pluginID).Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
			ui.Text(title).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
			if intro != "" {
				ui.Text(intro).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(p.InkMuted))
			}
		})
		if a.RT != nil && a.RT.Plugins != nil && (!requireEnabled || a.RT.Plugins.IsEnabled(pluginID)) {
			if sc := a.RT.Plugins.SettingsContributorFor(pluginID); sc != nil {
				sc.BuildSettingsBody(p, m)
				return
			}
		}
		ui.Row().Key("plugin-settings-disabled-"+pluginID).Style(
			s.Width(s.Fill), s.Padding(theme.Space16), s.Gap(theme.Space12),
			s.Radius(p.RCard), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Align(s.Center),
		).Children(func() {
			ui.Icon(icon).Style(s.Width(18), s.Height(18), s.TextColor(p.InkFaint), s.NoShrink(true))
			ui.Text(disabledMsg).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(p.InkMuted), s.Grow(1), s.MinWidth(0))
			action.Button(p, action.ButtonSpec{Key: "plugin-open-plugins-" + pluginID, Label: m.SettingsAgentsOpenPlugins(), Tone: action.ToneOutline, Size: action.SizeSM, OnClick: func() { a.switchSettingsSection(state.SecPlugins) }})
		})
	})
}
