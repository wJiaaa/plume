// projects_workspace_cache.go 按目标工作目录读写 WorkspaceCache[cwd] 与键作用域，防止双分屏不同项目互相覆写 Git 与项目配置状态。
package projects

import (
	"context"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/core/workspace/project"
)

var (
	bgWorkspaceMu       sync.Mutex
	bgWorkspaceInFlight = map[string]bool{}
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
	if a.WorkspaceCache != nil {
		if e := a.WorkspaceCache[cwd]; e != nil && e.HasGit {
			st := e.GitStatus
			return &st
		}
	}
	if a.GitStatusPath == cwd && a.GitStatus != nil {
		return a.GitStatus
	}
	if a.GitStatusCache != nil {
		if cached, ok := a.GitStatusCache[cwd]; ok {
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
	if a.WorkspaceCache != nil {
		if e := a.WorkspaceCache[cwd]; e != nil && e.HasBranch {
			return e.Branches, true
		}
	}
	if a.BranchCache != nil {
		if list, ok := a.BranchCache[cwd]; ok {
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
		if a.GitStatusPath != cwd && !a.GitStatusBusy {
			a.refreshGitStatusFor(cwd, false)
		}
		return
	}
	e := a.WorkspaceCacheEntryFor(cwd)
	if e == nil || e.HasGit {
		return
	}
	if a.GitStatusCache != nil {
		if cached, ok := a.GitStatusCache[cwd]; ok {
			e.GitStatus = cached
			e.HasGit = true
			return
		}
	}
	update := a.Update
	if update == nil {
		return
	}
	key := "git\x00" + cwd
	bgWorkspaceMu.Lock()
	if bgWorkspaceInFlight[key] {
		bgWorkspaceMu.Unlock()
		return
	}
	bgWorkspaceInFlight[key] = true
	bgWorkspaceMu.Unlock()
	go func() {
		defer func() {
			bgWorkspaceMu.Lock()
			delete(bgWorkspaceInFlight, key)
			bgWorkspaceMu.Unlock()
		}()
		st, err := gitutil.Inspect(context.Background(), cwd)
		update(func() {
			if err != nil && st.ErrReason == "" {
				return
			}
			if err == nil {
				if a.GitStatusCache == nil {
					a.GitStatusCache = map[string]gitutil.Status{}
				}
				a.GitStatusCache[cwd] = st
			}
			if entry := a.WorkspaceCacheEntryFor(cwd); entry != nil {
				entry.GitStatus = st
				entry.HasGit = true
			}
			if a.GitStatusPath == cwd {
				cp := st
				a.GitStatus = &cp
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
		if a.ProjectCfgCWD != cwd {
			a.refreshProjectConfigFor(cwd)
		}
		return
	}
	snap := a.GlobalProjectSnapshot()
	snapSig := snap.Signature()
	if e := a.WorkspaceCacheEntryFor(cwd); e != nil && e.HasCfg && e.CfgSnapSig == snapSig {
		return
	}
	update := a.Update
	if update == nil {
		cfg := project.LoadProjectConfigWithGlobal(cwd, snap)
		if e := a.WorkspaceCacheEntryFor(cwd); e != nil {
			e.ProjectCfg = cfg
			e.HasCfg = true
			e.CfgSnapSig = snapSig
		}
		return
	}
	key := "cfg\x00" + cwd
	bgWorkspaceMu.Lock()
	if bgWorkspaceInFlight[key] {
		bgWorkspaceMu.Unlock()
		return
	}
	bgWorkspaceInFlight[key] = true
	bgWorkspaceMu.Unlock()
	go func() {
		defer func() {
			bgWorkspaceMu.Lock()
			delete(bgWorkspaceInFlight, key)
			bgWorkspaceMu.Unlock()
		}()
		cfg := project.LoadProjectConfigWithGlobal(cwd, snap)
		update(func() {
			if e := a.WorkspaceCacheEntryFor(cwd); e != nil {
				e.ProjectCfg = cfg
				e.HasCfg = true
				e.CfgSnapSig = snapSig
			}
			if a.ProjectCfgCWD == cwd {
				a.ProjectCfg = cfg
				a.ProjectCfgLoaded = true
			}
		})
	}()
}
