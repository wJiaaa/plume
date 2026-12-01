// 项目 UI 状态、当前工作区 Scope/权限解析、项目与多源目录 CRUD/排序及持久化。
package main

import (
	"fmt"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/agent"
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
	if a.currentID != "" {
		if s, ok := a.findSession(a.currentID); ok {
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
	if a.currentID != "" {
		if s, ok := a.findSession(a.currentID); ok {
			if s.CWD != "" {
				return s.CWD
			}
			if p, _ := a.findProject(s.ProjectID); p != nil {
				return p.Path
			}
			return ""
		}
	}
	if p := a.currentProject(); p != nil {
		return p.Path
	}
	return ""
}

// currentScope 组装当前工作区读写边界（主目录 + 项目额外源目录 + 受保护的 ~/.plume-mygo）。
func (a *app) currentScope() workspace.Scope {
	cwd := a.currentSessionCWD()
	var extra []string
	if p := a.currentProject(); p != nil {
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
	a.projects[idx].SessionOrder = next
	a.projects[idx].SortMode = "manual"
	a.saveProjects()
}

func (a *app) setGlobalProjectSortMode(mode string) {
	switch mode {
	case "created", "manual", "updated":
	default:
		mode = "updated"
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
	if a.projectWrites == nil {
		return
	}
	a.projectWrites <- cloneProjects(a.projects)
}

func (a *app) writeProjectsInOrder() {
	dataDir, update := a.dataDir, a.update
	for snap := range a.projectWrites {
		if err := project.Save(dataDir, snap); err != nil {
			msg := "保存项目列表失败：" + err.Error()
			update(func() { a.pushToast(ui.Toast{Title: msg, Type: "error"}) })
		}
	}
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
			Title:     "选择项目目录",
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
		a.pushToast(ui.Toast{Title: fmt.Sprintf("项目「%s」已存在，已选中", existing.Name)})
		return existing
	}
	a.projects = append(a.projects, created)
	a.prefs.SelectedProjectID = created.ID
	a.saveProjects()
	a.savePreferences()
	a.onWorkspaceChanged()
	a.pushToast(ui.Toast{Title: fmt.Sprintf("已添加项目「%s」", created.Name), Type: "success"})
	return &a.projects[len(a.projects)-1]
}

// addFolderToProjectFromDialog 给已有项目追加一个额外源目录。
func (a *app) addFolderToProjectFromDialog(projectID string) {
	dlg := a.openDirDialog
	if dlg == nil {
		return
	}
	update := a.update
	go func() {
		paths, err := dlg(mygo.OpenDialogOptions{
			Title:     "选择要添加的源目录",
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
	a.pushToast(ui.Toast{Title: fmt.Sprintf("已为「%s」添加源目录", p.Name), Type: "success"})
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
	a.pushToast(ui.Toast{Title: "已更新项目主目录", Type: "success"})
}

func (a *app) removeProject(projectID string) {
	_, idx := a.findProject(projectID)
	if idx < 0 {
		return
	}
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
	a.pushToast(ui.Toast{Title: fmt.Sprintf("已移除项目「%s」", name)})
}
