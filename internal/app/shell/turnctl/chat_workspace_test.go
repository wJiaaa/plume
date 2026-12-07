package turnctl

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
)

func TestTurnChatWorkspacePreparePersistAndEmptyCleanup(t *testing.T) {
	base := t.TempDir()
	dataDir := filepath.Join(base, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	chatRoot := filepath.Join(base, "workspaces")
	store, err := session.Open(context.Background(), filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatalf("open session store: %v", err)
	}
	defer func() { _ = store.Close() }()

	// 1. 纯问答散聊：prepare 惰性赋路径不建目录；即使被空物化，回合结束也静默清理且不落库 CWD。
	s1, err := store.CreateInProject(context.Background(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	a := &state.App{
		DataDir:  dataDir,
		Prefs:    state.Preferences{ChatWorkspaceRoot: chatRoot},
		Sessions: []session.Summary{s1},
	}
	scope1 := workspace.Scope{DataDir: dataDir}
	snap1 := captureTurnChatWorkspaceSnap(a, s1.ID, "", scope1)
	prepareTurnChatWorkspace(&scope1, s1.ID, snap1)
	if !scope1.ChatWorkspace || !workspace.IsChatWorkspacePath(chatRoot, dataDir, scope1.CWD) {
		t.Fatalf("无项目散聊应自动绑定惰性聊天工作区：%+v", scope1)
	}
	if _, err := os.Stat(scope1.CWD); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("prepare 阶段绝不应提前创建空目录：%v", err)
	}
	// 模拟外部引擎/命令建了空目录但未产出文件：finalize 必须静默回收。
	if err := workspace.EnsureScopeWorkspace(scope1); err != nil {
		t.Fatal(err)
	}
	if persisted := finalizeTurnChatWorkspace(store, s1.ID, scope1, snap1); persisted != "" {
		t.Fatalf("空目录回合不应持久化 CWD，got=%q", persisted)
	}
	if _, err := os.Stat(scope1.CWD); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("空目录回合结束后应回收空目录，err=%v", err)
	}

	// 2. 写代码散聊：物化并生成文件后，finalize 持久化 session.CWD 并更新内存摘要。
	s2, err := store.CreateInProject(context.Background(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	a.Sessions = append(a.Sessions, s2)
	scope2 := workspace.Scope{DataDir: dataDir}
	snap2 := captureTurnChatWorkspaceSnap(a, s2.ID, "", scope2)
	prepareTurnChatWorkspace(&scope2, s2.ID, snap2)
	if err := workspace.EnsureScopeWorkspace(scope2); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scope2.CWD, "fibonacci.py"), []byte("print(1)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	persisted := finalizeTurnChatWorkspace(store, s2.ID, scope2, snap2)
	if persisted != scope2.CWD {
		t.Fatalf("有产出的聊天工作区应持久化 CWD：got=%q want=%q", persisted, scope2.CWD)
	}
	applyPersistedChatWorkspaceOnUI(a, s2.ID, persisted)
	gotDB, err := store.Get(context.Background(), s2.ID)
	if err != nil || gotDB.CWD != scope2.CWD {
		t.Fatalf("数据库应保存聊天工作区 CWD：got=%+v err=%v", gotDB, err)
	}
	if gotMem, ok := a.FindSession(s2.ID); !ok || gotMem.CWD != scope2.CWD {
		t.Fatalf("内存会话摘要应同步聊天工作区 CWD：got=%+v ok=%v", gotMem, ok)
	}

	// 3. 绑定项目的会话不受影响。
	projDir := filepath.Join(base, "real-proj")
	scope3 := workspace.Scope{CWD: projDir, DataDir: dataDir}
	snap3 := captureTurnChatWorkspaceSnap(a, "", "proj-1", scope3)
	prepareTurnChatWorkspace(&scope3, "sess-proj", snap3)
	if scope3.ChatWorkspace || scope3.CWD != projDir {
		t.Fatalf("已绑定项目的会话不得被覆写为聊天工作区：%+v", scope3)
	}
}
