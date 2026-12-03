// projects_workspace.go 管理项目多目录增删、会话归属变更、工作区切换与 Git/配置异步刷新。
package app

import (
	"context"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/gitutil"
	"plume/internal/locales"
	"plume/internal/project"
	"plume/internal/ui/data"
)

// addFolderToProjectFromDialog 给已有项目追加一个额外源目录。
func (a *app) addFolderToProjectFromDialog(projectID string) {
	dlg := a.openDirDialog
	if dlg == nil {
		return
	}
	update := a.update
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

func (a *app) addFolderToProject(projectID, dir string) {
	p, _ := a.findProject(projectID)
	if p == nil {
		return
	}
	if err := p.AddFolder(dir); err != nil {
		a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
		return
	}
	a.saveProjects()
	a.syncOpenPanelsWorkspace(true)
	a.pushToast(ui.Toast{Title: locales.ProjectFolderAddedToast(p.Name), Type: "success"})
}

func (a *app) removeFolderFromProject(projectID, dir string) {
	p, _ := a.findProject(projectID)
	if p == nil {
		return
	}
	if err := p.RemoveFolder(dir); err != nil {
		a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
		return
	}
	a.saveProjects()
	a.onWorkspaceChanged()
}

func (a *app) setPrimaryFolder(projectID, dir string) {
	p, _ := a.findProject(projectID)
	if p == nil {
		return
	}
	if err := p.SetPrimary(dir); err != nil {
		a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
		return
	}
	a.saveProjects()
	a.onWorkspaceChanged()
	a.pushToast(ui.Toast{Title: locales.ProjectPrimaryUpdatedToast(), Type: "success"})
}

func (a *app) renameProject(projectID, newName string) {
	p, _ := a.findProject(projectID)
	trimmed := strings.TrimSpace(newName)
	if p == nil || trimmed == "" || p.Name == trimmed {
		return
	}
	p.Name = trimmed
	a.saveProjects()
}

func (a *app) removeProject(projectID string) {
	_, idx := a.findProject(projectID)
	if idx < 0 {
		return
	}
	// 移除项目前先归档该项目下全部未归档聊天（静默，不与移除提示重复弹双 Toast）。
	a.archiveProjectSessionsSilent(projectID)
	name := a.projects[idx].Name
	a.projects = append(a.projects[:idx], a.projects[idx+1:]...)
	if a.prefs.SelectedProjectID == projectID {
		a.prefs.SelectedProjectID = ""
		a.savePreferences()
	}
	if a.projectFoldersModal == projectID {
		a.projectFoldersModal = ""
	}
	a.saveProjects()
	a.onWorkspaceChanged()
	a.pushToast(ui.Toast{Title: locales.ProjectRemovedToast(name)})
}

func (a *app) newChatInProject(projectID string) {
	if projectID != "" {
		secKey := projectKeyPrefix + projectID
		if a.isSectionCollapsed(secKey) {
			a.toggleSectionCollapsed(secKey)
		}
	}
	if a.prefs.SelectedProjectID != projectID {
		a.prefs.SelectedProjectID = projectID
		a.savePreferences()
	}
	a.openSession("")
	a.onWorkspaceChanged()
}

// selectWorkspaceProject 对齐旧 Plume ProjectPicker：只决定下一段新对话所属的项目，
// 不改动已有会话的归属（移动已有会话由会话菜单「移到项目」负责）。
func (a *app) selectWorkspaceProject(projectID string) {
	if a.prefs.SelectedProjectID != projectID {
		a.prefs.SelectedProjectID = projectID
		a.savePreferences()
	}
	if a.currentID != "" {
		a.disposeSessionView(a.draft)
		a.draft = nil
		a.openSession("")
		return
	}
	if a.draft != nil {
		a.disposeSessionView(a.draft)
		a.draft = nil
		a.showSession("")
	}
	a.onWorkspaceChanged()
}

func (a *app) moveSessionToProject(sessionID, projectID string) {
	if a.isRunning(sessionID) {
		a.pushToast(ui.Toast{Title: locales.SessionMoveRunningDeniedToast(), Type: "error"})
		return
	}
	cwd := ""
	if p, _ := a.findProject(projectID); p != nil {
		cwd = p.Path
	} else {
		projectID = ""
	}
	for i := range a.sessions {
		if a.sessions[i].ID == sessionID {
			a.sessions[i].ProjectID = projectID
			// 移出项目（projectID == ""）时保留原工作目录，不清空 CWD。
			if projectID != "" && cwd != "" {
				a.sessions[i].CWD = cwd
			}
			break
		}
	}
	if a.currentID == sessionID {
		a.onWorkspaceChanged()
	}
	if a.store == nil {
		return
	}
	store, update := a.store, a.update
	go func() {
		updated, err := store.MoveToProject(context.Background(), sessionID, projectID, cwd)
		update(func() {
			if err != nil {
				a.pushToast(ui.Toast{Title: locales.ProjectMoveSessionFailedToast(err.Error()), Type: "error"})
				a.reloadSessions()
				return
			}
			a.replaceSessionSummary(updated)
		})
	}()
}

func (a *app) archiveProjectSessionsSilent(projectID string) int {
	count := 0
	for _, s := range a.sessions {
		if !s.Archived && s.ProjectID == projectID {
			a.setSessionArchived(s.ID, true)
			count++
		}
	}
	if count > 0 && a.prefs.CollapseProjectOnArchive {
		secKey := projectKeyPrefix + projectID
		if !a.isSectionCollapsed(secKey) {
			a.toggleSectionCollapsed(secKey)
		}
	}
	return count
}

func (a *app) archiveProjectSessions(projectID string) {
	if count := a.archiveProjectSessionsSilent(projectID); count > 0 {
		a.pushToast(ui.Toast{Title: locales.ProjectArchivedSessionsToast(count), Type: "success"})
	}
}

// onWorkspaceChanged 在切换会话、切换项目或改项目目录后触发：刷新 Git 状态、项目配置和打开的文件/Git 面板。
func (a *app) onWorkspaceChanged() {
	cwd := a.currentSessionCWD()
	if cwd != a.gitStatusPath {
		a.branchMenuOpen = false
		a.branchSwitching = false
	}
	a.envCard.ResetForSession(a.currentID, cwd)
	a.invalidateAutocompleteCaches()
	a.md.ClearImages()
	a.bubbleMD.ClearImages()
	a.thinkingMD.ClearImages()
	a.refreshGitStatusFor(cwd, false)
	a.refreshProjectConfigFor(cwd)
	a.syncOpenPanelsWorkspace(false)
}

func (a *app) refreshGitStatusFor(cwd string, force bool) {
	if cwd == "" {
		a.gitStatusPath = ""
		a.gitStatus = nil
		a.gitStatusBusy = false
		a.gitStatusGen++
		return
	}
	if !force && a.gitStatusPath == cwd && (a.gitStatus != nil || a.gitStatusBusy) {
		return
	}
	samePath := a.gitStatusPath == cwd
	a.gitStatusPath = cwd
	if !samePath {
		// 切回已查过的目录时先用最近一次快照顶上，后台静默刷新，避免分支与改动行数晚一帧弹出。
		if cached, ok := a.gitStatusCache[cwd]; ok {
			cp := cached
			a.gitStatus = &cp
		} else {
			a.gitStatus = nil
		}
	}
	a.gitStatusBusy = true
	a.gitStatusGen++
	gen := a.gitStatusGen
	update := a.update
	go func() {
		st, err := gitutil.Inspect(context.Background(), cwd)
		update(func() {
			if a.gitStatusGen != gen || a.gitStatusPath != cwd {
				return
			}
			a.gitStatusBusy = false
			if err != nil {
				delete(a.gitStatusCache, cwd)
				if st.ErrReason != "" {
					cp := st
					a.gitStatus = &cp
					if e := a.workspaceCacheEntryFor(cwd); e != nil {
						e.gitStatus = st
						e.hasGit = true
					}
					return
				}
				if e := a.workspaceCacheEntryFor(cwd); e != nil {
					e.hasGit = false
				}
				a.gitStatus = nil
				return
			}
			if a.gitStatusCache == nil {
				a.gitStatusCache = map[string]gitutil.Status{}
			}
			a.gitStatusCache[cwd] = st
			if e := a.workspaceCacheEntryFor(cwd); e != nil {
				e.gitStatus = st
				e.hasGit = true
			}
			cp := st
			a.gitStatus = &cp
		})
	}()
}

func (a *app) refreshProjectConfigFor(cwd string) {
	if cwd == "" {
		a.projectCfgCWD = ""
		a.projectCfgLoaded = false
		a.projectCfg = project.ProjectConfig{}
		a.projectCfgGen++
		return
	}
	// 入口即标记目标目录并清加载标志，避免后台读盘完成前每帧重复派发刷新。
	a.projectCfgCWD = cwd
	a.projectCfgLoaded = false
	globalMode := string(a.prefs.permissionMode())
	a.projectCfgGen++
	gen := a.projectCfgGen
	update := a.update
	go func() {
		cfg := project.LoadProjectConfig(cwd, globalMode)
		update(func() {
			if a.projectCfgGen != gen || a.projectCfgCWD != cwd {
				return
			}
			a.projectCfgLoaded = true
			a.projectCfg = cfg
			if e := a.workspaceCacheEntryFor(cwd); e != nil {
				e.projectCfg = cfg
				e.hasCfg = true
			}
		})
	}()
}

// formatGroupedInt 将非负整数按千分位格式化（委托给 internal/ui/data.FormatGroupedInt）。
func formatGroupedInt(n int) string {
	if n < 0 {
		n = -n
	}
	return data.FormatGroupedInt(n)
}
