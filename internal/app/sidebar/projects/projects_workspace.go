// projects_workspace.go 管理项目多目录增删、会话归属变更、工作区切换与 Git/配置异步刷新。
package projects

import (
	"context"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/core/session"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
)

// addFolderToProjectFromDialog 给已有项目追加一个额外源目录。
func (a *view) addFolderToProjectFromDialog(projectID string) {
	dlg := a.app.Host.OpenDirDialog
	if dlg == nil {
		return
	}
	update := a.app.RT.Dispatch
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
	p, _ := a.app.FindProject(projectID)
	if p == nil || !a.ensureProjectSaveAllowed() {
		return
	}
	var addErr error
	var name string
	a.app.UpdateProject(projectID, func(cur *project.Project) {
		addErr = cur.AddFolder(dir)
		name = cur.Name
	})
	if addErr != nil {
		a.app.PushToast(ui.Toast{Title: addErr.Error(), Type: "error"})
		return
	}
	a.saveProjects()
	if a.host.SyncOpenPanelsWorkspace != nil {
		a.host.SyncOpenPanelsWorkspace(true)
	}
	a.app.PushToast(ui.Toast{Title: locales.ProjectFolderAddedToast(name), Type: "success"})
	a.app.Workspace.BumpWorkspace()
}

func (a *view) removeFolderFromProject(projectID, dir string) {
	p, _ := a.app.FindProject(projectID)
	if p == nil || !a.ensureProjectSaveAllowed() {
		return
	}
	var removeErr error
	a.app.UpdateProject(projectID, func(cur *project.Project) {
		removeErr = cur.RemoveFolder(dir)
	})
	if removeErr != nil {
		a.app.PushToast(ui.Toast{Title: removeErr.Error(), Type: "error"})
		return
	}
	a.saveProjects()
	a.onWorkspaceChanged()
}

func (a *view) setPrimaryFolder(projectID, dir string) {
	p, _ := a.app.FindProject(projectID)
	if p == nil || !a.ensureProjectSaveAllowed() {
		return
	}
	var setErr error
	a.app.UpdateProject(projectID, func(cur *project.Project) {
		setErr = cur.SetPrimary(dir)
	})
	if setErr != nil {
		a.app.PushToast(ui.Toast{Title: setErr.Error(), Type: "error"})
		return
	}
	a.saveProjects()
	a.onWorkspaceChanged()
	a.app.PushToast(ui.Toast{Title: locales.ProjectPrimaryUpdatedToast(), Type: "success"})
}

func (a *view) renameProject(projectID, newName string) {
	p, _ := a.app.FindProject(projectID)
	trimmed := strings.TrimSpace(newName)
	if p == nil || trimmed == "" || p.Name == trimmed || !a.ensureProjectSaveAllowed() {
		return
	}
	if !a.app.UpdateProject(projectID, func(cur *project.Project) {
		cur.Name = trimmed
	}) {
		return
	}
	a.saveProjects()
	a.app.Workspace.BumpWorkspace()
}

func (a *view) removeProject(projectID string) {
	_, idx := a.app.FindProject(projectID)
	if idx < 0 || !a.ensureProjectSaveAllowed() {
		return
	}
	// 移除项目前先归档该项目下全部未归档聊天（静默，不与移除提示重复弹双 Toast）。
	a.archiveProjectSessionsSilent(projectID)
	_, idx = a.app.FindProject(projectID)
	removed, ok := a.app.RemoveProjectAt(idx)
	if !ok {
		return
	}
	if a.app.Prefs.SelectedProjectID() == projectID {
		a.app.SelectDraftProject("")
		a.app.SavePreferences()
	}
	if a.app.Workspace.ProjectFoldersModal == projectID {
		a.app.Workspace.ProjectFoldersModal = ""
	}
	a.saveProjects()
	a.onWorkspaceChanged()
	a.app.PushToast(ui.Toast{Title: locales.ProjectRemovedToast(removed.Name)})
}

func (a *view) newChatInProject(projectID string) {
	if projectID != "" {
		secKey := statenav.ProjectKeyPrefix + projectID
		if sidebarsess.IsSectionCollapsed(a.app, secKey) {
			sidebarsess.ToggleSectionCollapsed(a.app, secKey)
		}
	}
	changed := a.app.Prefs.SelectedProjectID() != projectID
	if changed {
		a.app.SelectDraftProject(projectID)
		a.app.SavePreferences()
	} else {
		a.app.ResetDraftModelSelection()
	}
	if changed && a.app.CurrentID == "" && a.host.SessionActions != nil {
		a.host.SessionActions.DiscardDraft()
	}
	if a.host.SessionActions != nil {
		a.host.SessionActions.OpenSession("")
	}
	a.onWorkspaceChanged()
}

// selectWorkspaceProject 对齐旧 Plume ProjectPicker：只决定下一段新对话所属的项目，
// 不改动已有会话的归属（移动已有会话由会话菜单「移到项目」负责）。
func (a *view) selectWorkspaceProject(projectID string) {
	if a.app.Prefs.SelectedProjectID() != projectID {
		a.app.SelectDraftProject(projectID)
		a.app.SavePreferences()
	} else {
		a.app.ResetDraftModelSelection()
	}
	if a.app.CurrentID != "" {
		if a.host.SessionActions != nil {
			a.host.SessionActions.DiscardDraft()
			a.host.SessionActions.OpenSession("")
		}
		a.app.SidebarSignals().BumpProjects()
		a.app.Workspace.BumpWorkspace()
		return
	}
	if a.host.SessionActions != nil && a.host.SessionActions.DiscardDraft() {
		a.host.SessionActions.ShowSession("")
	}
	a.onWorkspaceChanged()
}

func (a *view) notifySessionMoveCommitted(sessionID string) {
	if a.app.CurrentID == sessionID {
		// onWorkspaceChanged 已通知 Projects 与 Workspace，此处补推目标会话元状态信号以同步对话区工作区投影。
		a.onWorkspaceChanged()
		if sig := a.app.SessionSignal(sessionID); sig != nil {
			sig.BumpMeta()
		}
		return
	}
	a.app.SidebarSignals().BumpProjects()
	a.app.Workspace.BumpWorkspace()
	if sig := a.app.SessionSignal(sessionID); sig != nil {
		sig.BumpMeta()
	}
}

func (a *view) moveSessionToProject(sessionID, projectID string) {
	if sidebarsess.HasRunningSessionOrSubsessions(a.app, sessionID) {
		a.app.PushToast(ui.Toast{Title: locales.SessionMoveRunningDeniedToast(), Type: "error"})
		return
	}
	cwd := ""
	if p, _ := a.app.FindProject(projectID); p != nil {
		cwd = p.Path
	} else {
		projectID = ""
	}
	prev, hadPrev := a.app.FindSession(sessionID)
	if !hadPrev {
		return
	}
	preview := func(cur *session.Summary) {
		cur.ProjectID = projectID
		if projectID != "" && cwd != "" {
			cur.CWD = cwd
		}
	}
	if a.app.RT == nil || a.app.RT.Data == nil || a.app.RT.Data.Store == nil {
		prevCWD := prev.CWD
		a.app.PatchSessionSummary(sessionID, preview)
		if a.host.OnSessionWorkspaceCommitted != nil {
			a.host.OnSessionWorkspaceCommitted(sessionID, prevCWD, a.app.SessionCWD(sessionID))
		}
		a.notifySessionMoveCommitted(sessionID)
		return
	}
	if a.host.moves == nil {
		a.host.moves = make(map[string]*sessionMove)
	}
	move := a.host.moves[sessionID]
	if move == nil {
		move = &sessionMove{projectID: prev.ProjectID, cwd: prev.CWD}
		a.host.moves[sessionID] = move
	}
	move.generation++
	generation := move.generation
	store := a.app.RT.Data.Store
	finish := func(updated session.Summary, err error) {
		if a.host.moves[sessionID] != move {
			return
		}
		committedPrevCWD := move.cwd
		if err == nil {
			// 移出项目时，库内保留的目录可能与上次乐观移动的目标不同。
			move.projectID, move.cwd = updated.ProjectID, updated.CWD
			if a.host.OnSessionWorkspaceCommitted != nil {
				a.host.OnSessionWorkspaceCommitted(sessionID, committedPrevCWD, updated.CWD)
			}
		}
		if generation != move.generation {
			return
		}
		delete(a.host.moves, sessionID)
		patched := a.app.PatchSessionSummary(sessionID, func(cur *session.Summary) {
			cur.ProjectID, cur.CWD = move.projectID, move.cwd
		})
		if err != nil {
			a.app.PushToast(ui.Toast{Title: locales.ProjectMoveSessionFailedToast(err.Error()), Type: "error"})
			if a.host.SessionActions != nil {
				a.host.SessionActions.ReloadSessions()
			}
		}
		if patched {
			a.notifySessionMoveCommitted(sessionID)
		}
	}
	accepted := state.SubmitSessionWrite(a.app.RT, func() (session.Summary, error) {
		return store.MoveToProject(context.Background(), sessionID, projectID, cwd)
	}, finish)
	if !accepted {
		move.generation--
		if move.generation == 0 {
			delete(a.host.moves, sessionID)
		}
		a.app.PushToast(ui.Toast{Title: locales.ProjectMoveSessionFailedToast(context.Canceled.Error()), Type: "error"})
		return
	}
	if a.host.moves[sessionID] == move {
		a.app.PatchSessionSummary(sessionID, preview)
		a.notifySessionMoveCommitted(sessionID)
	}
}

func (a *view) archiveProjectSessionsSilent(projectID string) int {
	var targets []string
	for _, s := range a.app.Sessions {
		if !s.Archived && s.ProjectID == projectID {
			targets = append(targets, s.ID)
		}
	}
	for _, id := range targets {
		sidebarsess.SetSessionArchived(a.app, a.host.Sessions, id, true)
	}
	count := len(targets)
	if count > 0 && a.app.Prefs.CollapseProjectOnArchive() {
		secKey := statenav.ProjectKeyPrefix + projectID
		if !sidebarsess.IsSectionCollapsed(a.app, secKey) {
			sidebarsess.ToggleSectionCollapsed(a.app, secKey)
		}
	}
	return count
}

func (a *view) archiveProjectSessions(projectID string) {
	if count := a.archiveProjectSessionsSilent(projectID); count > 0 {
		a.app.PushToast(ui.Toast{Title: locales.ProjectArchivedSessionsToast(count), Type: "success"})
	}
}

// onWorkspaceChanged 在切换会话、切换项目或改项目目录后触发：刷新 Git 状态、项目配置和打开的文件/Git 面板。
func (a *view) onWorkspaceChanged() {
	cwd := a.app.CurrentSessionCWD()
	prevCWD := a.app.MainWindow().EnvCard.ActiveCWD
	if cwd != prevCWD {
		if a.app.Workspace.BranchMenuOpen {
			a.app.Workspace.BranchMenuOpen = false
			a.app.Workspace.BumpBranchMenu()
		}
		a.app.SetBranchSwitching(false)
	}
	a.app.MainWindow().EnvCard.ResetForSession(a.app.CurrentID, cwd)
	if a.host.InvalidateAutocompleteCaches != nil {
		a.host.InvalidateAutocompleteCaches()
	}
	a.app.Composer.Md.ClearImages()
	a.app.Composer.BubbleMD.ClearImages()
	a.app.Composer.ThinkingMD.ClearImages()
	for _, cp := range a.app.VisiblePanes() {
		cp.Composer.Md.ClearImages()
		cp.Composer.BubbleMD.ClearImages()
		cp.Composer.ThinkingMD.ClearImages()
		cp.EnsureComposer().ComposerSignals().BumpDraft()
	}
	// 切入新目录且无在途刷新时在后台静默更新快照（已有缓存仍保留首帧零闪烁展示）；同目录切会话直接复用缓存。
	a.refreshGitStatusFor(cwd, cwd != prevCWD && !a.app.GitStatusBusyFor(cwd))
	a.refreshProjectConfigFor(cwd)
	if a.host.SyncOpenPanelsWorkspace != nil {
		a.host.SyncOpenPanelsWorkspace(false)
	}
	a.app.SidebarSignals().BumpProjects()
	a.app.Workspace.BumpWorkspace()
}

func (a *view) refreshGitStatusFor(cwd string, force bool) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return
	}
	e := a.app.WorkspaceCacheEntryFor(cwd)
	if e == nil {
		return
	}
	if !force && (e.HasGit || e.GitStatusBusy) {
		return
	}
	update := a.app.RT.DispatchFn()
	if update == nil {
		return
	}
	gen := a.app.BeginGitStatusProbe(cwd, true)
	go func() {
		st, err := gitutil.Inspect(context.Background(), cwd)
		update(func() {
			if err != nil && st.ErrReason == "" {
				if !a.app.InvalidateGitStatus(cwd, gen) {
					return
				}
				a.app.Workspace.BumpWorkspace()
				return
			}
			if !a.app.CommitGitStatus(cwd, gen, st) {
				return
			}
			a.app.Workspace.BumpWorkspace()
		})
	}()
}

func (a *view) refreshProjectConfigFor(cwd string) {
	a.refreshProjectConfig(cwd, false)
}

func (a *view) refreshProjectConfig(cwd string, inRender bool) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		if a.app != nil {
			a.app.SyncSessionModelAndEffortOnSwitch()
		}
		return
	}
	e := a.app.WorkspaceCacheEntryFor(cwd)
	if e == nil {
		return
	}
	// 入口即置 CfgLoading 并递增代际号，避免后台读盘完成前每帧重复派发刷新。
	e.CfgLoading = true
	e.HasCfg = false
	snap := a.app.GlobalProjectSnapshot()
	snapSig := snap.Signature()
	e.ProjectCfgGen++
	gen := e.ProjectCfgGen
	update := a.app.RT.DispatchFn()
	applyCfg := func(cfg project.ProjectConfig, deferSync bool) {
		cur := a.app.WorkspaceCacheEntryFor(cwd)
		if cur == nil || cur.ProjectCfgGen != gen {
			return
		}
		cur.CfgLoading = false
		cur.ProjectCfg = cfg
		cur.HasCfg = true
		cur.CfgSnapSig = snapSig
		a.emitProjectConfigNoticeIfChanged(cwd, cfg)
		curCWD := a.app.CurrentSessionCWD
		if deferSync {
			if cwd != ui.Untrack(curCWD) {
				return
			}
			// 因为渲染期同步回落（update == nil）位于 MyGo DynamicOn 反应体内，直接写信号会触发 OwnedWrites，所以延后到帧外 UI 队列同步模型与思考档位。
			ui.Current().Post(a.app.SyncSessionModelAndEffortOnSwitch)
			return
		}
		if cwd != curCWD() {
			return
		}
		a.app.SyncSessionModelAndEffortOnSwitch()
	}
	if update == nil {
		applyCfg(project.LoadProjectConfigWithGlobal(cwd, snap), inRender)
		return
	}
	go func() {
		cfg := project.LoadProjectConfigWithGlobal(cwd, snap)
		update(func() {
			applyCfg(cfg, false)
			a.app.Workspace.BumpWorkspace()
		})
	}()
}
