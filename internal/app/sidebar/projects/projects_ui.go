// projects_ui.go 管理项目列表查找、重排、排序偏好与项目创建/持久化逻辑。
package projects

import (
	"path/filepath"
	"slices"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
)

// projects_ui.go 承载项目（Project）与多源目录的前端状态、落盘、侧栏菜单、管理弹窗、
// 输入框上方项目/分支工作区条，以及 `.plume/config.json` 权限收紧提示。

// currentScope 组装当前工作区读写边界（主目录 + 项目额外源目录 + 受保护的 ~/.plume-mygo）。
func (a *view) currentScope() workspace.Scope {
	return a.scopeForSession(a.CurrentID)
}

// scopeForSession 按指定会话组装工作区读写边界。
func (a *view) scopeForSession(sessionID string) workspace.Scope {
	cwd := a.SessionCWD(sessionID)
	var extra []string
	p := a.ProjectForSession(sessionID)
	if p != nil {
		extra = p.ExtraFolders()
	}
	isChatWS := p == nil && cwd != "" && a.IsChatWorkspacePath(cwd)
	chatRoot := ""
	if isChatWS {
		chatRoot = a.ChatWorkspaceRoot()
	}
	return workspace.Scope{
		CWD:               cwd,
		ExtraRoots:        extra,
		DataDir:           a.DataDir,
		ChatWorkspace:     isChatWS,
		ChatWorkspaceRoot: chatRoot,
	}
}

// effectivePermission 返回结合当前项目 `.plume/config.json` 收紧规则后的实际权限档位。
func (a *view) effectivePermission() (mode agent.PermissionMode, tightened bool, warnings []string) {
	global := a.Prefs.ResolvedPermissionMode()
	cwd := a.CurrentSessionCWD()
	if cwd == "" || a.Workspace.ProjectCfgCWD != cwd || !a.Workspace.ProjectCfgLoaded {
		return global, false, nil
	}
	eff, tight := project.EffectivePermission(string(global), a.Workspace.ProjectCfg.PermissionMode)
	return agent.NormalizePermissionMode(agent.PermissionMode(eff)), tight, a.Workspace.ProjectCfg.Warnings
}

func cloneProjects(list []project.Project) []project.Project {
	out := make([]project.Project, len(list))
	for i, p := range list {
		cp := p
		if len(p.Folders) > 0 {
			cp.Folders = append([]string(nil), p.Folders...)
		}
		if len(p.SessionOrder) > 0 {
			cp.SessionOrder = append([]string(nil), p.SessionOrder...)
		}
		out[i] = cp
	}
	return out
}

func (a *view) moveProject(from, to int) {
	if from < 0 || from >= len(a.Projects) || to < 0 || to >= len(a.Projects) || from == to {
		return
	}
	item := a.Projects[from]
	rest := make([]project.Project, 0, len(a.Projects)-1)
	rest = append(rest, a.Projects[:from]...)
	rest = append(rest, a.Projects[from+1:]...)
	next := make([]project.Project, 0, len(a.Projects))
	next = append(next, rest[:to]...)
	next = append(next, item)
	next = append(next, rest[to:]...)
	a.Projects = next
	a.saveProjects()
	a.Signals.Notify(kit.DomainSidebar)
}

func (a *view) reorderProjectSession(projectID string, currentRootIDs []string, from, to int) {
	proj, idx := a.FindProject(projectID)
	if proj == nil || idx < 0 || from < 0 || from >= len(currentRootIDs) || to < 0 || to >= len(currentRootIDs) || from == to {
		return
	}
	order := append([]string(nil), currentRootIDs...)
	moved := order[from]
	order = append(order[:from], order[from+1:]...)
	next := make([]string, 0, len(currentRootIDs))
	next = append(next, order[:to]...)
	next = append(next, moved)
	next = append(next, order[to:]...)
	// 保留分页隐藏在后面的同项目顶层会话，避免拖拽前几条后把隐藏会话挤到手动排序最前面。
	if fullIDs := sessions.SidebarGroups(a.App, a.host.Sessions).ProjectRootIDs[projectID]; len(fullIDs) > len(next) {
		seen := make(map[string]bool, len(next))
		for _, id := range next {
			seen[id] = true
		}
		for _, id := range fullIDs {
			if !seen[id] {
				next = append(next, id)
			}
		}
	}
	a.Projects[idx].SessionOrder = next
	a.Projects[idx].SortMode = "manual"
	a.saveProjects()
	a.Signals.Notify(kit.DomainSidebar)
}

func (a *view) setGlobalProjectSortMode(mode string) {
	switch mode {
	case "created", "manual", "updated":
	default:
		mode = "created"
	}
	a.Prefs.ProjectSortMode = mode
	a.SavePreferences()
	changedProj := false
	for i := range a.Projects {
		if a.Projects[i].SortMode != "" {
			a.Projects[i].SortMode = ""
			changedProj = true
		}
	}
	if changedProj {
		a.saveProjects()
	}
	a.Signals.Notify(kit.DomainSidebar, kit.DomainOverlays)
}

func (a *view) setAllProjectsCollapsed(collapsed bool) {
	changed := false
	for _, proj := range a.Projects {
		secKey := state.ProjectKeyPrefix + proj.ID
		cur := sessions.IsSectionCollapsed(a.App, secKey)
		if cur != collapsed {
			sessions.ToggleSectionCollapsed(a.App, secKey)
			changed = true
		}
	}
	if !changed {
		a.SavePreferences()
	}
	a.Signals.Notify(kit.DomainSidebar)
}

func (a *view) saveProjects() {
	if a.RT == nil || a.RT.Data == nil || a.RT.Data.ProjectWriter == nil {
		return
	}
	rt := a.RT
	dataDir := a.DataDir
	snap := cloneProjects(a.Projects)
	rt.Data.ProjectWriter.Submit(func() {
		if err := project.Save(dataDir, snap); err != nil {
			msg := locales.ProjectSaveFailed(err.Error())
			rt.Dispatch(func() { a.PushToast(ui.Toast{Title: msg, Type: "error"}) })
		}
	})
}

// addProjectFromDialog 调系统目录选择框新增项目。
func (a *view) addProjectFromDialog() {
	dlg := a.Host.OpenDirDialog
	if dlg == nil {
		return
	}
	rt := a.RT
	go func() {
		paths, err := dlg(mygo.OpenDialogOptions{
			Title:     locales.ProjectChooseDirTitle(),
			Directory: true,
		})
		if err != nil || len(paths) == 0 {
			return
		}
		dir := paths[0]
		rt.Dispatch(func() { a.addProjectPath(dir) })
	}()
}

// addProjectPath 把指定目录登记为项目；已存在则直接选中并提示。
func (a *view) addProjectPath(dir string) *project.Project {
	return a.createProject("", []string{dir})
}

// createProject 用主文件夹 folders[0] 和其余源文件夹登记一个项目，name 为空时取主文件夹名；
// 主文件夹已登记过则直接选中并提示。
func (a *view) createProject(name string, folders []string) *project.Project {
	created, err := project.New(folders[0], name)
	if err != nil {
		a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
		return nil
	}
	for _, dir := range folders[1:] {
		if err := created.AddFolder(dir); err != nil {
			a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
			return nil
		}
	}
	if existing, _ := a.FindProjectByPath(created.Path); existing != nil {
		a.Prefs.SelectedProjectID = existing.ID
		a.SavePreferences()
		a.onWorkspaceChanged()
		a.PushToast(ui.Toast{Title: locales.ProjectAlreadyExistsToast(existing.Name)})
		return existing
	}
	a.Projects = append(a.Projects, created)
	a.Prefs.SelectedProjectID = created.ID
	a.saveProjects()
	a.SavePreferences()
	a.onWorkspaceChanged()
	a.PushToast(ui.Toast{Title: locales.ProjectAddedToast(created.Name), Type: "success"})
	a.Signals.Notify(kit.DomainSidebar, kit.DomainComposer, kit.DomainOverlays)
	return &a.Projects[len(a.Projects)-1]
}

// openProjectCreateDialog 打开「创建项目」对话框（对齐旧 Plume ProjectList.tsx 的 setCreating(true)）。
func (a *view) openProjectCreateDialog() {
	a.CloseTransientPopovers()
	a.Workspace.ProjectCreate = &state.ProjectCreateState{}
	a.Signals.Notify(kit.DomainOverlays)
}

// pickProjectCreateFolder 调系统目录选择框，把选中的目录追加进草稿（已在列表里的不重复加）。
func (a *view) pickProjectCreateFolder() {
	dlg := a.Host.OpenDirDialog
	if dlg == nil || a.RT == nil || !a.RT.HasDispatch() {
		return
	}
	st := a.Workspace.ProjectCreate
	update := a.RT.Dispatch
	go func() {
		paths, err := dlg(mygo.OpenDialogOptions{
			Title:     locales.ProjectCreateAddFolderTitle(),
			Directory: true,
		})
		if err != nil || len(paths) == 0 {
			return
		}
		picked := filepath.Clean(paths[0])
		update(func() {
			if a.Workspace.ProjectCreate != st || slices.Contains(st.Folders, picked) {
				return
			}
			st.Folders = append(st.Folders, picked)
			a.Signals.Notify(kit.DomainOverlays)
		})
	}()
}

func (a *view) submitProjectCreate() {
	st := a.Workspace.ProjectCreate
	if st == nil || len(st.Folders) == 0 {
		return
	}
	if a.createProject(st.Name, st.Folders) != nil {
		a.Workspace.ProjectCreate = nil
		a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
	}
}

func (a *view) selectWorkspaceProjectFromPicker(projectID string) {
	fromPopout := state.AnchorPane(a.App).IsPopout()
	a.closeProjectPicker()
	a.selectWorkspaceProject(projectID)
	if fromPopout {
		if a.RT != nil && a.RT.HasDispatch() {
			a.RT.Dispatch(func() {})
		}
		if a.Host.FocusMainWindow != nil {
			a.Host.FocusMainWindow()
		}
	}
}

func (a *view) openProjectPickerFor(cp *state.ChatPane) {
	a.CloseTransientPopovers()
	a.Workspace.ProjectPickerOpen = true
	a.Workspace.ProjectPickerQuery = ""
	kit.EnsureScroll(&a.Workspace.ProjectPickerScroll).ScrollTo(0, 0)
	a.SetAnchorPane(cp)
	a.Signals.Notify(kit.DomainOverlays)
}

func (a *view) closeProjectPicker() {
	if !a.Workspace.ProjectPickerOpen {
		return
	}
	a.Workspace.ProjectPickerOpen = false
	a.Workspace.ProjectPickerQuery = ""
	a.Workspace.ProjectSearchHandle = ui.Element{}
	a.ClearAnchorPane()
	a.Signals.Notify(kit.DomainOverlays)
}

func (a *view) openBranchMenuFor(cp *state.ChatPane, cwd string) {
	a.CloseTransientPopovers()
	a.Workspace.BranchMenuOpen = true
	a.Workspace.BranchMenuQuery = ""
	kit.EnsureScroll(&a.Workspace.BranchMenuScroll).ScrollTo(0, 0)
	a.SetAnchorPane(cp)
	a.loadBranchesFor(cwd)
	a.Signals.Notify(kit.DomainOverlays)
}

func (a *view) closeBranchMenu() {
	if !a.Workspace.BranchMenuOpen {
		return
	}
	a.Workspace.BranchMenuOpen = false
	a.Workspace.BranchMenuQuery = ""
	a.Workspace.BranchSearchHandle = ui.Element{}
	a.ClearAnchorPane()
	a.Signals.Notify(kit.DomainOverlays)
}

func (a *view) openProjectMenuAtAnchor(projectID string) {
	a.CloseTransientPopovers()
	a.Workspace.ProjectMenu = &state.ProjectMenuState{ProjectID: projectID}
	a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
}

func (a *view) openProjectMenuAtPoint(projectID string, pt ui.Point) {
	a.CloseTransientPopovers()
	a.Workspace.ProjectMenu = &state.ProjectMenuState{ProjectID: projectID, FromPoint: true, Point: pt}
	a.Signals.Notify(kit.DomainOverlays, kit.DomainSidebar)
}
