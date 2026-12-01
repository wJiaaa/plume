package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/agent"
	"plume/internal/gitutil"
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
			msg := locales.ProjectSaveFailed(err.Error())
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
	a.pushToast(ui.Toast{Title: locales.ProjectRemovedToast(name)})
}

func (a *app) newChatInProject(projectID string) {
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
		a.draft = nil
		a.openSession("")
		return
	}
	if a.draft != nil {
		a.draft = nil
		a.showSession("")
	}
	a.onWorkspaceChanged()
}

func (a *app) moveSessionToProject(sessionID, projectID string) {
	cwd := ""
	if p, _ := a.findProject(projectID); p != nil {
		cwd = p.Path
	} else {
		projectID = ""
	}
	for i := range a.sessions {
		if a.sessions[i].ID == sessionID {
			a.sessions[i].ProjectID = projectID
			a.sessions[i].CWD = cwd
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

func (a *app) archiveProjectSessions(projectID string) {
	count := 0
	for _, s := range a.sessions {
		if !s.Archived && s.ProjectID == projectID {
			a.setSessionArchived(s.ID, true)
			count++
		}
	}
	if count > 0 {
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
	a.invalidateAutocompleteCaches()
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
				a.gitStatus = nil
				return
			}
			if a.gitStatusCache == nil {
				a.gitStatusCache = map[string]gitutil.Status{}
			}
			a.gitStatusCache[cwd] = st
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
		return
	}
	globalMode := string(a.prefs.permissionMode())
	a.projectCfgGen++
	gen := a.projectCfgGen
	update := a.update
	go func() {
		cfg := project.LoadProjectConfig(cwd, globalMode)
		update(func() {
			if a.projectCfgGen != gen {
				return
			}
			a.projectCfgCWD = cwd
			a.projectCfgLoaded = true
			a.projectCfg = cfg
		})
	}()
}

// formatGroupedInt 将非负整数按千分位格式化（如 18085 → "18,085"），对齐旧 Plume ChangeBar。
func formatGroupedInt(n int) string {
	if n < 0 {
		n = -n
	}
	s := fmt.Sprintf("%d", n)
	if len(s) <= 3 {
		return s
	}
	rem := len(s) % 3
	var b strings.Builder
	b.Grow(len(s) + (len(s)-1)/3)
	if rem > 0 {
		b.WriteString(s[:rem])
		b.WriteByte(',')
	}
	for i := rem; i < len(s); i += 3 {
		if i > rem {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func (a *app) openProjectPicker(c *ui.Context) {
	a.closeTransientPopovers()
	a.projectPickerOpen = true
	a.projectPickerQuery = ""
	a.projectPickerScroll = ui.ScrollState{}
	a.projectSearchHandle.Focus(c)
	if c != nil {
		c.Invalidate()
	}
}

func (a *app) closeProjectPicker(c *ui.Context) {
	if !a.projectPickerOpen {
		return
	}
	a.projectPickerOpen = false
	a.projectPickerQuery = ""
	if c != nil {
		a.projectSearchHandle.CancelFocus(c)
		c.Invalidate()
	}
}

func (a *app) openBranchMenu(c *ui.Context, cwd string) {
	a.closeTransientPopovers()
	a.branchMenuOpen = true
	a.branchMenuQuery = ""
	a.branchMenuScroll = ui.ScrollState{}
	a.branchSearchHandle.Focus(c)
	a.loadBranchesFor(cwd)
	if c != nil {
		c.Invalidate()
	}
}

func (a *app) closeBranchMenu(c *ui.Context) {
	if !a.branchMenuOpen {
		return
	}
	a.branchMenuOpen = false
	a.branchMenuQuery = ""
	if c != nil {
		a.branchSearchHandle.CancelFocus(c)
		c.Invalidate()
	}
}

func (a *app) loadBranchesFor(cwd string) {
	if cwd == "" {
		return
	}
	a.branchLoadingCWD = cwd
	a.branchLoadGen++
	gen := a.branchLoadGen
	update := a.update
	go func() {
		list, err := gitutil.ListBranches(context.Background(), cwd)
		update(func() {
			if a.branchLoadGen != gen {
				return
			}
			a.branchLoadingCWD = ""
			if err != nil {
				return
			}
			if a.branchCache == nil {
				a.branchCache = map[string]gitutil.BranchList{}
			}
			a.branchCache[cwd] = list
		})
	}()
}

func (a *app) switchGitBranch(cwd, target string) {
	if cwd == "" || target == "" || a.branchSwitching {
		return
	}
	a.branchSwitching = true
	update := a.update
	go func() {
		err := gitutil.SwitchBranch(context.Background(), cwd, target)
		update(func() {
			a.branchSwitching = false
			if err != nil {
				a.pushToast(ui.Toast{Title: locales.GitSwitchBranchFailedToast(err.Error()), Type: "error"})
				return
			}
			a.refreshGitStatusFor(cwd, true)
			a.loadBranchesFor(cwd)
			a.syncOpenPanelsWorkspace(true)
		})
	}()
}

// buildComposerWorkspaceBar 画在输入框灰色外层托盘顶部的工作区状态条（对齐旧 Plume ProjectPicker + BranchChip + ChangeBar）：
// 左侧为项目切换签（悬停可一键清除项目）与 Git 分支切换签，右侧有未提交改动时显示 +N −M 行数统计与打开 Git 面板按钮。
func (a *app) buildComposerWorkspaceBar(c *ui.Context, p palette) {
	m := locales.In(c.Locale())
	curProj := a.currentProject()
	cwd := a.currentSessionCWD()
	// 自动保持 Git 分支与项目配置同步。
	if cwd != "" && a.gitStatusPath != cwd && !a.gitStatusBusy {
		a.refreshGitStatusFor(cwd, false)
	}
	if cwd != "" && a.projectCfgCWD != cwd {
		a.refreshProjectConfigFor(cwd)
	}

	uiSize := a.prefs.fontSizeValue()

	ui.Row(c.Key("composer-workspace-bar")).FillWidth().AlignItems(ui.Center).Padding(6).Gap(2).Children(func() {
		// 1. 项目切换签（未选项目显示「聊天」与对话气泡图标；已选项目显示闭合文件夹与项目名，悬停时右侧下拉箭头切换为 × 清除按钮）
		projLabel := m.SidebarSectionChats()
		projIcon := iconMessageSquare
		projTip := projLabel
		if curProj != nil {
			projLabel = curProj.Name
			projIcon = iconFolder
			projTip = curProj.Name
		}

		projWrap := ui.Box(c.Key("workspace-project-wrap")).MinWidth(0).Shrink(1)
		wrapHovered := projWrap.Hovered()
		showClear := curProj != nil && wrapHovered

		projWrap.Children(func() {
			pBtn := ui.ButtonBase(c.Key("workspace-project-chip")).Height(28).Padding(0, 8, 0, 12).Radius(p.rBtn).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(m.WorkspaceProjectLabel(projLabel)).
				Tooltip(projTip).Transition(motion.HoverColors()).Bind(&a.projectPickerHandle)
			bg := ui.Transparent
			if a.projectPickerOpen || wrapHovered {
				bg = p.cardHover
			}
			pBtn.Background(bg)
			pBtn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(4).MinWidth(0).Children(func() {
					ui.Icon(c, projIcon).Size(16, 16).TextColor(p.inkMuted).Shrink(0)
					ui.Text(c, projLabel).FontSize(uiSize).FontWeight(400).TextColor(p.ink).MaxWidth(200).SingleLine().MinWidth(0)
					chev := ui.Icon(c, iconChevronDown).Size(14, 14).TextColor(p.inkMuted).Shrink(0)
					if showClear {
						chev.Opacity(0)
					}
				})
			})
			pBtn.OnClick(func() {
				if a.projectPickerOpen {
					a.closeProjectPicker(c)
				} else {
					a.openProjectPicker(c)
				}
			})

			if showClear {
				iconButton(c, p, iconButtonSpec{
					key:      "workspace-project-clear",
					icon:     iconClose,
					label:    m.WorkspaceNoProject(),
					size:     22,
					iconSize: 14,
					radius:   p.rBtn,
					onClick: func() {
						a.closeProjectPicker(c)
						a.selectWorkspaceProject("")
					},
				}).Absolute().Right(4).Top(3)
			}
		})

		// 2. Git 分支切换签（当前目录在 Git 仓库内时显示，点击弹出分支切换菜单）
		if cwd != "" && a.gitStatus != nil && a.gitStatus.IsRepo {
			branch := a.gitStatus.Branch
			if branch == "" {
				branch = "HEAD"
			}
			gitTip := branch
			if a.branchSwitching {
				gitTip = m.WorkspaceSwitchingBranch()
			} else if a.gitStatus.Upstream != "" {
				if a.gitStatus.Ahead > 0 || a.gitStatus.Behind > 0 {
					gitTip = m.WorkspaceBranchAheadBehind(
						branch, a.gitStatus.Upstream, a.gitStatus.Ahead, a.gitStatus.Behind)
				} else {
					gitTip = m.WorkspaceBranchUpToDate(branch, a.gitStatus.Upstream)
				}
			}

			gBtn := ui.ButtonBase(c.Key("workspace-git-chip")).Height(28).Padding(0, 8, 0, 12).Radius(p.rBtn).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(m.WorkspaceGitBranchLabel(branch)).
				Tooltip(gitTip).Transition(motion.HoverColors()).Bind(&a.branchChipHandle)
			if a.branchMenuOpen || gBtn.Hovered() {
				gBtn.Background(p.cardHover)
			}
			if a.branchSwitching {
				gBtn.Opacity(0.6)
			}
			gBtn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(4).MinWidth(0).Children(func() {
					ui.Icon(c, iconGitBranch).Size(16, 16).TextColor(p.inkMuted).Shrink(0)
					ui.Text(c, branch).FontSize(uiSize).FontWeight(400).TextColor(p.ink).MaxWidth(180).SingleLine().MinWidth(0)
					if a.gitStatus.Ahead > 0 || a.gitStatus.Behind > 0 {
						markSize := max(float32(11), uiSize-2)
						ui.Row(c).AlignItems(ui.Center).Gap(4).Shrink(0).Children(func() {
							if a.gitStatus.Ahead > 0 {
								ui.Text(c, fmt.Sprintf("↑%d", a.gitStatus.Ahead)).FontSize(markSize).TextColor(p.inkFaint).FontFeatures("tnum").SingleLine()
							}
							if a.gitStatus.Behind > 0 {
								ui.Text(c, fmt.Sprintf("↓%d", a.gitStatus.Behind)).FontSize(markSize).TextColor(p.inkFaint).FontFeatures("tnum").SingleLine()
							}
						})
					}
					ui.Icon(c, iconChevronDown).Size(14, 14).TextColor(p.inkMuted).Shrink(0)
				})
			})
			targetCWD := cwd
			gBtn.OnClick(func() {
				if a.branchMenuOpen {
					a.closeBranchMenu(c)
				} else {
					a.openBranchMenu(c, targetCWD)
				}
			})
		}

		// 中间弹性空白（min-w-2 flex-1）
		ui.Box(c).Grow(1).MinWidth(8)

		// 3. 右侧未提交改动行数与打开 Git 面板图标按钮（仅在存在未提交改动时显示，对齐旧 Plume ChangeBar）
		if cwd != "" && a.gitStatus != nil && a.gitStatus.IsRepo && len(a.gitStatus.Changes) > 0 {
			fileCount := len(a.gitStatus.Changes)
			addedText := "+" + formatGroupedInt(a.gitStatus.Added)
			removedText := "−" + formatGroupedInt(a.gitStatus.Removed)
			statSize := max(float32(12), uiSize-1)

			cBtn := ui.ButtonBase(c.Key("workspace-git-changes")).Height(28).Padding(0, 8).Radius(p.rBtn).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Shrink(0).
				Label(m.WorkspaceUncommittedLabel(addedText, removedText)).
				Tooltip(m.WorkspaceUncommittedTooltip(fileCount)).
				Transition(motion.HoverColors())
			if cBtn.Hovered() {
				cBtn.Background(p.cardHover)
			}
			cBtn.Children(func() {
				diffStat(c, p, a.gitStatus.Added, a.gitStatus.Removed, statSize, 6, true, true)
			})
			cBtn.OnClick(func() { a.openGitPanel(c) })

			iconButton(c, p, iconButtonSpec{
				key:        "workspace-git-open",
				icon:       iconGitCommitVertical,
				label:      m.WorkspaceOpenGitPanel(),
				tooltip:    m.WorkspaceOpenGitPanelTooltip(shiftShortcutLabel("G")),
				size:       26,
				iconSize:   14,
				radius:     p.rBtn,
				shrinkZero: true,
				onClick:    func() { a.openGitPanel(c) },
			})
		}
	})
}

func (a *app) openProjectMenuAtAnchor(projectID string) {
	a.closeTransientPopovers()
	a.projectMenu = &projectMenuState{
		projectID: projectID,
	}
}

func (a *app) openProjectMenuAtPoint(projectID string, pt ui.Point) {
	a.closeTransientPopovers()
	a.projectMenu = &projectMenuState{
		projectID: projectID,
		fromPoint: true,
		point:     pt,
	}
}

// buildProjectPickerPopover 画输入框上方点击项目签弹出的项目选择列表（对齐旧 Plume ProjectPicker）。
func (a *app) buildProjectPickerPopover(c *ui.Context, p palette) {
	if !a.projectPickerOpen {
		return
	}
	m := locales.In(c.Locale())

	curProj := a.currentProject()
	curID := ""
	if curProj != nil {
		curID = curProj.ID
	}

	needle := strings.ToLower(strings.TrimSpace(a.projectPickerQuery))
	var listed []project.Project
	for _, entry := range a.projects {
		if needle == "" {
			listed = append(listed, entry)
			continue
		}
		matched := strings.Contains(strings.ToLower(entry.Name), needle) ||
			strings.Contains(strings.ToLower(entry.Path), needle)
		if !matched {
			for _, f := range entry.Folders {
				if strings.Contains(strings.ToLower(f), needle) {
					matched = true
					break
				}
			}
		}
		if matched {
			listed = append(listed, entry)
		}
	}

	rowRadius := popoverRowRadius(p)
	a.buildPopover(c, p, popoverSpec{
		key:          "project-picker-popover",
		anchorHandle: a.projectPickerHandle,
		columnHandle: a.chatPaneHandle,
		placement:    popoverTop,
		align:        popoverAlignStart,
		width:        popoverWidthWide,
		maxHeight:    popoverMaxHeight,
		role:         ui.RoleMenu,
		label:        m.ProjectPickerLabel(),
		scrollState:  &a.projectPickerScroll,
		handleEscape: true,
		onClose:      func() { a.closeProjectPicker(c) },
		onCard: func(card ui.Element) {
			if card.OverlayShortcut(0, ui.KeyEscape) {
				if a.projectPickerQuery != "" {
					a.projectPickerQuery = ""
					a.projectPickerScroll.Y = 0
				} else {
					a.closeProjectPicker(c)
				}
			}
		},
		header: func() {
			buildPopoverSearchBar(c, "ppick-search", &a.projectPickerQuery, &a.projectSearchHandle, m.ProjectPickerSearchPlaceholder(), p, func() {
				a.closeProjectPicker(c)
			})
		},
		body: func(_ ui.Element) {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				if len(listed) == 0 {
					emptyText := m.ProjectPickerEmpty()
					if len(a.projects) > 0 && needle != "" {
						emptyText = m.ProjectPickerNoMatch()
					}
					popoverMenuEmpty(c, emptyText, p)
					return
				}
				for _, item := range listed {
					proj := item
					popoverMenuItem(c, p, popoverMenuItemSpec{
						key:           "ppick-" + proj.ID,
						icon:          iconFolder,
						iconSize:      13,
						iconSlotWidth: -1,
						title:         proj.Name,
						subtitle:      shortenHomePath(proj.Path),
						titleWeight:   400,
						tooltip:       proj.Path,
						selected:      proj.ID == curID,
						trailingSize:  13,
						onClick: func() {
							a.closeProjectPicker(c)
							a.selectWorkspaceProject(proj.ID)
						},
					})
				}
			})
		},
		footer: func() {
			// 底部操作区：新建项目 +（已选项目时）不在项目中工作
			ui.Column(c).FillWidth().Padding(popoverMenuInset).Gap(2).Children(func() {
				a.sessionMenuItem(c, "ppick-add", iconPlus, m.SidebarNewProject(), false, rowRadius, p, func() {
					a.closeProjectPicker(c)
					a.addProjectFromDialog()
				})
				if curProj != nil {
					a.sessionMenuItem(c, "ppick-none", iconClose, m.WorkspaceNoProject(), false, rowRadius, p, func() {
						a.closeProjectPicker(c)
						a.selectWorkspaceProject("")
					})
				}
			})
		},
	})
}

// buildBranchMenuPopover 画点击 Git 分支签弹出的分支切换菜单（对齐旧 Plume BranchMenu）。
func (a *app) buildBranchMenuPopover(c *ui.Context, p palette) {
	if !a.branchMenuOpen {
		return
	}
	cwd := a.currentSessionCWD()
	if cwd == "" || a.gitStatus == nil || !a.gitStatus.IsRepo {
		a.branchMenuOpen = false
		return
	}
	m := locales.In(c.Locale())
	currentBranch := a.gitStatus.Branch

	list, hasList := a.branchCache[cwd]
	needle := strings.ToLower(strings.TrimSpace(a.branchMenuQuery))
	match := func(name string) bool {
		return needle == "" || strings.Contains(strings.ToLower(name), needle)
	}
	var local, remote []string
	if hasList {
		for _, name := range list.Local {
			if match(name) {
				local = append(local, name)
			}
		}
		for _, name := range list.Remote {
			if match(name) {
				remote = append(remote, name)
			}
		}
	}

	a.buildPopover(c, p, popoverSpec{
		key:          "branch-menu-popover",
		anchorHandle: a.branchChipHandle,
		columnHandle: a.chatPaneHandle,
		placement:    popoverTop,
		align:        popoverAlignStart,
		width:        popoverWidthWide,
		maxHeight:    popoverMaxHeight,
		role:         ui.RoleMenu,
		label:        m.BranchMenuLabel(),
		scrollState:  &a.branchMenuScroll,
		handleEscape: true,
		onClose:      func() { a.closeBranchMenu(c) },
		onCard: func(card ui.Element) {
			if card.OverlayShortcut(0, ui.KeyEscape) {
				if a.branchMenuQuery != "" {
					a.branchMenuQuery = ""
					a.branchMenuScroll.Y = 0
				} else {
					a.closeBranchMenu(c)
				}
			}
		},
		header: func() {
			buildPopoverSearchBar(c, "branch-search", &a.branchMenuQuery, &a.branchSearchHandle, m.BranchMenuSearchPlaceholder(), p, func() {
				a.closeBranchMenu(c)
			})
		},
		body: func(_ ui.Element) {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				if !hasList {
					// 首次读取分支时的 5 行骨架占位，避免菜单先矮后猛地撑开。
					for i := range 5 {
						barW := float32(140 - i*16)
						ui.Row(c.Key(fmt.Sprintf("branch-skel-%d", i))).FillWidth().Height(30).Padding(0, 8).Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Box(c).Size(13, 13).Radius(p.rXS).Background(p.cardHover)
							ui.Box(c).Size(barW, 11).Radius(p.rXS).Background(p.cardHover)
						})
					}
					return
				}
				if len(local) == 0 && len(remote) == 0 {
					emptyText := m.BranchMenuNoMatch()
					if len(list.Local) == 0 && len(list.Remote) == 0 {
						emptyText = m.BranchMenuNotGitRepo()
					}
					popoverMenuEmpty(c, emptyText, p)
					return
				}

				renderBranchRow := func(prefix, name string, isCurrent bool) {
					target := name
					popoverMenuItem(c, p, popoverMenuItemSpec{
						key:           prefix + name,
						icon:          iconGitBranch,
						iconSize:      13,
						iconSlotWidth: -1,
						title:         name,
						titleSize:     13,
						monospace:     true,
						tooltip:       name,
						selected:      isCurrent,
						trailingSize:  13,
						onClick: func() {
							a.closeBranchMenu(c)
							if !isCurrent {
								a.switchGitBranch(cwd, target)
							}
						},
					})
				}

				for _, name := range local {
					renderBranchRow("branch-local-", name, name == currentBranch)
				}
				if len(remote) > 0 {
					popoverMenuSectionLabel(c, "", m.BranchMenuRemoteSection(), 6, p)
					for _, name := range remote {
						renderBranchRow("branch-remote-", name, false)
					}
				}
			})
		},
	})
}

// buildProjectMenu 画侧栏项目行的操作菜单。
func (a *app) buildProjectMenu(c *ui.Context, p palette) {
	menu := a.projectMenu
	if menu == nil {
		return
	}
	proj, _ := a.findProject(menu.projectID)
	if proj == nil {
		a.projectMenu = nil
		return
	}
	m := locales.In(c.Locale())
	projCopy := *proj

	spec := popoverSpec{
		key:       "project-menu-" + projCopy.ID,
		placement: popoverRight,
		align:     popoverAlignStart,
		width:     popoverWidthCompact,
		role:      ui.RoleMenu,
		label:     m.SidebarProjectActions(),
		onClose:   func() { a.projectMenu = nil },
	}
	if menu.fromPoint {
		spec.fromPoint = true
		spec.point = menu.point
		spec.placement = popoverBottom
	} else {
		spec.anchorHandle = a.projectMenuAnchorHandle
	}

	rowRadius := popoverRowRadius(p)
	spec.body = func(_ ui.Element) {
		a.sessionMenuItem(c, "pmenu-new", iconSquarePen, m.ProjectMenuNewSession(), false, rowRadius, p, func() {
			a.projectMenu = nil
			a.newChatInProject(projCopy.ID)
		})
		a.sessionMenuItem(c, "pmenu-files", iconFileCode, m.ProjectMenuOpenFiles(), false, rowRadius, p, func() {
			a.projectMenu = nil
			a.prefs.SelectedProjectID = projCopy.ID
			a.openFilesPanelFor(c, projCopy.Path, projCopy.ExtraFolders())
		})
		a.sessionMenuItem(c, "pmenu-git", iconGitBranch, m.ProjectMenuOpenGit(), false, rowRadius, p, func() {
			a.projectMenu = nil
			a.openGitPanelFor(c, projCopy.Path)
		})
		popoverMenuSeparator(c, p)
		a.sessionMenuItem(c, "pmenu-add-folder", iconFolderPlus, m.ProjectMenuAddFolder(), false, rowRadius, p, func() {
			a.projectMenu = nil
			a.addFolderToProjectFromDialog(projCopy.ID)
		})
		a.sessionMenuItem(c, "pmenu-folders", iconFolderOpen, m.ProjectMenuManageFolders(len(projCopy.Folders)), false, rowRadius, p, func() {
			a.projectMenu = nil
			a.projectFoldersModal = projCopy.ID
		})
		a.sessionMenuItem(c, "pmenu-reveal", iconExternalLink, m.SettingsRevealInFinder(), false, rowRadius, p, func() {
			a.projectMenu = nil
			mygo.Shell.ShowItemInFolder(projCopy.Path)
		})
		popoverMenuSeparator(c, p)
		a.sessionMenuItem(c, "pmenu-archive-all", iconArchive, m.ProjectMenuArchiveAll(), false, rowRadius, p, func() {
			a.projectMenu = nil
			a.archiveProjectSessions(projCopy.ID)
		})
		a.sessionMenuItem(c, "pmenu-remove", iconTrash2, m.ProjectMenuRemove(), true, rowRadius, p, func() {
			a.projectMenu = nil
			a.projectRemoveConfirm = &projectRemoveState{
				projectID: projCopy.ID,
				name:      projCopy.Name,
				path:      projCopy.Path,
			}
		})
	}
	a.buildPopover(c, p, spec)
}

// buildProjectFoldersDialog 画管理项目多源目录弹窗：设为主目录、移除额外目录、添加源目录。
func (a *app) buildProjectFoldersDialog(c *ui.Context, p palette) {
	if a.projectFoldersModal == "" {
		return
	}
	proj, _ := a.findProject(a.projectFoldersModal)
	if proj == nil {
		a.projectFoldersModal = ""
		return
	}
	m := locales.In(c.Locale())
	projID := proj.ID
	projName := proj.Name
	primary := proj.Path
	folders := append([]string(nil), proj.Folders...)

	a.buildModalDialog(c, p, modalDialogSpec{
		backdropKey: "pfolders-backdrop",
		dialogKey:   "pfolders-dialog",
		label:       m.ProjectFoldersModalLabel(),
		width:       480,
		minWidth:    320,
		estHeight:   min(float32(420), float32(180+len(folders)*46)),
		onClose:     func() { a.projectFoldersModal = "" },
		body: func() {
			ui.Column(c).FillWidth().Padding(20, 20, 12, 20).Gap(4).Children(func() {
				ui.Text(c, m.ProjectFoldersModalTitle(projName)).FontSize(14).FontWeight(500).TextColor(p.ink)
				ui.Text(c, m.ProjectFoldersModalDesc()).
					FontSize(12.5).LineHeight(1.5).TextColor(p.inkMuted)
			})
			ui.Scroll(c.Key("pfolders-scroll")).FillWidth().MaxHeight(240).Children(func() {
				ui.Column(c).FillWidth().Padding(0, 20).Gap(6).Children(func() {
					for i, dir := range folders {
						d := dir
						isPrimary := filepath.Clean(d) == filepath.Clean(primary)
						ui.Row(c.Key(fmt.Sprintf("pfolder-row-%d", i))).FillWidth().Padding(8, 10).Gap(8).
							Radius(p.rBtn).Background(p.card).Border(1, p.lineSoft).AlignItems(ui.Center).Children(func() {
							ui.Icon(c, iconFolderOpen).Size(14, 14).TextColor(p.inkMuted).Shrink(0)
							ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
								ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
									ui.Text(c, filepath.Base(d)).FontSize(13).FontWeight(500).TextColor(p.ink).SingleLine()
									if isPrimary {
										ui.Text(c, m.ProjectFoldersPrimaryBadge()).FontSize(11).FontWeight(500).TextColor(p.accent).
											Padding(1, 5).Radius(p.rXS).Background(p.accentDim).SingleLine()
									}
								})
								ui.Text(c, shortenHomePath(d)).FontSize(11.5).TextColor(p.inkFaint).SingleLine()
							})
							if !isPrimary {
								actionButton(c, p, actionButtonSpec{
									key:     fmt.Sprintf("pfolder-pri-%d", i),
									label:   m.ProjectFoldersSetPrimary(),
									tone:    actionToneGhost,
									size:    actionSizeSM,
									onClick: func() { a.setPrimaryFolder(projID, d) },
								})
							}
							if len(folders) > 1 {
								iconButton(c, p, iconButtonSpec{
									key:      fmt.Sprintf("pfolder-rm-%d", i),
									icon:     iconClose,
									label:    m.ProjectFoldersRemoveLabel(filepath.Base(d)),
									tooltip:  m.ProjectFoldersRemoveTooltip(),
									size:     24,
									iconSize: 12,
									radius:   p.rSM,
									tone:     iconToneDangerHover,
									onClick:  func() { a.removeFolderFromProject(projID, d) },
								})
							}
						})
					}
				})
			})
			ui.Row(c).FillWidth().Padding(16, 20, 20, 20).Gap(8).AlignItems(ui.Center).Children(func() {
				a.dialogActionButton(c, "pfolders-add", m.ProjectMenuAddFolder(), dialogToneSecondary, false, p, func() {
					a.addFolderToProjectFromDialog(projID)
				})
				ui.Spacer(c)
				a.dialogActionButton(c, "pfolders-done", m.CommonDone(), dialogTonePrimary, false, p, func() {
					a.projectFoldersModal = ""
				})
			})
		},
	})
}

// buildProjectRemoveDialog 画移除项目确认框（仅从 Plume 列表移除，不删本地磁盘文件）。
func (a *app) buildProjectRemoveDialog(c *ui.Context, p palette) {
	st := a.projectRemoveConfirm
	if st == nil {
		return
	}
	m := locales.In(c.Locale())
	pid := st.projectID
	a.buildConfirmDialog(c, p, confirmDialogSpec{
		backdropKey:  "premove-backdrop",
		dialogKey:    "premove-dialog",
		label:        m.ProjectRemoveDialogLabel(),
		width:        400,
		estHeight:    176,
		title:        m.ProjectRemoveDialogTitle(st.name),
		detail:       m.ProjectRemoveDialogDetail(),
		cancelKey:    "premove-cancel",
		confirmKey:   "premove-confirm",
		confirmLabel: m.CommonRemove(),
		confirmTone:  dialogToneDanger,
		onCancel:     func() { a.projectRemoveConfirm = nil },
		onConfirm: func() {
			a.projectRemoveConfirm = nil
			a.removeProject(pid)
		},
	})
}

// openProjectCreateDialog 打开「创建项目」对话框（对齐旧 Plume ProjectList.tsx 的 setCreating(true)）。
func (a *app) openProjectCreateDialog() {
	a.closeTransientPopovers()
	state := &projectCreateState{}
	a.projectCreate = state
	state.nameInput.Focus()
}

// pickProjectCreateFolder 调系统目录选择框，把选中的目录追加进草稿（已在列表里的不重复加）。
func (a *app) pickProjectCreateFolder() {
	dlg := a.openDirDialog
	if dlg == nil {
		return
	}
	state := a.projectCreate
	update := a.update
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
			// 选择框开着时对话框可能已经关了或换了一份草稿。
			if a.projectCreate != state || slices.Contains(state.folders, picked) {
				return
			}
			state.folders = append(state.folders, picked)
		})
	}()
}

func (a *app) submitProjectCreate() {
	state := a.projectCreate
	if state == nil || len(state.folders) == 0 {
		return
	}
	if a.createProject(state.name, state.folders) != nil {
		a.projectCreate = nil
	}
}

// buildProjectCreateDialog 画对齐旧 Plume ProjectDialog.tsx（新建模式）的 520px 对话框：
// 名称字段、「源文件夹」卡片（每行文件夹名，悬停给完整路径；第一个是主文件夹，其余悬停出「设为主文件夹」），底部取消与创建。
func (a *app) buildProjectCreateDialog(c *ui.Context, p palette) {
	state := a.projectCreate
	if state == nil {
		return
	}
	m := locales.In(c.Locale())
	_, winH := c.Size()
	reduced := a.reduceMotion(c)
	closeDialog := func() { a.projectCreate = nil }

	a.buildModalDialog(c, p, modalDialogSpec{
		backdropKey: "pcreate-backdrop",
		dialogKey:   "pcreate-dialog",
		label:       m.ProjectCreateTitle(),
		width:       520,
		estHeight:   float32(300 + len(state.folders)*44),
		onClose:     closeDialog,
		body: func() {
			ui.Column(c).FillWidth().Padding(20, 20, 0, 20).Children(func() {
				ui.Text(c, m.ProjectCreateTitle()).FontSize(14).FontWeight(500).TextColor(p.ink)
			})
			ui.Scroll(c.Key("pcreate-scroll")).FillWidth().MaxHeight(min(float32(420), winH*0.5)).Children(func() {
				ui.Column(c).FillWidth().Padding(16, 20, 4, 20).Children(func() {
					field := ui.Row(c.Key("pcreate-name-field")).FillWidth().Height(34).Padding(0, 16).Gap(10).
						Radius(p.rBtn).AlignItems(ui.Center)
					fieldBackground := p.card
					if field.Hovered() || state.nameInput.Focused(c) {
						fieldBackground = p.cardHover
					}
					field.Background(fieldBackground).Transition(motion.HoverColors()).Children(func() {
						ui.Icon(c, iconFolder).Size(15, 15).TextColor(p.inkMuted).Shrink(0)
						input := ui.TextInputBase(c.Key("pcreate-name"), &state.name).
							Label(m.ProjectCreateNamePlaceholder()).Placeholder(m.ProjectCreateNamePlaceholder()).PlaceholderColor(p.inkFaint).
							FontSize(14).TextColor(p.ink).Grow(1).MinWidth(0).Bind(&state.nameInput)
						// 名称往往是按「创建」前最后碰的东西，回车直接创建。
						input.OnTextKey(func(k ui.TextKey) bool {
							if k.Mods == 0 && k.Key == ui.KeyEnter {
								a.submitProjectCreate()
								return true
							}
							if k.Mods == 0 && k.Key == ui.KeyEscape {
								closeDialog()
								return true
							}
							return false
						})
					})

					ui.Row(c).FillWidth().Padding(20, 0, 8, 0).AlignItems(ui.Center).Children(func() {
						ui.Text(c, m.ProjectCreateSourceFolders()).FontSize(14).TextColor(p.ink).SingleLine()
						ui.Spacer(c)
						if len(state.folders) > 0 {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								ui.Icon(c, iconMonitor).Size(13, 13).TextColor(p.inkFaint).Shrink(0)
								ui.Text(c, m.ProjectCreateThisComputer()).FontSize(13).TextColor(p.inkFaint).SingleLine()
							})
						}
					})

					ui.Column(c.Key("pcreate-folders")).FillWidth().Radius(16).Background(p.card).Clip().Children(func() {
						if len(state.folders) == 0 {
							ui.Column(c).FillWidth().Padding(28, 16).Gap(12).AlignItems(ui.Center).Children(func() {
								ui.Text(c, m.ProjectCreateAddFolderTitle()).FontSize(14).TextColor(p.inkMuted).SingleLine()
								actionButton(c, p, actionButtonSpec{
									key:      "pcreate-add-first",
									label:    m.CommonAdd(),
									icon:     iconFolderPlus,
									iconSize: 14,
									tone:     actionToneSecondary,
									size:     actionSizeXL,
									onClick:  a.pickProjectCreateFolder,
								})
							})
							return
						}
						for index, folder := range state.folders {
							a.buildProjectCreateFolderRow(c, p, state, index, folder, reduced)
						}
						addRow := ui.ButtonBase(c.Key("pcreate-add-folder")).FillWidth().Height(44).Padding(0, 16).
							Cursor(ui.CursorPointer).Label(m.ProjectCreateAddFolderButton())
						addForeground := p.inkMuted
						addBackground := ui.Transparent
						if addRow.Hovered() {
							addForeground = p.ink
							addBackground = p.cardHover
						}
						addRow.Background(addBackground).Transition(motion.HoverColors()).Children(func() {
							ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
								ui.Icon(c, iconFolderPlus).Size(15, 15).TextColor(addForeground).Shrink(0)
								ui.Text(c, m.ProjectCreateAddFolderButton()).FontSize(14).TextColor(addForeground).SingleLine()
							})
						})
						addRow.OnClick(a.pickProjectCreateFolder)
					})
				})
			})
			ui.Row(c).FillWidth().Padding(20).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				a.dialogActionButton(c, "pcreate-cancel", m.CommonCancel(), dialogToneSecondary, false, p, closeDialog)
				a.dialogActionButton(c, "pcreate-submit", m.ProjectCreateTitle(), dialogTonePrimary, len(state.folders) == 0, p, a.submitProjectCreate)
			})
		},
	})
}

// buildProjectCreateFolderRow 画源文件夹卡片里的一行：行上只写文件夹名，完整路径放悬停提示里，
// 一行绝对路径要读过一长串前缀才看到不同的那一段。「设为主文件夹」只在悬停时显出，但一直占位，露出来时行不挪。
func (a *app) buildProjectCreateFolderRow(c *ui.Context, p palette, state *projectCreateState, index int, folder string, reduced bool) {
	m := locales.In(c.Locale())
	name := filepath.Base(folder)
	row := ui.Row(c.Key("pcreate-folder-"+folder)).FillWidth().Height(44).Padding(0, 16).Gap(10).
		AlignItems(ui.Center).Tooltip(folder)
	hovered := row.Hovered()
	row.Children(func() {
		ui.Icon(c, iconFolder).Size(15, 15).TextColor(p.inkMuted).Shrink(0)
		ui.Text(c, name).FontSize(14).TextColor(p.ink).SingleLine().Grow(1).MinWidth(0)
		if index == 0 {
			ui.Text(c, m.ProjectCreatePrimaryBadge()).FontSize(12).TextColor(p.inkFaint).SingleLine().Padding(0, 6).Shrink(0).
				Tooltip(m.ProjectCreatePrimaryTooltip())
		} else {
			reveal := ui.Box(c.Key("pcreate-make-main-wrap-" + folder)).Shrink(0)
			revealTarget := float32(0)
			if hovered {
				revealTarget = 1
			}
			alpha := reveal.AnimateTo("op", revealTarget, hoverFadeAnimation(reduced))
			reveal.Opacity(alpha).IgnoreInput(!hovered).Children(func() {
				actionButton(c, p, actionButtonSpec{
					key:     "pcreate-make-main-" + folder,
					label:   m.ProjectCreateSetPrimary(),
					tooltip: m.ProjectCreateSetPrimaryTooltip(name),
					tone:    actionToneGhost,
					size:    actionSizeXS,
					onClick: func() {
						rest := slices.DeleteFunc(slices.Clone(state.folders), func(entry string) bool { return entry == folder })
						state.folders = append([]string{folder}, rest...)
					},
				})
			})
		}
		a.sidebarSmallIconButton(c, "pcreate-remove-"+folder, m.ProjectCreateRemoveFolderLabel(name), m.ProjectCreateRemoveFolderTooltip(), iconClose, false, p, func() {
			state.folders = slices.DeleteFunc(slices.Clone(state.folders), func(entry string) bool { return entry == folder })
		}, nil)
	})
}

var (
	cachedHomeOnce sync.Once
	cachedHomeDir  string
)

func shortenHomePath(p string) string {
	cachedHomeOnce.Do(func() {
		if h, err := os.UserHomeDir(); err == nil {
			cachedHomeDir = h
		}
	})
	if cachedHomeDir != "" && strings.HasPrefix(p, cachedHomeDir) {
		rel := strings.TrimPrefix(p, cachedHomeDir)
		if rel == "" || strings.HasPrefix(rel, string(filepath.Separator)) {
			return "~" + rel
		}
	}
	return p
}

func shiftShortcutLabel(key string) string {
	if shortcutLabel("A") == "⌘A" {
		return "⇧⌘" + key
	}
	return "Ctrl+Shift+" + key
}
