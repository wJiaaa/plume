// projects_workspace_cache.go 按目标工作目录读写 WorkspaceCache[cwd] 与键作用域，防止双分屏不同项目互相覆写 Git 与项目配置状态。
package projects

import (
	"context"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
)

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
			a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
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
			a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
		})
	}()
}

func (a *view) loadBranchesFor(cwd string) {
	if cwd == "" || a.RT == nil || !a.RT.HasDispatch() {
		return
	}
	a.Workspace.BranchLoadingCWD = cwd
	a.Workspace.BranchLoadGen++
	gen := a.Workspace.BranchLoadGen
	update := a.RT.Dispatch
	go func() {
		list, err := gitutil.ListBranches(context.Background(), cwd)
		update(func() {
			if a.Workspace.BranchLoadGen != gen {
				return
			}
			a.Workspace.BranchLoadingCWD = ""
			if err != nil {
				return
			}
			if a.Workspace.BranchCache == nil {
				a.Workspace.BranchCache = map[string]gitutil.BranchList{}
			}
			a.Workspace.BranchCache[cwd] = list
			if e := a.WorkspaceCacheEntryFor(cwd); e != nil {
				e.Branches, e.HasBranch = list, true
			}
			a.Signals.Notify(kit.DomainOverlays, kit.DomainComposer)
			if len(a.Panels.SessionWindows) > 0 && a.host.NotifyPopoutWindows != nil {
				a.host.NotifyPopoutWindows()
			}
		})
	}()
}

func (a *view) switchGitBranch(cwd, target string)          { a.runBranchSwitch(cwd, target, false) }
func (a *view) createAndSwitchGitBranch(cwd, target string) { a.runBranchSwitch(cwd, target, true) }

func (a *view) runBranchSwitch(cwd, target string, create bool) {
	if cwd == "" || target == "" || a.Workspace.BranchSwitching || a.RT == nil || !a.RT.HasDispatch() {
		return
	}
	a.Workspace.BranchSwitching = true
	a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
	update := a.RT.Dispatch
	go func() {
		var err error
		if create {
			err = gitutil.CreateAndSwitchBranch(context.Background(), cwd, target)
		} else {
			err = gitutil.SwitchBranch(context.Background(), cwd, target)
		}
		update(func() {
			a.Workspace.BranchSwitching = false
			if err != nil {
				a.PushToast(ui.Toast{Title: locales.GitSwitchBranchFailedToast(err.Error()), Type: "error"})
				a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
				return
			}
			if a.host.OnWorkspaceMutated != nil {
				a.host.OnWorkspaceMutated(cwd, ".git/HEAD")
			}
			a.refreshGitStatusFor(cwd, true)
			a.loadBranchesFor(cwd)
			if a.host.SyncOpenPanelsWorkspace != nil {
				a.host.SyncOpenPanelsWorkspace(true)
			}
			a.Signals.Notify(kit.DomainComposer, kit.DomainOverlays)
			if len(a.Panels.SessionWindows) > 0 && a.host.NotifyPopoutWindows != nil {
				a.host.NotifyPopoutWindows()
			}
		})
	}()
}

// emitProjectConfigNoticeIfChanged 按 cwd 缓存告警签名去重：首进或变化时弹 warning Toast，修好再坏时重新提醒。
func (a *view) emitProjectConfigNoticeIfChanged(cwd string, cfg project.ProjectConfig) {
	sig := cfg.Error + "\x00" + strings.Join(cfg.Refused, ",") + "\x00" + strings.Join(cfg.Loosened, ",")
	if sig == "\x00\x00" {
		if a.AgentRuntime.ProjectNoticeSigs != nil {
			delete(a.AgentRuntime.ProjectNoticeSigs, cwd)
		}
		return
	}
	if a.AgentRuntime.ProjectNoticeSigs == nil {
		a.AgentRuntime.ProjectNoticeSigs = map[string]string{}
	}
	if a.AgentRuntime.ProjectNoticeSigs[cwd] == sig {
		return
	}
	a.AgentRuntime.ProjectNoticeSigs[cwd] = sig
	if cfg.Error != "" {
		a.PushToast(ui.Toast{Title: cfg.Error, Type: "warning"})
	}
	if len(cfg.Refused) > 0 {
		a.PushToast(ui.Toast{Title: locales.ProjectCfgRefusedNotice(strings.Join(cfg.Refused, ", ")), Type: "warning"})
	}
	if len(cfg.Loosened) > 0 {
		a.PushToast(ui.Toast{Title: locales.ProjectCfgLoosenedNotice(strings.Join(cfg.Loosened, ", ")), Type: "warning"})
	}
}

// effectiveProjectConfigFor 返回指定目录最近一次生效的项目配置，若全局偏好快照已变化则自动重算刷新缓存。
func (a *view) effectiveProjectConfigFor(cwd string) project.ProjectConfig {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return project.ProjectConfig{}
	}
	snap := a.GlobalProjectSnapshot()
	snapSig := snap.Signature()
	if e := a.WorkspaceCacheEntryFor(cwd); e != nil && e.HasCfg && e.CfgSnapSig == snapSig {
		return e.ProjectCfg
	}
	cfg := project.LoadProjectConfigWithGlobal(cwd, snap)
	if e := a.WorkspaceCacheEntryFor(cwd); e != nil {
		e.ProjectCfg, e.HasCfg, e.CfgSnapSig = cfg, true, snapSig
	}
	if a.Workspace.ProjectCfgCWD == cwd {
		a.Workspace.ProjectCfg, a.Workspace.ProjectCfgLoaded = cfg, true
	}
	return cfg
}
