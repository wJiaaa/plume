// settings_extensions.go 承载设置子页（网页搜索、长期记忆与插件详情/外部插件页）的宿主接线。
package dialog

import (
	"errors"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	memset "plume/internal/app/settings/dialog/memory"
	pluginsview "plume/internal/app/settings/dialog/plugins"
	searchset "plume/internal/app/settings/dialog/searchindex"
	stateplugins "plume/internal/app/state/extensions/plugins"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/prefs"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

var errPluginToggleUnavailable = errors.New("plugins: toggle unavailable")

func (a *view) pluginSlots() *PluginSlotsHost {
	if a == nil || a.host == nil {
		return nil
	}
	return a.host.Plugins
}

func (a *view) pluginCatalog(locale string) []stateplugins.PluginOverview {
	if p := a.pluginSlots(); p != nil && p.Catalog != nil {
		return p.Catalog(locales.In(locale))
	}
	return nil
}

func (a *view) hasPluginSettings(pluginID string) bool {
	if a.nativeSettingsBuilder(pluginID) != nil {
		return true
	}
	if p := a.pluginSlots(); p != nil && p.HasSettings != nil && pluginID != "" {
		return p.HasSettings(pluginID)
	}
	return false
}

func (a *view) buildPluginSettingsBody(pluginID string) bool {
	if build := a.nativeSettingsBuilder(pluginID); build != nil {
		build()
		return true
	}
	p := a.pluginSlots()
	if p == nil || p.BuildSettings == nil || !a.hasPluginSettings(pluginID) {
		return false
	}
	p.BuildSettings(pluginID)
	return true
}

func (a *view) webSearchState() *searchset.WebSearchState {
	return a.host.webSearchState()
}

func (a *view) memorySettingsState() *memset.State {
	return a.host.memoryState()
}

func (a *view) deactivateExtSettings() {
	if a.host == nil {
		return
	}
	if a.host.webSearch != nil {
		a.host.webSearch.ResetOverlays()
	}
	if a.host.memory != nil {
		a.host.memory.ResetOverlays()
	}
	a.resetNativeSettingsOverlays()
}

func (a *view) hasExtSettingsChildOverlay() bool {
	return a.hasExtSettingsChildOverlayFor(a.app.Settings.WatchSection(), false)
}

func (a *view) hasExtSettingsChildOverlayFor(sec statenav.SettingsSectionID, blockingOnly bool) bool {
	switch sec {
	case statenav.SecDefaultModels:
		return a.defaultModelsState().HasChildOverlay()
	case statenav.SecWebSearch:
		return a.webSearchState().HasChildOverlay()
	case statenav.SecMemory:
		return a.memorySettingsState().HasChildOverlay()
	default:
		if a.hasNativeSettingsOverlay(sec, blockingOnly) {
			return true
		}
		if pid, ok := pluginIDForSettingsSection(sec); ok {
			if p := a.pluginSlots(); p != nil {
				_ = a.app.PluginsSignals().WatchUIMount()
				if blockingOnly && p.HasModalOverlay != nil {
					return p.HasModalOverlay(pid)
				}
				if p.HasChildOverlay != nil {
					return p.HasChildOverlay(pid)
				}
			}
		}
		return false
	}
}

func pluginIDForSettingsSection(sec statenav.SettingsSectionID) (string, bool) {
	switch sec {
	case statenav.SecPlugins:
		return "", true
	default:
		if pid, ok := strings.CutPrefix(string(sec), externalSettingsSectionPrefix); ok && pid != "" {
			return pid, true
		}
		return "", false
	}
}

func (a *view) webSearchSettingsHost() searchset.WebSearchHost {
	h := searchset.WebSearchHost{
		Reduced: a.app.ReduceMotion(),
		OnOpenURL: func(rawURL string) {
			if err := mygo.Shell.OpenExternal(rawURL); err != nil {
				a.app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
		},
	}
	if a.app.RT != nil && a.app.RT.Ext != nil && a.app.RT.Ext.ExtBundle != nil {
		h.Store = a.app.RT.Ext.ExtBundle.WebSearchStore
	}
	return h
}

func (a *view) runSettingsAsync(work func() error, onDone func(error)) {
	if work == nil {
		return
	}
	// 无活跃 UI 调度器（如无头测试或 RT 未初始化）时同步内联；生产环境经 RT.Spawn 在后台执行设置操作并经 RT.Dispatch 回流主线程。
	if a.app.RT == nil || a.app.RT.DispatchFn() == nil {
		err := work()
		if onDone != nil {
			onDone(err)
		}
		return
	}
	rt := a.app.RT
	rt.Spawn(func() {
		err := work()
		if onDone != nil {
			rt.Dispatch(func() { onDone(err) })
		}
	})
}

func (a *view) memorySettingsHost() memset.Host {
	projects := make([]memset.ProjectChoice, 0, len(a.app.Projects))
	for _, pr := range a.app.Projects {
		projects = append(projects, memset.ProjectChoice{ID: pr.ID, Name: pr.Name, RootPath: pr.Path})
	}
	disabledReason := ""
	if a.host != nil && a.host.MemorySummarizeDisabledReason != nil {
		disabledReason = ui.Untrack(a.host.MemorySummarizeDisabledReason)
	} else if a.app.AgentRuntime.MemoryPreview.SummarizeCap.Tier != "" {
		disabledReason = a.app.AgentRuntime.MemoryPreview.SummarizeDisabledReason()
	}
	h := memset.Host{
		WorkspaceDir: ui.Untrack(a.app.CurrentSessionCWD), Projects: projects, Reduced: a.app.ReduceMotion(),
		AutoSummarizeDisabledReason: disabledReason,
		OnOpenPath: func(path string) {
			a.app.OpenLocalPath(path)
		},
		OnChanged: func() {
			mst := a.memorySettingsState()
			a.app.Settings.SetMemorySettings(mst.Settings.SummarizeModel, mst.Settings.ProjectEnabled && mst.Settings.AutoSummarizeEnabled)
		},
		OnEditPersonalRules: func() { a.switchSettingsSection(statenav.SecPersonalization) },
		RunAsync:            a.runSettingsAsync,
	}
	if a.app.RT != nil && a.app.RT.Ext != nil && a.app.RT.Ext.ExtBundle != nil {
		h.Store = a.app.RT.Ext.ExtBundle.Memory
	}
	return h
}

func (a *view) buildExtOrPluginSettingsSection(sec statenav.SettingsSectionID) {
	c := ui.Current()
	switch sec {
	case statenav.SecWebSearch:
		searchset.BuildWebSearchPage(a.webSearchState(), a.webSearchSettingsHost())
	case statenav.SecMemory:
		memset.BuildMemoryPage(a.memorySettingsState(), a.memorySettingsHost())
	case statenav.SecPlugins:
		a.buildPluginsSettingsPage()
	default:
		if a.buildNativeSettingsSection(sec) {
			return
		}
		if pluginID, ok := strings.CutPrefix(string(sec), externalSettingsSectionPrefix); ok && pluginID != "" {
			icon := icons.Puzzle
			if entry, found := a.findExternalSettingsNavEntry("", pluginID); found && entry.Icon != nil {
				icon = entry.Icon
			}
			pid := pluginID
			title := func() string {
				if entry, found := a.findExternalSettingsNavEntry(c.Locale(), pid); found && entry.Title != "" {
					return entry.Title
				}
				return pid
			}
			intro := func() string {
				if entry, found := a.findExternalSettingsNavEntry(c.Locale(), pid); found {
					return entry.Subtitle
				}
				return ""
			}
			a.buildPluginDrivenSettingsPage(pid, title, intro, locales.SettingsPluginDisabledGeneric, icon, false)
		}
	}
}

func (a *view) buildExtSettingsOverlays() {
	type overlayKey struct {
		open bool
		sec  statenav.SettingsSectionID
	}
	keyMemo := ui.NewMemo(func() overlayKey {
		return overlayKey{open: a.app.Settings.WatchOpen(), sec: a.app.Settings.WatchSection()}
	})
	ui.DynamicOn(keyMemo.Get, func(k overlayKey) {
		if !k.open {
			return
		}
		switch k.sec {
		case statenav.SecGeneral:
			a.buildAlwaysAllowOverlays()
		case statenav.SecDefaultModels:
			a.buildDefaultModelsSettingsOverlays()
		case statenav.SecWebSearch:
			searchset.BuildWebSearchOverlays(a.webSearchState(), a.webSearchSettingsHost())
		case statenav.SecMemory:
			memset.BuildMemoryOverlays(a.memorySettingsState(), a.memorySettingsHost())
		}
	})
}

func (a *view) pluginsState() *pluginsview.State {
	return a.host.pluginsState()
}

func (a *view) openPluginSettings(pluginID string) {
	a.uiState().ScrollToTop()
	id := strings.TrimSpace(pluginID)
	if id != "" {
		if _, found := a.findExternalSettingsNavEntry("", id); found {
			a.deactivatePluginsSettings()
			a.app.OpenSettings(statenav.SettingsSectionID(externalSettingsSectionPrefix + id))
			return
		}
	}
	a.app.AgentRuntime.SettingsPluginsActive = true
	st := a.pluginsState()
	st.ResetTransient()
	if id != "" {
		st.OpenDetail(id)
	}
	st.Notify()
	a.app.OpenSettings(statenav.SecPlugins)
	a.app.Settings.BumpPluginDetailRev()
}

func (a *view) closePluginDetail() {
	a.pluginsState().CloseDetail()
	a.uiState().ScrollToTop()
	a.app.Settings.BumpPluginDetailRev()
}

func (a *view) deactivatePluginsSettings() {
	a.app.AgentRuntime.SettingsPluginsActive = false
	if a.host != nil && a.host.pluginsView != nil {
		a.host.pluginsView.ResetTransient()
	}
}

func (a *view) pluginsHost() pluginsview.Host {
	h := pluginsview.Host{
		Reduced: a.app.ReduceMotion(),
		Catalog: a.pluginCatalog,
		SetEnabled: func(pluginID string, enabled bool) error {
			p := a.pluginSlots()
			if p == nil || p.SetEnabled == nil {
				return errPluginToggleUnavailable
			}
			return p.SetEnabled(pluginID, enabled)
		},
		SetToolsPinned: func(pluginID string, pinned bool) error {
			p := a.pluginSlots()
			if p == nil || p.SetToolsPinned == nil {
				return errPluginToggleUnavailable
			}
			return p.SetToolsPinned(pluginID, pinned)
		},
		CanRenderSettings: a.hasPluginSettings,
		BuildSettingsBody: a.buildPluginSettingsBody,
		OnOpenDetail: func(string) {
			a.uiState().ScrollToTop()
			a.app.Settings.BumpPluginDetailRev()
		},
		OnCloseDetail: a.closePluginDetail,
		MarketAutoUpdateEnabled: func() bool {
			return a.app.Prefs.MarketAutoUpdateEnabled()
		},
		OnToggleMarketAutoUpdate: func(enabled bool) {
			a.app.Prefs.SetMarketAutoUpdate(prefs.BoolPtr(enabled))
			a.app.SavePreferences()
			if a.app.RT != nil && a.app.RT.Ext != nil && a.app.RT.Ext.MarketAutoUpdater != nil {
				a.app.RT.Ext.MarketAutoUpdater.SetEnabled(enabled)
			}
		},
	}
	return h
}

func (a *view) buildPluginsSettingsPage() {
	st := a.pluginsState()
	if a.app.Settings.SettingsOpen && a.app.Settings.SettingsSection == statenav.SecPlugins && !a.app.AgentRuntime.SettingsPluginsActive {
		a.app.AgentRuntime.SettingsPluginsActive = true
		st.ResetTransient()
	}
	firstSync := true
	ui.Watch(func() [3]uint64 {
		ps := a.app.PluginsSignals()
		return [3]uint64{ps.WatchCatalog(), ps.WatchEngineModels(), ps.WatchLightSlots()}
	}, func(_, _ [3]uint64) {
		if firstSync {
			firstSync = false
			return
		}
		st.Notify()
	})
	pluginsview.BuildPage(st, a.pluginsHost())
}

// isPluginEnabledForSettings 统一判定固定插件设置页的启用态：
// 优先经 Host.Plugins.IsEnabled 判定；未注入时回退扫描统一目录 Catalog，仅 StatusEnabled 视为真实可渲染启用态。
func (a *view) isPluginEnabledForSettings(pluginID string) bool {
	if a == nil || pluginID == "" {
		return false
	}
	p := a.pluginSlots()
	if p == nil {
		return false
	}
	if p.IsEnabled != nil {
		return p.IsEnabled(pluginID)
	}
	for _, item := range a.pluginCatalog("") {
		if item.ID == pluginID {
			// 因为契约目录仅在未停用且无缺失依赖/待授信等阻塞时将 Status 标为 StatusEnabled
			// （不可用状态下 DesiredEnabled 仍可能为 true），所以这里以 StatusEnabled 作为真实可渲染启用态。
			return item.Status == stateplugins.StatusEnabled
		}
	}
	return false
}

func (a *view) buildPluginDrivenSettingsPage(pluginID string, title, intro, disabledMsg func() string, icon *ui.SVG, requireEnabled bool) {
	r := theme.Reader()
	ui.Column().Key("plugin-settings-page-"+pluginID).Style(s.Width(s.Fill), s.Gap(22)).Children(func() {
		table.PageHeader(table.PageHeaderSpec{
			Key:      "plugin-settings-header-" + pluginID,
			Icon:     icon,
			Title:    title,
			Subtitle: intro,
		})
		if (!requireEnabled || a.isPluginEnabledForSettings(pluginID)) && a.buildPluginSettingsBody(pluginID) {
			return
		}
		ui.Row().Key("plugin-settings-disabled-"+pluginID).Style(
			s.Width(s.Fill), s.Padding(theme.Space16), s.Gap(theme.Space12), s.BorderWidth(1), s.Align(s.Center),
			table.SectionCardStyle(r),
		).Children(func() {
			ui.Icon(icon).Style(s.Width(18), s.Height(18), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })), s.NoShrink(true))
			ui.Text(disabledMsg).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0))
			action.Button(action.ButtonSpec{
				Key:   "plugin-open-plugins-" + pluginID,
				Label: locales.SettingsAgentsOpenPlugins,
				Tone:  action.ToneOutline,
				Size:  action.SizeSM,
				OnClick: func() {
					a.switchSettingsSection(statenav.SecPlugins)
				},
			})
		})
	})
}
