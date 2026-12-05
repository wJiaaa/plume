// settings_scripts.go 承载「设置 › 代码与版本控制 › 项目脚本」页及工作树初始化等待条的宿主接线。
package dialog

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	scriptssettings "plume/internal/app/settings/dialog/scripts"
	"plume/internal/app/state"
	statediag "plume/internal/app/state/diagnostics"
	corescripts "plume/internal/core/workspace/project/scripts"
	"plume/internal/ui/tokens/theme"
)

func (a *view) ensureScriptsStore() *corescripts.Store {
	if (a.RT == nil || a.RT.Scripts == nil) && strings.TrimSpace(a.DataDir) != "" {
		a.RT.Scripts = corescripts.NewStore(a.DataDir)
	}
	return a.RT.Scripts
}

func (a *view) deactivateScriptsSettings() {
	a.AgentRuntime.ScriptsSettings.ResetOverlays()
}

func (a *view) openScriptsSettings(projectID string) {
	a.CloseTransientPopovers()
	a.Overlays.CmdKOpen = false
	a.Settings.SettingsOpen = true
	a.Settings.SettingsSection = state.SecScripts
	if pid := strings.TrimSpace(projectID); pid != "" {
		a.AgentRuntime.ScriptsSettings.SelectProject(pid)
	} else if p := a.ProjectForSession(a.CurrentID); p != nil {
		a.AgentRuntime.ScriptsSettings.SelectProject(p.ID)
	} else {
		a.AgentRuntime.ScriptsSettings.SelectGlobal()
	}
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
		if p := a.ProjectForSession(a.CurrentID); p != nil {
			pid = p.ID
		}
	}
	list, _ := store.EffectiveForProject(pid)
	for _, sc := range list {
		if sc.ID == sid {
			a.AgentRuntime.ScriptsSettings.Editor.OpenEdit(sc)
			return
		}
	}
}

func (a *view) scriptsSettingsHost(c *ui.Context) scriptssettings.Host {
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
		Reduced:  a.ReduceMotion(c),
		OnChanged: func() {
			if a.RT.HasDispatch() {
				a.RT.Dispatch(func() {})
			}
		},
	}
}

func (a *view) buildScriptsSettingsPage(c *ui.Context, p theme.Palette) {
	scriptssettings.BuildPage(c, p, &a.AgentRuntime.ScriptsSettings, a.scriptsSettingsHost(c))
}

func (a *view) buildScriptsSettingsOverlays(c *ui.Context, p theme.Palette) {
	st := &a.AgentRuntime.ScriptsSettings
	if !a.Settings.SettingsOpen || a.Settings.SettingsSection != state.SecScripts || !st.HasChildOverlay() {
		return
	}
	scriptssettings.BuildOverlays(c, p, st, a.scriptsSettingsHost(c))
}

func (a *view) buildSetupStatusBar(c *ui.Context, p theme.Palette) {
	bar := &a.AgentRuntime.SetupBar
	if !bar.Active || (bar.SessionID != "" && bar.SessionID != a.CurrentID) {
		return
	}
	now := time.Now()
	if c != nil {
		now = c.Now()
	}
	scriptssettings.BuildSetupStatusBar(c, p, bar, scriptssettings.DefaultLabels(), scriptssettings.Icons{}, now)
}
