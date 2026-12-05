// projects_workspace_cache.go 按目标工作目录读写 WorkspaceCache[cwd] 与键作用域，防止双分屏不同项目互相覆写 Git 与项目配置状态。
package projects

import (
	"context"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/core/workspace/project"
)

func paneKey(cp *state.ChatPane, c *ui.Context, name string) *ui.Context {
	if cp != nil {
		return cp.Key(c, name)
	}
	return c.Key(name)
}

func paneScopedKey(cp *state.ChatPane, name string) string {
	if cp != nil {
		return cp.ScopedKey(name)
	}
	return name
}

// gitStatusForCWD 优先从 WorkspaceCache[cwd] 读取指定目录的 Git 状态，不污染或依赖激活窗格的 a.GitStatus。
func (a *view) gitStatusForCWD(cwd string) *gitutil.Status {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return nil
	}
	if a.Workspace.WorkspaceCache != nil {
		if e := a.Workspace.WorkspaceCache[cwd]; e != nil && e.HasGit {
			st := e.GitStatus
			return &st
		}
	}
	if a.Workspace.GitStatusPath == cwd && a.Workspace.GitStatus != nil {
		return a.Workspace.GitStatus
	}
	if a.Workspace.GitStatusCache != nil {
		if cached, ok := a.Workspace.GitStatusCache[cwd]; ok {
			st := cached
			return &st
		}
	}
	return nil
}

func (a *view) branchesForCWD(cwd string) (gitutil.BranchList, bool) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return gitutil.BranchList{}, false
	}
	if a.Workspace.WorkspaceCache != nil {
		if e := a.Workspace.WorkspaceCache[cwd]; e != nil && e.HasBranch {
			return e.Branches, true
		}
	}
	if a.Workspace.BranchCache != nil {
		if list, ok := a.Workspace.BranchCache[cwd]; ok {
			return list, true
		}
	}
	return gitutil.BranchList{}, false
}

// ensureWorkspaceGitStatusFor 懒加载目标目录 Git 状态：当前激活目录走主槽位，其余目录直写 WorkspaceCache[cwd] 防双屏互相覆写。
func (a *view) ensureWorkspaceGitStatusFor(cwd string) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return
	}
	if cwd == a.CurrentSessionCWD() {
		if a.Workspace.GitStatusPath != cwd && !a.Workspace.GitStatusBusy {
			a.refreshGitStatusFor(cwd, false)
		}
		return
	}
	e := a.WorkspaceCacheEntryFor(cwd)
	if e == nil || e.HasGit || e.GitStatusLoading {
		return
	}
	if a.Workspace.GitStatusCache != nil {
		if cached, ok := a.Workspace.GitStatusCache[cwd]; ok {
			e.GitStatus = cached
			e.HasGit = true
			return
		}
	}
	rt := a.RT
	if !rt.HasDispatch() {
		return
	}
	e.GitStatusLoading = true
	go func() {
		st, err := gitutil.Inspect(context.Background(), cwd)
		rt.Dispatch(func() {
			if entry := a.WorkspaceCacheEntryFor(cwd); entry != nil {
				entry.GitStatusLoading = false
				if err == nil || st.ErrReason != "" {
					entry.GitStatus = st
					entry.HasGit = true
				}
			}
			if err != nil && st.ErrReason == "" {
				return
			}
			if err == nil {
				if a.Workspace.GitStatusCache == nil {
					a.Workspace.GitStatusCache = map[string]gitutil.Status{}
				}
				a.Workspace.GitStatusCache[cwd] = st
			}
			if a.Workspace.GitStatusPath == cwd {
				cp := st
				a.Workspace.GitStatus = &cp
			}
		})
	}()
}

// ensureWorkspaceConfigFor 懒加载目标目录项目配置：当前激活目录走主槽位，其余目录直写 WorkspaceCache[cwd] 防双屏互相覆写。
func (a *view) ensureWorkspaceConfigFor(cwd string) {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return
	}
	if cwd == a.CurrentSessionCWD() {
		if a.Workspace.ProjectCfgCWD != cwd {
			a.refreshProjectConfigFor(cwd)
		}
		return
	}
	snap := a.GlobalProjectSnapshot()
	snapSig := snap.Signature()
	e := a.WorkspaceCacheEntryFor(cwd)
	if e != nil && ((e.HasCfg && e.CfgSnapSig == snapSig) || e.CfgLoading) {
		return
	}
	rt := a.RT
	if !rt.HasDispatch() {
		cfg := project.LoadProjectConfigWithGlobal(cwd, snap)
		if e != nil {
			e.ProjectCfg = cfg
			e.HasCfg = true
			e.CfgSnapSig = snapSig
		}
		return
	}
	if e != nil {
		e.CfgLoading = true
	}
	go func() {
		cfg := project.LoadProjectConfigWithGlobal(cwd, snap)
		rt.Dispatch(func() {
			if entry := a.WorkspaceCacheEntryFor(cwd); entry != nil {
				entry.CfgLoading = false
				entry.ProjectCfg = cfg
				entry.HasCfg = true
				entry.CfgSnapSig = snapSig
			}
			if a.Workspace.ProjectCfgCWD == cwd {
				a.Workspace.ProjectCfg = cfg
				a.Workspace.ProjectCfgLoaded = true
			}
		})
	}()
}
