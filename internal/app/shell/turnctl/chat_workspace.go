// chat_workspace.go 负责无项目散聊回合的惰性临时工作区绑定、外部引擎物化与回合末持久化/空目录清理。
package turnctl

import (
	"context"
	"strings"

	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
)

type turnChatWorkspaceSnap struct {
	projectID       string
	configuredRoot  string
	dataDir         string
	hadPersistedCWD bool
}

func captureTurnChatWorkspaceSnap(a *state.App, sessionID, newProjectID string, scope workspace.Scope) turnChatWorkspaceSnap {
	projID := newProjectID
	if projID == "" && sessionID != "" {
		if s, ok := a.FindSession(sessionID); ok {
			projID = s.ProjectID
		}
	}
	return turnChatWorkspaceSnap{
		projectID:       projID,
		configuredRoot:  a.Prefs.ChatWorkspaceRoot,
		dataDir:         a.DataDir,
		hadPersistedCWD: strings.TrimSpace(scope.CWD) != "",
	}
}

// prepareTurnChatWorkspace 为无项目且尚未绑定工作目录的散聊会话惰性填充专属聊天工作区路径（不提前建磁盘目录），
// 并为已绑定聊天工作区的历史散聊补齐 ChatWorkspace 标记。
func prepareTurnChatWorkspace(scope *workspace.Scope, sessionID string, snap turnChatWorkspaceSnap) {
	if scope == nil || sessionID == "" || snap.projectID != "" {
		return
	}
	root := workspace.ResolveChatWorkspaceRoot(snap.configuredRoot, snap.dataDir)
	if strings.TrimSpace(scope.CWD) == "" {
		dir, err := workspace.ChatWorkspaceDir(snap.configuredRoot, snap.dataDir, sessionID)
		if err != nil {
			return
		}
		scope.CWD = dir
		scope.ChatWorkspace = true
		scope.ChatWorkspaceRoot = root
		return
	}
	if workspace.IsChatWorkspacePath(snap.configuredRoot, snap.dataDir, scope.CWD) {
		scope.ChatWorkspace = true
		scope.ChatWorkspaceRoot = root
	}
}

// finalizeTurnChatWorkspace 在回合结束后处理聊天工作区落库与空目录回收：
// 目录物化且产出用户文件时持久化 session.CWD；仅创建了空目录且原先未落库时静默回收，避免留下空文件夹。
func finalizeTurnChatWorkspace(store *session.Store, sessionID string, scope workspace.Scope, snap turnChatWorkspaceSnap) string {
	if !scope.ChatWorkspace || sessionID == "" || strings.TrimSpace(scope.CWD) == "" {
		return ""
	}
	info := workspace.InspectChatWorkspace(scope.CWD)
	if info.Exists && info.FileCount > 0 {
		if store != nil {
			_, _ = store.SetCWD(context.Background(), sessionID, scope.CWD)
		}
		return scope.CWD
	}
	if info.Exists && info.FileCount == 0 && !snap.hadPersistedCWD {
		_ = workspace.RemoveChatWorkspace(snap.configuredRoot, snap.dataDir, scope.CWD)
	}
	return ""
}

// applyPersistedChatWorkspaceOnUI 在主线程同步回合新物化的聊天工作区路径到内存会话摘要。
func applyPersistedChatWorkspaceOnUI(a *state.App, sessionID, cwd string) {
	if a == nil || sessionID == "" || cwd == "" {
		return
	}
	for i := range a.Sessions {
		if a.Sessions[i].ID == sessionID && a.Sessions[i].ProjectID == "" && a.Sessions[i].CWD == "" {
			a.Sessions[i].CWD = cwd
			break
		}
	}
}
