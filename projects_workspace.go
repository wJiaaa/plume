// 项目内会话创建/移动/归档、Git 状态与分支后台刷新及 .plume/config.json 权限收紧加载。
package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/gitutil"
	"plume/internal/project"
)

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
				a.pushToast(ui.Toast{Title: "切换分支失败：" + err.Error(), Type: "error"})
				return
			}
			a.refreshGitStatusFor(cwd, true)
			a.loadBranchesFor(cwd)
			a.syncOpenPanelsWorkspace(true)
		})
	}()
}
