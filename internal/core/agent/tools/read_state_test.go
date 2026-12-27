// read_state_test.go 验证会话已读文件快照持久化与 InvalidateSessionPaths 精准失效能力。
package tools

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"testing"
)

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
