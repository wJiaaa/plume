// settings_native_builtins.go 统一分发用量、工作树、内置浏览器与会话状态卡片的原生设置页，供独立入口和插件详情共用。
package dialog

import (
	"cmp"
	"context"
	"errors"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	browserset "plume/internal/app/settings/dialog/browser"
	sessioncardsset "plume/internal/app/settings/dialog/sessioncards"
	usageset "plume/internal/app/settings/dialog/usage"
	worktreeset "plume/internal/app/settings/dialog/worktree"
	"plume/internal/app/state"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

func (a *view) nativeSettingsBuilder(pluginID string) func() {
	switch pluginID {
	case sessioncardsset.PluginID:
		return func() {
			sessioncardsset.BuildPage(sessioncardsset.Host{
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
	}
	return nil
}

func (a *view) buildNativeSettingsSection(sec state.SettingsSectionID) bool {
	switch sec {
	case state.SecWorktree:
		a.buildPluginDrivenSettingsPage(worktreeset.PluginID, locales.SettingsNavWorktree, locales.SettingsWorktreeIntro, locales.SettingsPluginDisabledGeneric, icons.GitFork, true)
	case state.SecUsage:
		a.buildPluginDrivenSettingsPage(usageset.PluginID, locales.SettingsNavUsage, locales.SettingsUsageIntro, locales.SettingsPluginDisabledGeneric, icons.BarChart3, true)
	case state.SecBrowser:
		a.buildPluginDrivenSettingsPage(browserset.PluginID, locales.SettingsNavBrowser, locales.SettingsBrowserIntro, locales.SettingsPluginDisabledGeneric, icons.Compass, true)
	default:
		return false
	}
	return true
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
}

func (a *view) hasNativeSettingsOverlay(sec state.SettingsSectionID, blockingOnly bool) bool {
	switch sec {
	case state.SecUsage:
		return !blockingOnly && a.usageSettingsState().HasChildOverlay()
	case state.SecWorktree:
		return a.worktreeSettingsState().HasChildOverlay()
	case state.SecBrowser:
		return a.browserSettingsState().HasChildOverlay()
	case state.SecPlugins:
		_ = a.app.Settings.WatchPluginDetailRev()
		switch a.pluginsState().SelectedPluginID {
		case usageset.PluginID:
			return !blockingOnly && a.usageSettingsState().HasChildOverlay()
		case worktreeset.PluginID:
			return a.worktreeSettingsState().HasChildOverlay()
		case browserset.PluginID:
			return a.browserSettingsState().HasChildOverlay()
		}
	}
	return false
}

func (a *view) nativeSettingsShown(sec state.SettingsSectionID, pluginID string) bool {
	if !a.app.Settings.WatchOpen() {
		return false
	}
	switch a.app.Settings.WatchSection() {
	case sec:
		return true
	case state.SecPlugins:
		_ = a.app.Settings.WatchPluginDetailRev()
		return a.pluginsState().SelectedPluginID == pluginID
	}
	return false
}

func (a *view) worktreeSettingsState() *worktreeset.State {
	return a.host.worktreeState()
}

func (a *view) worktreeSettingsHost() worktreeset.Host {
	h := worktreeset.Host{
		BaseCtx:           a.nativeSettingsContext,
		Shown:             func() bool { return a.nativeSettingsShown(state.SecWorktree, worktreeset.PluginID) },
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
		Shown:   func() bool { return a.nativeSettingsShown(state.SecUsage, usageset.PluginID) },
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
		h.Shown = func() bool { return a.nativeSettingsShown(state.SecBrowser, browserset.PluginID) }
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
