// projects_promote.go 实现将无项目散聊的临时工作区一键升级为正式项目（支持原地绑定或迁移文件到目标目录）。
package projects

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
)

// promoteChatWorkspaceDialog 打开原生目录选择框，将散聊临时工作区原地或迁移至所选目录升级为正式项目。
func (a *view) promoteChatWorkspaceDialog(sessionID, chatDir string) {
	if sidebarsess.HasRunningSessionOrSubsessions(a.app, sessionID) {
		a.app.PushToast(ui.Toast{Title: locales.SessionMoveRunningDeniedToast(), Type: "error"})
		return
	}
	dlg := a.app.Host.OpenDirDialog
	if dlg == nil || a.app.RT == nil || !a.app.RT.HasDispatch() {
		return
	}
	update := a.app.RT.Dispatch
	sid := sessionID
	srcDir := strings.TrimSpace(chatDir)
	if srcDir != "" {
		srcDir = filepath.Clean(srcDir)
	}
	// 因为后台协程严禁读取语言信号，所以在启动协程前于主线程取好目录选择器标题。
	dialogTitle := locales.ProjectsPromoteSelectDirTitle()
	go func() {
		paths, err := dlg(mygo.OpenDialogOptions{
			Title:     dialogTitle,
			Directory: true,
		})
		if err != nil || len(paths) == 0 {
			return
		}
		rawTarget := strings.TrimSpace(paths[0])
		if rawTarget == "" {
			return
		}
		targetDir := filepath.Clean(rawTarget)
		copied := 0
		if srcDir != "" && !workspace.SameFilePath(workspace.Canonical(srcDir), workspace.Canonical(targetDir)) {
			n, copyErr := workspace.MigrateChatWorkspaceFiles(srcDir, targetDir)
			if copyErr != nil {
				update(func() {
					a.app.PushToast(ui.Toast{Title: locales.ProjectsPromoteMigrateFailedToast(copyErr.Error()), Type: "error"})
				})
				return
			}
			copied = n
		}
		update(func() {
			proj, err := a.bindPromotedChatProject(sid, targetDir)
			if err != nil {
				a.app.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
				return
			}
			msg := locales.ProjectsPromoteDoneToast(proj.Name)
			if copied > 0 {
				msg = locales.ProjectsPromoteMigratedDoneToast(copied, proj.Name)
			}
			a.app.PushToast(ui.Toast{Title: msg, Type: "success"})
		})
	}()
}

// promoteChatWorkspaceToDir 同步将散聊临时工作区迁移（若目标不同）并绑定为正式项目，返回归属项目与迁移文件数。
func (a *view) promoteChatWorkspaceToDir(sessionID, chatDir, targetDir string) (*project.Project, int, error) {
	if sidebarsess.HasRunningSessionOrSubsessions(a.app, sessionID) {
		return nil, 0, errors.New(locales.SessionMoveRunningDeniedToast())
	}
	rawDst := strings.TrimSpace(targetDir)
	if rawDst == "" {
		return nil, 0, errors.New(locales.ProjectsPromoteEmptyDirErr())
	}
	dst := filepath.Clean(rawDst)
	if existing, _ := a.app.FindProjectByPath(dst); existing == nil {
		if blockedErr := a.projectSaveBlockedErr(); blockedErr != nil {
			// 避免迁移文件后因 projects.json 写盘阻断导致无法登记新项目。
			return nil, 0, blockedErr
		}
	}
	src := strings.TrimSpace(chatDir)
	if src != "" {
		src = filepath.Clean(src)
	}
	copied := 0
	if src != "" && !workspace.SameFilePath(workspace.Canonical(src), workspace.Canonical(dst)) {
		n, err := workspace.MigrateChatWorkspaceFiles(src, dst)
		if err != nil {
			return nil, 0, err
		}
		copied = n
	}
	proj, err := a.bindPromotedChatProject(sessionID, dst)
	return proj, copied, err
}

func (a *view) bindPromotedChatProject(sessionID, targetDir string) (*project.Project, error) {
	proj, _ := a.app.FindProjectByPath(targetDir)
	if proj == nil {
		proj = a.createProject("", []string{targetDir})
		if proj == nil {
			return nil, errors.New(locales.ProjectsPromoteCreateFailedErr())
		}
	}
	a.moveSessionToProject(sessionID, proj.ID)
	if a.host.SyncOpenPanelsWorkspace != nil {
		a.host.SyncOpenPanelsWorkspace(true)
	}
	sb := a.app.SidebarSignals()
	sb.BumpProjects()
	sb.BumpSessions()
	a.app.Workspace.BumpWorkspace()
	return proj, nil
}
