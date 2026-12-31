// read_state_test.go 验证会话已读文件快照持久化与 InvalidateSessionPaths 精准失效能力。
package tools

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/resources"
)

// ResetReadStateForTest 仅用于单元测试重置内存缓存以模拟进程重启从磁盘恢复。
func ResetReadStateForTest() {
	globalReadTracker.mu.Lock()
	globalReadTracker.byKey = map[string]map[string]readFileRecord{}
	globalReadTracker.loaded = map[string]bool{}
	globalReadTracker.mu.Unlock()
}

func TestInvalidateSessionPathsClearsMemoryAndPersistedState(t *testing.T) {
	ResetReadStateForTest()
	t.Cleanup(ResetReadStateForTest)

	dataDir := t.TempDir()
	wsDir := t.TempDir()
	fileA := filepath.Join(wsDir, "a.go")
	fileB := filepath.Join(wsDir, "b.go")
	for _, p := range []string{fileA, fileB} {
		if err := os.WriteFile(p, []byte("package demo\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	hash := sha256.Sum256([]byte("package demo\n"))
	const sid = "sess-read-invalidate"
	MarkFileRead(dataDir, sid, fileA, false, true)
	MarkFileRead(dataDir, sid, fileB, false, true)
	if msg := checkReadBeforeModify(dataDir, sid, fileA, "a.go", true, hash).errMsg; msg != "" {
		t.Fatalf("expected fileA marked read, got %q", msg)
	}

	// 仅失效 fileA，保留 fileB。
	InvalidateSessionPaths(dataDir, sid, []string{fileA})
	if msg := checkReadBeforeModify(dataDir, sid, fileA, "a.go", true, hash).errMsg; msg == "" {
		t.Fatal("fileA must require re-read after InvalidateSessionPaths")
	}
	if msg := checkReadBeforeModify(dataDir, sid, fileB, "b.go", true, hash).errMsg; msg != "" {
		t.Fatalf("fileB should remain read, got %q", msg)
	}

	// 模拟进程重启清空内存缓存，验证磁盘持久化状态同步移除了 fileA 并保留了 fileB。
	ResetReadStateForTest()
	if msg := checkReadBeforeModify(dataDir, sid, fileA, "a.go", true, hash).errMsg; msg == "" {
		t.Fatal("fileA invalidation must survive restart via persisted read-files snapshot")
	}
	if msg := checkReadBeforeModify(dataDir, sid, fileB, "b.go", true, hash).errMsg; msg != "" {
		t.Fatalf("fileB should survive restart, got %q", msg)
	}
}

func TestResourceAuthScopeAndToolsFailClosedOnClosedStore(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = store.Close()
		}
	}()

	sess, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	wsDir := t.TempDir()
	localFile := filepath.Join(wsDir, "hello.txt")
	if err := os.WriteFile(localFile, []byte("hello world\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var handlerCalls atomic.Int32
	router := resources.NewRouter()
	if err := router.Register(&resources.FuncHandler{
		SchemeName: "demo",
		Desc:       "demo resource",
		ListFn: func(context.Context, resources.Scope) ([]resources.Entry, error) {
			handlerCalls.Add(1)
			return []resources.Entry{{Value: "hello", Description: "greeting"}}, nil
		},
		ResolveFn: func(context.Context, resources.ParsedURL, resources.Scope) (resources.Resource, error) {
			handlerCalls.Add(1)
			return resources.Resource{URL: "demo://hello", Content: "demo-secret-content"}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}

	tc := &agent.ToolContext{
		SessionID:  sess.ID,
		Store:      store,
		Resources:  router,
		Scope:      workspace.Scope{CWD: wsDir, DataDir: t.TempDir()},
		Permission: agent.PermissionAuto,
	}

	// 1. 健康存储下缺失会话与真实会话均正常构造鉴权上下文。
	missingTC := *tc
	missingTC.SessionID = "missing-session-id"
	if _, _, err := resourceAuthScope(ctx, &missingTC, ""); err != nil {
		t.Fatalf("missing session on healthy store must not error: %v", err)
	}
	if _, _, err := resourceAuthScope(ctx, tc, ""); err != nil {
		t.Fatalf("existing session on healthy store must succeed: %v", err)
	}

	// 2. 关闭会话库后，resourceAuthScope 与所有资源工具（read / ls / glob / grep）一律 fail-closed 且不触发底层处理器。
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	closed = true

	if _, _, err := resourceAuthScope(ctx, tc, ""); !errors.Is(err, resources.ErrUnauthorized) {
		t.Fatalf("resourceAuthScope on closed store want ErrUnauthorized, got %v", err)
	}

	readOut := (readTool{}).Execute(ctx, tc, json.RawMessage(`{"path":"demo://hello"}`))
	if !readOut.IsError {
		t.Fatalf("read demo://hello on closed store must fail closed, got %+v", readOut)
	}
	lsOut := (lsTool{}).Execute(ctx, tc, json.RawMessage(`{"path":"demo://"}`))
	if !lsOut.IsError {
		t.Fatalf("ls demo:// on closed store must fail closed, got %+v", lsOut)
	}
	globOut := (globTool{}).Execute(ctx, tc, json.RawMessage(`{"path":"demo://","pattern":"*"}`))
	if !globOut.IsError {
		t.Fatalf("glob demo:// on closed store must fail closed, got %+v", globOut)
	}
	grepOut := (grepTool{}).Execute(ctx, tc, json.RawMessage(`{"path":"demo://hello","pattern":"demo"}`))
	if !grepOut.IsError {
		t.Fatalf("grep demo://hello on closed store must fail closed, got %+v", grepOut)
	}
	if got := handlerCalls.Load(); got != 0 {
		t.Fatalf("resource handler must not be called when store auth fails, got %d calls", got)
	}

	// 3. 普通本地磁盘 glob / grep 不经过 resourceAuthScope，关闭会话库时仍正常工作。
	localGlob := (globTool{}).Execute(ctx, tc, json.RawMessage(`{"path":".","pattern":"*.txt"}`))
	if localGlob.IsError {
		t.Fatalf("local glob should remain unaffected by closed store: %+v", localGlob)
	}
	localGrep := (grepTool{}).Execute(ctx, tc, json.RawMessage(`{"path":".","pattern":"hello"}`))
	if localGrep.IsError {
		t.Fatalf("local grep should remain unaffected by closed store: %+v", localGrep)
	}
}

func TestReadStateIsRemovedWithItsSession(t *testing.T) {
	ResetReadStateForTest()
	t.Cleanup(ResetReadStateForTest)

	dataDir := t.TempDir()
	file := filepath.Join(t.TempDir(), "a.go")
	if err := os.WriteFile(file, []byte("package demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, sid := range []string{"kept", "deleted", "orphan", "fresh"} {
		MarkFileRead(dataDir, sid, file, false, true)
	}
	exists := func(sid string) bool {
		_, err := os.Stat(readStateFilePath(dataDir, sid))
		return err == nil
	}

	if err := ForgetSessionReads(dataDir, "deleted"); err != nil {
		t.Fatal(err)
	}
	if err := ForgetSessionReads(dataDir, "never-read"); err != nil {
		t.Fatalf("没有记录的会话也应正常返回：%v", err)
	}
	if exists("deleted") || len(listSessionReadFiles(dataDir, "deleted")) != 0 {
		t.Fatal("删会话后磁盘和内存里都不该还有读过的文件")
	}
	if !exists("kept") || len(listSessionReadFiles(dataDir, "kept")) != 1 {
		t.Fatal("别的会话的记录不能动")
	}

	// 启动清理：没有主人的删掉，刚写下的先留着（会话可能还没来得及登记），认不出的文件不碰。
	past := time.Now().Add(-time.Hour)
	for _, sid := range []string{"kept", "orphan"} {
		if err := os.Chtimes(readStateFilePath(dataDir, sid), past, past); err != nil {
			t.Fatal(err)
		}
	}
	foreign := filepath.Join(dataDir, "read-files", "notes.json")
	if err := os.WriteFile(foreign, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(foreign, past, past); err != nil {
		t.Fatal(err)
	}
	if err := PruneSessionReads(dataDir, []string{"kept"}); err != nil {
		t.Fatal(err)
	}
	if !exists("kept") || exists("orphan") || !exists("fresh") {
		t.Fatalf("启动清理不对：kept=%v orphan=%v fresh=%v", exists("kept"), exists("orphan"), exists("fresh"))
	}
	if _, err := os.Stat(foreign); err != nil {
		t.Fatalf("认不出的文件不该删：%v", err)
	}
	if err := PruneSessionReads(t.TempDir(), nil); err != nil {
		t.Fatalf("目录不存在时应正常返回：%v", err)
	}
}
