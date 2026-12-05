// projects_workspace.go 管理项目多目录增删、会话归属变更、工作区切换与 Git/配置异步刷新。
package projects

import (
	"context"
	"plume/internal/app/state"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/sidebar/sessions"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
)

// addFolderToProjectFromDialog 给已有项目追加一个额外源目录。
func (a *view) addFolderToProjectFromDialog(projectID string) {
	dlg := a.OpenDirDialog
	if dlg == nil {
		return
	}
	update := a.Update
	go func() {
		paths, err := dlg(mygo.OpenDialogOptions{
			Title:     locales.ProjectAddFolderDialogTitle(),
			Directory: true,
		})
		if err != nil || len(paths) == 0 {
			return
		}
		dir := paths[0]
		update(func() { a.addFolderToProject(projectID, dir) })
	}()
}

func (a *view) addFolderToProject(projectID, dir string) {
	p, _ := a.FindProject(projectID)
	if p == nil {
		return
	}
	if err := p.AddFolder(dir); err != nil {
		a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		return
	}
	a.saveProjects()
	a.Bus.SyncOpenPanelsWorkspace(true)
	a.PushToast(ui.Toast{Title: locales.ProjectFolderAddedToast(p.Name), Type: "success"})
}

func (a *view) removeFolderFromProject(projectID, dir string) {
	p, _ := a.FindProject(projectID)
	if p == nil {
		return
	}
	if err := p.RemoveFolder(dir); err != nil {
		a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		return
	}
	a.saveProjects()
	a.onWorkspaceChanged()
}

func (a *view) setPrimaryFolder(projectID, dir string) {
	p, _ := a.FindProject(projectID)
	if p == nil {
		return
	}
	if err := p.SetPrimary(dir); err != nil {
		a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		return
	}
	a.saveProjects()
	a.onWorkspaceChanged()
	a.PushToast(ui.Toast{Title: locales.ProjectPrimaryUpdatedToast(), Type: "success"})
}

func (a *view) renameProject(projectID, newName string) {
	p, _ := a.FindProject(projectID)
	trimmed := strings.TrimSpace(newName)
	if p == nil || trimmed == "" || p.Name == trimmed {
		return
	}
	p.Name = trimmed
	a.saveProjects()
}

func (a *view) removeProject(projectID string) {
	_, idx := a.FindProject(projectID)
	if idx < 0 {
		return
	}
	// 移除项目前先归档该项目下全部未归档聊天（静默，不与移除提示重复弹双 Toast）。
	a.archiveProjectSessionsSilent(projectID)
	name := a.Projects[idx].Name
	a.Projects = append(a.Projects[:idx], a.Projects[idx+1:]...)
	if a.Prefs.SelectedProjectID == projectID {
		a.Prefs.SelectedProjectID = ""
		a.SavePreferences()
	}
	if a.ProjectFoldersModal == projectID {
		a.ProjectFoldersModal = ""
	}
	a.saveProjects()
	a.onWorkspaceChanged()
	a.PushToast(ui.Toast{Title: locales.ProjectRemovedToast(name)})
}

func (a *view) newChatInProject(projectID string) {
	if projectID != "" {
		secKey := state.ProjectKeyPrefix + projectID
		if sessions.IsSectionCollapsed(a.App, secKey) {
			sessions.ToggleSectionCollapsed(a.App, secKey)
		}
	}
	if a.Prefs.SelectedProjectID != projectID {
		a.Prefs.SelectedProjectID = projectID
		a.SavePreferences()
	}
	a.Bus.OpenSession("")
	a.onWorkspaceChanged()
}

// selectWorkspaceProject 对齐旧 Plume ProjectPicker：只决定下一段新对话所属的项目，
// 不改动已有会话的归属（移动已有会话由会话菜单「移到项目」负责）。
func (a *view) selectWorkspaceProject(projectID string) {
	if a.Prefs.SelectedProjectID != projectID {
		a.Prefs.SelectedProjectID = projectID
		a.SavePreferences()
	}
	if a.CurrentID != "" {
		a.Bus.DisposeSessionView(a.Draft)
		a.Draft = nil
		a.Bus.OpenSession("")
		return
	}
	if a.Draft != nil {
		a.Bus.DisposeSessionView(a.Draft)
		a.Draft = nil
		a.Bus.ShowSession("")
	}
	a.onWorkspaceChanged()
}

func (a *view) moveSessionToProject(sessionID, projectID string) {
	if sessions.HasRunningSessionOrSubsessions(a.App, sessionID) {
		a.PushToast(ui.Toast{Title: locales.SessionMoveRunningDeniedToast(), Type: "error"})
		return
	}
	cwd := ""
	if p, _ := a.FindProject(projectID); p != nil {
		cwd = p.Path
	} else {
		projectID = ""
	}
	for i := range a.Sessions {
		if a.Sessions[i].ID == sessionID {
			a.Sessions[i].ProjectID = projectID
			// 移出项目（projectID == ""）时保留原工作目录，不清空 CWD。
			if projectID != "" && cwd != "" {
				a.Sessions[i].CWD = cwd
			}
			break
		}
	}
	if a.CurrentID == sessionID {
		a.onWorkspaceChanged()
	}
	if a.Store == nil {
		return
	}
	store, update := a.Store, a.Update
	go func() {
		updated, err := store.MoveToProject(context.Background(), sessionID, projectID, cwd)
		update(func() {
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.ProjectMoveSessionFailedToast(err.Error()), Type: "error"})
				a.Bus.ReloadSessions()
				return
			}
			sessions.ReplaceSessionSummary(a.App, updated)
		})
	}()
}

func (a *view) archiveProjectSessionsSilent(projectID string) int {
	count := 0
	for _, s := range a.Sessions {
		if !s.Archived && s.ProjectID == projectID {
			sessions.SetSessionArchived(a.App, s.ID, true)
			count++
		}
	}
	if count > 0 && a.Prefs.CollapseProjectOnArchive {
		secKey := state.ProjectKeyPrefix + projectID
		if !sessions.IsSectionCollapsed(a.App, secKey) {
			sessions.ToggleSectionCollapsed(a.App, secKey)
		}
	}
	return count
}

func (a *view) archiveProjectSessions(projectID string) {
	if count := a.archiveProjectSessionsSilent(projectID); count > 0 {
		a.PushToast(ui.Toast{Title: locales.ProjectArchivedSessionsToast(count), Type: "success"})
	}
}

// onWorkspaceChanged 在切换会话、切换项目或改项目目录后触发：刷新 Git 状态、项目配置和打开的文件/Git 面板。
func (a *view) onWorkspaceChanged() {
	cwd := a.CurrentSessionCWD()
	if cwd != a.GitStatusPath {
		a.BranchMenuOpen = false
		a.BranchSwitching = false
	}
	a.EnvCard.ResetForSession(a.CurrentID, cwd)
	a.Bus.InvalidateAutocompleteCaches()
	a.Md.ClearImages()
	a.BubbleMD.ClearImages()
	a.ThinkingMD.ClearImages()
	for _, cp := range a.VisiblePanes() {
		cp.Composer.Md.ClearImages()
		cp.Composer.BubbleMD.ClearImages()
		cp.Composer.ThinkingMD.ClearImages()
	}
	a.refreshGitStatusFor(cwd, false)
	a.refreshProjectConfigFor(cwd)
	a.Bus.SyncOpenPanelsWorkspace(false)
}

func (a *view) refreshGitStatusFor(cwd string, force bool) {
	if cwd == "" {
		a.GitStatusPath = ""
		a.GitStatus = nil
		a.GitStatusBusy = false
		a.GitStatusGen++
		return
	}
	if !force && a.GitStatusPath == cwd && (a.GitStatus != nil || a.GitStatusBusy) {
		return
	}
	samePath := a.GitStatusPath == cwd
	a.GitStatusPath = cwd
	if !samePath {
		// 切回已查过的目录时先用最近一次快照顶上，后台静默刷新，避免分支与改动行数晚一帧弹出。
		if cached, ok := a.GitStatusCache[cwd]; ok {
			cp := cached
			a.GitStatus = &cp
		} else {
			a.GitStatus = nil
		}
	}
	a.GitStatusBusy = true
	a.GitStatusGen++
	gen := a.GitStatusGen
	update := a.Update
	go func() {
		st, err := gitutil.Inspect(context.Background(), cwd)
		update(func() {
			if err == nil {
				if a.GitStatusCache == nil {
					a.GitStatusCache = map[string]gitutil.Status{}
				}
				a.GitStatusCache[cwd] = st
				if e := a.WorkspaceCacheEntryFor(cwd); e != nil {
					e.GitStatus = st
					e.HasGit = true
				}
			} else if st.ErrReason != "" {
				if e := a.WorkspaceCacheEntryFor(cwd); e != nil {
					e.GitStatus = st
					e.HasGit = true
				}
			}
			if a.GitStatusGen != gen || a.GitStatusPath != cwd {
				return
			}
			a.GitStatusBusy = false
			if err != nil {
				delete(a.GitStatusCache, cwd)
				if st.ErrReason != "" {
					cp := st
					a.GitStatus = &cp
					return
				}
				if e := a.WorkspaceCacheEntryFor(cwd); e != nil {
					e.HasGit = false
				}
				a.GitStatus = nil
				return
			}
			cp := st
			a.GitStatus = &cp
		})
	}()
}

func (a *view) refreshProjectConfigFor(cwd string) {
	if cwd == "" {
		a.ProjectCfgCWD = ""
		a.ProjectCfgLoaded = false
		a.ProjectCfg = project.ProjectConfig{}
		a.ProjectCfgGen++
		return
	}
	// 入口即标记目标目录并清加载标志，避免后台读盘完成前每帧重复派发刷新。
	a.ProjectCfgCWD = cwd
	a.ProjectCfgLoaded = false
	snap := a.GlobalProjectSnapshot()
	snapSig := snap.Signature()
	a.ProjectCfgGen++
	gen := a.ProjectCfgGen
	update := a.Update
	applyCfg := func(cfg project.ProjectConfig) {
		if a.ProjectCfgGen != gen || a.ProjectCfgCWD != cwd {
			return
		}
		a.ProjectCfgLoaded = true
		a.ProjectCfg = cfg
		if e := a.WorkspaceCacheEntryFor(cwd); e != nil {
			e.ProjectCfg = cfg
			e.HasCfg = true
			e.CfgSnapSig = snapSig
		}
		a.emitProjectConfigNoticeIfChanged(cwd, cfg)
		if a.Bus.SyncSessionModelAndEffortOnSwitch != nil {
			a.Bus.SyncSessionModelAndEffortOnSwitch()
		}
	}
	if update == nil {
		applyCfg(project.LoadProjectConfigWithGlobal(cwd, snap))
		return
	}
	go func() {
		cfg := project.LoadProjectConfigWithGlobal(cwd, snap)
		update(func() { applyCfg(cfg) })
	}()
}

// emitProjectConfigNoticeIfChanged 按 cwd 缓存告警签名去重：首进或变化时弹 warning Toast，修好再坏时重新提醒。
func (a *view) emitProjectConfigNoticeIfChanged(cwd string, cfg project.ProjectConfig) {
	sig := cfg.Error + "\x00" + strings.Join(cfg.Refused, ",") + "\x00" + strings.Join(cfg.Loosened, ",")
	if sig == "\x00\x00" {
		if a.AgentRuntime.ProjectNoticeSigs != nil {
			delete(a.AgentRuntime.ProjectNoticeSigs, cwd)
		}
		return
	}
	if a.AgentRuntime.ProjectNoticeSigs == nil {
		a.AgentRuntime.ProjectNoticeSigs = map[string]string{}
	}
	if a.AgentRuntime.ProjectNoticeSigs[cwd] == sig {
		return
	}
	a.AgentRuntime.ProjectNoticeSigs[cwd] = sig
	if cfg.Error != "" {
		a.PushToast(ui.Toast{Title: cfg.Error, Type: "warning"})
	}
	if len(cfg.Refused) > 0 {
		a.PushToast(ui.Toast{Title: locales.ProjectCfgRefusedNotice(strings.Join(cfg.Refused, ", ")), Type: "warning"})
	}
	if len(cfg.Loosened) > 0 {
		a.PushToast(ui.Toast{Title: locales.ProjectCfgLoosenedNotice(strings.Join(cfg.Loosened, ", ")), Type: "warning"})
	}
}

// effectiveProjectConfigFor 返回指定目录最近一次生效的项目配置，若全局偏好快照已变化则自动重算刷新缓存。
func (a *view) effectiveProjectConfigFor(cwd string) project.ProjectConfig {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return project.ProjectConfig{}
	}
	snap := a.GlobalProjectSnapshot()
	snapSig := snap.Signature()
	if e := a.WorkspaceCacheEntryFor(cwd); e != nil && e.HasCfg && e.CfgSnapSig == snapSig {
		return e.ProjectCfg
	}
	cfg := project.LoadProjectConfigWithGlobal(cwd, snap)
	if e := a.WorkspaceCacheEntryFor(cwd); e != nil {
		e.ProjectCfg = cfg
		e.HasCfg = true
		e.CfgSnapSig = snapSig
	}
	if a.ProjectCfgCWD == cwd {
		a.ProjectCfg = cfg
		a.ProjectCfgLoaded = true
	}
	return cfg
}
