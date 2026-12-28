// settings_extensions.go 承载 Phase 6 设置子页（网页搜索、长期记忆与插件详情/外部插件页）的宿主接线。
package dialog

import (
	"cmp"
	"context"
	"errors"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	memset "plume/internal/app/settings/dialog/memory"
	pluginsview "plume/internal/app/settings/dialog/plugins"
	searchset "plume/internal/app/settings/dialog/searchindex"
	usageset "plume/internal/app/settings/dialog/usage"
	worktreeset "plume/internal/app/settings/dialog/worktree"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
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
	if pluginID == usageset.PluginID || pluginID == worktreeset.PluginID {
		return true
	}
	if p := a.pluginSlots(); p != nil && p.HasSettings != nil && pluginID != "" {
		return p.HasSettings(pluginID)
	}
	return false
}

func (a *view) buildPluginSettingsBody(pluginID string) bool {
	if pluginID == usageset.PluginID {
		usageset.BuildPage(a.usageSettingsState(), a.usageSettingsHost())
		return true
	}
	if pluginID == worktreeset.PluginID {
		worktreeset.BuildPage(a.worktreeSettingsState(), a.worktreeSettingsHost())
		return true
	}
	p := a.pluginSlots()
	if p == nil || p.BuildSettings == nil || !a.hasPluginSettings(pluginID) {
		return false
	}
	p.BuildSettings(pluginID)
	return true
}

func (a *view) worktreeSettingsState() *worktreeset.State {
	return a.host.worktreeState()
}

func (a *view) worktreeSettingsHost() worktreeset.Host {
	h := worktreeset.Host{
		BaseCtx: func() context.Context {
			if a.app.RT != nil && a.app.RT.LifeCtx != nil {
				return a.app.RT.LifeCtx
			}
			return context.Background()
		},
		Shown: func() bool {
			if !a.app.Settings.WatchOpen() {
				return false
			}
			sec := a.app.Settings.WatchSection()
			if sec == state.SecWorktree {
				return true
			}
			if sec == state.SecPlugins {
				_ = a.app.Settings.WatchPluginDetailRev()
				return a.pluginsState().SelectedPluginID == worktreeset.PluginID
			}
			return false
		},
		WatchWorkspaceRev: a.app.Workspace.WatchWorkspaceRev,
		ProjectNames: func() map[string]string {
			out := make(map[string]string, len(a.app.Projects))
			for _, pr := range a.app.Projects {
				if pr.ID != "" {
					out[pr.ID] = pr.Name
				}
			}
			return out
		},
		PickRootDir: func(done func(string, error)) {
			a.pickDirForSettings(cmp.Or(strings.TrimSpace(locales.WtSettingsRootChoose()), "Select Directory"), done)
		},
		NotifyToast: func(level, title, body string) {
			a.app.PushToast(ui.Toast{Title: title, Description: body, Type: level})
		},
		RunAsync: func(work func() error, onDone func(error)) {
			if work == nil {
				return
			}
			// 无活跃 UI 调度器（如无头单测）时同步内联；生产环境经 RT.Spawn 后台执行并经 RT.Dispatch 回流主线程。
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
		},
	}
	if a.host != nil {
		h.Worktree = a.host.Worktree
		h.ActiveSessionIDs = a.host.ActiveWorktreeSessionIDs
		h.IsSessionRunning = a.host.IsWorktreeSessionRunning
		h.RevealRoot = a.host.RevealWorktreeRoot
		h.OnMutated = a.host.OnWorktreeMutated
	}
	return h
}

func (a *view) pickDirForSettings(title string, done func(string, error)) {
	if done == nil {
		return
	}
	dlg := a.app.Host.OpenDirDialog
	if dlg == nil {
		err := errors.New("directory dialog unavailable")
		a.app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		done("", err)
		return
	}
	open := func() (string, error) {
		paths, err := dlg(mygo.OpenDialogOptions{Title: title, Directory: true})
		if err != nil || len(paths) == 0 {
			return "", err
		}
		return strings.TrimSpace(paths[0]), nil
	}
	if a.app.RT == nil || a.app.RT.DispatchFn() == nil {
		picked, err := open()
		if err != nil {
			a.app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		}
		done(picked, err)
		return
	}
	rt := a.app.RT
	app := a.app
	rt.Spawn(func() {
		picked, err := open()
		rt.Dispatch(func() {
			if err != nil {
				app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			}
			done(picked, err)
		})
	})
}

func (a *view) usageSettingsState() *usageset.State {
	return a.host.usageState()
}

func (a *view) usageSettingsHost() usageset.Host {
	h := usageset.Host{
		BaseCtx: func() context.Context {
			if a.app.RT != nil && a.app.RT.LifeCtx != nil {
				return a.app.RT.LifeCtx
			}
			return context.Background()
		},
		Shown: func() bool {
			if !a.app.Settings.WatchOpen() {
				return false
			}
			sec := a.app.Settings.WatchSection()
			if sec == state.SecUsage {
				return true
			}
			if sec == state.SecPlugins {
				_ = a.app.Settings.WatchPluginDetailRev()
				return a.pluginsState().SelectedPluginID == usageset.PluginID
			}
			return false
		},
		NotifyToast: func(level, title, body string) {
			a.app.PushToast(ui.Toast{Title: title, Description: body, Type: level})
		},
		PickExportDir: func(done func(string, error)) {
			a.pickDirForSettings(cmp.Or(strings.TrimSpace(locales.UsageExportCSV()), "Select Directory"), done)
		},
		RunAsync: func(work func() error, onDone func(error)) {
			if work == nil {
				return
			}
			// 无活跃 UI 调度器（如无头单测）时同步内联；生产环境经 RT.Spawn 后台执行并经 RT.Dispatch 回流主线程。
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
		},
	}
	if a.app.RT != nil && a.app.RT.Data != nil {
		h.Store = a.app.RT.Data.Store
	}
	return h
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
	if a.host.usage != nil {
		a.host.usage.ResetOverlays()
	}
	if a.host.worktree != nil {
		a.host.worktree.ResetOverlays()
	}
}

func (a *view) hasExtSettingsChildOverlay() bool {
	return a.hasExtSettingsChildOverlayFor(a.app.Settings.WatchSection(), false)
}

func (a *view) hasExtSettingsChildOverlayFor(sec state.SettingsSectionID, blockingOnly bool) bool {
	switch sec {
	case state.SecDefaultModels:
		return a.defaultModelsState().HasChildOverlay()
	case state.SecWebSearch:
		return a.webSearchState().HasChildOverlay()
	case state.SecMemory:
		return a.memorySettingsState().HasChildOverlay()
	case state.SecUsage:
		return !blockingOnly && a.usageSettingsState().HasChildOverlay()
	case state.SecWorktree:
		return a.worktreeSettingsState().HasChildOverlay()
	default:
		if sec == state.SecPlugins {
			_ = a.app.Settings.WatchPluginDetailRev()
			sel := a.pluginsState().SelectedPluginID
			if !blockingOnly && sel == usageset.PluginID && a.usageSettingsState().HasChildOverlay() {
				return true
			}
			if sel == worktreeset.PluginID && a.worktreeSettingsState().HasChildOverlay() {
				return true
			}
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

func pluginIDForSettingsSection(sec state.SettingsSectionID) (string, bool) {
	switch sec {
	case state.SecAgents:
		return "plume.subagents", true
	case state.SecBrowser:
		return "plume.browser", true
	case state.SecPlugins:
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
		RunAsync: func(work func() error, onDone func(error)) {
			if work == nil {
				return
			}
			// 无活跃 UI 调度器（如无头测试或 RT 未初始化）时同步内联；生产环境经 RT.Spawn 在后台执行磁盘清空并经 RT.Dispatch 回流主线程。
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
		},
	}
	if a.app.RT != nil && a.app.RT.Ext != nil && a.app.RT.Ext.ExtBundle != nil {
		h.Store = a.app.RT.Ext.ExtBundle.Memory
	}
	return h
}

func (a *view) buildExtOrPluginSettingsSection(sec state.SettingsSectionID) {
	c := ui.Current()
	switch sec {
	case state.SecWebSearch:
		searchset.BuildWebSearchPage(a.webSearchState(), a.webSearchSettingsHost())
	case state.SecMemory:
		memset.BuildMemoryPage(a.memorySettingsState(), a.memorySettingsHost())
	case state.SecPlugins:
		a.buildPluginsSettingsPage()
	case state.SecAgents:
		a.buildPluginDrivenSettingsPage("plume.subagents", locales.SettingsNavAgents, locales.SettingsAgentsIntro, locales.SettingsAgentsPluginDisabled, icons.Bot, true)
	case state.SecWorktree:
		a.buildPluginDrivenSettingsPage(worktreeset.PluginID, locales.SettingsNavWorktree, locales.SettingsWorktreeIntro, locales.SettingsPluginDisabledGeneric, icons.GitFork, true)
	case state.SecBrowser:
		a.buildPluginDrivenSettingsPage("plume.browser", locales.SettingsNavBrowser, locales.SettingsBrowserIntro, locales.SettingsPluginDisabledGeneric, icons.Compass, true)
	case state.SecUsage:
		a.buildPluginDrivenSettingsPage(usageset.PluginID, locales.SettingsNavUsage, locales.SettingsUsageIntro, locales.SettingsPluginDisabledGeneric, icons.BarChart3, true)
	default:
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
		sec  state.SettingsSectionID
	}
	keyMemo := ui.NewMemo(func() overlayKey {
		return overlayKey{open: a.app.Settings.WatchOpen(), sec: a.app.Settings.WatchSection()}
	})
	ui.DynamicOn(keyMemo.Get, func(k overlayKey) {
		if !k.open {
			return
		}
		switch k.sec {
		case state.SecGeneral:
			a.buildAlwaysAllowOverlays()
		case state.SecDefaultModels:
			a.buildDefaultModelsSettingsOverlays()
		case state.SecWebSearch:
			searchset.BuildWebSearchOverlays(a.webSearchState(), a.webSearchSettingsHost())
		case state.SecMemory:
			memset.BuildMemoryOverlays(a.memorySettingsState(), a.memorySettingsHost())
		}
	})
}

func (a *view) pluginsState() *pluginsview.State {
	return a.host.pluginsState()
}

func (a *view) openPluginSettings(pluginID string) {
	kit.EnsureScroll(&a.app.Settings.SettingsScroll).ScrollTo(0, 0)
	id := strings.TrimSpace(pluginID)
	if id != "" {
		if _, found := a.findExternalSettingsNavEntry("", id); found {
			a.deactivatePluginsSettings()
			a.app.OpenSettings(state.SettingsSectionID(externalSettingsSectionPrefix + id))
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
	a.app.OpenSettings(state.SecPlugins)
	a.app.Settings.BumpPluginDetailRev()
}

func (a *view) closePluginDetail() {
	a.pluginsState().CloseDetail()
	kit.EnsureScroll(&a.app.Settings.SettingsScroll).ScrollTo(0, 0)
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
			if err := p.SetEnabled(pluginID, enabled); err != nil {
				return err
			}
			if pluginID == "plume.side-chat" {
				modelID, _ := a.sideChatDefaultModelValue()
				a.app.Settings.SetSideChatSettings(modelID, enabled)
			}
			return nil
		},
		CanRenderSettings: a.hasPluginSettings,
		BuildSettingsBody: a.buildPluginSettingsBody,
		OnOpenDetail: func(string) {
			kit.EnsureScroll(&a.app.Settings.SettingsScroll).ScrollTo(0, 0)
			a.app.Settings.BumpPluginDetailRev()
		},
		OnCloseDetail: a.closePluginDetail,
		MarketAutoUpdateEnabled: func() bool {
			return a.app.Prefs.MarketAutoUpdateEnabled()
		},
		OnToggleMarketAutoUpdate: func(enabled bool) {
			a.app.Prefs.SetMarketAutoUpdate(state.BoolPtr(enabled))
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
	if a.app.Settings.SettingsOpen && a.app.Settings.SettingsSection == state.SecPlugins && !a.app.AgentRuntime.SettingsPluginsActive {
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
					a.switchSettingsSection(state.SecPlugins)
				},
			})
		})
	})
}
