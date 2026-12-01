package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/agent"
	"plume/internal/gitutil"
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

func (a *app) hasProjectDialog() bool {
	return a.projectFoldersModal != "" || a.projectRemoveConfirm != nil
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
		out[i] = cp
	}
	return out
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
	created, err := project.New(dir, "")
	if err != nil {
		a.pushToast(ui.Toast{Title: err.Error(), Type: "error"})
		return nil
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

func (a *app) newChatInProject(projectID string) {
	if a.prefs.SelectedProjectID != projectID {
		a.prefs.SelectedProjectID = projectID
		a.savePreferences()
	}
	a.openSession("")
	a.onWorkspaceChanged()
}

func (a *app) selectWorkspaceProject(projectID string) {
	if a.currentID != "" {
		a.moveSessionToProject(a.currentID, projectID)
		return
	}
	if a.prefs.SelectedProjectID != projectID {
		a.prefs.SelectedProjectID = projectID
		a.savePreferences()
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
				a.pushToast(ui.Toast{Title: "移动会话到项目失败：" + err.Error(), Type: "error"})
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
		a.pushToast(ui.Toast{Title: fmt.Sprintf("已归档 %d 个会话", count), Type: "success"})
	}
}

// onWorkspaceChanged 在切换会话、切换项目或改项目目录后触发：刷新 Git 状态、项目配置和打开的文件/Git 面板。
func (a *app) onWorkspaceChanged() {
	cwd := a.currentSessionCWD()
	if cwd != a.gitStatusPath {
		a.branchMenuOpen = false
		a.branchSwitching = false
	}
	a.refreshGitStatusFor(cwd, false)
	a.refreshProjectConfigFor(cwd)
	a.syncOpenPanelsWorkspace(false)
}

func (a *app) refreshGitStatusFor(cwd string, force bool) {
	if cwd == "" {
		a.gitStatusPath = ""
		a.gitStatus = nil
		a.gitStatusBusy = false
		return
	}
	if !force && a.gitStatusPath == cwd && (a.gitStatus != nil || a.gitStatusBusy) {
		return
	}
	a.gitStatusPath = cwd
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
				a.gitStatus = nil
				return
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
				a.pushToast(ui.Toast{Title: "切换分支失败：" + err.Error(), Type: "error"})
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
		projLabel := "聊天"
		projIcon := iconMessageSquare
		projTip := "聊天"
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
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("项目：" + projLabel).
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
				clearBtn := ui.ButtonBase(c.Key("workspace-project-clear")).Absolute().Right(4).Top(3).Size(22, 22).
					Radius(p.rBtn).Center().Cursor(ui.CursorPointer).
					Label("不在项目中工作").Tooltip("不在项目中工作").Transition(motion.HoverColors())
				clearFg := p.inkFaint
				if clearBtn.Hovered() {
					clearBtn.Background(p.cardHover)
					clearFg = p.ink
				}
				clearBtn.Children(func() {
					ui.Icon(c, iconClose).Size(14, 14).TextColor(clearFg)
				})
				clearBtn.OnClick(func() {
					a.projectPickerOpen = false
					a.selectWorkspaceProject("")
				})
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
				gitTip = "正在切换分支…"
			} else if a.gitStatus.Upstream != "" {
				if a.gitStatus.Ahead > 0 || a.gitStatus.Behind > 0 {
					gitTip = fmt.Sprintf("%s：比 %s 领先 %d、落后 %d（以上次获取为准）",
						branch, a.gitStatus.Upstream, a.gitStatus.Ahead, a.gitStatus.Behind)
				} else {
					gitTip = fmt.Sprintf("%s：和 %s 一致（以上次获取为准）", branch, a.gitStatus.Upstream)
				}
			}

			gBtn := ui.ButtonBase(c.Key("workspace-git-chip")).Height(28).Padding(0, 8, 0, 12).Radius(p.rBtn).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label("Git 分支：" + branch).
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
				Label(fmt.Sprintf("未提交改动 %s %s", addedText, removedText)).
				Tooltip(fmt.Sprintf("%d 个文件有未提交的改动 · 点击查看", fileCount)).
				Transition(motion.HoverColors())
			if cBtn.Hovered() {
				cBtn.Background(p.cardHover)
			}
			cBtn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, addedText).Font("monospace").FontSize(statSize).TextColor(p.ok).FontFeatures("tnum").SingleLine()
					ui.Text(c, removedText).Font("monospace").FontSize(statSize).TextColor(p.danger).FontFeatures("tnum").SingleLine()
				})
			})
			cBtn.OnClick(func() { a.openGitPanel(c) })

			openBtn := ui.ButtonBase(c.Key("workspace-git-open")).Size(26, 26).Radius(p.rBtn).
				Center().Cursor(ui.CursorPointer).Shrink(0).
				Label("在 Git 面板中查看并提交").
				Tooltip("在 Git 面板中查看并提交 (" + shiftShortcutLabel("G") + ")").
				Transition(motion.HoverColors())
			openFg := p.inkFaint
			if openBtn.Hovered() {
				openBtn.Background(p.cardHover)
				openFg = p.ink
			}
			openBtn.Children(func() {
				ui.Icon(c, iconGitCommitVertical).Size(14, 14).TextColor(openFg)
			})
			openBtn.OnClick(func() { a.openGitPanel(c) })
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
		label:        "切换项目",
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
			buildPopoverSearchBar(c, "ppick-search", &a.projectPickerQuery, &a.projectSearchHandle, "搜索项目", p, func() {
				a.closeProjectPicker(c)
			})
		},
		body: func(_ ui.Element) {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				if len(listed) == 0 {
					emptyText := "还没有项目"
					if len(a.projects) > 0 && needle != "" {
						emptyText = "没有匹配的项目"
					}
					ui.Box(c).FillWidth().Padding(20, 10).Center().Children(func() {
						ui.Text(c, emptyText).FontSize(13).TextColor(p.inkFaint)
					})
					return
				}
				for _, item := range listed {
					proj := item
					selected := proj.ID == curID
					btn := ui.ButtonBase(c.Key("ppick-"+proj.ID)).FillWidth().Padding(5, 8).Radius(rowRadius).
						Cursor(ui.CursorPointer).Role(ui.RoleMenuItem).Label(proj.Name).Tooltip(proj.Path)
					if btn.Hovered() {
						btn.Background(p.cardHover)
					}
					btn.Transition(motion.HoverColors()).Children(func() {
						ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Icon(c, iconFolder).Size(13, 13).TextColor(p.inkMuted).Shrink(0)
							ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
								ui.Text(c, proj.Name).FontSize(13).TextColor(p.ink).SingleLine()
								ui.Text(c, shortenHomePath(proj.Path)).FontSize(11).TextColor(p.inkFaint).SingleLine()
							})
							if selected {
								ui.Icon(c, iconCheck).Size(13, 13).TextColor(p.accent).Shrink(0)
							}
						})
					})
					btn.OnClick(func() {
						a.closeProjectPicker(c)
						a.selectWorkspaceProject(proj.ID)
					})
				}
			})
		},
		footer: func() {
			// 底部操作区：新建项目 +（已选项目时）不在项目中工作
			ui.Column(c).FillWidth().Padding(popoverMenuInset).Gap(2).Children(func() {
				a.sessionMenuItem(c, "ppick-add", iconPlus, "新建项目", false, rowRadius, p, func() {
					a.closeProjectPicker(c)
					a.addProjectFromDialog()
				})
				if curProj != nil {
					a.sessionMenuItem(c, "ppick-none", iconClose, "不在项目中工作", false, rowRadius, p, func() {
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

	rowRadius := popoverRowRadius(p)
	a.buildPopover(c, p, popoverSpec{
		key:          "branch-menu-popover",
		anchorHandle: a.branchChipHandle,
		columnHandle: a.chatPaneHandle,
		placement:    popoverTop,
		align:        popoverAlignStart,
		width:        popoverWidthWide,
		maxHeight:    popoverMaxHeight,
		role:         ui.RoleMenu,
		label:        "切换分支",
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
			buildPopoverSearchBar(c, "branch-search", &a.branchMenuQuery, &a.branchSearchHandle, "搜索分支", p, func() {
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
					emptyText := "没有匹配的分支"
					if len(list.Local) == 0 && len(list.Remote) == 0 {
						emptyText = "当前项目不是 Git 仓库"
					}
					ui.Box(c).FillWidth().Padding(20, 10).Center().Children(func() {
						ui.Text(c, emptyText).FontSize(13).TextColor(p.inkFaint)
					})
					return
				}

				renderBranchRow := func(prefix, name string, isCurrent bool) {
					btn := ui.ButtonBase(c.Key(prefix+name)).FillWidth().Height(popoverMenuRowH).Padding(0, 8).Radius(rowRadius).
						Cursor(ui.CursorPointer).Role(ui.RoleMenuItem).Label(name).Tooltip(name)
					if btn.Hovered() {
						btn.Background(p.cardHover)
					}
					btn.Transition(motion.HoverColors()).Children(func() {
						ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Icon(c, iconGitBranch).Size(13, 13).TextColor(p.inkMuted).Shrink(0)
							ui.Text(c, name).Font("monospace").FontSize(13).TextColor(p.ink).SingleLine().Grow(1).MinWidth(0)
							if isCurrent {
								ui.Icon(c, iconCheck).Size(13, 13).TextColor(p.accent).Shrink(0)
							}
						})
					})
					target := name
					btn.OnClick(func() {
						a.closeBranchMenu(c)
						if !isCurrent {
							a.switchGitBranch(cwd, target)
						}
					})
				}

				for _, name := range local {
					renderBranchRow("branch-local-", name, name == currentBranch)
				}
				if len(remote) > 0 {
					ui.Row(c).FillWidth().Padding(6, 8, 2, 8).Children(func() {
						ui.Text(c, "远程").FontSize(11.5).FontWeight(500).TextColor(p.inkFaint)
					})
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
	projCopy := *proj

	spec := popoverSpec{
		key:       "project-menu-" + projCopy.ID,
		placement: popoverRight,
		align:     popoverAlignStart,
		width:     popoverWidthCompact,
		role:      ui.RoleMenu,
		label:     "项目操作",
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
		a.sessionMenuItem(c, "pmenu-new", iconSquarePen, "在此项目新建会话", false, rowRadius, p, func() {
			a.projectMenu = nil
			a.newChatInProject(projCopy.ID)
		})
		a.sessionMenuItem(c, "pmenu-files", iconFileCode, "打开项目文件", false, rowRadius, p, func() {
			a.projectMenu = nil
			a.prefs.SelectedProjectID = projCopy.ID
			a.openFilesPanelFor(c, projCopy.Path, projCopy.ExtraFolders())
		})
		a.sessionMenuItem(c, "pmenu-git", iconGitBranch, "打开 Git 面板", false, rowRadius, p, func() {
			a.projectMenu = nil
			a.openGitPanelFor(c, projCopy.Path)
		})
		a.sessionMenuSeparator(c, p)
		a.sessionMenuItem(c, "pmenu-add-folder", iconFolderPlus, "添加源目录…", false, rowRadius, p, func() {
			a.projectMenu = nil
			a.addFolderToProjectFromDialog(projCopy.ID)
		})
		a.sessionMenuItem(c, "pmenu-folders", iconFolderOpen, fmt.Sprintf("管理源目录（%d）", len(projCopy.Folders)), false, rowRadius, p, func() {
			a.projectMenu = nil
			a.projectFoldersModal = projCopy.ID
		})
		a.sessionMenuItem(c, "pmenu-reveal", iconExternalLink, "在访达中显示", false, rowRadius, p, func() {
			a.projectMenu = nil
			mygo.Shell.ShowItemInFolder(projCopy.Path)
		})
		a.sessionMenuSeparator(c, p)
		a.sessionMenuItem(c, "pmenu-archive-all", iconArchive, "归档该项目会话", false, rowRadius, p, func() {
			a.projectMenu = nil
			a.archiveProjectSessions(projCopy.ID)
		})
		a.sessionMenuItem(c, "pmenu-remove", iconTrash2, "移除项目", true, rowRadius, p, func() {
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
	projID := proj.ID
	projName := proj.Name
	primary := proj.Path
	folders := append([]string(nil), proj.Folders...)

	winW, winH := c.Size()
	dialogW := min(float32(480), max(float32(320), winW-32))
	scrimAlpha := float32(0.40)
	if p.dark {
		scrimAlpha = 0.50
	}

	ui.Overlay(c, func() {
		ui.Box(c.Key("pfolders-backdrop")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Background(ui.RGBA(0, 0, 0, scrimAlpha)).Transition(motion.BackdropFade())

		card := ui.Column(c.Key("pfolders-dialog")).Absolute().Width(dialogW).
			Radius(p.rDialog).Background(p.float).Border(1, p.lineFloat).Clip().
			Cache().Modal().Transition(motion.Dialog()).
			Role(ui.RoleDialog).Label("管理项目源目录")
		a.applyDialogShadow(card, p)

		estH := min(float32(420), float32(180+len(folders)*46))
		if h := card.Bounds().H; h > 40 {
			estH = h
		}
		card.Left((winW - dialogW) / 2).Top(max(float32(24), (winH-estH)/2))

		if card.PressedOutside() || card.OverlayShortcut(0, ui.KeyEscape) {
			a.projectFoldersModal = ""
		}

		card.Children(func() {
			ui.Column(c).FillWidth().Padding(20, 20, 12, 20).Gap(4).Children(func() {
				ui.Text(c, fmt.Sprintf("「%s」的源目录", projName)).FontSize(14).FontWeight(500).TextColor(p.ink)
				ui.Text(c, "主目录作为会话工作目录与 Git 根目录；额外源目录可供 Agent 与文件面板共同访问。").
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
										ui.Text(c, "主目录").FontSize(11).FontWeight(500).TextColor(p.accent).
											Padding(1, 5).Radius(p.rXS).Background(p.accentDim).SingleLine()
									}
								})
								ui.Text(c, shortenHomePath(d)).FontSize(11.5).TextColor(p.inkFaint).SingleLine()
							})
							if !isPrimary {
								setBtn := ui.ButtonBase(c.Key(fmt.Sprintf("pfolder-pri-%d", i))).Height(24).Padding(0, 8).Radius(p.rSM).
									Center().Cursor(ui.CursorPointer).Label("设为主目录").Transition(motion.HoverColors())
								if setBtn.Hovered() {
									setBtn.Background(p.cardHover)
								}
								setBtn.Children(func() {
									ui.Text(c, "设为主目录").FontSize(11.5).TextColor(p.inkMuted).SingleLine()
								})
								setBtn.OnClick(func() { a.setPrimaryFolder(projID, d) })
							}
							if len(folders) > 1 {
								rmBtn := ui.ButtonBase(c.Key(fmt.Sprintf("pfolder-rm-%d", i))).Size(24, 24).Radius(p.rSM).
									Center().Cursor(ui.CursorPointer).Label("移除源目录 " + filepath.Base(d)).Tooltip("移除源目录").
									Transition(motion.HoverColors())
								if rmBtn.Hovered() {
									rmBtn.Background(p.danger.Alpha(0.12))
								}
								rmBtn.Children(func() {
									ui.Icon(c, iconClose).Size(12, 12).TextColor(p.inkMuted)
								})
								rmBtn.OnClick(func() { a.removeFolderFromProject(projID, d) })
							}
						})
					}
				})
			})
			ui.Row(c).FillWidth().Padding(16, 20, 20, 20).Gap(8).AlignItems(ui.Center).Children(func() {
				a.dialogActionButton(c, "pfolders-add", "添加源目录…", dialogToneSecondary, false, p, func() {
					a.addFolderToProjectFromDialog(projID)
				})
				ui.Spacer(c)
				a.dialogActionButton(c, "pfolders-done", "完成", dialogTonePrimary, false, p, func() {
					a.projectFoldersModal = ""
				})
			})
		})
	})
}

// buildProjectRemoveDialog 画移除项目确认框（仅从 Plume 列表移除，不删本地磁盘文件）。
func (a *app) buildProjectRemoveDialog(c *ui.Context, p palette) {
	st := a.projectRemoveConfirm
	if st == nil {
		return
	}
	winW, winH := c.Size()
	dialogW := min(float32(400), max(float32(300), winW-32))
	scrimAlpha := float32(0.40)
	if p.dark {
		scrimAlpha = 0.50
	}
	ui.Overlay(c, func() {
		ui.Box(c.Key("premove-backdrop")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Background(ui.RGBA(0, 0, 0, scrimAlpha)).Transition(motion.BackdropFade())
		card := ui.Column(c.Key("premove-dialog")).Absolute().Width(dialogW).
			Radius(p.rDialog).Background(p.float).Border(1, p.lineFloat).Clip().
			Cache().Modal().Transition(motion.Dialog()).
			Role(ui.RoleDialog).Label("移除这个项目？")
		a.applyDialogShadow(card, p)
		estH := float32(176)
		if h := card.Bounds().H; h > 40 {
			estH = h
		}
		card.Left((winW - dialogW) / 2).Top(max(float32(24), (winH-estH)/2))
		if card.PressedOutside() || card.OverlayShortcut(0, ui.KeyEscape) {
			a.projectRemoveConfirm = nil
		}
		card.Children(func() {
			ui.Column(c).FillWidth().Padding(20, 20, 0, 20).Gap(8).Children(func() {
				ui.Text(c, fmt.Sprintf("移除项目「%s」？", st.name)).FontSize(14).FontWeight(500).TextColor(p.ink)
				ui.Text(c, "只会从 Plume 项目列表中移除，不会删除磁盘上的任何文件；原有会话会保留在「聊天」分组里。").
					FontSize(13).LineHeight(1.5).TextColor(p.inkMuted)
			})
			ui.Row(c).FillWidth().Padding(20).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Spacer(c)
				a.dialogActionButton(c, "premove-cancel", "取消", dialogToneSecondary, false, p, func() {
					a.projectRemoveConfirm = nil
				})
				pid := st.projectID
				a.dialogActionButton(c, "premove-confirm", "移除", dialogToneDanger, false, p, func() {
					a.projectRemoveConfirm = nil
					a.removeProject(pid)
				})
			})
		})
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
