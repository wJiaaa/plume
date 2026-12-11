// worktree_bridge.go 将 spawnsession 接入统一 Worktree 领域引擎（含子目录相对路径映射）并提供零阻塞 Git 仓库判定。
package spawnsession

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	stateplugins "plume/internal/app/state/extensions/plugins"
	wt "plume/internal/core/workspace/gitutil/worktree"
)

// CreateSessionWorktree 统一复用 Worktree 领域引擎创建会话工作树并映射仓库子目录。
func (h *hostAdapter) CreateSessionWorktree(ctx context.Context, sessionID, projectID, sourceCWD string) (cwd, root, branch string, err error) {
	dataDir := ""
	if h.p != nil && h.p.app != nil {
		dataDir = h.p.app.DataDir
	}
	if strings.TrimSpace(dataDir) == "" {
		dataDir = filepath.Dir(h.WorktreeRootDirDefault())
	}
	eng := wt.NewEngine(dataDir)
	rec, err := eng.Create(ctx, wt.CreateOptions{
		SessionID: sessionID,
		ProjectID: projectID,
		SourceCWD: sourceCWD,
	})
	if err != nil {
		return "", "", "", err
	}
	if h.p != nil && h.p.app != nil && h.p.app.RT != nil && h.p.app.RT.Ext != nil && h.p.app.RT.Ext.Plugins != nil {
		h.p.app.RT.Ext.Plugins.PublishEvent(stateplugins.SessionEvent{
			Kind:      stateplugins.EventSessionOpened,
			SessionID: sessionID,
			ProjectID: projectID,
			CWD:       rec.CWD,
		})
	}
	return rec.CWD, rec.Root, rec.Branch, nil
}

// RemoveSessionWorktree 统一复用 Worktree 领域引擎回滚或清理派生会话工作树。
func (h *hostAdapter) RemoveSessionWorktree(ctx context.Context, sessionID string) error {
	dataDir := ""
	if h.p != nil && h.p.app != nil {
		dataDir = h.p.app.DataDir
	}
	if strings.TrimSpace(dataDir) == "" {
		return nil
	}
	return wt.NewEngine(dataDir).RemoveOnDelete(ctx, sessionID)
}

func (h *hostAdapter) WorktreeRootDirDefault() string {
	if h.p != nil && h.p.app != nil && strings.TrimSpace(h.p.app.DataDir) != "" {
		return filepath.Join(h.p.app.DataDir, "worktrees")
	}
	return filepath.Join(os.TempDir(), "plume-worktrees")
}

// canShowWorktreeOption 判断当前会话是否归属项目且所在工作目录为 Git 仓库（对齐 Electron：非项目独立聊天不提供 Worktree 开关）。
func (p *Plugin) canShowWorktreeOption(sessionID string) bool {
	if p == nil || p.app == nil {
		return false
	}
	if p.app.RT != nil && p.app.RT.Ext != nil && p.app.RT.Ext.Plugins != nil {
		if _, ok := p.app.RT.Ext.Plugins.Plugin("plume.worktree"); ok && !p.app.RT.Ext.Plugins.IsEnabled("plume.worktree") {
			return false
		}
	}
	sum, found := p.app.FindSession(sessionID)
	if !found || strings.TrimSpace(sum.ProjectID) == "" {
		return false
	}
	cwd := strings.TrimSpace(p.app.SessionCWD(sessionID))
	if cwd == "" {
		cwd = strings.TrimSpace(sum.CWD)
	}
	if cwd == "" {
		return false
	}
	if entry := p.app.WorkspaceCacheEntryFor(cwd); entry != nil && entry.HasGit {
		return entry.GitStatus.IsRepo
	}
	if p.app.Workspace.GitStatus != nil && filepath.Clean(p.app.Workspace.GitStatusPath) == filepath.Clean(cwd) {
		return p.app.Workspace.GitStatus.IsRepo
	}
	return hasGitAncestorDir(cwd)
}

func hasGitAncestorDir(dir string) bool {
	cur := filepath.Clean(strings.TrimSpace(dir))
	if cur == "" || cur == "." {
		return false
	}
	for i := 0; i < 32; i++ {
		if _, err := os.Stat(filepath.Join(cur, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return false
}
