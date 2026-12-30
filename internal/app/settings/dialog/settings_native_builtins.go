// settings_native_builtins.go 统一分发用量、工作树、内置浏览器、会话状态卡片及 4 套协作原生模块的设置页，供独立入口和插件详情共用。
package dialog

import (
	"cmp"
	"context"
	"errors"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	browserset "plume/internal/app/settings/dialog/browser"
	collabset "plume/internal/app/settings/dialog/collab"
	subagentset "plume/internal/app/settings/dialog/subagents"
	usageset "plume/internal/app/settings/dialog/usage"
	worktreeset "plume/internal/app/settings/dialog/worktree"
	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

func (a *view) nativeSettingsBuilder(pluginID string) func() {
	switch pluginID {
	case collabset.SessionCardsPluginID:
		return func() {
			collabset.BuildSessionCardsPage(collabset.SessionCardsHost{
				Prefs:           &a.app.Prefs,
				SavePreferences: a.app.SavePreferences,
			})
		}
	case usageset.PluginID:
		return func() { usageset.BuildPage(a.usageSettingsState(), a.usageSettingsHost()) }
	case worktreeset.PluginID:
		return func() { worktreeset.BuildPage(a.worktreeSettingsState(), a.worktreeSettingsHost()) }
	case browserset.PluginID:
		return func() { browserset.BuildPage(a.browserSettingsState(), a.browserSettingsHost()) }
	case collabset.SessionsPluginID:
		return func() { collabset.BuildSessionsPage(a.sessionsSettingsHost()) }
	case collabset.SpawnSessionPluginID:
		return func() { collabset.BuildSpawnSessionPage(a.spawnSettingsHost()) }
	case collabset.SideChatPluginID:
		return func() { collabset.BuildSideChatPage(a.sideChatSettingsHost()) }
	case subagentset.PluginID:
		return func() { subagentset.BuildPage(a.subagentsSettingsState(), a.subagentsSettingsHost()) }
	}
	return nil
}

func (a *view) buildNativeSettingsSection(sec statenav.SettingsSectionID) bool {
	switch sec {
	case statenav.SecWorktree:
		a.buildPluginDrivenSettingsPage(worktreeset.PluginID, locales.SettingsNavWorktree, locales.SettingsWorktreeIntro, locales.SettingsPluginDisabledGeneric, icons.GitFork, true)
	case statenav.SecUsage:
		a.buildPluginDrivenSettingsPage(usageset.PluginID, locales.SettingsNavUsage, locales.SettingsUsageIntro, locales.SettingsPluginDisabledGeneric, icons.BarChart3, true)
	case statenav.SecBrowser:
		a.buildPluginDrivenSettingsPage(browserset.PluginID, locales.SettingsNavBrowser, locales.SettingsBrowserIntro, locales.SettingsPluginDisabledGeneric, icons.Compass, true)
	case statenav.SecAgents:
		a.buildPluginDrivenSettingsPage(subagentset.PluginID, locales.SettingsNavAgents, locales.SettingsAgentsIntro, locales.SettingsAgentsPluginDisabled, icons.Bot, false)
	default:
		return false
	}
	return true
}

func (a *view) buildSpawnGeneralSettingsRow() {
	collabset.BuildSpawnSessionGeneralRow(a.spawnSettingsHost())
}

func (a *view) resetNativeSettingsOverlays() {
	if a.host.usage != nil {
		a.host.usage.ResetOverlays()
	}
	if a.host.worktree != nil {
		a.host.worktree.ResetOverlays()
	}
	if a.host.browser != nil {
		a.host.browser.ResetOverlays()
	}
	if a.host.subagents != nil {
		a.host.subagents.ResetOverlays()
	}
	if a.host.sideChat != nil {
		a.host.sideChat.ResetOverlays()
	}
}

func (a *view) hasNativeSettingsOverlay(sec statenav.SettingsSectionID, blockingOnly bool) bool {
	switch sec {
	case statenav.SecUsage:
		return !blockingOnly && a.usageSettingsState().HasChildOverlay()
	case statenav.SecWorktree:
		return a.worktreeSettingsState().HasChildOverlay()
	case statenav.SecBrowser:
		return a.browserSettingsState().HasChildOverlay()
	case statenav.SecAgents:
		return a.subagentsSettingsState().HasChildOverlay()
	case statenav.SecPlugins:
		_ = a.app.Settings.WatchPluginDetailRev()
		switch a.pluginsState().SelectedPluginID {
		case usageset.PluginID:
			return !blockingOnly && a.usageSettingsState().HasChildOverlay()
		case worktreeset.PluginID:
			return a.worktreeSettingsState().HasChildOverlay()
		case browserset.PluginID:
			return a.browserSettingsState().HasChildOverlay()
		case subagentset.PluginID:
			return a.subagentsSettingsState().HasChildOverlay()
		case collabset.SideChatPluginID:
			return a.sideChatSettingsState().HasChildOverlay()
		}
	}
	return false
}

func (a *view) nativeSettingsShown(sec statenav.SettingsSectionID, pluginID string) bool {
	if !a.app.Settings.WatchOpen() {
		return false
	}
	switch a.app.Settings.WatchSection() {
	case sec:
		return true
	case statenav.SecPlugins:
		_ = a.app.Settings.WatchPluginDetailRev()
		return a.pluginsState().SelectedPluginID == pluginID
	}
	return false
}

func (a *view) sessionsSettingsHost() collabset.SessionsHost {
	var h collabset.SessionsHost
	if a.host != nil {
		h = a.host.SessionsSettings
	}
	if h.WatchRev == nil {
		h.WatchRev = func() uint64 { return a.app.PluginsSignals().WatchCatalog() }
	}
	return h
}

func (a *view) spawnSettingsHost() collabset.SpawnSessionHost {
	var h collabset.SpawnSessionHost
	if a.host != nil {
		h = a.host.SpawnSettings
	}
	if h.OffersEnabled == nil {
		h.OffersEnabled = a.app.Prefs.SpawnOffersEnabled
	}
	if h.SetOffersEnabled == nil {
		h.SetOffersEnabled = func(on bool) {
			a.app.Prefs.SetSpawnOffersEnabled(on)
			a.app.SavePreferences()
		}
	}
	if h.NotifyToast == nil {
		h.NotifyToast = func(level, title, body string) {
			a.app.PushToast(ui.Toast{Title: title, Description: body, Type: level})
		}
	}
	return h
}

func (a *view) sideChatSettingsState() *collabset.SideChatState {
	return a.host.sideChatState()
}

func (a *view) sideChatSettingsHost() collabset.SideChatHost {
	return collabset.SideChatHost{
		State: a.sideChatSettingsState(),
		Models: func() []kit.ModelPickerOption {
			_ = a.app.ModelCatalogRev()
			return state.ComposerModelPickerOptions(a.app.Models())
		},
		DefaultModel: a.app.Prefs.SideChatDefaultModel,
		SetDefaultModel: func(modelID string) error {
			return a.saveSideChatDefaultModel(modelID)
		},
		ConfirmCloseTab: a.app.Prefs.SideChatConfirmCloseTab,
		SetConfirmCloseTab: func(confirm bool) error {
			a.app.Prefs.SetSideChatConfirmCloseTab(confirm)
			a.app.SavePreferences()
			return nil
		},
		FollowMainHint: func() string {
			_ = a.app.ModelCatalogRev()
			if m, ok := a.app.ActiveModel(); ok {
				return cmp.Or(strings.TrimSpace(m.Name), strings.TrimSpace(m.ModelID), strings.TrimSpace(m.Id))
			}
			return ""
		},
	}
}

func (a *view) subagentsSettingsState() *subagentset.State {
	return a.host.subagentsState()
}

func (a *view) subagentsSettingsHost() subagentset.Host {
	var h subagentset.Host
	if a.host != nil {
		h = a.host.SubagentsSettings
	}
	if h.BaseCtx == nil {
		h.BaseCtx = a.nativeSettingsContext
	}
	if h.Shown == nil {
		h.Shown = func() bool { return a.nativeSettingsShown(statenav.SecAgents, subagentset.PluginID) }
	}
	if h.RunAsync == nil {
		h.RunAsync = a.runSettingsAsync
	}
	return h
}

func (a *view) worktreeSettingsState() *worktreeset.State {
	return a.host.worktreeState()
}

func (a *view) worktreeSettingsHost() worktreeset.Host {
	h := worktreeset.Host{
		BaseCtx:           a.nativeSettingsContext,
		Shown:             func() bool { return a.nativeSettingsShown(statenav.SecWorktree, worktreeset.PluginID) },
		WatchWorkspaceRev: a.app.Workspace.WatchWorkspaceRev,
		ProjectNames: func() map[string]string {
			projects := a.app.Projects()
			out := make(map[string]string, len(projects))
			for _, pr := range projects {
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
		RunAsync: a.runSettingsAsync,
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
		BaseCtx: a.nativeSettingsContext,
		Shown:   func() bool { return a.nativeSettingsShown(statenav.SecUsage, usageset.PluginID) },
		NotifyToast: func(level, title, body string) {
			a.app.PushToast(ui.Toast{Title: title, Description: body, Type: level})
		},
		PickExportDir: func(done func(string, error)) {
			a.pickDirForSettings(cmp.Or(strings.TrimSpace(locales.UsageExportCSV()), "Select Directory"), done)
		},
		RunAsync: a.runSettingsAsync,
	}
	if a.app.RT != nil && a.app.RT.Data != nil {
		h.Store = a.app.RT.Data.Store
	}
	return h
}

func (a *view) browserSettingsState() *browserset.State {
	return a.host.browserState()
}

func (a *view) browserSettingsHost() browserset.Host {
	var h browserset.Host
	if a.host != nil {
		h = a.host.BrowserSettings
	}
	if h.BaseCtx == nil {
		h.BaseCtx = a.nativeSettingsContext
	}
	if h.Shown == nil {
		h.Shown = func() bool { return a.nativeSettingsShown(statenav.SecBrowser, browserset.PluginID) }
	}
	if h.RunAsync == nil {
		h.RunAsync = a.runSettingsAsync
	}
	if h.NotifyToast == nil {
		h.NotifyToast = func(level, title, body string) {
			a.app.PushToast(ui.Toast{Title: title, Description: body, Type: level})
		}
	}
	if h.OpenURL == nil {
		h.OpenURL = func(rawURL string) error { return mygo.Shell.OpenExternal(rawURL) }
	}
	return h
}

func (a *view) nativeSettingsContext() context.Context {
	if a.app.RT != nil && a.app.RT.LifeCtx != nil {
		return a.app.RT.LifeCtx
	}
	return context.Background()
}
