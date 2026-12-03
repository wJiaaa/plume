// projects_ui.go 管理项目列表查找、重排、排序偏好与项目创建/持久化逻辑。
package main

import (
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/agent"
	"plume/internal/locales"
	"plume/internal/project"
	"plume/internal/workspace"
)

// projects_ui.go 承载项目（Project）与多源目录的前端状态、落盘、侧栏菜单、管理弹窗、
// 输入框上方项目/分支工作区条，以及 `.plume/config.json` 权限收紧提示。

const (
	sectionKeyProjects = "§projects"
	projectKeyPrefix   = "proj:"
)

type projectMenuState struct {
	projectID string
	fromPoint bool
	point     ui.Point
}

type projectRemoveState struct {
	projectID string
	name      string
	path      string
}

// projectCreateState 是「创建项目」对话框的草稿：名称可空（空时用主文件夹名），第一个源文件夹是主文件夹。
type projectCreateState struct {
	name      string
	folders   []string
	nameInput ui.Handle
}

func (a *app) hasProjectDialog() bool {
	return a.projectFoldersModal != "" || a.projectRemoveConfirm != nil || a.projectCreate != nil
}

func (a *app) findProject(id string) (*project.Project, int) {
	if id == "" {
		return nil, -1
	}
	for i := range a.projects {
		if a.projects[i].ID == id {
			return &a.projects[i], i
		}
	}
	return nil, -1
}

func (a *app) findProjectByPath(dir string) (*project.Project, int) {
	clean := filepath.Clean(dir)
	for i := range a.projects {
		if filepath.Clean(a.projects[i].Path) == clean {
			return &a.projects[i], i
		}
	}
	return nil, -1
}

// currentProject 返回当前会话（或新对话欢迎页）关联的项目。
func (a *app) currentProject() *project.Project {
	return a.projectForSession(a.currentID)
}

// projectForSession 返回指定会话（空 ID 表示欢迎页草稿）关联的项目。
func (a *app) projectForSession(sessionID string) *project.Project {
	if sessionID != "" {
		if s, ok := a.findSession(sessionID); ok {
			if p, _ := a.findProject(s.ProjectID); p != nil {
				return p
			}
			if s.CWD != "" {
				if p, _ := a.findProjectByPath(s.CWD); p != nil {
					return p
				}
			}
			return nil
		}
	}
	if a.prefs.SelectedProjectID != "" {
		if p, _ := a.findProject(a.prefs.SelectedProjectID); p != nil {
			return p
		}
	}
	return nil
}

// currentSessionCWD 返回当前会话或新对话所处的工作目录。
func (a *app) currentSessionCWD() string {
	return a.sessionCWD(a.currentID)
}

// sessionCWD 返回指定会话所属的工作目录，避免后台回调在切会话后误用当前会话目录。
func (a *app) sessionCWD(sessionID string) string {
	if sessionID != "" {
		if s, ok := a.findSession(sessionID); ok {
			if s.CWD != "" {
				return s.CWD
			}
			if p, _ := a.findProject(s.ProjectID); p != nil {
				return p.Path
			}
			return ""
		}
	}
	if p := a.projectForSession(sessionID); p != nil {
		return p.Path
	}
	return ""
}

// currentScope 组装当前工作区读写边界（主目录 + 项目额外源目录 + 受保护的 ~/.plume-mygo）。
func (a *app) currentScope() workspace.Scope {
	return a.scopeForSession(a.currentID)
}

// scopeForSession 按指定会话组装工作区读写边界。
func (a *app) scopeForSession(sessionID string) workspace.Scope {
	cwd := a.sessionCWD(sessionID)
	var extra []string
	if p := a.projectForSession(sessionID); p != nil {
		extra = p.ExtraFolders()
	}
	return workspace.Scope{
		CWD:        cwd,
		ExtraRoots: extra,
		DataDir:    a.dataDir,
	}
}

// effectivePermission 返回结合当前项目 `.plume/config.json` 收紧规则后的实际权限档位。
func (a *app) effectivePermission() (mode agent.PermissionMode, tightened bool, warnings []string) {
	global := a.prefs.permissionMode()
	cwd := a.currentSessionCWD()
	if cwd == "" || a.projectCfgCWD != cwd || !a.projectCfgLoaded {
		return global, false, nil
	}
	eff, tight := project.EffectivePermission(string(global), a.projectCfg.PermissionMode)
	return agent.NormalizePermissionMode(agent.PermissionMode(eff)), tight, a.projectCfg.Warnings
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

func (a *app) moveProject(from, to int) {
	if from < 0 || from >= len(a.projects) || to < 0 || to >= len(a.projects) || from == to {
		return
	}
	item := a.projects[from]
	rest := make([]project.Project, 0, len(a.projects)-1)
	rest = append(rest, a.projects[:from]...)
	rest = append(rest, a.projects[from+1:]...)
	next := make([]project.Project, 0, len(a.projects))
	next = append(next, rest[:to]...)
	next = append(next, item)
	next = append(next, rest[to:]...)
	a.projects = next
	a.saveProjects()
}

func (a *app) reorderProjectSession(projectID string, currentRootIDs []string, from, to int) {
	proj, idx := a.findProject(projectID)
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
	if fullIDs := a.sidebarGroups().projectRootIDs[projectID]; len(fullIDs) > len(next) {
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
	a.projects[idx].SessionOrder = next
	a.projects[idx].SortMode = "manual"
	a.saveProjects()
}

func (a *app) setGlobalProjectSortMode(mode string) {
	switch mode {
	case "created", "manual", "updated":
	default:
		mode = "created"
	}
	a.prefs.ProjectSortMode = mode
	a.savePreferences()
	changedProj := false
	for i := range a.projects {
		if a.projects[i].SortMode != "" {
			a.projects[i].SortMode = ""
			changedProj = true
		}
	}
	if changedProj {
		a.saveProjects()
	}
}

func (a *app) setAllProjectsCollapsed(collapsed bool) {
	changed := false
	for _, proj := range a.projects {
		secKey := projectKeyPrefix + proj.ID
		cur := a.isSectionCollapsed(secKey)
		if cur != collapsed {
			a.toggleSectionCollapsed(secKey)
			changed = true
		}
	}
	if !changed {
		a.savePreferences()
	}
}

func (a *app) saveProjects() {
	if a.projectWritesCond == nil {
		return
	}
	snap := cloneProjects(a.projects)
	a.projectWritesMu.Lock()
	if a.projectClosed {
		a.projectWritesMu.Unlock()
		return
	}
	a.projectWrites = append(a.projectWrites, snap)
	a.projectWritesCond.Signal()
	a.projectWritesMu.Unlock()
}

func (a *app) writeProjectsInOrder() {
	defer close(a.projectDone)
	dataDir, update := a.dataDir, a.update
	for {
		a.projectWritesMu.Lock()
		for len(a.projectWrites) == 0 && !a.projectClosed {
			a.projectWritesCond.Wait()
		}
		if len(a.projectWrites) == 0 && a.projectClosed {
			a.projectWritesMu.Unlock()
			return
		}
		snap := a.projectWrites[0]
		a.projectWrites[0] = nil
		a.projectWrites = a.projectWrites[1:]
		a.projectWritesMu.Unlock()
		if err := project.Save(dataDir, snap); err != nil {
			msg := locales.ProjectSaveFailed(err.Error())
			if update != nil {
				update(func() { a.pushToast(ui.Toast{Title: msg, Type: "error"}) })
			}
		}
	}
}

func (a *app) closeProjectWriter() {
	if a.projectWritesCond == nil {
		return
	}
	a.projectWritesMu.Lock()
	if !a.projectClosed {
		a.projectClosed = true
		a.projectWritesCond.Signal()
	}
	a.projectWritesMu.Unlock()
	<-a.projectDone
}

// addProjectFromDialog 调系统目录选择框新增项目。
func (a *app) addProjectFromDialog() {
	dlg := a.openDirDialog
	if dlg == nil {
		return
	}
	update := a.update
	go func() {
		paths, err := dlg(mygo.OpenDialogOptions{
			Title:     locales.ProjectChooseDirTitle(),
			Directory: true,
		})
		if err != nil || len(paths) == 0 {
			return
		}
		dir := paths[0]
		update(func() { a.addProjectPath(dir) })
	}()
}

// addProjectPath 把指定目录登记为项目；已存在则直接选中并提示。
func (a *app) addProjectPath(dir string) *project.Project {
	return a.createProject("", []string{dir})
}

// createProject 用主文件夹 folders[0] 和其余源文件夹登记一个项目，name 为空时取主文件夹名；
// 主文件夹已登记过则直接选中并提示。
func (a *app) createProject(name string, folders []string) *project.Project {
	created, err := project.New(folders[0], name)
	if err != nil {
		a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
		return nil
	}
	for _, dir := range folders[1:] {
		if err := created.AddFolder(dir); err != nil {
			a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
			return nil
		}
	}
	if existing, _ := a.findProjectByPath(created.Path); existing != nil {
		a.prefs.SelectedProjectID = existing.ID
		a.savePreferences()
		a.onWorkspaceChanged()
		a.pushToast(ui.Toast{Title: locales.ProjectAlreadyExistsToast(existing.Name)})
		return existing
	}
	a.projects = append(a.projects, created)
	a.prefs.SelectedProjectID = created.ID
	a.saveProjects()
	a.savePreferences()
	a.onWorkspaceChanged()
	a.pushToast(ui.Toast{Title: locales.ProjectAddedToast(created.Name), Type: "success"})
	return &a.projects[len(a.projects)-1]
}
