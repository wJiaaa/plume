// settings_scripts.go 承载「设置 › 代码与版本控制 › 项目脚本」页及工作树初始化等待条的宿主接线。
package dialog

import (
	"strings"

	"github.com/egoist/mygo/ui"

	scriptssettings "plume/internal/app/settings/dialog/scripts"
	statenav "plume/internal/app/state/interaction/navigation"
	corescripts "plume/internal/core/workspace/project/scripts"
)

func (a *view) ensureScriptsStore() *corescripts.Store {
	if a.app.RT == nil {
		if strings.TrimSpace(a.app.DataDir) != "" {
			return corescripts.NewStore(a.app.DataDir)
		}
		return nil
	}
	if a.app.RT.Ext.Scripts == nil && strings.TrimSpace(a.app.DataDir) != "" {
		a.app.RT.Ext.Scripts = corescripts.NewStore(a.app.DataDir)
	}
	return a.app.RT.Ext.Scripts
}

func (a *view) deactivateScriptsSettings() {
	if a.host == nil || a.host.scripts == nil || !a.host.scripts.HasChildOverlay() {
		return
	}
	a.host.scripts.ResetOverlays()
	a.host.scripts.Notify()
}

func (a *view) openScriptsSettings(projectID string) {
	st := a.scriptsState()
	if pid := strings.TrimSpace(projectID); pid != "" {
		st.SelectProject(pid)
	} else if pr := a.app.ProjectForSession(a.app.CurrentID); pr != nil {
		st.SelectProject(pr.ID)
	} else {
		st.SelectGlobal()
	}
	st.Notify()
	a.app.OpenSettings(statenav.SecScripts)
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
		if pr := a.app.ProjectForSession(a.app.CurrentID); pr != nil {
			pid = pr.ID
		}
	}
	list, _ := store.EffectiveForProject(pid)
	st := a.scriptsState()
	for _, sc := range list {
		if sc.ID == sid {
			st.Editor.OpenEdit(sc)
			st.Notify()
			return
		}
	}
}

func (a *view) scriptsSettingsHost() scriptssettings.Host {
	projects := a.app.Projects()
	choices := make([]scriptssettings.ProjectChoice, 0, len(projects))
	for _, pr := range projects {
		choices = append(choices, scriptssettings.ProjectChoice{
			ID:       pr.ID,
			Name:     pr.Name,
			RootPath: pr.Path,
		})
	}
	return scriptssettings.Host{
		Store:    a.ensureScriptsStore(),
		Projects: choices,
		Reduced:  a.app.ReduceMotion(),
		OnChanged: func() {
			a.app.BumpScriptsRev()
		},
	}
}

func (a *view) buildScriptsSettingsPage() {
	scriptssettings.BuildPage(a.scriptsState(), a.scriptsSettingsHost())
}

func (a *view) buildScriptsSettingsOverlays() {
	active := ui.NewMemo(func() bool {
		return a.app.Settings.WatchOpen() && a.app.Settings.WatchSection() == statenav.SecScripts
	})
	ui.DynamicOn(active.Get, func(on bool) {
		if !on {
			return
		}
		scriptssettings.BuildOverlays(a.scriptsState(), a.scriptsSettingsHost())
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
		bar := &a.app.AgentRuntime.SetupBar
		_ = bar.WatchRev()
		_ = a.app.WatchStageNav()
		if !bar.Active || (bar.SessionID != "" && bar.SessionID != a.app.CurrentID) {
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
		bar := &a.app.AgentRuntime.SetupBar
		scriptssettings.BuildSetupStatusBar(bar, scriptssettings.Icons{}, c.Now())
	})
}
