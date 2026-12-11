// settings_scripts.go 承载「设置 › 代码与版本控制 › 项目脚本」页及工作树初始化等待条的宿主接线。
package dialog

import (
	"strings"

	"github.com/egoist/mygo/ui"

	scriptssettings "plume/internal/app/settings/dialog/scripts"
	"plume/internal/app/state"
	statediag "plume/internal/app/state/diagnostics"
	"plume/internal/app/state/kit"
	corescripts "plume/internal/core/workspace/project/scripts"
)

func (a *view) ensureScriptsStore() *corescripts.Store {
	if a.RT == nil {
		if strings.TrimSpace(a.DataDir) != "" {
			return corescripts.NewStore(a.DataDir)
		}
		return nil
	}
	if a.RT.Ext.Scripts == nil && strings.TrimSpace(a.DataDir) != "" {
		a.RT.Ext.Scripts = corescripts.NewStore(a.DataDir)
	}
	return a.RT.Ext.Scripts
}

func (a *view) deactivateScriptsSettings() {
	a.AgentRuntime.ScriptsSettings.ResetOverlays()
	scriptssettings.Notify(&a.AgentRuntime.ScriptsSettings)
}

func (a *view) openScriptsSettings(projectID string) {
	a.CloseTransientPopovers()
	a.Overlays.CmdK.Open = false
	a.Settings.SettingsOpen = true
	a.Settings.SettingsSection = state.SecScripts
	if pid := strings.TrimSpace(projectID); pid != "" {
		a.AgentRuntime.ScriptsSettings.SelectProject(pid)
	} else if pr := a.ProjectForSession(a.CurrentID); pr != nil {
		a.AgentRuntime.ScriptsSettings.SelectProject(pr.ID)
	} else {
		a.AgentRuntime.ScriptsSettings.SelectGlobal()
	}
	scriptssettings.Notify(&a.AgentRuntime.ScriptsSettings)
	a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
}

func (a *view) openScriptEditor(projectID, scriptID string) {
	a.openScriptsSettings(projectID)
	sid := strings.TrimSpace(scriptID)
	if sid == "" {
		return
	}
	store := a.ensureScriptsStore()
	if store == nil {
		return
	}
	pid := strings.TrimSpace(projectID)
	if pid == "" {
		if pr := a.ProjectForSession(a.CurrentID); pr != nil {
			pid = pr.ID
		}
	}
	list, _ := store.EffectiveForProject(pid)
	for _, sc := range list {
		if sc.ID == sid {
			a.AgentRuntime.ScriptsSettings.Editor.OpenEdit(sc)
			scriptssettings.Notify(&a.AgentRuntime.ScriptsSettings)
			a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
			return
		}
	}
}

func (a *view) scriptsSettingsHost() scriptssettings.Host {
	choices := make([]statediag.ProjectChoice, 0, len(a.Projects))
	for _, pr := range a.Projects {
		choices = append(choices, statediag.ProjectChoice{
			ID:       pr.ID,
			Name:     pr.Name,
			RootPath: pr.Path,
		})
	}
	return scriptssettings.Host{
		Store:    a.ensureScriptsStore(),
		Projects: choices,
		Reduced:  a.ReduceMotion(),
		OnChanged: func() {
			a.Signals.Notify(kit.DomainSettings)
		},
	}
}

func (a *view) buildScriptsSettingsPage() {
	scriptssettings.BuildPage(&a.AgentRuntime.ScriptsSettings, a.scriptsSettingsHost())
}

func (a *view) buildScriptsSettingsOverlays() {
	active := ui.NewMemo(func() bool {
		_ = a.Signals.Watch(kit.DomainSettings)
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.Settings.SettingsOpen && a.Settings.SettingsSection == state.SecScripts
	})
	ui.DynamicOn(active.Get, func(on bool) {
		if !on {
			return
		}
		scriptssettings.BuildOverlays(&a.AgentRuntime.ScriptsSettings, a.scriptsSettingsHost())
	})
}

func (a *view) buildSetupStatusBar() {
	c := ui.Current()
	type setupBarKey struct {
		active     bool
		sessionID  string
		scriptName string
		tabID      string
		startedAt  int64
		hasOpen    bool
	}
	ui.DynamicOn(func() setupBarKey {
		_ = a.Signals.Watch(kit.DomainSettings)
		_ = a.Signals.Watch(kit.DomainOverlays)
		_ = a.Signals.Watch(kit.DomainComposer)
		bar := &a.AgentRuntime.SetupBar
		if !bar.Active || (bar.SessionID != "" && bar.SessionID != a.CurrentID) {
			return setupBarKey{}
		}
		return setupBarKey{
			active:     true,
			sessionID:  bar.SessionID,
			scriptName: bar.ScriptName,
			tabID:      bar.TabID,
			startedAt:  bar.StartedAt.UnixNano(),
			hasOpen:    bar.OnOpenTerminal != nil,
		}
	}, func(k setupBarKey) {
		if !k.active {
			return
		}
		bar := &a.AgentRuntime.SetupBar
		scriptssettings.BuildSetupStatusBar(bar, scriptssettings.Icons{}, c.Now())
	})
}
